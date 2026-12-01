#!/usr/bin/env python3
"""Initialize exclusive worker slices, fence file writes, and verify receipts against Git."""
import argparse
from datetime import datetime, timezone
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import sys


WORKER_ID = re.compile(r"[A-Za-z0-9._-]+")
OBJECT_ID = re.compile(r"(?:[0-9a-f]{40}|[0-9a-f]{64})")
RECEIPT_FENCE = re.compile(r"^[ \t]*```json[ \t]*\r?\n(.*?)^[ \t]*```[ \t]*\r?$", re.M | re.S)
STATUSES = {"DONE", "BLOCKED", "NEEDS_CONTRACT_CHANGE"}
TRACE_AUDIT = Path(__file__).resolve().parent.parent / "quota-guard" / "trace_audit.py"


def load_trace_audit():
    spec = importlib.util.spec_from_file_location("trace_audit", TRACE_AUDIT)
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


def is_repo_relative(value):
    return (isinstance(value, str) and not re.match(r"^[A-Za-z]:", value) and "\0" not in value
            and all(part not in ("", ".", "..") for part in value.split("/")))


def owned_globs(values):
    if not isinstance(values, list) or not values:
        raise ValueError("owned_globs must be a non-empty list of repo-relative glob patterns")
    globs = [v.strip().replace("\\", "/").rstrip("/") if isinstance(v, str) else v for v in values]
    if not all(is_repo_relative(v) for v in globs):
        raise ValueError("owned_globs must contain only repo-relative glob patterns")
    return globs


def compile_glob(glob):
    if not any(c in glob for c in "*?"):
        return re.compile("/" + re.escape(glob) + r"(?:/[\s\S]*)?", re.I if os.name == "nt" else 0)
    expr = ""
    for segment in glob.split("/"):
        if segment == "**":
            expr += "(?:/[^/]+)*"
        else:
            expr += "/" + "".join("[^/]*" if c == "*" else "[^/]" if c == "?" else re.escape(c) for c in segment)
    return re.compile(expr, re.I if os.name == "nt" else 0)


def owns(relative, patterns):
    return any(p.fullmatch("/" + relative) for p in patterns)


def is_scratch(relative):
    value = os.path.normcase(relative).replace(os.sep, "/")
    return value == ".scratch" or value.startswith(".scratch/")


def slice_path(root, worker):
    if not WORKER_ID.fullmatch(worker):
        raise ValueError("worker ID must match ^[A-Za-z0-9._-]+$")
    return root / ".scratch" / "slices" / (worker + ".json")


def load_slice(root, worker):
    path = slice_path(root, worker)
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except FileNotFoundError:
        return None
    if (not isinstance(data, dict) or type(data.get("schema_version")) is not int or data["schema_version"] != 1
            or data.get("worker_id") != worker or type(data.get("build_owner")) is not bool):
        raise ValueError(f"invalid slice manifest: {path}")
    base = data.get("base_head")
    if base is not None and (not isinstance(base, str) or not OBJECT_ID.fullmatch(base)):
        raise ValueError(f"invalid base_head in {path}")
    return {**data, "owned_globs": owned_globs(data.get("owned_globs"))}


def write_issue(root, worker, target):
    manifest = load_slice(root, worker)
    if manifest is None:
        return f"no slice manifest for worker {worker!r}"
    patterns = [compile_glob(glob) for glob in manifest["owned_globs"]]
    lexical = Path(os.path.abspath(root / Path(target).expanduser()))
    for candidate in (lexical, lexical.resolve()):
        try:
            relative = candidate.relative_to(root).as_posix()
        except ValueError:
            return f"{target} is outside project root {root}"
        if not is_scratch(relative) and not owns(relative, patterns):
            return f"{target} is outside the owned slice for {worker!r} ({relative})"
    return None


def git(root, *args):
    return subprocess.run(["git", "-C", str(root), *args], capture_output=True, timeout=10,
                          creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))


def git_output(root, *args):
    result = git(root, *args)
    if result.returncode:
        error = result.stderr.decode("utf-8", errors="replace").strip()
        raise ValueError(f"git {' '.join(args)} failed: {error}")
    return result.stdout


def git_head(root):
    result = git(root, "rev-parse", "--verify", "HEAD")
    return result.stdout.decode("ascii").strip() if result.returncode == 0 else None


def changed_files(root, base):
    diff = ("diff", "--no-ext-diff", "--no-renames", "--name-only", "-z")
    streams = (git_output(root, *diff, "--cached", base, "--") if base
               else git_output(root, "ls-files", "--cached", "--full-name", "-z"),
               git_output(root, *diff, "--"),
               git_output(root, "ls-files", "--others", "--exclude-standard", "--full-name", "-z"))
    paths = {os.fsdecode(p) for stream in streams for p in stream.split(b"\0") if p}
    return {p for p in paths if not is_scratch(p)}


def extract_receipt(text):
    try:
        value = json.loads(text)
    except ValueError:
        candidates = []
        for fenced in RECEIPT_FENCE.findall(text):
            try:
                item = json.loads(fenced)
            except ValueError:
                continue
            if isinstance(item, dict) and {"status", "files_touched", "checks_ran"} & item.keys():
                candidates.append(item)
        if len(candidates) != 1:
            raise ValueError("expected exactly one Worker Receipt JSON block") from None
        value = candidates[0]
    if not isinstance(value, dict):
        raise ValueError("Worker Receipt must be a JSON object")
    return value


def verify_receipt(root, manifest, receipt, strict, trace=None):
    issues = []
    warnings = []
    status = receipt.get("status")
    if not isinstance(status, str) or status not in STATUSES:
        issues.append("status must be DONE, BLOCKED, or NEEDS_CONTRACT_CHANGE")
    files = receipt.get("files_touched")
    if not isinstance(files, list) or not all(is_repo_relative(f) for f in files):
        issues.append("files_touched must be a list of repo-relative paths")
        files = []
    declared = {f for f in files if not is_scratch(f)}
    actual = changed_files(root, manifest["base_head"] if manifest else git_head(root))
    issues.extend(f"undeclared dirty file: {p}" for p in sorted(actual - declared))
    if strict:
        issues.extend(f"declared file has no Git change: {p}" for p in sorted(declared - actual))
    if manifest:
        patterns = [compile_glob(glob) for glob in manifest["owned_globs"]]
        issues.extend(f"out-of-slice file: {p}" for p in sorted(actual | declared) if not owns(p, patterns))
    checks = receipt.get("checks_ran")
    if not isinstance(checks, list) or any(
        not isinstance(c, dict) or not isinstance(c.get("cmd"), str) or not c["cmd"].strip()
        or type(c.get("exit_code")) is not int for c in checks
    ):
        issues.append("checks_ran must be a list of {cmd, exit_code} entries")
    else:
        deferred = receipt.get("deferred_to_build_owner", False)
        if type(deferred) is not bool or (deferred and (not manifest or manifest["build_owner"])):
            issues.append("only a registered non-build-owner may set deferred_to_build_owner")
        if status == "DONE":
            issues.extend(f"failed check ({c['exit_code']}): {c['cmd']}" for c in checks if c["exit_code"] != 0)
            if not checks and not (deferred is True and manifest and not manifest["build_owner"]):
                issues.append("DONE requires a passing check or deferral to the build owner")
        if trace is not None:
            audit, events = trace
            issues.extend(audit.check_claims(events, checks))
            for loop in audit.find_loops(events):
                unresolved_done = status == "DONE" and not loop["resolved"]
                (issues if unresolved_done else warnings).append(audit.loop_message(loop))
    result = {"ok": not issues, "violations": issues, "actual_files": sorted(actual)}
    if trace is not None:
        result["warnings"] = warnings
    return result


def init_slice(root, opts):
    path = slice_path(root, opts.worker)
    globs = owned_globs(opts.owned.split(","))
    if path.resolve() != path:
        raise ValueError(f"refusing to write a symlinked slice path: {path}")
    manifest = {"schema_version": 1, "worker_id": opts.worker, "owned_globs": globs,
                "build_owner": opts.build_owner, "base_head": git_head(root),
                "created_at": datetime.now(timezone.utc).isoformat()}
    path.parent.mkdir(parents=True, exist_ok=True)
    try:
        with path.open("w" if opts.force else "x", encoding="utf-8", newline="\n") as stream:
            json.dump(manifest, stream, indent=2)
            stream.write("\n")
    except FileExistsError:
        raise ValueError(f"slice already exists: {path}; use --force to replace it") from None
    return {"ok": True, "path": str(path), **manifest}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    init = sub.add_parser("init-slice")
    init.add_argument("--owned", required=True)
    init.add_argument("--build-owner", action="store_true")
    init.add_argument("--force", action="store_true")
    check = sub.add_parser("check-write")
    check.add_argument("--path", required=True)
    verify = sub.add_parser("verify-receipt")
    source = verify.add_mutually_exclusive_group(required=True)
    source.add_argument("--receipt-file", type=Path)
    source.add_argument("--receipt-stdin", action="store_true")
    source.add_argument("--from-text", type=Path)
    verify.add_argument("--strict", action="store_true", help="also reject declared files with no Git change")
    verify.add_argument("--transcript", type=Path, help="cross-check checks_ran against the shell calls in this transcript")
    verify.add_argument("--transcript-format", default="auto", choices=("auto", "omp", "claude", "antigravity"))
    for command in (init, check, verify):
        command.add_argument("--root", required=True, type=Path)
        command.add_argument("--worker", required=command is not verify)
        command.add_argument("--json", action="store_true")
    opts = parser.parse_args()
    try:
        root = opts.root.resolve(strict=True)
        if not root.is_dir():
            raise ValueError(f"project root is not a directory: {root}")
        if opts.action == "init-slice":
            result = init_slice(root, opts)
        elif opts.action == "check-write":
            reason = write_issue(root, opts.worker, opts.path)
            result = {"ok": not reason, "reason": reason or "write is inside the slice"}
        else:
            manifest = load_slice(root, opts.worker) if opts.worker is not None else None
            source_path = opts.receipt_file or opts.from_text
            raw = sys.stdin.read() if opts.receipt_stdin else source_path.read_text(encoding="utf-8")
            trace = None
            if opts.transcript is not None:
                audit = load_trace_audit()
                trace = (audit, audit.parse_transcript(opts.transcript, opts.transcript_format)["events"])
            result = verify_receipt(root, manifest, extract_receipt(raw), opts.strict, trace)
    except (ValueError, OSError, RuntimeError, subprocess.TimeoutExpired) as exc:
        result = {"ok": False, "reason": str(exc)}
    if opts.json:
        print(json.dumps(result))
    elif "violations" in result and result["violations"]:
        print("\n".join(result["violations"]))
    else:
        print(result.get("reason") or result.get("path") or "Worker Receipt verified")
    if not opts.json:
        for warning in result.get("warnings", []):
            print(f"warning: {warning}", file=sys.stderr)
    return 0 if result["ok"] else 2 if opts.action == "check-write" else 1


if __name__ == "__main__":
    sys.exit(main())
