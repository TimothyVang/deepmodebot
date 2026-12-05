#!/usr/bin/env python3
"""Zero-token diff-only anti-slop, secret, test-theater, linter, boundary & budget CI gate.

    python -B slop_gate.py [--root <repo>] [--staged] [--files a,b] [--allow-config-change] [--no-linters] [--record-memory] [--json]

Runs deterministically on changed files/lines only (0 LLM tokens, <1s typical):
- Reuses loop.py (scan_text_slop + diff_new_slop + discover_guardrail_configs), perf_audit.py, and ui_audit.py.
- Scans added lines for secrets/keys/PEMs, unpinned Actions, unsafe sinks, workarounds, Rust .unwrap(), Go `_ = err`.
- AST-checks changed Python tests for 0-assertion/tautological test theater and new functions for god-function bloat.
- Auto-dispatches installed fast linters (ruff, shellcheck, node --check, oxlint, biome) on changed files only.
- Enforces .deepmodebot/policy.xml <boundaries> (import layer rules) and <budgets> (file byte/line ceilings).
- Enforces Self-Improvement Memory (assets/sim/sim.py): harness edits need a new recorded SIM attempt.
"""

from __future__ import annotations

import argparse
import ast
import fnmatch
import hashlib
import importlib.util
import json
import re
import os
import shutil
import subprocess
import sys
import xml.etree.ElementTree as ET
from pathlib import Path

sys.dont_write_bytecode = True

NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
ASSETS_DIR = Path(__file__).resolve().parent.parent
SKILLS_DIR = ASSETS_DIR.parent.parent
DEFAULT_MAX_FUNC_LINES = 120
DEFAULT_MAX_NESTING = 5

SECRET_PATTERNS = (
    ("secret-aws-key", re.compile(r"\bAKIA[0-9A-Z]{16}\b"), "Remove hardcoded AWS key; inject via OIDC or vault."),
    ("secret-github-pat", re.compile(r"\b(?:ghp_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{22,})\b"), "Revoke and remove GitHub PAT; inject via env/gh auth."),
    ("secret-anthropic-key", re.compile(r"\bsk-ant-[A-Za-z0-9_-]{20,}\b"), "Remove Anthropic API key; use subscription login or broker."),
    ("secret-openai-key", re.compile(r"\bsk-proj-[A-Za-z0-9_-]{20,}\b"), "Remove OpenAI key; use subscription login or broker."),
    ("secret-google-key", re.compile(r"\bAIza[0-9A-Za-z_-]{35}\b"), "Remove Google API key; inject from vault."),
    ("secret-stripe-live", re.compile(r"\bsk_live_[0-9A-Za-z]{20,}\b"), "Remove live Stripe key; rotate immediately."),
    ("secret-private-key", re.compile(r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----"), "Remove private key material from repository."),
)

UNPINNED_ACTION_RE = re.compile(r"^\s*-?\s*uses:\s*[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@(?:main|master)\b")
TS_CAST_SLOP_RE = re.compile(r"\bas\s+(?:any|unknown\s+as)\b")
UNSAFE_WEB_SINK_RE = re.compile(r"(?:\.innerHTML\s*=|\bdangerouslySetInnerHTML\b|\beval\s*\()")
CLIENT_ENV_SECRET_RE = re.compile(
    r"(?<![A-Za-z0-9_$])(?:NEXT_PUBLIC|VITE|EXPO_PUBLIC|NUXT_PUBLIC)_[A-Z0-9_]*(?:SECRET|PRIVATE_KEY|SERVICE_ROLE|DATABASE_URL|WEBHOOK_SECRET)[A-Z0-9_]*(?![A-Za-z0-9_$])"
)
LLM_BROWSER_KEY_RE = re.compile(r"(?<![A-Za-z0-9_$])dangerouslyAllowBrowser\s*:\s*true(?![A-Za-z0-9_$])")
WORKERS_LEGACY_DO_RE = re.compile(
    r"(?<![A-Za-z0-9_$])class\s+[A-Za-z_$][\w$]*(?:\s+extends\s+[^{]+?)?\s+implements\s+[^{]*?(?<![A-Za-z0-9_$])DurableObject(?![A-Za-z0-9_$])"
)
WORKERS_CTX_DESTRUCTURE_RE = re.compile(r"(?<![A-Za-z0-9_$])(?:const|let|var)\s*\{([^}]*)\}\s*=\s*ctx(?![A-Za-z0-9_$])")
WAIT_UNTIL_WORD_RE = re.compile(r"(?<![A-Za-z0-9_$])waitUntil(?![A-Za-z0-9_$])")


def _scrub_js_code_line(line: str) -> str:
    out: list[str] = []
    quote: str | None = None
    i = 0
    n = len(line)
    while i < n:
        ch = line[i]
        if quote is not None:
            if ch == "\\" and i + 1 < n:
                out.append("  ")
                i += 2
                continue
            if ch == quote:
                out.append(ch)
                quote = None
            else:
                out.append(" ")
            i += 1
            continue
        if ch == "/" and i + 1 < n and line[i + 1] == "/":
            break
        if ch == "/" and i + 1 < n and line[i + 1] == "*":
            end = line.find("*/", i + 2)
            if end < 0:
                break
            out.append(" " * (end + 2 - i))
            i = end + 2
            continue
        if ch in ("'", '"', "`"):
            quote = ch
            out.append(ch)
            i += 1
            continue
        out.append(ch)
        i += 1
    return "".join(out)
RUST_UNWRAP_RE = re.compile(r"""(?<!['"`])\.unwrap\s*\(\s*\)(?!['"`])""")
GO_IGNORED_ERR_RE = re.compile(r"\b_\s*=\s*err\b")
JS_IMPORT_RE = re.compile(r"""(?:import\s+(?:[^'"]+?\s+from\s+)?|require\s*\(\s*)['"]([^'"]+)['"]""")

CODE_EXTS = frozenset({".py", ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".rs", ".go", ".sh", ".css", ".html", ".svelte", ".cpp", ".cc", ".cxx", ".c", ".h", ".hpp", ".cs", ".gd"})
UI_EXTS = frozenset({".html", ".htm", ".css", ".scss", ".jsx", ".tsx", ".vue", ".svelte", ".astro"})
UI_ENTRY_PAGE_RE = re.compile(r"^(?:index\.html?|index\.astro|page\.[jt]sx|app\.[jt]sx|\+page\.svelte)$", re.I)
UI_RECEIPT_REL = Path(".scratch") / "ui-gate" / "ui-gate-receipt.json"
TEST_FILE_RE = re.compile(r"(?:^|/)(?:tests?/|spec/|__tests__/)|(?:^|/)(?:test_[^/]+|[^/]+(?:_test|\.test|\.spec))\.[^/]+$", re.I)
JS_EXTS = {".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx"}
PROD_EXTS = JS_EXTS | {".py", ".rs", ".go"}
BRACE_EXTS = JS_EXTS | {".rs", ".go"}
DIFF_EXEMPT_DIRS = {".deepmodebot", "scripts", "docs", "evals"}
BRANCH_BASES = ("origin/HEAD", "origin/main", "origin/master", "main", "master")
TS_DIAGNOSTIC_RE = re.compile(r"^(.+)\((\d+),\d+\): error TS\d+: (.+)$")
BRACE_TOKEN_RE = re.compile(
    r"""(?P<comment>//[^\n]*|/\*[\s\S]*?(?:\*/|\Z))|(?P<literal>r(?P<hash>#+)"[\s\S]*?"(?P=hash)|"(?:\\[\s\S]|[^"\\])*"|'(?:\\[^\n]|[^'\\\n])*'|`(?:\\[\s\S]|[^`\\])*`)|[\w$]+|=>|->|::|[^\s]"""
)
_BLOCK_COMMENT_DELIMITER = re.compile(r"/\*|\*/")
GUARDRAIL_EXTRA = (".deepmodebot/ci.yml", ".deepmodebot/policy.xml", ".github/dependabot.yml")


def _load_mod(name: str, path: Path):
    if name in sys.modules:
        return sys.modules[name]
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = mod
    spec.loader.exec_module(mod)
    return mod


def _git(root: Path, *args: str) -> subprocess.CompletedProcess:
    p = subprocess.run(
        ["git", "-C", str(root), *args],
        capture_output=True,
        timeout=30,
        creationflags=NO_WINDOW,
    )
    return subprocess.CompletedProcess(
        p.args,
        p.returncode,
        p.stdout.decode("utf-8", errors="replace"),
        p.stderr.decode("utf-8", errors="replace"),
    )


def _norm_rel_arg(raw: str) -> str:
    s = raw.strip().replace("\\", "/")
    while s.startswith("./"):
        s = s[2:]
    return s.lstrip("/")


def _merge_base(root: Path, ref: str) -> str | None:
    result = _git(root, "merge-base", "HEAD", ref) if not ref.startswith("-") else None
    return result.stdout.strip() if result is not None and result.returncode == 0 else None


def _change_scope(
    root: Path, staged: bool, explicit_files: list[str] | None, base: str | None
) -> tuple[list[str], str | None]:
    rev = _git(root, "rev-parse", "--verify", "HEAD")
    head = rev.stdout.strip() if rev.returncode == 0 else None
    if explicit_files:
        return sorted({_norm_rel_arg(f) for f in explicit_files if _norm_rel_arg(f)}), head

    def paths(*args: str) -> set[str]:
        result = _git(root, *args)
        return set(result.stdout.split("\0")) - {""} if result.returncode == 0 else set()

    if staged:
        return sorted(paths("diff", "--cached", "--name-only", "-z", "--diff-filter=ACMR")), head

    diff = ["diff", "--name-only", "-z"]
    untracked = paths("ls-files", "--others", "--exclude-standard", "-z")
    if base is not None:
        baseline = _merge_base(root, base)
        if baseline is None:
            raise ValueError(f"cannot resolve a merge base for {base!r}")
    elif head and not untracked and not paths(*diff, head):
        baseline = next((mb for ref in BRANCH_BASES if (mb := _merge_base(root, ref)) and mb != head), head)
    else:
        baseline = head
    changed = paths(*diff, baseline or "--cached", "--diff-filter=ACMR") | untracked
    if baseline != head:
        changed |= paths(*diff, f"{baseline}..HEAD", "--diff-filter=ACMR")
    return sorted(changed), baseline


def _split_lf_lines(text: str) -> list[str]:
    if not text:
        return []
    parts = text.split("\n")
    if parts and parts[-1] == "":
        parts.pop()
    return [p[:-1] if p.endswith("\r") else p for p in parts]


def _added_lines_for_file(root: Path, rel: str, staged: bool, baseline: str | None, text: str) -> dict[int, str]:
    full = root / rel
    if not full.is_file() or full.is_symlink():
        return {}
    if not staged and (not baseline or _git(root, "ls-files", "--error-unmatch", "--", rel).returncode != 0):
        return dict(enumerate(_split_lf_lines(text), 1))
    cmd = ["diff", "--cached", "-U0", "--", rel] if staged else ["diff", baseline, "-U0", "--", rel]
    diff = _git(root, *cmd)
    if diff.returncode != 0:
        return {}
    added: dict[int, str] = {}
    cur_line = 0
    for raw in _split_lf_lines(diff.stdout):
        if raw.startswith("@@ "):
            m = re.search(r"\+(\d+)", raw)
            if m:
                cur_line = int(m.group(1))
        elif cur_line and raw.startswith("+"):
            added[cur_line] = raw[1:]
            cur_line += 1
    return added

def _read_text_safe(root: Path, rel: str, max_bytes: int = 1_048_576) -> str | None:
    p = root / rel
    if p.is_symlink() or not p.is_file():
        return None
    if not p.resolve().is_relative_to(root.resolve()):
        return None
    if p.stat().st_size > max_bytes:
        return None
    return p.read_bytes().decode("utf-8", errors="replace")


def _max_ast_nesting(node: ast.AST, depth: int = 0) -> int:
    best = depth
    for child in ast.iter_child_nodes(node):
        inc = 1 if isinstance(child, (ast.If, ast.For, ast.AsyncFor, ast.While, ast.With, ast.AsyncWith, ast.Try)) else 0
        sub = _max_ast_nesting(child, depth + inc)
        if sub > best:
            best = sub
    return best


def _named_call(node: ast.AST, name: str) -> bool:
    return isinstance(node, ast.Call) and isinstance(node.func, ast.Name) and node.func.id == name


def _tautological_assertion(node: ast.AST) -> bool:
    if isinstance(node, ast.Constant):
        return node.value is True
    if _named_call(node, "isinstance"):
        return len(node.args) == 2 and isinstance(node.args[1], ast.Name) and node.args[1].id == "object"
    if not isinstance(node, ast.Compare) or len(node.ops) != 1:
        return False
    left, op, right = node.left, node.ops[0], node.comparators[0]
    if isinstance(op, ast.Eq):
        return ast.dump(left) == ast.dump(right)
    if isinstance(op, ast.LtE):
        left, right = right, left
    return (
        isinstance(op, (ast.GtE, ast.LtE))
        and _named_call(left, "len")
        and len(left.args) == 1
        and isinstance(right, ast.Constant)
        and type(right.value) is int
        and right.value == 0
    )


def _test_theater_finding(rel: str, line: int, reason: str) -> dict:
    return {"severity": "P1", "rule": f"test-theater-{reason}", "file": rel, "line": line,
            "message": {"empty": "Empty test proves nothing.", "no-assert": "Test has zero behavioral assertions.",
                        "tautology": "Test assertion always passes."}[reason],
            "fix": "Assert an observable behavior that fails when the implementation regresses."}


def _is_test_target(rel: str, ext: str) -> bool:
    if ext not in PROD_EXTS:
        return False
    parts = rel.lower().split("/")
    stem = parts[-1][:-len(ext)]
    if ext == ".go":
        return stem.endswith("_test")
    if stem.startswith("test_") or stem.endswith(("_test", ".test", ".spec")):
        return True
    if ext in JS_EXTS:
        return "__tests__" in parts[:-1]
    return ext == ".rs" and (parts[-2:-1] == ["tests"] or stem == "main" and parts[-3:-2] == ["tests"])


def _empty_test_finding(rel: str) -> dict:
    return {"severity": "P1", "rule": "empty-test-file", "file": rel, "line": 1,
            "message": "Test file contains no test definitions.",
            "fix": "Add a behavioral test or move helpers out of the test target."}


def _python_declares_tests(tree: ast.AST) -> bool:
    functions = (ast.FunctionDef, ast.AsyncFunctionDef)
    for node in ast.walk(tree):
        if isinstance(node, functions) and node.name.startswith("test_"):
            return True
        if isinstance(node, ast.ClassDef):
            if node.name.startswith("Test"):
                return True
            if any(isinstance(base, ast.Name) and base.id == "TestCase"
                   or isinstance(base, ast.Attribute) and base.attr == "TestCase" for base in node.bases):
                if any(isinstance(child, functions) and child.name.startswith("test") for child in node.body):
                    return True
    return False


def _check_python_ast(rel: str, text: str, added_lines: dict[int, str], max_func_lines: int, max_nesting: int, *, check_empty: bool) -> list[dict]:
    findings: list[dict] = []
    try:
        tree = ast.parse(text, filename=rel)
    except SyntaxError as exc:
        return [{"severity": "P0", "rule": "py-syntax", "file": rel, "line": exc.lineno or 1,
                 "message": f"SyntaxError: {exc.msg}", "fix": "Fix Python syntax before continuing."}]

    if check_empty and not _python_declares_tests(tree):
        findings.append(_empty_test_finding(rel))

    is_test = bool(TEST_FILE_RE.search(rel))
    added_set = set(added_lines.keys())

    for node in ast.walk(tree):
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            start = node.lineno
            end = getattr(node, "end_lineno", start) or start
            touched = any(start <= ln <= end for ln in added_set)
            if not touched:
                continue
            if is_test and node.name.startswith("test_"):
                body = node.body
                if body and isinstance(body[0], ast.Expr) and isinstance(body[0].value, ast.Constant) and isinstance(body[0].value.value, str):
                    body = body[1:]
                if not body or all(isinstance(s, ast.Pass) or (isinstance(s, ast.Expr) and isinstance(s.value, ast.Constant) and s.value.value is Ellipsis) for s in body):
                    findings.append({"severity": "P1", "rule": "test-theater-empty", "file": rel, "line": start,
                                     "message": f"Empty test `{node.name}` proves nothing.",
                                     "fix": "Assert real observable behavior or delete the placeholder test."})
                    continue
                has_oracle = False
                for sub in ast.walk(node):
                    tautology = False
                    if isinstance(sub, ast.Assert):
                        has_oracle = True
                        tautology = _tautological_assertion(sub.test)
                    elif isinstance(sub, ast.Call):
                        fn = sub.func
                        fname = fn.attr if isinstance(fn, ast.Attribute) else (fn.id if isinstance(fn, ast.Name) else "")
                        if fname.startswith(("assert", "check_")) or fname in ("fail", "raises", "warns", "called"):
                            has_oracle = True
                            if fname == "assertEqual" and len(sub.args) >= 2:
                                tautology = ast.dump(sub.args[0]) == ast.dump(sub.args[1])
                            elif fname == "assertTrue" and sub.args:
                                tautology = _tautological_assertion(sub.args[0])
                    if tautology and sub.lineno in added_set:
                        findings.append(_test_theater_finding(rel, sub.lineno, "tautology"))
                if not has_oracle:
                    findings.append({"severity": "P1", "rule": "test-theater-no-assert", "file": rel, "line": start,
                                     "message": f"Test `{node.name}` has zero assertions.",
                                     "fix": "Add concrete behavioral assertions or delete the dead test."})
            elif not is_test and start in added_set:
                span = end - start + 1
                if span > max_func_lines:
                    findings.append({"severity": "P2", "rule": "complexity-god-func", "file": rel, "line": start,
                                     "message": f"New function `{node.name}` is {span} lines (max {max_func_lines}).",
                                     "fix": "Split into cohesive single-responsibility helpers."})
                nest = _max_ast_nesting(node)
                if nest > max_nesting:
                    findings.append({"severity": "P2", "rule": "complexity-nesting", "file": rel, "line": start,
                                     "message": f"New function `{node.name}` nesting depth is {nest} (max {max_nesting}).",
                                     "fix": "Use guard clauses/early returns or extract inner loop."})

        if not is_test and isinstance(node, ast.Call) and node.lineno in added_set:
            fn = node.func
            if isinstance(fn, ast.Attribute) and fn.attr == "run" and isinstance(fn.value, ast.Name) and fn.value.id == "subprocess":
                has_timeout = any(kw.arg == "timeout" for kw in node.keywords)
                if not has_timeout:
                    findings.append({"severity": "P1", "rule": "safety-subprocess-timeout", "file": rel, "line": node.lineno,
                                     "message": "`subprocess.run()` called without `timeout=`.",
                                     "fix": "Pass an explicit `timeout=` bound so child commands cannot hang forever."})

    return findings


def _brace_tokens(text: str, ext: str) -> tuple[list[str], list[int], dict[int, int]]:
    values: list[str] = []
    lines: list[int] = []
    closes: dict[int, int] = {}
    stack: list[int] = []
    line = 1
    end = 0
    pairs = {"}": "{", ")": "(", "]": "["}
    while match := BRACE_TOKEN_RE.search(text, end):
        line += text.count("\n", end, match.start())
        start, end = match.span()
        if ext == ".rs" and text.startswith("/*", start):
            depth, end = 1, start + 2
            while depth and (delimiter := _BLOCK_COMMENT_DELIMITER.search(text, end)) is not None:
                end = delimiter.end()
                depth += 1 if delimiter[0] == "/*" else -1
            if depth:
                end = len(text)
        if match.group("comment") is None:
            value = "<literal>" if match.group("literal") is not None else match[0]
            if ext == ".go" and text[start] == "`":
                closing = text.find("`", start + 1)
                end = closing + 1 if closing >= 0 else len(text)
                value = "<literal>"
            index = len(values)
            if value in ("{", "(", "["):
                stack.append(index)
            elif value in pairs and stack and values[stack[-1]] == pairs[value]:
                closes[stack.pop()] = index
            values.append(value)
            lines.append(line)
        line += text.count("\n", start, end)
    return values, lines, closes


def _next_top_level(values: list[str], closes: dict[int, int], start: int, end: int, stops: set[str]) -> int:
    while start < end and values[start] not in stops:
        start = closes.get(start, start) + 1
    return start


def _rust_test_ranges(values: list[str], lines: list[int], closes: dict[int, int]) -> list[tuple[int, int]]:
    ranges = []
    for i, value in enumerate(values):
        if value != "#" or values[i:i + 7] != ["#", "[", "cfg", "(", "test", ")", "]"]:
            continue
        start = i + 7
        while values[start:start + 2] == ["#", "["] and start + 1 in closes:
            start = closes[start + 1] + 1
        end = _next_top_level(values, closes, start, len(values), {"{", ";"})
        if end < len(values):
            ranges.append((lines[i], lines[closes.get(end, end)]))
    return ranges


def _brace_tests(
    ext: str, values: list[str], closes: dict[int, int]
):
    opens = {end: start for start, end in closes.items()} if ext == ".rs" else {}
    for i, value in enumerate(values):
        tail = values[i + 1:i + 2]
        if ext in JS_EXTS and value in ("it", "test") and tail == ["("] and i + 1 in closes:
            end = closes[i + 1]
            marker = _next_top_level(values, closes, i + 2, end, {"=>", "function"})
            if marker == end:
                continue
            if values[marker] == "function":
                body = _next_top_level(values, closes, marker + 1, end, {"{"})
            else:
                body = marker + 1
            if body < end:
                if values[body] == "{" and body in closes:
                    yield i, body + 1, closes[body], closes[body], False
                else:
                    end = _next_top_level(values, closes, body, end, {","})
                    yield i, body, end, end, False
            continue
        if ext == ".rs" and value == "#" and tail == ["["] and i + 1 in closes:
            end = closes[i + 1]
            if values[i + 2:end] not in (["test"], ["tokio", "::", "test"]) and values[i + 2:i + 6] != ["tokio", "::", "test", "("]:
                continue
            start = end + 1
            while values[start:start + 2] == ["#", "["] and start + 1 in closes:
                start = closes[start + 1] + 1
            fn = _next_top_level(values, closes, start, len(values), {"fn", "{", ";", "}"})
            if values[fn:fn + 1] != ["fn"]:
                continue
            body = _next_top_level(values, closes, fn + 1, len(values), {"{", ";", "}"})
            if values[body:body + 1] == ["{"] and body in closes:
                prior = i
                while prior >= 2 and values[prior - 1] == "]":
                    attr = opens.get(prior - 1, 0)
                    if attr == 0 or values[attr - 1] != "#":
                        break
                    prior = attr - 1
                special = any(values[j:j + 3] == ["#", "[", "should_panic"] for j in range(prior, fn)) or any(
                    values[j:j + 3] == ["->", "Result", "<"] for j in range(fn + 1, body)
                )
                yield i, body + 1, closes[body], closes[body], special
            continue
        if ext == ".go" and value == "func" and tail and tail[0].startswith("Test") and values[i + 2:i + 3] == ["("]:
            body = closes.get(i + 2, i + 2) + 1
            if values[body:body + 1] == ["{"] and body in closes:
                yield i, body + 1, closes[body], closes[body], False


def _brace_declares_tests(ext: str, values: list[str], closes: dict[int, int]) -> bool:
    if ext not in JS_EXTS:
        return any(True for _ in _brace_tests(ext, values, closes))
    for i, value in enumerate(values):
        if value not in ("test", "it") or values[i - 1:i] == ["function"]:
            continue
        start = i + 1
        while values[start:start + 1] == ["."] and values[start + 1:start + 2] in (
            ["only"], ["skip"], ["todo"], ["concurrent"], ["each"],
        ):
            start += 2
        if values[start:start + 1] != ["("] or start not in closes:
            continue
        end = closes[start]
        if end > start + 1 and values[end + 1:end + 2] != ["{"]:
            return True
    return False


def _check_staged_test_target(root: Path, rel: str, ext: str) -> list[dict]:
    blob = _git(root, "show", f":{rel}")
    if blob.returncode != 0 or len(blob.stdout) > 1_048_576:
        return []
    if ext == ".py":
        try:
            tree = ast.parse(blob.stdout, filename=rel)
        except SyntaxError:
            return []
        found = _python_declares_tests(tree)
    else:
        values, _, closes = _brace_tokens(blob.stdout, ext)
        found = _brace_declares_tests(ext, values, closes)
    return [] if found else [_empty_test_finding(rel)]


def _scan_brace_tests(
    rel: str, ext: str, values: list[str], lines: list[int], closes: dict[int, int], added: dict[int, str],
) -> list[dict]:
    findings = []
    for start, body, end, last, oracle in _brace_tests(ext, values, closes):
        if not any(line in added for line in range(lines[start], lines[last] + 1)):
            continue
        if body == end:
            findings.append(_test_theater_finding(rel, lines[start], "empty"))
            continue
        for i in range(body, end):
            token = values[i]
            following = values[i + 1:i + 2]
            tautology = False
            if ext in JS_EXTS:
                oracle |= (token in {"expect", "assert", "rejects", "throws", "verify"} and following in (["("], ["."])) or (
                    token in {"rejects", "throws"} and values[i - 1:i] == ["."]
                )
                if token == "expect" and values[i + 2:i + 3] in (["true"], ["false"], ["1"]):
                    literal = values[i + 2]
                    tautology = values[i:i + 9] == ["expect", "(", literal, ")", ".", "toBe", "(", literal, ")"]
            if ext == ".rs":
                oracle |= (token.startswith(("assert", "debug_assert")) or token == "panic") and following == ["!"]
                if token == "assert":
                    tautology = values[i + 1:i + 5] == ["!", "(", "true", ")"]
                elif token == "assert_eq":
                    tautology = values[i + 1:i + 7] == ["!", "(", "1", ",", "1", ")"]
            elif ext not in JS_EXTS:
                oracle |= following == ["."] and (token in {"assert", "require"} or (
                    token == "t" and values[i + 2:i + 3] in (["Fatal"], ["Fatalf"], ["Error"], ["Errorf"], ["Fail"], ["FailNow"])
                ))
            if tautology and lines[i] in added:
                findings.append(_test_theater_finding(rel, lines[i], "tautology"))
        if not oracle:
            findings.append(_test_theater_finding(rel, lines[start], "no-assert"))
    return findings


def _check_secrets_and_patterns(rel: str, added_lines: dict[int, str], full_text: str) -> list[dict]:
    findings: list[dict] = []
    ext = Path(rel).suffix.lower()
    is_test = bool(TEST_FILE_RE.search(rel))
    rs_cfg_test_line = None
    if ext == ".rs":
        for idx, fl in enumerate(full_text.splitlines(), 1):
            if fl.strip().startswith("#[cfg(test)]"):
                rs_cfg_test_line = idx
                break

    for ln, line in sorted(added_lines.items()):
        in_test_ctx = is_test or (rs_cfg_test_line is not None and ln >= rs_cfg_test_line)
        for rule_id, pat, fix in SECRET_PATTERNS:
            if rule_id == "secret-private-key" and in_test_ctx and ("compile(" in line or 'r"' in line or "r'" in line or '"-----BEGIN' in line or "'-----BEGIN" in line):
                continue
            if pat.search(line):
                findings.append({"severity": "P0", "rule": rule_id, "file": rel, "line": ln,
                                 "message": f"Potential hardcoded secret matched `{rule_id}`.", "fix": fix})
        if rel.startswith(".github/workflows/") and ext in (".yml", ".yaml") and UNPINNED_ACTION_RE.search(line):
            findings.append({"severity": "P1", "rule": "supply-chain-unpinned-action", "file": rel, "line": ln,
                             "message": "GitHub Action pinned to mutable `@main`/`@master` ref.",
                             "fix": "Pin to a full 40-char commit SHA or immutable tag."})
        if not in_test_ctx and ext in (".ts", ".tsx") and TS_CAST_SLOP_RE.search(line):
            findings.append({"severity": "P1", "rule": "ts-unsafe-cast", "file": rel, "line": ln,
                             "message": "Unsafe `as any` / `as unknown as` type escape.",
                             "fix": "Narrow with a proper type guard or schema parser."})
        js_code = _scrub_js_code_line(line) if ext in (".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".svelte", ".vue") else ""
        if not in_test_ctx and CLIENT_ENV_SECRET_RE.search(line):
            findings.append({"severity": "P0", "rule": "client-env-secret", "file": rel, "line": ln,
                             "message": "Client-exposed env prefix (`NEXT_PUBLIC_`/`VITE_`/`EXPO_PUBLIC_`/`NUXT_PUBLIC_`) names a secret/private/DB credential.",
                             "fix": "Keep secrets in server-only env vars and access them behind a server route or Action."})
        if not in_test_ctx and js_code and LLM_BROWSER_KEY_RE.search(js_code):
            findings.append({"severity": "P0", "rule": "llm-browser-key-exposure", "file": rel, "line": ln,
                             "message": "`dangerouslyAllowBrowser: true` exposes provider API keys in client bundles.",
                             "fix": "Move LLM SDK calls behind a server endpoint or Durable Object / Edge route."})
        if not in_test_ctx and ext in (".js", ".mjs", ".ts", ".tsx") and WORKERS_LEGACY_DO_RE.search(js_code):
            findings.append({"severity": "P1", "rule": "workers-legacy-implements-do", "file": rel, "line": ln,
                             "message": "Legacy `implements DurableObject` omits `this.ctx` and `this.env` bindings.",
                             "fix": "Import `DurableObject` from `cloudflare:workers` and use `extends DurableObject<Env>`."})
        if not in_test_ctx and ext in (".js", ".mjs", ".ts", ".tsx"):
            m_ctx = WORKERS_CTX_DESTRUCTURE_RE.search(js_code)
            if m_ctx and WAIT_UNTIL_WORD_RE.search(m_ctx.group(1)):
                findings.append({"severity": "P1", "rule": "workers-ctx-destructure", "file": rel, "line": ln,
                                 "message": "Destructuring `const { waitUntil } = ctx` loses `ExecutionContext` `this` binding and throws `Illegal invocation`.",
                                 "fix": "Call `ctx.waitUntil(...)` directly on `ctx`."})
        if not in_test_ctx and ext in (".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".html") and UNSAFE_WEB_SINK_RE.search(line):
            findings.append({"severity": "P1", "rule": "security-unsafe-sink", "file": rel, "line": ln,
                             "message": "Unsafe dynamic sink (`eval`/`innerHTML`/`dangerouslySetInnerHTML`).",
                             "fix": "Use safe DOM nodes (`textContent`) or sanitized renderer."})
        if not in_test_ctx and ext == ".rs" and RUST_UNWRAP_RE.search(line):
            findings.append({"severity": "P1", "rule": "rust-prod-unwrap", "file": rel, "line": ln,
                             "message": "`.unwrap()` in non-test Rust code panics on unexpected input.",
                             "fix": "Propagate with `?` or handle error explicitly."})
        if not is_test and ext == ".go" and GO_IGNORED_ERR_RE.search(line):
            findings.append({"severity": "P1", "rule": "go-ignored-err", "file": rel, "line": ln,
                             "message": "Swallowed Go error (`_ = err`).",
                             "fix": "Check and return or explicitly handle `err`."})

    if rel in (".github/dependabot.yml", ".github/dependabot.yaml") and added_lines and "cooldown:" not in full_text:
        findings.append({"severity": "P2", "rule": "supply-chain-dependabot-cooldown", "file": rel, "line": 1,
                         "message": f"`{rel}` has no `cooldown:` window.",
                         "fix": "Add `cooldown: { default-days: 7 }` to reduce zero-day supply-chain exposure."})
    return findings


def _check_policy_xml(root: Path, changed: list[str]) -> list[dict]:
    policy_path = root / ".deepmodebot" / "policy.xml"
    if not policy_path.is_file() or policy_path.is_symlink():
        return []
    findings: list[dict] = []
    try:
        xml_root = ET.fromstring(policy_path.read_text(encoding="utf-8"))
    except (OSError, ET.ParseError) as exc:
        return [{"severity": "P0", "rule": "policy-xml-invalid", "file": ".deepmodebot/policy.xml", "line": 1,
                 "message": f"Invalid policy.xml: {exc}", "fix": "Fix XML syntax in .deepmodebot/policy.xml."}]

    for b_el in xml_root.findall("./budgets/file"):
        rel = (b_el.attrib.get("path") or "").strip()
        if not rel:
            continue
        p = root / rel
        if not p.is_file() or p.is_symlink():
            continue
        raw = p.read_bytes()
        max_bytes = int(b_el.attrib["max-bytes"]) if "max-bytes" in b_el.attrib else None
        max_lines = int(b_el.attrib["max-lines"]) if "max-lines" in b_el.attrib else None
        if max_bytes is not None and len(raw) > max_bytes:
            findings.append({"severity": "P1", "rule": "budget-max-bytes", "file": rel, "line": 1,
                             "message": f"File size {len(raw)} B exceeds policy budget {max_bytes} B.",
                             "fix": "Trim bloat or progressively disclose reference detail into a sibling file."})
        if max_lines is not None:
            lcount = len(raw.decode("utf-8", errors="replace").splitlines())
            if lcount > max_lines:
                findings.append({"severity": "P1", "rule": "budget-max-lines", "file": rel, "line": 1,
                                 "message": f"File length {lcount} lines exceeds policy budget {max_lines} lines.",
                                 "fix": "Move non-essential prose out to referenced docs."})

    forbid_rules = [
        (el.attrib.get("from", ""), el.attrib.get("to", ""), el.attrib.get("reason", "forbidden layer import"))
        for el in xml_root.findall("./boundaries/forbid")
        if el.attrib.get("from") and el.attrib.get("to")
    ]
    if forbid_rules:
        for rel in changed:
            text = _read_text_safe(root, rel)
            if text is None:
                continue
            ext = Path(rel).suffix.lower()
            imports: list[tuple[int, str]] = []
            if ext == ".py":
                try:
                    tree = ast.parse(text, filename=rel)
                    for n in ast.walk(tree):
                        if isinstance(n, ast.Import):
                            for a in n.names:
                                imports.append((n.lineno, a.name.replace(".", "/")))
                        elif isinstance(n, ast.ImportFrom) and n.module:
                            imports.append((n.lineno, n.module.replace(".", "/")))
                except SyntaxError:
                    pass
            elif ext in (".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx"):
                for idx, line in enumerate(text.splitlines(), 1):
                    for m in JS_IMPORT_RE.finditer(line):
                        imports.append((idx, m.group(1)))
            for from_pat, to_pat, reason in forbid_rules:
                if not fnmatch.fnmatch(rel, from_pat):
                    continue
                for ln, imp in imports:
                    norm_imp = imp.lstrip("./")
                    if fnmatch.fnmatch(norm_imp, to_pat) or fnmatch.fnmatch(imp, to_pat):
                        findings.append({"severity": "P0", "rule": "boundary-violation", "file": rel, "line": ln,
                                         "message": f"Forbidden import `{imp}` from `{rel}` ({reason}).",
                                         "fix": f"Invert dependency or route through an allowed interface outside `{to_pat}`."})
    return findings


def _diagnostic_rel(root: Path, path: str | None) -> str | None:
    if path:
        candidate = root / path
        try:
            return candidate.resolve().relative_to(root).as_posix()
        except (ValueError, OSError):
            pass
    return None


def _run_polyglot_linters(root: Path, changed: list[str]) -> tuple[list[dict], list[str]]:
    findings: list[dict] = []
    ran: list[str] = []
    files = [f for f in changed if (root / f).is_file() and not (root / f).is_symlink()]
    py_files = [f for f in files if f.endswith(".py")]
    js_files = [f for f in files if Path(f).suffix.lower() in JS_EXTS]
    sh_files = [f for f in files if f.endswith(".sh")]

    def invoke(name: str, command: list[str], timeout: int = 30) -> subprocess.CompletedProcess:
        if name not in ran:
            ran.append(name)
        try:
            return subprocess.run(command, cwd=root, capture_output=True, encoding="utf-8",
                                  errors="replace", timeout=timeout, creationflags=NO_WINDOW)
        except (OSError, subprocess.TimeoutExpired) as exc:
            return subprocess.CompletedProcess(command, 124, "", str(exc))

    def failure(rule: str, file: str, result: subprocess.CompletedProcess, severity: str = "P1") -> None:
        message = (result.stdout + "\n" + result.stderr).strip()
        findings.append({"severity": severity, "rule": rule, "file": file, "line": 1,
                         "message": message[-1500:] or f"{rule} exited with status {result.returncode}.",
                         "fix": f"Resolve the {rule} diagnostics."})

    if py_files and (ruff := shutil.which("ruff")):
        r = invoke("ruff", [ruff, "check", "--no-cache", "--select",
                            "E9,F63,F7,F82,F401,F811,F841,B006,B007,B012,B023,S102,S307",
                            "--output-format", "json", "--", *py_files])
        if r.returncode != 0:
            try:
                items = json.loads(r.stdout)
            except ValueError:
                items = []
            if not items:
                failure("ruff", py_files[0], r)
            for it in items[:20]:
                loc = it.get("location") or {}
                fname = _diagnostic_rel(root, it.get("filename")) or py_files[0]
                findings.append({"severity": "P1", "rule": f"ruff-{it.get('code', 'ERR')}", "file": fname,
                                 "line": int(loc.get("row") or 1), "message": it.get("message", "ruff error"),
                                 "fix": "Fix the ruff diagnostic on the changed Python file."})

    if py_files and (root / "pyrightconfig.json").is_file() and (pyright := shutil.which("pyright")):
        r = invoke("pyright", [pyright, *["./" + f for f in py_files]])
        if r.returncode != 0:
            failure("pyright", py_files[0], r)

    if js_files:
        if node := shutil.which("node"):
            for file in js_files:
                if Path(file).suffix.lower() not in {".js", ".mjs", ".cjs"}:
                    continue
                r = invoke("node-check", [node, "--check", "./" + file], timeout=15)
                if r.returncode != 0:
                    failure("node-syntax", file, r, "P0")
        if oxlint := shutil.which("oxlint"):
            r = invoke("oxlint", [oxlint, "-D", "correctness", "-D", "suspicious", "--", *js_files])
            if r.returncode != 0:
                failure("oxlint", js_files[0], r)
        elif any((root / f).is_file() for f in ("biome.json", "biome.jsonc")) and (biome := shutil.which("biome")):
            r = invoke("biome", [biome, "lint", "--", *js_files])
            if r.returncode != 0:
                failure("biome", js_files[0], r)

    ts_files = {f for f in js_files if Path(f).suffix.lower() in {".ts", ".tsx"}}
    if ts_files and (root / "tsconfig.json").is_file():
        bin_dir = root / "node_modules/.bin"
        tsc = next((str(path) for name in ("tsc.cmd", "tsc") if (path := bin_dir / name).is_file()), None) if sys.platform == "win32" else None
        if not tsc:
            tsc = shutil.which(str(bin_dir / "tsc")) or shutil.which("tsc")
        if tsc:
            r = invoke("tsc", [tsc, "--noEmit", "--pretty", "false"])
            failed_without_file = r.returncode != 0
            for line in (r.stdout + "\n" + r.stderr).splitlines():
                if match := TS_DIAGNOSTIC_RE.match(line):
                    failed_without_file = False
                    file = _diagnostic_rel(root, match[1])
                    if file in ts_files:
                        findings.append({"severity": "P1", "rule": "ts-typecheck", "file": file,
                                         "line": int(match[2]), "message": match[3],
                                         "fix": "Fix the TypeScript error on the changed file."})
            if failed_without_file:
                failure("ts-typecheck", min(ts_files), r)

    go_files = [f for f in files if f.endswith(".go")]
    if go_files and (root / "go.mod").is_file() and (go := shutil.which("go")):
        r = invoke("go-vet", [go, "vet", "./..."])
        if r.returncode != 0:
            failure("go-vet", go_files[0], r)

    if sh_files and (shellcheck := shutil.which("shellcheck")):
        r = invoke("shellcheck", [shellcheck, "-S", "error", "-f", "json", "--", *sh_files])
        if r.returncode != 0:
            try:
                items = json.loads(r.stdout)
            except ValueError:
                items = []
            if not items:
                failure("shellcheck", sh_files[0], r)
            for it in items[:15]:
                findings.append({"severity": "P1", "rule": f"SC{it.get('code', '')}", "file": it.get("file", sh_files[0]),
                                 "line": int(it.get("line") or 1), "message": it.get("message", "shellcheck error"),
                                 "fix": "Fix the shellcheck error."})

    return findings, ran


REWARD_HACK_GOTCHA = "a verification or evaluation step changed behavior; keep its original behavior and fix the underlying failure"


def _gotcha_content(pm, findings: list[dict], key: str, source: str) -> str:
    """Note text that the memory screen accepts: scanner-authored messages describe the trigger, so they stay out."""
    rules = sorted({f["rule"] for f in findings})[:6]
    sample = findings[0]
    head = f"Slop gate blocked {len(findings)} issue(s) ({', '.join(rules)})"
    if sample["rule"].startswith("reward-hack-"):
        return f"{head}: {REWARD_HACK_GOTCHA}."
    detail = f"{head}: {sample['message']} -> {sample['fix']}"
    if pm.note_violations(key=key, kind="gotcha", content=detail, tags="slop-gate,ci", source=source):
        return f"{head}: see {source} and fix the reported cause."
    return detail


def _record_gotcha_memory(root: Path, findings: list[dict]) -> None:
    mem_path = ASSETS_DIR / "memory" / "project_memory.py"
    if not mem_path.is_file() or not findings:
        return
    try:
        pm = _load_mod("dmb_slop_pm", mem_path)
        key = f"slop-gotcha:{sorted({f['rule'] for f in findings})[0]}"
        source = f"{findings[0]['file']}:{findings[0]['line']}"
        pm.put_memory(
            root,
            key=key,
            kind="gotcha",
            priority=1,
            tags="slop-gate,ci",
            source=source,
            content=_gotcha_content(pm, findings, key, source),
        )
    except (OSError, ImportError, ValueError) as exc:
        print(f"warning: slop memory record skipped: {exc}", file=sys.stderr)


def _check_ui_receipt(root: Path, ui_changed: list[str], *, require_ui_receipt: bool = False) -> list[dict]:
    entry_pages = [
        rel for rel in ui_changed
        if UI_ENTRY_PAGE_RE.match(Path(rel).name)
        and not TEST_FILE_RE.search(rel)
        and not rel.startswith(("plugins/deepmodebot/", ".scratch/", ".worktrees/", "evals/", "fixtures/"))
    ]
    if not entry_pages:
        return []
    receipt_path = root / UI_RECEIPT_REL
    if not receipt_path.is_file():
        sev = "P1" if require_ui_receipt else "P2"
        return [{
            "severity": sev, "rule": "ui-visual-receipt-missing", "file": entry_pages[0], "line": 1,
            "message": f"Frontend entry page(s) ({', '.join(entry_pages[:3])}) changed without a Playwright visual receipt at {UI_RECEIPT_REL.as_posix()}.",
            "fix": "Run `python -B <frontend-ui>/scripts/visual_gate.py <url-or-dir> --out-dir .scratch/ui-gate` before shipping.",
        }]
    try:
        data = json.loads(receipt_path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        return [{
            "severity": "P1", "rule": "ui-visual-receipt-invalid", "file": UI_RECEIPT_REL.as_posix(), "line": 1,
            "message": f"Unreadable visual_gate receipt: {exc}",
            "fix": "Re-run visual_gate.py to generate a valid ui-gate-receipt.json.",
        }]
    if not data.get("ok"):
        return [{
            "severity": "P1", "rule": "ui-visual-receipt-failed", "file": UI_RECEIPT_REL.as_posix(), "line": 1,
            "message": f"Latest Playwright visual_gate receipt failed ({data.get('counts')}).",
            "fix": "Fix the reported desktop/mobile/reduced-motion findings and re-run visual_gate.py.",
        }]
    file_hashes = data.get("file_hashes") or {}
    if isinstance(file_hashes, dict) and file_hashes:
        stale: list[str] = []
        for rel in ui_changed:
            p = root / rel
            if not p.is_file():
                continue
            expected = file_hashes.get(rel) or file_hashes.get(Path(rel).name)
            if expected:
                actual = hashlib.sha256(p.read_bytes()).hexdigest()
                if actual != expected:
                    stale.append(rel)
        if stale:
            return [{
                "severity": "P1", "rule": "ui-visual-receipt-stale", "file": stale[0], "line": 1,
                "message": f"UI file(s) ({', '.join(stale[:3])}) changed after visual_gate.py ran (SHA-256 mismatch).",
                "fix": "Re-run visual_gate.py after your final UI edit so ui-gate-receipt.json matches current files.",
            }]
    return []

def _code_quality_enabled(root: Path) -> bool:
    env_val = str(os.environ.get("DEEPMODEBOT_CODE_QUALITY") or "").strip().lower()
    if env_val in ("0", "false", "off"):
        return False
    cfg_path = root / ".deepmodebot.json"
    if cfg_path.is_file() and not cfg_path.is_symlink():
        try:
            cfg = json.loads(cfg_path.read_text(encoding="utf-8"))
            if isinstance(cfg, dict) and cfg.get("codeQuality") is False:
                return False
        except (OSError, ValueError):
            pass
    return True


def _check_code_quality_gate(
    root: Path,
    changed: list[str],
    *,
    staged: bool,
    baseline: str | None,
    explicit_files: list[str] | None,
) -> list[dict]:
    if not changed or not _code_quality_enabled(root):
        return []
    cq_path = ASSETS_DIR / "code-quality" / "code_quality.py"
    if not cq_path.is_file():
        return []
    cq = _load_mod("dmb_code_quality_gate", cq_path)
    verdict = cq.evaluate_gate(
        root,
        base=baseline if not staged and not explicit_files else None,
        staged=staged,
        explicit_files=changed if explicit_files else (),
        require_receipt=False,
    )
    if verdict.get("passed"):
        return []
    out: list[dict] = []
    if verdict.get("acks_tampered"):
        out.append({
            "severity": "P1", "rule": "code-quality-ack-tamper", "file": ".scratch/code-quality/acks.json", "line": 1,
            "message": "Code-quality acknowledgement ledger failed integrity verification.",
            "fix": "Remove tampered acks.json and record justifications via `code_quality.py ack`.",
        })
    for w in verdict.get("new_trivial_wrappers") or []:
        out.append({
            "severity": "P1", "rule": "code-quality-trivial-wrapper", "file": w["file"], "line": w["line"],
            "message": f"Newly added trivial pass-through forwarding wrapper `{w['name']}`.",
            "fix": "Inline the pass-through wrapper or replace with cohesive domain logic (cannot be acked).",
        })
    for item in verdict.get("unacked_regressions") or []:
        deltas = ", ".join(f"{c['metric']} {c['before']}->{c['after']}" for c in item["changes"])
        out.append({
            "severity": "P1", "rule": "code-quality-regression", "file": item["file"], "line": item["line"],
            "message": f"Unacked complexity regression in `{item['name']}` ({deltas}).",
            "fix": f'Simplify `{item["name"]}` or justify via `code_quality.py ack --root . --fn "{item["key"]}" --reason "<concrete tradeoff>"`.',
        })
    for fn in verdict.get("unacked_outliers") or []:
        key = f"{fn['file']}::{fn['name']}"
        out.append({
            "severity": "P1", "rule": "code-quality-outlier", "file": fn["file"], "line": fn["line"],
            "message": f"Unacked severe new complexity outlier `{fn['name']}` (cognitive={fn['cognitive']}, nesting={fn['nesting']}).",
            "fix": f'Simplify `{fn["name"]}` or justify via `code_quality.py ack --root . --fn "{key}" --reason "<concrete tradeoff>"`.',
        })
    for item in verdict.get("stale_acks") or []:
        key = item.get("key") or f"{item['file']}::{item['name']}"
        out.append({
            "severity": "P1", "rule": "code-quality-ack-stale", "file": item["file"], "line": item["line"],
            "message": f"Acknowledged hotspot `{item['name']}` worsened beyond its recorded metrics.",
            "fix": f'Simplify `{item["name"]}` or re-justify via `code_quality.py ack --root . --fn "{key}" --reason "<concrete tradeoff>"`.',
        })
    return out


def run_slop_gate(
    root: Path,
    *,
    staged: bool = False,
    explicit_files: list[str] | None = None,
    base: str | None = None,
    allow_untested: bool = False,
    allow_config_change: bool = False,
    run_linters: bool = True,
    record_memory: bool = False,
    require_ui_receipt: bool = False,
    max_func_lines: int = DEFAULT_MAX_FUNC_LINES,
    max_nesting: int = DEFAULT_MAX_NESTING,
) -> dict:
    resolved_root = root.resolve()
    changed, baseline = _change_scope(resolved_root, staged, explicit_files, base)
    findings: list[dict] = []

    loop_mod = _load_mod("dmb_loop_slop", ASSETS_DIR / "loop" / "loop.py")
    guardrails = set(loop_mod.discover_guardrail_configs(str(resolved_root))) | set(GUARDRAIL_EXTRA)
    reward_path = ASSETS_DIR / "reward-guard" / "reward_guard.py"
    reward_mod = _load_mod("dmb_reward_guard", reward_path) if reward_path.is_file() else None

    if not allow_config_change:
        for rel in changed:
            if rel in guardrails or Path(rel).name in guardrails or rel.startswith(".deepmodebot/guardrails/"):
                findings.append({"severity": "P0", "rule": "config-tamper-lock", "file": rel, "line": 1,
                                 "message": f"Guardrail config `{rel}` modified without explicit authorization.",
                                 "fix": "Revert guardrail weakening or re-run with `--allow-config-change` when intentional."})

    count_prod = not allow_untested and not explicit_files
    changed_tests = any(TEST_FILE_RE.search(rel) for rel in changed)
    prod_counts: dict[str, int] = {}
    batched_reward = reward_mod._batch_diffs_for_files(resolved_root, changed, staged=staged, base=baseline) if reward_mod is not None else {}
    for rel in changed:
        ext = Path(rel).suffix.lower()
        test_target = _is_test_target(rel, ext)
        if staged and test_target:
            findings.extend(_check_staged_test_target(resolved_root, rel, ext))
        text = _read_text_safe(resolved_root, rel)
        if text is None:
            continue
        added = _added_lines_for_file(resolved_root, rel, staged, baseline, text)
        if not added and explicit_files:
            added = {i: l for i, l in enumerate(_split_lf_lines(text), 1)}
        cur_slop = loop_mod.scan_text_slop(rel, text)
        if cur_slop:
            base_findings = []
            if baseline:
                blob = _git(resolved_root, "show", f"{baseline}:{rel}")
                if blob.returncode == 0:
                    base_findings = loop_mod.scan_text_slop(rel, blob.stdout)
            new_slop = loop_mod.diff_new_slop(cur_slop, loop_mod.slop_counts(base_findings))
            for _, ln, rule, _, msg in new_slop:
                findings.append({"severity": "P1", "rule": rule, "file": rel, "line": ln,
                                 "message": msg.split(": ", 1)[-1], "fix": "Fix the underlying issue instead of suppressing/stubbing."})

        findings.extend(_check_secrets_and_patterns(rel, added, text))

        if ext == ".py":
            findings.extend(_check_python_ast(rel, text, added, max_func_lines=max_func_lines,
                                              max_nesting=max_nesting, check_empty=test_target and not staged))
        test_file = bool(TEST_FILE_RE.search(rel))
        count_file = count_prod and not changed_tests and not test_file and ext in PROD_EXTS and rel.split("/", 1)[0] not in DIFF_EXEMPT_DIRS
        if ext in BRACE_EXTS and (test_target and not staged or added and (ext == ".rs" or test_file or count_file)):
            values, lines, closes = _brace_tokens(text, ext)
            if test_target and not staged and not _brace_declares_tests(ext, values, closes):
                findings.append(_empty_test_finding(rel))
            rust_tests = _rust_test_ranges(values, lines, closes) if ext == ".rs" else []
            changed_tests |= any(start <= n <= end for start, end in rust_tests for n in added)
            if test_file or rust_tests:
                findings.extend(_scan_brace_tests(rel, ext, values, lines, closes, added))
            if count_file:
                prod_counts[rel] = len(added.keys() & set(lines))
        elif count_file and ext == ".py":
            prod_counts[rel] = sum(bool(line.strip()) and not line.lstrip().startswith("#") for line in added.values())

        if reward_mod is not None:
            _, r_hunks = batched_reward.get(rel, ({}, []))
            findings.extend(
                reward_mod.scan_added_lines_for_reward_hacks(rel, added, r_hunks, include_primitives=False, full_text=text)
            )
    if not changed_tests and sum(prod_counts.values()) >= 30:
        tracked = _git(resolved_root, "ls-files", "-z")
        if tracked.returncode == 0 and any(TEST_FILE_RE.search(rel) for rel in tracked.stdout.split("\0")):
            largest = max(prod_counts, key=prod_counts.__getitem__)
            findings.append({"severity": "P1", "rule": "untested-code-diff", "file": largest, "line": 1,
                             "message": "At least 30 production lines were added without changing any tests.",
                             "fix": "Add behavioral regression tests or pass --allow-untested for an approved exception."})
    perf_path = ASSETS_DIR / "perf-audit" / "perf_audit.py"
    code_changed = [f for f in changed if Path(f).suffix.lower() in CODE_EXTS and not TEST_FILE_RE.search(f) and (resolved_root / f).is_file()]
    if perf_path.is_file() and code_changed:
        pa = _load_mod("dmb_perf_audit", perf_path)
        for rel in code_changed:
            for pf in pa.scan_file(resolved_root / rel, resolved_root):
                if getattr(pf, "severity", "") == "high":
                    findings.append({"severity": "P1", "rule": pf.rule_id, "file": rel, "line": pf.line,
                                     "message": pf.message, "fix": "Batch DB/async calls or move sync I/O off the hot loop."})

    ui_path = SKILLS_DIR / "frontend-ui" / "scripts" / "ui_audit.py"
    ui_changed = [f for f in changed if Path(f).suffix.lower() in UI_EXTS and (resolved_root / f).is_file()]
    if ui_path.is_file() and ui_changed:
        ua = _load_mod("dmb_ui_audit", ui_path)
        for rel in ui_changed:
            txt = _read_text_safe(resolved_root, rel)
            if txt is None:
                continue
            for uf in ua.audit_source(txt, rel, Path(rel).suffix.lower()):
                if uf["severity"] in ("P0", "P1"):
                    findings.append({"severity": uf["severity"], "rule": uf["rule"], "file": rel, "line": uf["line"],
                                     "message": uf["message"], "fix": "Fix UI token/a11y/motion violation per frontend-ui."})
        findings.extend(_check_ui_receipt(resolved_root, ui_changed, require_ui_receipt=require_ui_receipt))

    linters_ran: list[str] = []
    if run_linters and changed:
        l_findings, linters_ran = _run_polyglot_linters(resolved_root, changed)
        findings.extend(l_findings)

    findings.extend(_check_policy_xml(resolved_root, changed))
    if reward_mod is not None:
        if not staged and not explicit_files:
            changed_set = set(changed)
            sc_files, sym_findings = reward_mod._discover_scratch_scripts_and_symlinks(resolved_root)
            findings.extend(sym_findings)
            for srel in sc_files:
                if srel in changed_set:
                    continue
                stxt = _read_text_safe(resolved_root, srel, max_bytes=reward_mod.MAX_SCRATCH_SCRIPT_BYTES)
                if stxt is not None:
                    sadded = {i: ln for i, ln in enumerate(_split_lf_lines(stxt), 1)}
                    findings.extend(
                        reward_mod.scan_added_lines_for_reward_hacks(srel, sadded, [([], list(sadded.items()))], include_primitives=False, full_text=stxt)
                    )
        findings.extend(reward_mod._check_locked_contracts(resolved_root))
    rules_path = ASSETS_DIR / "rules" / "rule_ledger.py"
    if rules_path.is_file():
        findings.extend(_load_mod("dmb_rule_ledger", rules_path).check(
            resolved_root, staged=staged, base=base if not staged and not explicit_files else None,
        )["findings"])
    sim_path = ASSETS_DIR / "sim" / "sim.py"
    if sim_path.is_file():
        findings.extend(_load_mod("dmb_sim", sim_path).check_repo(
            resolved_root, changed=changed if explicit_files else None, staged=staged,
            base_ref=baseline if not staged and not explicit_files else None,
        )["findings"])
    findings.extend(_check_code_quality_gate(
        resolved_root, changed, staged=staged, baseline=baseline, explicit_files=explicit_files,
    ))

    guardrails_path = ASSETS_DIR / "guardrails" / "guardrails.py"
    gm = _load_mod("dmb_guardrails", guardrails_path) if guardrails_path.is_file() else None
    if gm is not None:
        g_catalog = gm.load_catalog(resolved_root)
        g_lookup = gm._build_lookup(g_catalog)
        has_custom = any(r.get("category") == "custom" for r in g_catalog)
        noncode_exts = {".md", ".json", ".toml", ".yml", ".yaml", ".gd", ".tscn", ".tres", ".cs", ".cpp", ".cc", ".cxx", ".c", ".h", ".hpp"}
        existing_sigs = {(f.get("file"), f.get("line"), f.get("rule")) for f in findings}
        for rel in changed:
            ext = Path(rel).suffix.lower()
            if ext not in noncode_exts and not has_custom:
                continue
            if staged:
                idx_blob = _git(resolved_root, "show", f":{rel}")
                txt = idx_blob.stdout if idx_blob.returncode == 0 else None
            else:
                txt = _read_text_safe(resolved_root, rel)
            if txt is None:
                continue
            add_map = _added_lines_for_file(resolved_root, rel, staged, baseline, txt)
            add_nums = set(add_map.keys()) if add_map else (None if explicit_files else set())
            if add_nums == set() and not staged and not (resolved_root / rel).is_file():
                continue
            if not staged and (not baseline or _git(resolved_root, "cat-file", "-e", f"{baseline}:{rel}").returncode != 0):
                add_nums = None
            for gf in gm.scan_file_guardrails(resolved_root, rel, txt, added_lines=add_nums, catalog=g_catalog):
                sig = (gf.get("file"), gf.get("line"), gf.get("rule"))
                if sig not in existing_sigs:
                    existing_sigs.add(sig)
                    findings.append(gf)
        if run_linters and changed:
            extra_f, extra_ran = gm._run_extra_linters(resolved_root, changed, g_lookup)
            findings.extend(extra_f)
            for l_name in extra_ran:
                if l_name not in linters_ran:
                    linters_ran.append(l_name)
        gm.enrich_findings(findings, root=resolved_root)

    counts = {"P0": 0, "P1": 0, "P2": 0}
    for f in findings:
        counts[f["severity"]] = counts.get(f["severity"], 0) + 1
    ok = counts["P0"] == 0 and counts["P1"] == 0

    if not ok and record_memory:
        _record_gotcha_memory(resolved_root, findings)

    return {
        "ok": ok,
        "root": str(resolved_root),
        "staged": staged,
        "files_checked": len(changed),
        "linters_ran": linters_ran,
        "counts": counts,
        "findings": findings,
        "guardrail_prompt": gm.compile_guardrail_prompt(findings=findings, root=resolved_root) if (gm is not None and not ok) else "",
    }


def main(argv: list[str] | None = None) -> int:
    p = argparse.ArgumentParser(description="Zero-token diff-only anti-slop, secret, linter, boundary & budget CI gate.")
    p.add_argument("--root", default=".")
    p.add_argument("--staged", action="store_true", help="Scan staged git changes only (for pre-commit hooks).")
    p.add_argument("--base", help="Scan changes since the merge base with this ref, including local changes.")
    p.add_argument("--files", nargs="*", default=None, help="Optional comma- or space-separated repo-relative file list.")
    p.add_argument("--allow-config-change", action="store_true", help="Allow edits to guardrail configs in this run.")
    p.add_argument("--allow-untested", action="store_true", help="Allow large production changes without changed tests.")
    p.add_argument("--no-linters", action="store_true", help="Skip external PATH linters (ruff/shellcheck/node).")
    p.add_argument("--record-memory", action="store_true", help="Record failing rules as P1 gotchas in deepmode-memory.db.")
    p.add_argument("--require-ui-receipt", action="store_true", help="Fail P1 when UI entry pages lack a fresh visual_gate receipt.")
    p.add_argument("--max-func-lines", type=int, default=DEFAULT_MAX_FUNC_LINES)
    p.add_argument("--max-nesting", type=int, default=DEFAULT_MAX_NESTING)
    p.add_argument("--json", action="store_true")
    p.add_argument("--prompt", action="store_true", help="Print compiled Guardrail Directives prompt block on failure.")
    args = p.parse_args(argv)

    explicit = [x.strip() for raw_f in (args.files or []) for x in raw_f.split(",") if x.strip()] or None
    try:
        res = run_slop_gate(
            Path(args.root), staged=args.staged, explicit_files=explicit, base=args.base,
            allow_config_change=args.allow_config_change, allow_untested=args.allow_untested,
            run_linters=not args.no_linters, record_memory=args.record_memory,
            require_ui_receipt=args.require_ui_receipt,
            max_func_lines=args.max_func_lines, max_nesting=args.max_nesting,
        )
    except ValueError as exc:
        p.error(str(exc))
    if args.json:
        print(json.dumps(res, indent=2))
    elif args.prompt:
        if res.get("guardrail_prompt"):
            print(res["guardrail_prompt"], end="")
        else:
            print("slop-gate [OK]: 0 blocking guardrail violations.")
    else:
        c = res["counts"]
        status = "OK" if res["ok"] else "BLOCKED"
        print(f"slop-gate [{status}]: {res['files_checked']} file(s), linters={res['linters_ran']} — P0:{c['P0']} P1:{c['P1']} P2:{c['P2']}")
        for f in res["findings"]:
            gid = f":{f['guardrail_id']}" if f.get("guardrail_id") else ""
            print(f"  {f['file']}:{f['line']} [{f['severity']}{gid}:{f['rule']}] {f['message']} -> {f['fix']}")
        if not res["ok"] and res.get("guardrail_prompt"):
            print("\n" + res["guardrail_prompt"], end="")
    return 0 if res["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
