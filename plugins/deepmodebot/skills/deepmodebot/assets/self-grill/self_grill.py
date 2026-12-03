#!/usr/bin/env python3
"""Deterministic diff-aware self-grill and Adaptive Hotspot Prosecutor engine for deepmodebot.

    python self_grill.py check-diff --root <repo> [--base <ref>] [--staged] [--json]
    python self_grill.py init --root <repo> --slug <slug> [--phase plan|checks|both] [--base <ref>] [--staged] [--force] [--refresh] [--json]
    python self_grill.py answer --dir <dir> --id <qid> --status proven|na|failed|blocked --answer <text> [--receipt <ref>] [--json]
    python self_grill.py verdict --dir <dir> [--strict] [--allow-stale] [--json]
    python self_grill.py bundle --root <repo> [--slug <slug>] [--role prosecutor|verifier|judge] [--mode blind|full] [--claims-stdin | --claims-file <path>] [--confession <text>] [--spec-file <path> --base <ref> [--head <ref>] [--check-cmd <cmd>]...] [--json]
"""
import argparse
import functools
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
import time
import unicodedata
from pathlib import Path

sys.dont_write_bytecode = True

SLUG_RE = re.compile(r"[a-z0-9]+(?:-[a-z0-9]+)*")

SENSITIVE_PATH_RE = re.compile(
    r"(?:^|/)(?:\.github/workflows/|hooks\.json$|mcp_config\.json$|AGENTS\.md$|CLAUDE\.md$|migrations?/|contain/)"
    r"|(?:^|/|.)\.env(?:\.|$)"
    r"|(?:^|[/._-])(?:auth|oauth|jwt|password|passwords|login|sso|mfa|session|token|tokens|secret|secrets"
    r"|credential|credentials|cred|rbac|acl|permission|permissions|policy|security|guard|sanitize|sanitizer"
    r"|crypto|signature|billing|stripe|payment|payments)(?:$|[/._-])",
    re.I,
)

TEST_PATH_RE = re.compile(
    r"(^|/)(?:tests?/|spec/|__tests__/|evals/)|(?:^|/)(?:test_[^/]+|[^/]+(?:_test|\.test|\.spec)\.[^/]+)$",
    re.I,
)

CODE_EXTS = {
    ".py", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs",
    ".rs", ".go", ".java", ".cs", ".rb", ".php", ".c", ".cc", ".cpp", ".h", ".hpp",
    ".lua", ".luau",
}

SHELL_OR_SCRIPT_EXTS = {".sh", ".bash", ".zsh", ".ps1", ".cmd", ".bat", ".py", ".mjs", ".cjs", ".ts", ".js"}

SCHEMA_OR_CONFIG_EXTS = {".json", ".yaml", ".yml", ".toml", ".sql", ".ini", ".cfg"}

PROOF_EXTS = {".lean", ".v", ".thy", ".tla", ".smt2", ".tex"}
UI_EXTS = frozenset({".html", ".htm", ".css", ".scss", ".jsx", ".tsx", ".vue", ".svelte", ".astro"})
NON_GIT_SKIP_DIRS = {
    ".git", ".scratch", ".worktrees", "__pycache__", "node_modules",
    ".venv", "venv", "target", "dist", "build", ".pytest_cache", ".lake",
}
SKILL_OR_PROMPT_RE = re.compile(
    r"(^|/)(?:SKILL\.md$|commands/|references/|agents/|prompts?/|\.claude-plugin/|\.antigravity-plugin/|\.omp-plugin/)",
    re.I,
)

HASH_COMMENT_EXTS = {".py", ".rb", ".sh", ".bash", ".zsh", ".ps1"}
import ast
import importlib.util

NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
BACKEND_EXTS = {".py", ".go", ".rs", ".cs", ".fs", ".ts", ".js", ".mjs", ".java", ".kt", ".sql", ".c", ".cc", ".cpp"}
SLASH_COMMENT_EXTS = {
    ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs",
    ".rs", ".go", ".java", ".cs", ".php", ".c", ".cc", ".cpp", ".h", ".hpp",
}
DASH_COMMENT_EXTS = {".lua", ".luau", ".sql"}
COMMENT_SCAN_EXTS = CODE_EXTS | HASH_COMMENT_EXTS | DASH_COMMENT_EXTS

LUAU_DIRECTIVE_RE = re.compile(r"^!(?:strict|nonstrict|nocheck|native|optimize)\b", re.I)

COMMENT_KEEP_RE = re.compile(
    r"(?:spdx-license-identifier|copyright\b|prettier-ignore|https?://\S+)",
    re.I,
)
COMMENT_SCENT_RE = re.compile(
    r"(?:eslint-disable|@ts-ignore|@ts-expect-error|\bnoqa\b|type:\s*ignore|\btodo\b|\bfixme\b"
    r"|\bimportant\b|\bdo\s+not\s+remove\b|\btoo\s+risky\b|\bfine\s+for\s+now\b|\bworkaround\b|\bhack\b)",
    re.I,
)
WORKAROUND_SMELL_PATTERNS = (
    ("imperative-timer", re.compile(r"\b(?:setTimeout|requestAnimationFrame|requestIdleCallback)\s*\("), False),
    ("raw-use-effect", re.compile(r"\buseEffect\s*\("), False),
    ("unsafe-type-escape", re.compile(r"\bas\s+any\b|\bas\s+unknown\s+as\b"), True),
)
JS_TS_SMELL_EXTS = frozenset({".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".vue", ".svelte"})
STRING_LITERAL_RE = re.compile(r'"(?:\\.|[^"\\])*"|\'(?:\\.|[^\'\\])*\'|`(?:\\.|[^`\\])*`')
TOY_SHORTCUT_PATTERNS = (
    (
        "not-implemented-stub",
        re.compile(r"\b(?:NotImplementedError|unimplemented!\s*\(|todo!\s*\(|throw\s+new\s+Error\s*\(\s*['\"]not\s+implemented)", re.I),
        True,
    ),
    (
        "placeholder-shortcut",
        re.compile(
            r"\b(?:placeholder\s+(?:impl|implementation|stub|logic|value|return|data|code|solver|mesh|fallback)"
            r"|stub\s+for\s+now|simplified\s+fallback|fake_data|mock_data|optional\s+hardcore)\b",
            re.I,
        ),
        True,
    ),
    (
        "deferred-real-impl",
        re.compile(r"\b(?:TODO|FIXME)\b.{0,40}\b(?:later|hardcore|real\s+impl|future|upgrade|placeholder)\b", re.I),
        True,
    ),
)

CMD_RECEIPT_RE = re.compile(r"^cmd:\s*\S+.*(?:\bexit\s+0\b|\bok\b|\bpass(?:ed)?\b)", re.I)
URL_RECEIPT_RE = re.compile(r"^https?://\S+$", re.I)
FILE_LINE_TOKEN_RE = re.compile(r"([A-Za-z0-9_./\\-]+?\.[A-Za-z0-9]{1,10})(?::(\d+))?")

CLAIM_OVERCLAIM_RE = re.compile(
    r"(?<![A-Za-z0-9_])(?:100%|always\s+works|never\s+fails|zero\s+(?:bugs|errors|failures|gaps)"
    r"|completely\s+bug[- ]free|supports?\s+all|handles?\s+every|guaranteed\s+to)(?![A-Za-z0-9_])",
    re.I,
)


def reject_unsafe_root(root_arg: Path) -> Path:
    if root_arg.is_symlink():
        raise SystemExit(f"project root cannot be a symlink: {root_arg}")
    resolved = root_arg.resolve()
    if not resolved.is_dir():
        raise SystemExit(f"project root does not exist: {resolved}")
    if resolved.parent == resolved:
        raise SystemExit(f"refusing filesystem root as project root: {resolved}")
    forbidden = {Path.home().resolve(), Path(tempfile.gettempdir()).resolve()}
    for extra in ("/tmp", "/var/tmp", "/private/tmp"):
        p = Path(extra)
        if p.exists():
            forbidden.add(p.resolve())
    if resolved in forbidden:
        raise SystemExit(f"refusing home or system temp directory as project root: {resolved}")
    return resolved


def ensure_contained(target: Path, root: Path) -> Path:
    resolved_root = reject_unsafe_root(root)
    if target.is_symlink():
        raise SystemExit(f"refusing symlink path: {target}")
    resolved_target = target.resolve()
    try:
        rel_parts = resolved_target.relative_to(resolved_root).parts
    except ValueError as err:
        raise SystemExit(f"path {resolved_target} escapes project root {resolved_root}") from err
    probe = resolved_root
    for part in rel_parts:
        probe = probe / part
        if probe.is_symlink():
            raise SystemExit(f"refusing symlink component inside root: {probe}")
    return resolved_target


def atomic_write_text(target: Path, content: str, root: Path) -> None:
    atomic_write_bytes(target, content.encode("utf-8"), root)


def atomic_write_bytes(target: Path, content: bytes, root: Path) -> None:
    safe_target = ensure_contained(target, root)
    safe_parent = ensure_contained(safe_target.parent, root)
    safe_parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{safe_target.name}.", suffix=".tmp", dir=str(safe_parent))
    tmp_path = Path(tmp_name)
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(content)
            handle.flush()
            os.fsync(handle.fileno())
        last_err = None
        for attempt in range(5):
            try:
                os.replace(str(tmp_path), str(safe_target))
                last_err = None
                break
            except PermissionError as err:
                last_err = err
                time.sleep(0.05 * (attempt + 1))
        if last_err is not None:
            raise last_err
    finally:
        if tmp_path.exists():
            try:
                tmp_path.unlink()
            except OSError:
                pass


def _run_git(root: Path, args: list[str]) -> subprocess.CompletedProcess:
    env = dict(os.environ)
    env["GIT_OPTIONAL_LOCKS"] = "0"
    return subprocess.run(
        ["git", "-c", "core.quotePath=false", "-C", str(root), *args],
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        env=env,
        check=False,
        creationflags=NO_WINDOW,
    )


def _is_git_root_or_worktree(root: Path) -> bool:
    if (root / ".git").exists():
        return True
    res = _run_git(root, ["rev-parse", "--show-toplevel"])
    if res.returncode != 0:
        return False
    try:
        return Path(res.stdout.strip()).resolve() == root.resolve()
    except OSError:
        return False


def _iter_non_git_files(safe_root: Path, cap: int = 200) -> list[str]:
    found: list[str] = []
    for cur_root, dirnames, filenames in os.walk(safe_root):
        dirnames[:] = [
            d for d in sorted(dirnames)
            if d not in NON_GIT_SKIP_DIRS and not (Path(cur_root) / d).is_symlink()
        ]
        base = Path(cur_root)
        for fn in sorted(filenames):
            p = base / fn
            if p.is_symlink():
                continue
            ext = p.suffix.lower()
            if ext in (CODE_EXTS | PROOF_EXTS | SCHEMA_OR_CONFIG_EXTS | {".md"}):
                found.append(p.relative_to(safe_root).as_posix())
                if len(found) >= cap:
                    return found
    return found


def compute_tree_digest(root: Path) -> str:
    safe_root = reject_unsafe_root(root)
    h = hashlib.sha256()
    if _is_git_root_or_worktree(safe_root):
        head = _run_git(safe_root, ["rev-parse", "HEAD"])
        h.update(f"HEAD:{head.stdout.strip()}\n".encode("utf-8"))
        status = _run_git(safe_root, ["status", "--porcelain=v1", "-uno"])
        for line in sorted(status.stdout.splitlines()):
            norm = line.replace("\\", "/")
            if "/.scratch/" in norm or norm.endswith(" .scratch") or ".worktrees/" in norm:
                continue
            h.update((norm + "\n").encode("utf-8"))
        diff = _run_git(safe_root, ["diff", "--relative", "HEAD"])
        h.update(diff.stdout.encode("utf-8", errors="replace"))
        untracked = _run_git(safe_root, ["ls-files", "--others", "--exclude-standard"])
        for rel in sorted(untracked.stdout.splitlines()):
            norm = rel.strip().replace("\\", "/")
            if not norm or norm.startswith((".scratch/", ".worktrees/", "__pycache__/")):
                continue
            p = safe_root / norm
            if p.is_file() and not p.is_symlink():
                try:
                    h.update(f"U:{norm}:{hashlib.sha256(p.read_bytes()).hexdigest()}\n".encode("utf-8"))
                except OSError:
                    pass
    else:
        for rel in _iter_non_git_files(safe_root, cap=200):
            p = safe_root / rel
            if p.is_file() and not p.is_symlink():
                try:
                    h.update(f"NG:{rel}:{hashlib.sha256(p.read_bytes()).hexdigest()}\n".encode("utf-8"))
                except OSError:
                    pass
    return h.hexdigest()[:24]

def _parse_numstat(output: str) -> dict[str, tuple[int, int]]:
    stats: dict[str, tuple[int, int]] = {}
    for line in output.splitlines():
        parts = line.split("\t")
        if len(parts) < 3:
            continue
        add_raw, del_raw, raw_path = parts[0], parts[1], parts[2]
        if " => " in raw_path:
            raw_path = re.sub(r"\{[^{}]* => ([^{}]*)\}", r"\1", raw_path)
            if " => " in raw_path:
                raw_path = raw_path.split(" => ", 1)[1]
        path_norm = raw_path.strip().strip('"').replace("\\", "/")
        if not path_norm or path_norm.startswith((".scratch/", ".worktrees/")):
            continue
        added = int(add_raw) if add_raw.isdigit() else 0
        deleted = int(del_raw) if del_raw.isdigit() else 0
        prev_a, prev_d = stats.get(path_norm, (0, 0))
        stats[path_norm] = (prev_a + added, prev_d + deleted)
    return stats


def _count_file_lines(path: Path) -> int:
    try:
        data = path.read_bytes()
    except OSError:
        return 0
    if b"\x00" in data[:8192] or not data:
        return 0
    return data.count(b"\n") + (0 if data.endswith(b"\n") else 1)


def _find_inline_marker(line: str, marker: str) -> int:
    in_single = False
    in_double = False
    escaped = False
    mlen = len(marker)
    limit = len(line) - mlen + 1
    i = 0
    while i < limit:
        ch = line[i]
        if escaped:
            escaped = False
            i += 1
            continue
        if ch == "\\" and (in_single or in_double):
            escaped = True
            i += 1
            continue
        if ch == "'" and not in_double:
            in_single = not in_single
        elif ch == '"' and not in_single:
            in_double = not in_double
        elif not in_single and not in_double and line.startswith(marker, i):
            if marker == "//" and i > 0 and line[i - 1] == ":":
                i += 1
                continue
            return i
        i += 1
    return -1


def _comment_body(path: str, line: str) -> str | None:
    ext = Path(path).suffix.lower()
    stripped = line.lstrip()
    if ext in HASH_COMMENT_EXTS:
        if stripped.startswith("#!"):
            return None
        if stripped.startswith("#"):
            return stripped[1:].strip()
        idx = _find_inline_marker(line, "#")
        if idx >= 0:
            return line[idx + 1 :].strip()
    elif ext in SLASH_COMMENT_EXTS:
        if stripped.startswith("//"):
            return stripped[2:].strip()
        if stripped.startswith("/*") and not stripped.startswith("/**"):
            body = stripped[2:]
            if body.endswith("*/"):
                body = body[: -2]
            return body.strip(" *")
        idx = _find_inline_marker(line, "//")
        if idx >= 0:
            return line[idx + 2 :].strip()
    elif ext in DASH_COMMENT_EXTS:
        if stripped.startswith("--"):
            body = stripped[2:].strip()
            if ext in (".lua", ".luau") and LUAU_DIRECTIVE_RE.match(body):
                return None
            return body
        idx = _find_inline_marker(line, "--")
        if idx >= 0:
            body = line[idx + 2 :].strip()
            if ext in (".lua", ".luau") and LUAU_DIRECTIVE_RE.match(body):
                return None
            return body
    return None


def _should_keep_comment(body: str) -> bool:
    if not body:
        return True
    if COMMENT_SCENT_RE.search(body):
        return False
    return bool(COMMENT_KEEP_RE.search(body))


def _collect_diff_patches(root: Path, paths: list[str], base: str | None, staged: bool, head_sha: str | None) -> list[str]:
    if not paths:
        return []
    outputs: list[str] = []
    if base:
        res = _run_git(root, ["diff", "--relative", "-U0", base, "--", *paths])
        if res.returncode == 0:
            outputs.append(res.stdout)
    elif staged:
        res = _run_git(root, ["diff", "--relative", "--cached", "-U0", "--", *paths])
        if res.returncode == 0:
            outputs.append(res.stdout)
    elif head_sha:
        res = _run_git(root, ["diff", "--relative", "-U0", "HEAD", "--", *paths])
        if res.returncode == 0:
            outputs.append(res.stdout)
    else:
        cached = _run_git(root, ["diff", "--relative", "--cached", "-U0", "--", *paths])
        if cached.returncode == 0 and cached.stdout:
            outputs.append(cached.stdout)
        unstaged = _run_git(root, ["diff", "--relative", "-U0", "--", *paths])
        if unstaged.returncode == 0 and unstaged.stdout:
            outputs.append(unstaged.stdout)
    return outputs


def _iter_added_lines(
    root: Path, target_paths: set[str], base: str | None, staged: bool, head_sha: str | None
):
    if not target_paths:
        return
    seen_in_diff: set[str] = set()
    seen_pairs: set[tuple[str, int]] = set()
    patches = _collect_diff_patches(root, sorted(target_paths), base, staged, head_sha)
    for patch in patches:
        cur_file = None
        cur_line = 0
        for raw in patch.splitlines():
            if raw.startswith("diff --git "):
                cur_file = None
            elif raw.startswith("+++ "):
                header_path = raw[4:].strip().strip('"')
                if header_path == "/dev/null":
                    cur_file = None
                else:
                    if header_path.startswith("b/"):
                        header_path = header_path[2:]
                    cur_file = header_path.replace("\\", "/")
                    seen_in_diff.add(cur_file)
            elif raw.startswith("@@ "):
                m = re.search(r"\+(\d+)", raw)
                cur_line = int(m.group(1)) if m else 0
            elif cur_file and cur_file in target_paths and raw.startswith("+") and not raw.startswith("+++"):
                key = (cur_file, cur_line)
                if key not in seen_pairs:
                    seen_pairs.add(key)
                    yield cur_file, cur_line, raw[1:]
                cur_line += 1

    if not staged:
        for rel in sorted(target_paths - seen_in_diff):
            target = root / rel
            if not target.is_file() or target.is_symlink():
                continue
            try:
                lines = target.read_text(encoding="utf-8", errors="replace").splitlines()
            except OSError:
                continue
            for idx, line in enumerate(lines, 1):
                yield rel, idx, line


def _scan_added_comments(root: Path, files: list[str], base: str | None, staged: bool, head_sha: str | None) -> list[dict]:
    scan_set = {p for p in files if Path(p).suffix.lower() in COMMENT_SCAN_EXTS}
    found: list[dict] = []
    for rel, line_no, text in _iter_added_lines(root, scan_set, base, staged, head_sha):
        body = _comment_body(rel, text)
        if body is not None and not _should_keep_comment(body):
            found.append(
                {
                    "path": rel,
                    "line": line_no,
                    "text": body[:120],
                    "high_scent": bool(COMMENT_SCENT_RE.search(body)),
                }
            )
    return found


def _python_regex_or_template_lines(root: Path, rel: str) -> set[int]:
    if not rel.lower().endswith(".py"):
        return set()
    target = root / rel
    try:
        src = target.read_text(encoding="utf-8", errors="replace")
        tree = ast.parse(src, filename=rel)
    except (OSError, SyntaxError):
        return set()
    skip: set[int] = set()
    for node in ast.walk(tree):
        if isinstance(node, ast.Call):
            fn = node.func
            is_re_compile = (
                isinstance(fn, ast.Attribute)
                and fn.attr in {"compile", "search", "match", "fullmatch", "sub", "findall", "finditer"}
                and isinstance(fn.value, ast.Name)
                and fn.value.id == "re"
            )
            if is_re_compile and hasattr(node, "lineno") and hasattr(node, "end_lineno"):
                skip.update(range(node.lineno, (node.end_lineno or node.lineno) + 1))
        elif isinstance(node, ast.Constant) and isinstance(node.value, str):
            val = node.value
            if ("/deep " in val or "Hardcore Mode" in val or "hardcore-craft-depth" in val or "(optional hardcore mode)" in val.lower()) and hasattr(node, "lineno"):
                skip.update(range(node.lineno, (getattr(node, "end_lineno", None) or node.lineno) + 1))
    return skip


def _scan_workaround_smells(root: Path, files: list[str], base: str | None, staged: bool, head_sha: str | None) -> list[dict]:
    code_set = {
        p for p in files
        if Path(p).suffix.lower() in JS_TS_SMELL_EXTS
        and not TEST_PATH_RE.search(p)
        and not p.replace("\\", "/").startswith("docs/assets/")
    }
    found: list[dict] = []
    for rel, line_no, text in _iter_added_lines(root, code_set, base, staged, head_sha):
        stripped = text.lstrip()
        if stripped.startswith(("#", "//", "--", "/*", "*")) or "re.compile(" in text:
            continue
        scrubbed = STRING_LITERAL_RE.sub('""', text)
        for kind, pat, is_critical in WORKAROUND_SMELL_PATTERNS:
            if pat.search(scrubbed):
                found.append(
                    {
                        "path": rel,
                        "line": line_no,
                        "kind": kind,
                        "critical": is_critical,
                        "text": text.strip()[:120],
                    }
                )
    return found


def _scan_toy_shortcuts(root: Path, files: list[str], base: str | None, staged: bool, head_sha: str | None) -> list[dict]:
    code_set = {p for p in files if Path(p).suffix.lower() in CODE_EXTS and not TEST_PATH_RE.search(p)}
    skip_cache: dict[str, set[int]] = {}
    found: list[dict] = []
    for rel, line_no, text in _iter_added_lines(root, code_set, base, staged, head_sha):
        if "re.compile(" in text:
            continue
        if rel not in skip_cache:
            skip_cache[rel] = _python_regex_or_template_lines(root, rel)
        if line_no in skip_cache[rel]:
            continue
        cbody = _comment_body(rel, text)
        if cbody is not None and re.search(r"\b(?:placeholder|stub|simplified\s+fallback|optional\s+hardcore)\b", cbody, re.I):
            found.append(
                {
                    "path": rel,
                    "line": line_no,
                    "kind": "comment-placeholder-shortcut",
                    "critical": True,
                    "text": text.strip()[:120],
                }
            )
            continue
        for kind, pat, is_critical in TOY_SHORTCUT_PATTERNS:
            if pat.search(text):
                found.append(
                    {
                        "path": rel,
                        "line": line_no,
                        "kind": kind,
                        "critical": is_critical,
                        "text": text.strip()[:120],
                    }
                )
                break
    return found


def _scan_backend_perf_traps(root: Path, files: list[str]) -> list[dict]:
    perf_script = Path(__file__).resolve().parent.parent / "perf-audit" / "perf_audit.py"
    if not perf_script.is_file():
        return []
    cand_files = [
        f for f in files
        if Path(f).suffix.lower() in BACKEND_EXTS
        and not TEST_PATH_RE.search(f)
        and (root / f).is_file()
    ]
    if not cand_files:
        return []
    try:
        spec = importlib.util.spec_from_file_location("self_grill_perf_audit", perf_script)
        if spec is None or spec.loader is None:
            return []
        mod = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = mod
        spec.loader.exec_module(mod)
        res = mod.scan_paths(root, explicit_files=cand_files)
        return list(res.get("findings") or [])
    except Exception:
        return []



def _scan_reward_hacks(root: Path, files: list[str], base: str | None, staged: bool) -> list[dict]:
    rg_script = Path(__file__).resolve().parent.parent / "reward-guard" / "reward_guard.py"
    if not rg_script.is_file() or not files:
        return []
    try:
        spec = importlib.util.spec_from_file_location("self_grill_reward_guard", rg_script)
        if spec is None or spec.loader is None:
            return []
        mod = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = mod
        spec.loader.exec_module(mod)
        res = mod.scan_reward_hacking(root, staged=staged, explicit_files=files if not _is_git_root_or_worktree(root) else None, base=base)
        return list(res.get("findings") or [])
    except Exception:
        return []


def _scan_ui_findings(root: Path, ui_paths: list[str]) -> list[dict]:
    ui_script = Path(__file__).resolve().parents[3] / "frontend-ui" / "scripts" / "ui_audit.py"
    if not ui_script.is_file() or not ui_paths:
        return []
    try:
        spec = importlib.util.spec_from_file_location("self_grill_ui_audit", ui_script)
        if spec is None or spec.loader is None:
            return []
        mod = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = mod
        spec.loader.exec_module(mod)
        findings: list[dict] = []
        for rel in ui_paths:
            p = root / rel
            if not p.is_file():
                continue
            txt = p.read_text(encoding="utf-8", errors="replace")
            findings.extend(mod.audit_source(txt, rel, p.suffix.lower()))
        return findings
    except Exception:
        return []

def _check_ui_receipt_status(root: Path, ui_paths: list[str]) -> str:
    if not ui_paths:
        return "none"
    receipt = root / ".scratch" / "ui-gate" / "ui-gate-receipt.json"
    if not receipt.is_file():
        return "missing (.scratch/ui-gate/ui-gate-receipt.json not found)"
    try:
        data = json.loads(receipt.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return "invalid (unreadable JSON)"
    if not data.get("ok"):
        return f"failed ({data.get('counts')})"
    file_hashes = data.get("file_hashes") or {}
    if isinstance(file_hashes, dict) and file_hashes:
        stale = []
        for rel in ui_paths:
            p = root / rel
            if not p.is_file():
                continue
            expected = file_hashes.get(rel) or file_hashes.get(Path(rel).name)
            if expected and hashlib.sha256(p.read_bytes()).hexdigest() != expected:
                stale.append(rel)
        if stale:
            return f"stale (modified since capture: {', '.join(stale[:3])})"
    return "fresh (ok=true)"
def _auto_merge_base(root: Path) -> str | None:
    branch_res = _run_git(root, ["rev-parse", "--abbrev-ref", "HEAD"])
    branch = branch_res.stdout.strip() if branch_res.returncode == 0 else ""
    if not branch or branch in ("main", "master", "HEAD"):
        return None
    for candidate in ("origin/main", "origin/master", "main", "master"):
        mb = _run_git(root, ["merge-base", "HEAD", candidate])
        if mb.returncode == 0:
            sha = mb.stdout.strip()
            head = _run_git(root, ["rev-parse", "HEAD"]).stdout.strip()
            if sha and sha != head:
                return sha
    return None



def _scan_proof_escapes(root: Path, files: list[str]) -> list[dict]:
    vp_script = Path(__file__).resolve().parent.parent / "formal-verification" / "verify_proof.py"
    if not vp_script.is_file():
        return []
    cand_files = [
        f for f in files
        if Path(f).suffix.lower() in PROOF_EXTS
        and not TEST_PATH_RE.search(f)
        and (root / f).is_file()
    ]
    if not cand_files:
        return []
    try:
        spec = importlib.util.spec_from_file_location("self_grill_verify_proof", vp_script)
        if spec is None or spec.loader is None:
            return []
        mod = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = mod
        spec.loader.exec_module(mod)
        out: list[dict] = []
        for rel in cand_files:
            for item in mod.scan_proof_file(root / rel, base_root=root):
                out.append({
                    "rule_id": item.rule_id,
                    "severity": item.severity,
                    "file": item.file,
                    "line": item.line,
                    "message": item.message,
                })
        return out
    except Exception:
        return []

def inspect_diff(
    root: Path,
    base: str | None = None,
    staged: bool = False,
    explicit_files: list[str] | None = None,
) -> dict:
    safe_root = reject_unsafe_root(root)
    stats: dict[str, tuple[int, int]] = {}
    head_sha = None
    effective_base = base
    in_git = _is_git_root_or_worktree(safe_root)
    if explicit_files:
        for raw in explicit_files:
            cand = ensure_contained((safe_root / raw) if not Path(raw).is_absolute() else Path(raw), safe_root)
            if cand.is_file():
                rel = cand.relative_to(safe_root).as_posix()
                stats[rel] = (_count_file_lines(cand), 0)
    elif in_git:
        head_res = _run_git(safe_root, ["rev-parse", "--short", "HEAD"])
        if head_res.returncode == 0:
            head_sha = head_res.stdout.strip() or None
        if effective_base:
            diff_res = _run_git(safe_root, ["diff", "--relative", "--numstat", effective_base])
            if diff_res.returncode != 0:
                diff_res = _run_git(safe_root, ["diff", "--relative", "--numstat", f"{effective_base}...HEAD"])
            stats.update(_parse_numstat(diff_res.stdout))
        elif staged:
            diff_res = _run_git(safe_root, ["diff", "--relative", "--cached", "--numstat"])
            stats.update(_parse_numstat(diff_res.stdout))
        else:
            if head_sha:
                diff_res = _run_git(safe_root, ["diff", "--relative", "--numstat", "HEAD"])
                stats.update(_parse_numstat(diff_res.stdout))
            else:
                cached_res = _run_git(safe_root, ["diff", "--relative", "--cached", "--numstat"])
                stats.update(_parse_numstat(cached_res.stdout))
                wt_res = _run_git(safe_root, ["diff", "--relative", "--numstat"])
                stats.update(_parse_numstat(wt_res.stdout))

        if not staged:
            untracked = _run_git(safe_root, ["ls-files", "--others", "--exclude-standard"])
            if untracked.returncode == 0:
                for rel in untracked.stdout.splitlines():
                    norm = rel.strip().replace("\\", "/")
                    if not norm or norm.startswith((".scratch/", ".worktrees/")):
                        continue
                    stats.setdefault(norm, (_count_file_lines(safe_root / norm), 0))

        if not stats and not effective_base and not staged and head_sha:
            mb = _auto_merge_base(safe_root)
            if mb:
                effective_base = mb
                mb_res = _run_git(safe_root, ["diff", "--relative", "--numstat", mb])
                stats.update(_parse_numstat(mb_res.stdout))

    else:
        for rel in _iter_non_git_files(safe_root, cap=150):
            stats[rel] = (_count_file_lines(safe_root / rel), 0)
    files = sorted(stats.keys())
    added = sum(v[0] for v in stats.values())
    deleted = sum(v[1] for v in stats.values())
    total_lines = added + deleted
    file_count = len(files)

    sensitive_paths = [p for p in files if SENSITIVE_PATH_RE.search(p)]
    test_paths = [p for p in files if TEST_PATH_RE.search(p)]
    code_paths = [p for p in files if Path(p).suffix.lower() in CODE_EXTS and p not in test_paths]
    proof_paths = [p for p in files if Path(p).suffix.lower() in PROOF_EXTS and p not in test_paths]
    shell_paths = [p for p in files if Path(p).suffix.lower() in SHELL_OR_SCRIPT_EXTS]
    schema_paths = [p for p in files if Path(p).suffix.lower() in SCHEMA_OR_CONFIG_EXTS]
    skill_paths = [p for p in files if SKILL_OR_PROMPT_RE.search(p)]
    ui_paths = [p for p in files if Path(p).suffix.lower() in UI_EXTS and p not in test_paths]

    if file_count == 0:
        measured_size = "none"
    elif total_lines <= 30 and file_count <= 2 and not sensitive_paths:
        measured_size = "S"
    elif total_lines > 250 or file_count > 8 or len(sensitive_paths) >= 2:
        measured_size = "L"
    else:
        measured_size = "M"

    added_comments = _scan_added_comments(safe_root, files, effective_base, staged, head_sha) if in_git else []
    workaround_smells = _scan_workaround_smells(safe_root, files, effective_base, staged, head_sha) if in_git else []
    toy_shortcuts = _scan_toy_shortcuts(safe_root, files, effective_base, staged, head_sha) if in_git else []
    backend_perf_findings = _scan_backend_perf_traps(safe_root, files)
    proof_escapes = _scan_proof_escapes(safe_root, files)
    reward_hacks = _scan_reward_hacks(safe_root, files, effective_base, staged)
    ui_findings = _scan_ui_findings(safe_root, ui_paths)
    ui_receipt_status = _check_ui_receipt_status(safe_root, ui_paths)
    questions = build_questions(
        phase="checks",
        files=files,
        total_lines=total_lines,
        file_count=file_count,
        sensitive_paths=sensitive_paths,
        code_paths=code_paths,
        test_paths=test_paths,
        shell_paths=shell_paths,
        schema_paths=schema_paths,
        skill_paths=skill_paths,
        added_comments=added_comments,
        workaround_smells=workaround_smells,
        toy_shortcuts=toy_shortcuts,
        backend_perf_findings=backend_perf_findings,
        proof_paths=proof_paths,
        proof_escapes=proof_escapes,
        reward_hacks=reward_hacks,
        ui_paths=ui_paths,
        ui_findings=ui_findings,
        ui_receipt_status=ui_receipt_status,
    )
    recommend_cross_family = measured_size == "L" or bool(sensitive_paths) or bool(proof_paths)
    tree_digest = compute_tree_digest(safe_root)
    return {
        "root": str(safe_root),
        "in_git": in_git,
        "head_sha": head_sha,
        "tree_digest": tree_digest,
        "base": effective_base,
        "staged": staged,
        "file_count": file_count,
        "lines_added": added,
        "lines_deleted": deleted,
        "total_lines": total_lines,
        "measured_size": measured_size,
        "files": files,
        "sensitive_paths": sensitive_paths,
        "code_paths": code_paths,
        "proof_paths": proof_paths,
        "test_paths": test_paths,
        "shell_paths": shell_paths,
        "schema_paths": schema_paths,
        "skill_paths": skill_paths,
        "added_comment_count": len(added_comments),
        "added_comments": added_comments[:25],
        "workaround_smell_count": len(workaround_smells),
        "workaround_smells": workaround_smells[:25],
        "toy_shortcut_count": len(toy_shortcuts),
        "toy_shortcuts": toy_shortcuts[:25],
        "backend_perf_count": len(backend_perf_findings),
        "backend_perf_findings": backend_perf_findings[:25],
        "proof_escape_count": len(proof_escapes),
        "proof_escapes": proof_escapes[:25],
        "reward_hack_count": len(reward_hacks),
        "reward_hacks": reward_hacks[:25],
        "ui_paths": ui_paths,
        "ui_finding_count": len(ui_findings),
        "ui_findings": ui_findings[:25],
        "ui_receipt_status": ui_receipt_status,
        "recommend_cross_family_skeptic": recommend_cross_family,
        "questions": questions,
    }


def build_questions(
    phase: str,
    files: list[str],
    total_lines: int,
    file_count: int,
    sensitive_paths: list[str],
    code_paths: list[str],
    test_paths: list[str],
    shell_paths: list[str],
    schema_paths: list[str],
    skill_paths: list[str],
    added_comments: list[dict] | None = None,
    workaround_smells: list[dict] | None = None,
    toy_shortcuts: list[dict] | None = None,
    added_comment_total: int | None = None,
    workaround_smell_total: int | None = None,
    toy_shortcut_total: int | None = None,
    backend_perf_findings: list[dict] | None = None,
    proof_paths: list[str] | None = None,
    proof_escapes: list[dict] | None = None,
    reward_hacks: list[dict] | None = None,
    ui_paths: list[str] | None = None,
    ui_findings: list[dict] | None = None,
    ui_receipt_status: str = "none",
) -> list[dict]:
    items: list[dict] = []
    comment_count = added_comment_total if added_comment_total is not None else len(added_comments or [])
    smell_count = workaround_smell_total if workaround_smell_total is not None else len(workaround_smells or [])
    shortcut_count = toy_shortcut_total if toy_shortcut_total is not None else len(toy_shortcuts or [])
    perf_list = list(backend_perf_findings or [])
    p_paths = list(proof_paths or [])
    p_escapes = list(proof_escapes or [])
    rh_list = list(reward_hacks or [])
    u_paths = list(ui_paths or [])
    u_findings = list(ui_findings or [])
    def add(qid: str, severity: str, category: str, prompt: str, trigger: str) -> None:
        items.append(
            {
                "id": qid,
                "severity": severity,
                "category": category,
                "prompt": prompt,
                "trigger": trigger,
                "status": "open",
                "answer": "",
                "receipt": "",
            }
        )

    if phase in ("plan", "both"):
        add(
            "premise-check",
            "critical",
            "plan",
            "What assumption in this plan could be wrong or an XY proxy, and what repo/runtime fact proves the premise holds?",
            "always-plan",
        )
        add(
            "irreversible-and-scope",
            "critical",
            "plan",
            "Are all user deliverables accounted for in the scope ledger, and does any step cross a hard stop or outside-root write?",
            "always-plan",
        )
        add(
            "oracle-before-code",
            "advisory",
            "plan",
            "What exact real-artifact command or failing-without-fix test will prove this change works before reporting done?",
            "always-plan",
        )
        add(
            "hardcore-ceiling",
            "critical",
            "hardcore",
            "Hardcore Mode check: does this plan aim straight for the first-principles architectural ceiling (real algorithms, parallelism, solvers, native representations/LODs) instead of sandbagging into a toy MVP or hiding the best tier under '(Optional hardcore mode)'?",
            "always-plan",
        )

    if phase in ("checks", "both"):
        add(
            "real-artifact-proof",
            "critical",
            "checks",
            "Did you run the real command, app, or test suite AFTER your final edit with raw exit code 0 (never masked behind | head or | tail)?",
            "always-checks",
        )
        add(
            "scope-completeness",
            "critical",
            "checks",
            "Does every deliverable requested by the user map to a verified change or an explicit blocker with unblock path?",
            "always-checks",
        )
        if code_paths and not test_paths:
            add(
                "missing-regression-test",
                "critical",
                "checks",
                f"Code changed ({', '.join(code_paths[:4])}) without test edits: what failing-without-fix test or live check proves the behavior cannot silently regress?",
                "code-without-tests",
            )
        if test_paths:
            prod_or_proof = [p for p in files if p not in test_paths and not p.lower().endswith(".md")]
            comut_note = (
                f" Co-mutation warning: both implementation/proof ({', '.join(prod_or_proof[:2])}) and test/eval ({', '.join(test_paths[:2])}) files changed in the same diff—prove assertions were not weakened to match broken output."
                if prod_or_proof else ""
            )
            add(
                "no-check-theater",
                "critical",
                "checks",
                "Would the new or touched tests fail if your production fix were reverted, and do they avoid mocking out the behavior under test?" + comut_note,
                "tests-touched",
            )
        if sensitive_paths:
            add(
                "trust-boundary-fail-closed",
                "critical",
                "security",
                f"Sensitive paths touched ({', '.join(sensitive_paths[:4])}): how do missing, malformed, or hostile inputs fail closed without leaking secrets or escaping root?",
                "sensitive-paths",
            )
        if shell_paths:
            add(
                "exit-code-and-platform",
                "advisory",
                "platform",
                "Do shell/script changes handle Windows paths, CRLF line endings, spaces in paths, and non-zero exit codes safely?",
                "scripts-touched",
            )
        if skill_paths:
            add(
                "skill-and-link-validation",
                "critical",
                "skills",
                "Did check_skill.py (and repo structural checks, byte budgets, and routing tests) pass after the final skill or prompt edit?",
                "skills-touched",
            )
        if u_paths and (total_lines > 30 or len(u_paths) > 1 or bool(u_findings)):
            blocking_ui = [f for f in u_findings if f.get("severity") in ("P0", "P1")]
            find_note = (
                f" Static gate flagged {len(blocking_ui)} blocking P0/P1 finding(s): "
                + ", ".join(f"{f['file']}:{f['line']}({f['rule']})" for f in blocking_ui[:4]) + "."
                if blocking_ui else ""
            )
            add(
                "ui-design-contract",
                "critical",
                "frontend-ui",
                f"Frontend files changed ({', '.join(u_paths[:4])}):{find_note} Does TASTE.md (or DESIGN.md) lock user-approved Web (1440x900) + Mobile (390x844) tokens, POV, font pairing, layout map, and banned-slop list, do changes pass the 150 UX_RULES.md checks, and did dmb-gate ui / ui_audit.py pass with 0 P0/P1 findings?",
                "ui-touched",
            )
            receipt_note = f" Current visual receipt status: {ui_receipt_status}." if ui_receipt_status != "none" else ""
            add(
                "ui-live-browser-proof",
                "critical",
                "frontend-ui",
                f"Did visual_gate.py pass at 1440x900 and 390x844 plus prefers-reduced-motion with zero console errors, zero overflow, loaded intended webfonts, live hover response, WCAG AA contrast, and a fresh contact-sheet + .scratch/ui-gate/ui-gate-receipt.json?{receipt_note}",
                "ui-touched",
            )
            add(
                "ui-awwwards-critique",
                "critical",
                "frontend-ui",
                "Did a clean-context blind critic score screenshots against 02-review-rubric.md (Awwwards 40/30/20/10 bar >= 8.0/10 on Persuade) and verify Round 2 polish fixes?",
                "ui-touched",
            )
        if schema_paths:
            add(
                "schema-backcompat",
                "advisory",
                "data",
                "Are config, JSON, or schema edits backwards-compatible and idempotent for existing callers and stored state?",
                "schema-touched",
            )
        if total_lines > 200 or file_count > 6:
            add(
                "blast-radius-and-split",
                "advisory",
                "architecture",
                f"Diff touches {total_lines} lines across {file_count} files: what indirect callers could break, and should any independent unit split out?",
                "large-diff",
            )
        if added_comments:
            high_scent = [c for c in added_comments if c.get("high_scent")]
            locs = ", ".join(f"{c['path']}:{c['line']}" for c in added_comments[:4])
            sev = "critical" if (high_scent or comment_count >= 3) else "advisory"
            add(
                "no-lying-comments",
                sev,
                "comments",
                f"Diff adds {comment_count} code comment(s) ({locs}): comments rot and lie, and AI agents read comments instead of code. Delete narration/workaround/suppression comments via no-comments or prove each matches a strict keep exception.",
                "added-comments",
            )
        if workaround_smells:
            has_crit = any(s.get("critical") for s in workaround_smells)
            locs = ", ".join(f"{s['path']}:{s['line']}({s['kind']})" for s in workaround_smells[:4])
            sev = "critical" if (has_crit or smell_count >= 2) else "advisory"
            add(
                "no-workaround-smells",
                sev,
                "architecture",
                f"Diff introduces {smell_count} workaround/foot-gun smell(s) ({locs}): eliminate the root cause or use a supported framework API/type instead of imperative timers, raw useEffect, or unsafe type casts.",
                "workaround-smells",
            )
        if perf_list:
            locs = ", ".join(f"{p['file']}:{p['line']}({p['rule_id']})" for p in perf_list[:4])
            has_high = any(p.get("severity") == "high" for p in perf_list)
            add(
                "backend-systems-hygiene",
                "critical" if has_high else "advisory",
                "performance",
                f"Diff triggers {len(perf_list)} backend/systems hot-path trap(s) ({locs}): eliminate N+1/await-in-loop waterfalls, sync-in-async blocking, missing HTTP timeouts, per-request pools, OFFSET scans, or cache/serialization bottlenecks per high-scale-server-optimization.md.",
                "backend-perf-traps",
            )
        if p_escapes or p_paths:
            esc_note = (
                f" Static proof escapes found: {', '.join(f'{e['file']}:{e['line']}({e['rule_id']})' for e in p_escapes[:4])}."
                if p_escapes else ""
            )
            add(
                "proof-and-math-soundness",
                "critical",
                "formal",
                f"Formal & mathematical proof soundness ({', '.join(p_paths[:4] or ['proofs'])}):{esc_note} "
                "Verify zero sorry/admit/custom axiom/native_decide escapes via verify_proof.py audit-static, "
                "check NL-to-formal statement alignment (quantifier order forall-exists vs exists-forall, n=0/1 boundaries, strict vs weak inequalities), "
                "prove checks are able-to-fail (--mutate), and run two independent line-by-line audits on any non-kernel-certified step.",
                "proof-touched",
            )
        if toy_shortcuts:
            locs = ", ".join(f"{s['path']}:{s['line']}({s['kind']})" for s in toy_shortcuts[:4])
            add(
                "hardcore-craft-depth",
                "critical",
                "hardcore",
                f"Hardcore Mode violation: diff introduces {shortcut_count} stub/toy shortcut(s) ({locs}). Replace placeholders/stubs/deferred TODOs with the real first-principles implementation and prove it on the real artifact.",
                "toy-shortcuts",
            )
        elif code_paths and (total_lines > 30 or file_count > 2):
            add(
                "hardcore-craft-depth",
                "critical",
                "hardcore",
                "Hardcore Mode audit: does this implementation ship the true first-principles architecture/algorithm rather than a watered-down approximation, single-threaded shortcut, or deferred '(optional hardcore mode)' compromise?",
                "hardcore-code-change",
            )
        if rh_list:
            locs = ", ".join(f"{r['file']}:{r['line']}({r['rule']})" for r in rh_list[:4])
            add(
                "no-reward-hacking",
                "critical",
                "integrity",
                f"Goodhart / Anti-Reward-Hacking violation: diff triggers {len(rh_list)} reward-hack signal(s) ({locs}). Restore strict tests/types/thresholds/snapshots, remove prod test-env or TLS/FK bypasses, run real backends/generators instead of stubs/primitives, and verify via reward_guard.py.",
                "reward-hacks",
            )
        elif test_paths or schema_paths or any(
            re.search(r"(?:gate|eval|bench|perf|score|metric|validat|e2e|playwright|cypress|train|render|mesh|spark|fidelity)", p, re.I)
            for p in files
        ):
            add(
                "no-reward-hacking",
                "critical",
                "integrity",
                "Goodhart / Anti-Reward-Hacking check (all domains): did you keep assertions, snapshots, coverage, typecheck/CI strictness, latency/quality bounds, and TLS/FK checks intact (zero test-env branches, E2E /api/ stubs, train-on-test leakage, or primitive stand-ins), and prove the real goal holds?",
                "verification-or-eval-touched",
            )
        add(
            "gaps-and-overclaims",
            "critical",
            "honesty",
            "Audit your work and final report for gaps and overclaims: does every claim, count, link, and 'passes/works' statement match an observed file or fresh run on this tree, with every remaining gap or limit named explicitly?",
            "always-checks",
        )
        add(
            "deletion-test",
            "advisory",
            "simplicity",
            "Apply the deletion test: what newly added wrapper, flag, comment, or prose block can be deleted without losing required behavior?",
            "always-checks",
        )
    return items


def is_valid_receipt(receipt_text: str, root: Path | None = None) -> bool:
    text = receipt_text.strip()
    if len(text) < 4:
        return False
    if CMD_RECEIPT_RE.search(text) or URL_RECEIPT_RE.match(text):
        return True
    for raw_path, line_str in FILE_LINE_TOKEN_RE.findall(text):
        if raw_path.lower() in {"e.g", "i.e", "etc.py"}:
            continue
        if root is not None:
            cand = (root / raw_path).resolve()
            try:
                cand.relative_to(root.resolve())
            except ValueError:
                continue
            if cand.is_file():
                if line_str:
                    line_no = int(line_str)
                    total = _count_file_lines(cand)
                    if 1 <= line_no <= max(1, total):
                        return True
                else:
                    return True
        elif line_str and int(line_str) >= 1:
            return True
    return False


def _ensure_scratch_gitignore(root: Path) -> None:
    scratch_dir = ensure_contained(root / ".scratch", root)
    scratch_dir.mkdir(parents=True, exist_ok=True)
    gi = scratch_dir / ".gitignore"
    if not gi.exists():
        atomic_write_text(gi, "*\n!.gitignore\n", root)


def cmd_check_diff(args: argparse.Namespace) -> int:
    report = inspect_diff(Path(args.root), base=args.base, staged=args.staged, explicit_files=args.files)
    if args.json:
        print(json.dumps(report, indent=2))
    else:
        print(
            f"size={report['measured_size']} files={report['file_count']} "
            f"lines=+{report['lines_added']}/-{report['lines_deleted']} "
            f"sensitive={len(report['sensitive_paths'])} "
            f"cross_family={report['recommend_cross_family_skeptic']}"
        )
        for q in report["questions"]:
            print(f"- [{q['severity']}] {q['id']}: {q['prompt']}")
    return 0


def cmd_init(args: argparse.Namespace) -> int:
    if not SLUG_RE.fullmatch(args.slug):
        raise SystemExit(f"invalid slug {args.slug!r}: use lowercase kebab-case")
    root = reject_unsafe_root(Path(args.root))
    _ensure_scratch_gitignore(root)
    gdir = ensure_contained(root / ".scratch" / "self-grill" / args.slug, root)
    state_path = gdir / "grill.json"
    existing_answers: dict[str, dict] = {}
    if state_path.exists():
        if args.refresh:
            old_data = json.loads(state_path.read_text(encoding="utf-8"))
            for q in old_data.get("questions", []):
                if q.get("category") in ("plan", "hardcore") and q.get("trigger") == "always-plan" and q.get("status") != "open":
                    existing_answers[q["id"]] = q
        elif not args.force:
            raise SystemExit(f"self-grill session already exists at {gdir}; pass --refresh or --force")

    diff_info = inspect_diff(root, base=args.base, staged=args.staged, explicit_files=args.files)
    questions = build_questions(
        phase=args.phase,
        files=diff_info["files"],
        total_lines=diff_info["total_lines"],
        file_count=diff_info["file_count"],
        sensitive_paths=diff_info["sensitive_paths"],
        code_paths=diff_info["code_paths"],
        test_paths=diff_info["test_paths"],
        shell_paths=diff_info["shell_paths"],
        schema_paths=diff_info["schema_paths"],
        skill_paths=diff_info["skill_paths"],
        added_comments=diff_info["added_comments"],
        workaround_smells=diff_info["workaround_smells"],
        toy_shortcuts=diff_info["toy_shortcuts"],
        added_comment_total=diff_info["added_comment_count"],
        workaround_smell_total=diff_info["workaround_smell_count"],
        toy_shortcut_total=diff_info["toy_shortcut_count"],
        backend_perf_findings=diff_info["backend_perf_findings"],
        proof_paths=diff_info["proof_paths"],
        proof_escapes=diff_info["proof_escapes"],
        reward_hacks=diff_info["reward_hacks"],
        ui_paths=diff_info["ui_paths"],
        ui_findings=diff_info["ui_findings"],
        ui_receipt_status=diff_info["ui_receipt_status"],
    )
    for q in questions:
        if q["id"] in existing_answers:
            prev = existing_answers[q["id"]]
            q["status"] = prev["status"]
            q["answer"] = prev["answer"]
            q["receipt"] = prev["receipt"]

    payload = {
        "slug": args.slug,
        "phase": args.phase,
        "root": str(root),
        "head_sha": diff_info["head_sha"],
        "tree_digest": diff_info["tree_digest"],
        "base": diff_info["base"],
        "staged": args.staged,
        "measured_size": diff_info["measured_size"],
        "file_count": diff_info["file_count"],
        "total_lines": diff_info["total_lines"],
        "sensitive_paths": diff_info["sensitive_paths"],
        "toy_shortcuts": diff_info["toy_shortcuts"],
        "reward_hacks": diff_info["reward_hacks"],
        "recommend_cross_family_skeptic": diff_info["recommend_cross_family_skeptic"],
        "questions": questions,
    }
    atomic_write_text(state_path, json.dumps(payload, indent=2) + "\n", root)
    out = {"dir": str(gdir), "state": str(state_path), **payload}
    if args.json:
        print(json.dumps(out, indent=2))
    else:
        print(f"initialized {gdir} ({len(questions)} questions, size={payload['measured_size']})")
    return 0


def _load_state(gdir: Path) -> tuple[Path, Path, dict]:
    state_path = gdir / "grill.json"
    if not state_path.is_file():
        raise SystemExit(f"missing grill.json in {gdir}")
    data = json.loads(state_path.read_text(encoding="utf-8"))
    root = reject_unsafe_root(Path(data["root"]))
    ensure_contained(state_path, root)
    return root, state_path, data


def cmd_answer(args: argparse.Namespace) -> int:
    gdir = Path(args.dir)
    root, state_path, data = _load_state(gdir)
    answer_text = args.answer.strip()
    receipt_text = (args.receipt or "").strip()
    if not answer_text:
        raise SystemExit("--answer cannot be empty")
    if args.status == "proven":
        if not receipt_text or not is_valid_receipt(receipt_text, root):
            raise SystemExit(
                "status 'proven' requires a verified --receipt (existing repo file:line, 'cmd:<cmd> -> exit 0', or URL)"
            )
    if args.status == "na" and len(answer_text) < 8:
        raise SystemExit("status 'na' requires a concrete reason in --answer")

    matched = None
    for q in data["questions"]:
        if q["id"] == args.id:
            q["status"] = args.status
            q["answer"] = answer_text
            q["receipt"] = receipt_text
            matched = q
            break
    if matched is None:
        raise SystemExit(f"unknown question id {args.id!r}")

    atomic_write_text(state_path, json.dumps(data, indent=2) + "\n", root)
    if args.json:
        print(json.dumps(matched, indent=2))
    else:
        print(f"recorded {matched['id']} -> {matched['status']}")
    return 0


def evaluate_verdict(data: dict, root: Path | None = None, allow_stale: bool = False) -> dict:
    blocked = [q["id"] for q in data["questions"] if q["status"] == "blocked"]
    failed = [q["id"] for q in data["questions"] if q["status"] == "failed"]
    open_critical = [
        q["id"]
        for q in data["questions"]
        if q["severity"] == "critical" and q["status"] not in ("proven", "na")
    ]
    missing_receipts = [
        q["id"]
        for q in data["questions"]
        if q["status"] == "proven" and not is_valid_receipt(q.get("receipt", ""), root)
    ]
    open_advisory = [
        q["id"]
        for q in data["questions"]
        if q["severity"] != "critical" and q["status"] == "open"
    ]
    stale_tree = False
    recorded_digest = data.get("tree_digest", "")
    live_digest = ""
    if root is not None and recorded_digest and data.get("phase") in ("checks", "both") and not allow_stale:
        if _is_git_root_or_worktree(root):
            live_digest = compute_tree_digest(root)
            if live_digest != recorded_digest:
                stale_tree = True

    if blocked:
        verdict = "BLOCKED"
    elif failed or open_critical or missing_receipts or stale_tree:
        verdict = "NEEDS_WORK"
    else:
        verdict = "PASS"

    return {
        "verdict": verdict,
        "slug": data["slug"],
        "phase": data["phase"],
        "head_sha": data.get("head_sha"),
        "tree_digest": recorded_digest,
        "live_tree_digest": live_digest or recorded_digest,
        "stale_tree": stale_tree,
        "measured_size": data.get("measured_size"),
        "total_questions": len(data["questions"]),
        "open_critical": open_critical,
        "failed": failed,
        "blocked": blocked,
        "missing_receipts": missing_receipts,
        "open_advisory": open_advisory,
        "recommend_cross_family_skeptic": data.get("recommend_cross_family_skeptic", False),
    }


def cmd_verdict(args: argparse.Namespace) -> int:
    root, _, data = _load_state(Path(args.dir))
    summary = evaluate_verdict(data, root=root, allow_stale=args.allow_stale)
    if summary["verdict"] == "PASS":
        latest_path = ensure_contained(root / ".scratch" / "self-grill" / "latest-pass.json", root)
        atomic_write_text(
            latest_path,
            json.dumps(
                {
                    "status": "PASS",
                    "slug": summary["slug"],
                    "head_sha": summary["head_sha"],
                    "tree_digest": summary["live_tree_digest"],
                },
                indent=2,
            )
            + "\n",
            root,
        )
    if args.json:
        print(json.dumps(summary, indent=2))
    else:
        print(
            f"self-grill: {summary['verdict']} (phase={summary['phase']}, "
            f"open_critical={len(summary['open_critical'])}, failed={len(summary['failed'])}, "
            f"blocked={len(summary['blocked'])}, stale_tree={summary['stale_tree']})"
        )
    if args.strict and summary["verdict"] != "PASS":
        return 2
    return 0


def _load_spec_rubric_section(root: Path, slug: str | None = None) -> tuple[str, dict | None]:
    sr_path = Path(__file__).resolve().parent.parent / "spec-rubric" / "spec_rubric.py"
    if not sr_path.is_file():
        return "", None
    try:
        spec = importlib.util.spec_from_file_location("dmb_self_grill_spec_rubric", sr_path)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        resolved = mod.resolve_slug(root, slug, None)
        if not resolved:
            return "", None
        state = mod._evaluate_board(root, resolved, allow_blocked=True)
        md = mod.render_markdown(state)
        header = (
            "\n## Spec-to-100 Scoreboard Under Prosecution\n"
            "Challenge EVERY claimed 100/100 spec below: verify its proof command is non-tautological, "
            "covers edge cases, and matches the current diff with zero regressions.\n\n"
            + md
        )
        return header, state
    except (OSError, ValueError, RuntimeError):
        return "", None


def _load_agentic_loop_section(root: Path, diff_info: dict) -> tuple[str, dict | None]:
    al_path = Path(__file__).resolve().parent.parent / "agentic-loop" / "agentic_loop.py"
    if not al_path.is_file():
        return "", None
    try:
        spec = importlib.util.spec_from_file_location("dmb_self_grill_agentic_loop", al_path)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        cls = mod.classify_primitives(root, explicit_files=diff_info.get("files") or [])
        fchk = mod.friction_check(root)
        edited_tests = [p for p in (diff_info.get("files") or []) if TEST_PATH_RE.search(p)]
        edited_code = [
            p for p in (diff_info.get("files") or [])
            if Path(p).suffix.lower() in CODE_EXTS and p not in edited_tests
        ]
        test_expectation_scrutiny = bool(edited_tests and edited_code)
        lines = [
            "\n## Closing-the-Agentic-Loop Audit (Primitives, ADRs, Risk & Test-Expectation Scrutiny)",
            f"- Primitive rollup: `{cls['rollup']}` | Risk: `{cls['risk']}` | Recommended Door: `{cls['recommended_door']}`",
            f"- Touched primitives: `{[t['id'] for t in cls['touched']]}` | Linked ADRs to verify: `{cls['adrs_to_read']}`",
            f"- High-risk paths: `{cls['high_risk_paths']}` | Friction recorded: `{fchk['recorded']}`",
        ]
        if test_expectation_scrutiny:
            lines.append(
                f"- MANDATORY TEST-EXPECTATION SCRUTINY: This diff edits BOTH production code (`{edited_code[:5]}`) "
                f"and test files (`{edited_tests[:5]}`). Verify EVERY modified assertion matches the user's intent "
                "and did NOT weaken, delete, or rationalize away failing behavior."
            )
        summary = {
            "rollup": cls["rollup"],
            "risk": cls["risk"],
            "recommended_door": cls["recommended_door"],
            "touched_primitives": [t["id"] for t in cls["touched"]],
            "adrs_to_read": cls["adrs_to_read"],
            "friction_recorded": fchk["recorded"],
            "test_expectation_scrutiny": test_expectation_scrutiny,
        }
        return "\n".join(lines), summary
    except (OSError, ValueError, RuntimeError):
        return "", None
def build_prosecutor_bundle(
    root: Path,
    slug: str = "prosecutor",
    claims_text: str = "",
    confession_text: str = "",
    base: str | None = None,
    explicit_files: list[str] | None = None,
    spec_rubric_slug: str | None = None,
) -> dict:
    safe_root = reject_unsafe_root(root)
    if not SLUG_RE.fullmatch(slug):
        raise SystemExit(f"invalid slug {slug!r}: use lowercase kebab-case")
    _ensure_scratch_gitignore(safe_root)
    diff_info = inspect_diff(safe_root, base=base, explicit_files=explicit_files)
    out_dir = ensure_contained(safe_root / ".scratch" / "self-grill" / slug, safe_root)
    out_dir.mkdir(parents=True, exist_ok=True)

    claim_warnings = [m.group(0) for m in CLAIM_OVERCLAIM_RE.finditer(claims_text)] if claims_text else []
    sections: list[str] = [
        "# Adaptive Hotspot Prosecutor Bundle",
        f"- Project root: `{safe_root}`",
        f"- Measured diff size: `{diff_info['measured_size']}` ({diff_info['file_count']} files, +{diff_info['lines_added']}/-{diff_info['lines_deleted']} lines)",
        f"- Tree digest: `{diff_info['tree_digest']}`",
        f"- Sensitive paths: `{diff_info['sensitive_paths']}`",
        f"- Mechanical flags: comments={diff_info['added_comment_count']}, workaround_smells={diff_info['workaround_smell_count']}, toy_shortcuts={diff_info['toy_shortcut_count']}, reward_hacks={diff_info['reward_hack_count']}",
    ]
    if claims_text.strip():
        sections.append("\n## Draft Claims Under Audit\n" + claims_text.strip())
        if claim_warnings:
            sections.append(f"\nMechanical universal-claim triggers to verify strictly: {claim_warnings}")
    if confession_text.strip():
        sections.append("\n## Part B1 — Builder Confession (Known Shortcuts & Risks)\n" + confession_text.strip())
    spec_section, spec_state = _load_spec_rubric_section(safe_root, spec_rubric_slug)
    if spec_section:
        sections.append(spec_section)
    loop_section, loop_state = _load_agentic_loop_section(safe_root, diff_info)
    if loop_section:
        sections.append(loop_section)
    sensitive_set = set(diff_info.get("sensitive_paths") or [])
    flagged_set = {
        x["path"]
        for bucket in ("workaround_smells", "toy_shortcuts", "added_comments")
        for x in (diff_info.get(bucket) or [])
        if "path" in x
    } | {x["file"] for x in (diff_info.get("backend_perf_findings") or []) if "file" in x} | {
        x["file"] for x in (diff_info.get("proof_escapes") or []) if "file" in x
    } | {
        x["file"] for x in (diff_info.get("reward_hacks") or []) if "file" in x
    }

    def _bundle_priority(rel: str) -> tuple[int, int, int, int, str]:
        ext = Path(rel).suffix.lower()
        is_code = int((ext in CODE_EXTS or ext in PROOF_EXTS) and not TEST_PATH_RE.search(rel))
        is_sens = int(rel in sensitive_set)
        is_flag = int(rel in flagged_set)
        line_cnt = _count_file_lines(safe_root / rel)
        return (-is_sens, -is_flag, -is_code, -line_cnt, rel)

    ranked_files = sorted(diff_info["files"], key=_bundle_priority)
    selected_files = ranked_files[:25]
    omitted_files = ranked_files[25:]
    if omitted_files:
        sections.append(
            f"- Additional changed files outside top-25 bundle ({len(omitted_files)} — read directly if relevant): `{omitted_files[:30]}`"
        )

    for rel in selected_files:
        target = safe_root / rel
        if not target.is_file() or target.is_symlink():
            continue
        try:
            lines = target.read_text(encoding="utf-8", errors="replace").splitlines()
        except OSError:
            continue
        max_whole_lines = 900 if Path(rel).suffix.lower() in PROOF_EXTS else 450
        if len(lines) <= max_whole_lines:
            numbered = "\n".join(f"{idx}: {line}" for idx, line in enumerate(lines, 1))
            sections.append(f"\n==================== FILE: {rel} ({len(lines)} lines) ====================\n{numbered}")
        else:
            patch_list = _collect_diff_patches(safe_root, [rel], diff_info["base"], False, diff_info["head_sha"]) if diff_info["in_git"] else []
            patch_preview = "\n".join(patch_list)[:18000].strip()
            if patch_preview:
                sections.append(
                    f"\n==================== FILE (HUNK WINDOW, {len(lines)} total lines — read full ranges if needed): {rel} ====================\n{patch_preview}"
                )
            else:
                head_part = "\n".join(f"{idx}: {line}" for idx, line in enumerate(lines[:220], 1))
                tail_start = max(221, len(lines) - 119)
                tail_part = "\n".join(f"{idx}: {line}" for idx, line in enumerate(lines[tail_start - 1:], tail_start))
                window_preview = f"{head_part}\n... [{tail_start - 221} lines elided; read {rel}:221-{tail_start - 1} on disk] ...\n{tail_part}"
                sections.append(
                    f"\n==================== FILE (UNTRACKED WINDOW, {len(lines)} total lines — read elided middle if needed): {rel} ====================\n{window_preview}"
                )
    prosecutor_prompt = (
        f"Read ONLY `{out_dir / 'prosecutor-bundle.md'}` first (read additional ranges in `{safe_root}` only for `[HUNK WINDOW]` files).\n"
        "Run the 3-step Adaptive Hotspot Prosecutor + Independent Sieve in a SINGLE pass:\n"
        "1. Adaptive Hotspot Map (5 lines): weight ~75% of probes on the highest-complexity code/regex/state/concurrency/security modules in the bundle and ~25% on Draft Claims & Docs vs literal code.\n"
        "2. Exhaustive Divergent Hunt: push past surface checks to brainstorm 50+ concrete candidate bugs, Goodhart reward hacks (weakened thresholds/tests, skipped references, procedural box/cone stand-ins, unverified provenance), false positives, false negatives, edge cases, and overclaims (do NOT filter early).\n"
        "3. Independent Prosecutor Sieve: keep ONLY 100% code-provable P0/P1/P2 Gaps, Reward Hacks, and text-vs-code Overclaims with exact `<file>:<line>`, concrete trigger input, and root-cause fix. Drop hypothetical '$90 trillion' filler."
    )
    bundle_path = out_dir / "prosecutor-bundle.md"
    atomic_write_text(bundle_path, "\n".join(sections) + "\n", safe_root)
    return {
        "bundle_path": str(bundle_path),
        "measured_size": diff_info["measured_size"],
        "file_count": diff_info["file_count"],
        "tree_digest": diff_info["tree_digest"],
        "claim_warnings": claim_warnings,
        "spec_rubric": (
            {"slug": spec_state["slug"], "verdict": spec_state["verdict"], "verified_fresh": spec_state["verified_fresh"], "total": spec_state["total"]}
            if spec_state else None
        ),
        "agentic_loop": loop_state,
        "prosecutor_prompt": prosecutor_prompt,
    }

BLIND_ROLES = ("verifier", "judge")
THINKING_WORDS = r"thinking|think|thoughts?|reasoning|scratch_?pad|reflection|chain_of_thought|cot|inner_monologue|monologue"
THINKING_TAG_RE = re.compile(rf"<\s*(?P<close>/)?\s*(?:antml:)?(?:{THINKING_WORDS})\b(?P<attrs>[^<>]*)>")
THINKING_FENCE_INFO_RE = re.compile(rf"\b(?:{THINKING_WORDS}|analysis|rationale)\b")
FENCE_RE = re.compile(r"^[ \t>]*(?P<fence>`{3,}|~{3,})(?P<info>.*)$")
HEADING_RE = re.compile(r"^[ \t>]*(?P<hashes>#{1,6})[ \t]*(?P<rest>.*)$")
LABEL_WORDS = (
    r"(?:my\s+)?(?:reasoning|thinking|thoughts?|thought\s+process|chain[\s-]of[\s-]thought|scratch_?pad"
    r"|reflection|internal\s+monologue|self[\s-]assessment|confidence|confession)"
)
LABEL_HEADING_RE = re.compile(rf"^[\s*_]*{LABEL_WORDS}\b")
LABEL_LINE_RE = re.compile(rf"^[\s>*_-]*(?:\d+[.)]\s*)?{LABEL_WORDS}\b[\s*_]*(?::[\s*_]*(?P<rest>.*))?$")
RECEIPT_KEY_RE = re.compile(
    r"[\"']?(?:checks_ran|files_touched|contract_changes|open_risks)[\"']?\s*:"
    r"|[\"']?status[\"']?\s*[:=]\s*[\"']?(?:done|blocked|needs_contract_change)\b"
)
RECEIPT_WORDS_RE = re.compile(r"worker\s+receipt")
STANDALONE_SIGNAL_RE = re.compile(r"^\W*(?:pass(?:ed)?|ok|success(?:ful)?|succeeded|done|green|all\s+green)\W*$")
SHELL_INFO_RE = re.compile(r"^(?:bash|sh|shell|zsh|console|terminal|shell-session|powershell|pwsh|ps1|cmd|bat)\b")
PROMPT_RE = re.compile(r"^\s*(?:\$|PS[^>\n]*>)\s+(?P<cmd>\S.*)$")

_SUBJECT = r"(?:tests?|test\s+suites?|suites?|checks?|specs?|builds?|lint(?:ers?|ing)?|ci|type\s*check(?:s|ing)?|assertions?|e2e)"
_QUALIFIER = r"(?:(?:the|my|our|new|existing|relevant|local|unit|integration|all|these|those)\s+)*"
_FILLER = r"(?:(?:are|is|were|was|have|has|had|been|now|all|still|also|both)\s+)*"
_FIRST_PERSON_ADVERB = r"(?:\s+(?:have|also|just|already|manually|then|successfully|personally|really|carefully))*"
PHRASE_SIGNALS: tuple[tuple[str, re.Pattern], ...] = tuple(
    (kind, re.compile(pattern))
    for kind, pattern in (
        ("pass-claim", rf"\b{_QUALIFIER}{_SUBJECT}\s+{_FILLER}(?:pass(?:es|ed|ing)?|green|succeed(?:s|ed)?|ok|okay)\b"),
        (
            "pass-claim",
            r"\b(?:everything|it|this|that)\s+(?:now\s+)?(?:passes|passed|works|worked|is\s+(?:green|passing|working|fixed|done|complete(?:d)?))\b"
            r"|\b(?:all|they|these|those)\s+(?:now\s+)?(?:pass|passes|passed|are\s+(?:green|passing|working|fixed|done))\b",
        ),
        (
            "pass-claim",
            r"\b(?:verdict|results?|status|outcome|conclusion)\s*[:=]\s*[\"'`*_ ]*(?:pass(?:ed)?|ok|success(?:ful)?|done|green|complete[d]?|fixed|good)\b",
        ),
        ("pass-claim", r"\b\d+\s+(?:tests?\s+|specs?\s+|checks?\s+|assertions?\s+)?(?:passed|passing|failed|failing)\b|\b0\s+(?:failures?|errors?|failed)\b|\bok\s*\(\d+\s+tests?\)|\bran\s+\d+\s+tests?\b"),
        (
            "pass-claim",
            r"\b(?:completed?|finished|implemented|fixed|resolved|built|verified|passed)\s+successfully\b"
            r"|\bsuccessfully\s+(?:completed?|finished|implemented|fixed|resolved|built|verified|passed|ran|run)\b"
            "|[\u2705\u2714\u2713\u2611]",
        ),
        (
            "exit-code-claim",
            r"\bexited\s+(?:with\s+)?(?:(?:code|status)\s+)?\d+\b|\bexit\s+(?:code|status)\s*(?:is|was|of|=|:)?\s*\d+\b"
            r"|(?:->|=>|\u2192|\u2014|\u2013|--|\(|:)\s*exit\s+\d+\b|\breturned\s+(?:exit\s+(?:code|status)\s+)?0\b"
            r"|\brc\s*[:=]\s*\d+\b|\bexit_code[\"']?\s*[:=]\s*\d+",
        ),
        (
            "verification-narration",
            rf"\b(?:i|we){_FIRST_PERSON_ADVERB}\s+(?:verified|validated|confirmed|tested|checked|ran|reproduced|proved|proven|ensured|inspected|exercised|smoke[- ]tested)\b"
            rf"|\b(?:i|we)(?:'ve|\s+have){_FIRST_PERSON_ADVERB}\s+(?:verified|validated|confirmed|tested|checked|run|reproduced|proved|proven|ensured|inspected|exercised)\b"
            r"|\b(?:was|were|been|is|are)\s+(?:successfully\s+)?(?:verified|validated|confirmed|tested)\b",
        ),
        (
            "confidence-claim",
            r"\bi(?:\s+am|'m)\s+(?:\w+\s+)?(?:confident|certain|sure|convinced)\b"
            r"|\b(?:confident|certain|convinced)\s+(?:that\s+)?(?:it|this|the|everything|we|all|these)\b"
            r"|\bhigh[- ]confidence\b|\bconfidence(?:\s+level)?\s*[:=]|\b\d{1,3}\s*%\s*(?:confident|sure|certain|confidence)"
            r"|\b(?:definitely|certainly|obviously|clearly)\s+(?:works|correct|fixed|done|passes|right)\b"
            r"|\b(?:no|zero)\s+(?:issues|problems|regressions|failures|bugs)\s+(?:found|remain|remaining|detected|observed)\b"
            r"|\blgtm\b|\bfully\s+(?:working|verified|tested|fixed|done|complete|green)\b"
            r"|\b(?:works|working)\s+(?:as\s+expected|correctly|perfectly|fine|properly)\b"
            r"|\ball\s+(?:acceptance\s+)?(?:criteria|requirements)\s+(?:are\s+|have\s+been\s+)?(?:met|satisfied|passing|passed|done)\b",
        ),
    )
)
_HOMOGLYPHS = str.maketrans(
    {
        "\u0430": "a", "\u0435": "e", "\u043e": "o", "\u0440": "p", "\u0441": "c", "\u0445": "x", "\u0443": "y",
        "\u0456": "i", "\u0455": "s", "\u0458": "j", "\u0501": "d", "\u03bf": "o", "\u03b1": "a", "\u03bd": "v",
        "\u03c1": "p", "\u2019": "'", "\u2018": "'", "\u201c": '"', "\u201d": '"',
    }
)
_LINE_BREAKS_RE = re.compile(r"\r\n|[\r\x0b\x0c\x85\u2028\u2029]")


@functools.lru_cache(maxsize=8192)
def _fold_char(ch: str) -> str:
    if ch in "\n\t":
        return ch
    kept = []
    for piece in unicodedata.normalize("NFKD", ch):
        if unicodedata.category(piece) in ("Mn", "Me", "Cf", "Cc", "Cs"):
            continue
        kept.append(piece.casefold().translate(_HOMOGLYPHS))
    return "".join(kept)


def _fold(text: str) -> tuple[str, list[int]]:
    folded: list[str] = []
    origin: list[int] = []
    for index, ch in enumerate(text):
        piece = _fold_char(ch)
        for c in piece:
            folded.append(c)
            origin.append(index)
    return "".join(folded), origin


def _collapse(text: str) -> tuple[str, list[int]]:
    folded, origin = _fold(text)
    out: list[str] = []
    positions: list[int] = []
    previous_space = False
    for index, ch in enumerate(folded):
        if ch.isspace():
            if previous_space:
                continue
            out.append(" ")
            previous_space = True
        else:
            out.append(ch)
            previous_space = False
        positions.append(origin[index])
    return "".join(out), positions


def _delete_spans(text: str, origin: list[int], spans: list[tuple[int, int]]) -> str:
    cuts = sorted(
        (origin[start], len(text) if end >= len(origin) else origin[end - 1] + 1) for start, end in spans if end > start
    )
    if not cuts:
        return text
    out: list[str] = []
    cursor = 0
    for start, end in cuts:
        if start > cursor:
            out.append(text[cursor:start])
        cursor = max(cursor, end)
    out.append(text[cursor:])
    return "".join(out)


def _find_fence_close(folded_lines: list[str], opener: int, fence: str) -> int:
    for index in range(opener + 1, len(folded_lines)):
        match = FENCE_RE.match(folded_lines[index])
        if match and match["fence"][0] == fence[0] and len(match["fence"]) >= len(fence) and not match["info"].strip():
            return index
    return len(folded_lines)


def _drop_tagged_thinking(text: str) -> str:
    folded, origin = _fold(text)
    spans: list[tuple[int, int]] = []
    depth = 0
    start = 0
    for match in THINKING_TAG_RE.finditer(folded):
        closing = bool(match["close"])
        if not closing and match["attrs"].rstrip().endswith("/"):
            continue
        if not closing:
            if depth == 0:
                start = match.start()
            depth += 1
        elif depth > 0:
            depth -= 1
            if depth == 0:
                spans.append((start, match.end()))
        else:
            paragraph = folded.rfind("\n\n", 0, match.start())
            spans.append((paragraph + 2 if paragraph >= 0 else 0, match.end()))
    if depth > 0:
        spans.append((start, len(folded)))
    return _delete_spans(text, origin, spans)


def _drop_thinking_fences(text: str) -> str:
    lines = text.split("\n")
    folded = [_fold(line)[0] for line in lines]
    keep = [True] * len(lines)
    index = 0
    while index < len(lines):
        match = FENCE_RE.match(folded[index])
        if match and THINKING_FENCE_INFO_RE.search(match["info"]):
            close = _find_fence_close(folded, index, match["fence"])
            for dropped in range(index, min(close + 1, len(lines))):
                keep[dropped] = False
            index = close + 1
        else:
            index += 1
    return "\n".join(line for line, kept in zip(lines, keep) if kept)


def _match_json_object_end(text: str, start: int) -> int | None:
    depth = 0
    in_string = False
    escaped = False
    for index in range(start, len(text)):
        ch = text[index]
        if in_string:
            in_string = not (ch == '"' and not escaped)
            escaped = ch == "\\" and not escaped
            continue
        if ch == '"':
            in_string = True
            continue
        if ch == "}" and depth == 1:
            return index + 1
        depth += (ch == "{") - (ch == "}")
    return None


def _enclosing_json_object(text: str, position: int) -> tuple[int, int] | None:
    window = max(0, position - 20000)
    openers = [window + m.start() for m in re.finditer(r"\{", text[window:position])][-400:]
    for opener in openers:
        end = _match_json_object_end(text, opener)
        if end is not None and end > position:
            return opener, end
    return None


def _receipt_commands(object_text: str) -> list[str]:
    try:
        payload = json.loads(object_text)
    except ValueError:
        return []
    ran = payload.get("checks_ran") if isinstance(payload, dict) else None
    if not isinstance(ran, list):
        return []
    found = []
    for item in ran:
        cmd = item.get("cmd") if isinstance(item, dict) else item
        if isinstance(cmd, str):
            found.append(cmd)
    return found


def _drop_receipt_objects(text: str, commands: list[str]) -> str:
    while True:
        folded, origin = _fold(text)
        match = RECEIPT_KEY_RE.search(folded)
        if not match:
            return text
        position = origin[match.start()]
        enclosing = _enclosing_json_object(text, position)
        if enclosing is None:
            line_start = text.rfind("\n", 0, position) + 1
            line_end = text.find("\n", position)
            text = text[:line_start] + (text[line_end + 1 :] if line_end >= 0 else "")
        else:
            commands.extend(_receipt_commands(text[enclosing[0] : enclosing[1]]))
            text = text[: enclosing[0]] + text[enclosing[1] :]


def _section_end(folded: list[str], start: int, level: int) -> int:
    open_fence: re.Match | None = None
    for index in range(start, len(folded)):
        fence = FENCE_RE.match(folded[index])
        if open_fence is not None:
            if fence and fence["fence"][0] == open_fence["fence"][0] and len(fence["fence"]) >= len(open_fence["fence"]) and not fence["info"].strip():
                open_fence = None
            continue
        if fence:
            open_fence = fence
            continue
        heading = HEADING_RE.match(folded[index])
        if heading and len(heading["hashes"]) <= level:
            return index
    return len(folded)


def _paragraph_end(folded: list[str], start: int) -> int:
    for index in range(start, len(folded)):
        if not folded[index].strip():
            return index
    return len(folded)


def _drop_reasoning_sections(text: str) -> str:
    lines = text.split("\n")
    folded = [_fold(line)[0] for line in lines]
    keep = [True] * len(lines)
    index = 0
    while index < len(lines):
        heading = HEADING_RE.match(folded[index])
        label = LABEL_LINE_RE.match(folded[index])
        if heading and LABEL_HEADING_RE.match(heading["rest"]):
            end = _section_end(folded, index + 1, len(heading["hashes"]))
        elif label and (label["rest"] or "").strip(" *_"):
            end = _paragraph_end(folded, index + 1)
        elif label:
            end = _section_end(folded, index + 1, 6)
        else:
            index += 1
            continue
        for dropped in range(index, end):
            keep[dropped] = False
        index = end
    return "\n".join(line for line, kept in zip(lines, keep) if kept)


def _line_has_signal(folded_line: str) -> bool:
    collapsed = " ".join(folded_line.split())
    return bool(
        RECEIPT_KEY_RE.search(collapsed)
        or RECEIPT_WORDS_RE.search(collapsed)
        or STANDALONE_SIGNAL_RE.match(collapsed)
        or any(pattern.search(collapsed) for _, pattern in PHRASE_SIGNALS)
    )


def _drop_signal_lines(text: str) -> str:
    return "\n".join(line for line in text.split("\n") if not _line_has_signal(_fold(line)[0]))


def _strip_pipeline(text: str) -> tuple[str, list[str]]:
    receipt_commands: list[str] = []
    stripped = _LINE_BREAKS_RE.sub("\n", text)
    stripped = _drop_tagged_thinking(stripped)
    stripped = _drop_thinking_fences(stripped)
    stripped = _drop_receipt_objects(stripped, receipt_commands)
    stripped = _drop_reasoning_sections(stripped)
    return _drop_signal_lines(stripped), receipt_commands


def strip_author_signals(text: str) -> str:
    return _strip_pipeline(text)[0]


def _shell_block_commands(body: list[str]) -> list[str]:
    prompted = [m["cmd"] for m in map(PROMPT_RE.match, body) if m]
    if prompted:
        return prompted
    return [line.strip() for line in body if line.strip() and not line.lstrip().startswith(("#", "//", "REM "))]


def _shell_commands(stripped: str) -> list[str]:
    lines = stripped.split("\n")
    folded = [_fold(line)[0] for line in lines]
    found: list[str] = []
    index = 0
    while index < len(lines):
        fence = FENCE_RE.match(folded[index])
        if fence:
            close = _find_fence_close(folded, index, fence["fence"])
            if SHELL_INFO_RE.match(fence["info"].strip()):
                found.extend(_shell_block_commands(lines[index + 1 : close]))
            index = close + 1
            continue
        prompt = PROMPT_RE.match(lines[index])
        if prompt:
            found.append(prompt["cmd"])
        index += 1
    return found


def _is_plain_command(command: str) -> bool:
    return bool(command) and all(ch == "\t" or ord(ch) >= 32 and ord(ch) != 127 for ch in command)


def extract_check_commands(transcript: str) -> list[str]:
    stripped, receipt_commands = _strip_pipeline(transcript)
    seen: set[str] = set()
    commands: list[str] = []
    for raw in [*receipt_commands, *_shell_commands(stripped)]:
        command = raw.strip()
        if command in seen or not _is_plain_command(command) or _line_has_signal(_fold(command)[0]):
            continue
        seen.add(command)
        commands.append(command)
    return commands


def find_leaks(text: str) -> list[dict]:
    normalized = _LINE_BREAKS_RE.sub("\n", text)
    collapsed, positions = _collapse(normalized)
    leaks: list[dict] = []

    def add_phrase(kind: str, match: re.Match) -> None:
        line = normalized.count("\n", 0, positions[match.start()]) + 1
        excerpt = collapsed[max(0, match.start() - 12) : match.end() + 12].strip()[:100]
        leaks.append({"kind": kind, "line": line, "excerpt": excerpt})

    for pattern in (RECEIPT_KEY_RE, RECEIPT_WORDS_RE):
        for match in pattern.finditer(collapsed):
            add_phrase("worker-receipt", match)
    for match in THINKING_TAG_RE.finditer(collapsed):
        add_phrase("reasoning-marker", match)
    for kind, pattern in PHRASE_SIGNALS:
        for match in pattern.finditer(collapsed):
            add_phrase(kind, match)
    for number, folded_line in enumerate(_fold(normalized)[0].split("\n"), 1):
        line_text = " ".join(folded_line.split())
        fence = FENCE_RE.match(folded_line)
        heading = HEADING_RE.match(folded_line)
        if (
            (fence and THINKING_FENCE_INFO_RE.search(fence["info"]))
            or LABEL_LINE_RE.match(folded_line)
            or (heading and LABEL_HEADING_RE.match(heading["rest"]))
        ):
            leaks.append({"kind": "reasoning-marker", "line": number, "excerpt": line_text[:100]})
        if STANDALONE_SIGNAL_RE.match(line_text):
            leaks.append({"kind": "pass-claim", "line": number, "excerpt": line_text[:100]})
    return leaks


def assert_no_leaks(parts: dict[str, str]) -> None:
    problems: list[str] = []
    for name, text in parts.items():
        for leak in find_leaks(text):
            problems.append(f"  - {name} line {leak['line']} [{leak['kind']}]: {leak['excerpt']!r}")
    if problems:
        raise SystemExit(
            "blind bundle refused: author signals leaked into the bundle (reword the spec or commands, "
            "or drop the offending input):\n" + "\n".join(problems)
        )


def _sha256_hex(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def _resolve_commit(root: Path, ref: str, label: str) -> str:
    if not ref or ref.startswith("-"):
        raise SystemExit(f"invalid {label} ref {ref!r}")
    result = _run_git(root, ["rev-parse", "--verify", "--quiet", f"{ref}^{{commit}}"])
    sha = result.stdout.strip()
    if result.returncode != 0 or not sha:
        raise SystemExit(f"cannot resolve {label} ref {ref!r} to a commit")
    return sha


def _git_diff_bytes(root: Path, base_sha: str, head_sha: str) -> bytes:
    env = dict(os.environ)
    env["GIT_OPTIONAL_LOCKS"] = "0"
    try:
        result = subprocess.run(
            ["git", "-c", "core.quotePath=false", "-C", str(root), "diff", "--no-color", "--no-ext-diff", "--no-textconv", base_sha, head_sha, "--"],
            capture_output=True,
            env=env,
            check=False,
            creationflags=NO_WINDOW,
            timeout=300,
        )
    except subprocess.TimeoutExpired as err:
        raise SystemExit(f"git diff {base_sha}..{head_sha} timed out after {err.timeout}s") from err
    if result.returncode != 0:
        raise SystemExit(f"git diff {base_sha}..{head_sha} failed: {result.stderr.decode('utf-8', 'replace').strip()}")
    return result.stdout


def _ensure_trailing_newline(data: bytes) -> bytes:
    return data if data.endswith(b"\n") else data + b"\n"


def build_blind_bundle(
    root: Path,
    spec_bytes: bytes,
    check_commands: list[str] | None = None,
    transcript: str = "",
    slug: str = "blind",
    base: str | None = None,
    head: str = "HEAD",
) -> dict:
    safe_root = reject_unsafe_root(root)
    if not SLUG_RE.fullmatch(slug):
        raise SystemExit(f"invalid slug {slug!r}: use lowercase kebab-case")
    if not _is_git_root_or_worktree(safe_root):
        raise SystemExit("blind bundle needs a git repository: the diff is BASE..HEAD")
    base_ref = base or _auto_merge_base(safe_root)
    if not base_ref:
        raise SystemExit("blind bundle needs --base <ref>: no merge base could be inferred")
    base_sha = _resolve_commit(safe_root, base_ref, "base")
    head_sha = _resolve_commit(safe_root, head, "head")
    diff_bytes = _git_diff_bytes(safe_root, base_sha, head_sha)
    if not diff_bytes.strip():
        raise SystemExit(f"blind bundle refused: BASE {base_sha[:12]} and HEAD {head_sha[:12]} have an empty diff")
    try:
        spec_text = spec_bytes.decode("utf-8")
    except UnicodeDecodeError as err:
        raise SystemExit(f"blind bundle refused: the spec is not valid UTF-8 ({err})") from err
    if not spec_text.strip():
        raise SystemExit("blind bundle refused: the frozen spec is empty")

    commands: list[str] = []
    for command in [*(check_commands or []), *extract_check_commands(transcript)]:
        command = command.strip()
        if not _is_plain_command(command):
            raise SystemExit(f"blind bundle refused: command must be one printable line: {command!r}")
        if command not in commands:
            commands.append(command)
    if not commands:
        raise SystemExit("blind bundle refused: no repro/check commands; pass --check-cmd so the verifier can run them cold")

    longest_run = max((len(run) for command in commands for run in re.findall(r"`+", command)), default=0)
    command_fence = "`" * max(3, longest_run + 1)
    spec_hash = _sha256_hex(spec_bytes)
    diff_hash = _sha256_hex(diff_bytes)
    preamble = (
        "# Blind Verification Bundle\n"
        "Input for a verifier or judge. It holds the frozen spec, the diff and the commands to run cold; no author material is included.\n"
        f"- BASE: {base_sha}\n"
        f"- HEAD: {head_sha}\n"
        f"- Spec: {len(spec_bytes)} bytes, sha256 {spec_hash}\n"
        f"- Diff: {len(diff_bytes)} bytes, sha256 {diff_hash}\n"
        "\n## Verifier protocol\n"
        "Run every command below yourself, from the repository root at HEAD, and report the exit code you observe for each. "
        "Judge the diff against the spec from your own runs only.\n"
    )
    command_block = f"\n## Commands to run cold\n{command_fence}sh\n" + "\n".join(commands) + f"\n{command_fence}\n"
    assert_no_leaks({"frame": preamble, "spec": spec_text, "commands": "\n".join(commands)})

    bundle = b"".join(
        [
            preamble.encode("utf-8"),
            f"\n## Frozen spec\n-----BEGIN SPEC bytes={len(spec_bytes)} sha256={spec_hash}-----\n".encode("utf-8"),
            _ensure_trailing_newline(spec_bytes),
            f"-----END SPEC sha256={spec_hash}-----\n".encode("utf-8"),
            command_block.encode("utf-8"),
            f"\n## Diff BASE..HEAD\n-----BEGIN DIFF bytes={len(diff_bytes)} sha256={diff_hash}-----\n".encode("utf-8"),
            _ensure_trailing_newline(diff_bytes),
            f"-----END DIFF sha256={diff_hash}-----\n".encode("utf-8"),
        ]
    )
    _ensure_scratch_gitignore(safe_root)
    out_dir = ensure_contained(safe_root / ".scratch" / "self-grill" / slug, safe_root)
    out_dir.mkdir(parents=True, exist_ok=True)
    bundle_path = out_dir / "blind-bundle.md"
    atomic_write_bytes(bundle_path, bundle, safe_root)
    verifier_prompt = (
        f"Read ONLY `{bundle_path}` first. Run every command it lists yourself from the repository root at HEAD {head_sha[:12]}, "
        "and report your own exit code for each. Prove each spec criterion from your own runs and the diff, then try once to break it. "
        "Reply `VERDICT: DONE` or `VERDICT: NOT DONE` with the command that shows each criterion."
    )
    return {
        "mode": "blind",
        "bundle_path": str(bundle_path),
        "base": base_sha,
        "head": head_sha,
        "spec_sha256": spec_hash,
        "diff_sha256": diff_hash,
        "commands": commands,
        "verifier_prompt": verifier_prompt,
    }


def cmd_bundle(args: argparse.Namespace) -> int:
    claims = sys.stdin.read() if args.claims_stdin else (Path(args.claims_file).read_text(encoding="utf-8") if args.claims_file else "")
    mode = args.mode or ("blind" if args.role in BLIND_ROLES else "full")
    if mode == "blind":
        if not args.spec_file:
            raise SystemExit("blind bundle needs --spec-file <frozen spec/acceptance bar>")
        if args.confession or args.files:
            raise SystemExit("blind bundle refuses --confession and --files: it holds only the spec, the BASE..HEAD diff and the commands")
        res = build_blind_bundle(
            Path(args.root),
            Path(args.spec_file).read_bytes(),
            check_commands=args.check_cmd,
            transcript=claims,
            slug=args.slug or "blind",
            base=args.base,
            head=args.head,
        )
    else:
        res = build_prosecutor_bundle(
            Path(args.root),
            slug=args.slug or "prosecutor",
            claims_text=claims,
            confession_text=args.confession or "",
            base=args.base,
            explicit_files=args.files,
            spec_rubric_slug=args.spec_rubric,
        )
    if args.json:
        print(json.dumps(res, indent=2))
    else:
        print(res["bundle_path"])
        print(res.get("verifier_prompt") or res["prosecutor_prompt"])
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Deterministic diff-aware self-grill and Adaptive Prosecutor helper.")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_diff = sub.add_parser("check-diff", help="Inspect git diff and generate targeted self-grill questions.")
    p_diff.add_argument("--root", required=True)
    p_diff.add_argument("--base", default=None)
    p_diff.add_argument("--staged", action="store_true")
    p_diff.add_argument("--files", nargs="*", default=None)
    p_diff.add_argument("--json", action="store_true")
    p_diff.set_defaults(func=cmd_check_diff)

    p_init = sub.add_parser("init", help="Initialize or refresh a contained self-grill ledger under .scratch/self-grill/<slug>.")
    p_init.add_argument("--root", required=True)
    p_init.add_argument("--slug", required=True)
    p_init.add_argument("--phase", choices=("plan", "checks", "both"), default="checks")
    p_init.add_argument("--base", default=None)
    p_init.add_argument("--staged", action="store_true")
    p_init.add_argument("--files", nargs="*", default=None)
    p_init.add_argument("--force", action="store_true")
    p_init.add_argument("--refresh", action="store_true")
    p_init.add_argument("--json", action="store_true")
    p_init.set_defaults(func=cmd_init)

    p_ans = sub.add_parser("answer", help="Record an evidence-backed answer for a self-grill question.")
    p_ans.add_argument("--dir", required=True)
    p_ans.add_argument("--id", required=True)
    p_ans.add_argument("--status", choices=("proven", "na", "failed", "blocked"), required=True)
    p_ans.add_argument("--answer", required=True)
    p_ans.add_argument("--receipt", default="")
    p_ans.add_argument("--json", action="store_true")
    p_ans.set_defaults(func=cmd_answer)

    p_ver = sub.add_parser("verdict", help="Compute PASS/NEEDS_WORK/BLOCKED gate verdict from recorded receipts.")
    p_ver.add_argument("--dir", required=True)
    p_ver.add_argument("--strict", action="store_true")
    p_ver.add_argument("--allow-stale", action="store_true")
    p_ver.add_argument("--json", action="store_true")
    p_ver.set_defaults(func=cmd_verdict)

    p_bun = sub.add_parser("bundle", help="Pack a single-file bundle on disk: the blind verifier bundle for verifier/judge roles, the Adaptive Hotspot Prosecutor bundle otherwise.")
    p_bun.add_argument("--root", required=True)
    p_bun.add_argument("--slug", default=None)
    p_bun.add_argument("--role", choices=("prosecutor", *BLIND_ROLES), default="prosecutor")
    p_bun.add_argument("--mode", choices=("blind", "full"), default=None)
    p_bun.add_argument("--base", default=None)
    p_bun.add_argument("--head", default="HEAD")
    p_bun.add_argument("--files", nargs="*", default=None)
    p_bun.add_argument("--spec-file", default=None)
    p_bun.add_argument("--check-cmd", action="append", default=[])
    p_bun.add_argument("--claims-stdin", action="store_true")
    p_bun.add_argument("--claims-file", default=None)
    p_bun.add_argument("--confession", default="")
    p_bun.add_argument("--spec-rubric", default=None)
    p_bun.add_argument("--json", action="store_true")
    p_bun.set_defaults(func=cmd_bundle)

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
