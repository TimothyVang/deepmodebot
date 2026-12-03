#!/usr/bin/env python3
"""Base-SHA checker caching, environment-vs-code rework triage, and targeted flaky test rerun.

Usage:
    python -B base_triage.py triage --root . --cmd "pytest" --base HEAD --head-exit 1 --head-output-file out.log [--json]
    python -B base_triage.py flaky --root . --cmd "pytest" --output-file out.log [--json]
    python -B base_triage.py signature --output-file out.log [--json]
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import time
import uuid
from pathlib import Path
from typing import Any, Callable

sys.dont_write_bytecode = True

ENV_EXIT_CODE = 78
CMD_NOT_FOUND_EXIT = 127
DEFAULT_CACHE_TTL_HOURS = 24.0
VOLATILE_ENV_KEYS = frozenset({
    "PORT", "FACTORY_APP_PORT", "FACTORY_BASE_URL", "SHAREDCOMPILATIONID",
    "TMP", "TEMP", "TMPDIR", "RUN_ID", "SHLVL", "OLDPWD", "PWD", "_",
})
ANSI_RE = re.compile(r"\x1b\[[0-9;]*[A-Za-z]")
TIMESTAMP_RE = re.compile(r"\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?Z?\b")
DURATION_RE = re.compile(r"\b\d+(?:\.\d+)?\s*(?:ms|s|sec|secs|seconds)\b", re.I)
HEX_ADDR_RE = re.compile(r"0x[0-9a-fA-F]{6,}")
ENV_ERROR_PATTERNS = (
    re.compile(r"EPERM.*listen|listen EPERM|operation not permitted.*(?:bind|listen|socket)", re.I),
    re.compile(r"ENVIRONMENT ERROR:\s*loopback bind denied", re.I),
    re.compile(r"PermissionError:\s*\[(?:Errno 1|WinError 10013)\]", re.I),
)

PYTEST_FAIL_RE = re.compile(r"^FAILED\s+([^\s]+::[^\s]+)", re.M)
UNITTEST_FAIL_RE = re.compile(r"^(?:FAIL|ERROR):\s+(\w+)\s+\(([^)]+)\)", re.M)
GO_FAIL_RE = re.compile(r"^---\s+FAIL:\s+([A-Za-z0-9_./-]+)\s+\(", re.M)
CARGO_FAIL_RE = re.compile(r"^test\s+([A-Za-z0-9_:]+)\s+\.\.\.\s+FAILED\s*$", re.M)
JS_FAIL_RE = re.compile(r"^\s*(?:×|✕|✖|●)\s+(.+?)(?:\s+\(\d+\s*ms\)|\s+\d+\s*ms)?\s*$", re.M)
NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)


def strip_ansi(text: str) -> str:
    return ANSI_RE.sub("", text or "")


def normalize_output_for_signature(text: str, tail_lines: int = 25) -> str:
    clean = strip_ansi(text)
    lines = [ln.strip() for ln in clean.splitlines() if ln.strip()]
    tail = "\n".join(lines[-tail_lines:])
    tail = TIMESTAMP_RE.sub("<TS>", tail)
    tail = DURATION_RE.sub("<DUR>", tail)
    tail = HEX_ADDR_RE.sub("<ADDR>", tail)
    tail = re.sub(r"[A-Za-z]:\\[^\s'\"]+", "<PATH>", tail)
    tail = re.sub(r"/(?:tmp|var|home|Users)/[^\s'\"]+", "<PATH>", tail)
    return tail


def extract_failing_tests(output: str) -> list[str]:
    """Extract normalized failing test identifiers across pytest, unittest, Go, Cargo, Vitest/Jest/Node."""
    clean = strip_ansi(output)
    found: list[str] = []
    seen: set[str] = set()

    def _add(item: str) -> None:
        val = item.strip()
        if val and val not in seen:
            seen.add(val)
            found.append(val)

    for m in PYTEST_FAIL_RE.finditer(clean):
        _add(m.group(1))
    for m in UNITTEST_FAIL_RE.finditer(clean):
        method, cls_path = m.group(1), m.group(2).strip()
        if cls_path.endswith(f".{method}"):
            _add(cls_path)
        else:
            _add(f"{cls_path}.{method}")
    for m in GO_FAIL_RE.finditer(clean):
        _add(m.group(1))
    for m in CARGO_FAIL_RE.finditer(clean):
        _add(m.group(1))
    if not found:
        for m in JS_FAIL_RE.finditer(clean):
            name = m.group(1).strip()
            if name and not name.lower().startswith(("test suite failed", "tests ")):
                _add(name)
    return found


def failure_signature(stage: str, exit_code: int | None, output: str, tests: list[str] | None = None) -> str:
    """Stable failure signature for stuck detection, lane circuit breakers, and failure harvesting."""
    extracted = sorted(set(tests if tests is not None else extract_failing_tests(output)))
    if extracted:
        payload = f"{stage}|tests|" + "|".join(extracted[:20])
    else:
        norm = normalize_output_for_signature(output)
        payload = f"{stage}|exit={exit_code}|{norm}"
    digest = hashlib.sha256(payload.encode("utf-8", errors="replace")).hexdigest()[:16]
    return f"{stage}:{digest}"


def is_env_error(exit_code: int | None, output: str) -> tuple[bool, str]:
    if exit_code == ENV_EXIT_CODE:
        return True, "exit_78_environment_error"
    if exit_code == CMD_NOT_FOUND_EXIT:
        return True, "exit_127_command_not_found"
    clean = strip_ansi(output)
    for pat in ENV_ERROR_PATTERNS:
        if pat.search(clean):
            return True, "sandbox_loopback_or_bind_denied"
    return False, ""


def _env_fingerprint(env: dict[str, str] | None = None) -> str:
    src = env if env is not None else dict(os.environ)
    stable = sorted(
        (k.upper(), v)
        for k, v in src.items()
        if k.upper() not in VOLATILE_ENV_KEYS
        and k.upper() in ("PATH", "NODE_OPTIONS", "VIRTUAL_ENV", "GOPATH", "GOROOT", "CARGO_HOME", "CI")
    )
    return hashlib.sha256(json.dumps(stable).encode("utf-8")).hexdigest()[:16]


def _cache_path(root: Path) -> Path:
    return root / ".scratch" / "baseline-cache.json"


def _load_cache(root: Path) -> dict[str, Any]:
    path = _cache_path(root)
    if not path.is_file():
        return {"entries": {}}
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
        if isinstance(data, dict) and isinstance(data.get("entries"), dict):
            return data
    except (OSError, ValueError):
        pass
    return {"entries": {}}


def _save_cache(root: Path, data: dict[str, Any]) -> None:
    path = _cache_path(root)
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(f".baseline-cache.{uuid.uuid4().hex[:8]}.tmp")
    tmp.write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
    os.replace(tmp, path)


def _rm_tree(path: Path) -> None:
    def _onerr(func, p, _exc):
        try:
            os.chmod(p, stat.S_IWRITE | stat.S_IREAD)
            func(p)
        except OSError:
            pass

    if path.exists():
        shutil.rmtree(path, onerror=_onerr)


def resolve_base_sha(root: Path, base_ref: str = "HEAD") -> str | None:
    proc = subprocess.run(
        ["git", "-C", str(root), "rev-parse", "--verify", base_ref],
        capture_output=True,
        text=True,
        timeout=15,
        creationflags=NO_WINDOW,
    )
    if proc.returncode != 0:
        return None
    sha = proc.stdout.strip()
    return sha if re.fullmatch(r"[0-9a-fA-F]{7,40}", sha) else None


def _default_run_shell(command: str, cwd: Path, timeout_seconds: int, env: dict[str, str] | None = None) -> tuple[int | None, str]:
    try:
        proc = subprocess.run(
            command,
            shell=True,
            cwd=str(cwd),
            env=env,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=max(1, int(timeout_seconds)),
            creationflags=NO_WINDOW,
        )
        return proc.returncode, (proc.stdout or "") + (proc.stderr or "")
    except subprocess.TimeoutExpired as exc:
        out = ""
        if exc.stdout:
            out += exc.stdout.decode("utf-8", errors="replace") if isinstance(exc.stdout, bytes) else str(exc.stdout)
        if exc.stderr:
            out += exc.stderr.decode("utf-8", errors="replace") if isinstance(exc.stderr, bytes) else str(exc.stderr)
        return None, out + f"\n[timeout after {timeout_seconds}s]"


def run_base_check(
    root: Path,
    command: str,
    base_ref: str = "HEAD",
    *,
    timeout_seconds: int = 300,
    ttl_hours: float = DEFAULT_CACHE_TTL_HOURS,
    base_ci_green: bool = False,
    runner: Callable[[str, Path, int, dict[str, str] | None], tuple[int | None, str]] | None = None,
    env: dict[str, str] | None = None,
) -> dict[str, Any]:
    """Run `command` on a detached git worktree at `base_ref`, with SHA+env caching in `.scratch/baseline-cache.json`."""
    base_sha = resolve_base_sha(root, base_ref)
    if not base_sha:
        return {"status": "not_run", "reason": "unresolvable_base_sha", "base_ref": base_ref}

    cache_key = hashlib.sha256(f"{base_sha}:{_env_fingerprint(env)}:{command}".encode("utf-8")).hexdigest()[:32]
    cache = _load_cache(root)
    now = time.time()
    cached = cache["entries"].get(cache_key)
    if isinstance(cached, dict):
        age_hours = (now - float(cached.get("ts", 0))) / 3600.0
        # Self-healing invalidation: if cache says base failed but hosted base CI is green, re-verify.
        stale_red = bool(base_ci_green and cached.get("exit_code", 0) != 0)
        if age_hours <= ttl_hours and not stale_red:
            res = dict(cached)
            res["cached"] = True
            return res

    wt_dir = root / ".scratch" / "tmp" / f"base-triage-{uuid.uuid4().hex[:8]}"
    wt_dir.parent.mkdir(parents=True, exist_ok=True)
    add_proc = subprocess.run(
        ["git", "-C", str(root), "worktree", "add", "--detach", str(wt_dir), base_sha],
        capture_output=True,
        text=True,
        timeout=60,
        creationflags=NO_WINDOW,
    )
    if add_proc.returncode != 0:
        _rm_tree(wt_dir)
        return {
            "status": "not_run",
            "reason": "worktree_add_failed",
            "base_sha": base_sha,
            "error": (add_proc.stderr or add_proc.stdout).strip()[:400],
        }

    try:
        run_fn = runner or _default_run_shell
        exit_code, output = run_fn(command, wt_dir, timeout_seconds, env)
    finally:
        subprocess.run(
            ["git", "-C", str(root), "worktree", "remove", "--force", str(wt_dir)],
            capture_output=True,
            text=True,
            timeout=30,
            creationflags=NO_WINDOW,
        )
        _rm_tree(wt_dir)

    tests = extract_failing_tests(output) if exit_code not in (0, None) else []
    sig = failure_signature("check", exit_code, output, tests) if exit_code != 0 else ""
    entry = {
        "status": "timeout" if exit_code is None else ("clean" if exit_code == 0 else "fails_on_base"),
        "base_sha": base_sha,
        "exit_code": exit_code,
        "failing_tests": tests,
        "signature": sig,
        "output_tail": strip_ansi(output)[-1200:],
        "ts": now,
        "cached": False,
    }
    # Never cache timeouts or command-not-found setup failures.
    if exit_code is not None and exit_code != CMD_NOT_FOUND_EXIT:
        cache["entries"][cache_key] = {k: v for k, v in entry.items() if k != "cached"}
        if len(cache["entries"]) > 128:
            oldest = sorted(cache["entries"].items(), key=lambda kv: float(kv[1].get("ts", 0)))[:-64]
            for k, _ in oldest:
                cache["entries"].pop(k, None)
        _save_cache(root, cache)
    return entry


def triage_failure(
    root: Path,
    command: str,
    head_exit: int | None,
    head_output: str,
    *,
    stage: str = "check",
    base_ref: str = "HEAD",
    timeout_seconds: int = 300,
    base_ci_green: bool = False,
    runner: Callable[[str, Path, int, dict[str, str] | None], tuple[int | None, str]] | None = None,
    env: dict[str, str] | None = None,
) -> dict[str, Any]:
    """Classify a round-1 check failure as environment, partial_overlap, or lane_fault before wasting rework."""
    env_hit, env_reason = is_env_error(head_exit, head_output)
    head_tests = extract_failing_tests(head_output)
    full_sig = failure_signature(stage, head_exit, head_output, head_tests)
    if env_hit:
        return {
            "classification": "environment",
            "reason": env_reason,
            "skip_rework": True,
            "failure_signature": full_sig,
            "head_failing_tests": head_tests,
            "new_failing_tests": [],
            "dropped_base_tests": [],
            "prompt_note": "",
            "baseline": {"status": "skipped_env_error"},
        }

    baseline = run_base_check(
        root,
        command,
        base_ref,
        timeout_seconds=timeout_seconds,
        base_ci_green=base_ci_green,
        runner=runner,
        env=env,
    )
    if baseline.get("status") != "fails_on_base":
        return {
            "classification": "lane_fault",
            "reason": f"baseline_{baseline.get('status', 'not_run')}",
            "skip_rework": False,
            "failure_signature": full_sig,
            "head_failing_tests": head_tests,
            "new_failing_tests": head_tests,
            "dropped_base_tests": [],
            "prompt_note": "",
            "baseline": baseline,
        }

    base_tests = set(baseline.get("failing_tests") or [])
    head_set = set(head_tests)
    if head_set and base_tests:
        new_tests = sorted(head_set - base_tests)
        dropped = sorted(head_set & base_tests)
        if not new_tests:
            return {
                "classification": "environment",
                "reason": "all_failing_tests_fail_on_base",
                "skip_rework": True,
                "failure_signature": full_sig,
                "head_failing_tests": head_tests,
                "new_failing_tests": [],
                "dropped_base_tests": dropped,
                "prompt_note": "",
                "baseline": baseline,
            }
        filtered_sig = failure_signature(stage, head_exit, head_output, new_tests)
        note = (
            f"[BASE-SHA TRIAGE: partial overlap on {baseline.get('base_sha', '')[:8]}] "
            f"Ignore these pre-existing base failures (do NOT waste turns on them): {', '.join(dropped[:10])}. "
            f"Fix ONLY your newly failing tests: {', '.join(new_tests[:15])}.\n"
        )
        return {
            "classification": "partial_overlap",
            "reason": "new_tests_introduced_over_red_base",
            "skip_rework": False,
            "failure_signature": filtered_sig,
            "head_failing_tests": head_tests,
            "new_failing_tests": new_tests,
            "dropped_base_tests": dropped,
            "prompt_note": note,
            "baseline": baseline,
        }

    # No parseable test IDs (e.g. build/lint failure): base failed too -> environment failure.
    return {
        "classification": "environment",
        "reason": "checker_fails_on_base",
        "skip_rework": True,
        "failure_signature": full_sig,
        "head_failing_tests": head_tests,
        "new_failing_tests": [],
        "dropped_base_tests": sorted(base_tests),
        "prompt_note": "",
        "baseline": baseline,
    }


def _escape_regex(text: str) -> str:
    return re.sub(r"([.*+?^${}()|[\]\\])", r"\\\1", text)


def build_targeted_rerun_cmd(command: str, output: str) -> dict[str, Any]:
    """Build a serial, targeted rerun command for only the failing tests when supported."""
    tests = extract_failing_tests(output)
    cmd_l = (command or "").lower()
    if not tests:
        return {"mode": "none", "argv": [], "tests": [], "reason": "no_failing_test_names_parsed"}

    if "pytest" in cmd_l and any("::" in t for t in tests):
        ids = [t for t in tests if "::" in t][:25]
        return {"mode": "targeted", "runner": "pytest", "argv": [sys.executable, "-B", "-m", "pytest", *ids], "tests": ids}
    if "unittest" in cmd_l and all(" " not in t and "::" not in t for t in tests):
        ids = tests[:25]
        return {"mode": "targeted", "runner": "unittest", "argv": [sys.executable, "-B", "-m", "unittest", *ids], "tests": ids}
    if "go test" in cmd_l:
        pat = "^(" + "|".join(_escape_regex(t.split("/")[0]) for t in tests[:25]) + ")$"
        return {"mode": "targeted", "runner": "go", "argv": ["go", "test", "-count=1", "-run", pat, "./..."], "tests": tests[:25]}
    if "cargo test" in cmd_l:
        return {"mode": "targeted", "runner": "cargo", "argv": ["cargo", "test", *tests[:10], "--", "--test-threads=1"], "tests": tests[:10]}
    if "vitest" in cmd_l:
        pat = "|".join(_escape_regex(t) for t in tests[:25])
        return {"mode": "targeted", "runner": "vitest", "argv": ["npx", "vitest", "run", "--no-file-parallelism", "-t", pat], "tests": tests[:25]}
    if "jest" in cmd_l:
        pat = "|".join(_escape_regex(t) for t in tests[:25])
        return {"mode": "targeted", "runner": "jest", "argv": ["npx", "jest", "--runInBand", "-t", pat], "tests": tests[:25]}
    return {"mode": "none", "argv": [], "tests": tests, "reason": "unsupported_runner_for_targeted_rerun"}


def rerun_failing_tests(
    root: Path,
    command: str,
    output: str,
    *,
    timeout_seconds: int = 180,
    env: dict[str, str] | None = None,
    argv_runner: Callable[[list[str], Path, int, dict[str, str] | None], tuple[int | None, str]] | None = None,
) -> dict[str, Any]:
    """Run targeted failing tests serially once to detect flaky failures before spending a rework round."""
    plan = build_targeted_rerun_cmd(command, output)
    if plan["mode"] != "targeted" or not plan["argv"]:
        return {"verdict": "not_run", "mode": plan["mode"], "tests": plan["tests"], "reason": plan.get("reason", "no_plan")}

    def _run_argv(argv: list[str], cwd: Path, timeout_s: int, run_env: dict[str, str] | None) -> tuple[int | None, str]:
        try:
            proc = subprocess.run(
                argv,
                cwd=str(cwd),
                env=run_env,
                capture_output=True,
                text=True,
                encoding="utf-8",
                errors="replace",
                timeout=max(1, int(timeout_s)),
                creationflags=NO_WINDOW,
            )
            return proc.returncode, (proc.stdout or "") + (proc.stderr or "")
        except subprocess.TimeoutExpired:
            return None, f"[flaky rerun timed out after {timeout_s}s]"
        except OSError as exc:
            return CMD_NOT_FOUND_EXIT, str(exc)

    fn = argv_runner or _run_argv
    exit_code, rerun_out = fn(plan["argv"], root, timeout_seconds, env)
    if exit_code is None:
        return {"verdict": "not_run", "mode": "targeted", "tests": plan["tests"], "argv": plan["argv"], "reason": "timeout"}
    if exit_code == CMD_NOT_FOUND_EXIT:
        return {"verdict": "not_run", "mode": "targeted", "tests": plan["tests"], "argv": plan["argv"], "reason": "command_not_found"}
    return {
        "verdict": "passed" if exit_code == 0 else "reproduced",
        "mode": "targeted",
        "runner": plan.get("runner"),
        "tests": plan["tests"],
        "argv": plan["argv"],
        "exit_code": exit_code,
        "output_tail": strip_ansi(rerun_out)[-1200:],
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Base-SHA triage and targeted flaky test rerun.")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_tri = sub.add_parser("triage", help="Classify a check failure against the base SHA.")
    p_tri.add_argument("--root", default=".")
    p_tri.add_argument("--check-cmd", required=True)
    p_tri.add_argument("--base", default="HEAD")
    p_tri.add_argument("--head-exit", type=int, default=1)
    p_tri.add_argument("--head-output-file", required=True)
    p_tri.add_argument("--timeout", type=int, default=300)
    p_tri.add_argument("--base-ci-green", action="store_true")
    p_tri.add_argument("--json", action="store_true")

    p_fl = sub.add_parser("flaky", help="Run a targeted serial rerun of failing tests.")
    p_fl.add_argument("--root", default=".")
    p_fl.add_argument("--check-cmd", required=True)
    p_fl.add_argument("--output-file", required=True)
    p_fl.add_argument("--timeout", type=int, default=180)
    p_fl.add_argument("--json", action="store_true")

    p_sig = sub.add_parser("signature", help="Compute a normalized failure signature.")
    p_sig.add_argument("--stage", default="check")
    p_sig.add_argument("--exit-code", type=int, default=1)
    p_sig.add_argument("--output-file", required=True)
    p_sig.add_argument("--json", action="store_true")

    args = parser.parse_args(argv)
    if args.cmd == "signature":
        text = Path(args.output_file).read_text(encoding="utf-8", errors="replace")
        tests = extract_failing_tests(text)
        sig = failure_signature(args.stage, args.exit_code, text, tests)
        out = {"signature": sig, "tests": tests}
        print(json.dumps(out, indent=2) if args.json else sig)
        return 0

    if args.cmd == "flaky":
        text = Path(args.output_file).read_text(encoding="utf-8", errors="replace")
        res = rerun_failing_tests(Path(args.root).resolve(), args.check_cmd, text, timeout_seconds=args.timeout)
        print(json.dumps(res, indent=2) if args.json else f"{res['verdict']} ({res.get('mode')})")
        return 0 if res["verdict"] == "passed" else 1

    text = Path(args.head_output_file).read_text(encoding="utf-8", errors="replace")
    res = triage_failure(
        Path(args.root).resolve(),
        args.check_cmd,
        args.head_exit,
        text,
        base_ref=args.base,
        timeout_seconds=args.timeout,
        base_ci_green=args.base_ci_green,
    )
    print(json.dumps(res, indent=2) if args.json else f"{res['classification']}: {res['reason']}")
    return ENV_EXIT_CODE if res["classification"] == "environment" else 0


if __name__ == "__main__":
    raise SystemExit(main())
