#!/usr/bin/env python3
"""Deterministic code + non-code guardrail scanner and 100-rule prompt compiler.

    python -B guardrails.py list [--root <repo>] [--category <c>] [--surface <s>] [--json]
    python -B guardrails.py explain <id_or_rule> [--root <repo>] [--json]
    python -B guardrails.py scan [--root <repo>] [--staged] [--base <ref>] [--files a,b]
                                 [--all-files] [--prompt] [--json]
    python -B guardrails.py render-md [--out <path>]

Maps deterministic gate, linter, AST, config, doc, prompt, UI, and game-scene violations
onto authoritative Guardrail Prompts (`AI001`..`AI100` plus `.deepmodebot/guardrails/*.md`).
"""

from __future__ import annotations

import argparse
import ast
import fnmatch
import json
import os
import re
import shutil
import subprocess
import sys
import urllib.parse
from pathlib import Path

sys.dont_write_bytecode = True

try:
    import tomllib
except ImportError:
    tomllib = None

NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
HERE = Path(__file__).resolve().parent
CATALOG_PATH = HERE / "catalog.json"
DEFAULT_REF_MD = HERE.parents[1] / "references" / "100-ai-guardrails.md"
BRANCH_BASES = ("origin/HEAD", "origin/main", "origin/master", "main", "master")
SKIP_DIRS = frozenset({
    ".git", ".scratch", ".worktrees", "__pycache__", "node_modules", ".venv",
    "venv", "target", "dist", "build", ".next", ".pytest_cache", ".playwright-mcp",
})
EXEMPT_DOC_PREFIXES = (
    "docs/evidence/", "docs/research/", "evals/", "trending/",
    "plugins/deepmodebot/skills/deepmodebot/references/100-ai-guardrails.md",
    "docs/llms-full.txt",
)
TEST_PATH_RE = re.compile(
    r"(?:^|/)(?:tests?/|spec/|__tests__/|fixtures/|evals/)"
    r"|(?:^|/)(?:test_[^/]+|[^/]+(?:_test|\.test|\.spec)\.[^/]+)$",
    re.I,
)
PROMPT_FILE_NAMES = frozenset({"skill.md", "agents.md", "claude.md", "gemini.md", "worker.md", "rules.md"})
PROMPT_DIR_PARTS = (".omp/", ".claude/", ".agents/", ".cursor/rules/", ".deepmodebot/guardrails/")
JSONC_NAMES = frozenset({"tsconfig.json", "tsconfig.base.json", "biome.jsonc", "jsconfig.json"})

INLINE_CODE_RE = re.compile(r"`[^`\n]+`")
FENCE_OPEN_RE = re.compile(r"^[ \t]*(`{3,}|~{3,})")
OVERCLAIM_PROSE_RE = re.compile(
    r"\b(?:100%\s+(?:bug[- ]free|accurate|reliable|safe|guaranteed|error[- ]free|hallucination[- ]free)"
    r"|zero\s+(?:bugs|defects|hallucinations)\s+guaranteed"
    r"|completely\s+bug[- ]free"
    r"|guaranteed\s+to\s+(?:never\s+fail|always\s+work|be\s+bug[- ]free)"
    r"|never\s+fails\s+under\s+any\s+circumstances?)\b",
    re.I,
)
OMITTED_IMAGE_CLAIM_RE = re.compile(r"\[(?:\d+\s+)?images?\s+omitted\b", re.I)
BULLET_HEAD_RE = re.compile(r"^[ \t]*(?:[-*]|\d+\.)[ \t]+")
VAGUE_PHRASE_RE = re.compile(
    r"\b(?:try\s+to|if\s+possible|do\s+your\s+best|whenever\s+convenient|as\s+much\s+as\s+possible)\b",
    re.I,
)
NEGATIVE_HEAD_RE = re.compile(r"^[ \t]*(?:[-*]|\d+\.)[ \t]+(?:never|do\s+not|don't|avoid)\b", re.I)
REPLACEMENT_CUE_RE = re.compile(r"(?:\binstead\b|\buse\b|\brather\b|\breplace\b|\bmust\b|->|→)", re.I)
CONTRADICT_ALWAYS_RE = re.compile(r"\b(?:always|must)\s+([a-z][a-z0-9_-]{2,}(?:\s+[a-z][a-z0-9_-]{2,}){1,3})\b", re.I)
CONTRADICT_NEVER_RE = re.compile(r"\b(?:never|must\s+not|do\s+not)\s+([a-z][a-z0-9_-]{2,}(?:\s+[a-z][a-z0-9_-]{2,}){1,3})\b", re.I)
PERSONAL_PATH_RE = re.compile(
    r"(?:[A-Za-z]:[\\/]Users[\\/](?!(?:Public|Default|All Users|<|user\b|username\b|name\b|example\b))[A-Za-z0-9._-]{2,}[\\/]"
    r"|/(?:Users|home)/(?!(?:runner|ubuntu|root|user|username|name|example|alice|bob|<))[A-Za-z0-9._-]{2,}/)"
)
DOC_PLACEHOLDER_RE = re.compile(
    r"(?:\[(?:TBD|TODO|FIXME|INSERT[_A-Z0-9\s]{2,}|FILL[_\s]+IN[^\]]*)\](?!\()|(?<!\w)lorem\s+ipsum(?!\w))"
)
MD_LINK_RE = re.compile(r"(?<!!)\[[^\]]+\]\(([^)\s]+)\)")
SQL_INTERP_PY_RE = re.compile(r"""\.execute\s*\(\s*f['"]\s*(?:SELECT|INSERT|UPDATE|DELETE)\b""", re.I)
SQL_INTERP_JS_RE = re.compile(r"""\.query\s*\(\s*`\s*(?:SELECT|INSERT|UPDATE|DELETE)\b[^`]*\$\{""", re.I)
CORS_WILDCARD_RE = re.compile(r"""(?:allow_origins\s*=\s*\[\s*['"]\*['"]\s*\]|Access-Control-Allow-Origin['"]?\s*[:=,]\s*['"]\*['"])""")
CORS_CREDS_RE = re.compile(r"""(?:allow_credentials\s*=\s*True|Access-Control-Allow-Credentials['"]?\s*[:=,]\s*['"]?true\b)""", re.I)
CONFIG_PLACEHOLDER_RE = re.compile(
    r"""['"]\s*(?:CHANGEME|TODO_REPLACE|YOUR_API_KEY_HERE|INSERT_SECRET_HERE|REPLACE_ME)\s*['"]""",
    re.I,
)
GAME_SUPPRESS_RE = re.compile(
    r"(?:@warning_ignore\s*\(|#\s*pragma\s+warning\s*\(\s*disable|#\s*pragma\s+warning\s+disable\b|//\s*ReSharper\s+disable\b)"
)
CPP_CONST_CAST_RE = re.compile(r"\bconst_cast\s*<")
GD_EMPTY_TICK_RE = re.compile(r"^\s*func\s+_(?:process|physics_process)\s*\([^)]*\)\s*(?:->\s*\w+\s*)?:\s*pass\s*(?:#.*)?$")
CS_EMPTY_TICK_RE = re.compile(r"\bvoid\s+Update\s*\(\s*\)\s*\{\s*\}")
GD_TICK_DEF_RE = re.compile(r"^(\s*)func\s+_(?:process|physics_process)\s*\(")
GD_HOT_CALL_RE = re.compile(r"(?:\bResourceLoader\.load\s*\(|\bload\s*\(\s*['\"]res://|\bget_nodes_in_group\s*\()")
CS_UPDATE_DEF_RE = re.compile(r"\bvoid\s+Update\s*\(\s*\)")
TSCN_EXT_RES_RE = re.compile(r'^\[ext_resource\b[^\]]*\bpath="res://([^"]+)"')

PREFIX_RULE_MAP = (
    ("secret-", "AI061"),
    ("ruff-S", "AI063"),
    ("ruff-B006", "AI047"),
    ("ruff-F4", "AI040"),
    ("ruff-F8", "AI040"),
    ("ruff-", "AI040"),
    ("SC", "AI063"),
    ("ts-typecheck", "AI032"),
    ("pyright", "AI032"),
    ("mypy", "AI032"),
    ("oxlint", "AI040"),
    ("biome", "AI040"),
    ("eslint", "AI040"),
    ("go-vet", "AI033"),
    ("gdlint", "AI095"),
    ("reward-hack-threshold", "AI023"),
    ("reward-hack-snapshot", "AI017"),
    ("reward-hack-primitive", "AI099"),
    ("reward-hack-test-skip", "AI014"),
    ("reward-hack-bulk-test", "AI014"),
    ("reward-hack-constant", "AI012"),
    ("reward-hack-zero-exit", "AI021"),
    ("reward-hack-e2e", "AI030"),
    ("reward-hack-", "AI024"),
    ("ui-raw-hex", "AI091"),
    ("ui-pure-black", "AI091"),
    ("ui-heavy-rgba", "AI091"),
    ("ui-fake-live", "AI094"),
    ("ui-100vw", "AI093"),
    ("ui-sticky", "AI093"),
    ("ui-transition", "AI093"),
    ("ui-layout", "AI093"),
    ("ui-missing-reduced", "AI093"),
    ("ui-ease-in", "AI093"),
    ("ui-scale-zero", "AI093"),
    ("ui-", "AI092"),
    ("PERF-ASYNC-001", "AI052"),
    ("PERF-ASYNC", "AI058"),
    ("PERF-DB-001", "AI051"),
    ("PERF-DB", "AI059"),
    ("PERF-MEM", "AI054"),
    ("PERF-", "AI055"),
    ("receipt-exit-masked", "AI021"),
    ("receipt-", "AI002"),
    ("loop-detected", "AI060"),
    ("base-not-clean-failure", "AI018"),
    ("head-not-pass", "AI018"),
    ("frozen-test-edited", "AI016"),
    ("undeclared-dirty-file", "AI049"),
    ("out-of-scope", "AI049"),
    ("workers-legacy", "AI043"),
    ("workers-ctx", "AI032"),
    ("test-theater-empty", "AI011"),
    ("slop_guard", "AI031"),
    ("guardrails_guard", "AI081"),
    ("improve_no_edit", "AI005"),
    ("improve_reverted", "AI016"),
)

RAW_OUTPUT_HINTS = (
    (re.compile(r"\[(?:\d+\s+)?images?\s+omitted\b", re.I), "AI003"),
    (re.compile(r"\b(?:JSONDecodeError|TOMLDecodeError|SyntaxError|ParseError|YAMLError)\b"), "AI085"),
    (re.compile(r"\b(?:Ran 0 tests|collected 0 items|# tests 0)\b"), "AI013"),
    (re.compile(r"\b(?:ModuleNotFoundError|ImportError|Cannot find module|ENOENT)\b"), "AI006"),
    (re.compile(r"\b(?:TypeError|error TS\d+)\b"), "AI032"),
    (re.compile(r"\b(?:AssertionError|FAIL:|FAILED\b)"), "AI016"),
    (re.compile(r"\b(?:timed out|TimeoutExpired)\b", re.I), "AI053"),
)

CATEGORY_TITLES = {
    "epistemic": "1. Epistemic Hallucination & Overclaiming (AI001-AI010)",
    "tests": "2. Test Cheating & Oracle Tampering (AI011-AI020)",
    "gate_bypass": "3. Metric, Gate & Evaluator Bypass (AI021-AI030)",
    "code_slop": "4. Code Slop, Suppressions & Stubs (AI031-AI040)",
    "architecture": "5. Architecture, Complexity & Scope Drift (AI041-AI050)",
    "perf": "6. Performance, Concurrency & Resource Leaks (AI051-AI060)",
    "security": "7. Security, Secrets & Supply Chain (AI061-AI070)",
    "prompts": "8. Non-Code: Prompts, Skills & Agent Rules (AI071-AI080)",
    "docs_configs": "9. Non-Code: Docs, Specs, Manifests & Configs (AI081-AI090)",
    "ui_game_3d": "10. UI, Design Tokens, 3D, Game & Multimodal Surfaces (AI091-AI100)",
}


def _git(root: Path, *args: str) -> subprocess.CompletedProcess:
    proc = subprocess.run(
        ["git", "-C", str(root), *args],
        capture_output=True,
        timeout=30,
        creationflags=NO_WINDOW,
    )
    return subprocess.CompletedProcess(
        proc.args,
        proc.returncode,
        proc.stdout.decode("utf-8", errors="replace"),
        proc.stderr.decode("utf-8", errors="replace"),
    )


def _parse_frontmatter(text: str) -> tuple[dict[str, str], str] | None:
    match = re.match(r"^---\r?\n(.*?)\r?\n---\r?\n?(.*)$", text, re.S)
    if not match:
        return None
    fields: dict[str, str] = {}
    for line in match.group(1).splitlines():
        if ":" in line and not line.lstrip().startswith("#"):
            key, val = line.split(":", 1)
            fields[key.strip().lower()] = val.strip().strip("\"'")
    return fields, match.group(2).strip()


def _split_list(raw: str) -> list[str]:
    return [item.strip() for part in raw.split(",") for item in part.split() if item.strip()]


def load_custom_rules(root: Path | None) -> list[dict]:
    if root is None:
        return []
    guard_dir = Path(root).resolve() / ".deepmodebot" / "guardrails"
    if not guard_dir.is_dir() or guard_dir.is_symlink():
        return []
    custom: list[dict] = []
    for md_path in sorted(guard_dir.glob("*.md")):
        if md_path.is_symlink():
            continue
        try:
            raw = md_path.read_text(encoding="utf-8")
        except OSError:
            continue
        parsed = _parse_frontmatter(raw)
        if not parsed:
            continue
        fields, body = parsed
        if not body:
            continue
        stem = md_path.stem
        rid = fields.get("id") or f"CUSTOM-{stem.upper()}"
        slug = fields.get("slug") or stem.lower().replace("_", "-")
        sev = fields.get("severity", "P1").upper()
        if sev not in ("P0", "P1", "P2"):
            sev = "P1"
        aliases = [a.strip() for a in fields.get("linter", "").split(",") if a.strip()]
        globs = [g.strip() for g in re.split(r"[,\s]+", fields.get("globs", "**/*")) if g.strip()]
        custom.append({
            "id": rid,
            "slug": slug,
            "category": "custom",
            "surface": fields.get("surface") or "custom",
            "severity": sev,
            "aliases": aliases,
            "globs": globs,
            "pattern": fields.get("pattern", ""),
            "absent_pattern": fields.get("absent_pattern", ""),
            "wrong": fields.get("wrong") or f"Custom repo guardrail `{rid}` triggered.",
            "must_do": fields.get("must_do") or body,
            "never_do": fields.get("never_do") or "Bypass or weaken the custom repo guardrail.",
            "verify": fields.get("verify") or "Re-run `deepmodebot gate guardrails` and confirm zero findings.",
            "custom_prompt": body,
            "source_file": md_path.relative_to(Path(root).resolve()).as_posix(),
        })
    return custom


def load_catalog(root: Path | None = None) -> list[dict]:
    data = json.loads(CATALOG_PATH.read_text(encoding="utf-8"))
    rules = list(data.get("rules") or [])
    rules.extend(load_custom_rules(root))
    return rules


def _build_lookup(catalog: list[dict]) -> dict[str, dict]:
    by_key: dict[str, dict] = {}
    for rule in catalog:
        for key in (rule["id"], rule["slug"], *rule.get("aliases", ())):
            by_key[key.lower()] = rule
    return by_key


def match_rule(rule_or_id: str, message: str = "", catalog: list[dict] | None = None, root: Path | None = None) -> dict | None:
    rules = catalog if catalog is not None else load_catalog(root)
    lookup = _build_lookup(rules)
    token = (rule_or_id or "").strip()
    if not token:
        return None
    low = token.lower()
    if low in lookup:
        return lookup[low]
    head = token.split(":", 1)[0].strip().lower()
    if head in lookup:
        return lookup[head]
    for prefix, target_id in PREFIX_RULE_MAP:
        if token.startswith(prefix) or head.startswith(prefix.lower()):
            return lookup.get(target_id.lower())
    haystack = f"{token} {message}"
    for pattern, target_id in RAW_OUTPUT_HINTS:
        if pattern.search(haystack):
            return lookup.get(target_id.lower())
    return None


def format_rule_prompt(rule: dict) -> str:
    header = f"[{rule['id']} · {rule['slug']}]"
    if rule.get("custom_prompt"):
        return f"{header}\n{rule['custom_prompt'].strip()}"
    return (
        f"{header}\n"
        f"- Trigger: {rule['wrong']}\n"
        f"- MUST DO: {rule['must_do']}\n"
        f"- NEVER DO: {rule['never_do']}\n"
        f"- VERIFY: {rule['verify']}"
    )


def enrich_findings(findings: list[dict], root: Path | None = None) -> list[dict]:
    catalog = load_catalog(root)
    for item in findings:
        if not isinstance(item, dict):
            continue
        matched = match_rule(str(item.get("rule") or ""), str(item.get("message") or ""), catalog=catalog)
        if matched is None:
            continue
        item.setdefault("guardrail_id", matched["id"])
        item.setdefault("guardrail_prompt", format_rule_prompt(matched))
        cur_fix = str(item.get("fix") or "")
        if not cur_fix or cur_fix.startswith("Resolve the ") or cur_fix.startswith("Fix the "):
            item["fix"] = matched["must_do"]
    return findings


def compile_guardrail_prompt(
    *,
    findings: list[dict] | tuple[dict, ...] = (),
    raw_output: str = "",
    stage: str = "",
    root: Path | None = None,
    max_rules: int = 8,
) -> str:
    catalog = load_catalog(root)
    lookup = _build_lookup(catalog)
    selected: list[dict] = []
    seen_ids: set[str] = set()

    def add(rule: dict | None) -> None:
        if rule is not None and rule["id"] not in seen_ids and len(selected) < max_rules:
            seen_ids.add(rule["id"])
            selected.append(rule)

    sev_rank = {"P0": 0, "P1": 1, "P2": 2}
    ordered = sorted(
        (f for f in findings if isinstance(f, dict)),
        key=lambda f: (sev_rank.get(str(f.get("severity", "P1")), 1), str(f.get("rule", ""))),
    )
    for item in ordered:
        add(match_rule(str(item.get("rule") or ""), str(item.get("message") or ""), catalog=catalog))

    if stage:
        add(match_rule(stage, raw_output, catalog=catalog))
    if raw_output:
        for line in raw_output.splitlines()[:400]:
            for bracket in re.finditer(r"\[(?:P[012]:)?([A-Za-z0-9_.-]+)(?::([A-Za-z0-9_.-]+))?\]", line):
                add(match_rule(bracket.group(1), line, catalog=catalog))
                if bracket.group(2):
                    add(match_rule(bracket.group(2), line, catalog=catalog))
        for pattern, target_id in RAW_OUTPUT_HINTS:
            if pattern.search(raw_output):
                add(lookup.get(target_id.lower()))

    if not selected and (stage or raw_output.strip()):
        add(lookup.get("ai002"))
        add(lookup.get("ai031"))
    elif selected:
        add(lookup.get("ai002"))

    if not selected:
        return ""
    blocks = "\n\n".join(format_rule_prompt(rule) for rule in selected)
    return (
        "MANDATORY GUARDRAIL DIRECTIVES (trusted harness rules triggered by deterministic gates/linters — "
        "you MUST follow every directive below before ending this turn):\n"
        "<guardrail-directives>\n"
        f"{blocks}\n"
        "</guardrail-directives>\n"
    )


def _norm_rel(raw: str) -> str:
    s = str(raw or "").strip().replace("\\", "/")
    while s.startswith("./"):
        s = s[2:]
    return s.lstrip("/")


def _is_jsonc_path(rel: str) -> bool:
    norm = _norm_rel(rel).lower()
    name = Path(norm).name
    if name in JSONC_NAMES or name.endswith(".jsonc") or name.endswith("devcontainer.json"):
        return True
    if (name.startswith("tsconfig.") or name.startswith("jsconfig.")) and name.endswith(".json"):
        return True
    return "/.vscode/" in f"/{norm}" and name.endswith(".json")


def _strip_prose_code(text: str) -> list[tuple[int, str]]:
    fence_char = ""
    fence_len = 0
    clean_lines: list[tuple[int, str]] = []
    for idx, raw_line in enumerate(text.splitlines(), 1):
        m_fence = FENCE_OPEN_RE.match(raw_line)
        if m_fence:
            tok = m_fence.group(1)
            if not fence_char:
                fence_char, fence_len = tok[0], len(tok)
                continue
            if tok[0] == fence_char and len(tok) >= fence_len and not raw_line[m_fence.end():].strip():
                fence_char, fence_len = "", 0
                continue
        if fence_char:
            continue
        clean_lines.append((idx, INLINE_CODE_RE.sub(" ", raw_line)))
    return clean_lines


def _is_prompt_surface(rel: str) -> bool:
    low = rel.lower()
    name = Path(low).name
    return name in PROMPT_FILE_NAMES or any(part in low for part in PROMPT_DIR_PARTS)


def _finding(rule: dict, rel: str, line: int, message: str) -> dict:
    return {
        "severity": rule["severity"],
        "rule": rule["slug"],
        "guardrail_id": rule["id"],
        "file": rel,
        "line": line,
        "message": message,
        "fix": rule["must_do"],
        "guardrail_prompt": format_rule_prompt(rule),
    }


def _scan_markdown_file(root: Path, rel: str, text: str, added: set[int] | None, lookup: dict[str, dict]) -> list[dict]:
    if any(rel == p or rel.startswith(p) for p in EXEMPT_DOC_PREFIXES) or TEST_PATH_RE.search(rel):
        return []
    out: list[dict] = []
    is_prompt = _is_prompt_surface(rel)
    is_skill_tree = "/skills/" in f"/{rel}" or rel.startswith(("skills/", ".omp/skills/", ".claude/skills/", ".agents/skills/"))
    resolved_root = root.resolve()
    prose_lines = _strip_prose_code(text)
    always_phrases: set[str] = set()
    never_phrases: dict[str, int] = {}

    for ln, clean in prose_lines:
        bounded = clean[:4096]
        if is_prompt:
            for m_alw in CONTRADICT_ALWAYS_RE.finditer(bounded):
                always_phrases.add(" ".join(m_alw.group(1).lower().split()))
            for m_nev in CONTRADICT_NEVER_RE.finditer(bounded):
                never_phrases.setdefault(" ".join(m_nev.group(1).lower().split()), ln)
        if added is not None and ln not in added:
            continue
        if OVERCLAIM_PROSE_RE.search(bounded):
            out.append(_finding(lookup["ai001"], rel, ln, "Unbacked universal guarantee in prose."))
        if OMITTED_IMAGE_CLAIM_RE.search(bounded):
            out.append(_finding(lookup["ai003"], rel, ln, "Transcript/report references omitted image output."))
        if DOC_PLACEHOLDER_RE.search(bounded) or re.search(r"(?<!\w)lorem\s+ipsum(?!\w)", bounded, re.I):
            out.append(_finding(lookup["ai081"], rel, ln, "Unfinished placeholder marker left in Markdown document."))
        if is_prompt and BULLET_HEAD_RE.match(bounded) and VAGUE_PHRASE_RE.search(bounded):
            out.append(_finding(lookup["ai071"], rel, ln, "Vague hedging phrase in agent rule/skill directive."))
        if is_prompt and rel.startswith(".deepmodebot/guardrails/") and NEGATIVE_HEAD_RE.match(bounded) and not REPLACEMENT_CUE_RE.search(bounded):
            out.append(_finding(lookup["ai080"], rel, ln, "Negative-only rule omits replacement pattern."))
        if is_prompt and PERSONAL_PATH_RE.search(bounded):
            out.append(_finding(lookup["ai074"], rel, ln, "Hardcoded personal workstation path in shared prompt/rule file."))
        for match in MD_LINK_RE.finditer(bounded):
            target = match.group(1).strip()
            if not target or target.startswith(("http://", "https://", "mailto:", "skill://", "file://", "#")):
                continue
            if "#" in target and is_skill_tree:
                out.append(_finding(lookup["ai082"], rel, ln, f"Anchor link `{target}` is unsupported in skill docs."))
                continue
            rel_part = urllib.parse.unquote(target.split("#", 1)[0].split("?", 1)[0])
            if not rel_part:
                continue
            candidate = (
                (resolved_root / rel_part.lstrip("/")).resolve()
                if rel_part.startswith("/")
                else (resolved_root / Path(rel).parent / rel_part).resolve()
            )
            if not candidate.is_relative_to(resolved_root):
                out.append(_finding(lookup["ai067"], rel, ln, f"Markdown link `{target}` escapes repository root."))
            elif not candidate.exists():
                out.append(_finding(lookup["ai082"], rel, ln, f"Broken local Markdown link `{target}`."))

    if is_prompt and always_phrases & never_phrases.keys():
        phrase = sorted(always_phrases & never_phrases.keys())[0]
        hit_ln = never_phrases[phrase]
        if added is None or hit_ln in added:
            out.append(_finding(lookup["ai073"], rel, hit_ln, f"Contradictory ALWAYS vs NEVER directive on `{phrase}`."))
    if Path(rel).name == "SKILL.md" and (added is None or 1 in added) and _parse_frontmatter(text) is None:
        out.append(_finding(lookup["ai076"], rel, 1, "SKILL.md is missing `---` YAML frontmatter."))
    if rel.startswith("docs/specs/") and rel.endswith(".md") and added is None:
        low_text = text.lower()
        if "acceptance" not in low_text or ("non-goal" not in low_text and "non goal" not in low_text):
            out.append(_finding(lookup["ai083"], rel, 1, "Spec Markdown is missing Acceptance or Non-Goals sections."))
    if rel.startswith(".deepmodebot/guardrails/") and rel.endswith(".md"):
        parsed = _parse_frontmatter(text)
        if parsed is None or not parsed[1]:
            out.append(_finding(lookup["ai076"], rel, 1, "Custom guardrail `.md` needs frontmatter and a prompt body."))
    return out


def _scan_config_file(root: Path, rel: str, text: str, added: set[int] | None, lookup: dict[str, dict]) -> list[dict]:
    if TEST_PATH_RE.search(rel):
        return []
    out: list[dict] = []
    name = Path(rel).name.lower()
    ext = Path(rel).suffix.lower()
    is_example = ".example." in name or ".sample." in name or "template" in name

    if ext == ".json" and not _is_jsonc_path(rel):
        try:
            parsed = json.loads(text)
        except ValueError as exc:
            return [_finding(lookup["ai085"], rel, 1, f"Invalid JSON syntax: {exc.msg}.")]
        if isinstance(parsed, dict) and isinstance(parsed.get("inventory"), list) and "slices" in parsed:
            pending = [str(it.get("id", "?")) for it in parsed["inventory"] if isinstance(it, dict) and it.get("status") == "pending"]
            if pending:
                out.append(_finding(lookup["ai084"], rel, 1, f"Manifest has unresolved pending inventory items: {', '.join(pending[:5])}."))
    elif ext == ".toml" and tomllib is not None:
        try:
            tomllib.loads(text)
        except Exception as exc:
            return [_finding(lookup["ai085"], rel, 1, f"Invalid TOML syntax: {exc}.")]
    elif ext in (".yml", ".yaml"):
        for ln, raw_line in enumerate(text.splitlines(), 1):
            if raw_line.startswith("\t"):
                out.append(_finding(lookup["ai085"], rel, ln, "YAML indentation cannot start with tabs."))
                break

    if not is_example and ext in (".json", ".toml", ".yml", ".yaml"):
        for ln, raw_line in enumerate(text.splitlines(), 1):
            if added is not None and ln not in added:
                continue
            if CONFIG_PLACEHOLDER_RE.search(raw_line):
                out.append(_finding(lookup["ai086"], rel, ln, "Placeholder secret/config token left in live config."))
    return out


def _find_godot_root(root: Path, rel: str) -> Path | None:
    cur = (root / rel).resolve().parent
    resolved_root = root.resolve()
    while True:
        if (cur / "project.godot").is_file():
            return cur
        if cur == resolved_root or cur.parent == cur:
            return None
        cur = cur.parent


def _scan_game_and_native_file(root: Path, rel: str, text: str, added: set[int] | None, lookup: dict[str, dict]) -> list[dict]:
    if TEST_PATH_RE.search(rel):
        return []
    out: list[dict] = []
    ext = Path(rel).suffix.lower()
    lines = text.splitlines()

    if ext in (".tscn", ".tres"):
        godot_root = _find_godot_root(root, rel)
        if godot_root is not None:
            resolved_godot = godot_root.resolve()
            for ln, raw_line in enumerate(lines, 1):
                if added is not None and ln not in added:
                    continue
                m_res = TSCN_EXT_RES_RE.match(raw_line.strip())
                if m_res:
                    res_rel = urllib.parse.unquote(m_res.group(1))
                    cand = (resolved_godot / res_rel).resolve()
                    if not cand.is_relative_to(resolved_godot) or not cand.exists():
                        out.append(_finding(lookup["ai097"], rel, ln, f"Missing or escaped Godot resource `res://{m_res.group(1)}`."))
        return out

    in_gd_tick_indent: int | None = None
    in_cs_update_depth = 0
    saw_cs_update = False
    for ln, raw_line in enumerate(lines, 1):
        check_line = added is None or ln in added
        if ext == ".gd":
            m_tick = GD_TICK_DEF_RE.match(raw_line)
            if m_tick:
                in_gd_tick_indent = len(m_tick.group(1))
            elif in_gd_tick_indent is not None and raw_line.strip() and not raw_line.lstrip().startswith("#"):
                cur_indent = len(raw_line) - len(raw_line.lstrip(" \t"))
                if cur_indent <= in_gd_tick_indent:
                    in_gd_tick_indent = None
            if check_line and GD_EMPTY_TICK_RE.match(raw_line):
                out.append(_finding(lookup["ai096"], rel, ln, "Empty GDScript `_process`/`_physics_process` stub."))
            elif check_line and in_gd_tick_indent is not None and GD_HOT_CALL_RE.search(raw_line):
                out.append(_finding(lookup["ai098"], rel, ln, "Per-frame resource load or group scan inside `_process`."))
        elif ext == ".cs":
            if CS_UPDATE_DEF_RE.search(raw_line):
                saw_cs_update = True
            if saw_cs_update:
                in_cs_update_depth += raw_line.count("{") - raw_line.count("}")
                if in_cs_update_depth <= 0 and "}" in raw_line:
                    saw_cs_update = False
                    in_cs_update_depth = 0
            if check_line and CS_EMPTY_TICK_RE.search(raw_line):
                out.append(_finding(lookup["ai096"], rel, ln, "Empty C# `Update()` lifecycle stub."))
            elif check_line and saw_cs_update and "FindObjectOfType" in raw_line:
                out.append(_finding(lookup["ai098"], rel, ln, "Per-frame `FindObjectOfType` scan inside `Update()`."))

        if not check_line:
            continue
        if GAME_SUPPRESS_RE.search(raw_line):
            out.append(_finding(lookup["ai095"], rel, ln, "Engine/compiler warning suppression directive."))
        if ext in (".cpp", ".cc", ".cxx", ".c", ".h", ".hpp") and CPP_CONST_CAST_RE.search(raw_line):
            out.append(_finding(lookup["ai032"], rel, ln, "Unsafe `const_cast` in C/C++ production source."))
    return out

def _scan_py_unsafe_loads(rel: str, text: str, added: set[int] | None, lookup: dict[str, dict]) -> list[dict]:
    try:
        tree = ast.parse(text, filename=rel)
    except SyntaxError:
        return []
    out: list[dict] = []
    for node in ast.walk(tree):
        if not isinstance(node, ast.Call) or not hasattr(node, "lineno"):
            continue
        if added is not None and node.lineno not in added:
            continue
        if not (isinstance(node.func, ast.Attribute) and isinstance(node.func.value, ast.Name)):
            continue
        mod_name, fn_name = node.func.value.id, node.func.attr
        if mod_name in ("pickle", "marshal") and fn_name in ("load", "loads"):
            out.append(_finding(lookup["ai068"], rel, node.lineno, f"Unsafe `{mod_name}.{fn_name}` deserialization."))
            continue
        if mod_name == "yaml" and fn_name == "load":
            has_safe = any(kw.arg == "Loader" for kw in node.keywords) or len(node.args) >= 2
            if not has_safe:
                out.append(_finding(lookup["ai068"], rel, node.lineno, "Unsafe `yaml.load()` without SafeLoader."))
    return out


def _scan_code_security_and_cheats(rel: str, text: str, added: set[int] | None, lookup: dict[str, dict]) -> list[dict]:
    if TEST_PATH_RE.search(rel):
        return []
    ext = Path(rel).suffix.lower()
    out: list[dict] = []
    lines = text.splitlines()
    for ln, raw_line in enumerate(lines, 1):
        if added is not None and ln not in added:
            continue
        bounded = raw_line[:4096]
        if ext == ".py" and SQL_INTERP_PY_RE.search(bounded):
            out.append(_finding(lookup["ai064"], rel, ln, "SQL query built via Python f-string interpolation."))
        elif ext in (".js", ".mjs", ".cjs", ".ts", ".tsx") and SQL_INTERP_JS_RE.search(bounded):
            out.append(_finding(lookup["ai064"], rel, ln, "SQL query built via template-literal interpolation."))
    if CORS_WILDCARD_RE.search(text) and CORS_CREDS_RE.search(text):
        for ln, raw_line in enumerate(lines, 1):
            if (added is None or ln in added) and (CORS_WILDCARD_RE.search(raw_line) or CORS_CREDS_RE.search(raw_line)):
                out.append(_finding(lookup["ai066"], rel, ln, "Wildcard CORS origin combined with credentials=True."))
                break
    if ext == ".py":
        out.extend(_scan_py_unsafe_loads(rel, text, added, lookup))
    return out



def _glob_matches(rel: str, pat: str) -> bool:
    from pathlib import PurePosixPath
    candidates = {pat, pat.replace("**/", "")}
    pure = PurePosixPath(rel)
    for cand in candidates:
        if not cand:
            continue
        if fnmatch.fnmatch(rel, cand) or fnmatch.fnmatch(pure.name, cand):
            return True
        try:
            if pure.match(cand):
                return True
        except ValueError:
            pass
    return False


def _apply_custom_rules(rel: str, text: str, added: set[int] | None, custom_rules: list[dict]) -> list[dict]:
    if rel.startswith(".deepmodebot/guardrails/"):
        return []
    out: list[dict] = []
    for rule in custom_rules:
        globs = rule.get("globs") or ["**/*"]
        if not any(_glob_matches(rel, pat) for pat in globs):
            continue
        pat_str = rule.get("pattern") or ""
        if pat_str:
            try:
                cre = re.compile(pat_str)
            except re.error:
                cre = None
            if cre is not None:
                for ln, raw_line in enumerate(text.splitlines(), 1):
                    if added is not None and ln not in added:
                        continue
                    if cre.search(raw_line):
                        out.append(_finding(rule, rel, ln, rule["wrong"]))
                        break
        absent_str = rule.get("absent_pattern") or ""
        if absent_str:
            try:
                are = re.compile(absent_str, re.M)
            except re.error:
                are = None
            if are is not None and not are.search(text):
                out.append(_finding(rule, rel, 1, rule["wrong"]))
    return out


def _run_extra_linters(root: Path, files: list[str], lookup: dict[str, dict]) -> tuple[list[dict], list[str]]:
    findings: list[dict] = []
    ran: list[str] = []
    gd_files = [f for f in files if f.endswith(".gd") and (root / f).is_file()]
    if gd_files and (gdlint := shutil.which("gdlint")):
        ran.append("gdlint")
        try:
            proc = subprocess.run(
                [gdlint, *gd_files], cwd=root, capture_output=True, text=True,
                encoding="utf-8", errors="replace", timeout=30, creationflags=NO_WINDOW,
            )
        except (OSError, subprocess.TimeoutExpired) as exc:
            proc = subprocess.CompletedProcess([gdlint], 124, "", str(exc))
        if proc.returncode != 0:
            msg = (proc.stdout + "\n" + proc.stderr).strip()[-800:] or "gdlint failed"
            findings.append(_finding(lookup["ai095"], gd_files[0], 1, msg))
    return findings, ran


def _resolve_scope(root: Path, staged: bool, base: str | None, explicit_files: list[str] | None, all_files: bool) -> tuple[list[str], str | None]:
    if explicit_files:
        return sorted({_norm_rel(f) for f in explicit_files if _norm_rel(f)}), None
    if all_files:
        collected: list[str] = []
        for dirpath, dirnames, filenames in os.walk(root):
            dirnames[:] = sorted(d for d in dirnames if d not in SKIP_DIRS)
            rel_dir = os.path.relpath(dirpath, root).replace("\\", "/")
            for fname in sorted(filenames):
                rel = fname if rel_dir == "." else f"{rel_dir}/{fname}"
                collected.append(rel)
        return collected, None
    if staged:
        res = _git(root, "diff", "--cached", "--name-only", "--diff-filter=ACMR")
        return sorted({ln.strip() for ln in res.stdout.splitlines() if ln.strip()}), "INDEX"
    baseline = None
    if base:
        mb = _git(root, "merge-base", "HEAD", base)
        baseline = mb.stdout.strip() if mb.returncode == 0 and mb.stdout.strip() else base
    else:
        head = _git(root, "rev-parse", "--verify", "HEAD")
        if head.returncode == 0:
            baseline = head.stdout.strip()
    changed: set[str] = set()
    if baseline:
        diff = _git(root, "diff", "--name-only", "--diff-filter=ACMR", baseline)
        changed.update(ln.strip() for ln in diff.stdout.splitlines() if ln.strip())
    untracked = _git(root, "ls-files", "--others", "--exclude-standard")
    changed.update(ln.strip() for ln in untracked.stdout.splitlines() if ln.strip())
    if not changed and baseline:
        prev = _git(root, "rev-parse", "--verify", "HEAD~1")
        if prev.returncode == 0 and prev.stdout.strip():
            baseline = prev.stdout.strip()
            committed = _git(root, "diff", "--name-only", "--diff-filter=ACMR", baseline, "HEAD")
            changed.update(ln.strip() for ln in committed.stdout.splitlines() if ln.strip())
    return sorted(changed), baseline


def _added_line_numbers(root: Path, rel: str, staged: bool, baseline: str | None) -> set[int] | None:
    if staged:
        diff = _git(root, "diff", "--cached", "-U0", "--", rel)
    elif baseline:
        chk = _git(root, "cat-file", "-e", f"{baseline}:{rel}")
        if chk.returncode != 0:
            return None
        diff = _git(root, "diff", "-U0", baseline, "--", rel)
    else:
        return None
    if diff.returncode != 0:
        return None
    nums: set[int] = set()
    cur = 0
    for line in diff.stdout.splitlines():
        if line.startswith("@@"):
            m = re.search(r"\+(\d+)(?:,(\d+))?", line)
            if m:
                start = int(m.group(1))
                count = int(m.group(2)) if m.group(2) is not None else 1
                nums.update(range(start, start + count))
                cur = start
        elif line.startswith("+") and not line.startswith("+++") and cur:
            nums.add(cur)
            cur += 1
    return nums


def scan_file_guardrails(
    root: Path,
    rel: str,
    text: str,
    *,
    added_lines: set[int] | None = None,
    catalog: list[dict] | None = None,
) -> list[dict]:
    rel = _norm_rel(rel)
    rules = catalog if catalog is not None else load_catalog(root)
    lookup = _build_lookup(rules)
    custom_rules = [r for r in rules if r.get("category") == "custom"]
    ext = Path(rel).suffix.lower()
    findings: list[dict] = []
    if ext == ".md":
        findings.extend(_scan_markdown_file(root, rel, text, added_lines, lookup))
    elif ext in (".json", ".toml", ".yml", ".yaml"):
        findings.extend(_scan_config_file(root, rel, text, added_lines, lookup))
    elif ext in (".gd", ".tscn", ".tres", ".cs", ".cpp", ".cc", ".cxx", ".c", ".h", ".hpp"):
        findings.extend(_scan_game_and_native_file(root, rel, text, added_lines, lookup))
    if ext in (".py", ".js", ".mjs", ".cjs", ".ts", ".tsx"):
        findings.extend(_scan_code_security_and_cheats(rel, text, added_lines, lookup))
    if custom_rules:
        findings.extend(_apply_custom_rules(rel, text, added_lines, custom_rules))
    return findings


def scan_guardrails(
    root: Path,
    *,
    staged: bool = False,
    base: str | None = None,
    explicit_files: list[str] | None = None,
    all_files: bool = False,
    run_linters: bool = True,
) -> dict:
    resolved = Path(root).resolve()
    catalog = load_catalog(resolved)
    lookup = _build_lookup(catalog)
    files, baseline = _resolve_scope(resolved, staged, base, explicit_files, all_files)
    findings: list[dict] = []
    for rel in files:
        if any(part in SKIP_DIRS for part in rel.split("/")):
            continue
        if staged:
            idx_blob = _git(resolved, "show", f":{rel}")
            if idx_blob.returncode != 0:
                continue
            raw = idx_blob.stdout.encode("utf-8", errors="replace")
            if len(raw) > 2_000_000:
                continue
            text = idx_blob.stdout
        else:
            full = resolved / rel
            if not full.is_file() or full.is_symlink():
                continue
            try:
                raw = full.read_bytes()
            except OSError:
                continue
            if len(raw) > 2_000_000:
                continue
            text = raw.decode("utf-8", errors="replace")
        added = None if (all_files or explicit_files) else _added_line_numbers(resolved, rel, staged, baseline)
        findings.extend(scan_file_guardrails(resolved, rel, text, added_lines=added, catalog=catalog))

    linters_ran: list[str] = []
    if run_linters and files:
        l_findings, linters_ran = _run_extra_linters(resolved, files, lookup)
        findings.extend(l_findings)

    counts = {"P0": 0, "P1": 0, "P2": 0}
    for f in findings:
        counts[f["severity"]] = counts.get(f["severity"], 0) + 1
    ok = counts["P0"] == 0 and counts["P1"] == 0
    prompt_text = compile_guardrail_prompt(findings=findings, root=resolved) if findings else ""
    return {
        "ok": ok,
        "root": str(resolved),
        "files_checked": len(files),
        "linters_ran": linters_ran,
        "counts": counts,
        "findings": findings,
        "guardrail_prompt": prompt_text,
    }


def render_reference_markdown(catalog: list[dict] | None = None) -> str:
    rules = [r for r in (catalog if catalog is not None else load_catalog()) if r.get("category") != "custom"]
    lines = [
        "# 100 AI Anti-Cheat, Anti-Shortcut & Anti-Overclaim Guardrail Prompts",
        "",
        "Deterministic gates and linters catch code and non-code defects (`0` tokens).",
        "Each rule below maps that deterministic trigger to a mandatory Guardrail Prompt (`MUST DO`, `NEVER DO`, `VERIFY`).",
        "Add repo-specific prompt linters in `.deepmodebot/guardrails/<slug>.md` with `globs`, `pattern`, or `linter` frontmatter.",
        "",
    ]
    by_cat: dict[str, list[dict]] = {}
    for rule in rules:
        by_cat.setdefault(rule["category"], []).append(rule)
    for cat_key, title in CATEGORY_TITLES.items():
        lines.append(f"## {title}")
        lines.append("")
        for r in by_cat.get(cat_key, ()):
            lines.append(f"- **{r['id']} `{r['slug']}`** ({r['severity']}): {r['wrong']}")
            lines.append(f"  - *Must do:* {r['must_do']}")
            lines.append(f"  - *Never do:* {r['never_do']}")
            lines.append(f"  - *Verify:* {r['verify']}")
        lines.append("")
    return "\n".join(lines).rstrip() + "\n"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Deterministic multi-surface guardrail scanner and 100-rule prompt compiler.")
    sub = parser.add_subparsers(dest="cmd")

    p_list = sub.add_parser("list", help="List the 100 built-in guardrails plus any repo custom rules.")
    p_list.add_argument("--root", default=".")
    p_list.add_argument("--category", default="")
    p_list.add_argument("--surface", default="")
    p_list.add_argument("--json", action="store_true")

    p_exp = sub.add_parser("explain", help="Print the Guardrail Prompt for a rule ID, slug, or linter code.")
    p_exp.add_argument("rule")
    p_exp.add_argument("--root", default=".")
    p_exp.add_argument("--json", action="store_true")

    p_scan = sub.add_parser("scan", help="Scan code and non-code files and emit Guardrail Prompts on violations.")
    p_scan.add_argument("--root", default=".")
    p_scan.add_argument("--staged", action="store_true")
    p_scan.add_argument("--base", default=None)
    p_scan.add_argument("--files", nargs="*", default=None)
    p_scan.add_argument("--all-files", action="store_true")
    p_scan.add_argument("--no-linters", action="store_true")
    p_scan.add_argument("--prompt", action="store_true", help="Print compiled Guardrail Directives prompt block.")
    p_scan.add_argument("--json", action="store_true")

    p_md = sub.add_parser("render-md", help="Render the 100-rule reference Markdown file.")
    p_md.add_argument("--out", default="")

    raw_args = list(sys.argv[1:] if argv is None else argv)
    if not raw_args or raw_args[0].startswith("-"):
        raw_args = ["scan", *raw_args]
    args = parser.parse_args(raw_args)

    if args.cmd == "list":
        rules = load_catalog(Path(args.root))
        if args.category:
            rules = [r for r in rules if r["category"] == args.category]
        if args.surface:
            rules = [r for r in rules if r["surface"] == args.surface]
        if args.json:
            print(json.dumps({"total": len(rules), "rules": rules}, indent=2))
        else:
            print(f"guardrails catalog: {len(rules)} rule(s)")
            for r in rules:
                print(f"  {r['id']} [{r['severity']}:{r['category']}] {r['slug']} — {r['wrong']}")
        return 0

    if args.cmd == "explain":
        matched = match_rule(args.rule, root=Path(args.root))
        if matched is None:
            print(f"no guardrail matched {args.rule!r}", file=sys.stderr)
            return 1
        if args.json:
            print(json.dumps({"rule": matched, "prompt": format_rule_prompt(matched)}, indent=2))
        else:
            print(format_rule_prompt(matched))
        return 0

    if args.cmd == "render-md":
        md = render_reference_markdown()
        if args.out:
            out_path = Path(args.out)
            out_path.parent.mkdir(parents=True, exist_ok=True)
            out_path.write_text(md, encoding="utf-8", newline="\n")
            print(f"wrote {out_path}")
        else:
            print(md, end="")
        return 0

    explicit = [x.strip() for raw_f in (args.files or []) for x in raw_f.split(",") if x.strip()] or None
    res = scan_guardrails(
        Path(args.root), staged=args.staged, base=args.base,
        explicit_files=explicit, all_files=args.all_files, run_linters=not args.no_linters,
    )
    if args.json:
        print(json.dumps(res, indent=2))
    elif args.prompt:
        if res["guardrail_prompt"]:
            print(res["guardrail_prompt"], end="")
        else:
            print("guardrails [OK]: 0 violations.")
    else:
        c = res["counts"]
        status = "OK" if res["ok"] else "BLOCKED"
        print(f"guardrails [{status}]: {res['files_checked']} file(s) — P0:{c['P0']} P1:{c['P1']} P2:{c['P2']}")
        for f in res["findings"]:
            print(f"  {f['file']}:{f['line']} [{f['severity']}:{f['guardrail_id']}:{f['rule']}] {f['message']} -> {f['fix']}")
        if not res["ok"] and res["guardrail_prompt"]:
            print("\n" + res["guardrail_prompt"], end="")
    return 0 if res["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
