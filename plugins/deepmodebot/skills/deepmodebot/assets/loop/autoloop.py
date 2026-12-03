#!/usr/bin/env python3
"""Autonomous multi-hour closed-loop engine for deepmodebot (default 5-hour window).

Combines Kent C. Dodds' Closing-the-Agentic-Loop flywheel (https://www.youtube.com/watch?v=Zo4hSRXD1Ww),
deepmodebot's autoroute + suggest + Spec-to-100 + agentic_loop + slop_gate, and hardened 5-hour
daemon survival guards:
  - Wall-clock deadline (--hours 5.0 or preserved --deadline-epoch on hot restart) + STOP sentinel
  - Single-instance rival-PID guard (heartbeat.json + STATUS.md + history.jsonl + steering_notes.md)
  - 5-tier deterministic priority sensor:
      0. REPAIR_BROKEN_GATE  (fix failing fast_check/check first)
      1. OPERATOR_STEER      (.scratch/autoloop/steer.txt live human directive)
      2. FRICTION_SWEEP      (P0->P3 open items from agentic_loop.py friction sweep; parks needs-decision)
      3. ROADMAP_QUEUE       (.scratch/autoloop/roadmap_queue.json pending waves)
      4. HIGHEST_VALUE_DISCOVERY (prompt_tools.py suggest + agentic_loop.py audit -> next highest-value work)
  - Automatic per-wave routing via autoroute.py + primitives/ADR context injection
  - Tail-only rate-limit & quota detection (stderr + stdout[-2000:]) with Retry-After backoff
  - Automatic rollback + defer-after-retry on repeated wave failures (never stalls the 5h window)
  - Safe non-default branch auto-commit, --auto-push, --auto-pr (pr-check verified), and --auto-merge-low
"""

from __future__ import annotations

import argparse
import ctypes
import hashlib
import importlib.util
import json
import os
import re
import shlex
import shutil
import subprocess
import sys
import time
from pathlib import Path
from typing import Any

sys.dont_write_bytecode = True

ASSETS_DIR = Path(__file__).resolve().parent.parent
NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
TERMINAL_STATES = frozenset({"completed_window", "completed_max_waves", "stopped_by_operator", "idle_all_clean", "quota_exhausted", "error"})
API_KEY_VARS = frozenset({
    "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY",
    "OPENROUTER_API_KEY", "XAI_API_KEY", "DEEPSEEK_API_KEY",
    "DEEPMODEBOT_REWARD_STATE_DIR", "REWARD_GUARD_SIGNING_SEED",
})
RATE_LIMIT_RE = re.compile(
    r"(?:\b429\b|too\s+many\s+requests|rate[\s_-]?limit(?:ed|ing)?|overloaded_error|capacity\s+exhausted|retry[\s_-]?after)",
    re.I,
)
QUOTA_EXHAUSTED_RE = re.compile(
    r"(?:quota\s+exhausted|usage\s+limit\s+reached|credit\s+balance\s+is\s+too\s+low|billing\s+hard\s+limit)",
    re.I,
)
RETRY_AFTER_RE = re.compile(r"retry[\s_-]?after\s*[:=]\s*(\d+(?:\.\d+)?)", re.I)
DEFAULT_BRANCHES = frozenset({"main", "master"})
PRIORITY_ORDER = {"P0": 0, "P1": 1, "P2": 2, "P3": 3}


def _load_asset(mod_name: str, rel_path: str):
    if mod_name in sys.modules:
        return sys.modules[mod_name]
    path = ASSETS_DIR / rel_path
    if not path.is_file():
        return None
    spec = importlib.util.spec_from_file_location(mod_name, path)
    if spec is None or spec.loader is None:
        return None
    mod = importlib.util.module_from_spec(spec)
    sys.modules[mod_name] = mod
    spec.loader.exec_module(mod)
    return mod


def _state_dir(root: Path) -> Path:
    return root / ".scratch" / "autoloop"


def _atomic_write(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(path.suffix + ".tmp")
    tmp.write_text(text, encoding="utf-8")
    os.replace(tmp, path)


def _append_jsonl(path: Path, record: dict[str, Any]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(path, "a", encoding="utf-8") as handle:
        handle.write(json.dumps(record, ensure_ascii=True) + "\n")


def _run_cmd(
    argv: list[str] | str,
    cwd: Path,
    *,
    timeout: float = 120.0,
    env: dict[str, str] | None = None,
    stdin_text: str | None = None,
    shell: bool = False,
) -> tuple[int, str, str, bool]:
    try:
        proc = subprocess.run(
            argv,
            cwd=str(cwd),
            input=stdin_text,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=max(1.0, timeout),
            env=env,
            shell=shell,
            close_fds=True,
            creationflags=NO_WINDOW,
        )
        return proc.returncode, proc.stdout, proc.stderr, False
    except subprocess.TimeoutExpired as exc:
        out = exc.stdout.decode("utf-8", errors="replace") if isinstance(exc.stdout, bytes) else str(exc.stdout or "")
        err = exc.stderr.decode("utf-8", errors="replace") if isinstance(exc.stderr, bytes) else str(exc.stderr or "")
        return 124, out, err, True
    except OSError as exc:
        return 127, "", str(exc), False


def build_child_env(root: Path) -> dict[str, str]:
    tmp_dir = root / ".scratch" / "tmp"
    tmp_dir.mkdir(parents=True, exist_ok=True)
    env = {k: v for k, v in os.environ.items() if k not in API_KEY_VARS}
    env.update({
        "PYTHONDONTWRITEBYTECODE": "1",
        "PYTHONUTF8": "1",
        "PI_NO_TITLE": "1",
        "TMP": str(tmp_dir),
        "TEMP": str(tmp_dir),
        "TMPDIR": str(tmp_dir),
    })
    return env


def is_pid_alive(pid: int) -> bool:
    if pid <= 0 or pid == os.getpid():
        return False
    if os.name == "nt":
        try:
            kernel32 = ctypes.windll.kernel32
            handle = kernel32.OpenProcess(0x1000, False, int(pid))
            if not handle:
                return False
            try:
                code = ctypes.c_ulong(0)
                if not kernel32.GetExitCodeProcess(handle, ctypes.byref(code)):
                    return False
                return code.value == 259
            finally:
                kernel32.CloseHandle(handle)
        except (OSError, AttributeError):
            return False
    try:
        os.kill(pid, 0)
        return True
    except OSError:
        return False


def check_rival_daemon(root: Path) -> dict[str, Any] | None:
    hb_path = _state_dir(root) / "heartbeat.json"
    if not hb_path.is_file():
        return None
    try:
        hb = json.loads(hb_path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    if not isinstance(hb, dict) or hb.get("state") in TERMINAL_STATES:
        return None
    pid = int(hb.get("pid") or 0)
    if is_pid_alive(pid):
        return hb
    return None


def classify_tail_failure(stderr_text: str, stdout_text: str) -> tuple[str | None, float | None]:
    """Match rate limits strictly against stderr and stdout tail (never multi-MB full logs)."""
    tail = (stderr_text[-2000:] if stderr_text else "") + "\n" + (stdout_text[-2000:] if stdout_text else "")
    if QUOTA_EXHAUSTED_RE.search(tail):
        return "quota_exhausted", None
    if RATE_LIMIT_RE.search(tail):
        m = RETRY_AFTER_RE.search(tail)
        return "rate_limit", float(m.group(1)) if m else None
    return None, None

def _load_state(root: Path) -> dict[str, Any]:
    path = _state_dir(root) / "state.json"
    default: dict[str, Any] = {
        "completed_keys": [],
        "deferred_keys": [],
        "attempts": {},
        "waves_completed": 0,
        "commits_pushed": [],
        "prs_opened": [],
        "green_no_diff_streak": 0,
    }
    if not path.is_file():
        return default
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
        if isinstance(raw, dict):
            default.update(raw)
    except (OSError, ValueError):
        pass
    return default


def _save_state(root: Path, state: dict[str, Any]) -> None:
    _atomic_write(_state_dir(root) / "state.json", json.dumps(state, indent=2) + "\n")


def _load_roadmap(root: Path) -> list[dict[str, Any]]:
    path = _state_dir(root) / "roadmap_queue.json"
    if not path.is_file():
        return []
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
        return list(data) if isinstance(data, list) else []
    except (OSError, ValueError):
        return []


def _save_roadmap(root: Path, items: list[dict[str, Any]]) -> None:
    _atomic_write(_state_dir(root) / "roadmap_queue.json", json.dumps(items, indent=2) + "\n")


def _wave_fingerprint(tier: str, title: str) -> str:
    return hashlib.sha256(f"{tier}:{title.strip().lower()}".encode("utf-8")).hexdigest()[:16]


def _detect_checks(root: Path, explicit_check: str | None, explicit_fast: str | None) -> tuple[str, str]:
    if explicit_check:
        return explicit_fast or "", explicit_check
    loop_mod = _load_asset("dmb_autoloop_loop", "loop/loop.py")
    if loop_mod is not None:
        try:
            rep = loop_mod.audit_repo(str(root))
            rec = rep.get("recommended") or {}
            fast = explicit_fast or str(rec.get("fast_check") or "")
            chk = str(rec.get("check") or "")
            if chk and chk != "false":
                return fast, chk
        except (OSError, ValueError, RuntimeError):
            pass
    slop = (ASSETS_DIR / "local-ci" / "slop_gate.py").as_posix()
    return explicit_fast or "", f'"{sys.executable.replace(chr(92), "/")}" -B "{slop}" --root . --allow-config-change'


def _run_gate_check(root: Path, fast_check: str, check_cmd: str, env: dict[str, str], timeout: float = 300.0) -> tuple[bool, str, str]:
    if fast_check:
        rc, out, err, timed = _run_cmd(fast_check, root, timeout=min(120.0, timeout), env=env, shell=True)
        if timed or rc != 0:
            return False, "fast_check", ((out + "\n" + err).strip())[-2000:]
    if check_cmd:
        rc, out, err, timed = _run_cmd(check_cmd, root, timeout=timeout, env=env, shell=True)
        if timed or rc != 0:
            return False, "check", ((out + "\n" + err).strip())[-2000:]
    return True, "ok", ""


def _pick_from_discovery(root: Path, skip_keys: set[str]) -> dict[str, Any] | None:
    pt = _load_asset("dmb_autoloop_prompt_tools", "prompt-tools/prompt_tools.py")
    if pt is not None and hasattr(pt, "suggest_prompts"):
        try:
            sug = pt.suggest_prompts(root, limit=0)
            for item in sug.get("suggestions") or []:
                title = str(item.get("title") or "").strip()
                if not title:
                    continue
                key = _wave_fingerprint("HIGHEST_VALUE_DISCOVERY", title)
                if key in skip_keys:
                    continue
                return {
                    "key": key,
                    "tier": "HIGHEST_VALUE_DISCOVERY",
                    "priority": str(item.get("priority") or "P1"),
                    "leverage_score": int(item.get("leverage_score") or 50),
                    "title": title,
                    "prompt": str(item.get("prompt") or title),
                    "files": list(item.get("evidence_files") or item.get("files") or []),
                    "source_ref": f"suggest:{item.get('subsystem', 'repo')}",
                }
        except (OSError, ValueError, RuntimeError):
            pass

    al = _load_asset("dmb_autoloop_agentic", "agentic-loop/agentic_loop.py")
    if al is not None:
        audit = al.run_autopilot_audit(root)
        for rung in audit.get("rungs") or []:
            if rung.get("score") not in ("missing", "partial"):
                continue
            title = f"Close autopilot rung {rung['id']} ({rung['pillar']}): {rung['name']}"
            key = _wave_fingerprint("HIGHEST_VALUE_DISCOVERY", title)
            if key in skip_keys:
                continue
            return {
                "key": key,
                "tier": "HIGHEST_VALUE_DISCOVERY",
                "priority": "P1" if rung["pillar"] in ("P1", "P2") else "P2",
                "leverage_score": 85 - int(rung["id"]),
                "title": title,
                "prompt": f"Implement and verify {title}. Current status: {rung.get('detail', '')}.",
                "files": [],
                "source_ref": f"autopilot-rung:{rung['id']}",
            }
    return None


def select_next_wave(
    root: Path,
    state: dict[str, Any],
    *,
    fast_check: str = "",
    check_cmd: str = "",
    env: dict[str, str] | None = None,
    probe_gates: bool = True,
) -> dict[str, Any] | None:
    """5-tier deterministic priority sensor: Repair -> Steer -> Friction -> Roadmap -> Highest-Value Discovery."""
    skip_keys = set(state.get("completed_keys") or []) | set(state.get("deferred_keys") or [])

    if probe_gates and (fast_check or check_cmd):
        ok, stage, tail = _run_gate_check(root, fast_check, check_cmd, env or build_child_env(root), timeout=180.0)
        if not ok:
            title = f"Repair failing {stage} gate"
            return {
                "key": _wave_fingerprint("REPAIR_BROKEN_GATE", f"{stage}:{tail[:120]}"),
                "tier": "REPAIR_BROKEN_GATE",
                "priority": "P0",
                "title": title,
                "prompt": f"The repository {stage} gate is currently failing. Fix the root cause without weakening tests or checks.\n\nFailure tail:\n{tail}",
                "files": [],
                "source_ref": f"gate:{stage}",
            }

    steer_path = _state_dir(root) / "steer.txt"
    if steer_path.is_file():
        directive = steer_path.read_text(encoding="utf-8", errors="replace").strip()
        if directive:
            title = directive.splitlines()[0][:100]
            return {
                "key": _wave_fingerprint("OPERATOR_STEER", directive),
                "tier": "OPERATOR_STEER",
                "priority": "P0",
                "title": title,
                "prompt": directive,
                "files": [],
                "source_ref": "steer.txt",
            }

    al = _load_asset("dmb_autoloop_agentic", "agentic-loop/agentic_loop.py")
    if al is not None:
        sweep = al.friction_sweep(root)
        for item in sweep.get("next_batch") or []:
            fid = str(item.get("id") or "")
            key = _wave_fingerprint("FRICTION_SWEEP", fid)
            if key in skip_keys:
                continue
            return {
                "key": key,
                "tier": "FRICTION_SWEEP",
                "priority": str(item.get("priority") or "P1"),
                "title": f"Fix friction {fid}: {item['title']}",
                "prompt": f"Resolve durable workflow friction {fid} ({item['title']}). Cost: {item.get('cost', '')}. Files: {', '.join(item.get('files') or [])}.",
                "files": list(item.get("files") or []),
                "source_ref": f"friction:{fid}",
                "friction_id": fid,
            }

    roadmap = _load_roadmap(root)
    pending = [
        r for r in roadmap
        if isinstance(r, dict)
        and r.get("status", "pending") == "pending"
        and not r.get("needs_decision")
        and _wave_fingerprint("ROADMAP_QUEUE", str(r.get("id") or r.get("title") or "")) not in skip_keys
    ]
    pending.sort(key=lambda r: PRIORITY_ORDER.get(str(r.get("priority", "P1")).upper(), 9))
    if pending:
        chosen = pending[0]
        wid = str(chosen.get("id") or chosen.get("title"))
        return {
            "key": _wave_fingerprint("ROADMAP_QUEUE", wid),
            "tier": "ROADMAP_QUEUE",
            "priority": str(chosen.get("priority") or "P1").upper(),
            "title": str(chosen.get("title") or wid),
            "prompt": str(chosen.get("prompt") or chosen.get("title") or wid),
            "files": list(chosen.get("files") or []),
            "door": str(chosen.get("door") or "two-way"),
            "source_ref": f"roadmap:{wid}",
            "roadmap_id": wid,
        }

    return _pick_from_discovery(root, skip_keys)


def route_wave(root: Path, wave: dict[str, Any]) -> dict[str, Any]:
    """Auto-route a selected wave via autoroute.py + agentic_loop.py primitives classify."""
    ar = _load_asset("dmb_autoloop_autoroute", "autoroute/autoroute.py")
    al = _load_asset("dmb_autoloop_agentic", "agentic-loop/agentic_loop.py")
    text = f"{wave['title']}\n{wave['prompt']}"
    signals: list[str] = []
    ref_skills: list[str] = []
    sensitive = False
    if ar is not None:
        signals = list(ar.detect_specialized_signals(text))
        ref_skills = list(ar.detect_expected_reference_skills(text))
        sensitive = bool(ar.SENSITIVE_RE.search(text))

    mode = "bug-fix" if wave["tier"] in ("REPAIR_BROKEN_GATE", "FRICTION_SWEEP") else (signals[0] if signals else "feature")
    cls = al.classify_primitives(root, explicit_files=wave.get("files") or []) if al is not None else {
        "rollup": "composes", "risk": "low", "recommended_door": "two-way", "touched": [], "adrs_to_read": [],
    }
    risk = "high" if (sensitive or cls.get("risk") == "high" or wave.get("door") == "one-way") else str(cls.get("risk") or "low")
    door = "one-way" if risk == "high" else str(wave.get("door") or cls.get("recommended_door") or "two-way")
    return {
        "mode": mode,
        "signals": signals,
        "reference_skills": ref_skills,
        "touched_primitives": [t["id"] for t in (cls.get("touched") or [])],
        "adrs_to_read": list(cls.get("adrs_to_read") or []),
        "risk": risk,
        "door": door,
    }


def build_wave_prompt(
    root: Path,
    wave: dict[str, Any],
    route: dict[str, Any],
    *,
    wave_num: int,
    check_cmd: str,
    fast_check: str,
    remaining_minutes: float,
    retry_tail: str = "",
) -> str:
    spec_script = (ASSETS_DIR / "spec-rubric" / "spec_rubric.py").as_posix()
    loop_script = (ASSETS_DIR / "agentic-loop" / "agentic_loop.py").as_posix()
    adrs = ", ".join(route["adrs_to_read"]) if route["adrs_to_read"] else "none"
    prims = ", ".join(route["touched_primitives"]) if route["touched_primitives"] else "check .deepmodebot/primitives.yaml"
    skills = ", ".join(route["reference_skills"]) if route["reference_skills"] else "none"
    lines = [
        f"# Autonomous Closed-Loop Wave #{wave_num} ({wave['tier']} · {wave['priority']})",
        f"- **Task:** {wave['title']}",
        f"- **Auto-routed mode:** `{route['mode']}` | **Signals:** `{route['signals']}` | **Reference skills:** `{skills}`",
        f"- **Risk / Door:** `risk={route['risk']}` / `door={route['door']}` | **Primitives:** `{prims}` | **ADRs to read first:** `{adrs}`",
        f"- **Remaining 5h window:** {remaining_minutes:.1f} min",
        "",
        "## Objective",
        wave["prompt"],
        "",
        "## Mandatory Closed-Loop Execution Contract",
        f'1. Lock deliverables first via `python -B "{spec_script}" init --root . --slug auto-w{wave_num} --title "{wave["title"][:60]}" --spec "S1|...|cmd:..."`.',
        "2. Reuse existing primitives in `.deepmodebot/primitives.yaml` and read every linked ADR before modifying them.",
        f"3. Implement the smallest complete root-cause fix + real behavioral test. Run fast check (`{fast_check or 'n/a'}`) and full check (`{check_cmd}`) until exit 0.",
        "4. Do one simplify pass before finishing (remove dead code, narration comments, and unnecessary wrappers; keep test expectations honest).",
        f'5. Prove every spec to 100 (`spec_rubric.py verify` + `reverify-all`) and file durable workflow friction via `python -B "{loop_script}" friction file ...` OR `friction none --checked "..."`.',
        "6. Do NOT push or merge yourself — stop cleanly once verified so the outer 5-hour daemon runs final gates, commits, pushes, and dispatches the next highest-value wave.",
    ]
    if retry_tail:
        lines += ["", "## Previous Attempt Failure Tail (fix this root cause)", "```", retry_tail[-1500:], "```"]
    return "\n".join(lines) + "\n"


def resolve_harness(requested: str) -> str:
    if requested != "auto":
        return requested
    for cand in ("agy", "claude", "codex", "omp"):
        if shutil.which(cand):
            return cand
    return "claude"


def _unquote_tok(tok: str) -> str:
    return tok[1:-1] if len(tok) >= 2 and tok[0] == tok[-1] and tok[0] in ("'", '"') else tok


def build_harness_cmd(harness: str, extra_args: str = "", custom_cmd: str = "") -> list[str]:
    if custom_cmd:
        return [_unquote_tok(t) for t in shlex.split(custom_cmd, posix=(os.name != "nt"))]
    extra = [_unquote_tok(t) for t in shlex.split(extra_args, posix=(os.name != "nt"))] if extra_args else []
    if harness == "agy":
        cmd = ["agy", "-p", "--dangerously-skip-permissions", *extra]
    elif harness == "claude":
        cmd = ["claude", "-p", "--permission-mode", "acceptEdits", *extra]
    elif harness == "codex":
        cmd = ["codex", "exec", "--sandbox", "workspace-write", *extra, "-"]
    elif harness == "omp":
        cmd = ["omp", "-p", "--no-title", *extra]
    else:
        raise ValueError(f"unsupported harness {harness!r}; use auto, agy, claude, codex, or omp")
    exe = shutil.which(cmd[0])
    if not exe:
        raise FileNotFoundError(f"harness `{cmd[0]}` is not on PATH")
    return [exe, *cmd[1:]]


def _git_head(root: Path) -> str:
    rc, out, _, _ = _run_cmd(["git", "rev-parse", "HEAD"], root, timeout=15)
    return out.strip() if rc == 0 else ""


def _git_status_files(root: Path) -> tuple[set[str], set[str]]:
    rc, out, _, _ = _run_cmd(["git", "status", "--porcelain"], root, timeout=15)
    tracked: set[str] = set()
    untracked: set[str] = set()
    if rc != 0:
        return tracked, untracked
    for ln in out.splitlines():
        if len(ln) < 4:
            continue
        code, rel = ln[:2], ln[3:].strip().strip('"')
        if rel.startswith(".scratch/") or rel == ".scratch":
            continue
        if code == "??":
            untracked.add(rel)
        else:
            tracked.add(rel)
    return tracked, untracked


def _rollback_wave(root: Path, pre_untracked: set[str], pre_head: str = "") -> None:
    if pre_head and _git_head(root) != pre_head:
        _run_cmd(["git", "reset", "--hard", pre_head], root, timeout=20)
    _run_cmd(["git", "checkout", "--", "."], root, timeout=20)
    _, cur_untracked = _git_status_files(root)
    for rel in sorted(cur_untracked - pre_untracked):
        p = root / rel
        if p.is_file() or p.is_symlink():
            p.unlink(missing_ok=True)
        elif p.is_dir():
            shutil.rmtree(p, ignore_errors=True)

def _ensure_safe_branch(root: Path, requested_branch: str | None, allow_default: bool) -> str:
    rc, out, _, _ = _run_cmd(["git", "rev-parse", "--abbrev-ref", "HEAD"], root, timeout=15)
    current = out.strip() if rc == 0 else "main"
    if requested_branch and requested_branch != current:
        chk_rc, _, _, _ = _run_cmd(["git", "rev-parse", "--verify", requested_branch], root, timeout=15)
        cmd = ["git", "checkout", requested_branch] if chk_rc == 0 else ["git", "checkout", "-b", requested_branch]
        c_rc, _, c_err, _ = _run_cmd(cmd, root, timeout=20)
        if c_rc != 0:
            raise RuntimeError(f"failed switching to branch {requested_branch}: {c_err.strip()}")
        return requested_branch
    if current in DEFAULT_BRANCHES and not allow_default:
        auto_branch = f"autoloop/{time.strftime('%Y%m%d-%H%M')}"
        c_rc, _, c_err, _ = _run_cmd(["git", "checkout", "-b", auto_branch], root, timeout=20)
        if c_rc != 0:
            raise RuntimeError(f"failed creating safe branch {auto_branch}: {c_err.strip()}")
        return auto_branch
    return current


def _verify_all_gates(root: Path, fast_check: str, check_cmd: str, env: dict[str, str]) -> tuple[bool, str, str]:
    ok, stage, tail = _run_gate_check(root, fast_check, check_cmd, env, timeout=300.0)
    if not ok:
        return False, stage, tail

    slop = _load_asset("dmb_autoloop_slop", "local-ci/slop_gate.py")
    if slop is not None:
        s_rc, s_out, s_err, _ = _run_cmd(
            [sys.executable, "-B", str(ASSETS_DIR / "local-ci" / "slop_gate.py"), "--root", str(root), "--allow-config-change", "--json"],
            root, timeout=90.0, env=env,
        )
        if s_rc != 0:
            return False, "slop_gate", (s_out + "\n" + s_err).strip()[-2000:]

    al = _load_asset("dmb_autoloop_agentic", "agentic-loop/agentic_loop.py")
    if al is not None:
        if al.find_primitives_file(root):
            pr = al.check_primitives(root)
            if not pr["ok"]:
                return False, "primitives_check", "; ".join(pr["errors"][:5])
        if al.find_adr_dirs(root):
            ar = al.check_adrs(root)
            if not ar["ok"]:
                return False, "adr_check", "; ".join(ar["errors"][:5])
        orphans = al.check_orphan_cleanup_todos(root)
        if orphans:
            return False, "orphan_cleanup_todo", "; ".join(orphans[:3])
    return True, "ok", ""


def _commit_and_push_wave(
    root: Path,
    wave: dict[str, Any],
    route: dict[str, Any],
    branch: str,
    *,
    auto_push: bool,
    auto_pr: bool,
    auto_merge_low: bool,
    check_cmd: str,
    env: dict[str, str],
) -> dict[str, Any]:
    prefix = "fix" if wave["tier"] in ("REPAIR_BROKEN_GATE", "FRICTION_SWEEP") else "feat"
    clean_title = re.sub(r"[^A-Za-z0-9 _:/-]", "", wave["title"]).strip()[:72]
    commit_msg = f"{prefix}(autoloop): {clean_title}"

    dirty_tracked, dirty_untracked = _git_status_files(root)
    if dirty_tracked or dirty_untracked:
        _run_cmd(["git", "add", "-A", "--", ".", ":!.scratch"], root, timeout=20, env=env)
        _run_cmd(["git", "reset", "-q", "HEAD", "--", ".scratch"], root, timeout=15, env=env)
        rc, out, err, _ = _run_cmd(["git", "commit", "-m", commit_msg], root, timeout=30, env=env)
        if rc != 0:
            return {"committed": False, "error": (err or out).strip()[-400:]}
    _, sha_out, _, _ = _run_cmd(["git", "rev-parse", "--short", "HEAD"], root, timeout=10, env=env)
    sha = sha_out.strip()
    receipt: dict[str, Any] = {"committed": True, "sha": sha, "branch": branch, "pushed": False, "pr_url": ""}
    if auto_push:
        p_rc, p_out, p_err, _ = _run_cmd(["git", "push", "-u", "origin", branch], root, timeout=60, env=env)
        receipt["pushed"] = p_rc == 0
        if p_rc != 0:
            receipt["push_error"] = (p_err or p_out).strip()[-400:]
            return receipt

    if auto_pr and receipt["pushed"] and shutil.which("gh"):
        al = _load_asset("dmb_autoloop_agentic", "agentic-loop/agentic_loop.py")
        cls = al.classify_primitives(root) if al is not None else {"risk": route["risk"], "recommended_door": route["door"], "recap_markdown": "## System recap\nRisk: low\nTouches: none (composes)"}
        pr_door = "one-way" if (route["door"] == "one-way" or cls["recommended_door"] == "one-way") else "two-way"
        pr_risk = "high" if pr_door == "one-way" else cls["risk"]
        body = (
            f"## Intent\n{wave['title']}\n\nDoor: {pr_door}\nCleanup: none\n\n"
            f"## Why\nAutonomous 5-hour closed-loop wave ({wave['tier']} · {wave['priority']}).\n\n"
            f"## Testing\n- Verified via `{check_cmd}` + `slop_gate.py` + primitives/ADR checks at `{sha}`; test expectations audited.\n\n"
            + cls["recap_markdown"] + "\n"
        )
        bf = _state_dir(root) / f"pr-{sha}.md"
        _atomic_write(bf, body)
        v_rc, v_out, _, _ = _run_cmd(["gh", "pr", "view", branch, "--json", "url,number"], root, timeout=20, env=env)
        if v_rc == 0 and v_out.strip():
            pr_info = json.loads(v_out)
            receipt["pr_url"] = pr_info.get("url", "")
            _run_cmd(["gh", "pr", "edit", str(pr_info.get("number")), "--body-file", str(bf)], root, timeout=25, env=env)
        else:
            c_rc, c_out, _, _ = _run_cmd(
                ["gh", "pr", "create", "--head", branch, "--title", commit_msg, "--body-file", str(bf)],
                root, timeout=30, env=env,
            )
            if c_rc == 0:
                receipt["pr_url"] = c_out.strip().splitlines()[-1].strip()
        if auto_merge_low and receipt["pr_url"] and pr_door == "two-way" and pr_risk == "low":
            _run_cmd(
                [sys.executable, "-B", str(ASSETS_DIR / "agentic-loop" / "agentic_loop.py"),
                 "ship-tick", "--root", str(root), "--pr", receipt["pr_url"], "--risk", "low", "--door", "two-way", "--merge", "--json"],
                root, timeout=45, env=env,
            )
    return receipt


def _write_observability(
    root: Path,
    *,
    run_state: str,
    deadline_epoch: float,
    started_epoch: float,
    branch: str,
    harness: str,
    wave_num: int,
    active_wave: dict[str, Any] | None,
    state: dict[str, Any],
) -> None:
    now = time.time()
    rem_sec = max(0.0, deadline_epoch - now)
    hb = {
        "pid": os.getpid(),
        "state": run_state,
        "updated_utc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(now)),
        "started_epoch": round(started_epoch, 2),
        "deadline_epoch": round(deadline_epoch, 2),
        "remaining_minutes": round(rem_sec / 60.0, 1),
        "branch": branch,
        "harness": harness,
        "wave_num": wave_num,
        "active_wave": active_wave["title"] if active_wave else "",
        "waves_completed": state["waves_completed"],
        "commits_pushed": len(state["commits_pushed"]),
        "deferred_count": len(state["deferred_keys"]),
    }
    _atomic_write(_state_dir(root) / "heartbeat.json", json.dumps(hb, indent=2) + "\n")
    status_md = "\n".join([
        "# Deepmodebot 5-Hour Autonomous Closed Loop",
        "",
        f"- **State:** `{run_state}` | **PID:** `{os.getpid()}` | **Harness:** `{harness}` | **Branch:** `{branch}`",
        f"- **Remaining:** `{hb['remaining_minutes']} min` | **Waves completed:** `{state['waves_completed']}` | **Pushed commits:** `{len(state['commits_pushed'])}` | **Deferred:** `{len(state['deferred_keys'])}`",
        f"- **Active wave:** {active_wave['title'] if active_wave else 'none'}",
        "",
    ])
    _atomic_write(_state_dir(root) / "STATUS.md", status_md)


def _mark_wave_done(root: Path, wave: dict[str, Any], state: dict[str, Any]) -> None:
    if wave["key"] not in state["completed_keys"] and wave["tier"] != "REPAIR_BROKEN_GATE":
        state["completed_keys"].append(wave["key"])
    state["waves_completed"] += 1
    state["green_no_diff_streak"] = 0
    if wave["tier"] == "OPERATOR_STEER":
        (_state_dir(root) / "steer.txt").unlink(missing_ok=True)
    elif wave["tier"] == "FRICTION_SWEEP" and wave.get("friction_id"):
        al = _load_asset("dmb_autoloop_agentic", "agentic-loop/agentic_loop.py")
        if al is not None:
            try:
                al.friction_resolve(root, wave["friction_id"], "Resolved and verified by autonomous 5h loop")
            except (ValueError, OSError):
                pass
    elif wave["tier"] == "ROADMAP_QUEUE" and wave.get("roadmap_id"):
        items = _load_roadmap(root)
        for it in items:
            if str(it.get("id") or it.get("title")) == wave["roadmap_id"]:
                it["status"] = "completed"
        _save_roadmap(root, items)
    al = _load_asset("dmb_autoloop_agentic", "agentic-loop/agentic_loop.py")
    if al is not None:
        sid = f"autoloop-{wave['key']}"
        if not al.friction_check(root, sid)["recorded"]:
            try:
                al.friction_none(root, f"Autonomous wave {wave['title'][:60]} passed all gates with zero unfiled friction.", sid)
            except (ValueError, OSError):
                pass


def _defer_wave(root: Path, wave: dict[str, Any], state: dict[str, Any], reason: str) -> None:
    if wave["key"] not in state["deferred_keys"]:
        state["deferred_keys"].append(wave["key"])
    if wave["tier"] == "OPERATOR_STEER":
        (_state_dir(root) / "steer.txt").unlink(missing_ok=True)
    if wave["tier"] == "ROADMAP_QUEUE" and wave.get("roadmap_id"):
        items = _load_roadmap(root)
        for it in items:
            if str(it.get("id") or it.get("title")) == wave["roadmap_id"]:
                it["status"] = "deferred_after_retry"
                it["defer_reason"] = reason[:200]
        _save_roadmap(root, items)
    al = _load_asset("dmb_autoloop_agentic", "agentic-loop/agentic_loop.py")
    if al is not None:
        try:
            al.friction_file(
                root,
                title=f"Autoloop deferred: {wave['title'][:64]}",
                what=f"Wave failed 2 consecutive attempts and was rolled back: {reason[:240]}",
                wanted="Wave completes cleanly inside one autonomous slot",
                repro=f"deepmodebot autoloop plan --root . ({wave['source_ref']})",
                cost="2 autonomous wave retries",
                investigation=reason[:300],
                files=wave.get("files") or [],
                priority="P1",
                needs_decision=True,
                session_id=f"autoloop-{wave['key']}",
            )
        except (ValueError, OSError):
            pass

def _record_history(root: Path, wave_num: int, wave: dict[str, Any], route: dict[str, Any], outcome: str, detail: dict[str, Any]) -> None:
    _append_jsonl(_state_dir(root) / "history.jsonl", {
        "ts": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "wave": wave_num,
        "tier": wave["tier"],
        "priority": wave["priority"],
        "title": wave["title"],
        "mode": route["mode"],
        "risk": route["risk"],
        "door": route["door"],
        "outcome": outcome,
        **detail,
    })


def _execute_wave(
    root: Path,
    args: argparse.Namespace,
    *,
    wave: dict[str, Any],
    route: dict[str, Any],
    wave_num: int,
    attempts: int,
    prompt_text: str,
    extra_args: str,
    branch: str,
    harness: str,
    fast_check: str,
    check_cmd: str,
    env: dict[str, str],
    deadline: float,
    started: float,
    state: dict[str, Any],
    retry_tails: dict[str, str],
    snap_head: str,
    snap_untracked: set[str],
) -> str:
    """Execute one wave: invoke harness, verify gates, rollback/defer on repeated failure, or commit+push."""
    _write_observability(
        root, run_state="running_wave", deadline_epoch=deadline, started_epoch=started,
        branch=branch, harness=harness, wave_num=wave_num, active_wave=wave, state=state,
    )
    pre_head = _git_head(root)
    pre_tracked, pre_untracked = _git_status_files(root)
    cmd = build_harness_cmd(harness, extra_args=extra_args, custom_cmd=args.harness_cmd)
    wave_timeout = min(float(args.wave_minutes) * 60.0, max(10.0, deadline - time.time()))
    wave_log_dir = _state_dir(root) / "runs" / f"wave_{wave_num:03d}_{wave['key'][:8]}"
    _atomic_write(wave_log_dir / "prompt.md", prompt_text)

    h_rc, h_out, h_err, h_timed = _run_cmd(cmd, root, timeout=wave_timeout, env=env, stdin_text=prompt_text)
    _atomic_write(wave_log_dir / "stdout.log", h_out)
    _atomic_write(wave_log_dir / "stderr.log", h_err)

    if h_rc != 0 and not h_timed:
        fail_kind, retry_after = classify_tail_failure(h_err, h_out)
        if fail_kind == "rate_limit":
            wait_s = min(retry_after or max(30.0, float(args.cooldown)), max(1.0, deadline - time.time()))
            _record_history(root, wave_num, wave, route, "rate_limited", {"wait_seconds": wait_s})
            time.sleep(wait_s)
            state["attempts"][wave["key"]] = max(0, attempts - 1)
            _save_state(root, state)
            return "retry"
        if fail_kind == "quota_exhausted" and not (args.fallback_args and extra_args != args.fallback_args):
            _record_history(root, wave_num, wave, route, "quota_exhausted", {})
            _write_observability(
                root, run_state="quota_exhausted", deadline_epoch=deadline, started_epoch=started,
                branch=branch, harness=harness, wave_num=wave_num, active_wave=wave, state=state,
            )
            return "break"

    post_head = _git_head(root)
    post_tracked, post_untracked = _git_status_files(root)
    committed_by_harness = bool(pre_head and post_head and pre_head != post_head)
    progressed = committed_by_harness or bool((post_tracked - pre_tracked) or (post_untracked - pre_untracked) or post_tracked or post_untracked)
    gates_ok, failed_stage, gate_tail = _verify_all_gates(root, fast_check, check_cmd, env)

    if not gates_ok or (not progressed and wave["tier"] != "REPAIR_BROKEN_GATE"):
        reason = f"{failed_stage}: {gate_tail}" if not gates_ok else "no_file_changes_produced"
        retry_tails[wave["key"]] = reason
        if attempts >= 2:
            _rollback_wave(root, snap_untracked, pre_head=snap_head)
            _defer_wave(root, wave, state, reason)
            _record_history(root, wave_num, wave, route, "deferred_after_retry", {"reason": reason[:300]})
            _save_state(root, state)
            return "deferred"
        _record_history(root, wave_num, wave, route, "retry_scheduled", {"reason": reason[:300]})
        _save_state(root, state)
        return "retry"

    if progressed:
        ship = _commit_and_push_wave(
            root, wave, route, branch, auto_push=args.auto_push, auto_pr=args.auto_pr,
            auto_merge_low=args.auto_merge_low, check_cmd=check_cmd, env=env,
        )
        if ship.get("pushed"):
            state["commits_pushed"].append(ship["sha"])
        if ship.get("pr_url"):
            state["prs_opened"].append(ship["pr_url"])
    else:
        ship = {"committed": False, "pushed": False}

    _mark_wave_done(root, wave, state)
    _save_state(root, state)
    _record_history(root, wave_num, wave, route, "completed", ship)
    return "ok"


def run_autoloop(args: argparse.Namespace) -> int:
    root = Path(args.root).resolve()
    rival = check_rival_daemon(root)
    if rival is not None and not args.dry_run:
        msg = {"ok": False, "error": f"rival autoloop PID {rival['pid']} is still active (state={rival.get('state')})"}
        print(json.dumps(msg) if args.json else msg["error"], file=sys.stderr)
        return 1

    env = build_child_env(root)
    fast_check, check_cmd = _detect_checks(root, args.check, args.fast_check)
    harness = resolve_harness(args.harness)
    started = time.time()
    deadline = float(args.deadline_epoch) if args.deadline_epoch else (started + float(args.hours) * 3600.0)
    state = _load_state(root)
    branch = _ensure_safe_branch(root, args.branch, args.allow_default_branch) if not args.dry_run else (args.branch or "autoloop-dry-run")

    wave_num = 0
    retry_tails: dict[str, str] = {}
    retry_snapshots: dict[str, tuple[str, set[str]]] = {}
    pending_retry: dict[str, Any] | None = None
    stop_sentinel = _state_dir(root) / "STOP"

    while True:
        if stop_sentinel.exists():
            _write_observability(root, run_state="stopped_by_operator", deadline_epoch=deadline, started_epoch=started, branch=branch, harness=harness, wave_num=wave_num, active_wave=None, state=state)
            break
        remaining = deadline - time.time()
        if remaining <= 0:
            _write_observability(root, run_state="completed_window", deadline_epoch=deadline, started_epoch=started, branch=branch, harness=harness, wave_num=wave_num, active_wave=None, state=state)
            break
        if args.max_waves and wave_num >= args.max_waves:
            _write_observability(root, run_state="completed_max_waves", deadline_epoch=deadline, started_epoch=started, branch=branch, harness=harness, wave_num=wave_num, active_wave=None, state=state)
            break

        if pending_retry is not None:
            wave = pending_retry
            pending_retry = None
        else:
            wave = select_next_wave(root, state, fast_check=fast_check, check_cmd=check_cmd, env=env, probe_gates=not args.dry_run)
        if wave is None:
            _write_observability(root, run_state="idle_all_clean", deadline_epoch=deadline, started_epoch=started, branch=branch, harness=harness, wave_num=wave_num, active_wave=None, state=state)
            break

        wave_num += 1
        route = route_wave(root, wave)
        attempts = int(state["attempts"].get(wave["key"], 0)) + 1
        state["attempts"][wave["key"]] = attempts
        extra_args = args.fallback_args if (attempts > 1 and args.fallback_args) else args.harness_args
        prompt_text = build_wave_prompt(
            root, wave, route, wave_num=wave_num, check_cmd=check_cmd, fast_check=fast_check,
            remaining_minutes=remaining / 60.0, retry_tail=retry_tails.get(wave["key"], ""),
        )

        if args.dry_run:
            cmd = build_harness_cmd(harness, extra_args=extra_args, custom_cmd=args.harness_cmd)
            out = {"ok": True, "dry_run": True, "branch": branch, "harness": harness, "cmd": cmd, "wave": wave, "route": route, "check_cmd": check_cmd}
            print(json.dumps(out, indent=2) if args.json else f"dry-run wave #{wave_num}: [{wave['tier']}] {wave['title']} -> mode={route['mode']} risk={route['risk']}")
            return 0

        if wave["key"] not in retry_snapshots:
            retry_snapshots[wave["key"]] = (_git_head(root), _git_status_files(root)[1])
        snap_head, snap_untracked = retry_snapshots[wave["key"]]

        step_res = _execute_wave(
            root, args, wave=wave, route=route, wave_num=wave_num, attempts=attempts, prompt_text=prompt_text,
            extra_args=extra_args, branch=branch, harness=harness, fast_check=fast_check, check_cmd=check_cmd,
            env=env, deadline=deadline, started=started, state=state, retry_tails=retry_tails,
            snap_head=snap_head, snap_untracked=snap_untracked,
        )
        if step_res == "break":
            break
        if step_res == "retry":
            pending_retry = wave
            continue
        retry_snapshots.pop(wave["key"], None)
        if step_res == "ok" and args.cooldown > 0 and (deadline - time.time()) > args.cooldown:
            time.sleep(min(float(args.cooldown), max(0.0, deadline - time.time())))

    _save_state(root, state)
    summary = {
        "ok": True,
        "branch": branch,
        "waves_completed": state["waves_completed"],
        "commits_pushed": state["commits_pushed"],
        "prs_opened": state["prs_opened"],
        "deferred_count": len(state["deferred_keys"]),
    }
    print(json.dumps(summary, indent=2) if args.json else f"autoloop finished: {state['waves_completed']} wave(s), {len(state['commits_pushed'])} push(es)")
    return 0


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description="deepmodebot 5-hour autonomous closed-loop engine")
    sub = p.add_subparsers(dest="action", required=True)

    r = sub.add_parser("run", help="Run autonomous closed-loop daemon across a wall-clock window")
    r.add_argument("--root", default=".")
    r.add_argument("--hours", type=float, default=5.0)
    r.add_argument("--deadline-epoch", type=float, default=None)
    r.add_argument("--harness", choices=("auto", "agy", "claude", "codex", "omp"), default="auto")
    r.add_argument("--harness-args", default="")
    r.add_argument("--fallback-args", default="")
    r.add_argument("--harness-cmd", default="")
    r.add_argument("--wave-minutes", type=float, default=30.0)
    r.add_argument("--max-waves", type=int, default=0)
    r.add_argument("--check", default=None)
    r.add_argument("--fast-check", default=None)
    r.add_argument("--branch", default=None)
    r.add_argument("--auto-push", action="store_true")
    r.add_argument("--auto-pr", action="store_true")
    r.add_argument("--auto-merge-low", action="store_true")
    r.add_argument("--allow-default-branch", action="store_true")
    r.add_argument("--cooldown", type=float, default=5.0)
    r.add_argument("--dry-run", action="store_true")
    r.add_argument("--json", action="store_true")

    pl = sub.add_parser("plan", help="Preview next highest-value wave and its auto-routed plan")
    pl.add_argument("--root", default=".")
    pl.add_argument("--check", default=None)
    pl.add_argument("--fast-check", default=None)
    pl.add_argument("--no-probe-gates", action="store_true")
    pl.add_argument("--json", action="store_true")

    st = sub.add_parser("status", help="Inspect live heartbeat, queue, and completed waves")
    st.add_argument("--root", default=".")
    st.add_argument("--json", action="store_true")

    sr = sub.add_parser("steer", help="Write Priority-1 operator directive for the next wave")
    sr.add_argument("directive")
    sr.add_argument("--root", default=".")

    qa = sub.add_parser("queue-add", help="Append a wave to .scratch/autoloop/roadmap_queue.json")
    qa.add_argument("--root", default=".")
    qa.add_argument("--title", required=True)
    qa.add_argument("--prompt", required=True)
    qa.add_argument("--priority", choices=("P0", "P1", "P2", "P3"), default="P1")
    qa.add_argument("--door", choices=("two-way", "one-way"), default="two-way")
    qa.add_argument("--files", nargs="*", default=[])
    qa.add_argument("--json", action="store_true")

    sp = sub.add_parser("stop", help="Write STOP sentinel for graceful daemon shutdown")
    sp.add_argument("--root", default=".")

    return p


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    root = Path(args.root).resolve()
    if args.action == "run":
        return run_autoloop(args)
    if args.action == "plan":
        fast, chk = _detect_checks(root, args.check, args.fast_check)
        wave = select_next_wave(root, _load_state(root), fast_check=fast, check_cmd=chk, probe_gates=not args.no_probe_gates)
        route = route_wave(root, wave) if wave else None
        payload = {"ok": True, "wave": wave, "route": route, "check_cmd": chk, "fast_check": fast}
        print(json.dumps(payload, indent=2) if args.json else f"next wave: {wave['title'] if wave else 'none (all clean)'}")
        return 0
    if args.action == "status":
        hb_path = _state_dir(root) / "heartbeat.json"
        hb = json.loads(hb_path.read_text(encoding="utf-8")) if hb_path.is_file() else {}
        payload = {"ok": True, "heartbeat": hb, "state": _load_state(root), "roadmap_count": len(_load_roadmap(root))}
        print(json.dumps(payload, indent=2) if args.json else json.dumps(payload))
        return 0
    if args.action == "steer":
        _atomic_write(_state_dir(root) / "steer.txt", args.directive.strip() + "\n")
        print(f"wrote operator steer directive to {_state_dir(root) / 'steer.txt'}")
        return 0
    if args.action == "queue-add":
        items = _load_roadmap(root)
        entry = {
            "id": f"W{len(items) + 1:02d}",
            "title": args.title,
            "prompt": args.prompt,
            "priority": args.priority,
            "door": args.door,
            "files": args.files,
            "status": "pending",
        }
        items.append(entry)
        _save_roadmap(root, items)
        print(json.dumps({"ok": True, "entry": entry}) if args.json else f"queued {entry['id']}: {entry['title']}")
        return 0
    if args.action == "stop":
        _atomic_write(_state_dir(root) / "STOP", f"requested_utc={time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())}\n")
        print(f"wrote STOP sentinel to {_state_dir(root) / 'STOP'}")
        return 0
    return 0


if __name__ == "__main__":
    sys.exit(main())
