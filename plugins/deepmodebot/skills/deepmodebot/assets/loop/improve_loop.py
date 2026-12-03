#!/usr/bin/env python3
"""3-stage project improvement controller and deterministic-to-prompt guardrail bridge for loop.py."""

from __future__ import annotations

from collections import Counter
import importlib.util
import os
from pathlib import Path
import sys

sys.dont_write_bytecode = True

IMPROVE_STAGES = ("audit_and_build", "critique_and_harden", "simplify_and_prove")

STAGE_DIRECTIVES = {
    "audit_and_build": (
        "3-LOOP IMPROVEMENT — STAGE 1 OF 3 (AUDIT & BUILD, cycle {cycle}/{cycles}):\n"
        "- Baseline passing tests do NOT finish this run. You must deliver a real, measurable improvement.\n"
        "- Select the highest-leverage verified defect or gap from the Project Audit below (or fix failing checks first).\n"
        "- Fix the root cause across code and/or non-code files and add or strengthen a behavioral test or check.\n"
        "- Zero-file or plan-only turns fail Stage 1 (`AI005`).\n"
    ),
    "critique_and_harden": (
        "3-LOOP IMPROVEMENT — STAGE 2 OF 3 (CRITIQUE & HARDEN, cycle {cycle}/{cycles}):\n"
        "- Review Stage 1's diff (`{changed_summary}`) as an adversarial engineer.\n"
        "- Satisfy every triggered Guardrail Prompt from code and non-code linters.\n"
        "- Harden boundary validation, error paths, resource cleanup, and non-tautological assertions (`AI011`-`AI019`).\n"
        "- Sync any affected docs, specs, or configs (`AI081`-`AI088`) without weakening any existing check.\n"
    ),
    "simplify_and_prove": (
        "3-LOOP IMPROVEMENT — STAGE 3 OF 3 (SIMPLIFY & PROVE, cycle {cycle}/{cycles}):\n"
        "- Subtract accidental complexity, single-caller pass-throughs, dead shims, and narration comments (`AI039`-`AI045`).\n"
        "- Audit changed docs, comments, and working plan against `AI001`-`AI010` (zero unbacked 100% claims or unrun check claims).\n"
        "- Preserve the verified Stage 1-2 improvement (reverting back to baseline fails Stage 3) and leave all gates green.\n"
    ),
}


def load_guardrails_mod():
    name = "dmb_loop_guardrails"
    if name in sys.modules:
        return sys.modules[name]
    path = Path(__file__).resolve().parent.parent / "guardrails" / "guardrails.py"
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules[name] = mod
    spec.loader.exec_module(mod)
    return mod


def _load_optional_asset(mod_name: str, rel_path: str):
    if mod_name in sys.modules:
        return sys.modules[mod_name]
    path = Path(__file__).resolve().parent.parent / rel_path
    if not path.is_file():
        return None
    spec = importlib.util.spec_from_file_location(mod_name, path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules[mod_name] = mod
    spec.loader.exec_module(mod)
    return mod


def _norm_rel(raw: str) -> str:
    s = str(raw or "").strip().replace("\\", "/")
    while s.startswith("./"):
        s = s[2:]
    return s.lstrip("/")


def _is_skipped(rel: str, skip: set[str] | tuple[str, ...]) -> bool:
    norm = _norm_rel(rel)
    for item in skip:
        clean = _norm_rel(str(item)).rstrip("/")
        if clean and (norm == clean or norm.startswith(clean + "/")):
            return True
    return False


def scan_repo_guardrail_items(root: str, skip=()) -> list[dict]:
    gm = load_guardrails_mod()
    res = gm.scan_guardrails(Path(root), all_files=True, run_linters=False)
    return [
        f for f in res["findings"]
        if f.get("severity") in ("P0", "P1") and not _is_skipped(str(f.get("file", "")), skip)
    ]



def scan_diff_guardrail_items(root: str, skip=()) -> list[dict]:
    gm = load_guardrails_mod()
    res = gm.scan_guardrails(Path(root), run_linters=False)
    return [
        f for f in res["findings"]
        if f.get("severity") in ("P0", "P1") and not _is_skipped(str(f.get("file", "")), skip)
    ]

def guardrail_counts(items: list[dict]) -> Counter:
    return Counter((f["file"], f["guardrail_id"], f["rule"]) for f in items)


def diff_new_guardrail_items(current: list[dict], baseline: Counter) -> list[dict]:
    rem = Counter(baseline)
    added: list[dict] = []
    for item in current:
        key = (item["file"], item["guardrail_id"], item["rule"])
        if rem[key] > 0:
            rem[key] -= 1
        else:
            added.append(item)
    return added


def format_guardrail_gate_failure(added: list[dict], root: str) -> str:
    lines = ["[guardrails_guard failed] newly introduced code/non-code guardrail violations must be fixed:"]
    for f in added[:25]:
        lines.append(
            f"  {f['file']}:{f['line']} [{f['severity']}:{f['guardrail_id']}:{f['rule']}] {f['message']} -> {f['fix']}"
        )
    return "\n".join(lines) + "\n"


def build_guardrail_block(root: str, stage: str, output: str, check_code) -> str:
    if check_code in (0, "not run (dry run)") or (not output and not stage):
        return ""
    gm = load_guardrails_mod()
    compiled = gm.compile_guardrail_prompt(raw_output=str(output or ""), stage=str(stage or ""), root=Path(root))
    return compiled + "\n" if compiled else ""

def collect_project_audit(root: str, audit_report: dict, skip=()) -> tuple[list[dict], str]:
    findings: list[dict] = []
    gm = load_guardrails_mod()
    gr = gm.scan_guardrails(Path(root), all_files=True, run_linters=True)
    for f in gr["findings"]:
        if not _is_skipped(str(f.get("file", "")), skip):
            findings.append(f)

    slop_mod = _load_optional_asset("dmb_improve_slop", "local-ci/slop_gate.py")
    if slop_mod is not None:
        code_exts = getattr(slop_mod, "CODE_EXTS", {".py", ".js", ".ts", ".rs", ".go"})
        all_rel = [
            f for f in gm._resolve_scope(Path(root), False, None, None, True)[0]
            if not _is_skipped(f, skip) and Path(f).suffix.lower() in code_exts
        ]
        if all_rel:
            s_res = slop_mod.run_slop_gate(
                Path(root), explicit_files=all_rel, allow_config_change=True, allow_untested=True, run_linters=False,
            )
            for sf in s_res.get("findings", ()):
                if not _is_skipped(str(sf.get("file", "")), skip):
                    findings.append(sf)

    gap_mod = _load_optional_asset("dmb_improve_gap", "gap-audit/gap_audit.py")
    if gap_mod is not None and hasattr(gap_mod, "scan_repo"):
        try:
            gap_res = gap_mod.scan_repo(Path(root))
        except (OSError, ValueError, RuntimeError):
            gap_res = {}
        for gf in gap_res.get("findings", ()):
            rel = str(gf.get("file") or gf.get("path") or "")
            if not _is_skipped(rel, skip):
                findings.append({
                    "severity": gf.get("severity", "P1"),
                    "rule": gf.get("rule", "gap-finding"),
                    "file": rel or ".",
                    "line": gf.get("line", 1),
                    "message": gf.get("message", ""),
                    "fix": gf.get("fix", "Resolve the repo drift or stub finding."),
                })

    gm.enrich_findings(findings, root=Path(root))
    seen: set[tuple[str, int, str]] = set()
    unique: list[dict] = []
    sev_order = {"P0": 0, "P1": 1, "P2": 2}
    for f in sorted(findings, key=lambda x: (sev_order.get(str(x.get("severity", "P1")), 1), str(x.get("file", "")))):
        sig = (str(f.get("file", "")), int(f.get("line") or 1), str(f.get("rule", "")))
        if sig not in seen:
            seen.add(sig)
            unique.append(f)

    lines = ["Deterministic Project Audit (code + non-code surfaces):"]
    gaps = audit_report.get("gaps") or []
    for gap in gaps:
        lines.append(f"  - [inner-loop-gap] {gap}")
    for f in unique[:15]:
        gid = f.get("guardrail_id", "AI000")
        lines.append(f"  - {f.get('file')}:{f.get('line', 1)} [{f.get('severity')}:{gid}:{f.get('rule')}] {f.get('message')}")
    if not gaps and not unique:
        lines.append("  - Zero static findings; inspect architecture, edge-case test coverage, performance, or docs clarity to raise the bar.")
    prompt_block = gm.compile_guardrail_prompt(findings=unique[:8], root=Path(root)) if unique else ""
    text = "\n".join(lines) + ("\n\n" + prompt_block.rstrip() if prompt_block else "")
    return unique, text


def build_stage_directive(
    stage_idx: int,
    cycle: int,
    cycles: int,
    audit_text: str,
    changed_files: list[str],
) -> str:
    stage_name = IMPROVE_STAGES[stage_idx]
    changed_summary = ", ".join(changed_files[:10]) if changed_files else "none yet"
    header = STAGE_DIRECTIVES[stage_name].format(cycle=cycle, cycles=cycles, changed_summary=changed_summary)
    if stage_name == "audit_and_build":
        return f"{header}\n{audit_text}\n\n"
    return f"{header}\n"


def ensure_improve_goal(
    target: str | None,
    *,
    project_root_fn,
    audit_repo_fn,
    cycles: int = 1,
    max_cost: str | None = None,
    max_iterations: int | None = None,
) -> str:
    raw = target or "."
    abs_target = os.path.abspath(raw)
    if os.path.isfile(abs_target):
        return raw
    root = project_root_fn(abs_target if os.path.exists(abs_target) else ".")
    goal_dir = os.path.join(root, ".scratch", "goals")
    os.makedirs(goal_dir, exist_ok=True)
    goal_path = os.path.join(goal_dir, "improve-project.md")
    if os.path.isfile(goal_path):
        return goal_path
    report = audit_repo_fn(root)
    rec = report["recommended"]
    slop_script = (Path(__file__).resolve().parent.parent / "local-ci" / "slop_gate.py").as_posix()
    py_exe = sys.executable.replace("\\", "/")
    default_check = rec["check"]
    if default_check == "false":
        default_check = f'"{py_exe}" -B "{slop_script}" --root . --allow-config-change --allow-untested'
    protect_items = [
        p for p in rec["protect"].split()
        if p not in ("none", "tests", "test") and os.path.lexists(os.path.join(root, p))
    ]
    protect_str = " ".join(protect_items) if protect_items else "none"
    iters = max_iterations or max(6, cycles * 3 + 3)
    cost_val = max_cost or "2"
    lines = [
        "---",
        "goal: Improve project quality across code and non-code surfaces via the 3-stage audit, critique, and simplify loop",
        "mode: improve",
        f"cycles: {cycles}",
    ]
    if rec.get("fast_check"):
        lines.append(f"fast_check: {rec['fast_check']}")
    lines.extend([
        f"check: {default_check}",
        f"protect: {protect_str}",
        "protect_configs: true",
        "forbid_slop: true",
        f"max_iterations: {iters}",
        f"max_cost_usd: {cost_val}",
        "stall_after: 3",
        "---",
        "Stage 1 audits and builds a verified improvement; Stage 2 enforces code and non-code guardrails; Stage 3 simplifies and proves.",
        "",
    ])
    with open(goal_path, "w", encoding="utf-8", newline="\n") as handle:
        handle.write("\n".join(lines))
    return goal_path


def snapshot_files(root: str, walk_fn, skip) -> dict[str, str]:
    import hashlib
    out: dict[str, str] = {}
    for rel in walk_fn(root, ".", skip):
        full = os.path.join(root, rel)
        try:
            if os.path.islink(full):
                out[rel] = f"link:{os.readlink(full)}"
                continue
            info = os.stat(full, follow_symlinks=False)
            if info.st_size > 16_777_216:
                out[rel] = f"stat:{info.st_size}:{info.st_mtime_ns}"
                continue
            h = hashlib.sha256()
            with open(full, "rb") as handle:
                for chunk in iter(lambda: handle.read(65536), b""):
                    h.update(chunk)
            out[rel] = h.hexdigest()
        except OSError:
            continue
    return out


def changed_paths(before_state: dict[str, str], after_state: dict[str, str]) -> list[str]:
    keys = set(before_state) | set(after_state)
    return sorted(k for k in keys if before_state.get(k) != after_state.get(k))


def save_improve_checkpoint(
    log_dir: str,
    root: str,
    walk_fn,
    own,
    improve_state: dict,
    cycle_start_files: dict[str, str],
    *,
    completed: bool = False,
) -> None:
    import json
    import shutil
    os.makedirs(log_dir, exist_ok=True)
    state_file = os.path.join(log_dir, "improve-state.json")
    snap_dir = os.path.join(log_dir, "stage-files")
    cur_files = snapshot_files(root, walk_fn, own)
    removed = sorted(set(cycle_start_files) - set(cur_files))
    saved_files: list[str] = []
    if not completed:
        shutil.rmtree(snap_dir, ignore_errors=True)
        os.makedirs(snap_dir, exist_ok=True)
        for rel, digest in cur_files.items():
            if cycle_start_files.get(rel) == digest:
                continue
            src = os.path.join(root, rel)
            dst = os.path.join(snap_dir, rel)
            if os.path.isfile(src) and not os.path.islink(src):
                os.makedirs(os.path.dirname(dst), exist_ok=True)
                shutil.copy2(src, dst)
                saved_files.append(rel)
    else:
        shutil.rmtree(snap_dir, ignore_errors=True)
    payload = {
        "idx": improve_state["idx"],
        "cycle": improve_state["cycle"],
        "stages_done": list(improve_state["stages_done"]),
        "changed": list(improve_state["changed"]),
        "initial_findings": improve_state["initial_findings"],
        "cycle_start_files": cycle_start_files,
        "saved_files": saved_files,
        "removed_files": removed,
        "completed": completed,
    }
    tmp_path = state_file + ".tmp"
    with open(tmp_path, "w", encoding="utf-8") as handle:
        json.dump(payload, handle, indent=2)
    os.replace(tmp_path, state_file)


def load_improve_checkpoint(log_dir: str) -> tuple[dict, dict[str, str]] | None:
    import json
    state_file = os.path.join(log_dir, "improve-state.json")
    if not os.path.isfile(state_file):
        return None
    try:
        with open(state_file, encoding="utf-8") as handle:
            data = json.load(handle)
    except (OSError, ValueError):
        return None
    if not isinstance(data, dict) or data.get("completed"):
        return None
    restored = {
        "idx": int(data.get("idx", 0)),
        "cycle": int(data.get("cycle", 1)),
        "audit_text": "",
        "changed": list(data.get("changed") or []),
        "stages_done": list(data.get("stages_done") or []),
        "initial_findings": int(data.get("initial_findings", 0)),
    }
    start_files = dict(data.get("cycle_start_files") or {})
    return restored, start_files


def restore_improve_stage(
    log_dir: str,
    root: str,
    goal_path: str,
    allowed,
    base: str,
    revert_fn,
) -> None:
    import json
    import shutil
    revert_fn(root, goal_path, allowed, base)
    state_file = os.path.join(log_dir, "improve-state.json")
    snap_dir = os.path.join(log_dir, "stage-files")
    if not os.path.isfile(state_file) or not os.path.isdir(snap_dir):
        return
    try:
        with open(state_file, encoding="utf-8") as handle:
            data = json.load(handle)
    except (OSError, ValueError):
        return
    if not data.get("stages_done"):
        return
    for rel in data.get("removed_files") or ():
        target = os.path.join(root, rel)
        if os.path.isfile(target) or os.path.islink(target):
            os.unlink(target)
    for rel in data.get("saved_files") or ():
        src = os.path.join(snap_dir, rel)
        dst = os.path.join(root, rel)
        if os.path.isfile(src):
            os.makedirs(os.path.dirname(dst), exist_ok=True)
            shutil.copy2(src, dst)
