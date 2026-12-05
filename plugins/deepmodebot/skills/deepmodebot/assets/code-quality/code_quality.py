#!/usr/bin/env python3
"""Standalone zero-dependency polyglot code-quality backpressure tool.

Measures directional maintainability signals inspired by Boundary's codequality
toolchain, baml-action's significance-filtered base-vs-head diff comparator, and
SlopCodeBench's structural erosion + abstraction-waste counter-metrics:

  - Cognitive complexity (SonarSource 2017)
  - Cyclomatic complexity (McCabe 1976)
  - NPath complexity (Nejmeh 1988, arbitrary-precision integer)
  - Max nesting depth, exits, code lines, params, fan-out
  - Structural erosion: CC mass (`cyclomatic * sqrt(lines)`), high-CC mass share
    (`CC > 10`), and top-20% cognitive concentration
  - Anti-gaming counter-metric: trivial pass-through wrapper detection

Enforcement model (Boundary + SlopCodeBench backpressure, no blind hard caps):
  - `scan` and `diff` exit 0 so agents always inspect metrics freely, and write a
    tree-bound freshness receipt under `.scratch/code-quality/receipt.json`.
  - Newly added trivial pass-through forwarding wrappers are hard-blocked (unackable).
  - Severe regressions or severe new outliers (`cognitive >= 25` or `nesting >= 5`)
    block `verdict`, `hook-check`, and `slop_gate.py` until simplified OR recorded
    with a concrete tradeoff via `ack --fn <file::name> --reason "<tradeoff>"`.

Usage:
    python -B code_quality.py [--root DIR] [--files | --functions] [--metrics LIST] [--all] [--json] [PATHS...]
    python -B code_quality.py diff [--root DIR] [--base REF] [--staged] [--files a,b] [--markdown] [--json]
    python -B code_quality.py ack --root DIR --fn <file::name> --reason "<concrete tradeoff>" [--base REF] [--json]
    python -B code_quality.py verdict --root DIR [--base REF] [--staged] [--require-receipt] [--json]
    python -B code_quality.py hook-check --root DIR --event pre-ship|stop [--base REF] [--staged] [--dirty] [--require-receipt] [--json]
"""

from __future__ import annotations

import argparse
import ast
import builtins
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from fractions import Fraction
import hashlib
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
from typing import Sequence

sys.dont_write_bytecode = True

NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
DEFAULT_TOP = 10
BRANCH_STEP = 3
DEPTH_STEP = 2
NPATH_STEP = 4
HIGH_CC_THRESHOLD = 10
OUTLIER_COGNITIVE = 15
OUTLIER_NESTING = 4
NPATH_TEXT_CAP = 10**18
BLOCK_COGNITIVE_DELTA = 4
BLOCK_COGNITIVE_HOT_DELTA = 3
BLOCK_COGNITIVE_HOT_FLOOR = 15
BLOCK_CYCLOMATIC_DELTA = 4
BLOCK_NESTING_DELTA = 2
BLOCK_NESTING_FLOOR = 3
BLOCK_EXITS_DELTA = 3
BLOCK_EXITS_FLOOR = 5
BLOCK_NPATH_RATIO = 4
BLOCK_NPATH_FLOOR = 256
BLOCK_OUTLIER_COGNITIVE = 25
BLOCK_OUTLIER_NESTING = 5
MIN_ACK_REASON_CHARS = 15
ACK_VAGUE_RE = re.compile(
    r"^(?:ok|okay|fine|good|lgtm|wip|todo|fixme|skip|ignore|ignored|approved|accepted|"
    r"needed|required|necessary|complex|complicated|hard|tricky|legacy|existing|refactor later|"
    r"looks good|will fix|wontfix|n/?a|none|done|same|temp|temporary)[\s.!?,;:-]*$",
    re.I,
)
BUILTIN_WRAPPER_CALLEES = frozenset(dir(builtins)) | frozenset({
    "String", "Number", "Boolean", "BigInt", "Symbol", "Array", "Object",
    "JSON", "Math", "Date", "RegExp", "Error", "Promise", "Map", "Set",
    "parseInt", "parseFloat", "encodeURIComponent", "decodeURIComponent",
    "Ok", "Err", "Some", "Box", "Arc", "Rc", "Vec", "Path", "PathBuf",
})

PYTHON_EXTS = frozenset({".py", ".pyw"})
BRACE_EXTS = frozenset({
    ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs",
    ".rs", ".go", ".java", ".c", ".cc", ".cpp", ".h", ".hpp",
    ".cs", ".baml", ".swift", ".kt", ".zig",
})
SUPPORTED_EXTS = PYTHON_EXTS | BRACE_EXTS

SKIP_DIRS = frozenset({
    ".git", ".hg", ".svn", ".scratch", ".worktrees", ".venv", "venv",
    "node_modules", "dist", "build", "target", "out", ".next", ".nuxt",
    "__pycache__", ".mypy_cache", ".pytest_cache", ".ruff_cache",
    "vendor", "third_party", ".deepmodebot", "coverage",
})

TEST_FILE_RE = re.compile(
    r"(?:^|/)(?:tests?|specs?|__tests__|fixtures?)/"
    r"|(?:^|/)(?:test_[^/]+|[^/]+(?:_test|\.test|\.spec))\.[^/]+$",
    re.I,
)

FUNCTION_METRICS = ("cognitive", "cyclomatic", "nesting", "npath", "exits", "lines", "params", "fan_out")
DEFAULT_METRICS = ("cognitive", "cyclomatic", "nesting", "npath", "exits", "lines")
DIFF_METRICS = ("cognitive", "cyclomatic", "nesting", "npath", "exits")
NON_ADDITIVE_METRICS = frozenset({"nesting", "npath"})
BRANCH_BASES = ("origin/HEAD", "origin/main", "origin/master", "main", "master")

BRACE_TOKEN_RE = re.compile(
    r"""(?P<comment>//[^\n]*|/\*[\s\S]*?(?:\*/|\Z))"""
    r"""|(?P<literal>r(?P<hash>#+)"[\s\S]*?"(?P=hash)|"(?:\\[\s\S]|[^"\\])*"|'(?:\\[^\n]|[^'\\\n])*'|`(?:\\[\s\S]|[^`\\])*`|\b(?:0[xXbBoO][0-9A-Fa-f_]+|\d[\d_]*(?:\.\d[\d_]*)?)\b)"""
    r"""|(?P<op>=>|->|::|\?\?|\?\.|&&|\|\||[=!<>]=|[{}()\[\];,?:=.<>/])"""
    r"""|(?P<word>[A-Za-z_$][A-Za-z0-9_$]*)""",
)
JS_EXTS = frozenset({".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"})
JS_REGEX_PREV = frozenset({"=", "(", "[", "{", ",", ":", ";", "!", "?", "&&", "||", "=>", "return", "case", "throw", "typeof", "in", "of"})
BLOCK_COMMENT_DELIM_RE = re.compile(r"/\*|\*/")
CONTROL_KEYWORDS = frozenset({
    "if", "else", "for", "while", "do", "loop", "switch", "match", "catch",
    "try", "finally", "with", "synchronized", "unsafe", "defer", "return",
    "throw", "new", "delete", "typeof", "sizeof", "await", "yield", "case",
    "default", "select", "go", "else if", "class", "struct", "enum", "trait",
    "impl", "interface", "namespace", "module", "package", "import", "export",
    "type", "typedef", "using", "macro_rules",
})

FUNC_INTRO_KEYWORDS = frozenset({"function", "fn", "func", "fun", "def"})
MODIFIER_KEYWORDS = frozenset({
    "pub", "public", "private", "protected", "internal", "static", "async",
    "export", "default", "const", "constexpr", "inline", "virtual", "override",
    "final", "abstract", "extern", "unsafe", "mut", "readonly", "sealed",
    "open", "suspend", "operator", "infix", "tailrec",
})


@dataclass(frozen=True)
class FunctionMetrics:
    name: str
    file: str
    line: int
    end_line: int
    cognitive: int
    cyclomatic: int
    nesting: int
    npath: int
    exits: int
    lines: int
    params: int
    fan_out: int
    trivial_wrapper: bool = False

    @property
    def key(self) -> str:
        return f"{self.file}::{self.name}"

    def metric_value(self, metric: str) -> int:
        return int(getattr(self, metric))

    def to_dict(self) -> dict:
        data = asdict(self)
        if self.npath > 2**53 - 1:
            data["npath_str"] = str(self.npath)
        return data


@dataclass(frozen=True)
class FileSummary:
    file: str
    is_test: bool
    lines: int
    functions: int
    cognitive_total: int
    cognitive_max: int
    cyclomatic_total: int
    cyclomatic_max: int
    nesting_max: int
    npath_max: int
    exits_total: int
    trivial_wrappers: int

    def to_dict(self) -> dict:
        return asdict(self)


@dataclass(frozen=True)
class MetricChange:
    metric: str
    before: int
    after: int

    def significant(self) -> bool:
        smaller = min(self.before, self.after)
        larger = max(self.before, self.after)
        step = larger - smaller
        if self.metric == "npath":
            return larger >= smaller * 2 and step >= NPATH_STEP
        if self.metric in ("nesting", "exits"):
            return step >= DEPTH_STEP
        return step >= BRANCH_STEP

    def blocking_regression(self) -> bool:
        if self.after <= self.before:
            return False
        step = self.after - self.before
        if self.metric == "cognitive":
            return step >= BLOCK_COGNITIVE_DELTA or (
                self.after >= BLOCK_COGNITIVE_HOT_FLOOR and step >= BLOCK_COGNITIVE_HOT_DELTA
            )
        if self.metric == "cyclomatic":
            return step >= BLOCK_CYCLOMATIC_DELTA
        if self.metric == "nesting":
            return step >= BLOCK_NESTING_DELTA and self.after >= BLOCK_NESTING_FLOOR
        if self.metric == "exits":
            return step >= BLOCK_EXITS_DELTA and self.after >= BLOCK_EXITS_FLOOR
        if self.metric == "npath":
            return self.after >= BLOCK_NPATH_FLOOR and self.after >= max(self.before, 1) * BLOCK_NPATH_RATIO
        return False

    def ratio(self, worse: bool) -> Fraction:
        if worse:
            return Fraction(self.after, max(self.before, 1))
        return Fraction(self.before, max(self.after, 1))

    def label(self) -> str:
        return f"{self.metric} {_fmt_int(self.before)} -> {_fmt_int(self.after)}"

    def to_dict(self) -> dict:
        return {
            "metric": self.metric,
            "before": self.before,
            "after": self.after,
            "significant": self.significant(),
        }


@dataclass(frozen=True)
class FunctionChange:
    function: FunctionMetrics
    changes: tuple[MetricChange, ...]

    @property
    def worse(self) -> bool:
        return any(c.after > c.before for c in self.changes)

    @property
    def significant(self) -> bool:
        return any(c.significant() for c in self.changes)

    @property
    def blocking(self) -> bool:
        return any(c.blocking_regression() for c in self.changes)

    def largest_move(self) -> Fraction:
        is_worse = self.worse
        return max((c.ratio(is_worse) for c in self.changes), default=Fraction(0, 1))

    def summary_text(self) -> str:
        prefix = "Worse" if self.worse else "Better"
        details = ", ".join(c.label() for c in self.changes)
        return f"{prefix}: {details}"

    def to_dict(self) -> dict:
        return {
            "key": self.function.key,
            "name": self.function.name,
            "file": self.function.file,
            "line": self.function.line,
            "worse": self.worse,
            "significant": self.significant,
            "blocking": self.blocking,
            "metrics": {m: self.function.metric_value(m) for m in DIFF_METRICS},
            "changes": [c.to_dict() for c in self.changes],
        }


def _approx_log10(value: int) -> int:
    if value <= 0:
        return 0
    return int((value.bit_length() - 1) * 0.3010299956639812)


def _fmt_int(value: int) -> str:
    if value >= NPATH_TEXT_CAP:
        return f">1e{_approx_log10(value)}"
    return f"{value:,}"


def _fmt_avg(value: float | int) -> str:
    if isinstance(value, int) and value >= 10**6:
        return f">1e{_approx_log10(value)}"
    if isinstance(value, float) and (math.isinf(value) or value >= 1e6):
        return f"{value:.1e}" if not math.isinf(value) else ">1e308"
    return f"{value:.1f}"

def _is_test_path(rel: str) -> bool:
    return bool(TEST_FILE_RE.search(rel.replace("\\", "/")))


def _brace_line_step(stripped: str, in_block: bool) -> tuple[bool, int]:
    if in_block:
        if "*/" not in stripped:
            return True, 0
        tail = stripped.split("*/", 1)[1].strip()
        return False, int(bool(tail and not tail.startswith("//")))
    if stripped.startswith("//"):
        return False, 0
    if stripped.startswith("/*"):
        if "*/" not in stripped[2:]:
            return True, 0
        tail = stripped.split("*/", 1)[1].strip()
        return False, int(bool(tail and not tail.startswith("//")))
    return False, 1


def _count_code_lines(lines: Sequence[str], start: int, end: int, ext: str) -> int:
    lo = max(0, start - 1)
    hi = min(len(lines), end)
    if ext in PYTHON_EXTS:
        return sum(1 for raw in lines[lo:hi] if (s := raw.strip()) and not s.startswith("#"))
    count = 0
    in_block = False
    for raw in lines[lo:hi]:
        s = raw.strip()
        if not s:
            continue
        in_block, delta = _brace_line_step(s, in_block)
        count += delta
    return count


# ---------------------------------------------------------------------------
# Python AST analyzer
# ---------------------------------------------------------------------------


def _py_bool_runs(expr: ast.AST | None) -> int:
    """Count SonarSource logical operator sequences inside an expression."""
    if expr is None:
        return 0
    total = 0

    def walk(node: ast.AST, parent_op: type | None) -> None:
        nonlocal total
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef, ast.Lambda)):
            return
        if isinstance(node, ast.BoolOp):
            op_type = type(node.op)
            if op_type is not parent_op:
                total += 1
            for val in node.values:
                walk(val, op_type)
            return
        for child in ast.iter_child_nodes(node):
            walk(child, None)

    walk(expr, None)
    return total


def _py_bool_decisions(expr: ast.AST | None) -> int:
    """Count McCabe boolean decisions (`and`/`or` edges) inside an expression."""
    if expr is None:
        return 0
    total = 0

    def walk(node: ast.AST) -> None:
        nonlocal total
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef, ast.Lambda)):
            return
        if isinstance(node, ast.BoolOp):
            total += max(0, len(node.values) - 1)
        for child in ast.iter_child_nodes(node):
            walk(child)

    walk(expr)
    return total


def _py_is_exempt_wrapper_fn(node: ast.FunctionDef | ast.AsyncFunctionDef) -> bool:
    if node.name.startswith("__") and node.name.endswith("__"):
        return True
    for dec in node.decorator_list:
        dname = _py_callee_name(dec.func if isinstance(dec, ast.Call) else dec)
        if dname in ("abstractmethod", "overload", "property"):
            return True
    return False


def _py_is_trivial_wrapper(node: ast.FunctionDef | ast.AsyncFunctionDef) -> bool:
    """Detect SlopCodeBench-style 1-statement pass-through forwarding wrappers."""
    if _py_is_exempt_wrapper_fn(node):
        return False
    stmts = list(node.body)
    if stmts and isinstance(stmts[0], ast.Expr) and isinstance(stmts[0].value, ast.Constant) and isinstance(stmts[0].value.value, str):
        stmts = stmts[1:]
    stmts = [s for s in stmts if not isinstance(s, ast.Pass)]
    if len(stmts) != 1:
        return False
    only = stmts[0]
    expr = only.value if isinstance(only, (ast.Return, ast.Expr)) else None
    if not isinstance(expr, ast.Call):
        return False
    callee = _py_callee_name(expr.func)
    if callee in BUILTIN_WRAPPER_CALLEES:
        return False
    if sum(1 for sub in ast.walk(expr) if isinstance(sub, ast.Call)) != 1:
        return False
    has_logic = any(isinstance(sub, (ast.IfExp, ast.BoolOp, ast.BinOp, ast.Compare, ast.ListComp, ast.DictComp, ast.SetComp, ast.GeneratorExp, ast.Lambda)) for sub in ast.walk(expr))
    if has_logic:
        return False
    fn_params = [a.arg for a in (*node.args.posonlyargs, *node.args.args, *node.args.kwonlyargs) if a.arg not in ("self", "cls")]
    call_args = list(expr.args) + [kw.value for kw in expr.keywords]
    if not fn_params or len(call_args) != len(fn_params):
        return False
    return all(isinstance(arg, ast.Name) and arg.id in fn_params for arg in call_args)

def _py_param_count(args: ast.arguments, is_method: bool) -> int:
    names = [a.arg for a in (*args.posonlyargs, *args.args)]
    if is_method and names and names[0] in ("self", "cls"):
        names = names[1:]
    return len(names) + len(args.kwonlyargs) + int(args.vararg is not None) + int(args.kwarg is not None)


def _py_is_terminal(stmt: ast.stmt) -> bool:
    return isinstance(stmt, (ast.Return, ast.Raise))


class _PyFunctionAnalyzer:
    """Computes complexity metrics for a single Python function body."""

    def __init__(self, node: ast.FunctionDef | ast.AsyncFunctionDef) -> None:
        self.node = node
        self.cognitive = 0
        self.cyclomatic = 1
        self.max_nesting = 0
        self.explicit_exits = 0
        self.callees: set[str] = set()

    def measure(self) -> tuple[int, int, int, int, int, int]:
        npath = self._walk_block(self.node.body, depth=0)
        implicit_exit = 0 if (self.node.body and _py_is_terminal(self.node.body[-1])) else 1
        exits = self.explicit_exits + implicit_exit
        return self.cognitive, self.cyclomatic, self.max_nesting, npath, exits, len(self.callees)

    def _record_depth(self, depth: int) -> None:
        if depth > self.max_nesting:
            self.max_nesting = depth

    def _walk_block(self, stmts: Sequence[ast.stmt], depth: int) -> int:
        paths = 1
        for stmt in stmts:
            paths *= self._walk_stmt(stmt, depth)
        return paths

    def _walk_expr(self, expr: ast.AST | None, depth: int, count_bools: bool = True) -> int:
        if expr is None:
            return 0
        if count_bools:
            self.cognitive += _py_bool_runs(expr)
            self.cyclomatic += _py_bool_decisions(expr)
        extra_paths = _py_bool_decisions(expr)
        self._scan_expr_nodes(expr, depth)
        return extra_paths

    def _push_comprehension(self, cur: ast.AST, d: int, stack: list[tuple[ast.AST, int]]) -> None:
        # Idiomatic single-generator comprehensions mirror .filter().map() (cognitive 0).
        comp_depth = d
        for idx, gen in enumerate(cur.generators):
            if idx > 0:
                self.cognitive += 1 + comp_depth
                self.cyclomatic += 1
                comp_depth += 1
                self._record_depth(comp_depth)
            stack.append((gen.iter, comp_depth))
            for flt in gen.ifs:
                if idx > 0:
                    self.cognitive += 1 + comp_depth
                    self.cyclomatic += 1
                stack.append((flt, comp_depth))
        for child in ast.iter_child_nodes(cur):
            if not isinstance(child, ast.comprehension):
                stack.append((child, comp_depth))

    def _scan_expr_nodes(self, expr: ast.AST, depth: int) -> None:
        stack: list[tuple[ast.AST, int]] = [(expr, depth)]
        while stack:
            cur, d = stack.pop()
            if isinstance(cur, ast.IfExp):
                self.cognitive += 1 + d
                self.cyclomatic += 1
                self._record_depth(d + 1)
                stack.extend((child, d + 1) for child in ast.iter_child_nodes(cur))
                continue
            if isinstance(cur, ast.Lambda):
                self._record_depth(d + 1)
                stack.append((cur.body, d + 1))
                continue
            if isinstance(cur, (ast.ListComp, ast.SetComp, ast.DictComp, ast.GeneratorExp)):
                self._push_comprehension(cur, d, stack)
                continue
            if isinstance(cur, ast.Call):
                callee = _py_callee_name(cur.func)
                if callee:
                    self.callees.add(callee)
            stack.extend(
                (child, d)
                for child in ast.iter_child_nodes(cur)
                if not isinstance(child, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef))
            )
    def _walk_stmt(self, stmt: ast.stmt, depth: int) -> int:
        if isinstance(stmt, ast.If):
            return self._walk_if(stmt, depth, is_elif=False)
        if isinstance(stmt, (ast.For, ast.AsyncFor, ast.While)):
            return self._walk_loop(stmt, depth)
        if isinstance(stmt, ast.Try) or (hasattr(ast, "TryStar") and isinstance(stmt, ast.TryStar)):
            return self._walk_try(stmt, depth)
        if hasattr(ast, "Match") and isinstance(stmt, ast.Match):
            return self._walk_match(stmt, depth)
        if isinstance(stmt, (ast.With, ast.AsyncWith)):
            for item in stmt.items:
                self._walk_expr(item.context_expr, depth)
            return self._walk_block(stmt.body, depth)
        if isinstance(stmt, (ast.Return, ast.Raise)):
            self.explicit_exits += 1
            for child in ast.iter_child_nodes(stmt):
                self._walk_expr(child, depth)
            return 1
        if isinstance(stmt, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)):
            return 1
        for child in ast.iter_child_nodes(stmt):
            self._walk_expr(child, depth)
        return 1

    def _walk_if(self, stmt: ast.If, depth: int, is_elif: bool) -> int:
        self.cognitive += 1 if is_elif else (1 + depth)
        self.cyclomatic += 1
        self._record_depth(depth + 1)
        cond_extra = self._walk_expr(stmt.test, depth)
        body_paths = self._walk_block(stmt.body, depth + 1)
        if not stmt.orelse:
            return body_paths + 1 + cond_extra
        if len(stmt.orelse) == 1 and isinstance(stmt.orelse[0], ast.If):
            else_paths = self._walk_if(stmt.orelse[0], depth, is_elif=True)
            return body_paths + else_paths + cond_extra
        self.cognitive += 1
        else_paths = self._walk_block(stmt.orelse, depth + 1)
        return body_paths + else_paths + cond_extra

    def _walk_loop(self, stmt: ast.For | ast.AsyncFor | ast.While, depth: int) -> int:
        self.cognitive += 1 + depth
        self.cyclomatic += 1
        self._record_depth(depth + 1)
        cond_extra = self._walk_expr(stmt.test if isinstance(stmt, ast.While) else stmt.iter, depth)
        body_paths = self._walk_block(stmt.body, depth + 1)
        else_paths = 0
        if stmt.orelse:
            self.cognitive += 1
            else_paths = self._walk_block(stmt.orelse, depth + 1)
        return body_paths + 1 + cond_extra + else_paths

    def _walk_try(self, stmt: ast.AST, depth: int) -> int:
        body_paths = self._walk_block(stmt.body, depth)
        handler_paths = 0
        for handler in stmt.handlers:
            self.cognitive += 1 + depth
            self.cyclomatic += 1
            self._record_depth(depth + 1)
            handler_paths += self._walk_block(handler.body, depth + 1)
        else_paths = self._walk_block(stmt.orelse, depth) if stmt.orelse else 1
        final_paths = self._walk_block(stmt.finalbody, depth) if stmt.finalbody else 1
        return (body_paths * else_paths + handler_paths) * final_paths

    def _walk_match(self, stmt: ast.AST, depth: int) -> int:
        self.cognitive += 1 + depth
        self._record_depth(depth + 1)
        self._walk_expr(stmt.subject, depth)
        cases = list(stmt.cases)
        self.cyclomatic += max(0, len(cases) - 1)
        has_wildcard = False
        case_paths = 0
        for case in cases:
            if isinstance(case.pattern, ast.MatchAs) and case.pattern.pattern is None and case.guard is None:
                has_wildcard = True
            guard_extra = 0
            if case.guard is not None:
                self.cyclomatic += 1
                guard_extra = self._walk_expr(case.guard, depth + 1)
            case_paths += self._walk_block(case.body, depth + 1) + guard_extra
        return case_paths + (0 if has_wildcard else 1)


def _py_callee_name(func: ast.AST) -> str | None:
    if isinstance(func, ast.Name):
        return func.id
    if isinstance(func, ast.Attribute):
        return func.attr
    return None


def analyze_python(rel: str, text: str) -> list[FunctionMetrics]:
    try:
        tree = ast.parse(text, filename=rel)
    except SyntaxError:
        return []
    raw_lines = text.splitlines()
    results: list[FunctionMetrics] = []

    def visit(body: Sequence[ast.stmt], prefix: str, in_class: bool) -> None:
        for node in body:
            if isinstance(node, ast.ClassDef):
                cls_prefix = f"{prefix}.{node.name}" if prefix else node.name
                visit(node.body, cls_prefix, in_class=True)
            elif isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
                qname = f"{prefix}.{node.name}" if prefix else node.name
                start = node.lineno
                end = getattr(node, "end_lineno", start) or start
                analyzer = _PyFunctionAnalyzer(node)
                cog, cyc, nest, npath, exits, fan_out = analyzer.measure()
                sloc = _count_code_lines(raw_lines, start, end, ".py")
                results.append(FunctionMetrics(
                    name=qname,
                    file=rel,
                    line=start,
                    end_line=end,
                    cognitive=cog,
                    cyclomatic=cyc,
                    nesting=nest,
                    npath=max(1, npath),
                    exits=max(1, exits),
                    lines=max(1, sloc),
                    params=_py_param_count(node.args, is_method=in_class),
                    fan_out=fan_out,
                    trivial_wrapper=_py_is_trivial_wrapper(node),
                ))
                visit(node.body, qname, in_class=False)

    visit(tree.body, "", in_class=False)
    return results


# ---------------------------------------------------------------------------
# Brace-delimited language analyzer (TS/JS/Rust/Go/BAML/Java/C/C++/C#/etc.)
# ---------------------------------------------------------------------------


def _skip_rust_nested_comment(text: str, start: int) -> int:
    depth, pos = 1, start + 2
    while depth and (delim := BLOCK_COMMENT_DELIM_RE.search(text, pos)) is not None:
        pos = delim.end()
        depth += 1 if delim[0] == "/*" else -1
    return len(text) if depth else pos


def _skip_js_regex_literal(text: str, start: int) -> int | None:
    pos = start + 1
    n = len(text)
    in_class = False
    while pos < n:
        ch = text[pos]
        if ch == "\n" or ch == "\r":
            return None
        if ch == "\\":
            pos += 2
            continue
        if ch == "[":
            in_class = True
        elif ch == "]":
            in_class = False
        elif ch == "/" and not in_class:
            end = pos + 1
            while end < n and text[end].isalpha():
                end += 1
            return end
        pos += 1
    return None


def _track_bracket(val: str, idx: int, stack: list[int], closes: dict[int, int], tokens: list[str]) -> None:
    pairs = {"}": "{", ")": "(", "]": "["}
    if val in ("{", "(", "["):
        stack.append(idx)
    elif val in pairs and stack and tokens[stack[-1]] == pairs[val]:
        closes[stack.pop()] = idx


def _tokenize_brace(text: str, ext: str) -> tuple[list[str], list[int], dict[int, int]]:
    tokens: list[str] = []
    lines: list[int] = []
    closes: dict[int, int] = {}
    stack: list[int] = []
    line = 1
    pos = 0
    while match := BRACE_TOKEN_RE.search(text, pos):
        line += text.count("\n", pos, match.start())
        start, pos = match.span()
        if ext == ".rs" and text.startswith("/*", start):
            pos = _skip_rust_nested_comment(text, start)
            line += text.count("\n", start, pos)
            continue
        if match.group("comment") is None:
            val = "<lit>" if match.group("literal") is not None else match[0]
            if ext in JS_EXTS and val == "/" and (not tokens or tokens[-1] in JS_REGEX_PREV):
                end_re = _skip_js_regex_literal(text, start)
                if end_re is not None:
                    pos = end_re
                    val = "<lit>"
            elif ext == ".go" and text[start] == "`":
                end_tick = text.find("`", start + 1)
                pos = end_tick + 1 if end_tick >= 0 else len(text)
                val = "<lit>"
            _track_bracket(val, len(tokens), stack, closes, tokens)
            tokens.append(val)
            lines.append(line)
        line += text.count("\n", start, pos)
    return tokens, lines, closes


def _skip_generic_angles(tokens: Sequence[str], idx: int, limit: int) -> int:
    if idx >= limit or tokens[idx] != "<":
        return idx
    depth = 0
    cursor = idx
    while cursor < limit:
        tok = tokens[cursor]
        if tok == "<":
            depth += 1
        elif tok == ">":
            depth -= 1
            if depth == 0:
                return cursor + 1
        elif tok in ("{", "}", ";"):
            return idx
        cursor += 1
    return idx


def _find_body_brace(tokens: Sequence[str], closes: dict[int, int], start: int, limit: int) -> int | None:
    cursor = start
    while cursor < limit:
        tok = tokens[cursor]
        if tok == "{":
            return cursor if cursor in closes else None
        if tok in (";", "}"):
            return None
        if tok in ("(", "[") and cursor in closes:
            cursor = closes[cursor] + 1
            continue
        cursor += 1
    return None


def _count_brace_params(tokens: Sequence[str], closes: dict[int, int], open_paren: int) -> int:
    close_paren = closes.get(open_paren, open_paren)
    if close_paren <= open_paren + 1:
        return 0
    inner = tokens[open_paren + 1:close_paren]
    if inner in (["void"], ["self"], ["&", "self"], ["&", "mut", "self"], ["mut", "self"]):
        return 0
    count = 1
    depth = 0
    first_is_self = inner[0] == "self" or inner[:2] == ["&", "self"] or inner[:3] == ["&", "mut", "self"]
    for tok in inner:
        if tok in ("(", "[", "{", "<"):
            depth += 1
        elif tok in (")", "]", "}", ">"):
            depth = max(0, depth - 1)
        elif tok == "," and depth == 0:
            count += 1
    if inner[-1] == ",":
        count -= 1
    if first_is_self:
        count = max(0, count - 1)
    return max(0, count)


def _extract_param_ident(chunk: Sequence[str]) -> str | None:
    head: list[str] = []
    depth = 0
    for tok in chunk:
        if tok in ("(", "[", "{", "<"):
            depth += 1
        elif tok in (")", "]", "}", ">"):
            depth = max(0, depth - 1)
        elif depth == 0 and tok in (":", "="):
            break
        elif depth == 0:
            head.append(tok)
    idents = [t for t in head if re.fullmatch(r"[A-Za-z_$][A-Za-z0-9_$]*", t) and t not in MODIFIER_KEYWORDS and t not in ("self", "this", "mut", "ref", "in", "out")]
    return idents[-1] if idents else None


def _brace_param_names(tokens: Sequence[str], closes: dict[int, int], open_paren: int) -> list[str]:
    close_paren = closes.get(open_paren, open_paren)
    if close_paren <= open_paren + 1:
        return []
    inner = tokens[open_paren + 1:close_paren]
    if inner in (["void"], ["self"], ["&", "self"], ["&", "mut", "self"], ["mut", "self"]):
        return []
    chunks: list[list[str]] = [[]]
    depth = 0
    for tok in inner:
        if tok in ("(", "[", "{", "<"):
            depth += 1
        elif tok in (")", "]", "}", ">"):
            depth = max(0, depth - 1)
        elif tok == "," and depth == 0:
            chunks.append([])
            continue
        chunks[-1].append(tok)
    names: list[str] = []
    for chunk in chunks:
        if not chunk or chunk in (["self"], ["&", "self"], ["&", "mut", "self"], ["mut", "self"]):
            continue
        ident = _extract_param_ident(chunk)
        if ident:
            names.append(ident)
    return names


def _match_keyword_func(tokens: Sequence[str], closes: dict[int, int], i: int, limit: int) -> tuple[str, int, int, int] | None:
    """Match `function/fn/func/fun name(...) {` including Go receivers."""
    cursor = i + 1
    receiver = ""
    if tokens[i] == "func" and cursor < limit and tokens[cursor] == "(" and cursor in closes:
        recv_end = closes[cursor]
        recv_words = [t for t in tokens[cursor + 1:recv_end] if re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", t)]
        receiver = recv_words[-1] if recv_words else ""
        cursor = recv_end + 1
    if cursor >= limit or not re.fullmatch(r"[A-Za-z_$][A-Za-z0-9_$]*", tokens[cursor]):
        return None
    name = tokens[cursor]
    if name in CONTROL_KEYWORDS:
        return None
    cursor = _skip_generic_angles(tokens, cursor + 1, limit)
    if cursor >= limit or tokens[cursor] != "(" or cursor not in closes:
        return None
    open_p = cursor
    body = _find_body_brace(tokens, closes, closes[open_p] + 1, limit)
    if body is None:
        return None
    full_name = f"{receiver}.{name}" if receiver else name
    return full_name, open_p, body, closes[body]


def _match_arrow_func(tokens: Sequence[str], closes: dict[int, int], i: int, limit: int) -> tuple[str, int, int, int] | None:
    """Match `const/let/var name = [async] (...) => {`."""
    if i + 3 >= limit or tokens[i] not in ("const", "let", "var"):
        return None
    name = tokens[i + 1]
    if not re.fullmatch(r"[A-Za-z_$][A-Za-z0-9_$]*", name) or name in CONTROL_KEYWORDS:
        return None
    cursor = i + 2
    while cursor < limit and tokens[cursor] not in ("=", ";", "{", "}"):
        cursor = closes.get(cursor, cursor) + 1
    if cursor >= limit or tokens[cursor] != "=":
        return None
    cursor += 1
    if cursor < limit and tokens[cursor] == "async":
        cursor += 1
    cursor = _skip_generic_angles(tokens, cursor, limit)
    if cursor >= limit or tokens[cursor] != "(" or cursor not in closes:
        return None
    open_p = cursor
    after = closes[open_p] + 1
    while after < limit and tokens[after] not in ("=>", ";", "{", "}"):
        after = closes.get(after, after) + 1
    if after >= limit or tokens[after] != "=>" or after + 1 >= limit or tokens[after + 1] != "{":
        return None
    body = after + 1
    if body not in closes:
        return None
    return name, open_p, body, closes[body]


def _match_method_or_c_func(tokens: Sequence[str], closes: dict[int, int], i: int, limit: int, ext: str) -> tuple[str, int, int, int] | None:
    """Match class methods or C/Java/C# functions `name(...) {`."""
    name = tokens[i]
    if not re.fullmatch(r"[A-Za-z_$][A-Za-z0-9_$]*", name) or name in CONTROL_KEYWORDS or name in MODIFIER_KEYWORDS:
        return None
    if i > 0 and tokens[i - 1] in (".", "::", "->", "return", "throw", "new", "=", ":", ",", "("):
        return None
    cursor = _skip_generic_angles(tokens, i + 1, limit)
    if cursor >= limit or tokens[cursor] != "(" or cursor not in closes:
        return None
    open_p = cursor
    after_p = closes[open_p] + 1
    if after_p >= limit:
        return None
    if tokens[after_p] == "{":
        body = after_p
    elif tokens[after_p] in (":", "->", "throws", "where", "const", "noexcept", "override"):
        body = _find_body_brace(tokens, closes, after_p, limit)
    else:
        return None
    if body is None or body not in closes:
        return None
    if ext in (".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs") and i > 0 and tokens[i - 1] in ("else", "=>"):
        return None
    return name, open_p, body, closes[body]


def _extract_brace_functions(tokens: Sequence[str], lines: Sequence[int], closes: dict[int, int], ext: str) -> list[tuple[str, int, int, int, int]]:
    """Return list of `(qname, start_line, open_paren, body_open, body_close)`."""
    found: list[tuple[str, int, int, int, int]] = []
    seen_bodies: set[int] = set()

    def scan_range(lo: int, hi: int, scope: str) -> None:
        i = lo
        while i < hi:
            tok = tokens[i]
            if tok in ("class", "struct", "impl", "interface", "trait", "namespace") and i + 1 < hi:
                cand = _enter_type_scope(tokens, closes, i, hi, scope)
                if cand is not None:
                    new_scope, body_open, body_close = cand
                    scan_range(body_open + 1, body_close, new_scope)
                    i = body_close + 1
                    continue
            match = None
            if tok in FUNC_INTRO_KEYWORDS:
                match = _match_keyword_func(tokens, closes, i, hi)
            elif tok in ("const", "let", "var") and ext in (".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs"):
                match = _match_arrow_func(tokens, closes, i, hi)
            elif ext not in (".rs", ".go", ".baml", ".zig"):
                match = _match_method_or_c_func(tokens, closes, i, hi, ext)
            if match is not None:
                name, open_p, body_open, body_close = match
                if body_open not in seen_bodies:
                    seen_bodies.add(body_open)
                    qname = f"{scope}.{name}" if scope and "." not in name else name
                    found.append((qname, lines[i], open_p, body_open, body_close))
                i = body_close + 1
                continue
            i += 1

    scan_range(0, len(tokens), "")
    return found


def _enter_type_scope(tokens: Sequence[str], closes: dict[int, int], i: int, hi: int, scope: str) -> tuple[str, int, int] | None:
    cursor = i + 1
    type_name = ""
    while cursor < hi and tokens[cursor] not in ("{", ";"):
        if tokens[cursor] == "<":
            nxt = _skip_generic_angles(tokens, cursor, hi)
            cursor = nxt if nxt > cursor else cursor + 1
            continue
        if tokens[cursor] == "for" and tokens[i] == "impl":
            cursor += 1
            if cursor < hi and re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", tokens[cursor]):
                type_name = tokens[cursor]
            cursor += 1
            continue
        if not type_name and re.fullmatch(r"[A-Za-z_$][A-Za-z0-9_$]*", tokens[cursor]) and tokens[cursor] not in ("implements", "extends"):
            type_name = tokens[cursor]
        cursor += 1
    if cursor >= hi or tokens[cursor] != "{" or cursor not in closes:
        return None
    full = f"{scope}.{type_name}" if scope and type_name else (type_name or scope)
    return full, cursor, closes[cursor]


class _BraceBodyAnalyzer:
    """Walks a brace-delimited function body token range to compute metrics."""

    def __init__(self, tokens: Sequence[str], closes: dict[int, int]) -> None:
        self.tokens = tokens
        self.closes = closes
        self.cognitive = 0
        self.cyclomatic = 1
        self.max_nesting = 0
        self.explicit_exits = 0
        self.callees: set[str] = set()

    def measure(self, body_open: int, body_close: int, param_names: Sequence[str] = ()) -> tuple[int, int, int, int, int, int, bool]:
        npath = self._walk_block(body_open + 1, body_close, depth=0)
        implicit_exit = 0 if self._ends_unconditionally(body_open + 1, body_close) else 1
        trivial = self._is_trivial_wrapper(body_open + 1, body_close, param_names)
        return self.cognitive, self.cyclomatic, self.max_nesting, npath, self.explicit_exits + implicit_exit, len(self.callees), trivial
    def _record_depth(self, depth: int) -> None:
        if depth > self.max_nesting:
            self.max_nesting = depth

    def _ends_unconditionally(self, lo: int, hi: int) -> bool:
        idx = hi - 1
        while idx >= lo and self.tokens[idx] == ";":
            idx -= 1
        if idx < lo:
            return False
        scan = lo
        last_stmt = lo
        while scan < hi:
            tok = self.tokens[scan]
            if tok in ("{", "(", "[") and scan in self.closes:
                scan = self.closes[scan] + 1
                continue
            if tok == ";":
                if scan + 1 < hi:
                    last_stmt = scan + 1
            scan += 1
        return last_stmt < hi and self.tokens[last_stmt] in ("return", "throw")

    def _is_trivial_wrapper(self, lo: int, hi: int, param_names: Sequence[str]) -> bool:
        if self.cognitive > 0 or self.cyclomatic > 1 or self.max_nesting > 0 or not param_names:
            return False
        slice_toks = [t for t in self.tokens[lo:hi] if t != ";"]
        if not slice_toks:
            return False
        if slice_toks[0] == "return":
            slice_toks = slice_toks[1:]
        if len(slice_toks) < 3 or slice_toks[-1] != ")":
            return False
        try:
            paren_pos = slice_toks.index("(")
        except ValueError:
            return False
        head = slice_toks[:paren_pos]
        if not head or any(t not in (".", "::") and not re.fullmatch(r"[A-Za-z_$][A-Za-z0-9_$]*", t) for t in head):
            return False
        if head[0] in BUILTIN_WRAPPER_CALLEES or head[-1] in BUILTIN_WRAPPER_CALLEES:
            return False
        inner = slice_toks[paren_pos + 1:-1]
        if not inner:
            return False
        args = [t for t in inner if t != ","]
        if len(args) != len(param_names):
            return False
        if any(t != "," and not re.fullmatch(r"[A-Za-z_$][A-Za-z0-9_$]*", t) for t in inner):
            return False
        param_set = set(param_names)
        return all(arg in param_set for arg in args)
    def _record_callee_before(self, i: int, lo: int) -> None:
        if i <= lo:
            return
        prev = self.tokens[i - 1]
        if prev not in CONTROL_KEYWORDS and re.fullmatch(r"[A-Za-z_$][A-Za-z0-9_$]*", prev):
            self.callees.add(prev)

    def _scan_condition(self, lo: int, hi: int) -> int:
        last_logic = ""
        bool_decisions = 0
        for i in range(lo, hi):
            tok = self.tokens[i]
            if tok in ("&&", "||"):
                bool_decisions += 1
                self.cyclomatic += 1
                if tok != last_logic:
                    self.cognitive += 1
                    last_logic = tok
                continue
            if tok in ("??", "?."):
                self.cyclomatic += 1
                continue
            if tok == "?" and i + 1 < hi and self.tokens[i + 1] != ".":
                self.cyclomatic += 1
                self.cognitive += 1
                continue
            if tok == "(":
                self._record_callee_before(i, lo)
                continue
            if tok in ("{", "}"):
                last_logic = ""
        return bool_decisions

    def _next_stmt_end(self, i: int, hi: int) -> int:
        cursor = i
        while cursor < hi:
            tok = self.tokens[cursor]
            if tok == ";":
                return cursor + 1
            if tok == "{" and cursor in self.closes:
                return self.closes[cursor] + 1
            if tok in ("(", "[") and cursor in self.closes:
                cursor = self.closes[cursor] + 1
                continue
            cursor += 1
        return hi

    def _walk_branch_body(self, start: int, hi: int, depth: int) -> tuple[int, int]:
        if start < hi and self.tokens[start] == "{" and start in self.closes:
            end = self.closes[start]
            return self._walk_block(start + 1, end, depth), end + 1
        stmt_end = self._next_stmt_end(start, hi)
        return self._walk_block(start, stmt_end, depth), stmt_end

    def _step_simple_token(self, tok: str, i: int, lo: int, depth: int, last_logic: str) -> str:
        if tok in ("return", "throw"):
            self.explicit_exits += 1
            return ""
        if tok in ("&&", "||"):
            self.cyclomatic += 1
            if tok != last_logic:
                self.cognitive += 1
                return tok
            return last_logic
        if tok in ("??", "?."):
            self.cyclomatic += 1
            return last_logic
        if tok == "?":
            self.cyclomatic += 1
            self.cognitive += 1 + depth
            self._record_depth(depth + 1)
            return ""
        if tok == "(":
            self._record_callee_before(i, lo)
            return last_logic
        if tok in (";", ","):
            return ""
        return last_logic

    def _walk_block(self, lo: int, hi: int, depth: int) -> int:
        paths = 1
        i = lo
        last_logic = ""
        while i < hi:
            tok = self.tokens[i]
            if tok == "if":
                branch_paths, i = self._walk_if_chain(i, hi, depth, is_elif=False)
                paths *= branch_paths
                last_logic = ""
                continue
            if tok in ("for", "while", "loop"):
                loop_paths, i = self._walk_loop(i, hi, depth)
                paths *= loop_paths
                last_logic = ""
                continue
            if tok == "do":
                loop_paths, i = self._walk_do_while(i, hi, depth)
                paths *= loop_paths
                last_logic = ""
                continue
            if tok in ("switch", "match"):
                sw_paths, i = self._walk_switch_match(i, hi, depth)
                paths *= sw_paths
                last_logic = ""
                continue
            if tok == "try":
                try_paths, i = self._walk_try(i, hi, depth)
                paths *= try_paths
                last_logic = ""
                continue
            if tok == "=>" and i + 1 < hi and self.tokens[i + 1] == "{" and (i + 1) in self.closes:
                end = self.closes[i + 1]
                self._record_depth(depth + 1)
                self._walk_block(i + 2, end, depth + 1)
                i = end + 1
                last_logic = ""
                continue
            if tok == "{" and i in self.closes:
                end = self.closes[i]
                paths *= self._walk_block(i + 1, end, depth)
                i = end + 1
                continue
            last_logic = self._step_simple_token(tok, i, lo, depth, last_logic)
            i += 1
        return paths

    def _walk_if_chain(self, i: int, hi: int, depth: int, is_elif: bool) -> tuple[int, int]:
        self.cognitive += 1 if is_elif else (1 + depth)
        self.cyclomatic += 1
        self._record_depth(depth + 1)
        cursor = i + 1
        cond_extra = 0
        if cursor < hi and self.tokens[cursor] == "(" and cursor in self.closes:
            cond_extra = self._scan_condition(cursor + 1, self.closes[cursor])
            cursor = self.closes[cursor] + 1
        else:
            body_start = _find_body_brace(self.tokens, self.closes, cursor, hi)
            if body_start is not None:
                cond_extra = self._scan_condition(cursor, body_start)
                cursor = body_start
        body_paths, cursor = self._walk_branch_body(cursor, hi, depth + 1)
        if cursor < hi and self.tokens[cursor] == "else":
            if cursor + 1 < hi and self.tokens[cursor + 1] == "if":
                else_paths, cursor = self._walk_if_chain(cursor + 1, hi, depth, is_elif=True)
                return body_paths + else_paths + cond_extra, cursor
            self.cognitive += 1
            else_paths, cursor = self._walk_branch_body(cursor + 1, hi, depth + 1)
            return body_paths + else_paths + cond_extra, cursor
        return body_paths + 1 + cond_extra, cursor

    def _walk_loop(self, i: int, hi: int, depth: int) -> tuple[int, int]:
        self.cognitive += 1 + depth
        self.cyclomatic += 1
        self._record_depth(depth + 1)
        cursor = i + 1
        cond_extra = 0
        if cursor < hi and self.tokens[cursor] == "(" and cursor in self.closes:
            cond_extra = self._scan_condition(cursor + 1, self.closes[cursor])
            cursor = self.closes[cursor] + 1
        else:
            body_start = _find_body_brace(self.tokens, self.closes, cursor, hi)
            if body_start is not None:
                cond_extra = self._scan_condition(cursor, body_start)
                cursor = body_start
        body_paths, cursor = self._walk_branch_body(cursor, hi, depth + 1)
        return body_paths + 1 + cond_extra, cursor

    def _walk_do_while(self, i: int, hi: int, depth: int) -> tuple[int, int]:
        self.cognitive += 1 + depth
        self.cyclomatic += 1
        self._record_depth(depth + 1)
        body_paths, cursor = self._walk_branch_body(i + 1, hi, depth + 1)
        cond_extra = 0
        if cursor < hi and self.tokens[cursor] == "while":
            cursor += 1
            if cursor < hi and self.tokens[cursor] == "(" and cursor in self.closes:
                cond_extra = self._scan_condition(cursor + 1, self.closes[cursor])
                cursor = self.closes[cursor] + 1
            if cursor < hi and self.tokens[cursor] == ";":
                cursor += 1
        return body_paths + 1 + cond_extra, cursor

    def _walk_switch_match(self, i: int, hi: int, depth: int) -> tuple[int, int]:
        is_match = self.tokens[i] == "match"
        self.cognitive += 1 + depth
        self._record_depth(depth + 1)
        cursor = i + 1
        if cursor < hi and self.tokens[cursor] == "(" and cursor in self.closes:
            self._scan_condition(cursor + 1, self.closes[cursor])
            cursor = self.closes[cursor] + 1
        body_start = _find_body_brace(self.tokens, self.closes, cursor, hi)
        if body_start is None:
            return 1, cursor
        body_end = self.closes[body_start]
        arm_count, arm_paths = self._walk_arms(body_start + 1, body_end, depth + 1, is_match)
        self.cyclomatic += max(0, arm_count - 1) if is_match else arm_count
        return max(1, arm_paths), body_end + 1

    def _walk_arms(self, lo: int, hi: int, depth: int, is_match: bool) -> tuple[int, int]:
        arm_count = 0
        total_paths = 0
        j = lo
        while j < hi:
            tok = self.tokens[j]
            if is_match and tok == "=>":
                arm_count += 1
                arm_p, j = self._walk_match_arm_rhs(j + 1, hi, depth)
                total_paths += arm_p
                continue
            if not is_match and tok in ("case", "default"):
                if tok == "case":
                    arm_count += 1
                while j < hi and self.tokens[j] != ":":
                    j += 1
                arm_start = j + 1
                arm_end = _next_switch_arm(self.tokens, self.closes, arm_start, hi)
                total_paths += self._walk_block(arm_start, arm_end, depth)
                j = arm_end
                continue
            if tok in ("{", "(", "[") and j in self.closes:
                j = self.closes[j] + 1
                continue
            j += 1
        return arm_count, total_paths

    def _walk_match_arm_rhs(self, start: int, hi: int, depth: int) -> tuple[int, int]:
        if start < hi and self.tokens[start] == "{" and start in self.closes:
            end = self.closes[start]
            p = self._walk_block(start + 1, end, depth)
            nxt = end + 1
            if nxt < hi and self.tokens[nxt] == ",":
                nxt += 1
            return p, nxt
        cursor = start
        while cursor < hi and self.tokens[cursor] != ",":
            if self.tokens[cursor] in ("{", "(", "[") and cursor in self.closes:
                cursor = self.closes[cursor] + 1
                continue
            cursor += 1
        p = self._walk_block(start, cursor, depth)
        return p, cursor + (1 if cursor < hi and self.tokens[cursor] == "," else 0)

    def _walk_try(self, i: int, hi: int, depth: int) -> tuple[int, int]:
        body_paths, cursor = self._walk_branch_body(i + 1, hi, depth)
        catch_paths = 0
        while cursor < hi and self.tokens[cursor] == "catch":
            self.cognitive += 1 + depth
            self.cyclomatic += 1
            self._record_depth(depth + 1)
            cursor += 1
            if cursor < hi and self.tokens[cursor] == "(" and cursor in self.closes:
                cursor = self.closes[cursor] + 1
            cp, cursor = self._walk_branch_body(cursor, hi, depth + 1)
            catch_paths += cp
        final_paths = 1
        if cursor < hi and self.tokens[cursor] == "finally":
            final_paths, cursor = self._walk_branch_body(cursor + 1, hi, depth)
        return (body_paths + catch_paths) * final_paths, cursor


def _next_switch_arm(tokens: Sequence[str], closes: dict[int, int], lo: int, hi: int) -> int:
    cursor = lo
    while cursor < hi:
        tok = tokens[cursor]
        if tok in ("case", "default"):
            return cursor
        if tok in ("{", "(", "[") and cursor in closes:
            cursor = closes[cursor] + 1
            continue
        cursor += 1
    return hi


def analyze_brace(rel: str, text: str, ext: str) -> list[FunctionMetrics]:
    tokens, tok_lines, closes = _tokenize_brace(text, ext)
    if not tokens:
        return []
    raw_lines = text.splitlines()
    results: list[FunctionMetrics] = []
    for qname, start_line, open_p, body_open, body_close in _extract_brace_functions(tokens, tok_lines, closes, ext):
        end_line = tok_lines[body_close]
        param_names = _brace_param_names(tokens, closes, open_p)
        analyzer = _BraceBodyAnalyzer(tokens, closes)
        cog, cyc, nest, npath, exits, fan_out, trivial = analyzer.measure(body_open, body_close, param_names)
        sloc = _count_code_lines(raw_lines, start_line, end_line, ext)
        results.append(FunctionMetrics(
            name=qname,
            file=rel,
            line=start_line,
            end_line=end_line,
            cognitive=cog,
            cyclomatic=cyc,
            nesting=nest,
            npath=max(1, npath),
            exits=max(1, exits),
            lines=max(1, sloc),
            params=_count_brace_params(tokens, closes, open_p),
            fan_out=fan_out,
            trivial_wrapper=trivial,
        ))
    return results


def analyze_source(rel: str, text: str) -> list[FunctionMetrics]:
    ext = Path(rel).suffix.lower()
    if ext in PYTHON_EXTS:
        return analyze_python(rel, text)
    if ext in BRACE_EXTS:
        return analyze_brace(rel, text, ext)
    return []


# ---------------------------------------------------------------------------
# Repository walking, rollups, erosion metrics, and git diff comparison
# ---------------------------------------------------------------------------


def _iter_source_files(root: Path, paths: Sequence[str]) -> list[Path]:
    targets = [root / p for p in paths] if paths else [root]
    found: list[Path] = []
    seen: set[Path] = set()
    for target in targets:
        if not target.exists():
            continue
        if target.is_file():
            if target.suffix.lower() in SUPPORTED_EXTS and target not in seen:
                seen.add(target)
                found.append(target)
            continue
        for dirpath, dirnames, filenames in os.walk(target):
            dirnames[:] = sorted(d for d in dirnames if d not in SKIP_DIRS)
            base = Path(dirpath)
            for fname in sorted(filenames):
                fp = base / fname
                if fp.suffix.lower() in SUPPORTED_EXTS and fp not in seen:
                    seen.add(fp)
                    found.append(fp)
    return sorted(found)


def _compute_erosion(functions: Sequence[FunctionMetrics]) -> dict:
    total_mass = 0.0
    high_cc_mass = 0.0
    for fn in functions:
        mass = fn.cyclomatic * math.sqrt(max(fn.lines, 1))
        total_mass += mass
        if fn.cyclomatic > HIGH_CC_THRESHOLD:
            high_cc_mass += mass
    high_cc_pct = (high_cc_mass / total_mass) if total_mass > 0 else 0.0
    cog_vals = sorted((fn.cognitive for fn in functions if fn.cognitive > 0), reverse=True)
    if len(cog_vals) > 1:
        top_n = max(1, math.ceil(0.2 * len(cog_vals)))
        top20_share = sum(cog_vals[:top_n]) / sum(cog_vals)
    else:
        top20_share = 0.0
    wrappers = [f"{fn.name} ({fn.file}:{fn.line})" for fn in functions if fn.trivial_wrapper]
    tiny_count = sum(1 for fn in functions if fn.lines <= 3)
    tiny_pct = (tiny_count / len(functions)) if functions else 0.0
    return {
        "mass_cc": round(total_mass, 2),
        "high_cc_mass_pct": round(high_cc_pct * 100.0, 1),
        "top20_cognitive_share_pct": round(top20_share * 100.0, 1),
        "trivial_wrappers_count": len(wrappers),
        "trivial_wrappers": wrappers[:10],
        "tiny_functions_pct": round(tiny_pct * 100.0, 1),
    }


def _safe_avg(vals: Sequence[int]) -> float | int:
    total = sum(vals)
    n = len(vals)
    if total > 10**18 * n:
        return total // n
    return round(total / n, 1)


def _summarize_metrics(functions: Sequence[FunctionMetrics], metrics: Sequence[str]) -> dict:
    summary: dict[str, dict] = {}
    for m in metrics:
        if not functions:
            summary[m] = {"total": None if m in NON_ADDITIVE_METRICS else 0, "avg": 0.0, "max": 0, "worst": None}
            continue
        vals = [fn.metric_value(m) for fn in functions]
        worst_fn = max(functions, key=lambda fn: (fn.metric_value(m), fn.cognitive, fn.lines, fn.key))
        summary[m] = {
            "total": None if m in NON_ADDITIVE_METRICS else sum(vals),
            "avg": _safe_avg(vals),
            "max": worst_fn.metric_value(m),
            "worst": {"name": worst_fn.name, "file": worst_fn.file, "line": worst_fn.line},
        }
    return summary

def analyze_root(
    root: Path,
    paths: Sequence[str] = (),
    include_tests: bool = False,
) -> dict:
    root = root.resolve()
    files = _iter_source_files(root, paths)
    prod_functions: list[FunctionMetrics] = []
    file_summaries: list[FileSummary] = []
    prod_files = 0
    prod_lines = 0
    test_files = 0
    test_lines = 0

    for fp in files:
        rel = fp.relative_to(root).as_posix()
        try:
            text = fp.read_text(encoding="utf-8", errors="replace")
        except OSError:
            continue
        ext = fp.suffix.lower()
        file_sloc = _count_code_lines(text.splitlines(), 1, len(text.splitlines()), ext)
        is_test = _is_test_path(rel)
        if is_test and not include_tests:
            test_files += 1
            test_lines += file_sloc
            continue
        prod_files += 1
        prod_lines += file_sloc
        fns = analyze_source(rel, text)
        prod_functions.extend(fns)
        file_summaries.append(FileSummary(
            file=rel,
            is_test=is_test,
            lines=file_sloc,
            functions=len(fns),
            cognitive_total=sum(f.cognitive for f in fns),
            cognitive_max=max((f.cognitive for f in fns), default=0),
            cyclomatic_total=sum(f.cyclomatic for f in fns),
            cyclomatic_max=max((f.cyclomatic for f in fns), default=0),
            nesting_max=max((f.nesting for f in fns), default=0),
            npath_max=max((f.npath for f in fns), default=0),
            exits_total=sum(f.exits for f in fns),
            trivial_wrappers=sum(1 for f in fns if f.trivial_wrapper),
        ))

    return {
        "root": root.as_posix(),
        "overview": {
            "functions": len(prod_functions),
            "files": prod_files,
            "lines": prod_lines,
            "test_files": test_files,
            "test_lines": test_lines,
        },
        "complexity": _summarize_metrics(prod_functions, DEFAULT_METRICS),
        "erosion": _compute_erosion(prod_functions),
        "files": [f.to_dict() for f in file_summaries],
        "functions": [f.to_dict() for f in prod_functions],
        "_fn_objs": prod_functions,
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


def _resolve_base_ref(root: Path, explicit: str | None) -> str | None:
    if explicit:
        return explicit
    status = _git(root, "status", "--porcelain")
    if status.returncode == 0 and status.stdout.strip():
        head = _git(root, "rev-parse", "--verify", "HEAD")
        if head.returncode == 0:
            return "HEAD"
    for cand in BRANCH_BASES:
        mb = _git(root, "merge-base", "HEAD", cand)
        if mb.returncode == 0 and mb.stdout.strip():
            return mb.stdout.strip()
    prev = _git(root, "rev-parse", "--verify", "HEAD~1")
    return prev.stdout.strip() if prev.returncode == 0 else None


def _changed_files(root: Path, base: str | None, staged: bool, explicit_files: Sequence[str]) -> list[str]:
    if explicit_files:
        return sorted({p.strip().replace("\\", "/").lstrip("./") for p in explicit_files if p.strip()})
    rels: set[str] = set()
    if staged:
        res = _git(root, "diff", "--cached", "--name-only")
        rels.update(ln.strip() for ln in res.stdout.splitlines() if ln.strip())
    elif base:
        res = _git(root, "diff", "--name-only", base)
        rels.update(ln.strip() for ln in res.stdout.splitlines() if ln.strip())
        untracked = _git(root, "ls-files", "--others", "--exclude-standard")
        rels.update(ln.strip() for ln in untracked.stdout.splitlines() if ln.strip())
    return sorted(r for r in rels if Path(r).suffix.lower() in SUPPORTED_EXTS)


def _read_git_blob(root: Path, ref: str | None, rel: str) -> str | None:
    if ref is None:
        return None
    res = _git(root, "show", f"{ref}:{rel}")
    return res.stdout if res.returncode == 0 else None


def _read_head_source(root: Path, rel: str, staged: bool) -> str | None:
    if staged:
        return _read_git_blob(root, "", rel)
    fp = root / rel
    if not fp.is_file():
        return None
    try:
        return fp.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return None


def compare_function_sets(base_fns: Sequence[FunctionMetrics], head_fns: Sequence[FunctionMetrics]) -> dict:
    base_map = {fn.key: fn for fn in base_fns}
    head_map = {fn.key: fn for fn in head_fns}
    changes: list[FunctionChange] = []
    for key, after in head_map.items():
        before = base_map.get(key)
        if before is None:
            continue
        diffs = tuple(
            MetricChange(m, before.metric_value(m), after.metric_value(m))
            for m in DIFF_METRICS
            if before.metric_value(m) != after.metric_value(m)
        )
        if diffs:
            changes.append(FunctionChange(after, diffs))

    worse = sorted(
        (c for c in changes if c.worse),
        key=lambda c: (-c.largest_move(), c.function.key),
    )
    better = sorted(
        (c for c in changes if not c.worse),
        key=lambda c: (-c.largest_move(), c.function.key),
    )
    added = sorted(
        (fn for key, fn in head_map.items() if key not in base_map),
        key=lambda fn: (-fn.cognitive, -fn.lines, fn.key),
    )
    removed = sorted(key for key in base_map if key not in head_map)

    sig_worse = [c for c in worse if c.significant]
    sig_better = [c for c in better if c.significant]
    blocking_worse = [c for c in worse if c.blocking]
    added_outliers = [
        fn for fn in added
        if fn.cognitive >= OUTLIER_COGNITIVE or fn.nesting >= OUTLIER_NESTING
    ]
    blocking_outliers = [
        fn for fn in added
        if fn.cognitive >= BLOCK_OUTLIER_COGNITIVE or fn.nesting >= BLOCK_OUTLIER_NESTING
    ]
    base_wrapper_keys = {fn.key for fn in base_fns if fn.trivial_wrapper}
    new_trivial_wrappers = [
        fn for fn in head_fns
        if fn.trivial_wrapper and fn.key not in base_wrapper_keys
    ]
    base_lines = sum(fn.lines for fn in base_fns)
    head_lines = sum(fn.lines for fn in head_fns)
    base_erosion = _compute_erosion(base_fns)
    head_erosion = _compute_erosion(head_fns)
    has_function_delta = bool(worse or better or added or removed or new_trivial_wrappers)

    headline = _build_diff_headline(len(worse), len(better), len(added), len(removed), base_lines, head_lines)
    return {
        "headline": headline,
        "base_lines": base_lines,
        "head_lines": head_lines,
        "has_function_delta": has_function_delta,
        "worse": [c.to_dict() for c in worse],
        "significant_worse": [c.to_dict() for c in sig_worse],
        "blocking_worse": [c.to_dict() for c in blocking_worse],
        "better": [c.to_dict() for c in better],
        "significant_better": [c.to_dict() for c in sig_better],
        "added": [fn.to_dict() for fn in added],
        "added_outliers": [fn.to_dict() for fn in added_outliers],
        "blocking_outliers": [fn.to_dict() for fn in blocking_outliers],
        "new_trivial_wrappers": [fn.to_dict() for fn in new_trivial_wrappers],
        "removed": removed,
        "erosion_before": base_erosion,
        "erosion_after": head_erosion,
    }


def _build_diff_headline(worse: int, better: int, added: int, removed: int, base_lines: int, head_lines: int) -> str:
    if not (worse or better or added or removed):
        return "No function changed complexity."
    w_part = "No function got worse" if worse == 0 else f"{worse} function{'s' if worse != 1 else ''} got worse"
    parts = [f"{w_part}, {better} got better." if better else f"{w_part}."]
    arrivals = []
    if added:
        arrivals.append(f"{added} new")
    if removed:
        arrivals.append(f"{removed} removed")
    if arrivals:
        parts.append(", ".join(arrivals) + ".")
    if base_lines != head_lines:
        parts.append(f"Function lines {base_lines:,} -> {head_lines:,}.")
    return " ".join(parts)


def diff_repo(
    root: Path,
    base: str | None = None,
    staged: bool = False,
    explicit_files: Sequence[str] = (),
    include_tests: bool = False,
) -> dict:
    root = root.resolve()
    resolved_base = _resolve_base_ref(root, base)
    files = _changed_files(root, resolved_base, staged, explicit_files)
    if not include_tests:
        files = [f for f in files if not _is_test_path(f)]
    base_fns: list[FunctionMetrics] = []
    head_fns: list[FunctionMetrics] = []
    for rel in files:
        b_src = _read_git_blob(root, resolved_base, rel)
        if b_src is not None:
            base_fns.extend(analyze_source(rel, b_src))
        h_src = _read_head_source(root, rel, staged)
        if h_src is not None:
            head_fns.extend(analyze_source(rel, h_src))
    comparison = compare_function_sets(base_fns, head_fns)
    comparison["root"] = root.as_posix()
    comparison["base"] = resolved_base
    comparison["files_compared"] = files
    return comparison


# ---------------------------------------------------------------------------
# Formatting (CLI overview, --files, --functions, diff markdown & brief)
# ---------------------------------------------------------------------------


def format_overview(report: dict, metrics: Sequence[str]) -> str:
    ov = report["overview"]
    er = report["erosion"]
    lines = [
        "Overview",
        f"  functions   {ov['functions']:,}",
        f"  files       {ov['files']:,}",
        f"  lines       {ov['lines']:,}",
        f"  test files  {ov['test_files']:,}",
        f"  test lines  {ov['test_lines']:,}",
        "",
        "Complexity",
        f"  {'metric':<12} {'total':>8} {'avg':>10} {'max':>10}  worst",
    ]
    comp = report["complexity"]
    for m in metrics:
        row = comp.get(m)
        if not row:
            continue
        tot = "-" if row["total"] is None else _fmt_int(row["total"])
        worst = row["worst"]
        loc = f"{worst['name']}  {worst['file']}:{worst['line']}" if worst else "-"
        lines.append(f"  {m:<12} {tot:>8} {_fmt_avg(row['avg']):>10} {_fmt_int(row['max']):>10}  {loc}")
    lines.extend([
        "",
        "Erosion & Anti-Gaming (directional; do not hill-climb)",
        f"  high-CC mass (CC>{HIGH_CC_THRESHOLD})  {er['high_cc_mass_pct']:.1f}% (mass={er['mass_cc']:.1f})",
        f"  top-20% cognitive    {er['top20_cognitive_share_pct']:.1f}%",
        f"  trivial wrappers     {er['trivial_wrappers_count']} (tiny <=3L fns: {er['tiny_functions_pct']:.1f}%)",
        "",
        "More detail: --files, --functions [PATHS...], or `diff --base <ref>`",
    ])
    return "\n".join(lines)


def format_functions(report: dict, metrics: Sequence[str], show_all: bool, top: int) -> str:
    primary = metrics[0]
    fns: list[FunctionMetrics] = list(report["_fn_objs"])
    fns.sort(key=lambda fn: (-fn.metric_value(primary), -fn.cognitive, -fn.lines, fn.key))
    shown = fns if show_all else fns[:top]
    header_cols = "  ".join(f"{m:>10}" for m in metrics)
    lines = [
        f"Functions, worst {primary} first ({len(shown)} of {len(fns)})",
        f"  {header_cols}  {'function':<32}  location",
    ]
    for fn in shown:
        vals = "  ".join(f"{_fmt_int(fn.metric_value(m)):>10}" for m in metrics)
        flag = " [wrapper]" if fn.trivial_wrapper else ""
        lines.append(f"  {vals}  {fn.name:<32}  {fn.file}:{fn.line}{flag}")
    if not shown:
        lines.append("  (no functions found)")
    return "\n".join(lines)


def format_files(report: dict, show_all: bool, top: int) -> str:
    rows = sorted(report["files"], key=lambda r: (-r["cognitive_max"], -r["cognitive_total"], r["file"]))
    shown = rows if show_all else rows[:top]
    lines = [
        f"Files, worst max-cognitive first ({len(shown)} of {len(rows)})",
        f"  {'max_cog':>7}  {'tot_cog':>7}  {'max_cyc':>7}  {'nest':>4}  {'fns':>4}  {'lines':>6}  {'wrap':>4}  file",
    ]
    for r in shown:
        lines.append(
            f"  {r['cognitive_max']:>7}  {r['cognitive_total']:>7}  {r['cyclomatic_max']:>7}  "
            f"{r['nesting_max']:>4}  {r['functions']:>4}  {r['lines']:>6}  {r['trivial_wrappers']:>4}  {r['file']}"
        )
    if not shown:
        lines.append("  (no files found)")
    return "\n".join(lines)


def format_diff_markdown(diff: dict, max_rows: int = 12) -> str:
    lines = ["### Code Quality Delta", "", diff["headline"], ""]
    sig_worse = diff.get("significant_worse") or []
    sig_better = diff.get("significant_better") or []
    outliers = diff.get("added_outliers") or []
    if sig_worse or sig_better or outliers:
        lines.append("| Function | Location | Change |")
        lines.append("| --- | --- | --- |")
        for item in sig_worse[:max_rows]:
            ch = ", ".join(f"{c['metric']} {_fmt_int(c['before'])} -> {_fmt_int(c['after'])}" for c in item["changes"])
            lines.append(f"| `{item['name']}` | `{item['file']}:{item['line']}` | **Worse**: {ch} |")
        for fn in outliers[:max_rows]:
            lines.append(
                f"| `{fn['name']}` | `{fn['file']}:{fn['line']}` | "
                f"**New outlier**: cognitive {fn['cognitive']}, cyclomatic {fn['cyclomatic']}, nesting {fn['nesting']}, lines {fn['lines']} |"
            )
        for item in sig_better[:max_rows]:
            ch = ", ".join(f"{c['metric']} {_fmt_int(c['before'])} -> {_fmt_int(c['after'])}" for c in item["changes"])
            lines.append(f"| `{item['name']}` | `{item['file']}:{item['line']}` | **Better**: {ch} |")
        lines.append("")
    eb = diff.get("erosion_before") or {}
    ea = diff.get("erosion_after") or {}
    lines.append(
        f"- High-CC mass (CC>{HIGH_CC_THRESHOLD}): `{eb.get('high_cc_mass_pct', 0.0):.1f}%` -> `{ea.get('high_cc_mass_pct', 0.0):.1f}%` "
        f"| Trivial wrappers: `{eb.get('trivial_wrappers_count', 0)}` -> `{ea.get('trivial_wrappers_count', 0)}`"
    )
    lines.append("- Guidance: metrics point at code worth a second look; do not hill-climb numbers or fragment functions into trivial wrappers.")
    return "\n".join(lines)


def format_brief_summary(diff: dict, acks: Sequence[dict] = ()) -> str:
    """Compact telemetry block for self_grill.py Prosecutor and loop.py prompts."""
    if not diff.get("files_compared"):
        return ""
    sig_w = diff.get("significant_worse") or []
    outliers = diff.get("added_outliers") or []
    new_wrappers = diff.get("new_trivial_wrappers") or []
    ea = diff.get("erosion_after") or {}
    has_signal = bool(sig_w or outliers or new_wrappers)
    if not has_signal and not (diff.get("significant_better") or []):
        base_text = f"Code Quality Delta: {diff['headline']} (no significant complexity regressions; high-CC mass {ea.get('high_cc_mass_pct', 0.0):.1f}%)."
    else:
        base_text = format_diff_markdown(diff, max_rows=8)
    if not acks:
        return base_text
    ack_lines = ["", "### Acknowledged Complexity Tradeoffs (Prosecutor audit required)"]
    for item in acks:
        m = item.get("metrics") or {}
        ack_lines.append(
            f"- `{item['fn_key']}` (cognitive={m.get('cognitive', '?')}, cyclomatic={m.get('cyclomatic', '?')}, "
            f"nesting={m.get('nesting', '?')}): {item['reason']}"
        )
    return base_text + "\n" + "\n".join(ack_lines)


# ---------------------------------------------------------------------------
# Fail-closed enforcement: tree-bound receipts, justified acks, verdict & hooks
# ---------------------------------------------------------------------------


def _is_git_repo(root: Path) -> bool:
    if (root / ".git").exists():
        return True
    return _git(root, "rev-parse", "--is-inside-work-tree").returncode == 0


def _state_dir(root: Path, *, create: bool = True) -> Path:
    if root.is_symlink():
        raise ValueError(f"refusing symlinked root: {root}")
    scratch = root / ".scratch"
    if scratch.is_symlink():
        raise ValueError(f"refusing symlinked .scratch dir: {scratch}")
    cq_dir = scratch / "code-quality"
    if cq_dir.is_symlink():
        raise ValueError(f"refusing symlinked code-quality dir: {cq_dir}")
    if create:
        scratch.mkdir(parents=True, exist_ok=True)
        gi = scratch / ".gitignore"
        if not gi.exists():
            gi.write_text("*\n", encoding="utf-8")
        cq_dir.mkdir(parents=True, exist_ok=True)
    return cq_dir


def _atomic_write_text(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=str(path.parent))
    tmp_path = Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            handle.write(text)
            handle.flush()
            os.fsync(handle.fileno())
        for attempt in range(5):
            try:
                os.replace(str(tmp_path), str(path))
                return
            except PermissionError:
                if attempt == 4:
                    raise
                time.sleep(0.05 * (attempt + 1))
    finally:
        if tmp_path.exists():
            try:
                tmp_path.unlink()
            except OSError:
                pass


def _sha256_text(text: str | None) -> str:
    if text is None:
        return "MISSING"
    norm = text.replace("\r\n", "\n")
    return hashlib.sha256(norm.encode("utf-8", errors="replace")).hexdigest()


def _compute_code_tree_sha(root: Path, base: str | None, files: Sequence[str], *, staged: bool = False) -> str:
    h = hashlib.sha256()
    h.update(f"mode:{'staged' if staged else 'worktree'}\n".encode("utf-8"))
    for rel in sorted(files):
        b_hash = _sha256_text(_read_git_blob(root, base, rel))
        h_hash = _sha256_text(_read_head_source(root, rel, staged))
        h.update(f"{rel}|{b_hash}|{h_hash}\n".encode("utf-8"))
    return h.hexdigest()


def _staged_differs_from_worktree(root: Path, *, include_tests: bool = False) -> bool:
    staged_files = _changed_files(root, None, staged=True, explicit_files=())
    if not include_tests:
        staged_files = [f for f in staged_files if not _is_test_path(f)]
    for rel in staged_files:
        idx_src = _read_head_source(root, rel, staged=True)
        wt_src = _read_head_source(root, rel, staged=False)
        if (idx_src or "").replace("\r\n", "\n") != (wt_src or "").replace("\r\n", "\n"):
            return True
    return False


def _receipt_digest(code_tree_sha: str, mode: str, staged: bool, base: str, files: Sequence[str]) -> str:
    files_json = json.dumps(sorted(files), separators=(",", ":"), ensure_ascii=True)
    payload = f"dmb-cq-receipt-v1|{code_tree_sha}|{mode}|{int(staged)}|{base}|{files_json}"
    return hashlib.sha256(payload.encode("utf-8")).hexdigest()


def _ack_digest(fn_key: str, metrics: dict[str, int], reason: str) -> str:
    clean_metrics = {m: int(metrics.get(m, 0)) for m in DIFF_METRICS}
    m_json = json.dumps(clean_metrics, sort_keys=True, separators=(",", ":"), ensure_ascii=True)
    payload = f"dmb-cq-ack-v1|{fn_key}|{m_json}|{reason}"
    return hashlib.sha256(payload.encode("utf-8")).hexdigest()


def record_receipt(
    root: Path,
    diff: dict,
    *,
    mode: str = "diff",
    staged: bool = False,
) -> dict | None:
    root = root.resolve()
    files = list(diff.get("files_compared") or [])
    if not files or not _is_git_repo(root):
        return None
    base = str(diff.get("base") or "")
    tree_sha = _compute_code_tree_sha(root, base or None, files, staged=staged)
    receipt = {
        "version": 1,
        "mode": mode,
        "staged": bool(staged),
        "base": base,
        "files_compared": sorted(files),
        "code_tree_sha": tree_sha,
        "has_function_delta": bool(diff.get("has_function_delta")),
        "blocking_worse_count": len(diff.get("blocking_worse") or []),
        "blocking_outliers_count": len(diff.get("blocking_outliers") or []),
        "new_trivial_wrappers_count": len(diff.get("new_trivial_wrappers") or []),
        "observed_utc": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "receipt_sha256": _receipt_digest(tree_sha, mode, staged, base, files),
    }
    path = _state_dir(root, create=True) / "receipt.json"
    if path.is_symlink():
        raise ValueError(f"refusing symlinked receipt: {path}")
    _atomic_write_text(path, json.dumps(receipt, indent=2) + "\n")
    return receipt


def _load_receipt(root: Path) -> tuple[dict | None, bool]:
    cq_dir = _state_dir(root, create=False)
    path = cq_dir / "receipt.json"
    if path.is_symlink():
        return None, True
    if not path.is_file():
        return None, False
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None, True
    if not isinstance(data, dict):
        return None, True
    expected = _receipt_digest(
        str(data.get("code_tree_sha") or ""),
        str(data.get("mode") or ""),
        bool(data.get("staged")),
        str(data.get("base") or ""),
        list(data.get("files_compared") or []),
    )
    if data.get("receipt_sha256") != expected:
        return None, True
    return data, False


def _validate_ack_reason(reason: str) -> str:
    clean = re.sub(r"\s+", " ", str(reason or "")).strip()
    if len(clean) < MIN_ACK_REASON_CHARS:
        raise ValueError(
            f"ack --reason must explain the concrete engineering tradeoff (at least {MIN_ACK_REASON_CHARS} characters)."
        )
    if ACK_VAGUE_RE.match(clean):
        raise ValueError(f"vague boilerplate ack --reason rejected ({clean!r}); state the concrete invariant or tradeoff.")
    words = re.findall(r"[A-Za-z0-9_]+", clean)
    if len(set(w.lower() for w in words)) < 3:
        raise ValueError("ack --reason must contain a concrete tradeoff explanation (at least 3 distinct words).")
    return clean


def load_acks(root: Path) -> tuple[dict[str, dict], bool]:
    cq_dir = _state_dir(root, create=False)
    path = cq_dir / "acks.json"
    if path.is_symlink():
        return {}, True
    if not path.is_file():
        return {}, False
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return {}, True
    if not isinstance(data, dict) or not isinstance(data.get("acks"), dict):
        return {}, True
    valid: dict[str, dict] = {}
    for key, entry in data["acks"].items():
        if not isinstance(entry, dict):
            return {}, True
        metrics = entry.get("metrics")
        reason = str(entry.get("reason") or "")
        if not isinstance(metrics, dict) or entry.get("fn_key") != key:
            return {}, True
        if entry.get("ack_sha256") != _ack_digest(key, metrics, reason):
            return {}, True
        valid[key] = entry
    return valid, False


def _ack_covers_metrics(ack: dict, metrics: dict[str, int]) -> bool:
    saved = ack.get("metrics") or {}
    return all(int(metrics.get(m, 0)) <= int(saved.get(m, 0)) for m in DIFF_METRICS)


def _item_metrics(item: dict) -> dict[str, int]:
    if isinstance(item.get("metrics"), dict):
        return {m: int(item["metrics"].get(m, 0)) for m in DIFF_METRICS}
    return {m: int(item.get(m, 0)) for m in DIFF_METRICS}


def _item_key(item: dict) -> str:
    return str(item.get("key") or f"{item['file']}::{item['name']}")


def _match_selector(selector: str, items: Sequence[dict]) -> dict | None:
    norm = selector.strip().replace("\\", "/")
    exact = [it for it in items if _item_key(it) == norm]
    if exact:
        return exact[0]
    by_name = [it for it in items if it.get("name") == norm]
    if len(by_name) == 1:
        return by_name[0]
    if len(by_name) > 1:
        keys = ", ".join(_item_key(it) for it in by_name)
        raise ValueError(f"ambiguous --fn {selector!r}; specify full key: {keys}")
    return None


def record_ack(
    root: Path,
    fn_selector: str,
    reason: str,
    *,
    base: str | None = None,
    staged: bool = False,
) -> dict:
    root = root.resolve()
    clean_reason = _validate_ack_reason(reason)
    diff = diff_repo(root, base=base, staged=staged)
    wrappers = diff.get("new_trivial_wrappers") or []
    if _match_selector(fn_selector, wrappers) is not None:
        raise ValueError(
            f"trivial pass-through wrapper {fn_selector!r} cannot be acknowledged; "
            "inline it or extract a cohesive helper with real logic."
        )
    candidates = [
        *(diff.get("blocking_worse") or []),
        *(diff.get("blocking_outliers") or []),
        *(diff.get("significant_worse") or []),
        *(diff.get("added_outliers") or []),
    ]
    target = _match_selector(fn_selector, candidates)
    if target is None:
        avail = sorted({_item_key(it) for it in candidates})
        hint = f" (current candidates: {', '.join(avail[:8])})" if avail else " (no regressions or outliers in current diff)"
        raise ValueError(f"function {fn_selector!r} not found in current complexity regressions/outliers{hint}")
    fn_key = _item_key(target)
    metrics = _item_metrics(target)
    acks, tampered = load_acks(root)
    if tampered:
        acks = {}
    entry = {
        "fn_key": fn_key,
        "file": target["file"],
        "name": target["name"],
        "line": target["line"],
        "metrics": metrics,
        "reason": clean_reason,
        "acked_utc": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "ack_sha256": _ack_digest(fn_key, metrics, clean_reason),
    }
    acks[fn_key] = entry
    acks_path = _state_dir(root, create=True) / "acks.json"
    if acks_path.is_symlink():
        raise ValueError(f"refusing symlinked acks file: {acks_path}")
    _atomic_write_text(acks_path, json.dumps({"version": 1, "acks": acks}, indent=2) + "\n")
    record_receipt(root, diff, mode="ack", staged=staged)
    return {"ok": True, "ack": entry}


def _classify_acked_items(
    items: Sequence[dict],
    acks: dict[str, dict],
) -> tuple[list[dict], list[dict], list[dict]]:
    unacked: list[dict] = []
    stale_acked: list[dict] = []
    acked: list[dict] = []
    for item in items:
        key = _item_key(item)
        metrics = _item_metrics(item)
        saved = acks.get(key)
        if saved is None:
            unacked.append(item)
        elif _ack_covers_metrics(saved, metrics):
            acked.append(saved)
        else:
            stale_acked.append(item)
    return unacked, stale_acked, acked


def _format_gate_block_reason(
    script_hint: str,
    *,
    eval_staged: bool,
    receipt_issue: str,
    acks_tampered: bool,
    wrappers: Sequence[dict],
    unacked_worse: Sequence[dict],
    unacked_outliers: Sequence[dict],
    stale_items: Sequence[dict],
) -> str:
    lines = ["deepmodebot code-quality gate blocked:"]
    staged_flag = " --staged" if eval_staged else ""
    if acks_tampered:
        lines.append("- Anti-tamper: `.scratch/code-quality/acks.json` failed integrity verification. Re-record justifications via `code_quality.py ack`.")
    for w in wrappers[:5]:
        lines.append(
            f"- Hard block (anti-gaming trivial wrapper): `{_item_key(w)}` ({w['file']}:{w['line']}) is a pass-through forwarding wrapper. "
            "Inline it or replace with cohesive logic (cannot be acknowledged)."
        )
    for item in unacked_worse[:5]:
        deltas = ", ".join(f"{c['metric']} {_fmt_int(c['before'])}->{_fmt_int(c['after'])}" for c in item["changes"])
        lines.append(f"- Unacked regression: `{_item_key(item)}` ({item['file']}:{item['line']}): {deltas}")
    for fn in unacked_outliers[:5]:
        lines.append(
            f"- Unacked severe outlier: `{_item_key(fn)}` ({fn['file']}:{fn['line']}): "
            f"cognitive={fn['cognitive']}, cyclomatic={fn['cyclomatic']}, nesting={fn['nesting']}, lines={fn['lines']}"
        )
    for item in stale_items[:5]:
        lines.append(f"- Stale ack (function worsened after acknowledgement): `{_item_key(item)}` ({item['file']}:{item['line']})")
    if receipt_issue:
        lines.append(f"- {receipt_issue}")
    remedies: list[str] = []
    if unacked_worse or unacked_outliers or stale_items:
        sample = _item_key((unacked_worse or unacked_outliers or stale_items)[0])
        remedies.append(
            f'Simplify the hotspot(s) and re-run `py -3 -B "{script_hint}" diff --root .{staged_flag}`, '
            f'OR justify an irreducible tradeoff via `py -3 -B "{script_hint}" ack --root .{staged_flag} --fn "{sample}" --reason "<concrete tradeoff>"`.'
        )
    elif receipt_issue:
        remedies.append(f'Run `py -3 -B "{script_hint}" diff --root .{staged_flag}` and inspect the complexity delta before continuing.')
    if remedies:
        lines.append("Fix: " + " ".join(remedies))
    return "\n".join(lines)


def _check_receipt_freshness(
    root: Path,
    live_tree_sha: str,
    *,
    eval_staged: bool,
) -> tuple[bool, str]:
    receipt, tampered = _load_receipt(root)
    if tampered:
        return False, "Anti-tamper: `.scratch/code-quality/receipt.json` failed integrity verification."
    if receipt is None:
        return False, "Missing fresh code-quality receipt for changed production functions."
    if receipt.get("code_tree_sha") != live_tree_sha:
        kind = "staged index" if eval_staged else "working tree"
        return False, f"Stale code-quality receipt: production code in {kind} changed after the last `code_quality.py` run."
    return True, ""


def evaluate_gate(
    root: Path,
    *,
    base: str | None = None,
    staged: bool = False,
    explicit_files: Sequence[str] = (),
    require_receipt: bool = False,
    check_staged_mismatch: bool = False,
) -> dict:
    root = root.resolve()
    if not explicit_files and not _is_git_repo(root):
        return {"passed": True, "block": False, "verdict": "NOT_GIT_REPO", "status": "", "reason": "", "acked": []}
    eval_staged = staged or (check_staged_mismatch and not explicit_files and _staged_differs_from_worktree(root))
    diff = diff_repo(root, base=base, staged=eval_staged, explicit_files=explicit_files)
    files = diff.get("files_compared") or []
    if not files:
        return {"passed": True, "block": False, "verdict": "NO_CODE_CHANGES", "status": "", "reason": "", "acked": [], "diff": diff}
    if not diff.get("has_function_delta"):
        return {"passed": True, "block": False, "verdict": "NO_FUNCTION_CHANGES", "status": "", "reason": "", "acked": [], "diff": diff}
    live_sha = _compute_code_tree_sha(root, diff.get("base"), files, staged=eval_staged)
    acks, acks_tampered = load_acks(root)
    unacked_worse, stale_worse, acked_w = _classify_acked_items(diff.get("blocking_worse") or [], acks)
    unacked_outliers, stale_outliers, acked_o = _classify_acked_items(diff.get("blocking_outliers") or [], acks)
    wrappers = list(diff.get("new_trivial_wrappers") or [])
    stale_items = [*stale_worse, *stale_outliers]
    acked_list = [*acked_w, *acked_o]
    receipt_fresh = True
    receipt_issue = ""
    if require_receipt:
        receipt_fresh, receipt_issue = _check_receipt_freshness(root, live_sha, eval_staged=eval_staged)
    blocked = bool(acks_tampered or wrappers or unacked_worse or unacked_outliers or stale_items or not receipt_fresh)
    script_hint = Path(__file__).resolve().as_posix()
    reason = ""
    if blocked:
        reason = _format_gate_block_reason(
            script_hint,
            eval_staged=eval_staged,
            receipt_issue=receipt_issue,
            acks_tampered=acks_tampered,
            wrappers=wrappers,
            unacked_worse=unacked_worse,
            unacked_outliers=unacked_outliers,
            stale_items=stale_items,
        )
    verdict_code = "CODE_QUALITY_PASSED" if not blocked else (
        "TRIVIAL_WRAPPER_BLOCKED" if wrappers else (
            "UNACKED_COMPLEXITY" if (unacked_worse or unacked_outliers or stale_items) else "RECEIPT_REQUIRED"
        )
    )
    status = "cq ok" if not blocked else f"cq blocked ({verdict_code.lower()})"
    return {
        "passed": not blocked,
        "block": blocked,
        "verdict": verdict_code,
        "status": status,
        "reason": reason,
        "staged_checked": eval_staged,
        "code_tree_sha": live_sha,
        "receipt_fresh": receipt_fresh,
        "acks_tampered": acks_tampered,
        "new_trivial_wrappers": wrappers,
        "unacked_regressions": unacked_worse,
        "unacked_outliers": unacked_outliers,
        "stale_acks": stale_items,
        "acked": acked_list,
        "diff": diff,
    }


def _maybe_record_scan_receipt(root: Path, report: dict, paths: Sequence[str], *, no_receipt: bool) -> None:
    if no_receipt or not _is_git_repo(root):
        return
    dirty = _git(root, "status", "--porcelain")
    if dirty.returncode != 0 or not dirty.stdout.strip():
        return
    diff = diff_repo(root)
    changed_prod = set(diff.get("files_compared") or [])
    if not changed_prod:
        return
    scanned = {row["file"] for row in (report.get("files") or [])}
    if not paths or changed_prod.issubset(scanned):
        record_receipt(root, diff, mode="scan", staged=False)


def _parse_metrics(raw: str | None) -> list[str]:
    if not raw:
        return list(DEFAULT_METRICS)
    picked = [m.strip().lower().replace("-", "_") for m in raw.split(",") if m.strip()]
    bad = [m for m in picked if m not in FUNCTION_METRICS]
    if bad:
        raise SystemExit(f"unknown metric(s): {', '.join(bad)} (valid: {', '.join(FUNCTION_METRICS)})")
    return picked or list(DEFAULT_METRICS)


def _build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(
        prog="code_quality.py",
        description="Standalone zero-dependency polyglot code-quality analyzer and fail-closed backpressure gate.",
    )
    sub = p.add_subparsers(dest="cmd")

    scan_p = sub.add_parser("scan", help="Measure project, files, or functions (default).")
    _add_scan_args(scan_p)

    diff_p = sub.add_parser("diff", help="Compare complexity deltas against a git base ref.")
    diff_p.add_argument("--root", default=".", help="Repository root.")
    diff_p.add_argument("--base", default=None, help="Git base ref (auto-detected if omitted).")
    diff_p.add_argument("--staged", action="store_true", help="Compare staged index vs base.")
    diff_p.add_argument("--files", default="", help="Comma-separated repo-relative files.")
    diff_p.add_argument("--include-tests", action="store_true", help="Include test files.")
    diff_p.add_argument("--no-receipt", action="store_true", help="Do not write freshness receipt.")
    diff_p.add_argument("--markdown", action="store_true", help="Render PR-ready Markdown.")
    diff_p.add_argument("--json", action="store_true", help="Emit structured JSON.")

    ack_p = sub.add_parser("ack", help="Record a concrete engineering tradeoff justification for a blocking hotspot.")
    ack_p.add_argument("--root", default=".", help="Repository root.")
    ack_p.add_argument("--fn", required=True, help="Function key (`file::name` or unique function name).")
    ack_p.add_argument("--reason", required=True, help="Concrete architectural/engineering tradeoff explanation.")
    ack_p.add_argument("--base", default=None, help="Git base ref (auto-detected if omitted).")
    ack_p.add_argument("--staged", action="store_true", help="Match against staged index diff.")
    ack_p.add_argument("--json", action="store_true", help="Emit structured JSON.")

    verdict_p = sub.add_parser("verdict", help="Evaluate fail-closed code-quality gate verdict (exit 1 when blocked).")
    verdict_p.add_argument("--root", default=".", help="Repository root.")
    verdict_p.add_argument("--base", default=None, help="Git base ref (auto-detected if omitted).")
    verdict_p.add_argument("--staged", action="store_true", help="Evaluate staged index vs base.")
    verdict_p.add_argument("--files", default="", help="Comma-separated repo-relative files.")
    verdict_p.add_argument("--require-receipt", action="store_true", help="Require a fresh receipt matching current code tree.")
    verdict_p.add_argument("--strict", action="store_true", help="Exit 1 when blocked (default on verdict).")
    verdict_p.add_argument("--json", action="store_true", help="Emit structured JSON.")

    hook_p = sub.add_parser("hook-check", help="Lifecycle hook gate check (always exits 0 with JSON verdict).")
    hook_p.add_argument("--root", default=".", help="Repository root.")
    hook_p.add_argument("--event", required=True, choices=("pre-ship", "stop"), help="Hook lifecycle event.")
    hook_p.add_argument("--base", default=None, help="Git base ref (auto-detected if omitted).")
    hook_p.add_argument("--staged", action="store_true", help="Evaluate staged index vs base.")
    hook_p.add_argument("--dirty", action="store_true", help="Session edited repository files.")
    hook_p.add_argument("--require-receipt", action="store_true", help="Require a fresh code_quality.py receipt.")
    hook_p.add_argument("--json", action="store_true", help="Emit structured JSON.")
    return p


def _add_scan_args(parser: argparse.ArgumentParser) -> None:
    parser.add_argument("paths", nargs="*", help="Optional relative file or directory paths.")
    parser.add_argument("--root", default=".", help="Repository root.")
    view = parser.add_mutually_exclusive_group()
    view.add_argument("--files", action="store_true", help="One row per file.")
    view.add_argument("--functions", action="store_true", help="One row per function, worst first.")
    parser.add_argument("--metrics", default=None, help="Comma-separated metrics (first sorts rows).")
    parser.add_argument("--all", action="store_true", help="Show every row instead of top 10.")
    parser.add_argument("--top", type=int, default=DEFAULT_TOP, help="Max rows without --all.")
    parser.add_argument("--include-tests", action="store_true", help="Include test files.")
    parser.add_argument("--no-receipt", action="store_true", help="Do not write freshness receipt.")
    parser.add_argument("--json", action="store_true", help="Emit structured JSON.")


def _cmd_diff(args: argparse.Namespace, root: Path) -> int:
    explicit = [x for x in args.files.split(",") if x.strip()] if args.files else []
    res = diff_repo(root, base=args.base, staged=args.staged, explicit_files=explicit, include_tests=args.include_tests)
    if not args.no_receipt and not explicit:
        record_receipt(root, res, mode="diff", staged=args.staged)
    if args.json:
        print(json.dumps(res, indent=2))
    else:
        print(format_diff_markdown(res))
    return 0


def _cmd_ack(args: argparse.Namespace, root: Path) -> int:
    res = record_ack(root, args.fn, args.reason, base=args.base, staged=args.staged)
    if args.json:
        print(json.dumps(res, indent=2))
    else:
        ack = res["ack"]
        print(f"Acknowledged {ack['fn_key']} (metrics={ack['metrics']}): {ack['reason']}")
    return 0


def _cmd_verdict(args: argparse.Namespace, root: Path) -> int:
    explicit = [x for x in args.files.split(",") if x.strip()] if args.files else []
    res = evaluate_gate(
        root,
        base=args.base,
        staged=args.staged,
        explicit_files=explicit,
        require_receipt=args.require_receipt,
    )
    if args.json:
        print(json.dumps(res, indent=2))
    else:
        print(res["reason"] if res["block"] else f"{res['verdict']}: {res['status'] or 'clean'}")
    return 0 if res["passed"] else 1


def _cmd_hook_check(args: argparse.Namespace, root: Path) -> int:
    res = evaluate_gate(
        root,
        base=args.base,
        staged=args.staged,
        require_receipt=args.require_receipt,
        check_staged_mismatch=(args.event == "pre-ship"),
    )
    payload = {
        "block": bool(res["block"]),
        "reason": str(res["reason"]),
        "status": str(res["status"]),
        "verdict": str(res["verdict"]),
    }
    print(json.dumps(payload))
    return 0


def _cmd_scan(args: argparse.Namespace, root: Path) -> int:
    metrics = _parse_metrics(args.metrics)
    report = analyze_root(root, paths=args.paths, include_tests=args.include_tests)
    _maybe_record_scan_receipt(root, report, args.paths, no_receipt=args.no_receipt)
    if args.json:
        payload = {k: v for k, v in report.items() if k != "_fn_objs"}
        print(json.dumps(payload, indent=2))
        return 0
    if args.functions:
        print(format_functions(report, metrics, show_all=args.all, top=args.top))
    elif args.files:
        print(format_files(report, show_all=args.all, top=args.top))
    else:
        print(format_overview(report, metrics))
    return 0


def main(argv: Sequence[str] | None = None) -> int:
    raw_argv = list(sys.argv[1:] if argv is None else argv)
    parser = _build_parser()
    if not raw_argv or raw_argv[0] not in ("scan", "diff", "ack", "verdict", "hook-check", "-h", "--help"):
        raw_argv = ["scan", *raw_argv]
    args = parser.parse_args(raw_argv)
    root = Path(args.root).resolve()
    if not root.exists():
        print(f"error: root does not exist: {root}", file=sys.stderr)
        return 2
    handlers = {
        "scan": _cmd_scan,
        "diff": _cmd_diff,
        "ack": _cmd_ack,
        "verdict": _cmd_verdict,
        "hook-check": _cmd_hook_check,
    }
    try:
        return handlers[args.cmd](args, root)
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
