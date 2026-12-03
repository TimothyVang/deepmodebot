#!/usr/bin/env python3
"""Qualify changed tests against BASE and check that frozen tests survive repair."""
import argparse
from collections import Counter
from contextlib import contextmanager
from hashlib import sha256
import importlib.util
import json
import math
import os
from pathlib import Path, PurePosixPath
import re
import shlex
import shutil
import signal
import stat
import subprocess
import sys
import tempfile


TEST_JS = re.compile(r"\.test\.(?:js|jsx|ts|tsx|mjs|cjs)$")
WORKER = re.compile(r"[A-Za-z0-9_][A-Za-z0-9._-]*")
DIGEST = re.compile(r"[0-9a-f]{64}")
SYNTAX_BROKEN = re.compile(
    r"(?im)^\s*(?:#\s+)?(?:E\s+)?(?:(?:\w+\.)?(?:SyntaxError|IndentationError|TabError):|"
    r"ERROR at (?:setup|teardown)\b)"
)
NOT_EXECUTED = re.compile(r"(?im)^\s*(?:ERROR collecting\b|(?:FAIL|#)\s+.*\[(?:build|setup) failed\])")
MISSING_EXPORT = re.compile(r"(?m)^#? ?SyntaxError: The requested module .* does not provide an export named\b.*$")
NODE_ASSERTION = re.compile(r"(?m)^\s*code: ['\"]ERR_ASSERTION['\"]\s*$")
NODE_CASE_MISSING = re.compile(
    r"(?m)^\s*error:\s*(?:\|-\s*\n\s*)?['\"]?(?:Error:\s*)?"
    r"(?:Cannot find module\b|[^\n]*\bis not a (?:function|constructor)\b|ReferenceError:\s*\S+ is not defined\b)"
)
PY_EXCEPTION = re.compile(r"(?m)^(?:E\s+)?([A-Za-z_][\w.]*(?:Error|Exception)): (.*)$")
GO_ERROR = re.compile(r"(?m)^.*?\.go:\d+:\d+: (.*)$")
GO_MISSING = re.compile(r"undefined: \S+|\S+ undefined \(type .+ has no field or method \w+\)")
RUST_MISSING = {"E0425", "E0432", "E0433", "E0599"}


def git(root, *args, timeout=15):
    proc = subprocess.run(["git", "-C", str(root), *args], capture_output=True, timeout=timeout)
    if proc.returncode:
        raise ValueError(f"git {args[0]}: {os.fsdecode(proc.stderr).strip()}")
    return proc.stdout


def git_paths(data):
    return {os.fsdecode(path) for path in data.split(b"\0") if path}


def path_at(root, relative):
    parts = relative.split("/")
    if any(part in {"", ".", ".."} or "\\" in part or ":" in part for part in parts):
        raise ValueError(f"invalid repo-relative path: {relative!r}")
    path = root
    for part in parts:
        path /= part
        if getattr(os.path, "isreserved", lambda p: p.is_reserved())(path):
            raise ValueError(f"reserved path: {relative!r}")
        try:
            info = path.lstat()
        except FileNotFoundError:
            continue
        if stat.S_ISLNK(info.st_mode) or getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT:
            raise ValueError(f"linked path is not allowed: {relative!r}")
        if not (stat.S_ISREG(info.st_mode) or stat.S_ISDIR(info.st_mode)):
            raise ValueError(f"not a regular path: {relative!r}")
    return path


def scratch(path):
    return os.path.normcase(path.split("/", 1)[0]) == ".scratch"


def is_test(path):
    *parents, name = path.split("/")
    return (not scratch(path) and (any(p in {"tests", "__tests__"} for p in parents)
            or name.startswith("test_") and name.endswith(".py")
            or name.endswith(("_test.py", "_test.go")) or TEST_JS.search(name) is not None))


def read_test(root, path):
    file = path_at(root, path)
    if not file.is_file():
        raise ValueError(f"not a regular test file: {path}")
    return file.read_bytes()


def frozen_path(root, worker):
    if not WORKER.fullmatch(worker):
        raise ValueError("invalid worker ID")
    return path_at(root, f".scratch/f2p/{worker}.json")


def freeze(root, worker):
    receipt = frozen_path(root, worker)
    paths = git_paths(git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard"))
    tests = {}
    for path in sorted(filter(is_test, paths)):
        if path_at(root, path).exists():
            tests[path] = sha256(read_test(root, path)).hexdigest()
    receipt.parent.mkdir(parents=True, exist_ok=True)
    with receipt.open("x", encoding="utf-8") as handle:
        json.dump(tests, handle, indent=2)
        handle.write("\n")
    return {"ok": True, "violations": [], "path": str(receipt), "frozen_tests": list(tests)}


def load_frozen(root, worker):
    if worker is None:
        return {}
    try:
        data = json.loads(frozen_path(root, worker).read_text(encoding="utf-8"))
    except FileNotFoundError as exc:
        raise ValueError(f"missing freeze receipt for {worker}") from exc
    if not isinstance(data, dict) or any(not is_test(k) or not isinstance(v, str) or not DIGEST.fullmatch(v)
                                         for k, v in data.items()):
        raise ValueError(f"invalid freeze receipt for {worker}")
    return data


def edited_tests(root, digests, rule):
    violations = []
    for path, digest in digests.items():
        try:
            unchanged = sha256(read_test(root, path)).hexdigest() == digest
        except (OSError, ValueError):
            unchanged = False
        if not unchanged:
            violations.append(f"{rule}: {path}")
    return violations


def _force_writable_retry(func, target, _exc):
    os.chmod(target, stat.S_IWRITE | stat.S_IREAD)
    func(target)


def remove_tree(path):
    target = Path(path)
    if not target.exists() and not target.is_symlink():
        return
    if sys.version_info >= (3, 12):
        shutil.rmtree(target, onexc=_force_writable_retry)
    else:
        shutil.rmtree(target, onerror=_force_writable_retry)


@contextmanager
def temp_workspace(parent, prefix="f2p-"):
    directory = Path(tempfile.mkdtemp(prefix=prefix, dir=parent))
    try:
        yield directory
    finally:
        remove_tree(directory)


@contextmanager
def base_worktree(root, base, workspace):
    checkout = workspace / "base"
    hooks = workspace / "no-hooks"
    hooks.mkdir()
    added = False
    try:
        git(root, "-c", f"core.hooksPath={hooks.as_posix()}", "worktree", "add", "--detach", str(checkout), base,
            timeout=60)
        added = True
        yield checkout
    finally:
        if added or checkout.exists():
            git(root, "worktree", "remove", "--force", str(checkout), timeout=30)


def runner_for(root, path):
    test = PurePosixPath(path)
    if test.suffix == ".py" and test.name not in {"__init__.py", "conftest.py"}:
        if (any((root / p).is_file() for p in ("pytest.ini", ".pytest.ini"))
                or importlib.util.find_spec("pytest") is not None):
            return "pytest"
        return "unittest"
    if test.suffix in {".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs"}:
        return "node"
    if test.name.endswith("_test.go"):
        return "go"
    if rust_target(root, path):
        return "cargo"
    return None


def rust_target(root, path):
    test = PurePosixPath(path)
    entry = test.name == "main.rs" and test.parent.parent.name == "tests"
    tests_dir = test.parent.parent if entry else test.parent
    manifest = tests_dir.parent / "Cargo.toml"
    if test.suffix == ".rs" and tests_dir.name == "tests" and (root / manifest).is_file():
        return (test.parent.name if entry else test.stem), manifest.as_posix()
    return None


def command_words(command):
    lexer = shlex.shlex(command, posix=True)
    lexer.whitespace_split = True
    lexer.commenters = ""
    if os.name == "nt":
        lexer.escape = ""
    words = list(lexer)
    if not words:
        raise ValueError("empty test command")
    return words


def command_for(root, path, data, override):
    file = "./" + path
    python = [sys.executable, "-B", "-m"]
    defaults = {"pytest": [*python, "pytest"], "unittest": [*python, "unittest"],
                "node": ["node", "--test"], "go": ["go", "test"], "cargo": ["cargo", "test"]}
    runner = runner_for(root, path)
    if override is None:
        if runner is None:
            return None
        argv = defaults[runner]
    else:
        argv = override.copy()
        exe = Path(argv[0]).stem.lower()
        if exe in {"uv", "poetry"} and argv[1:2] == ["run"] and len(argv) > 2:
            exe = Path(argv[2]).stem.lower()
        if re.fullmatch(r"(?:python(?:\d+(?:\.\d+)?)?|py)", exe) and "-m" in argv:
            module = argv.index("-m") + 1
            exe = argv[module] if module < len(argv) else ""
        selectors = sum(arg == "{files}" for arg in argv)
        if selectors:
            if selectors != 1:
                raise ValueError("use {files} once as a separate argument")
            argv[argv.index("{files}")] = file
        if runner is None:
            return None
        if exe not in defaults:
            if selectors:
                return "auto", argv, set()
            raise ValueError("a test wrapper must take {files} as a separate argument")
        runner = exe
    expected = set()
    if runner == "pytest":
        split = argv.index("--") if "--" in argv else len(argv)
        argv[split:split] = ["-vv", "--color=no", "-o", "console_output_style=classic"]
        if file not in argv:
            argv.append(file)
    elif runner == "unittest":
        if file not in argv:
            if "discover" in argv:
                discovery = argv.index("discover")
                options = argparse.ArgumentParser(add_help=False, exit_on_error=False)
                options.add_argument("-s", "--start-directory")
                options.add_argument("-p", "--pattern")
                _, argv[discovery + 1:] = options.parse_known_args(argv[discovery + 1:])
            else:
                argv.append("discover")
            file_path = PurePosixPath(path)
            argv += ["-s", "./" + file_path.parent.as_posix(), "--pattern=" + file_path.name]
        argv.append("-v")
    elif runner == "node":
        if "--test" not in argv:
            raise ValueError("node command must use --test")
        argv.insert(argv.index("--test") + 1, "--test-reporter=tap")
        if file not in argv:
            argv.append(file)
    elif runner == "go":
        if not path.endswith("_test.go") or file in argv:
            raise ValueError("Go tests must run as a package, not as a file argument")
        expected = set(re.findall(r"(?m)^\s*func\s+((?:Test|Example|Fuzz)\w*)\s*\(", data.decode("utf-8")))
        if not expected:
            raise ValueError("no Go test functions found in " + path)
        package = PurePosixPath(path).parent.as_posix()
        argv = [arg for arg in argv if arg != "./..."]
        argv += ["-json", "-count=1", "-run", "^(" + "|".join(map(re.escape, sorted(expected))) + ")$",
                 "." if package == "." else "./" + package]
    elif runner == "cargo":
        target = rust_target(root, path)
        if target is None or file in argv:
            raise ValueError("Cargo tests must run as an integration target, not as a file argument")
        name, manifest = target
        split = argv.index("--") if "--" in argv else len(argv)
        argv[split:split] = ["--manifest-path", manifest, "--test", name, "--color", "never"]
    return runner, argv, expected


def run_test(argv, root, workspace, timeout, target):
    env = dict(os.environ, TMPDIR=str(workspace), TMP=str(workspace), TEMP=str(workspace),
               PYTHONDONTWRITEBYTECODE="1", PYTHONIOENCODING="utf-8", NO_COLOR="1",
               CARGO_TARGET_DIR=str(target))
    cmd = argv
    if os.name == "nt":
        sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "loop"))
        try:
            from windows_job import wrap_command
        finally:
            sys.path.pop(0)
        executable = shutil.which(argv[0])
        cmd = wrap_command([executable or argv[0], *argv[1:]])
    with subprocess.Popen(cmd, cwd=root, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, text=True, encoding="utf-8", errors="replace",
                          start_new_session=os.name != "nt",
                          creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0)) as proc:
        try:
            output = proc.communicate(timeout=timeout)[0]
        except BaseException as exc:
            if os.name == "nt":
                proc.kill()
            else:
                try:
                    os.killpg(proc.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
            if not isinstance(exc, subprocess.TimeoutExpired):
                raise
            return None, "test command timed out"
        return proc.returncode, output


def summary_counts(output, pattern):
    matches = re.findall(pattern, output, re.M)
    if len(matches) != 1:
        return None
    return tuple(map(int, matches[0] if isinstance(matches[0], tuple) else (matches[0],)))


def node_assertion_count(output):
    return len(NODE_ASSERTION.findall(output))


def node_case_missing_count(output):
    return len(NODE_CASE_MISSING.findall(output))

def executed(runner, output, file, expected):
    if runner == "auto":
        candidates = [cases for r in ("pytest", "unittest", "node", "cargo")
                      if (cases := executed(r, output, file, expected))]
        return candidates[0] if len(candidates) == 1 else None
    if runner == "pytest":
        summary = re.findall(r"^=+\s*(.*?)\s+in\s+[\d.]+s\s*=+\s*$", output, re.M)
        if len(summary) != 1 or re.search(r"\b(?:errors?|skipped|deselected|xfailed|xpassed)\b", summary[0]):
            return None
        counts = {status: int(count) for count, status in re.findall(r"(\d+) (passed|failed)\b", summary[0])}
        rows = re.findall(r"^(\S.*?)::(.+?)\s+(PASSED|FAILED)(?:\s+\[\s*\d+%\])?\s*$", output, re.M)
        if any(name.replace("\\", "/").removeprefix("./") != file for name, _, _ in rows):
            return None
        cases = [(name, outcome == "FAILED") for _, name, outcome in rows]
        if (sum(failed for _, failed in cases), sum(not failed for _, failed in cases)) != (
                counts.get("failed", 0), counts.get("passed", 0)):
            return None
        return cases
    if runner == "unittest":
        total = summary_counts(output, r"^Ran (\d+) tests? in [\d.]+s\s*$")
        if not re.search(r"^(?:OK|FAILED \(failures=\d+\))\s*$", output, re.M):
            return None
        rows = re.findall(r"^(\S+ \(.+?\))(?:\n[^\n]+)? \.\.\. (ok|FAIL)\s*$", output, re.M)
        module = PurePosixPath(file).stem
        if total != (len(rows),) or any(not re.search(rf"\((?:[^ )]+\.)?{re.escape(module)}\.", name)
                                        for name, _ in rows):
            return None
        return [(name, outcome == "FAIL") for name, outcome in rows]
    if runner == "node":
        total = summary_counts(output, r"^# tests (\d+)\s*$")
        passed = summary_counts(output, r"^# pass (\d+)\s*$")
        failed = summary_counts(output, r"^# fail (\d+)\s*$")
        rows = re.findall(r"^([ \t]*)(ok|not ok) \d+ - (.+?)\s*$", output, re.M)
        if (total != (len(rows),) or passed != (sum(ok == "ok" for _, ok, _ in rows),)
                or failed != (sum(ok == "not ok" for _, ok, _ in rows),)
                or any(summary_counts(output, rf"^# {state} (\d+)\s*$") != (0,)
                       for state in ("cancelled", "skipped", "todo"))
                or failed != (node_assertion_count(output) + node_case_missing_count(output),)
                or any(name.replace("\\", "/").endswith(file) for _, _, name in rows)):
            return None
        return [(space + name, ok == "not ok") for space, ok, name in rows]
    if runner == "cargo":
        counts = summary_counts(output, r"^test result: (?:ok|FAILED)\. (\d+) passed; (\d+) failed; "
                                        r"0 ignored; \d+ measured; 0 filtered out;.*$")
        rows = re.findall(r"^test (.+) \.\.\. (ok|FAILED)\s*$", output, re.M)
        if counts != (sum(ok == "ok" for _, ok in rows), sum(ok == "FAILED" for _, ok in rows)):
            return None
        return [(name, ok == "FAILED") for name, ok in rows]
    events = [json.loads(line) for line in output.splitlines() if line.startswith("{")]
    if any(not isinstance(event, dict) or event.get("Action") in {"build-fail", "skip"} or event.get("FailedBuild")
           for event in events):
        return None
    packages = {event.get("Package") for event in events if event.get("Test")}
    cases = [(event["Test"], event["Action"] == "fail") for event in events
             if event.get("Test") and event.get("Action") in {"pass", "fail"}]
    if len(packages) != 1 or {name for name, _ in cases if "/" not in name} != expected:
        return None
    return cases


def python_missing(output):
    found = False
    for name, message in PY_EXCEPTION.findall(output):
        kind = name.rsplit(".", 1)[-1]
        if kind == "AssertionError" or message.startswith("Failed to import test module"):
            continue
        if (kind == "AttributeError" or (kind == "ImportError" and message.startswith("cannot import name"))
                or (kind == "ModuleNotFoundError" and message.startswith("No module named"))):
            found = True
        else:
            return False
    return found


def pytest_missing(code, output):
    return (code == 2 and python_missing(output)
            and re.search(r"(?m)^!+ Interrupted: \d+ errors? during collection !+$", output) is not None
            and re.search(r"(?m)^_+ ERROR collecting \S+ _+$", output) is not None
            and re.search(r"(?m)^\S+::\S.* (?:PASSED|FAILED)\b", output) is None)


def unittest_missing(code, output):
    total = summary_counts(output, r"^Ran (\d+) tests? in [\d.]+s\s*$")
    rows = re.findall(r"^(\S+ \(.+?\))(?:\n[^\n]+)? \.\.\. (\S.*?)\s*$", output, re.M)
    return (code == 1 and python_missing(output) and total == (len(rows),)
            and re.search(r"^FAILED \((?:failures=\d+)?(?:, )?(?:errors=\d+)?\)\s*$", output, re.M) is not None
            and all(outcome in {"FAIL", "ERROR"} for _, outcome in rows))


def node_missing(code, output):
    counts = {state: summary_counts(output, rf"^# {state} (\d+)\s*$")
              for state in ("tests", "pass", "fail", "cancelled", "skipped", "todo")}
    rows = re.findall(r"^[ \t]*(ok|not ok) \d+ - ", output, re.M)
    stripped = MISSING_EXPORT.sub("", output)
    errors = re.findall(r"(?m)^# (?:\w+\.)*\w*(?:Error|Exception)\b.*$", stripped)
    codes = set(re.findall(r"(?m)^\s*code: ['\"](\w+)['\"]\s*$", output))
    return (code == 1 and None not in counts.values() and counts["tests"] == counts["fail"] == (len(rows),)
            and all(counts[state] == (0,) for state in ("pass", "cancelled", "skipped", "todo"))
            and "ok" not in rows and codes <= {"ERR_TEST_FAILURE", "ERR_ASSERTION", "ERR_MODULE_NOT_FOUND"}
            and all("[ERR_MODULE_NOT_FOUND]" in line for line in errors)
            and (MISSING_EXPORT.search(output) is not None or "ERR_MODULE_NOT_FOUND" in codes or bool(errors)))


def go_missing(code, output):
    errors = GO_ERROR.findall(output)
    other = [line for line in output.splitlines()
             if line.strip() and not line.startswith(("#", "{", "FAIL\t")) and GO_ERROR.fullmatch(line) is None
             and line.strip() != "too many errors"]
    return (code == 1 and bool(errors) and not other and "[build failed]" in output
            and all(GO_MISSING.fullmatch(message) for message in errors))


def cargo_missing(code, output):
    codes = re.findall(r"(?m)^error\[(E\d+)\]", output)
    plain = re.findall(r"(?m)^error(?!\[)", output)
    allowed = re.findall(r"(?m)^error: (?:could not compile\b|aborting due to\b)", output)
    return (code == 101 and bool(codes) and set(codes) <= RUST_MISSING and len(plain) == len(allowed)
            and re.search(r"(?m)^test result:", output) is None)


def missing_symbol_failure(runner, code, output):
    if runner == "auto":
        return sum(missing_symbol_failure(r, code, output) for r in ("pytest", "unittest", "node", "cargo")) == 1
    return {"pytest": pytest_missing, "unittest": unittest_missing, "node": node_missing, "go": go_missing,
            "cargo": cargo_missing}[runner](code, output)


def run_phase(root, workspace, commands, timeout, red, result, target):
    result["exit_code"] = 0
    result["runs"] = []
    case_ids = {}
    for path, (runner, argv, expected) in commands.items():
        code, output = run_test(argv, root, workspace, timeout, target)
        result["exit_code"] = code
        evidence = {"file": path, "exit_code": code, "output": output[-5000:]}
        result["runs"].append(evidence)
        intact = code is not None and SYNTAX_BROKEN.search(MISSING_EXPORT.sub("", output)) is None
        cases = executed(runner, output, path, expected) if intact and not NOT_EXECUTED.search(output) else None
        if cases:
            evidence["executed"] = len(cases)
            evidence["failed"] = sum(failed for _, failed in cases)
        allowed = {0} if not red else {101} if runner == "cargo" else {1, 101} if runner == "auto" else {1}
        if cases and code in allowed and all(failed == red for _, failed in cases):
            case_ids[path] = Counter(name for name, _ in cases)
            if red:
                is_missing = python_missing(output) or (runner in {"node", "auto"} and node_case_missing_count(output) > 0)
                evidence["cause"] = "missing-symbol" if is_missing else "assertion"
        elif red and intact and not cases and missing_symbol_failure(runner, code, output):
            case_ids[path] = None
            evidence["cause"] = "missing-symbol"
        else:
            return None, path
    if red:
        result["cause"] = ("missing-symbol" if any(run["cause"] == "missing-symbol" for run in result["runs"])
                           else "assertion")
    return case_ids, None


def verify(root, opts, result):
    violations = result["violations"]
    frozen = load_frozen(root, opts.worker)
    violations.extend(edited_tests(root, frozen, "frozen-test-edited"))
    if violations:
        return
    base = git(root, "rev-parse", "--verify", "--end-of-options", opts.base + "^{commit}").decode("ascii").strip()
    if git(root, "ls-files", "--unmerged", "-z"):
        raise ValueError("unmerged index")
    diff = ("diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", base, "--")
    changed = git_paths(git(root, *diff)) | git_paths(git(root, "ls-files", "--others", "--exclude-standard", "-z"))
    tests = {p: read_test(root, p) for p in sorted(filter(is_test, changed)) if path_at(root, p).exists()}
    result["new_tests"] = list(tests)
    if not tests:
        if any(not scratch(p) and not is_test(p) and PurePosixPath(p).suffix.lower() not in {".md", ".rst", ".adoc"}
               for p in changed):
            violations.append("no-new-tests: non-test changes have no added or modified tests")
        return
    override = command_words(opts.test_cmd) if opts.test_cmd is not None else None
    commands = {p: cmd for p, data in tests.items() if (cmd := command_for(root, p, data, override)) is not None}
    if not commands:
        violations.append("no-new-tests: no runnable changed test files")
        return
    tmp = path_at(root, ".scratch/tmp")
    tmp.mkdir(parents=True, exist_ok=True)
    with temp_workspace(tmp, "f2p-") as workspace:
        with base_worktree(root, base, workspace) as checkout:
            for path, data in tests.items():
                dest = path_at(checkout, path)
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.write_bytes(data)
            result["base_result"] = {}
            red_cases, failed = run_phase(checkout, workspace, commands, opts.timeout, True, result["base_result"],
                                          checkout / ".f2p-cargo-target")
        if failed:
            violations.append(f"base-not-clean-failure: {failed}")
        else:
            result["head_result"] = {}
            green_cases, failed = run_phase(root, workspace, commands, opts.timeout, False, result["head_result"],
                                            workspace / "head-cargo-target")
            if failed:
                violations.append(f"head-not-pass: {failed}")
            elif any(red is not None and red != green_cases[path] for path, red in red_cases.items()):
                violations.append("test-selection-changed: BASE and HEAD executed different test cases")
    violations.extend(edited_tests(root, frozen, "frozen-test-edited"))
    violations.extend(edited_tests(root, {p: sha256(data).hexdigest() for p, data in tests.items() if p not in frozen},
                                   "test-edited-during-verify"))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    check = commands.add_parser("verify")
    check.add_argument("--base", required=True)
    check.add_argument("--test-cmd", help="test runner argv with an optional {files} argument (no shell)")
    check.add_argument("--worker")
    check.add_argument("--timeout", type=float, default=60, help="test-command timeout in seconds")
    lock = commands.add_parser("freeze")
    lock.add_argument("--worker", required=True)
    for command in (check, lock):
        command.add_argument("--root", type=Path, required=True)
        command.add_argument("--json", action="store_true")
    opts = parser.parse_args()
    result = {"ok": False, "violations": [], "new_tests": [], "base_result": None, "head_result": None}
    try:
        root = opts.root.resolve(strict=True)
        top = Path(os.fsdecode(git(root, "rev-parse", "--show-toplevel")).rstrip("\r\n")).resolve()
        if root != top:
            raise ValueError("--root must be the Git worktree root")
        if opts.action == "freeze":
            result = freeze(root, opts.worker)
        else:
            if not math.isfinite(opts.timeout) or opts.timeout <= 0:
                raise ValueError("test timeout must be positive and finite")
            verify(root, opts, result)
    except (OSError, ValueError, subprocess.TimeoutExpired) as exc:
        result["violations"].append(f"f2p-error: {exc}")
    result["ok"] = not result["violations"]
    if opts.json:
        print(json.dumps(result))
    elif result["ok"]:
        print("f2p: " + ("frozen " + result["path"] if opts.action == "freeze" else "ok"))
    else:
        for violation in result["violations"]:
            print(violation, file=sys.stderr)
    return 0 if result["ok"] else 1


if __name__ == "__main__":
    sys.exit(main())
