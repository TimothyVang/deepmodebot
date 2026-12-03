#!/usr/bin/env python3
"""Run one judge-written test against BASE and every arena candidate; validate that it discriminates."""
import argparse
from contextlib import ExitStack
from hashlib import sha256
import json
import math
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import stat
import subprocess
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "f2p-gate"))
try:
    import f2p_gate
finally:
    sys.path.pop(0)


CACHES = {"__pycache__", ".pytest_cache", "node_modules", ".venv", "venv", "target", ".next", ".nuxt",
          ".turbo", ".mypy_cache", ".ruff_cache"}
COPY_SKIPPED = {".git", ".scratch", ".worktrees"}
RANK = {"pass": 0, "fail": 1, "error": 2, "timeout": 3}
NO_TESTS = re.compile(r"(?im)^(?:=+ no tests ran\b.*|Ran 0 tests?\b.*|NO TESTS RAN\b.*|# tests 0\s*"
                      r"|running 0 tests\s*|.*\bno tests to run\b.*)$")
COMPILE_FAILED = re.compile(r"(?m)\[build failed\]|^error(?:\[E\d+\])?:|^# command-line-arguments")
UNITTEST_ROW = re.compile(r"^(\S+ \(.+?\))(?:\n[^\n]+)? \.\.\. (ok|FAIL|ERROR)\s*$", re.M)
UNITTEST_END = re.compile(r"^(?:OK|FAILED \((?:failures=\d+)?(?:, )?(?:errors=\d+)?\))\s*$", re.M)
OUTPUT_TAIL = 3000


def is_link_or_junction(path):
    try:
        info = path.lstat()
    except OSError:
        return False
    return bool(stat.S_ISLNK(info.st_mode) or getattr(info, "st_file_attributes", 0) & getattr(stat, "FILE_ATTRIBUTE_REPARSE_POINT", 0))


def read_link_target(path):
    try:
        return os.readlink(path)
    except OSError:
        return "<reparse-point>"


def tree_digest(root, top_skipped):
    digest = {}
    for directory, dirs, files in os.walk(root):
        here = Path(directory)
        top = here == root
        kept_dirs, linked_dirs = [], []
        for d in sorted(dirs):
            if d in CACHES or (top and d in top_skipped):
                continue
            if is_link_or_junction(here / d):
                linked_dirs.append(d)
            else:
                kept_dirs.append(d)
        dirs[:] = kept_dirs
        for name in sorted(files + linked_dirs):
            path = here / name
            key = path.relative_to(root).as_posix()
            digest[key] = ("link:" + read_link_target(path) if is_link_or_junction(path)
                           else sha256(path.read_bytes()).hexdigest())
    return digest


def changed_paths(before, after):
    return sorted(path for path in before.keys() | after.keys() if before.get(path) != after.get(path))


def copy_ignore(source):
    def ignore(directory, names):
        skipped = {name for name in names if name in CACHES}
        if Path(directory) == source:
            skipped |= COPY_SKIPPED & set(names)
        return skipped
    return ignore


def add_worktree(stack, root, ref, destination, hooks):
    f2p_gate.git(root, "-c", f"core.hooksPath={hooks.as_posix()}", "worktree", "add", "--detach",
                 str(destination), ref, timeout=120)
    stack.callback(f2p_gate.git, root, "worktree", "remove", "--force", str(destination), timeout=60)


def resolve_candidate(root, spec):
    if os.path.isdir(spec):
        return {"label": spec, "kind": "directory", "source": Path(spec).resolve(strict=True)}
    try:
        sha = f2p_gate.git(root, "rev-parse", "--verify", "--end-of-options", spec + "^{commit}")
    except ValueError:
        raise ValueError(f"candidate is neither a directory nor a commit: {spec!r}") from None
    return {"label": spec, "kind": "ref", "source": sha.decode("ascii").strip()}


def locate_test(root, spec):
    absolute = Path(os.path.abspath(spec))
    for path in (absolute, absolute.resolve()):
        try:
            relative = path.relative_to(root).as_posix()
        except ValueError:
            continue
        file = f2p_gate.path_at(root, relative)
        if not file.is_file():
            raise ValueError(f"test file not found: {spec}")
        return relative, file.read_bytes()
    raise ValueError(f"test file must be inside --root: {spec}")


def refine_python_failure(output):
    if f2p_gate.python_missing(output):
        return "missing-symbol"
    kinds = {name.rsplit(".", 1)[-1] for name, _ in f2p_gate.PY_EXCEPTION.findall(output)}
    return "runtime-error" if kinds - {"AssertionError"} else "assertion"


def unittest_cases(output, path):
    total = f2p_gate.summary_counts(output, r"^Ran (\d+) tests? in [\d.]+s\s*$")
    rows = UNITTEST_ROW.findall(output)
    module = re.escape(PurePosixPath(path).stem)
    if (total != (len(rows),) or UNITTEST_END.search(output) is None
            or any(re.search(rf"\((?:[^ )]+\.)?{module}\.", name) is None for name, _ in rows)):
        return None
    return [(name, outcome != "ok") for name, outcome in rows]


def classify(runner, code, output, path, expected):
    if code is None:
        return {"status": "timeout", "cause": "timeout"}
    broken = f2p_gate.SYNTAX_BROKEN.search(f2p_gate.MISSING_EXPORT.sub("", output)) is not None
    unexecuted = f2p_gate.NOT_EXECUTED.search(output) is not None
    parse = unittest_cases if runner == "unittest" else lambda text, file: f2p_gate.executed(runner, text, file, expected)
    cases = None if broken or unexecuted else parse(output, path)
    if cases:
        failed = sum(failure for _, failure in cases)
        counts = {"executed": len(cases), "failed": failed, "passed": len(cases) - failed}
        fail_codes = {101} if runner == "cargo" else {1, 101} if runner == "auto" else {1}
        if not failed and code == 0:
            return {"status": "pass", "cause": None, **counts}
        if failed and code in fail_codes:
            cause = (refine_python_failure(output) if runner in {"pytest", "unittest", "auto"}
                     else "missing-symbol" if runner == "node" and f2p_gate.node_case_missing_count(output) > 0
                     else "assertion")
            return {"status": "fail", "cause": cause, **counts}
        return {"status": "error", "cause": "unclassified", **counts}
    if not broken and not unexecuted and code in {0, 5} and NO_TESTS.search(output):
        return {"status": "no-tests", "cause": "no-tests"}
    if not broken and f2p_gate.missing_symbol_failure(runner, code, output):
        return {"status": "fail", "cause": "missing-symbol"}
    cause = "compile" if COMPILE_FAILED.search(output) else "collection" if broken or unexecuted else "unclassified"
    return {"status": "error", "cause": cause}


def run_checkout(checkout, runner, argv, expected, rel, data, workspace, timeout):
    destination = f2p_gate.path_at(checkout, rel)
    destination.parent.mkdir(parents=True, exist_ok=True)
    destination.write_bytes(data)
    before = tree_digest(checkout, {".git"})
    workspace.mkdir()
    code, output = f2p_gate.run_test(argv, checkout, workspace, timeout, workspace / "cargo-target")
    edited = changed_paths(before, tree_digest(checkout, {".git"}))
    result = classify(runner, code, output, rel, expected)
    return {**result, "runner": runner, "exit_code": code, "output": output[-OUTPUT_TAIL:], "edited_files": edited}


def judge(base, candidates, edited):
    violations = []
    runs = {"BASE": base, **candidates}
    for label, paths in edited.items():
        violations.append(f"test-edited-candidate-files: {label}: {', '.join(paths[:5])}")
    idle = [label for label, run in runs.items() if run["status"] == "no-tests"]
    if idle:
        violations.append(f"no-tests-executed: {', '.join(idle)}")
    if all(run["status"] == "error" for run in runs.values()):
        violations.append("test-errors-on-all: the test cannot be collected or compiled anywhere: "
                          + runs["BASE"]["cause"])
    if violations:
        return violations
    if base["status"] == "pass":
        violations.append("base-passes: the test does not exercise the task; BASE must fail cleanly")
    elif base["status"] != "fail":
        violations.append(f"base-not-clean-failure: BASE {base['status']} ({base['cause']})")
    statuses = [run["status"] for run in candidates.values()]
    if all(status == "pass" for status in statuses):
        violations.append("test-passes-everywhere: every candidate passes, so the test does not discriminate")
    elif "pass" not in statuses:
        causes = sorted({str(run["cause"]) for run in candidates.values()})
        violations.append(f"test-fails-everywhere: no candidate passes ({', '.join(causes)}); "
                          "the test is toxic or over-specific")
    return violations


def ranking(candidates):
    order = {label: index for index, label in enumerate(candidates)}
    return sorted(candidates, key=lambda label: (RANK[candidates[label]["status"]],
                                                 -candidates[label].get("passed", 0), order[label]))


def run_arena(root, opts, result):
    rel, data = locate_test(root, opts.test)
    result["test"] = rel
    if len(opts.candidates) < 2:
        raise ValueError("arena needs at least two candidates")
    if len(set(opts.candidates)) != len(opts.candidates) or "BASE" in opts.candidates:
        raise ValueError("duplicate or reserved candidate name")
    base = f2p_gate.git(root, "rev-parse", "--verify", "--end-of-options", opts.base + "^{commit}").decode("ascii").strip()
    specs = [resolve_candidate(root, spec) for spec in opts.candidates]
    override = f2p_gate.command_words(opts.test_cmd) if opts.test_cmd is not None else None
    tmp = f2p_gate.path_at(root, ".scratch/tmp")
    tmp.mkdir(parents=True, exist_ok=True)
    runs, edited = {}, {}
    with ExitStack() as stack:
        stack.callback(f2p_gate.git, root, "worktree", "prune", timeout=60)
        workspace = stack.enter_context(f2p_gate.temp_workspace(tmp, "arena-"))
        hooks = workspace / "no-hooks"
        hooks.mkdir()
        targets = [{"label": "BASE", "kind": "ref", "source": base}, *specs]
        command = None
        for index, target in enumerate(targets):
            checkout = workspace / f"checkout-{index}"
            original = None
            if target["kind"] == "ref":
                add_worktree(stack, root, target["source"], checkout, hooks)
            else:
                original = tree_digest(target["source"], COPY_SKIPPED)
                shutil.copytree(target["source"], checkout, symlinks=True, ignore=copy_ignore(target["source"]))
            if command is None:
                command = f2p_gate.command_for(checkout, rel, data, override)
                if command is None:
                    raise ValueError(f"no runnable test runner for {rel}")
            runner, argv, expected = command
            run = run_checkout(checkout, runner, argv, expected, rel, data, workspace / f"run-{index}", opts.timeout)
            runs[target["label"]] = run
            moved = run["edited_files"]
            if original is not None:
                moved = sorted(set(moved) | set(changed_paths(original, tree_digest(target["source"], COPY_SKIPPED))))
            if moved:
                edited[target["label"]] = moved
    candidates = {label: run for label, run in runs.items() if label != "BASE"}
    result["base"] = runs["BASE"]
    result["results"] = candidates
    result["matrix"] = {label: run["status"] for label, run in candidates.items()}
    result["violations"].extend(judge(runs["BASE"], candidates, edited))
    if not result["violations"]:
        order = ranking(candidates)
        result["ranking"] = order
        result["failing"] = [label for label in order if candidates[label]["status"] != "pass"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    run = commands.add_parser("run")
    run.add_argument("--root", type=Path, required=True)
    run.add_argument("--base", required=True, help="git ref of the unmodified base")
    run.add_argument("--candidates", nargs="+", required=True, metavar="DIR_OR_REF",
                     help="candidate worktree directories or git refs; an existing directory wins over a ref")
    run.add_argument("--test", required=True, help="the judge-written test file, inside --root")
    run.add_argument("--test-cmd", help="test runner argv with an optional {files} argument (no shell)")
    run.add_argument("--timeout", type=float, default=60, help="per-run test-command timeout in seconds")
    run.add_argument("--json", action="store_true")
    opts = parser.parse_args()
    result = {"ok": False, "violations": [], "test": None, "base": None, "matrix": {}, "results": {},
              "ranking": [], "failing": []}
    try:
        root = opts.root.resolve(strict=True)
        top = Path(os.fsdecode(f2p_gate.git(root, "rev-parse", "--show-toplevel")).rstrip("\r\n")).resolve()
        if root != top:
            raise ValueError("--root must be the Git worktree root")
        if not math.isfinite(opts.timeout) or opts.timeout <= 0:
            raise ValueError("test timeout must be positive and finite")
        run_arena(root, opts, result)
    except (OSError, ValueError, subprocess.TimeoutExpired) as exc:
        result["violations"].append(f"arena-error: {exc}")
    result["ok"] = not result["violations"]
    if opts.json:
        print(json.dumps(result))
    elif result["ok"]:
        print("arena: discriminating test is valid")
        for place, label in enumerate(result["ranking"], 1):
            print(f"{place}. {label}: {result['matrix'][label]}")
        print("failing: " + (", ".join(result["failing"]) or "none"))
    else:
        for violation in result["violations"]:
            print(violation, file=sys.stderr)
    return 0 if result["ok"] else 1


if __name__ == "__main__":
    sys.exit(main())
