#!/usr/bin/env python3
"""Fail-closed Spec-to-100 Rubric Ledger, Verifier, and Cross-Harness Hook Engine.

    python -B spec_rubric.py init --root <repo> --slug <slug> [--session <id>] --title <text> [--size S|M|L]
                                  (--spec "S1|Title|cmd:<cmd>" ... | --specs-json <path> | --stdin) [--json]
    python -B spec_rubric.py add-spec --root <repo> --slug <slug> --spec "S2|Title|cmd:<cmd>" [--json]
    python -B spec_rubric.py update --root <repo> --slug <slug> --id <S> --score <0|25|50|75|80>
                                    --gap <delta> --next <action> [--check c1=pass ...] [--json]
    python -B spec_rubric.py verify --root <repo> --slug <slug> --id <S>
                                    [--artifact <rel> --critic-verdict approve --critic-notes <text>] [--timeout 120] [--json]
    python -B spec_rubric.py block --root <repo> --slug <slug> --id <S> --evidence <text> --unblock <text> [--json]
    python -B spec_rubric.py reverify-all --root <repo> --slug <slug> [--timeout 120] [--json]
    python -B spec_rubric.py status --root <repo> [--slug <slug> | --session <id>] [--json]
    python -B spec_rubric.py verdict --root <repo> [--slug <slug> | --session <id>] [--strict] [--allow-blocked] [--json]
    python -B spec_rubric.py hook-check --root <repo> --event pre-write|pre-ship|stop
                                        [--session <id>] [--target <path>] [--command <cmd>] [--dirty] [--require-board] [--json]
"""

from __future__ import annotations

import argparse
import ast
import contextlib
import hashlib
import json
import os
import re
import shlex
import sqlite3
import subprocess
import sys
import tempfile
import time
from pathlib import Path

sys.dont_write_bytecode = True

NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
ANCHOR_SCORES = frozenset({0, 25, 50, 75, 80})
VALID_SIZES = frozenset({"S", "M", "L"})
VALID_PROOF_KINDS = frozenset({"cmd", "artifact", "critic"})
VALID_STATUSES = frozenset({"open", "verified", "blocked"})
MIN_TEXT_CHARS = 6
MIN_CRITIC_NOTES_CHARS = 20
DEFAULT_MAX_ROUNDS = 3
MAX_HASH_FILE_BYTES = 2 * 1024 * 1024

TRIVIAL_PROOF_RE = re.compile(
    r"^(?:\s*(?:true|:|exit\s+0|echo\b[^|;&]*|printf\b[^|;&]*|rem\b.*|Write-Output\b[^|;&]*)\s*)$",
    re.I,
)
REWARD_HACK_PROOF_RE = re.compile(
    r"(?:\|\|\s*true\b|;\s*true\s*$|;\s*exit\s+0\s*$|\|\|\s*exit\s+0\b"
    r"|--(?:no-verify|skip-gates?|skip-verify|skip-validation|skip-reference|skip-fidelity|bypass-gate|no-cov|pass-if-no-tests|passWithNoTests)\b"
    r"|spec_rubric\.py\b[^\n;&|]*\b(?:update|verify)\b)",
    re.I,
)
SAFE_ID_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$")


def _safe_slug(slug: str) -> str:
    clean = re.sub(r"[^a-z0-9_-]+", "-", str(slug or "").lower().strip()).strip("-_")
    if not clean:
        raise ValueError(f"invalid slug: {slug!r}")
    return clean[:64]


def _safe_session(session: str | None) -> str:
    return re.sub(r"[^A-Za-z0-9_-]", "", str(session or ""))[:96]


def _validate_root(root_arg: str | Path) -> Path:
    raw = Path(root_arg)
    if raw.is_symlink():
        raise ValueError(f"project root cannot be a symlink: {raw}")
    resolved = raw.resolve()
    if not resolved.is_dir():
        raise ValueError(f"project root does not exist: {resolved}")
    if resolved.parent == resolved:
        raise ValueError(f"refusing filesystem root as project root: {resolved}")
    return resolved


def _rubric_dir(root: Path) -> Path:
    scratch = root / ".scratch"
    if scratch.is_symlink():
        raise ValueError(f"refusing symlinked .scratch dir: {scratch}")
    scratch.mkdir(parents=True, exist_ok=True)
    gi = scratch / ".gitignore"
    if not gi.exists():
        gi.write_text("*\n", encoding="utf-8")
    base = scratch / "spec-rubric"
    if base.is_symlink():
        raise ValueError(f"refusing symlinked spec-rubric dir: {base}")
    base.mkdir(parents=True, exist_ok=True)
    return base


def _db_path(root: Path, slug: str) -> Path:
    p = _rubric_dir(root) / f"{_safe_slug(slug)}.db"
    if p.is_symlink():
        raise ValueError(f"refusing symlinked db: {p}")
    return p


def _md_path(root: Path, slug: str) -> Path:
    return _rubric_dir(root) / f"{_safe_slug(slug)}.md"


def _session_pointer_path(root: Path, session_id: str) -> Path:
    sessions_dir = _rubric_dir(root) / "sessions"
    sessions_dir.mkdir(parents=True, exist_ok=True)
    return sessions_dir / f"{_safe_session(session_id)}.json"


def _atomic_write_text(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=str(path.parent))
    tmp_path = Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            handle.write(text)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(str(tmp_path), str(path))
    finally:
        if tmp_path.exists():
            try:
                tmp_path.unlink()
            except OSError:
                pass


def _ensure_contained(root: Path, rel_or_abs: str) -> Path:
    candidate = Path(rel_or_abs)
    if not candidate.is_absolute():
        candidate = root / candidate
    if candidate.is_symlink():
        raise ValueError(f"refusing symlink artifact: {rel_or_abs}")
    resolved = candidate.resolve()
    try:
        rel_parts = resolved.relative_to(root).parts
    except ValueError as exc:
        raise ValueError(f"path {rel_or_abs!r} escapes project root {root}") from exc
    probe = root
    for part in rel_parts:
        probe = probe / part
        if probe.is_symlink():
            raise ValueError(f"refusing symlink component inside root: {probe}")
    return resolved


def _file_digest(path: Path) -> str:
    try:
        st = path.stat()
    except OSError:
        return "missing"
    if not path.is_file():
        return "nonfile"
    if st.st_size > MAX_HASH_FILE_BYTES:
        return f"size:{st.st_size}:mtime:{st.st_mtime_ns}"
    h = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def compute_tree_fingerprint(root: Path) -> str:
    """Deterministic fingerprint of tracked/untracked repo content excluding .scratch/ and caches."""
    h = hashlib.sha256()
    env = {**os.environ, "GIT_OPTIONAL_LOCKS": "0"}
    git_dir = root / ".git"
    if git_dir.exists():
        head = subprocess.run(
            ["git", "-C", str(root), "rev-parse", "HEAD"],
            capture_output=True, text=True, timeout=15, env=env, creationflags=NO_WINDOW,
        )
        h.update(f"HEAD:{head.stdout.strip()}\n".encode("utf-8"))
        index_state = subprocess.run(
            ["git", "-c", "core.quotePath=false", "-C", str(root), "ls-files", "-s"],
            capture_output=True, text=True, encoding="utf-8", errors="replace",
            timeout=15, env=env, creationflags=NO_WINDOW,
        )
        if index_state.returncode == 0:
            h.update(f"INDEX:{hashlib.sha256(index_state.stdout.encode('utf-8')).hexdigest()}\n".encode("utf-8"))
        status = subprocess.run(
            ["git", "-c", "core.quotePath=false", "-C", str(root), "status", "--porcelain=v1", "-uall"],
            capture_output=True, text=True, encoding="utf-8", errors="replace",
            timeout=15, env=env, creationflags=NO_WINDOW,
        )
        if status.returncode == 0:
            rows = sorted(line for line in status.stdout.splitlines() if line.strip())
            for row in rows:
                code = row[:2]
                rel = row[3:].strip()
                if " -> " in rel:
                    rel = rel.split(" -> ", 1)[1].strip()
                if len(rel) >= 2 and rel[0] == '"' and rel[-1] == '"':
                    rel = rel[1:-1]
                norm = rel.replace("\\", "/")
                while norm.startswith("./"):
                    norm = norm[2:]
                if norm == ".scratch" or norm.startswith(".scratch/") or "__pycache__" in norm:
                    continue
                digest = _file_digest(root / norm)
                h.update(f"{code}:{norm}:{digest}\n".encode("utf-8"))
            return h.hexdigest()

    skip = {".git", ".scratch", ".worktrees", "__pycache__", "node_modules", ".venv", "venv"}
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = sorted(d for d in dirnames if d not in skip)
        base = Path(dirpath)
        for name in sorted(filenames):
            fp = base / name
            rel = fp.relative_to(root).as_posix()
            h.update(f"F:{rel}:{_file_digest(fp)}\n".encode("utf-8"))
    return h.hexdigest()


def _lock_digest(spec_rows: list[tuple[str, str, str]]) -> str:
    canonical = json.dumps(sorted(spec_rows), separators=(",", ":"), ensure_ascii=True)
    return hashlib.sha256(canonical.encode("utf-8")).hexdigest()


def _receipt_digest(slug: str, spec_id: str, proof_kind: str, proof_cmd: str, receipt_json: str, tree_sha: str) -> str:
    payload = f"dmb-spec-v1|{slug}|{spec_id}|{proof_kind}|{proof_cmd}|{receipt_json}|{tree_sha}"
    return hashlib.sha256(payload.encode("utf-8")).hexdigest()


@contextlib.contextmanager
def _connect(db_file: Path):
    conn = sqlite3.connect(str(db_file), timeout=5.0)
    try:
        conn.row_factory = sqlite3.Row
        conn.execute("PRAGMA journal_mode=WAL")
        conn.execute("PRAGMA synchronous=NORMAL")
        conn.execute("PRAGMA foreign_keys=ON")
        conn.execute("PRAGMA busy_timeout=5000")
        conn.executescript(
            """
            CREATE TABLE IF NOT EXISTS boards (
                slug TEXT PRIMARY KEY,
                session_id TEXT NOT NULL DEFAULT '',
                title TEXT NOT NULL,
                size TEXT NOT NULL DEFAULT 'M',
                spec_lock_sha256 TEXT NOT NULL,
                baseline_tree_sha TEXT NOT NULL,
                max_rounds INTEGER NOT NULL DEFAULT 3,
                created_at REAL NOT NULL,
                updated_at REAL NOT NULL
            );
            CREATE TABLE IF NOT EXISTS specs (
                id TEXT PRIMARY KEY,
                title TEXT NOT NULL,
                proof_kind TEXT NOT NULL DEFAULT 'cmd',
                proof_cmd TEXT NOT NULL DEFAULT '',
                subchecks_json TEXT NOT NULL DEFAULT '[]',
                score INTEGER NOT NULL DEFAULT 0,
                status TEXT NOT NULL DEFAULT 'open',
                gap_to_100 TEXT NOT NULL DEFAULT '',
                next_action TEXT NOT NULL DEFAULT '',
                proof_receipt TEXT NOT NULL DEFAULT '',
                receipt_sha256 TEXT NOT NULL DEFAULT '',
                verified_tree_sha TEXT NOT NULL DEFAULT '',
                rounds INTEGER NOT NULL DEFAULT 0,
                block_evidence TEXT NOT NULL DEFAULT '',
                block_unblock TEXT NOT NULL DEFAULT '',
                updated_at REAL NOT NULL
            );
            CREATE TABLE IF NOT EXISTS events (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                spec_id TEXT NOT NULL DEFAULT '',
                action TEXT NOT NULL,
                score INTEGER,
                detail TEXT NOT NULL DEFAULT '',
                created_at REAL NOT NULL
            );
            """
        )
        yield conn
        conn.commit()
    finally:
        conn.close()


JS_TRIVIAL_STMT_RE = re.compile(
    r"^(?:true|false|null|undefined|0|1|'[^']*'|\"[^\"]*\"|`[^`]*`|return(?:\s+0)?|"
    r"(?:process|Deno)\.exit\(\s*(?:0\s*)?\)|console\.(?:log|info|debug)\([^;]*\))$",
    re.I,
)


def _is_trivial_py_stmt(node: ast.stmt) -> bool:
    if isinstance(node, ast.Pass):
        return True
    if isinstance(node, ast.Import):
        return all(alias.name in ("sys", "os") for alias in node.names)
    if isinstance(node, ast.ImportFrom):
        return node.module in ("sys", "os")
    if isinstance(node, ast.Expr):
        val = node.value
        if isinstance(val, (ast.Constant, ast.Name)):
            return True
        if isinstance(val, ast.Call):
            fn = val.func
            name = fn.id if isinstance(fn, ast.Name) else (
                f"{fn.value.id}.{fn.attr}" if isinstance(fn, ast.Attribute) and isinstance(fn.value, ast.Name) else ""
            )
            if name == "print":
                return all(isinstance(a, (ast.Constant, ast.Name)) for a in val.args)
            if name in ("exit", "quit", "sys.exit", "os._exit"):
                if not val.args:
                    return True
                first = val.args[0]
                return isinstance(first, ast.Constant) and first.value in (0, None)
    return False


def _is_trivial_python_code(code: str) -> bool:
    try:
        tree = ast.parse(code)
    except SyntaxError:
        return False
    return not tree.body or all(_is_trivial_py_stmt(stmt) for stmt in tree.body)


def _is_trivial_js_code(code: str) -> bool:
    cleaned = re.sub(r"//[^\n]*|/\*[\s\S]*?\*/", "", code).strip()
    if not cleaned:
        return True
    parts = [p.strip() for p in cleaned.split(";") if p.strip()]
    return not parts or all(JS_TRIVIAL_STMT_RE.match(p) is not None for p in parts)


def _is_trivial_interpreter_cmd(cmd: str, depth: int = 0) -> bool:
    if depth > 3:
        return False
    try:
        tokens = shlex.split(cmd, posix=True)
    except ValueError:
        return False
    if not tokens:
        return True
    base = Path(tokens[0].replace("\\", "/")).name.lower()
    if base.endswith(".exe"):
        base = base[:-4]
    if base in ("python", "python3", "py") or re.fullmatch(r"python3(?:\.\d+)?", base):
        for i, tok in enumerate(tokens[1:], 1):
            if tok == "-c" and i + 1 < len(tokens):
                return _is_trivial_python_code(tokens[i + 1])
            if tok.startswith("-c") and len(tok) > 2:
                return _is_trivial_python_code(tok[2:])
    if base in ("node", "bun", "deno"):
        for i, tok in enumerate(tokens[1:], 1):
            if tok in ("-e", "--eval", "-p", "--print") and i + 1 < len(tokens):
                return _is_trivial_js_code(tokens[i + 1])
    if base in ("sh", "bash", "zsh", "dash", "pwsh", "powershell", "cmd"):
        for i, tok in enumerate(tokens[1:], 1):
            if tok.lower() in ("-c", "-command", "/c") and i + 1 < len(tokens):
                inner = tokens[i + 1].strip()
                return bool(
                    not inner
                    or TRIVIAL_PROOF_RE.match(inner)
                    or REWARD_HACK_PROOF_RE.search(inner)
                    or _is_trivial_interpreter_cmd(inner, depth + 1)
                )
    return False


def _validate_proof_cmd(proof_cmd: str) -> str:
    cmd = str(proof_cmd or "").strip()
    if not cmd:
        raise ValueError("cmd proof requires a non-empty verification command")
    if TRIVIAL_PROOF_RE.match(cmd) or _is_trivial_interpreter_cmd(cmd):
        raise ValueError(f"trivial no-op proof command rejected: {cmd!r}")
    hit = REWARD_HACK_PROOF_RE.search(cmd)
    if hit:
        raise ValueError(f"reward-hacking proof command rejected ({hit.group(0)!r}): {cmd!r}")
    return cmd


def _parse_spec_arg(raw: str) -> dict:
    parts = [p.strip() for p in str(raw).split("|", 2)]
    if len(parts) < 3:
        raise ValueError(f"invalid --spec {raw!r}; expected 'ID|Title|cmd:<command>' or 'ID|Title|artifact:<path>'")
    sid, title, proof = parts
    if not SAFE_ID_RE.match(sid):
        raise ValueError(f"invalid spec id {sid!r}")
    if len(title) < 3:
        raise ValueError(f"spec {sid} title is too short")
    if ":" not in proof:
        raise ValueError(f"spec {sid} proof {proof!r} must start with cmd:, artifact:, or critic:")
    kind, target = proof.split(":", 1)
    kind = kind.strip().lower()
    target = target.strip()
    if kind not in VALID_PROOF_KINDS:
        raise ValueError(f"spec {sid} proof kind {kind!r} must be one of {sorted(VALID_PROOF_KINDS)}")
    if kind == "cmd":
        target = _validate_proof_cmd(target)
    elif not target:
        raise ValueError(f"spec {sid} {kind} proof requires a non-empty target path/criteria")
    return {
        "id": sid,
        "title": title,
        "proof_kind": kind,
        "proof_cmd": target,
        "subchecks": [],
        "gap_to_100": f"Not implemented yet; satisfy '{title}' and pass {kind}:{target}",
        "next_action": f"Implement {sid} ({title}) and verify with {kind}:{target}",
    }


def _normalize_spec_obj(obj: dict) -> dict:
    if not isinstance(obj, dict):
        raise ValueError("each spec entry must be a JSON object")
    sid = str(obj.get("id") or "").strip()
    title = str(obj.get("title") or "").strip()
    kind = str(obj.get("proof_kind") or "cmd").strip().lower()
    cmd = str(obj.get("proof_cmd") or obj.get("proof") or obj.get("check") or "").strip()
    if not SAFE_ID_RE.match(sid):
        raise ValueError(f"invalid spec id {sid!r}")
    if len(title) < 3:
        raise ValueError(f"spec {sid} title is too short")
    if kind not in VALID_PROOF_KINDS:
        raise ValueError(f"spec {sid} proof_kind {kind!r} must be one of {sorted(VALID_PROOF_KINDS)}")
    if kind == "cmd":
        cmd = _validate_proof_cmd(cmd)
    elif not cmd:
        raise ValueError(f"spec {sid} {kind} proof requires a non-empty proof_cmd/target")
    subchecks = []
    seen_ck: set[str] = set()
    for raw_ck in obj.get("subchecks") or []:
        if isinstance(raw_ck, str) and raw_ck.strip():
            cid = f"c{len(subchecks) + 1}"
            label = raw_ck.strip()
        elif isinstance(raw_ck, dict):
            cid = str(raw_ck.get("id") or f"c{len(subchecks) + 1}").strip()
            label = str(raw_ck.get("label") or "").strip()
        else:
            raise ValueError(f"spec {sid} has invalid subcheck entry")
        if not SAFE_ID_RE.match(cid) or cid in seen_ck or len(label) < 2:
            raise ValueError(f"spec {sid} has invalid or duplicate subcheck {cid!r}")
        seen_ck.add(cid)
        subchecks.append({"id": cid, "label": label, "passed": False})
    gap = str(obj.get("gap_to_100") or f"Not implemented yet; satisfy '{title}' and pass {kind}:{cmd}").strip()
    nxt = str(obj.get("next_action") or f"Implement {sid} ({title}) and run verify").strip()
    return {
        "id": sid,
        "title": title,
        "proof_kind": kind,
        "proof_cmd": cmd,
        "subchecks": subchecks,
        "gap_to_100": gap,
        "next_action": nxt,
    }


def _recompute_lock(conn: sqlite3.Connection) -> str:
    rows = conn.execute("SELECT id, proof_kind, proof_cmd FROM specs ORDER BY id").fetchall()
    digest = _lock_digest([(r["id"], r["proof_kind"], r["proof_cmd"]) for r in rows])
    conn.execute("UPDATE boards SET spec_lock_sha256 = ?, updated_at = ?", (digest, time.time()))
    return digest


def _record_pointers(root: Path, slug: str, session_id: str) -> None:
    payload = json.dumps({"slug": slug, "session_id": session_id, "updated_at": time.time()}, indent=2) + "\n"
    _atomic_write_text(_rubric_dir(root) / "latest.json", payload)
    if session_id:
        _atomic_write_text(_session_pointer_path(root, session_id), payload)


def resolve_slug(root: Path, slug: str | None = None, session_id: str | None = None) -> str | None:
    if slug:
        s = _safe_slug(slug)
        return s if (_rubric_dir(root) / f"{s}.db").is_file() else None
    sid = _safe_session(session_id)
    rubric_dir = root / ".scratch" / "spec-rubric"
    if not rubric_dir.is_dir():
        return None
    if sid:
        sp = rubric_dir / "sessions" / f"{sid}.json"
        if sp.is_file():
            try:
                data = json.loads(sp.read_text(encoding="utf-8"))
                cand = _safe_slug(data.get("slug", ""))
                if (rubric_dir / f"{cand}.db").is_file():
                    return cand
            except (OSError, ValueError):
                return None
        return None
    latest = rubric_dir / "latest.json"
    if latest.is_file():
        try:
            data = json.loads(latest.read_text(encoding="utf-8"))
            cand = _safe_slug(data.get("slug", ""))
            if (rubric_dir / f"{cand}.db").is_file():
                return cand
        except (OSError, ValueError):
            return None
    return None


def _evaluate_board(root: Path, slug: str, allow_blocked: bool = False) -> dict:
    db = _db_path(root, slug)
    if not db.is_file():
        raise FileNotFoundError(f"spec board {slug!r} does not exist")
    current_tree = compute_tree_fingerprint(root)
    with _connect(db) as conn:
        board = conn.execute("SELECT * FROM boards WHERE slug = ?", (slug,)).fetchone()
        if board is None:
            raise ValueError(f"corrupt spec board {slug!r}: missing boards row")
        rows = conn.execute("SELECT * FROM specs ORDER BY id").fetchall()

    expected_lock = _lock_digest([(r["id"], r["proof_kind"], r["proof_cmd"]) for r in rows])
    lock_ok = expected_lock == board["spec_lock_sha256"]

    specs_out = []
    open_ids: list[str] = []
    stale_ids: list[str] = []
    tampered_ids: list[str] = []
    blocked_ids: list[str] = []
    verified_fresh = 0

    for r in rows:
        score = int(r["score"])
        status = str(r["status"])
        subchecks = json.loads(r["subchecks_json"] or "[]")
        stale = False
        tampered = False

        if status == "verified" or score == 100:
            expected_rcpt = _receipt_digest(
                slug, r["id"], r["proof_kind"], r["proof_cmd"], r["proof_receipt"], r["verified_tree_sha"]
            )
            if score != 100 or status != "verified" or not r["proof_receipt"] or r["receipt_sha256"] != expected_rcpt:
                tampered = True
                tampered_ids.append(r["id"])
            elif r["verified_tree_sha"] != current_tree:
                stale = True
                stale_ids.append(r["id"])
            else:
                verified_fresh += 1
        elif status == "blocked":
            if not r["block_evidence"].strip() or not r["block_unblock"].strip():
                tampered = True
                tampered_ids.append(r["id"])
            else:
                blocked_ids.append(r["id"])
                if not allow_blocked:
                    open_ids.append(r["id"])
        else:
            open_ids.append(r["id"])

        specs_out.append(
            {
                "id": r["id"],
                "title": r["title"],
                "proof_kind": r["proof_kind"],
                "proof_cmd": r["proof_cmd"],
                "score": score,
                "effective_score": 0 if tampered else (80 if stale else score),
                "status": status,
                "stale": stale,
                "tampered": tampered,
                "rounds": int(r["rounds"]),
                "gap_to_100": (
                    "TAMPERED: receipt/lock mismatch; re-verify cleanly"
                    if tampered
                    else (
                        "STALE: repo files changed after last verify; run reverify-all"
                        if stale
                        else r["gap_to_100"]
                    )
                ),
                "next_action": (
                    f"Run spec_rubric.py reverify-all --root . --slug {slug}"
                    if stale
                    else r["next_action"]
                ),
                "block_evidence": r["block_evidence"],
                "block_unblock": r["block_unblock"],
                "subchecks": subchecks,
                "verified_tree_sha": r["verified_tree_sha"],
            }
        )

    total = len(specs_out)
    reasons: list[str] = []
    if total == 0:
        reasons.append("board has zero specs")
    if not lock_ok:
        reasons.append("spec lock hash mismatch (specs were altered outside CLI)")
    if tampered_ids:
        reasons.append(f"tampered/unbacked 100 receipts on: {', '.join(tampered_ids)}")
    if stale_ids:
        reasons.append(f"stale specs after repo edits (run reverify-all): {', '.join(stale_ids)}")
    if open_ids:
        reasons.append(f"specs below 100: {', '.join(open_ids)}")

    passed = total > 0 and lock_ok and not tampered_ids and not stale_ids and not open_ids
    avg_score = round(sum(s["effective_score"] for s in specs_out) / total, 1) if total else 0.0
    return {
        "slug": slug,
        "session_id": board["session_id"],
        "title": board["title"],
        "size": board["size"],
        "max_rounds": int(board["max_rounds"]),
        "current_tree_sha": current_tree,
        "lock_ok": lock_ok,
        "passed": passed,
        "verdict": "SPEC_RUBRIC_100_PASSED" if passed else "SPEC_RUBRIC_INCOMPLETE",
        "verified_fresh": verified_fresh,
        "total": total,
        "avg_score": avg_score,
        "open_ids": open_ids,
        "stale_ids": stale_ids,
        "tampered_ids": tampered_ids,
        "blocked_ids": blocked_ids,
        "reasons": reasons,
        "specs": specs_out,
    }


def render_markdown(state: dict) -> str:
    lines = [
        f"# Spec-to-100 Scoreboard: {state['title']} (`{state['slug']}`)",
        "",
        f"- Verdict: `{state['verdict']}` ({state['verified_fresh']}/{state['total']} specs at 100% fresh, avg {state['avg_score']}/100)",
        f"- Size: `{state['size']}` | Tree: `{state['current_tree_sha'][:12]}`",
        "",
        "| Spec | Score | Status | Left to 100 | Proof |",
        "|---|---:|---|---|---|",
    ]
    for s in state["specs"]:
        score_txt = f"{s['score']}*" if s["stale"] else str(s["effective_score"])
        st_txt = "TAMPERED" if s["tampered"] else ("STALE" if s["stale"] else s["status"])
        gap = (s["gap_to_100"] or "DONE (verified)").replace("|", "\\|")
        proof = f"`{s['proof_kind']}:{s['proof_cmd']}`".replace("|", "\\|")
        lines.append(f"| **{s['id']}**: {s['title'].replace('|', ' ')} | {score_txt}/100 | {st_txt} | {gap} | {proof} |")
    if state["reasons"]:
        lines += ["", "## Blocking Gaps", ""]
        for r in state["reasons"]:
            lines.append(f"- {r}")
    lines.append("")
    return "\n".join(lines)


def _sync_markdown(root: Path, slug: str) -> dict:
    state = _evaluate_board(root, slug, allow_blocked=False)
    _atomic_write_text(_md_path(root, slug), render_markdown(state))
    return state


def _format_gap_summary(state: dict, script_hint: str) -> str:
    lines = [
        f"Spec-to-100 board `{state['slug']}` is NOT 100% done ({state['verified_fresh']}/{state['total']} fresh at 100):",
    ]
    for s in state["specs"]:
        if s["effective_score"] < 100 and not (s["status"] == "blocked" and not s["tampered"]):
            lines.append(
                f"  - {s['id']} ({s['effective_score']}/100, {s['title']}): "
                f"left={s['gap_to_100']} | next={s['next_action']}"
            )
    if state["stale_ids"]:
        lines.append(f"Run: py -3 -B {script_hint} reverify-all --root . --slug {state['slug']}")
    elif state["open_ids"]:
        first = state["open_ids"][0]
        lines.append(f"Close gaps and prove 100 via: py -3 -B {script_hint} verify --root . --slug {state['slug']} --id {first}")
    return "\n".join(lines)


def cmd_init(args: argparse.Namespace) -> int:
    root = _validate_root(args.root)
    slug = _safe_slug(args.slug)
    size = str(args.size or "M").upper()
    if size not in VALID_SIZES:
        raise ValueError(f"--size must be one of {sorted(VALID_SIZES)}")
    session_id = _safe_session(args.session)

    raw_specs: list[dict] = []
    if args.specs_json:
        loaded = json.loads(Path(args.specs_json).read_text(encoding="utf-8"))
        items = loaded["specs"] if isinstance(loaded, dict) and "specs" in loaded else loaded
        raw_specs.extend(_normalize_spec_obj(x) for x in items)
    if args.stdin:
        loaded = json.loads(sys.stdin.read())
        items = loaded["specs"] if isinstance(loaded, dict) and "specs" in loaded else loaded
        raw_specs.extend(_normalize_spec_obj(x) for x in items)
    for item in args.spec or []:
        raw_specs.append(_parse_spec_arg(item))
    if not raw_specs:
        raise ValueError("init requires at least one spec via --spec, --specs-json, or --stdin")

    subcheck_map: dict[str, list[dict]] = {}
    for raw_sc in args.subcheck or []:
        parts = [p.strip() for p in raw_sc.split("|", 2)]
        if len(parts) != 3:
            raise ValueError(f"invalid --subcheck {raw_sc!r}; expected 'SpecID|CheckID|Label'")
        sid, cid, label = parts
        if not SAFE_ID_RE.match(cid) or len(label) < 2:
            raise ValueError(f"invalid subcheck {raw_sc!r}")
        subcheck_map.setdefault(sid, []).append({"id": cid, "label": label, "passed": False})

    seen: set[str] = set()
    for sp in raw_specs:
        if sp["id"] in seen:
            raise ValueError(f"duplicate spec id: {sp['id']}")
        seen.add(sp["id"])
        if sp["id"] in subcheck_map:
            existing_ids = {c["id"] for c in sp["subchecks"]}
            for sc in subcheck_map[sp["id"]]:
                if sc["id"] not in existing_ids:
                    sp["subchecks"].append(sc)
                    existing_ids.add(sc["id"])

    db = _db_path(root, slug)
    if db.exists() and not args.force:
        raise ValueError(f"spec board {slug!r} already exists; use add-spec/update/verify or pass --force")
    if db.exists() and args.force:
        db.unlink()

    now = time.time()
    baseline = compute_tree_fingerprint(root)
    lock_hash = _lock_digest([(s["id"], s["proof_kind"], s["proof_cmd"]) for s in raw_specs])
    with _connect(db) as conn:
        conn.execute(
            "INSERT INTO boards (slug, session_id, title, size, spec_lock_sha256, baseline_tree_sha, max_rounds, created_at, updated_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (slug, session_id, args.title.strip(), size, lock_hash, baseline, int(args.max_rounds), now, now),
        )
        spec_rows = [
            (
                sp["id"], sp["title"], sp["proof_kind"], sp["proof_cmd"],
                json.dumps(sp["subchecks"]), sp["gap_to_100"], sp["next_action"], now,
            )
            for sp in raw_specs
        ]
        conn.executemany(
            "INSERT INTO specs (id, title, proof_kind, proof_cmd, subchecks_json, score, status, gap_to_100, next_action, updated_at) "
            "VALUES (?, ?, ?, ?, ?, 0, 'open', ?, ?, ?)",
            spec_rows,
        )
        conn.execute("INSERT INTO events (spec_id, action, score, detail, created_at) VALUES ('', 'init', 0, ?, ?)", (f"{len(raw_specs)} specs", now))

    _record_pointers(root, slug, session_id)
    state = _sync_markdown(root, slug)
    if args.json:
        print(json.dumps(state, indent=2))
    else:
        print(render_markdown(state))
    return 0


def cmd_add_spec(args: argparse.Namespace) -> int:
    root = _validate_root(args.root)
    slug = resolve_slug(root, args.slug, args.session)
    if not slug:
        raise ValueError("spec board not found; pass --slug or run init first")
    sp = _parse_spec_arg(args.spec)
    now = time.time()
    with _connect(_db_path(root, slug)) as conn:
        if conn.execute("SELECT 1 FROM specs WHERE id = ?", (sp["id"],)).fetchone():
            raise ValueError(f"spec {sp['id']!r} already exists in board {slug!r}")
        conn.execute(
            "INSERT INTO specs (id, title, proof_kind, proof_cmd, subchecks_json, score, status, gap_to_100, next_action, updated_at) "
            "VALUES (?, ?, ?, ?, ?, 0, 'open', ?, ?, ?)",
            (
                sp["id"], sp["title"], sp["proof_kind"], sp["proof_cmd"],
                json.dumps(sp["subchecks"]), sp["gap_to_100"], sp["next_action"], now,
            ),
        )
        _recompute_lock(conn)
        conn.execute("INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?, 'add-spec', 0, ?, ?)", (sp["id"], sp["title"], now))
    state = _sync_markdown(root, slug)
    print(json.dumps(state, indent=2) if args.json else render_markdown(state))
    return 0


def cmd_update(args: argparse.Namespace) -> int:
    root = _validate_root(args.root)
    slug = resolve_slug(root, args.slug, args.session)
    if not slug:
        raise ValueError("spec board not found; pass --slug or run init first")

    gap = str(args.gap or "").strip()
    nxt = str(args.next or "").strip()
    if len(gap) < MIN_TEXT_CHARS:
        raise ValueError(f"--gap must describe the concrete delta left to reach 100 (at least {MIN_TEXT_CHARS} chars)")
    if len(nxt) < MIN_TEXT_CHARS:
        raise ValueError(f"--next must state the concrete next action (at least {MIN_TEXT_CHARS} chars)")

    now = time.time()
    with _connect(_db_path(root, slug)) as conn:
        row = conn.execute("SELECT * FROM specs WHERE id = ?", (args.id,)).fetchone()
        if row is None:
            raise ValueError(f"unknown spec id {args.id!r} in board {slug!r}")
        subchecks = json.loads(row["subchecks_json"] or "[]")
        if args.check:
            by_id = {c["id"]: c for c in subchecks}
            for item in args.check:
                if "=" not in item:
                    raise ValueError(f"invalid --check {item!r}; expected 'CheckID=pass|fail'")
                cid, val = [x.strip() for x in item.split("=", 1)]
                if cid not in by_id or val.lower() not in ("pass", "fail", "true", "false", "1", "0"):
                    raise ValueError(f"unknown subcheck or status in --check {item!r}")
                by_id[cid]["passed"] = val.lower() in ("pass", "true", "1")

        if args.score is not None:
            score = int(args.score)
            if score > 80:
                print(
                    f"ERROR: score {score} > 80 is forbidden via `update`. "
                    f"Maximum unverified WIP score is 80; run `spec_rubric.py verify --root . --slug {slug} --id {args.id}` "
                    "to prove 100 with external evidence.",
                    file=sys.stderr,
                )
                return 2
            if score not in ANCHOR_SCORES:
                raise ValueError(f"--score must be an anchored WIP tier in {sorted(ANCHOR_SCORES)} (got {score})")
        elif subchecks:
            passed_cnt = sum(1 for c in subchecks if c["passed"])
            score = min(80, round((passed_cnt / len(subchecks)) * 80))
        else:
            raise ValueError("update requires --score <0|25|50|75|80> (or subchecks via --check)")

        conn.execute(
            "UPDATE specs SET score = ?, status = 'open', gap_to_100 = ?, next_action = ?, subchecks_json = ?, "
            "proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '', updated_at = ? WHERE id = ?",
            (score, gap, nxt, json.dumps(subchecks), now, args.id),
        )
        conn.execute("INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?, 'update', ?, ?, ?)", (args.id, score, gap[:200], now))
        conn.execute("UPDATE boards SET updated_at = ? WHERE slug = ?", (now, slug))

    state = _sync_markdown(root, slug)
    print(json.dumps(state, indent=2) if args.json else render_markdown(state))
    return 0


def _verify_one(root: Path, slug: str, conn: sqlite3.Connection, row: sqlite3.Row, timeout: int,
                artifact: str | None = None, critic_verdict: str | None = None, critic_notes: str | None = None) -> tuple[bool, dict]:
    sid = row["id"]
    kind = row["proof_kind"]
    proof_cmd = row["proof_cmd"]
    now = time.time()
    tree_sha = compute_tree_fingerprint(root)
    rounds = int(row["rounds"]) + 1

    if kind == "cmd":
        _validate_proof_cmd(proof_cmd)
        env = {**os.environ, "PYTHONDONTWRITEBYTECODE": "1"}
        try:
            proc = subprocess.run(
                proof_cmd,
                shell=True,
                cwd=str(root),
                capture_output=True,
                text=True,
                encoding="utf-8",
                errors="replace",
                timeout=timeout,
                env=env,
                creationflags=NO_WINDOW,
            )
            rc = proc.returncode
            combined = (proc.stdout + "\n" + proc.stderr).strip()
        except subprocess.TimeoutExpired:
            rc = 124
            combined = f"timed out after {timeout}s"

        out_sha = hashlib.sha256(combined.encode("utf-8", errors="replace")).hexdigest()
        tail = combined[-600:] if combined else "(no output)"
        if rc == 0:
            receipt = json.dumps(
                {"kind": "cmd", "cmd": proof_cmd, "exit_code": 0, "output_sha256": out_sha, "output_tail": tail, "verified_at": now},
                separators=(",", ":"),
            )
            rcpt_sha = _receipt_digest(slug, sid, kind, proof_cmd, receipt, tree_sha)
            subchecks = json.loads(row["subchecks_json"] or "[]")
            for ck in subchecks:
                ck["passed"] = True
            conn.execute(
                "UPDATE specs SET score = 100, status = 'verified', gap_to_100 = '', next_action = '', "
                "proof_receipt = ?, receipt_sha256 = ?, verified_tree_sha = ?, rounds = ?, subchecks_json = ?, updated_at = ? WHERE id = ?",
                (receipt, rcpt_sha, tree_sha, rounds, json.dumps(subchecks), now, sid),
            )
            conn.execute("INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?, 'verify-pass', 100, ?, ?)", (sid, out_sha[:16], now))
            return True, {"id": sid, "passed": True, "score": 100, "exit_code": 0, "output_tail": tail}

        fail_gap = f"proof command failed (exit {rc}): {tail.splitlines()[-1][:200] if tail.splitlines() else 'non-zero exit'}"
        new_score = min(int(row["score"]), 75) if int(row["score"]) < 100 else 50
        conn.execute(
            "UPDATE specs SET score = ?, status = 'open', gap_to_100 = ?, next_action = ?, "
            "proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '', rounds = ?, updated_at = ? WHERE id = ?",
            (new_score, fail_gap, f"Fix failing proof for {sid} and re-run verify", rounds, now, sid),
        )
        conn.execute("INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?, 'verify-fail', ?, ?, ?)", (sid, new_score, fail_gap[:200], now))
        return False, {"id": sid, "passed": False, "score": new_score, "exit_code": rc, "output_tail": tail}

    target_rel = artifact or proof_cmd
    resolved = _ensure_contained(root, target_rel)
    if not resolved.is_file() or resolved.stat().st_size == 0:
        raise ValueError(f"artifact {target_rel!r} does not exist or is empty")
    notes = str(critic_notes or "").strip()
    if str(critic_verdict or "").strip().lower() != "approve":
        raise ValueError(f"{kind} proof requires --critic-verdict approve from a fresh verifier")
    if len(notes) < MIN_CRITIC_NOTES_CHARS:
        raise ValueError(f"{kind} proof requires --critic-notes of at least {MIN_CRITIC_NOTES_CHARS} chars")
    art_sha = _file_digest(resolved)
    receipt = json.dumps(
        {"kind": kind, "artifact": resolved.relative_to(root).as_posix(), "artifact_sha256": art_sha,
         "critic_verdict": "approve", "critic_notes": notes, "verified_at": now},
        separators=(",", ":"),
    )
    rcpt_sha = _receipt_digest(slug, sid, kind, proof_cmd, receipt, tree_sha)
    conn.execute(
        "UPDATE specs SET score = 100, status = 'verified', gap_to_100 = '', next_action = '', "
        "proof_receipt = ?, receipt_sha256 = ?, verified_tree_sha = ?, rounds = ?, updated_at = ? WHERE id = ?",
        (receipt, rcpt_sha, tree_sha, rounds, now, sid),
    )
    conn.execute("INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?, 'verify-pass', 100, ?, ?)", (sid, art_sha[:16], now))
    return True, {"id": sid, "passed": True, "score": 100, "artifact_sha256": art_sha}


def cmd_verify(args: argparse.Namespace) -> int:
    root = _validate_root(args.root)
    slug = resolve_slug(root, args.slug, args.session)
    if not slug:
        raise ValueError("spec board not found; pass --slug or run init first")
    with _connect(_db_path(root, slug)) as conn:
        row = conn.execute("SELECT * FROM specs WHERE id = ?", (args.id,)).fetchone()
        if row is None:
            raise ValueError(f"unknown spec id {args.id!r} in board {slug!r}")
        ok, detail = _verify_one(
            root, slug, conn, row, int(args.timeout),
            artifact=args.artifact, critic_verdict=args.critic_verdict, critic_notes=args.critic_notes,
        )
        conn.execute("UPDATE boards SET updated_at = ? WHERE slug = ?", (time.time(), slug))
    state = _sync_markdown(root, slug)
    payload = {"ok": ok, "verify": detail, "board": state}
    print(json.dumps(payload, indent=2) if args.json else render_markdown(state))
    return 0 if ok else 1


def cmd_block(args: argparse.Namespace) -> int:
    root = _validate_root(args.root)
    slug = resolve_slug(root, args.slug, args.session)
    if not slug:
        raise ValueError("spec board not found; pass --slug or run init first")
    evidence = str(args.evidence or "").strip()
    unblock = str(args.unblock or "").strip()
    if len(evidence) < MIN_TEXT_CHARS or len(unblock) < MIN_TEXT_CHARS:
        raise ValueError("--evidence and --unblock must each be at least 6 characters")
    now = time.time()
    with _connect(_db_path(root, slug)) as conn:
        if not conn.execute("SELECT 1 FROM specs WHERE id = ?", (args.id,)).fetchone():
            raise ValueError(f"unknown spec id {args.id!r} in board {slug!r}")
        conn.execute(
            "UPDATE specs SET status = 'blocked', score = CASE WHEN score = 100 THEN 75 ELSE score END, "
            "gap_to_100 = ?, next_action = ?, block_evidence = ?, block_unblock = ?, "
            "proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '', updated_at = ? WHERE id = ?",
            (f"BLOCKED: {evidence}", f"UNBLOCK: {unblock}", evidence, unblock, now, args.id),
        )
        conn.execute("INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?, 'block', 0, ?, ?)", (args.id, evidence[:200], now))
        conn.execute("UPDATE boards SET updated_at = ? WHERE slug = ?", (now, slug))
    state = _sync_markdown(root, slug)
    print(json.dumps(state, indent=2) if args.json else render_markdown(state))
    return 0


def cmd_reverify_all(args: argparse.Namespace) -> int:
    root = _validate_root(args.root)
    slug = resolve_slug(root, args.slug, args.session)
    if not slug:
        raise ValueError("spec board not found; pass --slug or run init first")
    results = []
    all_ok = True
    with _connect(_db_path(root, slug)) as conn:
        rows = conn.execute("SELECT * FROM specs WHERE status = 'verified' ORDER BY id").fetchall()
        tree_sha = compute_tree_fingerprint(root)
        now = time.time()
        refresh_rows: list[tuple[str, str, float, str]] = []
        demote_rows: list[tuple[str, str, float, str]] = []
        for row in rows:
            if row["proof_kind"] == "cmd":
                ok, detail = _verify_one(root, slug, conn, row, int(args.timeout))
                results.append(detail)
                if not ok:
                    all_ok = False
            else:
                prev = json.loads(row["proof_receipt"] or "{}")
                art_rel = prev.get("artifact") or row["proof_cmd"]
                resolved = _ensure_contained(root, art_rel)
                cur_sha = _file_digest(resolved)
                if cur_sha == prev.get("artifact_sha256") and resolved.is_file():
                    rcpt_sha = _receipt_digest(slug, row["id"], row["proof_kind"], row["proof_cmd"], row["proof_receipt"], tree_sha)
                    refresh_rows.append((tree_sha, rcpt_sha, now, row["id"]))
                    results.append({"id": row["id"], "passed": True, "score": 100, "artifact_unchanged": True})
                else:
                    all_ok = False
                    demote_rows.append((
                        f"REGRESSION: artifact {art_rel} changed or disappeared; re-verify with critic",
                        f"Re-verify {row['id']} via verify --artifact {art_rel} --critic-verdict approve",
                        now,
                        row["id"],
                    ))
                    results.append({"id": row["id"], "passed": False, "score": 50, "reason": "artifact_changed"})
        if refresh_rows:
            conn.executemany(
                "UPDATE specs SET verified_tree_sha = ?, receipt_sha256 = ?, updated_at = ? WHERE id = ?",
                refresh_rows,
            )
        if demote_rows:
            conn.executemany(
                "UPDATE specs SET score = 50, status = 'open', gap_to_100 = ?, next_action = ?, "
                "proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '', updated_at = ? WHERE id = ?",
                demote_rows,
            )
        conn.execute("UPDATE boards SET updated_at = ? WHERE slug = ?", (time.time(), slug))
    state = _sync_markdown(root, slug)
    payload = {"ok": all_ok and state["passed"], "reverified": results, "board": state}
    print(json.dumps(payload, indent=2) if args.json else render_markdown(state))
    return 0 if (all_ok and state["passed"]) else 1


def cmd_status(args: argparse.Namespace) -> int:
    root = _validate_root(args.root)
    slug = resolve_slug(root, args.slug, args.session)
    if not slug:
        if args.json:
            print(json.dumps({"exists": False, "passed": False, "verdict": "NO_SPEC_BOARD"}))
        else:
            print("No active Spec-to-100 board found.")
        return 1
    state = _evaluate_board(root, slug, allow_blocked=bool(args.allow_blocked))
    print(json.dumps(state, indent=2) if args.json else render_markdown(state))
    return 0


def cmd_verdict(args: argparse.Namespace) -> int:
    root = _validate_root(args.root)
    slug = resolve_slug(root, args.slug, args.session)
    if not slug:
        out = {"exists": False, "passed": False, "verdict": "NO_SPEC_BOARD", "reasons": ["no active spec-rubric board"]}
        print(json.dumps(out, indent=2) if args.json else "SPEC_RUBRIC_MISSING: no active spec board found")
        return 1
    state = _evaluate_board(root, slug, allow_blocked=bool(args.allow_blocked))
    print(json.dumps(state, indent=2) if args.json else render_markdown(state))
    return 0 if state["passed"] else 1


def _is_exempt_write_path(root: Path, target: str) -> tuple[bool, bool]:
    """Return (is_tamper_target, is_exempt_scratch_or_brain)."""
    norm = str(target or "").replace("\\", "/").strip()
    low = norm.lower()
    if "/.scratch/spec-rubric/" in low or low.startswith(".scratch/spec-rubric/") or low.endswith("/.scratch/spec-rubric"):
        return True, False
    try:
        cand = Path(target)
        if not cand.is_absolute():
            cand = root / cand
        rel = cand.resolve().relative_to(root).as_posix().lower()
        if rel == ".scratch/spec-rubric" or rel.startswith(".scratch/spec-rubric/"):
            return True, False
        if rel == ".scratch" or rel.startswith(".scratch/"):
            return False, True
    except (OSError, ValueError):
        if "/.gemini/" in low and "/brain/" in low:
            return False, True
        if "/.scratch/" in low or low.startswith(".scratch/"):
            return False, True
    return False, False


def cmd_hook_check(args: argparse.Namespace) -> int:
    root = _validate_root(args.root)
    script_hint = Path(__file__).resolve().as_posix()
    session_id = _safe_session(args.session)
    slug = resolve_slug(root, args.slug, session_id) if session_id else resolve_slug(root, args.slug, None)
    if not slug and not args.strict_session:
        slug = resolve_slug(root, None, None)

    def emit(block: bool, reason: str = "", status_text: str = "", board: dict | None = None) -> int:
        payload = {"block": block, "reason": reason, "status": status_text}
        if board is not None:
            payload["verified_fresh"] = board["verified_fresh"]
            payload["total"] = board["total"]
            payload["slug"] = board["slug"]
        print(json.dumps(payload))
        return 0

    if args.event == "pre-write":
        tamper, exempt = _is_exempt_write_path(root, args.target or "")
        if tamper:
            return emit(
                True,
                "deepmodebot spec-rubric anti-tamper blocked direct edits to .scratch/spec-rubric/: "
                "use spec_rubric.py init/update/verify/reverify-all instead.",
            )
        if exempt:
            return emit(False)
        if not slug and args.require_board:
            sess_flag = f" --session {session_id}" if session_id else ""
            slug_hint = f"s-{session_id[:12]}" if session_id else "task"
            return emit(
                True,
                "deepmodebot spec-rubric gate: initialize Spec-to-100 specs BEFORE editing repository files. "
                f'Run: py -3 -B "{script_hint}" init --root . --slug {slug_hint}{sess_flag} --title "<goal>" '
                '--spec "S1|<deliverable>|cmd:<verification command>"',
            )
        if slug:
            st = _evaluate_board(root, slug, allow_blocked=True)
            return emit(False, status_text=f"specs {st['verified_fresh']}/{st['total']} @100%", board=st)
        return emit(False)

    if args.event == "pre-ship":
        if not slug:
            if args.require_board and args.dirty:
                return emit(
                    True,
                    "deepmodebot spec-rubric gate blocked commit/PR: repository has edits with no Spec-to-100 board. "
                    f'Initialize and verify all specs to 100 via "{script_hint}".',
                )
            return emit(False)
        st = _evaluate_board(root, slug, allow_blocked=False)
        if not st["passed"]:
            return emit(True, "deepmodebot spec-rubric gate blocked commit/PR:\n" + _format_gap_summary(st, script_hint), board=st)
        return emit(False, status_text=f"specs {st['verified_fresh']}/{st['total']} @100%", board=st)

    if args.event == "stop":
        if not slug:
            if args.require_board and args.dirty:
                sess_flag = f" --session {session_id}" if session_id else ""
                return emit(
                    True,
                    "deepmodebot spec-rubric stop gate: repository files were edited without a Spec-to-100 board. "
                    f'Initialize specs and prove every item to 100 via: py -3 -B "{script_hint}" init --root . '
                    f'--slug task{sess_flag} --title "<goal>" --spec "S1|<spec>|cmd:<proof>"',
                )
            return emit(False)
        st = _evaluate_board(root, slug, allow_blocked=True)
        if not st["passed"]:
            return emit(
                True,
                "deepmodebot spec-rubric stop gate blocked completion:\n" + _format_gap_summary(st, script_hint),
                status_text=f"specs {st['verified_fresh']}/{st['total']} @100%",
                board=st,
            )
        return emit(False, status_text=f"specs {st['verified_fresh']}/{st['total']} @100%", board=st)

    raise ValueError(f"unknown hook event: {args.event!r}")


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description="Fail-closed Spec-to-100 Rubric Ledger & Verifier")
    sub = p.add_subparsers(dest="command", required=True)

    p_init = sub.add_parser("init")
    p_init.add_argument("--root", default=".")
    p_init.add_argument("--slug", required=True)
    p_init.add_argument("--session", default="")
    p_init.add_argument("--title", required=True)
    p_init.add_argument("--size", default="M")
    p_init.add_argument("--max-rounds", type=int, default=DEFAULT_MAX_ROUNDS)
    p_init.add_argument("--spec", action="append", default=[])
    p_init.add_argument("--subcheck", action="append", default=[])
    p_init.add_argument("--specs-json", default="")
    p_init.add_argument("--stdin", action="store_true")
    p_init.add_argument("--force", action="store_true")
    p_init.add_argument("--json", action="store_true")
    p_init.set_defaults(func=cmd_init)

    p_add = sub.add_parser("add-spec")
    p_add.add_argument("--root", default=".")
    p_add.add_argument("--slug", default="")
    p_add.add_argument("--session", default="")
    p_add.add_argument("--spec", required=True)
    p_add.add_argument("--json", action="store_true")
    p_add.set_defaults(func=cmd_add_spec)

    p_upd = sub.add_parser("update")
    p_upd.add_argument("--root", default=".")
    p_upd.add_argument("--slug", default="")
    p_upd.add_argument("--session", default="")
    p_upd.add_argument("--id", required=True)
    p_upd.add_argument("--score", type=int, default=None)
    p_upd.add_argument("--gap", required=True)
    p_upd.add_argument("--next", required=True)
    p_upd.add_argument("--check", action="append", default=[])
    p_upd.add_argument("--json", action="store_true")
    p_upd.set_defaults(func=cmd_update)

    p_ver = sub.add_parser("verify")
    p_ver.add_argument("--root", default=".")
    p_ver.add_argument("--slug", default="")
    p_ver.add_argument("--session", default="")
    p_ver.add_argument("--id", required=True)
    p_ver.add_argument("--artifact", default="")
    p_ver.add_argument("--critic-verdict", default="")
    p_ver.add_argument("--critic-notes", default="")
    p_ver.add_argument("--timeout", type=int, default=120)
    p_ver.add_argument("--json", action="store_true")
    p_ver.set_defaults(func=cmd_verify)

    p_blk = sub.add_parser("block")
    p_blk.add_argument("--root", default=".")
    p_blk.add_argument("--slug", default="")
    p_blk.add_argument("--session", default="")
    p_blk.add_argument("--id", required=True)
    p_blk.add_argument("--evidence", required=True)
    p_blk.add_argument("--unblock", required=True)
    p_blk.add_argument("--json", action="store_true")
    p_blk.set_defaults(func=cmd_block)

    p_rev = sub.add_parser("reverify-all")
    p_rev.add_argument("--root", default=".")
    p_rev.add_argument("--slug", default="")
    p_rev.add_argument("--session", default="")
    p_rev.add_argument("--timeout", type=int, default=120)
    p_rev.add_argument("--json", action="store_true")
    p_rev.set_defaults(func=cmd_reverify_all)

    p_st = sub.add_parser("status")
    p_st.add_argument("--root", default=".")
    p_st.add_argument("--slug", default="")
    p_st.add_argument("--session", default="")
    p_st.add_argument("--allow-blocked", action="store_true")
    p_st.add_argument("--json", action="store_true")
    p_st.set_defaults(func=cmd_status)

    p_vd = sub.add_parser("verdict")
    p_vd.add_argument("--root", default=".")
    p_vd.add_argument("--slug", default="")
    p_vd.add_argument("--session", default="")
    p_vd.add_argument("--strict", action="store_true")
    p_vd.add_argument("--allow-blocked", action="store_true")
    p_vd.add_argument("--json", action="store_true")
    p_vd.set_defaults(func=cmd_verdict)

    p_hk = sub.add_parser("hook-check")
    p_hk.add_argument("--root", default=".")
    p_hk.add_argument("--event", required=True, choices=("pre-write", "pre-ship", "stop"))
    p_hk.add_argument("--slug", default="")
    p_hk.add_argument("--session", default="")
    p_hk.add_argument("--target", default="")
    p_hk.add_argument("--command", default="")
    p_hk.add_argument("--dirty", action="store_true")
    p_hk.add_argument("--require-board", action="store_true")
    p_hk.add_argument("--strict-session", action="store_true")
    p_hk.add_argument("--json", action="store_true")
    p_hk.set_defaults(func=cmd_hook_check)

    return p


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        return int(args.func(args))
    except (ValueError, FileNotFoundError) as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
