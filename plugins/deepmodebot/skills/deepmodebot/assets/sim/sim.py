#!/usr/bin/env python3
"""Self-Improvement Memory (SIM) for the harness optimizer, with Continual Recursive Self-Improvement (CRSI).

Paper: https://arxiv.org/abs/2611.18856. SIM groups accepted harness edits by the recurring problem they address and
keeps each attempt's rationale, predicted and observed outcomes, and evaluation context (domain, benchmark, policy,
round). The store is `.deepmodebot/sim.json`; it is append-only and committed with the harness it explains.

    python -B sim.py init [--root <repo>] [--force] [--json]
    python -B sim.py read [--root <repo>] [--role proposer|selector] [--format prompt|json|markdown]
    python -B sim.py propose --root <repo> (--problem <Pid> | --root-cause <text>) --what <edit and why>
                             --files <f1,f2> [--predicted <t1,t2>] --domain <d> [--benchmark <b>]
                             --policy <model> [--round N] [--sample sN] [--split evolve] [--json]
    python -B sim.py record --root <repo> [--proposal <id>] [--accepted | --no-accepted]
                            [--fixed t1,t2] [--missed t3] [--passed N --total M | --check-cmd <cmd>] [--json]
    python -B sim.py transfer --from <source sim.json> [--root <repo> | --to <sim.json>] --into <arm>
                              --domain <d> [--benchmark <b>] [--policy <m>] [--source-arm <arm>]
                              [--mode full|problem-only|none] [--json]
    python -B sim.py status [--root <repo>] [--json]
    python -B sim.py check [--root <repo>] [--base <ref>] [--staged] [--files a,b] [--advisory] [--json]

Enforcement (`check`): when `.deepmodebot/sim.json` exists, existed at the base ref, or `.deepmodebot/policy.xml` has
`<sim required="true"/>`, the store must be valid. Once the store exists at the base ref, every changed harness file
must be covered by a new accepted attempt and committed attempts are immutable (the diff that introduces the store is
bootstrap). Only evolve-split feedback may enter the store, and each attempt's pre-evaluation digest must match.
"""

from __future__ import annotations

import argparse
import fnmatch
import hashlib
import json
import os
import re
import subprocess
import sys
import time
import xml.etree.ElementTree as ET
from pathlib import Path

sys.dont_write_bytecode = True

SCHEMA_VERSION = 1
PAPER_URL = "https://arxiv.org/abs/2611.18856"
SIM_REL = ".deepmodebot/sim.json"
NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
PROBLEM_ID_RE = re.compile(r"^P([1-9][0-9]*)$")
PROPOSAL_ID_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,80}$")
SHA256_RE = re.compile(r"^[0-9a-f]{64}$")
TRANSFER_MODES = ("full", "problem-only", "none")
SKIP_SEGMENTS = frozenset({".git", ".scratch", ".worktrees", "node_modules", "__pycache__"})
TEST_PATH_RE = re.compile(
    r"(?:^|/)(?:tests?/|spec/|__tests__/)|(?:^|/)(?:test_[^/]+|[^/]+(?:_test|\.test|\.spec))\.[^/]+$", re.I)
HARNESS_NAMES = frozenset({
    "agents.md", "agents.override.md", "agents.local.md", "agent.md", "claude.md", "claude.local.md", "gemini.md",
    ".cursorrules", ".windsurfrules", ".clinerules", ".roorules", ".rules",
})
HARNESS_FILES = frozenset({".github/copilot-instructions.md", ".deepmodebot/policy.xml", ".deepmodebot/ci.yml"})
HARNESS_DIRS = (
    ".omp/", ".claude/", ".agents/", ".agent/", ".codex/", ".gemini/", ".cursor/rules/", ".windsurf/rules/",
    ".devin/", ".roo/rules/", ".kiro/steering/", ".continue/rules/", ".amazonq/rules/", ".github/instructions/",
)
CRSI_DIRECTIVES = (
    "1. Treat entries as prior experience, with flexibility to choose a different edit.",
    "2. Check the domain, benchmark, and model behind each entry.",
    "3. Start with an existing diagnosis when it explains the current failure.",
    "4. Reuse the rationale and reassess the edit after a benchmark or model change.",
    "5. Revise, replace, or override a harness modification when new evidence warrants it.",
    "6. Revisit a tested direction only when new evidence justifies it.",
    "7. Create a new problem entry when existing diagnoses do not explain the failure.",
    "8. Give task-specific evidence more weight in similar settings and less when both benchmark and model change.",
)
_UNSET = object()


def norm_rel(raw) -> str:
    cleaned = str(raw or "").strip().replace("\\", "/")
    while cleaned.startswith("./"):
        cleaned = cleaned[2:]
    return cleaned.lstrip("/")


def normalize_ws(text) -> str:
    return " ".join(str(text or "").split())


def normalize_cause(text) -> str:
    return normalize_ws(text).lower()


def split_csv(items) -> list[str]:
    out: list[str] = []
    for raw in items or ():
        for part in str(raw).split(","):
            val = part.strip()
            if val and val not in out:
                out.append(val)
    return out


def finding(severity: str, rule: str, file: str, message: str, fix: str) -> dict:
    return {"severity": severity, "rule": rule, "file": file, "line": 1, "message": message, "fix": fix}


def proposal_digest(*, cause_key, round_num, sample, domain, benchmark, policy, what, files, predicted) -> str:
    """Pre-evaluation commitment: binds the rationale, files and predictions before outcomes are known."""
    payload = "\n".join([
        "dmb-sim-proposal-v1",
        normalize_cause(cause_key),
        f"round={int(round_num)}",
        f"sample={str(sample).strip()}",
        f"domain={str(domain).strip()}",
        f"benchmark={str(benchmark or '').strip()}",
        f"policy={str(policy).strip()}",
        f"what={normalize_ws(what)}",
        "files=" + ",".join(sorted({norm_rel(f) for f in files if norm_rel(f)})),
        "predicted=" + ",".join(sorted({str(p).strip() for p in predicted if str(p).strip()})),
    ])
    return hashlib.sha256(payload.encode("utf-8")).hexdigest()


def attempt_digest(att: dict) -> str:
    return proposal_digest(
        cause_key=att.get("cause_key", ""), round_num=att.get("round", 0), sample=att.get("sample", ""),
        domain=att.get("domain", ""), benchmark=att.get("benchmark", ""), policy=att.get("policy", ""),
        what=att.get("what", ""), files=att.get("files") or [], predicted=att.get("predicted") or [],
    )


def _git(root: Path, *args: str) -> subprocess.CompletedProcess:
    proc = subprocess.run(["git", "-C", str(root), *args], capture_output=True, timeout=30, creationflags=NO_WINDOW)
    return subprocess.CompletedProcess(proc.args, proc.returncode, proc.stdout.decode("utf-8", errors="replace"),
                                       proc.stderr.decode("utf-8", errors="replace"))


def resolve_main_root(start: Path) -> Path:
    resolved = start.expanduser().resolve()
    try:
        proc = _git(resolved, "rev-parse", "--path-format=absolute", "--git-common-dir")
    except OSError:
        return resolved
    common = Path(proc.stdout.strip()) if proc.returncode == 0 and proc.stdout.strip() else None
    if common is not None and common.name == ".git" and ".scratch" not in resolved.parts:
        return common.parent
    return resolved


def sim_store_path(root: Path) -> Path:
    return Path(root).resolve() / SIM_REL


def scratch_dir(root: Path) -> Path:
    scratch = resolve_main_root(Path(root)) / ".scratch"
    if scratch.is_symlink():
        raise ValueError(f"refusing symlinked scratch directory: {scratch}")
    scratch.mkdir(parents=True, exist_ok=True)
    ignore = scratch / ".gitignore"
    if not ignore.exists():
        ignore.write_text("*\n", encoding="utf-8")
    sim_dir = scratch / "sim"
    if sim_dir.is_symlink():
        raise ValueError(f"refusing symlinked SIM scratch directory: {sim_dir}")
    (sim_dir / "proposals").mkdir(parents=True, exist_ok=True)
    return sim_dir


def write_json_atomic(path: Path, data: dict) -> str:
    if path.is_symlink():
        raise ValueError(f"refusing symlinked SIM file: {path}")
    path.parent.mkdir(parents=True, exist_ok=True)
    encoded = json.dumps(data, indent=2, ensure_ascii=False) + "\n"
    tmp = path.parent / f".{path.name}.{os.getpid()}.tmp"
    tmp.write_text(encoded, encoding="utf-8", newline="\n")
    os.replace(tmp, path)
    return hashlib.sha256(encoded.encode("utf-8")).hexdigest()


def empty_store(carried_from: dict | None = None) -> dict:
    return {"schema_version": SCHEMA_VERSION, "paper": PAPER_URL, "next_id": 1, "carried_from": carried_from,
            "aliases": {}, "problems": []}


def load_store(path: Path) -> tuple[dict, str]:
    if path.is_symlink():
        raise ValueError(f"refusing symlinked SIM store: {path}")
    raw = path.read_bytes()
    data = json.loads(raw.decode("utf-8"))
    if not isinstance(data, dict):
        raise ValueError("SIM store root must be a JSON object")
    return data, hashlib.sha256(raw).hexdigest()


def load_or_empty(root: Path) -> tuple[dict, str]:
    store = sim_store_path(root)
    return load_store(store) if store.is_file() else (empty_store(), "empty")


def policy_config(root: Path) -> dict:
    cfg = {"required": False, "include": [], "exclude": []}
    policy = Path(root) / ".deepmodebot" / "policy.xml"
    if not policy.is_file() or policy.is_symlink():
        return cfg
    try:
        el = ET.fromstring(policy.read_text(encoding="utf-8")).find(".//sim")
    except (OSError, ET.ParseError):
        return cfg
    if el is None:
        return cfg
    cfg["required"] = (el.attrib.get("required") or "").strip().lower() in ("true", "1", "yes")
    cfg["include"] = [norm_rel(p) for p in (el.attrib.get("paths") or "").split(",") if norm_rel(p)]
    cfg["exclude"] = [norm_rel(p) for p in (el.attrib.get("exclude") or "").split(",") if norm_rel(p)]
    return cfg


def sim_enforced(root: Path) -> bool:
    store = sim_store_path(root)
    return store.exists() or store.is_symlink() or policy_config(root)["required"]


def is_harness_file(rel_raw, include=(), exclude=()) -> bool:
    """Agent instructions, skills, hooks, agent settings and the repo's declared harness code (policy `paths`)."""
    rel = norm_rel(rel_raw)
    if not rel or rel == SIM_REL or SKIP_SEGMENTS & set(rel.split("/")) or TEST_PATH_RE.search(rel):
        return False
    low = rel.lower()
    if any(fnmatch.fnmatch(low, pat.lower()) for pat in exclude):
        return False
    if any(fnmatch.fnmatch(low, pat.lower()) for pat in include):
        return True
    if low.rsplit("/", 1)[-1] in HARNESS_NAMES or low in HARNESS_FILES:
        return True
    return any(low.startswith(d) or f"/{d}" in f"/{low}" for d in HARNESS_DIRS)


def stamp_read_receipt(root: Path, sim_sha: str, role: str) -> None:
    write_json_atomic(scratch_dir(root) / "read-receipt.json", {
        "sim_sha256": sim_sha, "role": role, "read_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    })


def read_receipt_fresh(root: Path, sim_sha: str) -> bool:
    receipt = scratch_dir(root) / "read-receipt.json"
    try:
        return json.loads(receipt.read_text(encoding="utf-8")).get("sim_sha256") == sim_sha
    except (OSError, ValueError):
        return False


def init_store(root: Path, force: bool = False) -> dict:
    store = sim_store_path(root)
    if store.exists() and not force:
        data, sha = load_store(store)
        return {"ok": True, "created": False, "path": str(store), "sha256": sha, "problems": len(data.get("problems") or [])}
    sha = write_json_atomic(store, empty_store())
    return {"ok": True, "created": True, "path": str(store), "sha256": sha, "problems": 0}


def resolve_alias(aliases: dict, pid: str) -> str:
    cur, seen = str(pid).strip(), set()
    while cur in aliases and cur not in seen:
        seen.add(cur)
        cur = str(aliases[cur]).strip()
    return cur


def render_prompt(data: dict, role: str = "proposer") -> str:
    """The complete record, untruncated, as the paper gives it to the proposer and selector."""
    lines = [f'<self-improvement-memory role="{role}" paper="{PAPER_URL}">',
             "Use this record of earlier harness edits before proposing or selecting another (CRSI):", *CRSI_DIRECTIVES]
    if data.get("carried_from"):
        lines.append("Carried from: " + json.dumps(data["carried_from"], ensure_ascii=False, sort_keys=True))
    if data.get("aliases"):
        lines.append("Merged problem aliases: " + json.dumps(data["aliases"], ensure_ascii=False, sort_keys=True))
    problems = data.get("problems") or []
    if problems:
        lines.append(f"Problems ({len(problems)}), every attempt kept, misses included:")
        lines.append(json.dumps(problems, indent=2, ensure_ascii=False))
    else:
        lines.append("Problems: none recorded yet; the first accepted harness edit opens P1.")
    lines.append("</self-improvement-memory>")
    return "\n".join(lines)


def render_markdown(data: dict) -> str:
    problems = data.get("problems") or []
    lines = [f"# Self-Improvement Memory: {len(problems)} problem(s)", ""]
    for prob in problems:
        lines.append(f"## {prob.get('id')}: {prob.get('name')} (opened round {prob.get('opened_round')})")
        for att in prob.get("attempts") or []:
            lines.append(f"- round {att.get('round')} {att.get('sample')} [{att.get('domain')} / {att.get('benchmark')} / "
                         f"{att.get('policy')}] {att.get('passed')}/{att.get('total')}: {att.get('what')}")
            lines.append(f"  files {att.get('files')}; predicted {att.get('predicted')}; fixed {att.get('fixed')}; "
                         f"missed {att.get('missed')}")
        lines.append("")
    return "\n".join(lines).rstrip() + "\n"


def check_split(split) -> str:
    if str(split or "evolve").strip().lower() != "evolve":
        raise ValueError(f"split {split!r} rejected: only evolve-set feedback may enter SIM; held-out data stays outside the loop")
    return "evolve"


def clean_files(files) -> list[str]:
    out: list[str] = []
    for raw in files:
        rel = norm_rel(raw)
        if not rel:
            continue
        if os.path.isabs(str(raw)) or ".." in rel.split("/") or ":" in rel.split("/")[0]:
            raise ValueError(f"SIM file entry must be a repo-relative path: {raw!r}")
        if rel not in out:
            out.append(rel)
    return out


def _target_problem(data: dict, problem_id: str | None, root_cause: str | None) -> tuple[str | None, str]:
    problems = [p for p in data.get("problems") or [] if isinstance(p, dict)]
    if problem_id:
        target = resolve_alias(data.get("aliases") or {}, problem_id)
        for prob in problems:
            if prob.get("id") == target:
                return target, normalize_ws(prob.get("name"))
        raise ValueError(f"cited problem {problem_id!r} does not exist in SIM")
    if len(normalize_ws(root_cause)) < 8:
        raise ValueError("cite --problem <Pid> or name a specific --root-cause (8+ characters)")
    for prob in problems:
        if normalize_cause(prob.get("name")) == normalize_cause(root_cause):
            return str(prob["id"]), normalize_ws(prob.get("name"))
    return None, normalize_ws(root_cause)


def stage_proposal(root: Path, *, what: str, files, domain: str, policy: str, problem_id: str | None = None,
                   root_cause: str | None = None, predicted=(), benchmark: str = "", round_num: int = 1,
                   sample: str = "s1", split: str = "evolve", proposal_id: str | None = None) -> dict:
    """Record the edit, its rationale and its predicted fixes before evaluation (paper section 3.2)."""
    root = Path(root).resolve()
    checked_split = check_split(split)
    data, sim_sha = load_or_empty(root)
    if (data.get("problems") or []) and not read_receipt_fresh(root, sim_sha):
        raise ValueError("read the current SIM first (`sim.py read`); the proposer must see every earlier attempt")
    norm_files = clean_files(files)
    if not norm_files:
        raise ValueError("propose needs at least one repo-relative harness file in --files")
    if len(normalize_ws(what)) < 15:
        raise ValueError("--what must state the modification and its rationale (15+ characters)")
    if not str(domain).strip() or not str(policy).strip():
        raise ValueError("propose needs --domain and --policy provenance")
    pid, cause = _target_problem(data, problem_id, root_cause)
    cause_key = pid or cause
    preds = [str(p).strip() for p in predicted if str(p).strip()]
    digest = proposal_digest(cause_key=cause_key, round_num=round_num, sample=sample, domain=domain,
                             benchmark=benchmark, policy=policy, what=what, files=norm_files, predicted=preds)
    slug = proposal_id or f"r{int(round_num)}-{sample}-{digest[:10]}"
    if not PROPOSAL_ID_RE.fullmatch(slug):
        raise ValueError(f"invalid proposal id {slug!r}")
    record = {
        "proposal_id": slug, "problem_id": pid, "root_cause": cause, "cause_key": cause_key,
        "round": int(round_num), "sample": str(sample).strip(), "what": normalize_ws(what), "files": norm_files,
        "predicted": preds, "domain": str(domain).strip(), "benchmark": str(benchmark or "").strip(),
        "policy": str(policy).strip(), "split": checked_split, "sim_sha256": sim_sha, "proposal_sha256": digest,
        "created_epoch": round(time.time(), 3), "status": "staged",
    }
    write_json_atomic(scratch_dir(root) / "proposals" / f"{slug}.json", record)
    return record


def staged_proposals(root: Path, since_epoch: float = 0.0) -> list[Path]:
    rows = []
    for path in (scratch_dir(root) / "proposals").glob("*.json"):
        try:
            obj = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            continue
        if obj.get("status") == "staged" and float(obj.get("created_epoch") or 0.0) >= since_epoch:
            rows.append((float(obj.get("created_epoch") or 0.0), path))
    return [path for _, path in sorted(rows)]


def _open_problem(data: dict, problem_id: str | None, cause: str, round_num: int) -> dict:
    problems = data.setdefault("problems", [])
    if problem_id:
        target = resolve_alias(data.setdefault("aliases", {}), problem_id)
        for prob in problems:
            if prob.get("id") == target:
                return prob
    for prob in problems:
        if normalize_cause(prob.get("name")) == normalize_cause(cause):
            return prob
    nums = [int(m.group(1)) for p in problems if (m := PROBLEM_ID_RE.match(str(p.get("id", ""))))]
    next_id = max([int(data.get("next_id") or 1), *(n + 1 for n in nums)])
    prob = {"id": f"P{next_id}", "name": normalize_ws(cause), "opened_round": int(round_num), "attempts": []}
    problems.append(prob)
    data["next_id"] = next_id + 1
    return prob


def record_outcome(root: Path, *, proposal_id: str | None = None, accepted: bool = True, fixed=None, missed=None,
                   passed: int | None = None, total: int | None = None, check_cmd: str | None = None,
                   timeout_sec: int = 300) -> dict:
    """Append the selected candidate's measured outcome, misses included (paper section 3.2)."""
    root = Path(root).resolve()
    if proposal_id:
        prop_file = scratch_dir(root) / "proposals" / f"{proposal_id}.json"
        if not prop_file.is_file():
            raise ValueError(f"staged proposal {proposal_id!r} not found")
    else:
        staged = staged_proposals(root)
        if not staged:
            raise ValueError("no staged proposal; run `sim.py propose` before evaluating the edit")
        prop_file = staged[-1]
    prop = json.loads(prop_file.read_text(encoding="utf-8"))
    if prop.get("status") != "staged":
        raise ValueError(f"proposal {prop.get('proposal_id')!r} is already {prop.get('status')}")
    check_split(prop.get("split"))
    predicted = list(prop.get("predicted") or [])
    if check_cmd:
        proc = subprocess.run(check_cmd, shell=True, cwd=str(root), capture_output=True, text=True, encoding="utf-8",
                              errors="replace", timeout=max(1, int(timeout_sec)), creationflags=NO_WINDOW)
        if passed is None and total is None:
            passed, total = (1 if proc.returncode == 0 else 0), 1
        if fixed is None and missed is None:
            fixed, missed = (predicted, []) if proc.returncode == 0 else ([], predicted)
    if not accepted:
        prop["status"] = "rejected"
        write_json_atomic(prop_file, prop)
        return {"ok": True, "accepted": False, "updated_sim": False, "proposal_id": prop["proposal_id"]}
    if passed is None or total is None or not 0 <= int(passed) <= int(total) or int(total) <= 0:
        raise ValueError("an accepted attempt needs evolve-set trials: 0 <= --passed <= --total, --total > 0")
    fixed_list = [str(x).strip() for x in fixed or [] if str(x).strip()]
    missed_list = ([str(x).strip() for x in missed if str(x).strip()] if missed is not None
                   else [p for p in predicted if p not in fixed_list])
    if set(fixed_list) & set(missed_list):
        raise ValueError(f"fixed and missed overlap: {sorted(set(fixed_list) & set(missed_list))}")
    unresolved = [p for p in predicted if p not in fixed_list and p not in missed_list]
    if unresolved:
        raise ValueError(f"every predicted item must land in fixed or missed; unresolved: {unresolved}")
    store = sim_store_path(root)
    data = load_store(store)[0] if store.is_file() else empty_store()
    prob = _open_problem(data, prop.get("problem_id"), prop["root_cause"], int(prop["round"]))
    attempt = {
        "round": int(prop["round"]), "sample": prop["sample"], "accepted": True, "backfilled": False,
        "what": prop["what"], "files": list(prop["files"]), "predicted": predicted, "fixed": fixed_list,
        "missed": missed_list, "passed": int(passed), "total": int(total), "domain": prop["domain"],
        "benchmark": prop.get("benchmark", ""), "policy": prop["policy"], "split": "evolve",
        "cause_key": prop["cause_key"], "proposal_sha256": prop["proposal_sha256"],
    }
    if attempt_digest(attempt) != prop["proposal_sha256"]:
        raise ValueError("staged proposal was edited after staging; stage it again")
    prob["attempts"].append(attempt)
    sim_sha = write_json_atomic(store, data)
    stamp_read_receipt(root, sim_sha, "recorder")
    prop.update(status="recorded", recorded_problem_id=prob["id"])
    write_json_atomic(prop_file, prop)
    return {"ok": True, "accepted": True, "updated_sim": True, "problem_id": prob["id"],
            "proposal_id": prop["proposal_id"], "sim_sha256": sim_sha}


def transfer(source: Path, dest: Path, *, into: str, domain: str, benchmark: str = "", policy: str = "",
             source_arm: str = "", mode: str = "full") -> dict:
    """Carry SIM into a new benchmark or policy model (paper section 3.3 transfer conditions)."""
    if mode not in TRANSFER_MODES:
        raise ValueError(f"mode must be one of {TRANSFER_MODES}")
    src, src_sha = load_store(Path(source))
    carried = {"arm": source_arm or "source", "into": into, "domain": domain, "benchmark": benchmark,
               "policy": policy, "mode": mode, "source_sha256": src_sha}
    problems = [p for p in src.get("problems") or [] if isinstance(p, dict)]
    if mode == "none":
        out = empty_store(carried)
    elif mode == "problem-only":
        out = {**empty_store(carried), "next_id": int(src.get("next_id") or 1), "aliases": dict(src.get("aliases") or {}),
               "problems": [{"id": p["id"], "name": p["name"], "opened_round": p.get("opened_round", 0), "attempts": []}
                            for p in problems]}
    else:
        out = {**json.loads(json.dumps(src)), "schema_version": SCHEMA_VERSION, "paper": PAPER_URL, "carried_from": carried}
    sha = write_json_atomic(Path(dest), out)
    return {"ok": True, "mode": mode, "dest": str(dest), "sha256": sha, "problems": len(out["problems"])}


def changed_files(root: Path, *, staged: bool = False, base_ref: str | None = None) -> list[str]:
    found: set[str] = set()
    if staged:
        r = _git(root, "diff", "--cached", "--name-only", "--diff-filter=ACMRD")
        return sorted({norm_rel(x) for x in r.stdout.splitlines() if norm_rel(x)}) if r.returncode == 0 else []
    ref = base_ref or "HEAD"
    if _git(root, "rev-parse", "--verify", ref).returncode == 0:
        r = _git(root, "diff", ref, "--name-only", "--diff-filter=ACMRD")
    else:
        r = _git(root, "diff", "--cached", "--name-only", "--diff-filter=ACMRD")
    if r.returncode == 0:
        found.update(norm_rel(x) for x in r.stdout.splitlines() if norm_rel(x))
    u = _git(root, "ls-files", "--others", "--exclude-standard")
    if u.returncode == 0:
        found.update(norm_rel(x) for x in u.stdout.splitlines() if norm_rel(x))
    return sorted(found)


def _int_field(value) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def _validate_attempt(pid: str, idx: int, att, carried_mode: str) -> list[dict]:
    where = f"{pid} attempt[{idx}]"
    if not isinstance(att, dict):
        return [finding("P0", "sim-schema-invalid", SIM_REL, f"{where} must be an object.", "Record attempts with `sim.py record`.")]
    out: list[dict] = []
    if str(att.get("split") or "evolve").strip().lower() != "evolve":
        out.append(finding("P0", "sim-holdout-leakage", SIM_REL, f"{where} uses split={att.get('split')!r}.",
                           "SIM takes evolve-set feedback only; keep held-out evaluation outside the loop."))
    if att.get("accepted") is not True:
        out.append(finding("P1", "sim-schema-invalid", SIM_REL, f"{where} is not an accepted edit.",
                           "SIM stores the selected candidate only; record rejected ones with `--no-accepted`."))
    if len(normalize_ws(att.get("what"))) < 15:
        out.append(finding("P1", "sim-schema-invalid", SIM_REL, f"{where} lacks the modification and rationale (`what`).",
                           "State what changed and why."))
    files = att.get("files")
    if not isinstance(files, list) or not files or not all(isinstance(f, str) and norm_rel(f) for f in files):
        out.append(finding("P1", "sim-schema-invalid", SIM_REL, f"{where} needs a non-empty `files` list.",
                           "List the harness files the edit changed."))
    passed, total = att.get("passed"), att.get("total")
    if not (_int_field(passed) and _int_field(total) and 0 <= passed <= total and total > 0):
        out.append(finding("P1", "sim-schema-invalid", SIM_REL, f"{where} has invalid passed/total ({passed}/{total}).",
                           "Record evolve-set trials with 0 <= passed <= total and total > 0."))
    if not normalize_ws(att.get("domain")) or not normalize_ws(att.get("policy")):
        out.append(finding("P1", "sim-schema-invalid", SIM_REL, f"{where} lacks `domain` or `policy` provenance.",
                           "Record the benchmark domain and the policy model that executed the tasks."))
    lists = [att.get(k) for k in ("predicted", "fixed", "missed")]
    if not all(isinstance(v, list) for v in lists):
        out.append(finding("P1", "sim-schema-invalid", SIM_REL, f"{where} needs `predicted`, `fixed`, `missed` lists.",
                           "Record predictions before evaluation and both outcome lists after it."))
        return out
    pred, fixed, missed = lists
    if set(fixed) & set(missed) or [p for p in pred if p not in fixed and p not in missed]:
        out.append(finding("P1", "sim-prediction-mismatch", SIM_REL, f"{where} drops or double-counts a prediction.",
                           "Keep each predicted task in exactly one of `fixed` or `missed`, unresolved ones included."))
    if not att.get("backfilled"):
        sha = str(att.get("proposal_sha256") or "")
        if not SHA256_RE.fullmatch(sha) or sha != attempt_digest(att):
            out.append(finding("P1", "sim-proposal-digest-invalid", SIM_REL,
                               f"{where} does not match its pre-evaluation proposal digest.",
                               "Stage with `sim.py propose` before evaluating, then `sim.py record`; never hand-edit attempts."))
    return out


def validate_store(data: dict) -> list[dict]:
    out: list[dict] = []
    if not _int_field(data.get("next_id")) or data["next_id"] < 1:
        out.append(finding("P0", "sim-schema-invalid", SIM_REL, "`next_id` must be a positive integer.", "Run `sim.py init`."))
    if not isinstance(data.get("aliases"), dict):
        out.append(finding("P0", "sim-schema-invalid", SIM_REL, "`aliases` must be an object.", "Set `aliases` to `{}`."))
    problems = data.get("problems")
    if not isinstance(problems, list):
        return out + [finding("P0", "sim-schema-invalid", SIM_REL, "`problems` must be a list.", "Restore the SIM store.")]
    carried_mode = str((data.get("carried_from") or {}).get("mode") or "")
    seen_ids, seen_causes, max_num = set(), {}, 0
    for idx, prob in enumerate(problems):
        pid = str(prob.get("id") or "") if isinstance(prob, dict) else ""
        m = PROBLEM_ID_RE.match(pid)
        if not m or pid in seen_ids:
            out.append(finding("P0", "sim-schema-invalid", SIM_REL, f"problems[{idx}] has an invalid or duplicate id {pid!r}.",
                               "Use unique ids P1, P2, ..."))
            continue
        seen_ids.add(pid)
        max_num = max(max_num, int(m.group(1)))
        cause = normalize_cause(prob.get("name"))
        if len(cause) < 8:
            out.append(finding("P1", "sim-schema-invalid", SIM_REL, f"{pid} needs a specific root-cause `name`.",
                               "Name the recurring harness problem (8+ characters)."))
        elif cause in seen_causes:
            out.append(finding("P1", "sim-unmerged-duplicate-cause", SIM_REL, f"{pid} repeats the root cause of {seen_causes[cause]}.",
                               "Merge entries with identical root-cause text and keep the id in `aliases`."))
        else:
            seen_causes[cause] = pid
        attempts = prob.get("attempts")
        if not isinstance(attempts, list) or (not attempts and carried_mode != "problem-only"):
            out.append(finding("P1", "sim-schema-invalid", SIM_REL, f"{pid} has no recorded attempts.",
                               "Open a problem only by recording an accepted attempt."))
            continue
        for a_idx, att in enumerate(attempts):
            out.extend(_validate_attempt(pid, a_idx, att, carried_mode))
    if _int_field(data.get("next_id")) and max_num >= data["next_id"]:
        out.append(finding("P1", "sim-schema-invalid", SIM_REL, f"`next_id` must exceed P{max_num}.", f"Set it to {max_num + 1}."))
    return out


def _attempt_key(att: dict) -> str:
    return json.dumps(att, sort_keys=True, ensure_ascii=False)


def compare_with_base(base: dict, cur: dict) -> tuple[list[dict], list[dict]]:
    """Committed attempts are immutable; new attempts are whatever the current store adds on top of them."""
    out: list[dict] = []
    if _int_field(base.get("next_id")) and _int_field(cur.get("next_id")) and cur["next_id"] < base["next_id"]:
        out.append(finding("P0", "sim-history-tamper", SIM_REL, "`next_id` went backwards.", "Keep `next_id` monotonic."))
    aliases = cur.get("aliases") if isinstance(cur.get("aliases"), dict) else {}
    cur_by_id = {str(p.get("id")): p for p in cur.get("problems") or [] if isinstance(p, dict)}
    expected: dict[str, list[str]] = {}
    for bprob in base.get("problems") or []:
        if not isinstance(bprob, dict):
            continue
        target = resolve_alias(aliases, str(bprob.get("id")))
        if target not in cur_by_id:
            out.append(finding("P0", "sim-history-tamper", SIM_REL, f"Committed problem {bprob.get('id')} was removed.",
                               "SIM is append-only; merge duplicates through `aliases` instead of deleting."))
            continue
        expected.setdefault(target, []).extend(_attempt_key(a) for a in bprob.get("attempts") or [] if isinstance(a, dict))
    new_attempts: list[dict] = []
    for pid, prob in cur_by_id.items():
        pending = list(expected.get(pid, []))
        for att in prob.get("attempts") or []:
            if not isinstance(att, dict):
                continue
            key = _attempt_key(att)
            if key in pending:
                pending.remove(key)
            else:
                new_attempts.append(att)
        if pending:
            out.append(finding("P0", "sim-history-tamper", SIM_REL, f"Committed attempts under {pid} were deleted or rewritten.",
                               "Restore them; record a new attempt to revise, replace, or remove an edit."))
    return out, new_attempts


def _base_store(root: Path, base_ref: str | None) -> dict | None:
    ref = base_ref or "HEAD"
    if _git(root, "rev-parse", "--verify", ref).returncode != 0:
        return None
    blob = _git(root, "show", f"{ref}:{SIM_REL}")
    if blob.returncode != 0:
        return None
    try:
        parsed = json.loads(blob.stdout)
    except ValueError:
        return None
    return parsed if isinstance(parsed, dict) else None


def _current_text(root: Path, staged: bool) -> str | None:
    if staged:
        idx = _git(root, "show", f":{SIM_REL}")
        return idx.stdout if idx.returncode == 0 else None
    store = root / SIM_REL
    return store.read_text(encoding="utf-8") if store.is_file() and not store.is_symlink() else None


def pack(harness: list[str], findings: list[dict], enforced: bool = True) -> dict:
    counts = {"P0": 0, "P1": 0, "P2": 0}
    for item in findings:
        counts[item["severity"]] += 1
    return {"ok": counts["P0"] == 0 and counts["P1"] == 0, "enforced": enforced, "sim_file": SIM_REL,
            "harness_files_changed": harness, "counts": counts, "findings": findings}


def check_repo(root: Path, *, changed: list[str] | None = None, staged: bool = False, base_ref: str | None = None,
               base_data=_UNSET) -> dict:
    root = Path(root).resolve()
    cfg = policy_config(root)
    base = _base_store(root, base_ref) if base_data is _UNSET else base_data
    if not (sim_enforced(root) or base is not None):
        return pack([], [], enforced=False)
    if (root / SIM_REL).is_symlink():
        return pack([], [finding("P0", "sim-schema-invalid", SIM_REL, "SIM store must not be a symlink.", "Use a regular file.")])
    text = _current_text(root, staged)
    if text is None:
        rule, sev = ("sim-history-tamper", "P0") if base is not None else ("sim-missing-store", "P1")
        return pack([], [finding(sev, rule, SIM_REL, f"`{SIM_REL}` is missing.", "Run `sim.py init` and record harness edits.")])
    try:
        cur = json.loads(text)
        if not isinstance(cur, dict):
            raise ValueError("root must be an object")
    except ValueError as exc:
        return pack([], [finding("P0", "sim-schema-invalid", SIM_REL, f"Invalid JSON: {exc}", "Restore the store from git.")])
    findings = validate_store(cur)
    if base is not None:
        history, new_attempts = compare_with_base(base, cur)
        findings.extend(history)
    else:
        new_attempts = [a for p in cur.get("problems") or [] if isinstance(p, dict)
                        for a in p.get("attempts") or [] if isinstance(a, dict)]
    files = changed if changed is not None else changed_files(root, staged=staged, base_ref=base_ref)
    harness = [f for f in (norm_rel(x) for x in files) if is_harness_file(f, cfg["include"], cfg["exclude"])]
    covered = {f for f in harness for att in new_attempts
               if any(f == norm_rel(p) or fnmatch.fnmatch(f, norm_rel(p)) for p in att.get("files") or [])}
    uncovered = [f for f in harness if f not in covered] if base is not None else []
    if uncovered:
        findings.append(finding(
            "P1", "sim-missing-update", uncovered[0],
            f"Harness edit not recorded in SIM ({len(uncovered)} file(s): {', '.join(uncovered[:5])}).",
            "Run `sim.py read`, `sim.py propose` before evaluating, then `sim.py record` with the evolve-set outcome."))
    if not staged:
        for pf in (scratch_dir(root) / "proposals").glob("*.json"):
            try:
                split = str(json.loads(pf.read_text(encoding="utf-8")).get("split") or "evolve").strip().lower()
            except (OSError, ValueError):
                continue
            if split != "evolve":
                findings.append(finding("P0", "sim-holdout-leakage", f".scratch/sim/proposals/{pf.name}",
                                        f"Staged proposal uses split {split!r}.", "Delete it and stage from evolve-set feedback."))
    return pack(harness, findings)


def loop_gate(root: Path, *, base_data, ignore: set[str], since_epoch: float, check_passed: bool, accepted: bool) -> tuple[bool, str]:
    """loop.py hook: record proposals staged this iteration, then require SIM coverage for this run's harness edits."""
    root = Path(root).resolve()
    notes: list[str] = []
    for path in staged_proposals(root, since_epoch):
        try:
            prop = json.loads(path.read_text(encoding="utf-8"))
            res = record_outcome(root, proposal_id=prop["proposal_id"], accepted=accepted, passed=1 if check_passed else 0,
                                 total=1, fixed=prop["predicted"] if check_passed else [],
                                 missed=[] if check_passed else prop["predicted"])
        except (OSError, ValueError, KeyError) as exc:
            notes.append(f"[sim_guard] could not record {path.name}: {exc}")
            continue
        notes.append(f"[sim] recorded {res['proposal_id']} into {res['problem_id']}" if res["accepted"]
                     else f"[sim] {res['proposal_id']} rejected (failed iteration reverted)")
    changed = [f for f in changed_files(root) if f not in ignore]
    res = check_repo(root, changed=changed, base_data=base_data)
    for item in res["findings"]:
        notes.append(f"[sim_guard failed] {item['file']} [{item['severity']}:{item['rule']}] {item['message']} -> {item['fix']}")
    return res["ok"], "\n".join(notes)


def status(root: Path) -> dict:
    store = sim_store_path(root)
    if not store.is_file():
        return {"exists": False, "path": str(store), "problems": 0, "attempts": 0, "enforced": sim_enforced(root)}
    data, sha = load_store(store)
    problems = [p for p in data.get("problems") or [] if isinstance(p, dict)]
    return {"exists": True, "path": str(store), "sha256": sha, "enforced": True, "next_id": data.get("next_id"),
            "problems": len(problems), "attempts": sum(len(p.get("attempts") or []) for p in problems),
            "carried_from": data.get("carried_from"), "read_receipt_fresh": read_receipt_fresh(root, sha)}


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description="Self-Improvement Memory (SIM) for harness optimization (arXiv:2611.18856).")
    sub = p.add_subparsers(dest="cmd", required=True)
    s = sub.add_parser("init")
    s.add_argument("--root", default=".")
    s.add_argument("--force", action="store_true")
    s.add_argument("--json", action="store_true")
    s = sub.add_parser("read")
    s.add_argument("--root", default=".")
    s.add_argument("--role", choices=("proposer", "selector"), default="proposer")
    s.add_argument("--format", choices=("prompt", "json", "markdown"), default="prompt")
    s = sub.add_parser("propose")
    s.add_argument("--root", default=".")
    s.add_argument("--problem")
    s.add_argument("--root-cause")
    s.add_argument("--what", required=True)
    s.add_argument("--files", nargs="+", required=True)
    s.add_argument("--predicted", nargs="*", default=[])
    s.add_argument("--domain", required=True)
    s.add_argument("--benchmark", default="")
    s.add_argument("--policy", required=True)
    s.add_argument("--round", dest="round_num", type=int, default=1)
    s.add_argument("--sample", default="s1")
    s.add_argument("--split", default="evolve")
    s.add_argument("--proposal-id")
    s.add_argument("--json", action="store_true")
    s = sub.add_parser("record")
    s.add_argument("--root", default=".")
    s.add_argument("--proposal")
    group = s.add_mutually_exclusive_group()
    group.add_argument("--accepted", dest="accepted", action="store_true", default=True)
    group.add_argument("--no-accepted", dest="accepted", action="store_false")
    s.add_argument("--fixed", nargs="*")
    s.add_argument("--missed", nargs="*")
    s.add_argument("--passed", type=int)
    s.add_argument("--total", type=int)
    s.add_argument("--check-cmd")
    s.add_argument("--timeout", type=int, default=300)
    s.add_argument("--json", action="store_true")
    s = sub.add_parser("transfer")
    s.add_argument("--from", dest="source", required=True)
    s.add_argument("--root", default=".")
    s.add_argument("--to", dest="dest")
    s.add_argument("--into", required=True)
    s.add_argument("--source-arm", default="")
    s.add_argument("--domain", required=True)
    s.add_argument("--benchmark", default="")
    s.add_argument("--policy", default="")
    s.add_argument("--mode", choices=TRANSFER_MODES, default="full")
    s.add_argument("--json", action="store_true")
    s = sub.add_parser("status")
    s.add_argument("--root", default=".")
    s.add_argument("--json", action="store_true")
    s = sub.add_parser("check")
    s.add_argument("--root", default=".")
    s.add_argument("--base")
    s.add_argument("--staged", action="store_true")
    s.add_argument("--files", nargs="*")
    s.add_argument("--advisory", action="store_true")
    s.add_argument("--json", action="store_true")
    return p


def _print(obj: dict, as_json: bool, text: str) -> None:
    print(json.dumps(obj, indent=2, ensure_ascii=False) if as_json else text)


def main(argv: list[str] | None = None) -> int:
    raw = list(sys.argv[1:] if argv is None else argv)
    if not raw or raw[0].startswith("--") and raw[0] != "--help":
        raw = ["check", *raw]
    args = build_parser().parse_args(raw)
    try:
        if args.cmd == "init":
            res = init_store(Path(args.root), force=args.force)
            _print(res, args.json, f"sim init: {res['path']} ({'created' if res['created'] else 'exists'})")
        elif args.cmd == "read":
            root = Path(args.root).resolve()
            data, sha = load_or_empty(root)
            stamp_read_receipt(root, sha, args.role)
            print(json.dumps(data, indent=2, ensure_ascii=False) if args.format == "json"
                  else render_markdown(data) if args.format == "markdown" else render_prompt(data, args.role))
        elif args.cmd == "propose":
            rec = stage_proposal(Path(args.root), problem_id=args.problem, root_cause=args.root_cause, what=args.what,
                                 files=split_csv(args.files), predicted=split_csv(args.predicted), domain=args.domain,
                                 benchmark=args.benchmark, policy=args.policy, round_num=args.round_num,
                                 sample=args.sample, split=args.split, proposal_id=args.proposal_id)
            _print(rec, args.json, f"sim propose: {rec['proposal_id']} ({rec['problem_id'] or 'new problem'}, "
                                   f"{len(rec['predicted'])} predicted)")
        elif args.cmd == "record":
            res = record_outcome(Path(args.root), proposal_id=args.proposal, accepted=args.accepted,
                                 fixed=split_csv(args.fixed) if args.fixed is not None else None,
                                 missed=split_csv(args.missed) if args.missed is not None else None,
                                 passed=args.passed, total=args.total, check_cmd=args.check_cmd, timeout_sec=args.timeout)
            _print(res, args.json, f"sim record: {res['proposal_id']} " +
                   (f"-> {res['problem_id']}" if res["accepted"] else "rejected; SIM unchanged"))
        elif args.cmd == "transfer":
            dest = Path(args.dest) if args.dest else sim_store_path(Path(args.root))
            res = transfer(Path(args.source), dest, into=args.into, domain=args.domain, benchmark=args.benchmark,
                           policy=args.policy, source_arm=args.source_arm, mode=args.mode)
            _print(res, args.json, f"sim transfer ({res['mode']}): {res['dest']} ({res['problems']} problems)")
        elif args.cmd == "status":
            st = status(Path(args.root))
            _print(st, args.json, f"sim status: exists={st['exists']} enforced={st['enforced']} "
                                  f"problems={st['problems']} attempts={st['attempts']}")
        else:
            res = check_repo(Path(args.root), changed=split_csv(args.files) if args.files is not None else None,
                             staged=args.staged, base_ref=args.base)
            c = res["counts"]
            lines = [f"sim-gate [{'OK' if res['ok'] else 'BLOCKED'}]: enforced={res['enforced']} "
                     f"harness_files={len(res['harness_files_changed'])} P0:{c['P0']} P1:{c['P1']} P2:{c['P2']}"]
            lines += [f"  {f['file']}:{f['line']} [{f['severity']}:{f['rule']}] {f['message']} -> {f['fix']}" for f in res["findings"]]
            _print(res, args.json, "\n".join(lines))
            return 0 if res["ok"] or args.advisory else 1
    except (ValueError, OSError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
