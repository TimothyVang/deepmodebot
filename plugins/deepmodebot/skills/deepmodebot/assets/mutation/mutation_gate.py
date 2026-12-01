#!/usr/bin/env python3
"""Mutate the changed source lines of a diff and require the test command to fail for every valid mutant."""
import argparse
from contextlib import contextmanager
from dataclasses import dataclass
import importlib.util
import io
import json
import math
import os
from pathlib import Path, PurePosixPath
import random
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time
import tokenize

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "f2p-gate"))
try:
    import f2p_gate
finally:
    sys.path.pop(0)


LANGUAGES = {".py": "python", ".js": "js", ".jsx": "js", ".mjs": "js", ".cjs": "js", ".ts": "js", ".tsx": "js",
             ".mts": "js", ".cts": "js", ".go": "go", ".rs": "rust"}
DOCS_SUFFIXES = {".md", ".mdx", ".rst", ".adoc", ".txt", ".json", ".jsonc", ".yml", ".yaml", ".toml", ".ini", ".cfg",
                 ".conf", ".lock", ".xml", ".csv", ".svg", ".png", ".jpg", ".jpeg", ".gif", ".ico", ".webp", ".pdf"}
DOCS_NAMES = {".gitignore", ".gitattributes", ".editorconfig", ".npmrc", ".nvmrc", "license", "notice", "codeowners",
              "go.sum", "go.mod"}
TEST_PARENTS = {"test", "tests", "__tests__", "spec"}
SPEC_JS = re.compile(r"\.spec\.(?:js|jsx|ts|tsx|mjs|cjs)$")
KEYWORDS = frozenset({"return", "and", "or", "not", "in", "is", "if", "elif", "else", "yield", "await", "typeof",
                      "case", "lambda", "assert", "del", "raise", "while", "for", "with", "throw", "new", "delete",
                      "void", "instanceof", "of", "import", "from", "print", "match", "let", "const", "var", "as",
                      "where", "mut", "ref", "move", "break", "continue", "do", "extends"})
REGEX_AFTER = frozenset("(,=:[!&|?{};+-*%<>~^")
REGEX_WORDS = frozenset({"return", "typeof", "case", "throw", "in", "of", "delete", "void", "do", "else", "yield",
                         "await", "instanceof", "new"})
CHAR_LITERAL = re.compile(r"'(?:\\(?:u\{[0-9A-Fa-f_]+\}|x[0-9A-Fa-f]{2}|[^\n])|[^\\'\n])'")
RAW_STRING = re.compile(r"b?r(#*)\"")

EQUALITY_PY = re.compile(r"(?<![=!<>])(==|!=)(?!=)")
EQUALITY_C = re.compile(r"(?<![=!<>:])(===|!==|==|!=)(?!=)")
EQUALITY_SWAP = {"==": "!=", "!=": "==", "===": "!==", "!==": "==="}
RELATION_PY = re.compile(r"(?<![<>=!\-])(<=|>=|<(?![<=])|>(?![>=]))(?!=)")
RELATION_C = re.compile(r"(?<=\s)(<=|>=|<|>)(?=\s)")
RELATION_SWAP = {"<": "<=", "<=": "<", ">": ">=", ">=": ">"}
LOGIC_PY = re.compile(r"(?<![.\w])(and|or)(?!\w)")
LOGIC_C = re.compile(r"(?<![&|])(&&|\|\|)(?![&|=])")
LOGIC_SWAP = {"and": "or", "or": "and", "&&": "||", "||": "&&"}
BOOL_PY = re.compile(r"(?<![.\w])(True|False)(?!\w)")
BOOL_C = re.compile(r"(?<![.\w$])(true|false)(?![\w$])")
BOOL_SWAP = {"True": "False", "False": "True", "true": "false", "false": "true"}
NOT_PY = re.compile(r"(?<![.\w])not\b\s*")
NOT_C = re.compile(r"(?<![\w)\]!=<>])!(?![=!\[])")
GUARD_PY = re.compile(r"^\s*(?:if|elif)\s+(?P<c>.+?)\s*:$")
GUARD_JS = re.compile(r"\bif\s*\((?P<c>.*)\)\s*\{?$")
GUARD_BLOCK = re.compile(r"\bif\s+(?P<c>[^{]+?)\s*\{$")
RETURN_PY = re.compile(r"^\s*return\s+(?P<e>\S.*?)\s*$")
RETURN_C = re.compile(r"^\s*(?:\}\s*)?return\s+(?P<e>[^;]+?)\s*;?\s*$")
EXPONENT = re.compile(r"(?<![\w.])\d[\d_.]*[eE]$")
COMPILE_FAILURE = {
    "go": re.compile(r"(?m)^FAIL\t\S+ \[(?:build|setup) failed\]"),
    "rust": re.compile(r"(?m)^error(?:\[E\d+\])?: (?:could not compile|aborting due to)"),
    "js": re.compile(r"(?m)^(?:SyntaxError: |.*ERR_(?:INVALID|UNSUPPORTED)_TYPESCRIPT_SYNTAX)"),
}
ZERO_TESTS = {"unittest": re.compile(r"(?m)^Ran 0 tests? "), "node": re.compile(r"(?m)^# tests 0\s*$")}
INVALID_CAP_FACTOR = 4
BOUNDARY_OPERATORS = frozenset({"rel-swap"})
DEFAULT_MIN_SCORE = 0.6
OUTPUT_TAIL = 4000


@dataclass(frozen=True)
class Mutant:
    file: str
    lang: str
    line: int
    start: int
    end: int
    replacement: str
    operator: str
    original: str
    mutated: str


def blanked(chars, start, end):
    for index in range(start, end):
        if chars[index] not in "\r\n":
            chars[index] = " "


def python_blanks(text):
    starts = [0]
    starts.extend(match.end() for match in re.finditer("\n", text))
    fstring_middle = getattr(tokenize, "FSTRING_MIDDLE", None)
    fstring_start = getattr(tokenize, "FSTRING_START", None)
    fstring_end = getattr(tokenize, "FSTRING_END", None)
    opened = []
    for token in tokenize.generate_tokens(io.StringIO(text).readline):
        if token.type not in {tokenize.COMMENT, tokenize.STRING, fstring_start, fstring_end, fstring_middle}:
            continue
        begin = starts[token.start[0] - 1] + token.start[1]
        finish = starts[token.end[0] - 1] + token.end[1]
        if token.type == tokenize.STRING:
            yield begin + 1, finish - 1
        elif token.type == fstring_start:
            opened.append(begin)
        elif token.type == fstring_end and opened:
            yield opened.pop() + 1, finish - 1
        elif token.type != fstring_end:
            yield begin, finish


def mask_python(text):
    chars = list(text)
    try:
        for begin, finish in python_blanks(text):
            blanked(chars, begin, finish)
    except (tokenize.TokenError, SyntaxError) as exc:
        raise ValueError(f"cannot tokenize: {exc}") from exc
    return "".join(chars)


def quoted_end(text, index, multiline):
    quote = text[index]
    size = len(text)
    cursor = index + 1
    while cursor < size and text[cursor] != quote and (multiline or text[cursor] != "\n"):
        cursor += 2 if text[cursor] == "\\" else 1
    return min(cursor + 1, size) if cursor < size and text[cursor] == quote else min(cursor, size)


def template_end(text, index):
    size = len(text)
    while index < size:
        char = text[index]
        if char == "\\":
            index += 2
        elif char == "`":
            return index + 1
        elif text.startswith("${", index):
            index = expression_end(text, index + 2)
        else:
            index += 1
    return size


def expression_end(text, index):
    size = len(text)
    depth = 1
    while index < size:
        char = text[index]
        if char in "\"'":
            index = quoted_end(text, index, False)
        elif char == "`":
            index = template_end(text, index + 1)
        else:
            depth += (char == "{") - (char == "}")
            index += 1
            if depth == 0:
                return index
    return size


def rust_block_comment_end(text, index):
    depth = 0
    size = len(text)
    while index < size:
        if text.startswith("/*", index):
            depth += 1
            index += 2
        elif text.startswith("*/", index):
            depth -= 1
            index += 2
            if depth == 0:
                return index
        else:
            index += 1
    return size


def regex_span(text, index):
    size = len(text)
    end = index + 1
    in_class = False
    while end < size and text[end] != "\n" and (in_class or text[end] != "/"):
        if text[end] == "\\":
            end += 1
        elif text[end] in "[]":
            in_class = text[end] == "["
        end += 1
    return (end + 1, index + 1, end, ")") if end < size and text[end] == "/" else None


def literal_span(text, index, lang, previous, word):
    char = text[index]
    size = len(text)
    if text.startswith("//", index):
        end = text.find("\n", index)
        end = size if end < 0 else end
        return end, index, end, ""
    if text.startswith("/*", index):
        if lang == "rust":
            end = rust_block_comment_end(text, index)
        else:
            end = text.find("*/", index + 2)
            end = size if end < 0 else end + 2
        return end, index, end, ""
    if char == '"' or (char == "'" and lang == "js"):
        end = quoted_end(text, index, lang != "js")
        closed = end - 1 > index and text[end - 1] == char
        return end, index + 1, end - 1 if closed else end, char
    if char == "'":
        literal = CHAR_LITERAL.match(text, index)
        end = literal.end() if literal else index + 1
        return end, index + 1, end - 1 if literal else index + 1, "'"
    if char == "`" and lang == "js":
        end = template_end(text, index + 1)
        return end, index + 1, end - 1, char
    if char == "`" and lang == "go":
        end = text.find("`", index + 1)
        end = size if end < 0 else end + 1
        return end, index + 1, end - 1, char
    raw = RAW_STRING.match(text, index) if lang == "rust" and char in "rb" else None
    if raw:
        close = '"' + raw.group(1)
        found = text.find(close, raw.end())
        end = size if found < 0 else found + len(close)
        return end, raw.end(), max(raw.end(), end - len(close)), '"'
    if char == "/" and lang == "js" and (previous == "" or previous in REGEX_AFTER or word in REGEX_WORDS):
        return regex_span(text, index)
    return None


def mask_c(text, lang):
    size = len(text)
    chars = list(text)
    index = 0
    previous = ""
    word = ""
    while index < size:
        char = text[index]
        if char.isspace():
            index += 1
            continue
        span = literal_span(text, index, lang, previous, word)
        if span is not None:
            end, start, stop, last = span
            blanked(chars, start, stop)
            index = end
            if last:
                previous, word = last, ""
        elif char.isalnum() or char in "_$":
            end = index
            while end < size and (text[end].isalnum() or text[end] in "_$"):
                end += 1
            word = text[index:end]
            previous = word[-1]
            index = end
        else:
            index += 1
            previous, word = char, ""
    return "".join(chars)


def mask(text, lang):
    return mask_python(text) if lang == "python" else mask_c(text, lang)


def operand_before(masked, index):
    before = masked[:index].rstrip()
    if not before or not (before[-1].isalnum() or before[-1] in "_$)]}\"'`"):
        return False
    word = re.search(r"[A-Za-z_]\w*$", before)
    return word is None or word.group() not in KEYWORDS


def pattern_sites(pattern, masked, swap, operator, group=1):
    return [(m.start(group), m.end(group), swap[m.group(group)], operator) for m in pattern.finditer(masked)]


def arithmetic_sites(masked):
    sites = []
    for index, char in enumerate(masked):
        if char not in "+-" or index == 0:
            continue
        following = masked[index + 1:index + 2]
        if masked[index - 1] in "+-=" or following in {"+", "-", "=", ">"}:
            continue
        after = masked[index + 1:].lstrip()
        if not after or not (after[0].isalnum() or after[0] in "_$(\"'[`"):
            continue
        if EXPONENT.search(masked[:index]) or not operand_before(masked, index):
            continue
        sites.append((index, index + 1, "-" if char == "+" else "+", "arith-swap"))
    return sites


def guard_sites(masked, lang):
    line = masked.rstrip()
    if lang == "python":
        found = GUARD_PY.match(line)
        if found and "__name__" in found.group("c"):
            return []
    else:
        found = (GUARD_JS if lang == "js" else GUARD_BLOCK).search(line)
        if found and lang != "js" and (found.group("c").startswith("let ") or (lang == "go" and ";" in found.group("c"))):
            return []
    if not found:
        return []
    truth = ("True", "False") if lang == "python" else ("true", "false")
    condition = found.group("c").strip()
    return [(found.start("c"), found.end("c"), value, f"guard-{str(value).lower()}")
            for value in truth if condition != value]


def return_sites(masked, lang):
    found = (RETURN_PY if lang == "python" else RETURN_C).match(masked.rstrip())
    if not found:
        return []
    start, end = found.start("e"), found.end("e")
    expression = found.group("e")
    swap = BOOL_SWAP.get(expression)
    if swap is not None:
        return [(start, end, swap, "return-const")]
    number = re.fullmatch(r"-?\d+", expression)
    if number:
        return [(start, end, "1" if int(expression) == 0 else "0", "return-const")]
    quotes = "\"'" if lang in {"python", "js"} else '"'
    if len(expression) >= 3 and expression[0] in quotes and expression[0] == expression[-1] and expression[1:-1].strip() == "":
        return [(start, end, expression[0] * 2, "return-const")]
    return []


def find_sites(masked, lang):
    python = lang == "python"
    sites = pattern_sites(EQUALITY_PY if python else EQUALITY_C, masked, EQUALITY_SWAP, "eq-swap")
    sites += pattern_sites(RELATION_PY if python else RELATION_C, masked, RELATION_SWAP, "rel-swap")
    for found in (LOGIC_PY if python else LOGIC_C).finditer(masked):
        if python or operand_before(masked, found.start()):
            sites.append((found.start(), found.end(), LOGIC_SWAP[found.group(1)], "logic-swap"))
    sites += arithmetic_sites(masked)
    sites += pattern_sites(BOOL_PY if python else BOOL_C, masked, BOOL_SWAP, "bool-swap")
    sites += [(m.start(), m.end(), "", "drop-not") for m in (NOT_PY if python else NOT_C).finditer(masked)]
    sites += guard_sites(masked, lang)
    sites += return_sites(masked, lang)
    return sites


def cutoff_line(masked_lines, lang):
    pattern = {"python": r"if\s+__name__\s*==", "rust": r"#\[cfg\(test\)\]"}.get(lang)
    if pattern is None:
        return None
    for number, line in enumerate(masked_lines, 1):
        if re.match(pattern, line):
            return number
    return None


def file_mutants(path, lang, text, changed):
    original = text.split("\n")
    masked_lines = mask(text, lang).split("\n")
    cutoff = cutoff_line(masked_lines, lang)
    found = {}
    for number in sorted(changed):
        if number < 1 or number > len(original) or (cutoff is not None and number >= cutoff):
            continue
        line = original[number - 1]
        for start, end, replacement, operator in find_sites(masked_lines[number - 1], lang):
            mutated = line[:start] + replacement + line[end:]
            if mutated != line:
                found.setdefault((number, mutated), Mutant(path, lang, number, start, end, replacement, operator,
                                                           line.strip(), mutated.strip()))
    return list(found.values())


def mutated_bytes(text, mutant):
    lines = text.split("\n")
    line = lines[mutant.line - 1]
    lines[mutant.line - 1] = line[:mutant.start] + mutant.replacement + line[mutant.end:]
    return "\n".join(lines).encode("utf-8")


def is_test(path):
    parents = path.split("/")[:-1]
    return (f2p_gate.is_test(path) or any(part in TEST_PARENTS for part in parents)
            or SPEC_JS.search(path.rsplit("/", 1)[-1]) is not None)


def classify(path):
    if f2p_gate.scratch(path):
        return "ignored"
    if is_test(path):
        return "test"
    name = PurePosixPath(path).name.lower()
    suffix = PurePosixPath(path).suffix.lower()
    if name.endswith(".d.ts") or suffix in DOCS_SUFFIXES or name in DOCS_NAMES:
        return "docs"
    return "source" if suffix in LANGUAGES else "unsupported"


def hunk_lines(diff):
    lines = set()
    for match in re.finditer(r"(?m)^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@", diff):
        count = 1 if match.group(2) is None else int(match.group(2))
        lines.update(range(int(match.group(1)), int(match.group(1)) + count))
    return lines


def changed_paths(root, base):
    tracked = f2p_gate.git_paths(f2p_gate.git(root, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", base, "--"))
    untracked = f2p_gate.git_paths(f2p_gate.git(root, "ls-files", "--others", "--exclude-standard", "-z"))
    return sorted(tracked | untracked), untracked


def read_source(root, path):
    file = f2p_gate.path_at(root, path)
    if not file.is_file():
        return None
    return file.read_bytes().decode("utf-8")


def changed_line_numbers(root, base, path, text, untracked):
    if path in untracked:
        return set(range(1, text.count("\n") + 2))
    diff = f2p_gate.git(root, "diff", "--no-ext-diff", "--no-renames", "--no-color", "-U0", base, "--", path)
    return hunk_lines(diff.decode("utf-8", errors="replace"))


def plan_mutants(root, base, result):
    notes = result["notes"]
    paths, untracked = changed_paths(root, base)
    sources, mutants, others = {}, [], []
    for path in paths:
        kind = classify(path)
        if kind == "source":
            try:
                text = read_source(root, path)
            except UnicodeDecodeError:
                notes.append(f"unmutable-file: {path} is not UTF-8")
                others.append(path)
                continue
            if text is None:
                continue
            sources[path] = text
            lang = LANGUAGES[PurePosixPath(path).suffix.lower()]
            try:
                found = file_mutants(path, lang, text, changed_line_numbers(root, base, path, text, untracked))
            except ValueError as exc:
                notes.append(f"unmutable-file: {path}: {exc}")
                others.append(path)
                continue
            if not found:
                notes.append(f"no-mutable-lines: {path}")
                others.append(path)
            mutants.extend(found)
        elif kind == "unsupported":
            notes.append(f"unsupported-language: {path}")
            others.append(path)
    return sources, mutants, others


def spread(mutants, seed):
    ordered = sorted(mutants, key=lambda m: (m.file, m.line, m.start, m.operator, m.replacement))
    random.Random(seed).shuffle(ordered)
    seen, first, rest = set(), [], []
    for mutant in ordered:
        key = (mutant.file, mutant.line)
        (rest if key in seen else first).append(mutant)
        seen.add(key)
    return first + rest


def detect_command(root, lang):
    interpreter = [sys.executable, "-B", "-m"]
    if lang == "python":
        if any((root / name).is_file() for name in ("pytest.ini", ".pytest.ini")) or importlib.util.find_spec("pytest"):
            return "pytest", [*interpreter, "pytest", "-x", "-q", "-p", "no:cacheprovider"]
        return "unittest", [*interpreter, "unittest", "discover", "-f"]
    if lang == "js":
        manifest = root / "package.json"
        script = json.loads(manifest.read_text(encoding="utf-8")).get("scripts", {}).get("test") if manifest.is_file() else None
        if isinstance(script, str) and "no test specified" not in script:
            return "npm", ["npm", "test"]
        return "node", ["node", "--test", "--test-reporter=tap"]
    if lang == "go" and (root / "go.mod").is_file():
        return "go", ["go", "test", "./..."]
    if lang == "rust" and (root / "Cargo.toml").is_file():
        return "cargo", ["cargo", "test", "--color", "never"]
    return None


def ran_nothing(runner, output):
    if runner in ZERO_TESTS:
        return ZERO_TESTS[runner].search(output) is not None
    if runner == "go":
        return re.search(r"(?m)^ok\s", output) is None
    if runner == "cargo":
        return re.search(r"(?m)^running [1-9]\d* tests?", output) is None
    return False


def detach_link(path):
    if os.path.lexists(path):
        try:
            os.rmdir(path)
        except OSError:
            os.unlink(path)
    if os.path.lexists(path):
        raise OSError(f"could not detach linked directory: {path}")


def unlock(function, path, _error):
    os.chmod(path, stat.S_IWRITE)
    function(path)


def remove_tree(path, links=()):
    for link in links:
        detach_link(path / link)
    for attempt in range(5):
        if not path.exists():
            return
        try:
            if sys.version_info >= (3, 12):
                shutil.rmtree(path, onexc=unlock)
            else:
                shutil.rmtree(path, onerror=unlock)
        except OSError:
            time.sleep(0.2 * (attempt + 1))
    if path.exists():
        raise OSError(f"could not remove {path}")


def link_directory(source, destination):
    if os.name == "nt":
        import _winapi
        _winapi.CreateJunction(str(source), str(destination))
    else:
        os.symlink(source, destination, target_is_directory=True)


def tree_names(root):
    listed = f2p_gate.git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
    return sorted(name for name in f2p_gate.git_paths(listed)
                  if not f2p_gate.scratch(name) and os.path.lexists(root.joinpath(*name.split("/"))))


def linked_directories(root, names):
    modules = root / "node_modules"
    tracked = any(name.startswith("node_modules/") for name in names)
    return ["node_modules"] if modules.is_dir() and not modules.is_symlink() and not tracked else []


@contextmanager
def workspace(root, names, links, parent):
    destination = parent / "copy"
    destination.mkdir()
    try:
        for name in names:
            source = root.joinpath(*name.split("/"))
            target = destination.joinpath(*name.split("/"))
            target.parent.mkdir(parents=True, exist_ok=True)
            if source.is_dir() and not source.is_symlink():
                shutil.copytree(source, target, symlinks=True)
            else:
                shutil.copy2(source, target, follow_symlinks=False)
        for link in links:
            link_directory(root / link, destination / link)
        yield destination
    finally:
        remove_tree(destination, links)


def run_command(argv, directory, run_dir, timeout):
    found = (directory / argv[0]).is_file() if os.path.dirname(argv[0]) else shutil.which(argv[0]) is not None
    if not found:
        raise ValueError(f"test-command-error: cannot run {argv[0]!r}: not found")
    scratch = run_dir / "tmp"
    scratch.mkdir(exist_ok=True)
    try:
        return f2p_gate.run_test(argv, directory, scratch, timeout, run_dir / "cargo-target")
    except OSError as exc:
        raise ValueError(f"test-command-error: cannot run {argv[0]!r}: {exc}") from exc


def precheck(directory, mutant, data):
    if mutant.lang == "python":
        try:
            compile(data, mutant.file, "exec", dont_inherit=True)
        except (SyntaxError, ValueError) as exc:
            return f"does not parse: {exc}"
        return None
    if mutant.file.endswith((".js", ".mjs", ".cjs")):
        proc = subprocess.run(["node", "--check", mutant.file], cwd=directory, capture_output=True, text=True,
                              encoding="utf-8", errors="replace", timeout=60)
        if proc.returncode:
            return "does not parse: " + ((proc.stderr.strip().splitlines() or [""])[-1])
    return None


def judge(mutant, code, output):
    if code is None:
        return "timeout", output
    if code == 0:
        return "survived", None
    pattern = COMPILE_FAILURE.get(mutant.lang)
    if pattern is not None and pattern.search(output):
        return "invalid", "does not compile"
    return "killed", None


def evaluate(root, names, links, commands, run_dir, mutant, text, timeout):
    data = mutated_bytes(text, mutant)
    with workspace(root, names, links, run_dir) as directory:
        f2p_gate.path_at(directory, mutant.file).write_bytes(data)
        reason = precheck(directory, mutant, data)
        if reason:
            return "invalid", reason
        _, argv = commands[mutant.lang]
        code, output = run_command(argv, directory, run_dir, timeout)
        return judge(mutant, code, output)


def check_baseline(root, names, links, commands, run_dir, timeout, result):
    seen = set()
    with workspace(root, names, links, run_dir) as directory:
        for lang, (runner, argv) in sorted(commands.items()):
            if tuple(argv) in seen:
                continue
            seen.add(tuple(argv))
            code, output = run_command(argv, directory, run_dir, timeout)
            if code is None:
                result["violations"].append(f"baseline-timeout: {lang} tests exceeded {timeout:g}s on the unmutated tree")
            elif code != 0:
                result["violations"].append(f"baseline-red: {lang} tests fail on the unmutated tree (exit {code})")
            elif ran_nothing(runner, output):
                result["violations"].append(f"baseline-red: {lang} test command executed no tests")
            else:
                continue
            result["baseline"] = {"command": argv, "exit_code": code, "output": output[-OUTPUT_TAIL:]}
            return False
    return True


def record(mutant, number, status, detail):
    entry = {"id": f"m{number}", "file": mutant.file, "line": mutant.line, "operator": mutant.operator,
             "original": mutant.original, "mutated": mutant.mutated, "status": status}
    if detail:
        entry["detail"] = detail[-OUTPUT_TAIL:]
    return entry


def summarize(result, opts):
    entries = result["mutants"]
    killed = [e for e in entries if e["status"] == "killed"]
    survived_all = [e for e in entries if e["status"] == "survived"]
    boundary = [e for e in survived_all if e["operator"] in BOUNDARY_OPERATORS]
    survived = [e for e in survived_all if e["operator"] not in BOUNDARY_OPERATORS]
    timeouts = [e for e in entries if e["status"] == "timeout"]
    result["killed"] = len(killed)
    result["survived"] = survived
    result["survived_boundary"] = boundary
    result["timeouts"] = timeouts
    result["invalid"] = sum(e["status"] == "invalid" for e in entries)
    evaluated = len(killed) + len(survived_all) + len(timeouts)
    if not evaluated:
        result["violations"].append("no-valid-mutants: every candidate mutant was invalid")
        return
    result["score"] = len(killed) / evaluated
    where = "{file}:{line}: {original} => {mutated} ({operator})"
    result["violations"].extend("timeout: " + where.format(**e) for e in timeouts)
    if result["score"] < opts.min_score:
        result["violations"].extend("survived-mutant: " + where.format(**e) for e in survived)
        result["violations"].extend("survived-boundary: " + where.format(**e) for e in boundary)
    elif survived_all:
        result["notes"].append(f"survivors-tolerated: score {result['score']:.2f} >= --min-score {opts.min_score:g}"
                               f" ({len(survived)} survived, {len(boundary)} survived_boundary)")


def run_mutants(root, base, opts, result):
    sources, mutants, others = plan_mutants(root, base, result)
    if not mutants:
        result["notes"].append("no-mutable-lines")
        if others:
            result["violations"].append("no-mutable-lines: changed files have no mutable lines: " + ", ".join(others))
        return
    override = f2p_gate.command_words(opts.test_cmd) if opts.test_cmd is not None else None
    commands = {}
    for lang in sorted({m.lang for m in mutants}):
        detected = ("custom", override) if override is not None else detect_command(root, lang)
        if detected is None:
            result["violations"].append(f"test-command-error: no test command detected for {lang}; pass --test-cmd")
            return
        commands[lang] = detected
    tmp = f2p_gate.path_at(root, ".scratch/tmp")
    tmp.mkdir(parents=True, exist_ok=True)
    names = tree_names(root)
    links = linked_directories(root, names)
    run_dir = Path(tempfile.mkdtemp(prefix="mutate-", dir=tmp))
    try:
        if not check_baseline(root, names, links, commands, run_dir, opts.timeout, result):
            return
        valid, invalid, cap = 0, 0, opts.max_mutants * INVALID_CAP_FACTOR
        for mutant in spread(mutants, opts.seed):
            if valid >= opts.max_mutants or invalid >= cap:
                break
            status, detail = evaluate(root, names, links, commands, run_dir, mutant, sources[mutant.file], opts.timeout)
            result["mutants"].append(record(mutant, len(result["mutants"]) + 1, status, detail))
            if status == "invalid":
                invalid += 1
            else:
                valid += 1
        if invalid >= cap:
            result["notes"].append(f"invalid-cap: stopped after {invalid} invalid mutants")
        summarize(result, opts)
    finally:
        try:
            remove_tree(run_dir)
        except OSError as exc:
            result["violations"].append(f"cleanup-failed: {exc}")


def verify(root, opts, result):
    base = f2p_gate.git(root, "rev-parse", "--verify", "--end-of-options", opts.base + "^{commit}").decode("ascii").strip()
    result["base"] = base
    if f2p_gate.git(root, "ls-files", "--unmerged", "-z"):
        raise ValueError("unmerged index")
    run_mutants(root, base, opts, result)


def positive_int(value):
    number = int(value)
    if number < 1:
        raise argparse.ArgumentTypeError("must be at least 1")
    return number


def unit_interval(value):
    number = float(value)
    if not 0 <= number <= 1:
        raise argparse.ArgumentTypeError("must be between 0 and 1")
    return number


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    run = commands.add_parser("run")
    run.add_argument("--root", type=Path, required=True)
    run.add_argument("--base", required=True)
    run.add_argument("--test-cmd", help="test command argv (no shell); run in a throwaway copy of the repo")
    run.add_argument("--max-mutants", type=positive_int, default=8)
    run.add_argument("--timeout", type=float, default=60, help="per test run, in seconds")
    run.add_argument("--seed", type=int, default=0)
    run.add_argument("--min-score", type=unit_interval, default=DEFAULT_MIN_SCORE,
                     help="minimum killed/evaluated ratio (default %(default)g); boundary rel-swaps (< <-> <=, > <-> >=)"
                          " are frequently equivalent mutants, so the default tolerates some; the coordinator may raise it per task")
    run.add_argument("--json", action="store_true")
    opts = parser.parse_args()
    for stream in (sys.stdout, sys.stderr):
        stream.reconfigure(encoding="utf-8", errors="replace")
    result = {"ok": False, "score": None, "killed": 0, "survived": [], "survived_boundary": [], "invalid": 0,
              "timeouts": [], "mutants": [], "violations": [], "notes": []}
    try:
        if not math.isfinite(opts.timeout) or opts.timeout <= 0:
            raise ValueError("test timeout must be positive and finite")
        root = opts.root.resolve(strict=True)
        top = Path(os.fsdecode(f2p_gate.git(root, "rev-parse", "--show-toplevel")).rstrip("\r\n")).resolve()
        if root != top:
            raise ValueError("--root must be the Git worktree root")
        verify(root, opts, result)
    except (OSError, ValueError, subprocess.TimeoutExpired) as exc:
        message = str(exc)
        result["violations"].append(message if message.startswith("test-command-error") else f"mutation-error: {message}")
    result["ok"] = not result["violations"]
    if opts.json:
        print(json.dumps(result))
    else:
        for entry in result["mutants"]:
            print(f"{entry['status']:8} {entry['file']}:{entry['line']}: {entry['original']} => {entry['mutated']}")
        for violation in result["violations"]:
            print(violation, file=sys.stderr)
        if result["ok"]:
            score = "n/a" if result["score"] is None else f"{result['score']:.2f}"
            print(f"mutation: ok (score {score}, killed {result['killed']}, invalid {result['invalid']})")
    return 0 if result["ok"] else 1


if __name__ == "__main__":
    sys.exit(main())
