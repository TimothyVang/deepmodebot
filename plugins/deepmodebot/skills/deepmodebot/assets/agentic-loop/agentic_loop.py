#!/usr/bin/env python3
"""Closing-the-Agentic-Loop deterministic enforcement engine for deepmodebot.

Enforces Kent C. Dodds' closed-loop software factory practices
(https://www.youtube.com/watch?v=Zo4hSRXD1Ww) across Antigravity, Claude Code,
and omp with zero external dependencies:

  P1 Good PRs:
    - primitives init | check | classify  (primitives.yaml map + invariants + ADR back-links + risk rollup)
    - adr check                           (docs/adr or docs/decisions: Status, Date, Decision, Why, Revisit if, no collisions)
    - pr-check                            (Intent, Door: two-way|one-way, Cleanup: none|needed (#N)|done, Why, Testing, System recap + Mermaid)
  P2 Review & Verification:
    - ship-tick                           (deterministic PR state-machine tick + risk-based merge policy + post-merge deployCheck SHA check)
  P3 Blast Radius & KI Keep Improving:
    - friction file | none | list | resolve | sweep | check  (SQLite WAL + Markdown complaints department with dedupe, P0-P3 + needs-decision)
    - audit                               (13-rung autopilot readiness audit across P1/P2/P3/KI)
    - hook-check                          (unified fail-closed PreToolUse / Stop gate for agy, claude, omp)
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import shlex
import sqlite3
import subprocess
import sys
import time
from pathlib import Path
from typing import Any

sys.dont_write_bytecode = True

NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
MAX_SUMMARY_CHARS = 120
VALID_PRIORITIES = ("P0", "P1", "P2", "P3")
PRIMITIVES_CANDIDATES = (
    ".deepmodebot/primitives.yaml",
    ".deepmodebot/primitives.yml",
    ".deepmodebot/primitives.json",
    "primitives.yaml",
    "primitives.yml",
    "docs/primitives.yaml",
)
SHIP_CONFIG_CANDIDATES = (
    ".deepmodebot/ship-pr.json",
    ".github/ship-pr.json",
    "ship-pr.json",
)
ADR_DIR_CANDIDATES = ("docs/decisions", "docs/adr")
PR_TEMPLATE_CANDIDATES = (
    ".github/pull_request_template.md",
    ".github/PULL_REQUEST_TEMPLATE.md",
    "PULL_REQUEST_TEMPLATE.md",
    "docs/pull_request_template.md",
)
HIGH_RISK_PATH_RE = re.compile(
    r"(?:^|/)(?:\.github/workflows/|migrations?/|alembic/|prisma/migrations/|hooks\.json$|policy\.xml$|contain/)"
    r"|(?:^|[/._-])(?:auth|oauth|jwt|sso|mfa|rbac|acl|permission|permissions|secret|secrets|credential|credentials"
    r"|crypto|signature|billing|stripe|payment|payments|schema|destructive|backup|restore)(?:$|[/._-])",
    re.I,
)
SECRET_LEAK_RE = re.compile(
    r"(?:ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9]{20,}|AIza[0-9A-Za-z_-]{30,}"
    r"|AKIA[0-9A-Z]{16}|-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----)",
)
ORPHAN_CLEANUP_COMMENT_RE = re.compile(
    r"(?:#|//|/\*)\s*(?:TODO|FIXME)\b[^\n]{0,80}\b(?:remove|delete|drop|clean\s*up)\b",
    re.I,
)
ISSUE_REF_RE = re.compile(r"(?:#\d+|https?://\S+/issues/\d+|[A-Z]{2,10}-\d+)")
TEST_FILE_RE = re.compile(
    r"(?:^|/)(?:tests?|__tests__|spec)/|(?:^|/)(?:test_[^/]+|[^/]+(?:_test|\.test|\.spec)\.[^/]+)$",
    re.I,
)
CODE_FILE_RE = re.compile(
    r"\.(?:py|ts|tsx|js|jsx|mjs|cjs|rs|go|java|cs|rb|php|c|cc|cpp|h|hpp|swift|kt|lua|luau)$",
    re.I,
)
ADR_FILE_RE = re.compile(r"^(\d{3,6})[-_].+\.md$", re.I)
SUPERSEDED_RE = re.compile(r"^\s*(?:\*\*)?Status(?:\*\*)?\s*:\s*superseded\b(?:\s+by\s+(\d{3,6}))?", re.I | re.M)
ACCEPTED_RE = re.compile(r"^\s*(?:\*\*)?Status(?:\*\*)?\s*:\s*(accepted|proposed|deprecated|superseded(?:\s+by\s+\d{3,6})?)\b", re.I | re.M)
DATE_RE = re.compile(r"^\s*(?:\*\*)?Date(?:\*\*)?\s*:\s*(\d{4}-\d{2}-\d{2})\b", re.I | re.M)
REVISIT_RE = re.compile(r"^\s*##\s+Revisit\s+if\b", re.I | re.M)
DECISION_SEC_RE = re.compile(r"^\s*##\s+Decision\b", re.I | re.M)
WHY_SEC_RE = re.compile(r"^\s*##\s+(?:Why|Context)\b", re.I | re.M)
DEFAULT_SHIP_CONFIG: dict[str, Any] = {
    "reviewers": {"low": [], "medium": [], "high": []},
    "humanApprovalFor": ["high"],
    "autoMergeFor": ["low"],
    "mergeMethod": "squash",
    "deployCheck": None,
}
STATE_GRAPHQL_QUERY = """query ShipPrState($owner: String!, $name: String!, $number: Int!) {
 repository(owner: $owner, name: $name) { pullRequest(number: $number) {
  number url state isDraft mergeable mergeStateStatus headRefOid mergeCommit { oid } reviewDecision
  latestReviews(last: 50) { nodes { author { login } state } }
  reviewThreads(first: 100) { nodes { id isResolved isOutdated path line comments(first: 1) { nodes { author { login } body url } } } }
  commits(last: 1) { nodes { commit { statusCheckRollup { state contexts(first: 100) { nodes { __typename ... on CheckRun { name status conclusion detailsUrl } ... on StatusContext { context state targetUrl } } } } } } }
 } }
}"""


def _norm_rel(path_str: str) -> str:
    norm = str(path_str or "").replace("\\", "/").strip()
    while norm.startswith("./"):
        norm = norm[2:]
    return norm.rstrip("/")


def _run_cmd(argv: list[str], cwd: Path, timeout: int = 20, env_extra: dict[str, str] | None = None) -> tuple[int, str, str]:
    env = {**os.environ, "PYTHONDONTWRITEBYTECODE": "1"}
    if env_extra:
        env.update(env_extra)
    try:
        proc = subprocess.run(
            argv,
            cwd=str(cwd),
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout,
            env=env,
            creationflags=NO_WINDOW,
        )
        return proc.returncode, proc.stdout, proc.stderr
    except subprocess.TimeoutExpired:
        return 124, "", f"command timed out after {timeout}s: {' '.join(argv[:3])}"
    except OSError as exc:
        return 127, "", str(exc)


def _strip_yaml_comment(line: str) -> str:
    in_single = False
    in_double = False
    for idx, ch in enumerate(line):
        if ch == "'" and not in_double:
            in_single = not in_single
        elif ch == '"' and not in_single:
            in_double = not in_double
        elif ch == "#" and not in_single and not in_double:
            if idx == 0 or line[idx - 1].isspace():
                return line[:idx].rstrip()
    return line.rstrip()


def _split_inline_yaml_list(inner: str) -> list[str]:
    if not inner:
        return []
    items: list[str] = []
    buf: list[str] = []
    q: str | None = None
    for ch in inner:
        if q:
            q = None if ch == q else q
            if q is not None:
                buf.append(ch)
            continue
        if ch in ("'", '"'):
            q = ch
        elif ch == ",":
            tok = "".join(buf).strip()
            if tok:
                items.append(tok)
            buf = []
        else:
            buf.append(ch)
    tok = "".join(buf).strip()
    if tok:
        items.append(tok)
    return items


def _parse_yaml_scalar(raw: str) -> Any:
    val = raw.strip()
    if not val:
        return ""
    if val == "[]":
        return []
    if val.startswith("[") and val.endswith("]"):
        return _split_inline_yaml_list(val[1:-1].strip())
    if (val.startswith('"') and val.endswith('"')) or (val.startswith("'") and val.endswith("'")):
        if val[0] == '"':
            try:
                return json.loads(val)
            except ValueError:
                return val[1:-1]
        return val[1:-1].replace("''", "'")
    low = val.lower()
    if low == "true":
        return True
    if low == "false":
        return False
    if low in ("null", "~"):
        return None
    return val


def parse_primitives_text(text: str, suffix: str = ".yaml") -> dict[str, Any]:
    """Parse primitives.yaml (clean YAML subset) or primitives.json without external deps."""
    stripped = text.lstrip()
    if suffix.lower() == ".json" or stripped.startswith("{"):
        data = json.loads(text)
        if not isinstance(data, dict):
            raise ValueError("primitives file root must be a JSON object")
        return data

    result: dict[str, Any] = {"primitives": [], "invariants": []}
    section: str | None = None
    current: dict[str, Any] | None = None
    active_list_key: str | None = None
    active_list_indent = 0

    for lineno, raw_line in enumerate(text.splitlines(), 1):
        line = _strip_yaml_comment(raw_line)
        if not line.strip():
            continue
        indent = len(line) - len(line.lstrip(" "))
        trimmed = line.strip()

        if indent == 0 and trimmed.endswith(":"):
            key = trimmed[:-1].strip()
            section = key
            if key not in result:
                result[key] = []
            current = None
            active_list_key = None
            continue

        if indent == 0 and ":" in trimmed:
            key, rest = trimmed.split(":", 1)
            val = _parse_yaml_scalar(rest)
            result[key.strip()] = val
            section = None
            current = None
            active_list_key = None
            continue

        if section is None:
            raise ValueError(f"line {lineno}: unexpected indented entry outside top-level section")

        if trimmed.startswith("- "):
            if active_list_key and current is not None and indent > active_list_indent:
                current.setdefault(active_list_key, []).append(_parse_yaml_scalar(trimmed[2:]))
                continue
            item: dict[str, Any] = {}
            rest = trimmed[2:].strip()
            if rest:
                if ":" not in rest:
                    raise ValueError(f"line {lineno}: expected 'key: value' after '- '")
                k, v = rest.split(":", 1)
                k = k.strip()
                parsed_v = _parse_yaml_scalar(v)
                item[k] = [] if v.strip() == "" else parsed_v
                active_list_key = k if v.strip() == "" else None
                active_list_indent = indent
            else:
                active_list_key = None
            if not isinstance(result.get(section), list):
                result[section] = []
            result[section].append(item)
            current = item
            continue

        if current is None:
            raise ValueError(f"line {lineno}: field before list item in section '{section}'")
        if ":" not in trimmed:
            raise ValueError(f"line {lineno}: expected 'key: value'")
        k, v = trimmed.split(":", 1)
        k = k.strip()
        if v.strip() == "":
            current[k] = []
            active_list_key = k
            active_list_indent = indent
        else:
            current[k] = _parse_yaml_scalar(v)
            active_list_key = None

    return result


def find_primitives_file(root: Path, explicit: str | None = None) -> Path | None:
    if explicit:
        p = Path(explicit)
        return p if p.is_absolute() else (root / p)
    for rel in PRIMITIVES_CANDIDATES:
        cand = root / rel
        if cand.is_file():
            return cand
    return None


def find_adr_dirs(root: Path) -> list[Path]:
    return [root / rel for rel in ADR_DIR_CANDIDATES if (root / rel).is_dir()]


def load_primitives_map(root: Path, explicit: str | None = None) -> tuple[Path, dict[str, Any]]:
    path = find_primitives_file(root, explicit)
    if path is None or not path.is_file():
        raise FileNotFoundError("no primitives catalog found (.deepmodebot/primitives.yaml or primitives.yaml)")
    text = path.read_text(encoding="utf-8")
    data = parse_primitives_text(text, path.suffix)
    return path, data


def check_adrs(root: Path) -> dict[str, Any]:
    dirs = find_adr_dirs(root)
    errors: list[str] = []
    adrs: list[dict[str, Any]] = []
    seen_nums: dict[str, str] = {}
    superseded_refs: list[tuple[str, str]] = []

    for d in dirs:
        for md in sorted(d.glob("*.md")):
            if md.name.lower() in ("readme.md", "index.md", "template.md"):
                continue
            rel = md.relative_to(root).as_posix()
            m = ADR_FILE_RE.match(md.name)
            num = m.group(1) if m else ""
            if num:
                if num in seen_nums:
                    errors.append(f"ADR number collision {num}: {seen_nums[num]} and {rel}")
                else:
                    seen_nums[num] = rel
            else:
                errors.append(f"ADR filename missing numeric prefix NNNN-: {rel}")

            txt = md.read_text(encoding="utf-8", errors="replace")
            status_m = ACCEPTED_RE.search(txt)
            sup_m = SUPERSEDED_RE.search(txt)
            status = status_m.group(1).lower() if status_m else ""
            superseded_by = sup_m.group(1) if sup_m and sup_m.group(1) else None
            if not status:
                errors.append(f"{rel}: missing 'Status: accepted | superseded by NNNN'")
            if not DATE_RE.search(txt):
                errors.append(f"{rel}: missing 'Date: YYYY-MM-DD'")
            if not DECISION_SEC_RE.search(txt):
                errors.append(f"{rel}: missing '## Decision' section")
            if not WHY_SEC_RE.search(txt):
                errors.append(f"{rel}: missing '## Why' (or '## Context') section")
            if not REVISIT_RE.search(txt):
                errors.append(f"{rel}: missing '## Revisit if' section (concrete flip conditions)")
            if superseded_by:
                superseded_refs.append((rel, superseded_by))

            adrs.append({
                "path": rel,
                "number": num,
                "status": status or "missing",
                "superseded": bool(sup_m),
                "superseded_by": superseded_by,
            })

    for rel, target_num in superseded_refs:
        if target_num not in seen_nums:
            errors.append(f"{rel}: superseded by {target_num}, but no ADR {target_num}-*.md exists")

    return {
        "ok": len(errors) == 0,
        "dirs": [d.relative_to(root).as_posix() for d in dirs],
        "count": len(adrs),
        "adrs": adrs,
        "errors": errors,
    }


def check_primitives(root: Path, explicit: str | None = None) -> dict[str, Any]:
    try:
        path, data = load_primitives_map(root, explicit)
    except (FileNotFoundError, ValueError, OSError) as exc:
        return {"ok": False, "file": explicit or "", "primitives": 0, "invariants": 0, "errors": [str(exc)]}

    errors: list[str] = []
    primitives = data.get("primitives")
    invariants = data.get("invariants", [])
    if not isinstance(primitives, list) or not primitives:
        errors.append("primitives list is empty or invalid")
        primitives = []
    if not isinstance(invariants, list):
        errors.append("invariants must be a list")
        invariants = []

    seen_p: set[str] = set()
    for idx, entry in enumerate(primitives):
        if not isinstance(entry, dict):
            errors.append(f"primitives[{idx}] must be an object")
            continue
        pid = str(entry.get("id") or "").strip()
        if not pid:
            errors.append(f"primitives[{idx}] missing id")
            continue
        if pid in seen_p:
            errors.append(f"duplicate primitive id: {pid}")
        seen_p.add(pid)
        if not str(entry.get("name") or "").strip():
            errors.append(f"primitive {pid} missing name")
        if not str(entry.get("group") or "").strip():
            errors.append(f"primitive {pid} missing group")
        summary = str(entry.get("summary") or "")
        if not summary.strip():
            errors.append(f"primitive {pid} missing summary")
        elif "\n" in summary:
            errors.append(f"primitive {pid} summary must be a single line")
        elif len(summary) > MAX_SUMMARY_CHARS:
            errors.append(f"primitive {pid} summary is {len(summary)} chars (max {MAX_SUMMARY_CHARS})")

        for field in ("code", "docs", "adrs"):
            raw_list = entry.get(field, [])
            if raw_list is None:
                raw_list = []
            if isinstance(raw_list, str):
                raw_list = [raw_list] if raw_list.strip() else []
            if not isinstance(raw_list, list):
                errors.append(f"primitive {pid}.{field} must be a list")
                continue
            if field == "code" and not raw_list:
                errors.append(f"primitive {pid} must declare at least one code path")
            for raw_p in raw_list:
                rel = _norm_rel(str(raw_p))
                if not rel:
                    continue
                target = root / rel
                if not target.exists():
                    errors.append(f"primitive {pid}.{field}: path does not exist on disk: {rel}")
                    continue
                if field == "adrs" and target.is_file():
                    adr_txt = target.read_text(encoding="utf-8", errors="replace")
                    if SUPERSEDED_RE.search(adr_txt):
                        errors.append(f"primitive {pid}.adrs links superseded ADR {rel}; swap to its successor")

    seen_i: set[str] = set()
    for idx, inv in enumerate(invariants):
        if not isinstance(inv, dict):
            errors.append(f"invariants[{idx}] must be an object")
            continue
        iid = str(inv.get("id") or "").strip()
        if not iid:
            errors.append(f"invariants[{idx}] missing id")
            continue
        if iid in seen_i:
            errors.append(f"duplicate invariant id: {iid}")
        seen_i.add(iid)
        summary = str(inv.get("summary") or "")
        if not summary.strip():
            errors.append(f"invariant {iid} missing summary")
        elif "\n" in summary or len(summary) > MAX_SUMMARY_CHARS:
            errors.append(f"invariant {iid} summary must be single-line <= {MAX_SUMMARY_CHARS} chars")
        for raw_p in inv.get("docs") or []:
            rel = _norm_rel(str(raw_p))
            if rel and not (root / rel).exists():
                errors.append(f"invariant {iid}.docs: path does not exist on disk: {rel}")

    return {
        "ok": len(errors) == 0,
        "file": path.relative_to(root).as_posix() if path.is_relative_to(root) else str(path),
        "primitives": len(primitives),
        "invariants": len(invariants),
        "errors": errors,
    }


def _git_changed_files(root: Path, base: str | None = None, head: str = "HEAD") -> list[str]:
    changed: set[str] = set()
    if base:
        rc, out, _ = _run_cmd(["git", "diff", "--name-only", f"{base}...{head}"], root, timeout=15)
        if rc == 0:
            changed.update(_norm_rel(ln) for ln in out.splitlines() if ln.strip())
    for args in (
        ["git", "diff", "--name-only"],
        ["git", "diff", "--cached", "--name-only"],
        ["git", "ls-files", "--others", "--exclude-standard"],
    ):
        rc, out, _ = _run_cmd(args, root, timeout=15)
        if rc == 0:
            changed.update(_norm_rel(ln) for ln in out.splitlines() if ln.strip())
    return sorted(f for f in changed if f)


def classify_primitives(
    root: Path,
    base: str | None = None,
    head: str = "HEAD",
    explicit_files: list[str] | None = None,
    primitives_file: str | None = None,
) -> dict[str, Any]:
    files = sorted({_norm_rel(f) for f in (explicit_files or _git_changed_files(root, base, head)) if _norm_rel(f)})
    high_risk_hits = [f for f in files if HIGH_RISK_PATH_RE.search(f)]
    touched: list[dict[str, Any]] = []
    adrs_to_read: set[str] = set()
    map_rel = ""
    adds_map = False

    path = find_primitives_file(root, primitives_file)
    if path and path.is_file():
        map_rel = path.relative_to(root).as_posix() if path.is_relative_to(root) else str(path)
        data = parse_primitives_text(path.read_text(encoding="utf-8"), path.suffix)
        adds_map = map_rel in files
        for entry in data.get("primitives") or []:
            if not isinstance(entry, dict):
                continue
            code_roots = [_norm_rel(c) for c in (entry.get("code") or []) if _norm_rel(c)]
            hits = [
                f for f in files
                if any(f == cr or f.startswith(cr + "/") for cr in code_roots)
            ]
            if hits:
                entry_adrs = [_norm_rel(a) for a in (entry.get("adrs") or []) if _norm_rel(a)]
                adrs_to_read.update(entry_adrs)
                relation = "adds" if adds_map and any(HIGH_RISK_PATH_RE.search(h) for h in hits) else "extends"
                touched.append({
                    "id": entry.get("id"),
                    "name": entry.get("name"),
                    "group": entry.get("group"),
                    "relation": relation,
                    "files": hits,
                    "adrs": entry_adrs,
                })

    if high_risk_hits or any(t["relation"] == "adds" for t in touched):
        rollup, risk = "adds", "high"
    elif touched:
        rollup, risk = "extends", "medium"
    else:
        rollup, risk = "composes", "low"

    door = "one-way" if risk == "high" else "two-way"
    touches_text = ", ".join(f"{t['id']} ({t['relation']})" for t in touched) if touched else "none (composes)"
    recap_lines = [
        "<!-- system-recap:start -->",
        "## System recap",
        "",
        f"Risk: {risk}",
        f"Door: {door}",
        f"Touches: {touches_text}",
        "",
        "```mermaid",
        "flowchart LR",
    ]
    if touched:
        for idx, t in enumerate(touched):
            node = f"P{idx}"
            label = str(t["id"]).replace('"', "'")
            recap_lines.append(f'    Change["PR Change"] --> {node}["{label} ({t["relation"]})"]')
    else:
        recap_lines.append('    Change["PR Change"] --> CallSite["Wiring / Call Sites (composes)"]')
    recap_lines += ["```", "<!-- system-recap:end -->"]

    return {
        "ok": True,
        "primitives_file": map_rel,
        "files": files,
        "touched": touched,
        "adrs_to_read": sorted(adrs_to_read),
        "high_risk_paths": high_risk_hits,
        "rollup": rollup,
        "risk": risk,
        "recommended_door": door,
        "recap_markdown": "\n".join(recap_lines),
    }


def init_primitives_catalog(root: Path, force: bool = False) -> dict[str, Any]:
    target = root / ".deepmodebot" / "primitives.yaml"
    if target.exists() and not force:
        return {"ok": True, "action": "exists", "file": ".deepmodebot/primitives.yaml"}
    target.parent.mkdir(parents=True, exist_ok=True)
    candidates: list[tuple[str, str, str, str]] = []
    for folder, group, summary in (
        ("src", "core", "Primary application source modules"),
        ("lib", "core", "Shared runtime libraries and helpers"),
        ("app", "surface", "Application routes and user-facing entrypoints"),
        ("bin", "surface", "CLI entrypoints and command dispatch"),
        ("scripts", "tooling", "Automation and verification scripts"),
    ):
        if (root / folder).exists():
            candidates.append((folder, folder.title(), group, summary))
    if not candidates:
        first_file = next(
            (p.relative_to(root).as_posix() for p in sorted(root.iterdir()) if p.is_file() and not p.name.startswith(".")),
            "README.md",
        )
        if not (root / first_file).exists():
            first_file = ".deepmodebot/primitives.yaml"
        candidates.append(("core", "Core", "core", "Primary repository entrypoint"))
        code_map = {"core": [first_file]}
    else:
        code_map = {cid: [cid] for cid, _, _, _ in candidates}

    lines = ["# Primitives catalog — read before adding or changing building blocks.", "primitives:"]
    for cid, name, group, summary in candidates:
        lines += [
            f"  - id: {cid}",
            f"    name: {name}",
            f"    group: {group}",
            f"    summary: {summary}",
            f"    code: [{', '.join(code_map[cid])}]",
            "    docs: []",
            "    adrs: []",
        ]
    lines += [
        "",
        "invariants:",
        "  - id: single-verify-gate",
        "    summary: Local verification matches CI and runs before shipping",
        "    docs: []",
        "",
    ]
    target.write_text("\n".join(lines), encoding="utf-8")
    return {"ok": True, "action": "created", "file": ".deepmodebot/primitives.yaml", "primitives": len(candidates)}


def _extract_pr_body_from_cmd(cmd: str, root: Path) -> tuple[str | None, str | None]:
    """Extract --body/-b or --body-file/-F content from a `gh pr create` command."""
    try:
        tokens = shlex.split(cmd, posix=(os.name != "nt"))
    except ValueError:
        tokens = cmd.split()

    def _unquote(tok: str) -> str:
        if len(tok) >= 2 and tok[0] == tok[-1] and tok[0] in ("'", '"'):
            return tok[1:-1]
        return tok

    i = 0
    while i < len(tokens):
        tok = tokens[i]
        if tok in ("--body", "-b") and i + 1 < len(tokens):
            return _unquote(tokens[i + 1]).replace("\\n", "\n"), None
        if tok.startswith("--body="):
            return _unquote(tok.split("=", 1)[1]).replace("\\n", "\n"), None
        if tok in ("--body-file", "-F") and i + 1 < len(tokens):
            bf = _unquote(tokens[i + 1])
            if bf == "-":
                return None, "stdin body-file '-' cannot be statically verified; pass --body-file <file>"
            p = Path(bf) if Path(bf).is_absolute() else (root / bf)
            if not p.is_file():
                return None, f"PR body file not found: {bf}"
            return p.read_text(encoding="utf-8", errors="replace"), None
        if tok.startswith("--body-file="):
            bf = _unquote(tok.split("=", 1)[1])
            p = Path(bf) if Path(bf).is_absolute() else (root / bf)
            if not p.is_file():
                return None, f"PR body file not found: {bf}"
            return p.read_text(encoding="utf-8", errors="replace"), None
        i += 1
    return None, None


def _validate_mermaid_blocks(text: str) -> list[str]:
    issues: list[str] = []
    fences = list(re.finditer(r"```mermaid\s*\r?\n(.*?)```", text, re.S | re.I))
    if text.lower().count("```mermaid") > len(fences):
        issues.append("unclosed ```mermaid fenced block in PR body")
    for idx, m in enumerate(fences, 1):
        body = m.group(1).strip()
        if not body:
            issues.append(f"mermaid block #{idx} is empty")
            continue
        is_seq = body.splitlines()[0].strip().lower().startswith("sequencediagram")
        if is_seq:
            for ln in body.splitlines()[1:]:
                if ";" in ln:
                    issues.append(f"mermaid sequenceDiagram block #{idx} contains ';' which breaks GitHub rendering")
                    break
    return issues


def check_orphan_cleanup_todos(root: Path, base: str | None = None) -> list[str]:
    """Detect newly added TODO/FIXME remove/delete comments lacking a tracking issue ref."""
    diffs: list[str] = []
    if base:
        rc, out, _ = _run_cmd(["git", "diff", "-U0", f"{base}...HEAD"], root, timeout=15)
        if rc == 0 and out:
            diffs.append(out)
    for args in (["git", "diff", "-U0", "--cached"], ["git", "diff", "-U0"]):
        rc, out, _ = _run_cmd(args, root, timeout=15)
        if rc == 0 and out:
            diffs.append(out)
    findings: list[str] = []
    seen: set[str] = set()
    for diff_text in diffs:
        cur_file = ""
        for ln in diff_text.splitlines():
            if ln.startswith("+++ b/"):
                cur_file = ln[6:].strip()
                continue
            if not ln.startswith("+") or ln.startswith("+++"):
                continue
            if cur_file.startswith(".scratch/") or TEST_FILE_RE.search(cur_file):
                continue
            added = ln[1:]
            if ORPHAN_CLEANUP_COMMENT_RE.search(added) and not ISSUE_REF_RE.search(added):
                key = f"{cur_file}:{added.strip()[:80]}"
                if key not in seen:
                    seen.add(key)
                    findings.append(f"{cur_file}: untracked cleanup comment without issue ref (#N): {added.strip()[:100]}")
    return findings


def check_pr_contract(
    root: Path,
    body: str,
    base: str | None = None,
    check_diff: bool = False,
) -> dict[str, Any]:
    errors: list[str] = []
    warnings: list[str] = []
    text = body or ""
    if not text.strip():
        return {
            "ok": False,
            "door": None,
            "cleanup": None,
            "risk": None,
            "errors": [
                "PR body is empty; required contract sections: ## Intent, Door: two-way|one-way, "
                "Cleanup: none|needed (#N)|done, ## Why, ## Testing, ## System recap (Risk + Touches)"
            ],
            "warnings": [],
        }

    if not re.search(r"^\s*##\s+Intent\b", text, re.I | re.M):
        errors.append("PR body missing '## Intent' section")
    door_m = re.search(r"(?:^|\n)\s*(?:\*\*)?Door(?:\*\*)?\s*:\s*(two-way|one-way)\b", text, re.I)
    door = door_m.group(1).lower() if door_m else None
    if not door:
        errors.append("PR body missing 'Door: two-way' or 'Door: one-way'")

    cleanup_m = re.search(r"(?:^|\n)\s*(?:\*\*)?Cleanup(?:\*\*)?\s*:\s*(.+)", text, re.I)
    cleanup_raw = cleanup_m.group(1).strip() if cleanup_m else ""
    if not cleanup_raw:
        errors.append("PR body missing 'Cleanup: none | needed (#<issue>) | done'")
    elif cleanup_raw.lower().startswith("needed") and not ISSUE_REF_RE.search(cleanup_raw):
        errors.append("PR body has 'Cleanup: needed' without a linked issue number (#123 or URL)")
    elif not re.match(r"^(?:none|needed|done)\b", cleanup_raw, re.I):
        errors.append(f"PR body Cleanup must start with none, needed (#N), or done (got: {cleanup_raw[:40]})")

    if not re.search(r"^\s*##\s+(?:Why|Scope)\b", text, re.I | re.M):
        errors.append("PR body missing '## Why' (or '## Scope') section")
    if not re.search(r"^\s*##\s+(?:Testing|Verification)\b", text, re.I | re.M):
        errors.append("PR body missing '## Testing' (or '## Verification') section")
    if not re.search(r"^\s*##\s+System\s+recap\b", text, re.I | re.M):
        errors.append("PR body missing '## System recap' section")

    risk_m = re.search(r"(?:^|\n)\s*(?:\*\*)?Risk(?:\*\*)?\s*:\s*(low|medium|high)\b", text, re.I)
    risk = risk_m.group(1).lower() if risk_m else None
    if not risk:
        errors.append("PR System recap missing 'Risk: low | medium | high'")
    if not re.search(r"(?:^|\n)\s*(?:\*\*)?Touches(?:\*\*)?\s*:", text, re.I):
        errors.append("PR System recap missing 'Touches: <primitive> (composes|extends|adds)'")

    if door == "one-way" and risk == "low":
        errors.append("PR marks 'Door: one-way' with 'Risk: low'; one-way doors must be medium or high risk")

    errors.extend(_validate_mermaid_blocks(text))

    if check_diff:
        changed = _git_changed_files(root, base)
        high_risk = [f for f in changed if HIGH_RISK_PATH_RE.search(f)]
        if high_risk and door == "two-way":
            warnings.append(f"diff touches sensitive path(s) ({', '.join(high_risk[:3])}) while Door is two-way")
        edited_tests = [f for f in changed if TEST_FILE_RE.search(f)]
        edited_prod = [f for f in changed if CODE_FILE_RE.search(f) and not TEST_FILE_RE.search(f)]
        if edited_tests and edited_prod and not re.search(r"test\s+expectation|assertion|why.*test|unchanged\s+expectation", text, re.I):
            warnings.append("diff edits both production code and tests; explain any changed test expectations under ## Testing")
        errors.extend(check_orphan_cleanup_todos(root, base))

    return {
        "ok": len(errors) == 0,
        "door": door,
        "cleanup": cleanup_raw or None,
        "risk": risk,
        "errors": errors,
        "warnings": warnings,
    }


def load_ship_config(root: Path, explicit: str | None = None) -> tuple[Path | None, dict[str, Any]]:
    path: Path | None = None
    if explicit:
        p = Path(explicit)
        path = p if p.is_absolute() else (root / p)
    else:
        for rel in SHIP_CONFIG_CANDIDATES:
            cand = root / rel
            if cand.is_file():
                path = cand
                break
    cfg = json.loads(json.dumps(DEFAULT_SHIP_CONFIG))
    if path and path.is_file():
        raw = "\n".join(ln for ln in path.read_text(encoding="utf-8").splitlines() if not re.match(r"^\s*//", ln))
        loaded = json.loads(raw)
        if not isinstance(loaded, dict):
            raise ValueError("ship-pr config must be a JSON object")
        for key in ("humanApprovalFor", "autoMergeFor", "mergeMethod", "deployCheck"):
            if key in loaded:
                cfg[key] = loaded[key]
        if isinstance(loaded.get("reviewers"), dict):
            cfg["reviewers"].update(loaded["reviewers"])
    if cfg["mergeMethod"] not in ("squash", "merge", "rebase"):
        raise ValueError("ship-pr mergeMethod must be squash, merge, or rebase")
    return path, cfg


def _norm_login(login: str) -> str:
    return re.sub(r"\[bot\]$", "", str(login or "").strip(), flags=re.I).lower()


def _normalize_pr_state(raw: dict[str, Any]) -> dict[str, Any]:
    pr = (
        raw.get("data", {}).get("repository", {}).get("pullRequest")
        or raw.get("repository", {}).get("pullRequest")
        or raw.get("pullRequest")
        or raw
    )
    checks_raw = (
        pr.get("checks")
        if isinstance(pr.get("checks"), list)
        else (
            (pr.get("commits", {}).get("nodes") or [{}])[-1]
            .get("commit", {})
            .get("statusCheckRollup", {})
            .get("contexts", {})
            .get("nodes", [])
        )
    )
    failing: list[str] = []
    pending: list[str] = []
    passed_checks: set[str] = set()
    for chk in checks_raw or []:
        name = str(chk.get("name") or chk.get("context") or "check")
        status = str(chk.get("status") or chk.get("state") or "").upper()
        conclusion = str(chk.get("conclusion") or "").upper()
        if status in ("IN_PROGRESS", "QUEUED", "PENDING", "WAITING", "EXPECTED") or (status == "COMPLETED" and not conclusion):
            pending.append(name)
        elif conclusion in ("FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE") or status in ("FAILURE", "ERROR"):
            failing.append(name)
        else:
            passed_checks.add(name.lower())

    reviews_raw = pr.get("reviews") if isinstance(pr.get("reviews"), list) else pr.get("latestReviews", {}).get("nodes", [])
    reviewer_logins: set[str] = set()
    changes_requested = False
    approved_by_human = str(pr.get("reviewDecision") or "").upper() == "APPROVED"
    for rev in reviews_raw or []:
        login = rev.get("author", {}).get("login") if isinstance(rev.get("author"), dict) else rev.get("author")
        state = str(rev.get("state") or "").upper()
        if login:
            reviewer_logins.add(_norm_login(str(login)))
        if state == "CHANGES_REQUESTED":
            changes_requested = True
        if state == "APPROVED" and login and not str(login).lower().endswith("[bot]"):
            approved_by_human = True

    threads_raw = pr.get("unresolvedThreads") if isinstance(pr.get("unresolvedThreads"), list) else pr.get("reviewThreads", {}).get("nodes", [])
    unresolved = [t for t in (threads_raw or []) if not t.get("isResolved") and not t.get("isOutdated")]

    merge_sha = pr.get("mergeCommit", {}).get("oid") if isinstance(pr.get("mergeCommit"), dict) else pr.get("mergeSha")
    return {
        "number": pr.get("number"),
        "url": pr.get("url") or "",
        "state": str(pr.get("state") or "OPEN").upper(),
        "isDraft": bool(pr.get("isDraft")),
        "mergeable": str(pr.get("mergeable") or "MERGEABLE").upper(),
        "mergeStateStatus": str(pr.get("mergeStateStatus") or "CLEAN").upper(),
        "headSha": pr.get("headRefOid") or pr.get("headSha") or "",
        "mergeSha": merge_sha or "",
        "failingChecks": failing,
        "pendingChecks": pending,
        "passedChecks": sorted(passed_checks),
        "reviewerLogins": sorted(reviewer_logins),
        "changesRequested": changes_requested,
        "unresolvedCount": len(unresolved),
        "approvedByHuman": approved_by_human,
    }


def decide_ship_tick(
    state: dict[str, Any],
    cfg: dict[str, Any],
    risk: str = "low",
    door: str = "two-way",
    deploy_verified: bool = False,
) -> tuple[int, dict[str, Any]]:
    eff_risk = "high" if door == "one-way" else risk
    if state["state"] == "MERGED":
        if cfg.get("deployCheck") and not deploy_verified:
            return 10, {"action": "verify-deploy", "risk": eff_risk, "mergeSha": state["mergeSha"], "reason": "PR merged; verify running/deployed SHA via deployCheck"}
        return 0, {"action": "done", "risk": eff_risk, "mergeSha": state["mergeSha"], "reason": "PR merged and post-merge verification complete"}
    if state["state"] == "CLOSED":
        return 0, {"action": "stop", "risk": eff_risk, "reason": "PR is closed without merging"}
    if state["isDraft"]:
        return 10, {"action": "mark-ready", "risk": eff_risk, "reason": "PR is draft; run one simplify pass (reuse shared primitives, delete dead code) then mark ready so CI and reviewers run"}
    if state["mergeable"] == "CONFLICTING":
        return 10, {"action": "resolve-conflicts", "risk": eff_risk, "reason": "PR has merge conflicts with base branch"}
    if state["mergeStateStatus"] == "BEHIND":
        return 10, {"action": "update-branch", "risk": eff_risk, "reason": "PR branch is behind base branch"}
    if state["failingChecks"]:
        return 10, {"action": "fix-ci", "risk": eff_risk, "failing": state["failingChecks"], "reason": f"failing checks: {', '.join(state['failingChecks'])}"}
    if state["pendingChecks"]:
        return 20, {"action": "wait-ci", "risk": eff_risk, "pending": state["pendingChecks"], "reason": f"waiting on checks: {', '.join(state['pendingChecks'])}"}

    req_reviewers = list(cfg.get("reviewers", {}).get(eff_risk, []))
    if eff_risk in ("medium", "high") and not req_reviewers and eff_risk not in cfg.get("humanApprovalFor", []):
        return 0, {"action": "park-config", "risk": eff_risk, "reason": f"no reviewer configured for {eff_risk} risk"}
    missing_reviewers = [
        r for r in req_reviewers
        if _norm_login(r) not in state["reviewerLogins"] and r.lower() not in state["passedChecks"]
    ]
    if missing_reviewers:
        return 20, {"action": "wait-review", "risk": eff_risk, "missingReviewers": missing_reviewers, "reason": f"waiting for reviewer(s): {', '.join(missing_reviewers)}"}
    if state["changesRequested"] or state["unresolvedCount"] > 0:
        return 10, {"action": "address-review", "risk": eff_risk, "unresolved": state["unresolvedCount"], "reason": "address requested changes and unresolved review threads"}
    if eff_risk in cfg.get("humanApprovalFor", []) and not state["approvedByHuman"]:
        return 0, {"action": "park-human", "risk": eff_risk, "reason": f"risk={eff_risk} (door={door}) requires human approval before merge"}
    if eff_risk not in cfg.get("autoMergeFor", []) and not state["approvedByHuman"]:
        return 0, {"action": "park-policy", "risk": eff_risk, "reason": f"autoMergeFor policy excludes risk={eff_risk}"}
    return 10, {
        "action": "ready-to-merge",
        "risk": eff_risk,
        "mergeMethod": cfg["mergeMethod"],
        "headSha": state["headSha"],
        "reason": f"all checks and policy gates green for risk={eff_risk}",
    }


def _friction_db_path(root: Path) -> Path:
    return root / ".scratch" / "agentic-loop" / "friction.db"


def _friction_md_path(root: Path) -> Path:
    return root / ".scratch" / "agentic-loop" / "friction.md"


def _open_friction_db(root: Path) -> sqlite3.Connection:
    db_path = _friction_db_path(root)
    db_path.parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(str(db_path), timeout=10)
    conn.row_factory = sqlite3.Row
    conn.execute("PRAGMA journal_mode=WAL")
    conn.execute("PRAGMA busy_timeout=5000")
    conn.execute(
        """CREATE TABLE IF NOT EXISTS friction_items (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            fingerprint TEXT UNIQUE NOT NULL,
            title TEXT NOT NULL,
            what_happened TEXT NOT NULL,
            wanted TEXT NOT NULL,
            repro TEXT NOT NULL,
            cost TEXT NOT NULL,
            investigation TEXT NOT NULL,
            files_json TEXT NOT NULL,
            priority TEXT NOT NULL,
            needs_decision INTEGER NOT NULL DEFAULT 0,
            status TEXT NOT NULL DEFAULT 'open',
            occurrences INTEGER NOT NULL DEFAULT 1,
            session_id TEXT NOT NULL DEFAULT '',
            github_url TEXT NOT NULL DEFAULT '',
            resolution TEXT NOT NULL DEFAULT '',
            created_at REAL NOT NULL,
            updated_at REAL NOT NULL
        )"""
    )
    conn.execute(
        """CREATE TABLE IF NOT EXISTS friction_attestations (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            session_id TEXT NOT NULL,
            kind TEXT NOT NULL,
            checked_note TEXT NOT NULL,
            item_id INTEGER,
            created_at REAL NOT NULL
        )"""
    )
    conn.commit()
    return conn


def _render_friction_md(root: Path, conn: sqlite3.Connection) -> None:
    rows = conn.execute(
        "SELECT * FROM friction_items ORDER BY CASE status WHEN 'open' THEN 0 ELSE 1 END, priority ASC, occurrences DESC, id ASC"
    ).fetchall()
    lines = ["# Agentic Loop Friction Log", ""]
    if not rows:
        lines.append("_No friction items recorded yet._")
    else:
        lines.append("| ID | Pri | Status | Hits | Decision | Title | Cost |")
        lines.append("|---|---|---|---|---|---|---|")
        for r in rows:
            dec = "needs-decision" if r["needs_decision"] else "-"
            lines.append(f"| F{r['id']} | {r['priority']} | {r['status']} | {r['occurrences']} | {dec} | {r['title']} | {r['cost']} |")
        lines.append("")
        for r in rows:
            files = ", ".join(json.loads(r["files_json"]))
            lines += [
                f"## F{r['id']} [{r['priority']}] {r['title']} ({r['status']})",
                f"- **What happened:** {r['what_happened']}",
                f"- **Wanted:** {r['wanted']}",
                f"- **Repro:** {r['repro']}",
                f"- **Cost:** {r['cost']}",
                f"- **Investigation:** {r['investigation']}",
                f"- **Files:** {files or 'n/a'}",
                "",
            ]
    _friction_md_path(root).write_text("\n".join(lines), encoding="utf-8")


def friction_file(
    root: Path,
    title: str,
    what: str,
    wanted: str,
    repro: str,
    cost: str,
    investigation: str,
    files: list[str],
    priority: str,
    needs_decision: bool = False,
    session_id: str = "",
    to_github: bool = False,
) -> dict[str, Any]:
    pri = priority.upper().strip()
    if pri not in VALID_PRIORITIES:
        raise ValueError(f"priority must be one of {', '.join(VALID_PRIORITIES)}")
    for label, val in (("title", title), ("what", what), ("wanted", wanted), ("repro", repro), ("cost", cost)):
        if len(val.strip()) < 4:
            raise ValueError(f"friction --{label} must be descriptive (>= 4 chars)")
        if SECRET_LEAK_RE.search(val):
            raise ValueError(f"friction --{label} appears to contain a secret/token; redact before filing")
    if SECRET_LEAK_RE.search(investigation):
        raise ValueError("friction --investigation appears to contain a secret/token; redact before filing")

    norm_files = sorted({_norm_rel(f) for f in files if _norm_rel(f)})
    fp_src = f"{title.strip().lower()}|{repro.strip().lower()}|{'|'.join(norm_files)}"
    fp = hashlib.sha256(fp_src.encode("utf-8")).hexdigest()[:24]
    now = time.time()

    with _open_friction_db(root) as conn:
        existing = conn.execute("SELECT * FROM friction_items WHERE fingerprint = ?", (fp,)).fetchone()
        if existing:
            item_id = int(existing["id"])
            action = "reused"
            conn.execute(
                "UPDATE friction_items SET occurrences = occurrences + 1, status = 'open', updated_at = ?, session_id = ? WHERE id = ?",
                (now, session_id or existing["session_id"], item_id),
            )
            gh_url = str(existing["github_url"] or "")
        else:
            action = "filed"
            cur = conn.execute(
                """INSERT INTO friction_items
                   (fingerprint, title, what_happened, wanted, repro, cost, investigation, files_json,
                    priority, needs_decision, status, occurrences, session_id, github_url, resolution, created_at, updated_at)
                   VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'open', 1, ?, '', '', ?, ?)""",
                (
                    fp,
                    title.strip(),
                    what.strip(),
                    wanted.strip(),
                    repro.strip(),
                    cost.strip(),
                    investigation.strip() or "Preliminary investigation pending",
                    json.dumps(norm_files),
                    pri,
                    1 if needs_decision else 0,
                    session_id,
                    now,
                    now,
                ),
            )
            item_id = int(cur.lastrowid)
            gh_url = ""

        if to_github and not gh_url:
            labels = ["friction", pri] + (["needs-decision"] if needs_decision else [])
            body = (
                f"### What happened\n{what.strip()}\n\n"
                f"### What you wanted\n{wanted.strip()}\n\n"
                f"### How to reproduce\n{repro.strip()}\n\n"
                f"### Cost\n{cost.strip()}\n\n"
                f"### Preliminary investigation\n{investigation.strip() or 'n/a'}\n\n"
                f"### Relevant files\n" + ("\n".join(f"- `{f}`" for f in norm_files) or "n/a")
            )
            rc, out, _ = _run_cmd(
                ["gh", "issue", "create", "--title", f"[friction] {title.strip()}", "--body", body, "--label", ",".join(labels)],
                root,
                timeout=30,
            )
            if rc == 0 and out.strip():
                gh_url = out.strip().splitlines()[-1].strip()
                conn.execute("UPDATE friction_items SET github_url = ? WHERE id = ?", (gh_url, item_id))

        conn.execute(
            "INSERT INTO friction_attestations (session_id, kind, checked_note, item_id, created_at) VALUES (?, 'filed', ?, ?, ?)",
            (session_id or "default", title.strip(), item_id, now),
        )
        conn.commit()
        _render_friction_md(root, conn)

    return {
        "ok": True,
        "action": action,
        "id": f"F{item_id}",
        "priority": pri,
        "needs_decision": needs_decision,
        "github_url": gh_url,
        "markdown": _friction_md_path(root).relative_to(root).as_posix(),
    }


def friction_none(root: Path, checked: str, session_id: str = "") -> dict[str, Any]:
    note = checked.strip()
    if len(note) < 20:
        raise ValueError("friction none --checked must explain what you inspected (context bloat, test speed, seeding/docs; >= 20 chars)")
    if SECRET_LEAK_RE.search(note):
        raise ValueError("friction none --checked contains secret-like token; redact it")
    with _open_friction_db(root) as conn:
        conn.execute(
            "INSERT INTO friction_attestations (session_id, kind, checked_note, item_id, created_at) VALUES (?, 'none', ?, NULL, ?)",
            (session_id or "default", note, time.time()),
        )
        conn.commit()
        _render_friction_md(root, conn)
    return {"ok": True, "action": "attested-none", "session": session_id or "default", "checked": note}


def friction_list(root: Path, only_open: bool = False, priority: str | None = None) -> dict[str, Any]:
    if not _friction_db_path(root).is_file():
        return {"ok": True, "count": 0, "items": []}
    clauses: list[str] = []
    params: list[Any] = []
    if only_open:
        clauses.append("status = 'open'")
    if priority:
        clauses.append("priority = ?")
        params.append(priority.upper())
    where = f"WHERE {' AND '.join(clauses)}" if clauses else ""
    with _open_friction_db(root) as conn:
        rows = conn.execute(f"SELECT * FROM friction_items {where} ORDER BY priority ASC, occurrences DESC, id ASC", params).fetchall()
    items = [
        {
            "id": f"F{r['id']}",
            "title": r["title"],
            "priority": r["priority"],
            "needs_decision": bool(r["needs_decision"]),
            "status": r["status"],
            "occurrences": r["occurrences"],
            "cost": r["cost"],
            "files": json.loads(r["files_json"]),
            "github_url": r["github_url"],
        }
        for r in rows
    ]
    return {"ok": True, "count": len(items), "items": items}


def friction_resolve(root: Path, item_ref: str, resolution: str) -> dict[str, Any]:
    num = int(str(item_ref).lstrip("Ff"))
    if len(resolution.strip()) < 4:
        raise ValueError("resolution must be >= 4 chars")
    with _open_friction_db(root) as conn:
        cur = conn.execute(
            "UPDATE friction_items SET status = 'resolved', resolution = ?, updated_at = ? WHERE id = ?",
            (resolution.strip(), time.time(), num),
        )
        conn.commit()
        if cur.rowcount == 0:
            raise ValueError(f"friction item F{num} not found")
        _render_friction_md(root, conn)
    return {"ok": True, "id": f"F{num}", "status": "resolved"}


def friction_sweep(root: Path) -> dict[str, Any]:
    listing = friction_list(root, only_open=True)
    actionable: dict[str, list[dict[str, Any]]] = {p: [] for p in VALID_PRIORITIES}
    parked_decisions: list[dict[str, Any]] = []
    for item in listing["items"]:
        if item["needs_decision"]:
            parked_decisions.append(item)
        else:
            actionable[item["priority"]].append(item)
    ordered = [item for p in VALID_PRIORITIES for item in actionable[p]]
    return {
        "ok": True,
        "open_total": listing["count"],
        "actionable_count": len(ordered),
        "parked_needs_decision": parked_decisions,
        "next_batch": ordered[:5],
        "by_priority": actionable,
    }


def friction_check(root: Path, session_id: str = "") -> dict[str, Any]:
    if not _friction_db_path(root).is_file():
        return {"ok": False, "recorded": False, "reason": "no friction entry or attestation recorded for this session"}
    with _open_friction_db(root) as conn:
        if session_id:
            row = conn.execute(
                "SELECT * FROM friction_attestations WHERE session_id = ? ORDER BY id DESC LIMIT 1",
                (session_id,),
            ).fetchone()
        else:
            row = conn.execute("SELECT * FROM friction_attestations ORDER BY id DESC LIMIT 1").fetchone()
    if not row:
        return {"ok": False, "recorded": False, "reason": f"no friction entry or attestation recorded for session '{session_id or 'default'}'"}
    return {
        "ok": True,
        "recorded": True,
        "kind": row["kind"],
        "session": row["session_id"],
        "note": row["checked_note"],
    }


def run_autopilot_audit(root: Path) -> dict[str, Any]:
    """Deterministic 13-rung Closing-the-Agentic-Loop readiness audit (P1/P2/P3/KI)."""
    agents_md = root / "AGENTS.md"
    agents_lines = len(agents_md.read_text(encoding="utf-8", errors="replace").splitlines()) if agents_md.is_file() else 0
    ci_exists = (root / ".deepmodebot" / "ci.yml").is_file() or any((root / ".github" / "workflows").glob("*.y*ml")) if (root / ".github" / "workflows").is_dir() else (root / ".deepmodebot" / "ci.yml").is_file()
    adr_res = check_adrs(root)
    prim_file = find_primitives_file(root)
    prim_res = check_primitives(root) if prim_file else {"ok": False, "errors": ["missing"]}
    verify_skills = list(root.glob(".omp/skills/verify-*")) + list(root.glob(".claude/skills/verify-*")) + list(root.glob(".agents/skills/control-*"))
    pr_tpl = next((root / c for c in PR_TEMPLATE_CANDIDATES if (root / c).is_file()), None)
    pr_tpl_ok = False
    if pr_tpl:
        tpl_txt = pr_tpl.read_text(encoding="utf-8", errors="replace")
        pr_tpl_ok = all(re.search(pat, tpl_txt, re.I) for pat in (r"intent", r"door", r"cleanup", r"system\s+recap"))
    ship_path, _ = load_ship_config(root)
    policy_path = root / ".deepmodebot" / "policy.xml"
    policy_txt = policy_path.read_text(encoding="utf-8", errors="replace") if policy_path.is_file() else ""
    friction_tpl = (root / ".github" / "ISSUE_TEMPLATE" / "friction.yml").is_file() or _friction_db_path(root).is_file()
    flags_doc = any((root / p).exists() for p in ("docs/feature-flags.md", ".deepmodebot/flags.json", "docs/rollback.md", "docs/runbooks/rollback.md"))
    backup_doc = any((root / p).exists() for p in ("docs/backups.md", "docs/disaster-recovery.md", "scripts/test-backup-restore.sh", "scripts/test_backup_restore.py"))
    workflows_dir = root / ".github" / "workflows"
    scheduled_names = [p.name.lower() for p in workflows_dir.glob("*.y*ml")] if workflows_dir.is_dir() else []
    has_hygiene_cron = any(k in n for n in scheduled_names for k in ("reaper", "friction", "prune", "freshness", "cleanup"))

    rungs = [
        {"id": 1, "pillar": "P1", "name": "Short AGENTS.md map + single verify gate", "score": "done" if (agents_md.is_file() and agents_lines <= 200 and ci_exists) else ("partial" if agents_md.is_file() or ci_exists else "missing"), "detail": f"AGENTS.md={agents_lines} lines, ci={ci_exists}"},
        {"id": 2, "pillar": "P1", "name": "Decisions directory (ADRs with Revisit if)", "score": "done" if (adr_res["count"] > 0 and adr_res["ok"]) else ("partial" if adr_res["dirs"] else "missing"), "detail": f"adrs={adr_res['count']}, errors={len(adr_res['errors'])}"},
        {"id": 3, "pillar": "P1", "name": "Primitives catalog + invariants + ADR back-links", "score": "done" if (prim_file and prim_res["ok"]) else ("partial" if prim_file else "missing"), "detail": f"file={prim_file.relative_to(root).as_posix() if prim_file else 'none'}"},
        {"id": 4, "pillar": "P1", "name": "Local self-verification CLI / verify skill", "score": "done" if verify_skills else "missing", "detail": f"verify_skills={len(verify_skills)}"},
        {"id": 5, "pillar": "P1", "name": "Structured PR contract (Intent/Door/Cleanup/Recap)", "score": "done" if pr_tpl_ok else ("partial" if pr_tpl else "missing"), "detail": f"template={pr_tpl.relative_to(root).as_posix() if pr_tpl else 'none'}"},
        {"id": 6, "pillar": "P2", "name": "Deterministic ship-pr tick config", "score": "done" if ship_path else "missing", "detail": f"config={ship_path.relative_to(root).as_posix() if ship_path else 'none'}"},
        {"id": 7, "pillar": "P2", "name": "Reviewers + test-expectation scrutiny", "score": "done" if ship_path and "agentic-loop" in policy_txt else ("partial" if ship_path else "missing"), "detail": "configured via ship-pr.json + self_grill"},
        {"id": 8, "pillar": "P3", "name": "Feature flags + rollback runbook", "score": "done" if flags_doc else "missing", "detail": f"present={flags_doc}"},
        {"id": 9, "pillar": "P3", "name": "Tested isolated backup recovery", "score": "done" if backup_doc else "missing", "detail": f"present={backup_doc}"},
        {"id": 10, "pillar": "KI", "name": "Friction log source (complaints department)", "score": "done" if friction_tpl else "missing", "detail": f"present={friction_tpl}"},
        {"id": 11, "pillar": "KI", "name": "Triage priorities (P0-P3 + needs-decision)", "score": "done" if friction_tpl else "missing", "detail": "built into agentic_loop.py friction"},
        {"id": 12, "pillar": "KI", "name": "Cleanup issue tracking (no orphan TODOs)", "score": "done" if not check_orphan_cleanup_todos(root) else "partial", "detail": "checked on diff"},
        {"id": 13, "pillar": "KI", "name": "Scheduled hygiene automations (reaper/prune/friction)", "score": "done" if has_hygiene_cron else "missing", "detail": f"workflows={len(scheduled_names)}"},
    ]
    done_count = sum(1 for r in rungs if r["score"] == "done")
    return {"ok": True, "done": done_count, "total": len(rungs), "rungs": rungs}


def _current_git_branch(root: Path) -> str:
    rc, out, _ = _run_cmd(["git", "rev-parse", "--abbrev-ref", "HEAD"], root, timeout=10)
    return out.strip() if rc == 0 else ""


def hook_check(
    root: Path,
    event: str,
    cmd: str = "",
    session: str = "",
    dirty: bool = False,
    require_friction: bool = False,
) -> dict[str, Any]:
    script_hint = Path(__file__).resolve().as_posix()
    sess_arg = f" --session {session}" if session else ""

    if event in ("pre-pr", "pre-merge", "pre-ship"):
        prim_file = find_primitives_file(root)
        if prim_file:
            pres = check_primitives(root)
            if not pres["ok"]:
                return {
                    "block": True,
                    "reason": (
                        f"deepmodebot agentic-loop blocked {event}: primitives catalog invalid ({pres['file']}): "
                        + "; ".join(pres["errors"][:3])
                    ),
                }
        if find_adr_dirs(root):
            ares = check_adrs(root)
            if not ares["ok"]:
                return {
                    "block": True,
                    "reason": "deepmodebot agentic-loop blocked " + event + ": ADR validation failed: " + "; ".join(ares["errors"][:3]),
                }
        orphans = check_orphan_cleanup_todos(root)
        if orphans:
            return {
                "block": True,
                "reason": (
                    "deepmodebot agentic-loop blocked " + event + ": untracked TODO/FIXME remove/delete comment without issue link (#N): "
                    + orphans[0]
                ),
            }

    if event == "pre-pr":
        body, extract_err = _extract_pr_body_from_cmd(cmd, root)
        if extract_err:
            return {"block": True, "reason": f"deepmodebot agentic-loop blocked PR creation: {extract_err}"}
        if body is None:
            return {
                "block": True,
                "reason": (
                    "deepmodebot agentic-loop PR contract gate blocked `gh pr create` without explicit `--body` / `--body-file`. "
                    "Include: `## Intent`, `Door: two-way|one-way`, `Cleanup: none|needed (#N)|done`, `## Why`, `## Testing`, "
                    "and `## System recap` (`Risk: low|medium|high`, `Touches: <primitive> (composes|extends|adds)`)."
                ),
            }
        pr_res = check_pr_contract(root, body, check_diff=True)
        if not pr_res["ok"]:
            return {
                "block": True,
                "reason": "deepmodebot agentic-loop PR contract gate blocked `gh pr create`: " + "; ".join(pr_res["errors"][:4]),
            }
        return {"block": False, "reason": "", "status": f"pr-contract:ok(door={pr_res['door']},risk={pr_res['risk']})"}

    if event == "pre-merge":
        cls = classify_primitives(root)
        human_ok = (
            os.environ.get("DEEPMODEBOT_HUMAN_APPROVED") == "1"
            or "--human-approved" in cmd
        )
        if cls["risk"] == "high" and not human_ok:
            _, cfg = load_ship_config(root)
            if "high" in cfg.get("humanApprovalFor", ["high"]):
                return {
                    "block": True,
                    "reason": (
                        f"deepmodebot agentic-loop risk gate blocked autonomous `gh pr merge`: diff classified risk=high "
                        f"(door={cls['recommended_door']}, sensitive={cls['high_risk_paths'][:3]}). "
                        f"Park for human approval or run `agentic_loop.py ship-tick` after explicit human sign-off."
                    ),
                }
        is_friction_sweep = _current_git_branch(root).startswith("friction-log/")
        if require_friction and not is_friction_sweep:
            fres = friction_check(root, session)
            if not fres["recorded"]:
                return {
                    "block": True,
                    "reason": (
                        "deepmodebot agentic-loop friction gate blocked merge: log durable workflow papercuts first via "
                        f'`python -B "{script_hint}" friction file ...` or attest zero friction via '
                        f'`python -B "{script_hint}" friction none{sess_arg} --checked "<what you checked>"`.'
                    ),
                }
        return {"block": False, "reason": "", "status": f"pre-merge:ok(risk={cls['risk']})"}

    if event == "stop":
        if not dirty or not require_friction:
            return {"block": False, "reason": "", "status": ""}
        if _current_git_branch(root).startswith("friction-log/"):
            return {"block": False, "reason": "", "status": "friction:skipped-on-friction-log-branch"}
        fres = friction_check(root, session)
        if not fres["recorded"]:
            return {
                "block": True,
                "reason": (
                    "deepmodebot agentic-loop friction gate blocked stopping after repo edits: "
                    "capture durable friction (slow tests, confusing docs, brittle seeding, wasted context) via "
                    f'`python -B "{script_hint}" friction file --root . --title "..." --what "..." --wanted "..." '
                    f'--repro "..." --cost "..." --priority P1{sess_arg}` OR explicitly attest zero friction via '
                    f'`python -B "{script_hint}" friction none --root .{sess_arg} --checked "Checked context bloat, test runtime, and tooling friction: none found."`.'
                ),
            }
        return {"block": False, "reason": "", "status": f"friction:{fres['kind']}"}

    return {"block": False, "reason": "", "status": "ok"}


def _emit(payload: dict[str, Any], as_json: bool) -> None:
    if as_json:
        print(json.dumps(payload, indent=2))
    else:
        for k, v in payload.items():
            if isinstance(v, (list, dict)):
                print(f"{k}: {json.dumps(v)}")
            else:
                print(f"{k}: {v}")


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description="deepmodebot Closing-the-Agentic-Loop enforcement CLI")
    sub = p.add_subparsers(dest="group", required=True)

    prim = sub.add_parser("primitives", help="Primitives catalog init/check/classify")
    psub = prim.add_subparsers(dest="action", required=True)
    p_init = psub.add_parser("init")
    p_init.add_argument("--root", default=".")
    p_init.add_argument("--force", action="store_true")
    p_init.add_argument("--json", action="store_true")

    p_chk = psub.add_parser("check")
    p_chk.add_argument("--root", default=".")
    p_chk.add_argument("--file", default=None)
    p_chk.add_argument("--json", action="store_true")

    p_cls = psub.add_parser("classify")
    p_cls.add_argument("--root", default=".")
    p_cls.add_argument("--base", default=None)
    p_cls.add_argument("--head", default="HEAD")
    p_cls.add_argument("--file", default=None)
    p_cls.add_argument("--files", nargs="*", default=None)
    p_cls.add_argument("--markdown", action="store_true")
    p_cls.add_argument("--json", action="store_true")

    adr = sub.add_parser("adr", help="ADR validator (Revisit if, collisions, supersede refs)")
    asub = adr.add_subparsers(dest="action", required=True)
    a_chk = asub.add_parser("check")
    a_chk.add_argument("--root", default=".")
    a_chk.add_argument("--json", action="store_true")

    prc = sub.add_parser("pr-check", help="Validate PR contract (Intent/Door/Cleanup/Why/Testing/System recap)")
    prc.add_argument("--root", default=".")
    prc.add_argument("--body", default=None)
    prc.add_argument("--body-file", default=None)
    prc.add_argument("--cmd", default=None)
    prc.add_argument("--base", default=None)
    prc.add_argument("--diff-check", action="store_true")
    prc.add_argument("--json", action="store_true")

    ship = sub.add_parser("ship-tick", help="Deterministic PR ship state machine")
    ship.add_argument("--root", default=".")
    ship.add_argument("--input", default=None, help="JSON state path or '-' for stdin")
    ship.add_argument("--pr", default=None, help="GitHub PR number or URL (reads via gh)")
    ship.add_argument("--risk", choices=("low", "medium", "high"), default="low")
    ship.add_argument("--door", choices=("two-way", "one-way"), default="two-way")
    ship.add_argument("--config", default=None)
    ship.add_argument("--merge", action="store_true")
    ship.add_argument("--verify-deploy", action="store_true")
    ship.add_argument("--json", action="store_true")

    fr = sub.add_parser("friction", help="Agent friction log (complaints department)")
    fsub = fr.add_subparsers(dest="action", required=True)
    f_file = fsub.add_parser("file")
    f_file.add_argument("--root", default=".")
    f_file.add_argument("--title", required=True)
    f_file.add_argument("--what", required=True)
    f_file.add_argument("--wanted", required=True)
    f_file.add_argument("--repro", required=True)
    f_file.add_argument("--cost", required=True)
    f_file.add_argument("--investigation", default="")
    f_file.add_argument("--files", nargs="*", default=[])
    f_file.add_argument("--priority", default="P2")
    f_file.add_argument("--needs-decision", action="store_true")
    f_file.add_argument("--session", default="")
    f_file.add_argument("--github", action="store_true")
    f_file.add_argument("--json", action="store_true")

    f_none = fsub.add_parser("none")
    f_none.add_argument("--root", default=".")
    f_none.add_argument("--checked", required=True)
    f_none.add_argument("--session", default="")
    f_none.add_argument("--json", action="store_true")

    f_ls = fsub.add_parser("list")
    f_ls.add_argument("--root", default=".")
    f_ls.add_argument("--open", action="store_true")
    f_ls.add_argument("--priority", default=None)
    f_ls.add_argument("--json", action="store_true")

    f_res = fsub.add_parser("resolve")
    f_res.add_argument("--root", default=".")
    f_res.add_argument("--id", required=True)
    f_res.add_argument("--resolution", required=True)
    f_res.add_argument("--json", action="store_true")

    f_sw = fsub.add_parser("sweep")
    f_sw.add_argument("--root", default=".")
    f_sw.add_argument("--json", action="store_true")

    f_chk = fsub.add_parser("check")
    f_chk.add_argument("--root", default=".")
    f_chk.add_argument("--session", default="")
    f_chk.add_argument("--strict", action="store_true")
    f_chk.add_argument("--json", action="store_true")

    aud = sub.add_parser("audit", help="13-rung Closing-the-Agentic-Loop readiness audit")
    aud.add_argument("--root", default=".")
    aud.add_argument("--json", action="store_true")

    hk = sub.add_parser("hook-check", help="Unified PreToolUse/Stop hook enforcement check")
    hk.add_argument("--root", default=".")
    hk.add_argument("--event", choices=("pre-pr", "pre-merge", "pre-ship", "stop"), required=True)
    hk.add_argument("--cmd", default="")
    hk.add_argument("--session", default="")
    hk.add_argument("--dirty", action="store_true")
    hk.add_argument("--require-friction", action="store_true")
    hk.add_argument("--json", action="store_true")

    return p


def _fetch_gh_pr_state(root: Path, pr_ref: str) -> dict[str, Any]:
    owner = repo = ""
    num_m = re.match(r"^(\d+)$", pr_ref.strip())
    if num_m:
        num = int(num_m.group(1))
        rc, out, err = _run_cmd(["gh", "repo", "view", "--json", "owner,name"], root, timeout=20)
        if rc != 0:
            raise RuntimeError(f"gh repo view failed: {err.strip() or out.strip()}")
        info = json.loads(out)
        owner = info.get("owner", {}).get("login", "")
        repo = info.get("name", "")
    else:
        url_m = re.match(r"^https?://github\.com/([^/]+)/([^/]+)/pull/(\d+)", pr_ref.strip())
        if not url_m:
            raise ValueError(f"expected PR number or GitHub URL, got: {pr_ref}")
        owner, repo, num = url_m.group(1), url_m.group(2), int(url_m.group(3))
    rc, out, err = _run_cmd(
        [
            "gh", "api", "graphql",
            "-f", f"query={STATE_GRAPHQL_QUERY}",
            "-F", f"owner={owner}",
            "-F", f"name={repo}",
            "-F", f"number={num}",
        ],
        root,
        timeout=25,
    )
    if rc != 0:
        raise RuntimeError(f"gh api graphql failed: {err.strip() or out.strip()}")
    return json.loads(out)


def _dispatch_ship_tick(root: Path, args: argparse.Namespace) -> int:
    _, cfg = load_ship_config(root, explicit=args.config)
    if args.input:
        raw_txt = sys.stdin.read() if args.input == "-" else Path(args.input).read_text(encoding="utf-8")
        raw_state = json.loads(raw_txt)
    elif args.pr:
        raw_state = _fetch_gh_pr_state(root, args.pr)
    else:
        _emit({"action": "need-state", "reason": "pass --input <state.json|-> or --pr <num|url>"}, args.json)
        return 30
    state = _normalize_pr_state(raw_state)
    deploy_ok = False
    if state["state"] == "MERGED" and cfg.get("deployCheck") and args.verify_deploy:
        dc_rc, dc_out, dc_err = _run_cmd(
            list(cfg["deployCheck"]), root, timeout=60, env_extra={"SHIP_PR_SHA": str(state["mergeSha"])},
        )
        if dc_rc != 0:
            _emit({"action": "fix-deploy", "exitCode": dc_rc, "output": (dc_out + "\n" + dc_err).strip()[-500:]}, args.json)
            return 1
        deploy_ok = True
    code, decision = decide_ship_tick(state, cfg, risk=args.risk, door=args.door, deploy_verified=deploy_ok)
    if decision["action"] == "ready-to-merge" and args.merge and args.pr:
        m_args = ["gh", "pr", "merge", str(args.pr), f"--{cfg['mergeMethod']}"]
        if state["headSha"]:
            m_args += ["--match-head-commit", state["headSha"]]
        m_rc, m_out, m_err = _run_cmd(m_args, root, timeout=45)
        if m_rc != 0:
            _emit({"action": "merge-failed", "error": (m_err or m_out).strip()}, args.json)
            return 1
        decision["merged"] = True
        code = 0
    _emit(decision, args.json)
    return code


def _dispatch_friction(root: Path, args: argparse.Namespace) -> int:
    if args.action == "file":
        res = friction_file(
            root, args.title, args.what, args.wanted, args.repro, args.cost,
            args.investigation, args.files, args.priority, args.needs_decision, args.session, args.github,
        )
    elif args.action == "none":
        res = friction_none(root, args.checked, args.session)
    elif args.action == "list":
        res = friction_list(root, only_open=args.open, priority=args.priority)
    elif args.action == "resolve":
        res = friction_resolve(root, args.id, args.resolution)
    elif args.action == "sweep":
        res = friction_sweep(root)
    else:
        res = friction_check(root, args.session)
        _emit(res, args.json)
        return 0 if (res["recorded"] or not args.strict) else 1
    _emit(res, args.json)
    return 0


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    root = Path(getattr(args, "root", ".")).resolve()
    try:
        if args.group == "primitives":
            if args.action == "init":
                _emit(init_primitives_catalog(root, force=args.force), args.json)
                return 0
            if args.action == "check":
                res = check_primitives(root, explicit=args.file)
                _emit(res, args.json)
                return 0 if res["ok"] else 1
            res = classify_primitives(root, base=args.base, head=args.head, explicit_files=args.files, primitives_file=args.file)
            print(res["recap_markdown"]) if (args.markdown and not args.json) else _emit(res, args.json)
            return 0
        if args.group == "adr" and args.action == "check":
            res = check_adrs(root)
            _emit(res, args.json)
            return 0 if res["ok"] else 1
        if args.group == "pr-check":
            body = args.body
            if args.body_file:
                body = (Path(args.body_file) if Path(args.body_file).is_absolute() else (root / args.body_file)).read_text(encoding="utf-8", errors="replace")
            elif args.cmd:
                body, err = _extract_pr_body_from_cmd(args.cmd, root)
                if err:
                    _emit({"ok": False, "errors": [err]}, args.json)
                    return 1
            res = check_pr_contract(root, body or "", base=args.base, check_diff=args.diff_check)
            _emit(res, args.json)
            return 0 if res["ok"] else 1
        if args.group == "ship-tick":
            return _dispatch_ship_tick(root, args)
        if args.group == "friction":
            return _dispatch_friction(root, args)
        if args.group == "audit":
            _emit(run_autopilot_audit(root), args.json)
            return 0
        if args.group == "hook-check":
            print(json.dumps(hook_check(root, event=args.event, cmd=args.cmd, session=args.session, dirty=args.dirty, require_friction=args.require_friction)))
            return 0
    except (ValueError, FileNotFoundError, RuntimeError, OSError, sqlite3.Error) as exc:
        err_payload = {"ok": False, "error": str(exc)}
        print(json.dumps(err_payload)) if getattr(args, "json", False) else print(f"error: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
