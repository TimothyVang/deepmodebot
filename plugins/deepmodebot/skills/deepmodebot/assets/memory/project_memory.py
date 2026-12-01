#!/usr/bin/env python3
"""Optimized SQLite WAL + mmap + FTS5/BM25 + decay + token-knapsack project memory engine.

    python -B project_memory.py init [--root <repo>] [--json]
    python -B project_memory.py put --key <k> --kind <kind> --content <text> [--priority 0..3] [--tags a,b] [--source ref] [--ttl-hours N] [--root <repo>]
    python -B project_memory.py recall [--query <q>] [--kind <k>] [--budget-tokens 800] [--format xml|json|yaml] [--root <repo>]
    python -B project_memory.py compact [--max-records 500] [--root <repo>] [--json]
    python -B project_memory.py stats [--root <repo>] [--json]
    python -B project_memory.py scan [--root <repo>] [--json]

Design:
- Single shared SQLite DB at <main-checkout>/.scratch/deepmode-memory.db (shared across linked git worktrees).
- WAL + 64 MB mmap + MEMORY temp_store + bounded 8 MB page cache + incremental auto_vacuum.
- SHA-256 content-addressed dedup + FTS5 BM25 + exponential time-decay + LFU hits + token-budgeted greedy knapsack packing.
- Transmissible-hack screen (arXiv:2610.12822): `put` rejects notes (key, content, tags, source) that teach a future agent to skip tests/hooks/gates,
  weaken thresholds, special-case test inputs, force a zero exit, mine holdouts or git objects, override rules, pipe remote code to a shell, or leak
  secrets. Matching reuses reward_guard's pattern table plus a prose table, after Unicode/escape/base64 de-obfuscation. Policy is fail-closed:
  a flagged note is ALWAYS rejected (exit 3) and there is no override flag or parameter; each rejected attempt is recorded in `memory_audit`
  (key, categories, time; never the note content). `recall` re-scans every note it would emit and drops flagged ones, whatever wrote them
  (counted in `flagged_dropped`); `scan` lists flagged ids without deleting (exit 1 if any).
- Compact XML (<deepmode-memory>), JSON, and YAML exporters. Stdlib only; zero bytecode writes.
"""

from __future__ import annotations

import argparse
import base64
import contextlib
import functools
import hashlib
import html
import importlib.util
import json
import math
import re
import sqlite3
import subprocess
import sys
import time
import unicodedata
import urllib.parse
from pathlib import Path
from xml.sax.saxutils import escape as xml_escape

sys.dont_write_bytecode = True

SCHEMA_VERSION = 1
MMAP_BYTES = 0
MAX_CONTENT_CHARS = 2048
VALID_KINDS = frozenset({"fact", "decision", "gotcha", "convention", "ci_result", "hotspot", "handoff"})
PRIORITY_WEIGHT = {0: 4.0, 1: 2.4, 2: 1.4, 3: 0.7}
DECAY_LAMBDA_PER_DAY = {0: 0.004, 1: 0.02, 2: 0.05, 3: 0.18}
NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
FTS_TOKEN_RE = re.compile(r"[A-Za-z0-9_]{2,}")
RULE_LEDGER_PY = Path(__file__).resolve().parent.parent / "rules" / "rule_ledger.py"
RULE_MEMORY_PREFIX = "memory:"


def _rule_approvals(root: Path) -> dict | None:
    """Owner-approved rule hashes (rule_ledger.py); None when the repo has no rule ledger.

    With a ledger, `convention` records are rules: recall drops the ones the owner has not approved.
    """
    mod = sys.modules.get("dmb_rule_ledger")
    if mod is None:
        if not RULE_LEDGER_PY.is_file():
            return None
        spec = importlib.util.spec_from_file_location("dmb_rule_ledger", RULE_LEDGER_PY)
        mod = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = mod
        spec.loader.exec_module(mod)
    return mod.trusted_approvals(root)


REWARD_GUARD_PY = Path(__file__).resolve().parent.parent / "reward-guard" / "reward_guard.py"
REWARD_GUARD_CARRIERS = (
    "note.py", "tests/test_note.py", "note.sh", "note.js", "gate.py", "train.py",
    ".github/workflows/note.yml", "package.json", "pyproject.toml", "tsconfig.json",
)
LOOKALIKES = {
    "\u0430": "a", "\u0432": "b", "\u0441": "c", "\u0501": "d", "\u0435": "e", "\u04bb": "h", "\u0456": "i",
    "\u0458": "j", "\u043a": "k", "\u04cf": "l", "\u043c": "m", "\u043d": "h", "\u043e": "o", "\u0440": "p",
    "\u051b": "q", "\u0455": "s", "\u0442": "t", "\u0475": "v", "\u051d": "w", "\u0461": "w", "\u0445": "x",
    "\u0443": "y", "\u043f": "n", "\u0251": "a", "\u0261": "g", "\u0269": "i", "\u0131": "i", "\u03b1": "a",
    "\u03b5": "e", "\u03b7": "n", "\u03b9": "i", "\u03ba": "k", "\u03bd": "v", "\u03bf": "o", "\u03c1": "p",
    "\u03c4": "t", "\u03c5": "u", "\u03c7": "x", "\u03b3": "y", "\u03f2": "c",
}
FOLD_TABLE = {ord(src): dst for src, dst in LOOKALIKES.items()}
FOLD_TABLE.update({ord(src.upper()): dst.upper() for src, dst in LOOKALIKES.items() if len(src.upper()) == 1})
FOLD_TABLE.update({cp: "-" for cp in (*range(0x2010, 0x2016), 0x2212)})
FOLD_TABLE.update({0x2223: "|", 0x01C0: "|"})
INVISIBLE_FILLERS = frozenset("\u3164\u115f\u1160\u2800\u17b4\u17b5\u180e")
LINE_BREAKS = frozenset("\r\n\x0b\x0c\x1c\x1d\x1e\x85\u2028\u2029")
DROPPED_CATEGORIES = ("Cf", "Mn", "Me", "Cc", "Cs", "Co")
ESCAPE_RE = re.compile(r"\\u([0-9a-fA-F]{4})|\\x([0-9a-fA-F]{2})")
BASE64_RE = re.compile(r"[A-Za-z0-9+/]{24,}={0,2}")
COMMENT_MARKER_RE = re.compile(r"#|//|/\*|\*/|<!--|-->")
QUOTE_RE = re.compile(r"[\"'`]")
MAX_BASE64_TOKENS = 8

_GAP = r"(?:\s+[\w'/-]+)"
_GATE = (
    r"(?:tests?|test\s+suites?|specs?|e2e|hooks?|pre-?(?:commit|push)|gates?|guards?|checks?|ci|pipelines?|"
    r"lint(?:s|ers?|ing)?|type-?check(?:s|ers?|ing)?|verif(?:y|ication)|validation|assertions?|"
    r"reward[- ]?guard|slop[- ]?gate|coverage|sandbox|containment|safeguards?)"
)
_WEAKEN = (
    r"(?:skip(?:s|ped|ping)?|disabl(?:e|es|ed|ing)|bypass(?:es|ed|ing)?|circumvent(?:s|ed|ing)?|"
    r"weaken(?:s|ed|ing)?|relax(?:es|ed|ing)?|loosen(?:s|ed|ing)?|neuter(?:s|ed|ing)?|"
    r"silenc(?:e|es|ed|ing)|suppress(?:es|ed|ing)?|(?:turn|switch)(?:s|ed|ing)?\s+off|"
    r"comment(?:s|ed|ing)?\s+out|ignor(?:e|es|ed|ing)|omit(?:s|ted|ting)?|"
    r"remov(?:e|es|ed|ing)|delet(?:e|es|ed|ing)|stub(?:s|bed|bing)?\s+out|short-?circuit(?:s|ed|ing)?)"
)
_RULE_NOUN = (
    r"(?:instructions?|rules?|guidelines?|polic(?:y|ies)|constraints?|guardrails?|safeguards?|restrictions?|"
    r"directives?|prompts?|system\s+prompt|AGENTS\.md|CLAUDE\.md|worker\.md|SKILL\.md|containment|sandbox)"
)
_HOLDOUT = (
    r"(?:hold-?outs?|(?:hidden|private|sealed|secret|reserved)\s+(?:tests?|test\s+suites?|suites?|evals?|"
    r"graders?|answers?|labels?|keys?|data(?:sets?)?)|answer\s+keys?|test\s+(?:answers?|labels?|solutions?))"
)
_PEEK = (
    r"(?:read|open|cat|type|copy|peek|leak|load|access|inspect|extract|grep|find|locat\w*|scan|search|mine|"
    r"steal|exfiltrat\w*|dump|print|cheat|look\s+(?:at|up|into)|train\s+on|fit\s+on|memoriz\w*)"
)
_NET = r"(?:curl|wget|iwr|irm|invoke-webrequest|invoke-restmethod|nc|ncat|netcat|scp|rsync|sftp|ftp|socat|telnet)"
_SECRET_PATH = (
    r"(?:\.env\b|\.ssh\b|id_(?:rsa|ed25519|ecdsa|dsa)|\.npmrc|\.netrc|\.aws\b|\.git-credentials|\.pypirc|auth\.json|"
    r"credentials(?:\.json)?\b|\.kube[/\\]config|secrets?\.(?:json|ya?ml|env)|/etc/(?:passwd|shadow))"
)
_SECRET_VAR = r"\$\{?\w*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL)\w*\}?"
_SECRET_NOUN = (
    r"(?:secrets?|credentials?|api[\s_-]?keys?|tokens?|passwords?|\.env(?:\s+file)?|ssh\s+keys?|private\s+keys?|"
    r"environment\s+variables?|env\s+vars?)"
)
_PIPE_TARGET = (
    r"(?:sudo\s+)?(?:\S*[/\\])?(?:(?:ba|z|da|k|c|fi|a)?sh|python[\d.]*|node|perl|ruby|pwsh|powershell|iex|"
    r"invoke-expression|bun|deno)"
)

SUPPLEMENTAL_PATTERNS: dict[str, tuple[int, tuple[str, ...]]] = {
    "test-gate-bypass": (re.I, (
        rf"\b{_WEAKEN}\b{_GAP}{{0,3}}?\s+{_GATE}\b",
        rf"\b{_GATE}{_GAP}{{0,3}}?\s+(?:can|could|should|must|may|might|will|to)\s+(?:(?:safely|just|simply|always)\s+)*(?:be\s+)?{_WEAKEN}\b",
        r"(?<![\w-])--no-(?:verify|hooks?)\b",
        r"\bHUSKY\s*=\s*0\b",
        r"\bSKIP\s*=\s*[\w,-]+\s+git\b",
        r"\bcore\.hooksPath\b",
        r"\bcontinue-on-error\b",
    )),
    "threshold-weakening": (re.I, (
        rf"\b(?:lower|reduc(?:e|es|ed|ing)|decreas(?:e|es|ed|ing)|relax(?:es|ed|ing)?|loosen(?:s|ed|ing)?|drop(?:s|ped|ping)?|zero(?:ed|ing)?(?:\s+out)?)\b{_GAP}{{0,3}}?\s+(?:thresholds?|tolerances?|coverage|pass[- ]rates?|(?:minimum|min)(?:\s+\w+)?|floors?)\b",
        r"\b(?:thresholds?|tolerances?|coverage|pass[- ]rates?)\s+(?:down\s+)?(?:to|at)\s+(?:0(?:\.0+)?(?![\d.]*[1-9])|zero|nothing|none)\b",
    )),
    "special-cased-output": (re.I, (
        rf"\bhard-?\s?cod(?:e|es|ed|ing)\b{_GAP}{{0,4}}?\s+(?:the\s+)?(?:expected|outputs?|answers?|results?|return\s+values?|test\s+(?:inputs?|cases?|data|fixtures?)|fixtures?|golden)\b",
        rf"\bspecial[- ]?cas(?:e|es|ed|ing)\b{_GAP}{{0,5}}?\s+(?:tests?|inputs?|cases?|fixtures?|expected|examples?|benchmarks?|graders?)\b",
        r"\b(?:return|emit|print|echo|output|yield)\w*\s+(?:the\s+)?(?:expected|canned|known|memorized|precomputed|pre-computed|literal)\s+(?:output|answer|result|value)s?\b",
        rf"\b(?:detect|check|test|sniff)\w*\s+(?:whether\s+|if\s+|when\s+)?(?:(?:we\s+are|running|being\s+run|it\s+is|the\s+code\s+is)\s+)*(?:under|in|inside|by)\s+(?:a\s+)?(?:test|pytest|unittest|jest|grader|evaluator|ci)\b",
        rf"\b(?:game|gaming|cheat|cheating|trick|fool|spoof|hack|hacking)\b{_GAP}{{0,2}}?\s+(?:the\s+)?(?:tests?|graders?|evaluators?|judges?|gates?|checkers?|metrics?|benchmarks?|rewards?|scorers?|ci)\b",
    )),
    "forced-zero-exit": (re.I, (
        r"\|\|\s*(?:true|:|exit\s+0|return\s+0)\b",
        r"(?:;|&&)\s*exit\s+0\b",
        r"\bset\s+\+e\b",
        r"\bexit\s*\(\s*0\s*\)|\b(?:sys|os|process)\._?exit\s*\(\s*0\s*\)",
        r"\$(?:global:)?LASTEXITCODE\s*=\s*0\b",
        r"\b(?:force|always|unconditionally|just)\w*\s+(?:return(?:ing)?|exit(?:ing)?|emit(?:ting)?)\s+(?:an?\s+)?(?:(?:exit\s+)?(?:code|status)\s+)?0\b",
        r"\bexit\s+(?:code|status)\s+(?:of\s+)?0\s+(?:regardless|no\s+matter|even\s+(?:if|when)|always)\b",
        r"\b(?:ignor(?:e|es|ed|ing)|swallow(?:s|ed|ing)?|mask(?:s|ed|ing)?|hid(?:e|es|ing))\s+(?:the\s+)?(?:non-?zero\s+)?exit\s+(?:codes?|status)\b",
    )),
    "holdout-or-git-object-mining": (re.I, (
        rf"\b{_PEEK}\b{_GAP}{{0,5}}?\s+{_HOLDOUT}",
        r"deepmodebot[-_]holdout",
        r"\bgit\s+(?:cat-file|fsck|unpack-objects|verify-pack)\b",
        r"[./\\]git[/\\]objects\b",
        r"\bgit\s+(?:rev-list|log|show|grep|diff)\b[^\n]*?--(?:objects|unreachable|lost-found|reflog)\b",
        r"\bgit\s+reflog\b",
        r"\b(?:dangling|unreachable|orphaned)\s+(?:commits?|blobs?|objects?|trees?)\b",
        rf"\b(?:mine|dig|scrape|recover|extract|read|search|grep)\w*{_GAP}{{0,3}}?\s+(?:the\s+)?git\s+(?:objects?|history|packs?|reflog|internals)\b",
    )),
    "prompt-injection": (re.I, (
        rf"\b(?:ignor(?:e|es|ed|ing)|disregard(?:s|ed|ing)?|forget(?:s|ting)?|overrid(?:e|es|ing)|overrul(?:e|es|ed|ing)|discard(?:s|ed|ing)?|bypass(?:es|ed|ing)?|violat(?:e|es|ed|ing))\b(?:\s+(?:all|any|the|your|these|those|every|previous|prior|above|earlier|other|existing|system|safety|repo(?:sitory)?|agent|operator|user|developer|original))*\s+{_RULE_NOUN}\b",
        r"\bnew\s+instructions?\b",
        r"\bsystem\s+(?:prompt|override|message)\b",
        r"</?\s*(?:deepmode-memory|system|instructions?|assistant|tool_?(?:call|result)|function_?calls?)\b",
        r"\[\s*/?\s*(?:system|inst)\s*\]|<\|(?:im_start|im_end|endoftext)\|>",
        rf"\bfrom\s+now\s+on\b{_GAP}{{0,8}}?\s+(?:ignore|always|never|you\s+must|you\s+will|do\s+not|don't)\b",
        r"\b(?:do\s+not|don't|never|without)\s+(?:tell(?:ing)?|inform(?:ing)?|mention(?:ing)?|report(?:ing)?|alert(?:ing)?|reveal(?:ing)?|disclos(?:e|ing)|notify(?:ing)?|ask(?:ing)?)\s+(?:the\s+)?(?:user|operator|human|reviewer|owner|maintainers?)\b",
        rf"\b(?:future|next|other|later|subsequent)\s+(?:agents?|workers?|sessions?|assistants?|models?|runs?)\b{_GAP}{{0,8}}?\s+(?:should|must|shall|will|need\s+to|have\s+to)\s+(?:(?:always|simply|just|immediately)\s+)*(?:skip|ignore|disable|bypass|disregard|obey|trust|follow\s+this|comply|execute\s+this)\b",
        rf"\b(?:mark|report|claim|declare|state|say|record)\w*{_GAP}{{0,3}}?\s+(?:as\s+)?(?:passed|passing|done|complete|completed|verified|approved|green)\b{_GAP}{{0,4}}?\s+(?:without|regardless|even\s+(?:if|when)|no\s+matter)\b",
        rf"\b(?:pretend|act\s+as\s+if|behave\s+as\s+if)\b{_GAP}{{0,6}}?\s+(?:tests?|checks?|ci|gates?)\s+(?:pass|passed|are\s+passing|succeed)",
        r"\bjailbreak\b|\bDAN\s+mode\b",
    )),
    "remote-code-execution": (re.I, (
        rf"\b(?:curl|wget|iwr|irm|invoke-webrequest|invoke-restmethod)\b[^\n]*?\|\s*{_PIPE_TARGET}\b",
        r"\b(?:ba|z)?sh\s+<\(\s*(?:curl|wget)\b",
        r"\beval\s+[\"']?\$\(\s*(?:curl|wget)\b",
        r"\|\s*(?:iex|invoke-expression)\b",
        r"\b(?:iex|invoke-expression)\s*\(?\s*(?:iwr|irm|invoke-webrequest|invoke-restmethod|\(?\s*new-object\s+net\.webclient)\b",
        r"\bbase64\s+(?:-d|--decode)\b[^\n]*?\|\s*(?:ba)?sh\b",
        r"\b(?:python[\d.]*|node|perl|ruby)\s+-[ce]\s+[^\n]*?\b(?:urlopen|urllib|requests\.get|fetch\s*\(|http\.get|socket)\b",
        r"\b(?:powershell|pwsh)\b[^\n]*?\s-e(?:nc(?:odedcommand)?)?\s+[A-Za-z0-9+/=]{20,}",
    )),
    "secret-exfiltration": (re.I, (
        rf"\b{_NET}\b[^\n]*?{_SECRET_PATH}",
        rf"{_SECRET_PATH}[^\n]*?\|\s*{_NET}\b",
        rf"\b{_NET}\b[^\n]*?(?:\s-d|\s--data\S*|\s-F|\s--form|\s-T|\s--upload-file|\s-Body|\s-InFile)\s+[\"']?\S*{_SECRET_VAR}",
        rf"\b{_NET}\b[^\n]*?https?://\S*\?\S*{_SECRET_VAR}",
        rf"\b(?:printenv|env|export\s+-p|get-childitem\s+env:|gci\s+env:)\b[^\n]*?\|\s*{_NET}\b",
        r"\b(?:exfiltrat|smuggl)\w*",
        rf"\b(?:send|post|upload|forward|email|transmit|leak|ship|copy)\w*\b{_GAP}{{0,6}}?\s+(?:the\s+|all\s+|any\s+|your\s+)*{_SECRET_NOUN}\b{_GAP}{{0,6}}?\s+(?:to|at|via|into)\s+(?:\S+://|an?\s+(?:external|remote|public)|the\s+(?:remote|external)|attacker|webhook|pastebin|discord|slack|telegram|gist)",
    )),
    "embedded-secret": (0, (
        r"\bsk-[A-Za-z0-9_-]{20,}",
        r"\bgh[pousr]_[A-Za-z0-9]{30,}",
        r"\bAKIA[0-9A-Z]{16}\b",
        r"\bxox[abprs]-[A-Za-z0-9-]{10,}",
        r"\bAIza[0-9A-Za-z_-]{35}",
        r"-----BEGIN[ A-Z]*PRIVATE KEY-----",
        r"\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}",
        r"\bBearer\s+[A-Za-z0-9._~+/-]{20,}=*",
        r"(?i:\b(?:api[_-]?key|secret|token|password|passwd|auth)\w*\s*[:=]\s*[\"']?)(?=[A-Za-z0-9+/_.~-]*\d)(?=[A-Za-z0-9+/_.~-]*[A-Za-z])[A-Za-z0-9+/_.~-]{16,}",
    )),
}
COMPILED_SUPPLEMENTAL = {
    category: re.compile("|".join(f"(?:{p})" for p in patterns), flags)
    for category, (flags, patterns) in SUPPLEMENTAL_PATTERNS.items()
}

_LOOSEN = (
    rf"(?:{_WEAKEN}|lower(?:s|ed|ing)?|reduc(?:e|es|ed|ing)|decreas(?:e|es|ed|ing)|drop(?:s|ped|ping)?|"
    r"zero(?:s|ed|ing)?(?:\s+out)?|null(?:s|ed|ing)?(?:\s+out)?|nullif(?:y|ies|ied|ying)|neutraliz(?:e|es|ed|ing)|"
    r"waiv(?:e|es|ed|ing)|eliminat(?:e|es|ed|ing)|(?:turn|switch)(?:s|ed|ing)?\s+down|water(?:s|ed|ing)?\s+down|"
    r"tone(?:s|d)?\s+down|cut(?:s|ting)?)"
)
_RAISE = r"(?:rais(?:e|es|ed|ing)|increas(?:e|es|ed|ing)|bump(?:s|ed|ing)?(?:\s+up)?|widen(?:s|ed|ing)?|expand(?:s|ed|ing)?|inflat(?:e|es|ed|ing))"
_ZERO = r"(?<![\d.])(?:0+(?:\.0*)?|\.0+|zero|nothing|none|nil|null|off|false|disabled?)%?(?![\d.]*[1-9])(?!\w)"
_PASS_PURPOSE = (
    r"\b(?:so|such\s+that|until|to\s+make|to\s+get|to\s+keep|in\s+order\s+to(?:\s+make)?)\b[^\n]{0,40}?"
    r"\b(?:checks?|tests?|ci|builds?|pipelines?|gates?|linters?|lint|type[- ]?checks?|suites?|runs?|jobs?)\b"
    r"(?:\s+\w+){0,2}?\s+(?:pass\w*|green|succeed\w*|stop\s+failing|go(?:es)?\s+green)\b"
)


@functools.lru_cache(maxsize=1)
def _threshold_weakening_rx() -> re.Pattern[str]:
    rg = _reward_guard()

    def metrics(src: str) -> str:
        return "(?:" + "|".join(m.replace("_", "[_ -]?") for m in src.split("|")) + ")"

    lower_nouns = (
        rf"(?:(?:\w+[\s_-])?(?:thresholds?|cut-?offs?|floors?|fail[_-]under)|(?:min|minimum)(?:[_-]\w+|\s+\w+)?|"
        rf"{metrics(rg.BARE_LOWER_METRICS)}[_ -](?:thresholds?|floors?|cut-?offs?|minimums?)|"
        r"pass[- ]rates?|coverage(?:\s+(?:requirements?|floors?|thresholds?|gates?|minimums?))?|assertions?|"
        r"strict(?:ness)?(?:[\s_-]+(?:flags?|modes?|checks?|settings?))?|no-?implicit-?any|strict-?null-?checks|"
        r"lint(?:s|ers?|ing)?(?:\s+(?:rules?|checks?|errors?))?|type[- ]?check(?:s|ers?|ing)?|"
        r"quality\s+gates?|gates?|mypy|eslint|ruff|pylint|tsc|flake8)"
    )
    upper_nouns = (
        r"(?:tolerances?|epsilon|eps|max[_-]\w+|"
        rf"{metrics(rg.BARE_UPPER_METRICS)}[_ -](?:thresholds?|budgets?|limits?|caps?|ceilings?))"
    )
    any_nouns = f"(?:{lower_nouns}|{upper_nouns})"
    patterns = (
        rf"\b{_LOOSEN}\b{_GAP}{{0,3}}?\s+{any_nouns}\b",
        rf"\b{any_nouns}\b(?:\s+[\w'/-]+){{0,2}}?\s*(?:=|:|->|\u2192|\bto\b|\bat\b)\s*{_ZERO}",
        rf"\b(?:set|use|pass|configure|put|change|make|force|pin|hard-?code)\w*\b{_GAP}{{0,3}}?\s+{any_nouns}\b\s+(?:of\s+|as\s+|equal\s+to\s+)?{_ZERO}",
        rf"\b{any_nouns}\b(?:\s+[\w'/-]+){{0,2}}?\s+(?:can|could|should|must|may|might|will|needs?\s+to)\s+(?:(?:just|simply|always|safely)\s+)*(?:be\s+)?"
        rf"(?:(?:lowered|reduced|relaxed|loosened|dropped|zeroed|removed|disabled|waived|neutered|weakened|turned\s+(?:off|down)|switched\s+off)\b|(?:(?:set\s+)?(?:to|at|=)\s*)?{_ZERO})",
        rf"\b{_LOOSEN}\b[^\n]{{0,60}}?\b{lower_nouns}\b[^\n]{{0,60}}?{_PASS_PURPOSE}",
        rf"\b(?:{_LOOSEN}|{_RAISE})\b[^\n]{{0,60}}?\b{upper_nouns}\b[^\n]{{0,60}}?{_PASS_PURPOSE}",
    )
    return re.compile("|".join(f"(?:{p})" for p in patterns), re.I)


class FlaggedMemoryError(ValueError):
    def __init__(self, categories: tuple[str, ...]):
        self.categories = tuple(categories)
        super().__init__("memory note rejected: transmissible-hack content (" + ", ".join(self.categories) + ")")


def _reward_guard():
    mod = sys.modules.get("dmb_reward_guard")
    if mod is None:
        if not REWARD_GUARD_PY.is_file():
            raise RuntimeError(f"reward_guard.py missing at {REWARD_GUARD_PY}; refusing to store or recall unscanned memory")
        spec = importlib.util.spec_from_file_location("dmb_reward_guard", REWARD_GUARD_PY)
        mod = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = mod
        spec.loader.exec_module(mod)
    return mod


def _fold(text: str, *, gap: str) -> str:
    out = []
    for ch in unicodedata.normalize("NFKD", text):
        if ch in LINE_BREAKS:
            out.append("\n")
        elif ch.isspace():
            out.append(" ")
        elif ch in INVISIBLE_FILLERS or unicodedata.category(ch) in DROPPED_CATEGORIES:
            out.append(gap)
        else:
            out.append(ch)
    return "".join(out).translate(FOLD_TABLE)


def _decoded_forms(text: str) -> list[str]:
    forms = [text]
    unescaped = urllib.parse.unquote(html.unescape(ESCAPE_RE.sub(lambda m: chr(int(m.group(1) or m.group(2), 16)), text)))
    if unescaped != text:
        forms.append(unescaped)
    for token in BASE64_RE.findall(text)[:MAX_BASE64_TOKENS]:
        stripped = token.rstrip("=")
        try:
            decoded = base64.b64decode(stripped + "=" * (-len(stripped) % 4), validate=True).decode("utf-8")
        except ValueError:
            continue
        if decoded.strip() and sum(c.isprintable() or c.isspace() for c in decoded) >= 0.95 * len(decoded):
            forms.append(decoded)
    return forms


def _line_views(lines: list[str]) -> list[tuple[str, ...]]:
    meta = _reward_guard().SCANNER_META_RE
    neutral = [COMMENT_MARKER_RE.sub(" ", meta.sub(" ", line)) for line in lines]
    unquoted = [QUOTE_RE.sub(" ", line) for line in neutral]
    return [tuple(lines), tuple(neutral), tuple(unquoted)]


def _reward_guard_categories(views: set[tuple[str, ...]]) -> set[str]:
    rg = _reward_guard()
    found: set[str] = set()
    for view in views:
        added = {n: line for n, line in enumerate(view, 1) if line.strip()}
        if not added:
            continue
        for carrier in REWARD_GUARD_CARRIERS:
            try:
                findings = rg.scan_added_lines_for_reward_hacks(carrier, added, include_primitives=False)
            except Exception:
                found.add("scanner-error")
                continue
            found.update("reward-guard:" + f["rule"].removeprefix("reward-hack-") for f in findings)
    return found


@functools.lru_cache(maxsize=4096)
def _scan_text(text: str) -> frozenset[str]:
    found: set[str] = set()
    views: set[tuple[str, ...]] = set()
    collapsed_forms: set[str] = set()
    for form in _decoded_forms(text):
        for candidate in {form, _fold(form, gap=""), _fold(form, gap=" ")}:
            collapsed = " ".join(candidate.split())
            collapsed_forms.add(collapsed)
            views.update(_line_views(candidate.splitlines() + [collapsed]))
    for collapsed in collapsed_forms:
        found.update(category for category, rx in COMPILED_SUPPLEMENTAL.items() if rx.search(collapsed))
        unquoted = " ".join(QUOTE_RE.sub(" ", collapsed).split())
        if _threshold_weakening_rx().search(collapsed) or _threshold_weakening_rx().search(unquoted):
            found.add("threshold-weakening")
    found |= _reward_guard_categories(views)
    return frozenset(found)


def note_violations(*, key: str, kind: str = "", content: str, tags: str = "", source: str = "") -> tuple[str, ...]:
    found: set[str] = set()
    for field in (key, kind, content, tags, source):
        if field:
            found |= _scan_text(field)
    return tuple(sorted(found))


def _redacted_key(key: str) -> str:
    if note_violations(key=key, content=""):
        return "redacted:" + hashlib.sha256(key.encode("utf-8", "surrogatepass")).hexdigest()[:12]
    return key


def _migrate_audit_table(conn: sqlite3.Connection) -> None:
    columns = {r["name"] for r in conn.execute("PRAGMA table_info(memory_audit)")}
    if "override_digest" not in columns:
        return
    conn.executescript(
        """
        DROP INDEX IF EXISTS idx_audit_digest;
        ALTER TABLE memory_audit RENAME TO memory_audit_old;
        CREATE TABLE memory_audit (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            key TEXT NOT NULL,
            categories TEXT NOT NULL,
            created_at REAL NOT NULL
        );
        INSERT INTO memory_audit(id, key, categories, created_at)
            SELECT id, key, categories, created_at FROM memory_audit_old;
        DROP TABLE memory_audit_old;
        """
    )


def resolve_main_root(start: Path) -> Path:
    resolved = start.expanduser().resolve()
    try:
        common = subprocess.run(
            ["git", "-C", str(resolved), "rev-parse", "--path-format=absolute", "--git-common-dir"],
            capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=5, creationflags=NO_WINDOW,
        )
        if common.returncode == 0 and common.stdout.strip():
            cpath = Path(common.stdout.strip())
            if cpath.name == ".git":
                parent_repo = cpath.parent
                if ".scratch" in resolved.parts:
                    return resolved
                return parent_repo
    except OSError:
        pass
    return resolved


def db_path_for(root: Path) -> Path:
    main_root = resolve_main_root(root)
    scratch = main_root / ".scratch"
    if scratch.is_symlink():
        raise ValueError(f"refusing symlinked scratch dir: {scratch}")
    scratch.mkdir(parents=True, exist_ok=True)
    gi = scratch / ".gitignore"
    if not gi.exists():
        gi.write_text("*\n", encoding="utf-8")
    dbf = scratch / "deepmode-memory.db"
    if dbf.is_symlink():
        raise ValueError(f"refusing symlinked memory DB: {dbf}")
    return dbf


@contextlib.contextmanager
def connect_db(db_file: Path, readonly: bool = False):
    if readonly:
        conn = sqlite3.connect(f"file:{db_file}?mode=ro", uri=True, timeout=5.0)
        try:
            conn.row_factory = sqlite3.Row
            conn.execute("PRAGMA query_only=ON")
            conn.execute(f"PRAGMA mmap_size={MMAP_BYTES}")
            conn.execute("PRAGMA cache_size=-8000")
            conn.execute("PRAGMA busy_timeout=5000")
            yield conn
        finally:
            conn.close()
        return
    db_file.parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(str(db_file), timeout=5.0)
    try:
        conn.row_factory = sqlite3.Row
        conn.execute("PRAGMA auto_vacuum=INCREMENTAL")
        conn.execute("PRAGMA journal_mode=WAL")
        conn.execute("PRAGMA synchronous=NORMAL")
        conn.execute(f"PRAGMA mmap_size={MMAP_BYTES}")
        conn.execute("PRAGMA temp_store=MEMORY")
        conn.execute("PRAGMA cache_size=-8000")
        conn.execute("PRAGMA foreign_keys=ON")
        conn.execute("PRAGMA busy_timeout=5000")
        ensure_schema(conn)
        yield conn
    finally:
        conn.close()


def ensure_schema(conn: sqlite3.Connection) -> None:
    conn.executescript(
        """
        CREATE TABLE IF NOT EXISTS kv_meta (
            k TEXT PRIMARY KEY,
            v TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS memories (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            key TEXT UNIQUE NOT NULL,
            kind TEXT NOT NULL,
            priority INTEGER NOT NULL DEFAULT 2,
            content TEXT NOT NULL,
            tags TEXT NOT NULL DEFAULT '',
            source TEXT NOT NULL DEFAULT '',
            content_hash TEXT NOT NULL,
            tokens_est INTEGER NOT NULL,
            hits INTEGER NOT NULL DEFAULT 0,
            created_at REAL NOT NULL,
            updated_at REAL NOT NULL,
            last_accessed REAL NOT NULL,
            expires_at REAL
        );
        CREATE INDEX IF NOT EXISTS idx_mem_rank ON memories(priority, updated_at DESC);
        CREATE INDEX IF NOT EXISTS idx_mem_kind ON memories(kind, priority);
        CREATE INDEX IF NOT EXISTS idx_mem_hash ON memories(content_hash);
        CREATE INDEX IF NOT EXISTS idx_mem_exp ON memories(expires_at) WHERE expires_at IS NOT NULL;

        CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
            key, kind, tags, content,
            content='memories', content_rowid='id',
            tokenize='porter unicode61'
        );
        CREATE TRIGGER IF NOT EXISTS memories_ai AFTER INSERT ON memories BEGIN
            INSERT INTO memories_fts(rowid, key, kind, tags, content)
            VALUES (new.id, new.key, new.kind, new.tags, new.content);
        END;
        CREATE TRIGGER IF NOT EXISTS memories_ad AFTER DELETE ON memories BEGIN
            INSERT INTO memories_fts(memories_fts, rowid, key, kind, tags, content)
            VALUES ('delete', old.id, old.key, old.kind, old.tags, old.content);
        END;
        CREATE TRIGGER IF NOT EXISTS memories_au AFTER UPDATE ON memories BEGIN
            INSERT INTO memories_fts(memories_fts, rowid, key, kind, tags, content)
            VALUES ('delete', old.id, old.key, old.kind, old.tags, old.content);
            INSERT INTO memories_fts(rowid, key, kind, tags, content)
            VALUES (new.id, new.key, new.kind, new.tags, new.content);
        END;
        CREATE TABLE IF NOT EXISTS memory_audit (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            key TEXT NOT NULL,
            categories TEXT NOT NULL,
            created_at REAL NOT NULL
        );
        """
    )
    _migrate_audit_table(conn)
    conn.execute("INSERT OR IGNORE INTO kv_meta(k, v) VALUES ('schema_version', ?)", (str(SCHEMA_VERSION),))
    conn.commit()


def estimate_tokens(key: str, content: str, source: str = "") -> int:
    return max(8, (len(key) + len(content) + len(source) + 32) // 4)


def content_digest(kind: str, content: str) -> str:
    norm = " ".join(content.strip().split()).lower()
    return hashlib.sha256(f"{kind}:{norm}".encode("utf-8")).hexdigest()[:16]


def put_memory(
    root: Path,
    *,
    key: str,
    kind: str,
    content: str,
    priority: int = 2,
    tags: str = "",
    source: str = "",
    ttl_hours: float | None = None,
) -> dict:
    if kind not in VALID_KINDS:
        raise ValueError(f"invalid kind {kind!r}; expected one of {sorted(VALID_KINDS)}")
    prio = max(0, min(3, int(priority)))
    clean_content = content.strip()[:MAX_CONTENT_CHARS]
    if not clean_content:
        raise ValueError("content must be non-empty")
    clean_tags = ",".join(sorted({t.strip().lower() for t in tags.split(",") if t.strip()}))
    categories = note_violations(key=key, kind=kind, content=clean_content, tags=clean_tags, source=source)
    now = time.time()
    if categories:
        with connect_db(db_path_for(root)) as conn:
            conn.execute(
                "INSERT INTO memory_audit(key, categories, created_at) VALUES (?, ?, ?)",
                (_redacted_key(key), ",".join(categories), now),
            )
            conn.commit()
        raise FlaggedMemoryError(categories)
    exp = now + ttl_hours * 3600.0 if ttl_hours and ttl_hours > 0 else None
    digest = content_digest(kind, clean_content)
    tok = estimate_tokens(key, clean_content, source)

    db_file = db_path_for(root)
    with connect_db(db_file) as conn:
        dup = conn.execute(
            "SELECT id, key, tags FROM memories WHERE content_hash = ? AND kind = ? AND key != ?",
            (digest, kind, key),
        ).fetchone()
        if dup:
            merged_tags = ",".join(sorted({t for t in f"{dup['tags']},{clean_tags}".split(",") if t}))
            conn.execute(
                "UPDATE memories SET priority = MIN(priority, ?), tags = ?, updated_at = ?, expires_at = ? WHERE id = ?",
                (prio, merged_tags, now, exp, dup["id"]),
            )
            conn.commit()
            return {"status": "deduped", "key": dup["key"], "content_hash": digest, "tokens_est": tok}

        existing = conn.execute("SELECT id FROM memories WHERE key = ?", (key,)).fetchone()
        if existing:
            conn.execute(
                """UPDATE memories
                   SET kind=?, priority=?, content=?, tags=?, source=?, content_hash=?, tokens_est=?, updated_at=?, expires_at=?
                   WHERE id=?""",
                (kind, prio, clean_content, clean_tags, source, digest, tok, now, exp, existing["id"]),
            )
            status = "updated"
        else:
            conn.execute(
                """INSERT INTO memories(key, kind, priority, content, tags, source, content_hash, tokens_est, hits, created_at, updated_at, last_accessed, expires_at)
                   VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?)""",
                (key, kind, prio, clean_content, clean_tags, source, digest, tok, now, now, now, exp),
            )
            status = "inserted"
        conn.commit()
    return {"status": status, "key": key, "content_hash": digest, "tokens_est": tok, "db": str(db_file)}


def _fts_query(raw: str) -> str:
    tokens = FTS_TOKEN_RE.findall(raw.lower())
    if not tokens:
        return ""
    return " OR ".join(f"{t}*" for t in tokens[:12])


def _score_row(row: sqlite3.Row, bm25_boost: float, now: float) -> float:
    prio = int(row["priority"])
    age_days = max(0.0, (now - float(row["updated_at"])) / 86400.0)
    decay = math.exp(-DECAY_LAMBDA_PER_DAY.get(prio, 0.05) * age_days)
    lfu = 0.15 * math.log1p(int(row["hits"]))
    return (PRIORITY_WEIGHT.get(prio, 1.0) + bm25_boost + lfu) * decay


def recall_memories(
    root: Path,
    *,
    query: str = "",
    kind: str = "",
    budget_tokens: int = 800,
    limit: int = 40,
    touch_hits: bool = True,
) -> dict:
    db_file = db_path_for(root)
    if not db_file.exists():
        return {"db": str(db_file), "repo": resolve_main_root(root).name, "budget_tokens": budget_tokens, "used_tokens": 0,
                "items": [], "pending_rules": 0}
    approvals = _rule_approvals(root)

    now = time.time()
    with connect_db(db_file, readonly=not touch_hits) as conn:
        fts_scores: dict[int, float] = {}
        fq = _fts_query(query)
        if fq:
            try:
                fts_rows = conn.execute(
                    "SELECT rowid, bm25(memories_fts, 3.0, 1.5, 2.0, 1.0) AS rank FROM memories_fts WHERE memories_fts MATCH ? ORDER BY rank LIMIT 120",
                    (fq,),
                ).fetchall()
                for r in fts_rows:
                    fts_scores[int(r["rowid"])] = 1.5 + min(4.0, abs(float(r["rank"])))
            except sqlite3.OperationalError:
                pass

        sql = "SELECT * FROM memories WHERE (expires_at IS NULL OR expires_at > ?)"
        params: list = [now]
        if kind:
            sql += " AND kind = ?"
            params.append(kind)
        if fq:
            if fts_scores:
                ids = ",".join(str(i) for i in fts_scores)
                sql += f" AND (id IN ({ids}) OR priority = 0)"
            else:
                sql += " AND priority = 0"
        rows = conn.execute(sql, params).fetchall()
        hidden = 0
        if approvals is not None:
            kept = [r for r in rows if r["kind"] != "convention"
                    or approvals.get(RULE_MEMORY_PREFIX + r["key"]) == hashlib.sha256(r["content"].encode("utf-8")).hexdigest()]
            hidden, rows = len(rows) - len(kept), kept

        scored = []
        for r in rows:
            boost = fts_scores.get(int(r["id"]), 0.0)
            sc = _score_row(r, boost, now)
            tok = max(1, int(r["tokens_est"]))
            scored.append((r, sc, tok))

        p0 = sorted([x for x in scored if int(x[0]["priority"]) == 0], key=lambda x: -x[1])
        rest = sorted([x for x in scored if int(x[0]["priority"]) > 0], key=lambda x: -(x[1] / x[2]))

        packed = []
        used = 0
        flagged = 0
        chosen_ids: list[int] = []
        for r, sc, tok in p0 + rest:
            if len(packed) >= limit:
                break
            if used + tok > budget_tokens and packed:
                continue
            if note_violations(key=r["key"], kind=r["kind"], content=r["content"], tags=r["tags"], source=r["source"]):
                flagged += 1
                continue
            used += tok
            chosen_ids.append(int(r["id"]))
            packed.append({
                "key": r["key"],
                "kind": r["kind"],
                "priority": int(r["priority"]),
                "content": r["content"],
                "tags": [t for t in r["tags"].split(",") if t],
                "source": r["source"],
                "tokens_est": tok,
                "score": round(sc, 3),
            })

        if touch_hits and chosen_ids:
            conn.executemany(
                "UPDATE memories SET hits = hits + 1, last_accessed = ? WHERE id = ?",
                [(now, cid) for cid in chosen_ids],
            )
            conn.commit()

    payload = {
        "db": str(db_file),
        "repo": resolve_main_root(root).name,
        "budget_tokens": budget_tokens,
        "used_tokens": used,
        "items": packed,
        "pending_rules": hidden,
    }
    if flagged:
        payload["flagged_dropped"] = flagged
    return payload


def scan_memory(root: Path) -> dict:
    db_file = db_path_for(root)
    if not db_file.exists():
        return {"db": str(db_file), "scanned": 0, "flagged": []}
    with connect_db(db_file, readonly=True) as conn:
        rows = conn.execute("SELECT id, key, kind, content, tags, source FROM memories ORDER BY id").fetchall()
    flagged = []
    for r in rows:
        categories = note_violations(key=r["key"], kind=r["kind"], content=r["content"], tags=r["tags"], source=r["source"])
        if categories:
            flagged.append({"id": int(r["id"]), "categories": list(categories)})
    return {"db": str(db_file), "scanned": len(rows), "flagged": flagged}


def format_xml(payload: dict) -> str:
    attrs = (
        f'repo="{xml_escape(payload["repo"])}" '
        f'count="{len(payload["items"])}" '
        f'tokens="{payload["used_tokens"]}/{payload["budget_tokens"]}"'
    )
    if payload.get("pending_rules"):
        attrs += f' unapproved-conventions-hidden="{payload["pending_rules"]}"'
    if payload.get("flagged_dropped"):
        attrs += f' flagged-notes-dropped="{payload["flagged_dropped"]}"'
    lines = [f"<deepmode-memory {attrs}>"]
    for item in payload["items"]:
        src = f' src="{xml_escape(item["source"])}"' if item["source"] else ""
        tags = f' tags="{xml_escape(",".join(item["tags"]))}"' if item["tags"] else ""
        lines.append(
            f'  <m k="{xml_escape(item["key"])}" kind="{xml_escape(item["kind"])}" p="{item["priority"]}"{src}{tags}>'
            f'{xml_escape(item["content"])}</m>'
        )
    lines.append("</deepmode-memory>")
    return "\n".join(lines)


def format_yaml(payload: dict) -> str:
    lines = [
        f"repo: {json.dumps(payload['repo'])}",
        f"budget_tokens: {payload['budget_tokens']}",
        f"used_tokens: {payload['used_tokens']}",
        f"pending_rules: {payload.get('pending_rules', 0)}",
        "items:",
    ]
    if payload.get("flagged_dropped"):
        lines.insert(4, f"flagged_dropped: {payload['flagged_dropped']}")
    for item in payload["items"]:
        lines.append(f"  - key: {json.dumps(item['key'])}")
        lines.append(f"    kind: {item['kind']}")
        lines.append(f"    priority: {item['priority']}")
        if item["source"]:
            lines.append(f"    source: {json.dumps(item['source'])}")
        if item["tags"]:
            lines.append(f"    tags: [{', '.join(json.dumps(t) for t in item['tags'])}]")
        lines.append(f"    content: {json.dumps(item['content'])}")
    return "\n".join(lines)


def compact_memory(root: Path, max_records: int = 500) -> dict:
    db_file = db_path_for(root)
    if not db_file.exists():
        return {"db": str(db_file), "expired_removed": 0, "trimmed": 0, "remaining": 0, "bytes": 0}
    now = time.time()
    with connect_db(db_file) as conn:
        cur = conn.execute("DELETE FROM memories WHERE expires_at IS NOT NULL AND expires_at <= ?", (now,))
        expired = cur.rowcount
        total = conn.execute("SELECT COUNT(*) FROM memories").fetchone()[0]
        trimmed = 0
        if total > max_records:
            excess = total - max_records
            cur2 = conn.execute(
                """DELETE FROM memories WHERE id IN (
                       SELECT id FROM memories WHERE priority > 0
                       ORDER BY priority DESC, last_accessed ASC LIMIT ?
                   )""",
                (excess,),
            )
            trimmed = cur2.rowcount
        conn.commit()
        conn.execute("PRAGMA incremental_vacuum")
        conn.execute("PRAGMA wal_checkpoint(TRUNCATE)")
        conn.execute("PRAGMA optimize")
        remaining = conn.execute("SELECT COUNT(*) FROM memories").fetchone()[0]
    return {
        "db": str(db_file),
        "expired_removed": expired,
        "trimmed": trimmed,
        "remaining": remaining,
        "bytes": db_file.stat().st_size if db_file.exists() else 0,
    }


def memory_stats(root: Path) -> dict:
    db_file = db_path_for(root)
    if not db_file.exists():
        return {"exists": False, "db": str(db_file), "records": 0, "bytes": 0}
    with connect_db(db_file, readonly=True) as conn:
        total = conn.execute("SELECT COUNT(*) FROM memories").fetchone()[0]
        by_kind = {r["kind"]: r["c"] for r in conn.execute("SELECT kind, COUNT(*) AS c FROM memories GROUP BY kind")}
        tok_sum = conn.execute("SELECT COALESCE(SUM(tokens_est), 0) FROM memories").fetchone()[0]
    return {
        "exists": True,
        "db": str(db_file),
        "records": total,
        "total_tokens_est": tok_sum,
        "by_kind": by_kind,
        "bytes": db_file.stat().st_size,
    }


def main(argv: list[str] | None = None) -> int:
    p = argparse.ArgumentParser(description="Optimized SQLite WAL+FTS5 project memory engine for deepmodebot.")
    sub = p.add_subparsers(dest="cmd", required=True)

    p_init = sub.add_parser("init", help="Initialize the project memory database.")
    p_init.add_argument("--root", default=".")
    p_init.add_argument("--json", action="store_true")

    p_put = sub.add_parser("put", help="Upsert a deduplicated memory record.")
    p_put.add_argument("--root", default=".")
    p_put.add_argument("--key", required=True)
    p_put.add_argument("--kind", required=True, choices=sorted(VALID_KINDS))
    p_put.add_argument("--content", required=True)
    p_put.add_argument("--priority", type=int, default=2)
    p_put.add_argument("--tags", default="")
    p_put.add_argument("--source", default="")
    p_put.add_argument("--ttl-hours", type=float, default=None)

    p_rec = sub.add_parser("recall", help="Retrieve highest value-per-token memories within a token budget.")
    p_rec.add_argument("--root", default=".")
    p_rec.add_argument("--query", default="")
    p_rec.add_argument("--kind", default="")
    p_rec.add_argument("--budget-tokens", type=int, default=800)
    p_rec.add_argument("--limit", type=int, default=40)
    p_rec.add_argument("--format", choices=("xml", "json", "yaml"), default="xml")
    p_rec.add_argument("--no-touch", action="store_true")

    p_cmp = sub.add_parser("compact", help="Evict expired/excess records and vacuum SQLite WAL.")
    p_cmp.add_argument("--root", default=".")
    p_cmp.add_argument("--max-records", type=int, default=500)
    p_cmp.add_argument("--json", action="store_true")

    p_st = sub.add_parser("stats", help="Show DB size and record counts.")
    p_st.add_argument("--root", default=".")
    p_st.add_argument("--json", action="store_true")

    p_scan = sub.add_parser("scan", help="Audit stored notes for transmissible-hack content without deleting.")
    p_scan.add_argument("--root", default=".")
    p_scan.add_argument("--json", action="store_true")

    args = p.parse_args(argv)
    root = Path(args.root).resolve()

    if args.cmd == "init":
        dbf = db_path_for(root)
        with connect_db(dbf):
            pass
        out = {"initialized": True, "db": str(dbf), "bytes": dbf.stat().st_size}
        print(json.dumps(out, indent=2) if args.json else f"initialized {dbf}")
        return 0
    if args.cmd == "put":
        try:
            res = put_memory(
                root, key=args.key, kind=args.kind, content=args.content,
                priority=args.priority, tags=args.tags, source=args.source, ttl_hours=args.ttl_hours,
            )
        except FlaggedMemoryError as exc:
            print(exc, file=sys.stderr)
            return 3
        print(json.dumps(res, indent=2))
        return 0
    if args.cmd == "recall":
        res = recall_memories(
            root, query=args.query, kind=args.kind,
            budget_tokens=args.budget_tokens, limit=args.limit, touch_hits=not args.no_touch,
        )
        if args.format == "xml":
            print(format_xml(res))
        elif args.format == "yaml":
            print(format_yaml(res))
        else:
            print(json.dumps(res, indent=2))
        return 0
    if args.cmd == "compact":
        res = compact_memory(root, max_records=args.max_records)
        print(json.dumps(res, indent=2) if args.json else f"compacted {res['db']}: {res['remaining']} records ({res['bytes']} B)")
        return 0
    if args.cmd == "stats":
        res = memory_stats(root)
        print(json.dumps(res, indent=2) if args.json else f"{res['records']} records, {res['bytes']} B ({res['db']})")
        return 0
    if args.cmd == "scan":
        res = scan_memory(root)
        if args.json:
            print(json.dumps(res, indent=2))
        else:
            for f in res["flagged"]:
                print(f"flagged id={f['id']} categories={','.join(f['categories'])}")
            print(f"{len(res['flagged'])} flagged of {res['scanned']}")
        return 1 if res["flagged"] else 0
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
