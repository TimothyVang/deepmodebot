import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


GATE = Path(__file__).with_name("f2p_gate.py").resolve()
PROJECT = GATE.parents[6]
UNITTEST = f'"{sys.executable}" -B -m unittest'
PYTEST = f'"{sys.executable}" -B -m pytest'
REGRESSION = """import unittest
from app import answer

class Answers(unittest.TestCase):
    def test_answer(self):
        self.assertEqual(answer(), 42)
"""


class FailToPass(unittest.TestCase):
    def setUp(self):
        scratch = PROJECT / ".scratch" / "tmp"
        scratch.mkdir(parents=True, exist_ok=True)
        workspace = self.enterContext(tempfile.TemporaryDirectory(prefix="test-f2p-", dir=scratch))
        self.root = Path(workspace) / "repo with spaces"
        self.root.mkdir()
        self.env = dict(os.environ, TMPDIR=workspace, TMP=workspace, TEMP=workspace,
                        PYTHONDONTWRITEBYTECODE="1", PYTEST_DISABLE_PLUGIN_AUTOLOAD="1")
        self.git("init", "-q")
        self.write(".gitignore", ".scratch/\n__pycache__/\n.pytest_cache/\n/target/\n")
        self.write("app.py", "def answer(): return 41\n")
        self.commit()
        self.base = self.git("rev-parse", "HEAD").strip()

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.root, env=self.env, text=True,
                                       stderr=subprocess.STDOUT, timeout=10)

    def write(self, path, code):
        target = self.root / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(code, encoding="utf-8")

    def commit(self):
        self.git("add", "-A")
        self.git("-c", "user.name=F2P Fixture", "-c", "user.email=f2p@example.invalid",
                 "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")

    def gate(self, action, *args, status=0, via_node=False):
        launcher = (["node", str(PROJECT / "bin" / "deepmodebot.mjs"), "gate", "f2p"] if via_node
                    else [sys.executable, "-B", str(GATE)])
        command = [*launcher, action, "--root", str(self.root), "--json", *args]
        run = subprocess.run(command, env=self.env, cwd=self.root, capture_output=True, text=True,
                             encoding="utf-8", timeout=120)
        self.assertEqual(run.returncode, status, run.stdout + run.stderr)
        self.assertEqual(self.git("worktree", "list", "--porcelain").count("worktree "), 1)
        self.assertEqual(list((self.root / ".scratch" / "tmp").glob("f2p-*")), [])
        return json.loads(run.stdout)

    def verify(self, *args, status=0, cmd=UNITTEST, via_node=False):
        override = ["--test-cmd", cmd] if cmd is not None else []
        return self.gate("verify", "--base", self.base, *override, *args, status=status, via_node=via_node)

    def repair(self):
        self.write("app.py", "def answer(): return 42\n")

    def test_cli_freeze_and_red_green_across_commit_index_and_worktree(self):
        self.write("tests/test_existing.py", REGRESSION.replace("42", "41"))
        self.commit()
        self.base = self.git("rev-parse", "HEAD").strip()
        self.write("tests/test_existing.py", REGRESSION)
        self.write("test_commit.py", REGRESSION)
        self.commit()
        self.write("tests/test_existing.py", REGRESSION.replace("test_answer", "test_updated"))
        self.write("tests/test_staged.py", REGRESSION)
        self.git("add", "tests/test_staged.py")
        self.write("test_untracked.py", REGRESSION)
        self.gate("freeze", "--worker", "repair-1", via_node=True)
        self.repair()

        outcome = self.verify("--worker", "repair-1", via_node=True, cmd=None)
        self.assertEqual(outcome["new_tests"], ["test_commit.py", "test_untracked.py",
                                               "tests/test_existing.py", "tests/test_staged.py"])
        self.assertEqual([run["failed"] for run in outcome["base_result"]["runs"]], [1, 1, 1, 1])
        self.assertEqual([run["executed"] for run in outcome["head_result"]["runs"]], [1, 1, 1, 1])
        self.assertIn("M app.py", self.git("status", "--porcelain"))

    def test_unittest_discover_override_is_retargeted_to_each_changed_file(self):
        self.write("tests/test_answer.py", REGRESSION)
        self.write("pkg/test_other.py", REGRESSION)
        self.repair()
        outcome = self.verify(cmd=UNITTEST + " discover -s unrelated -p 'nothing_*.py'")
        self.assertEqual(outcome["new_tests"], ["pkg/test_other.py", "tests/test_answer.py"])
        self.assertEqual([run["failed"] for run in outcome["base_result"]["runs"]], [1, 1])
        self.assertEqual([run["executed"] for run in outcome["head_result"]["runs"]], [1, 1])

    def test_freeze_cannot_be_replaced_and_reports_edits_and_deletions(self):
        self.write("test_edit.py", REGRESSION)
        self.write("tests/data/expected.txt", "42\n")
        self.gate("freeze", "--worker", "repair")
        self.write("test_edit.py", REGRESSION.replace("42", "41"))
        (self.root / "tests" / "data" / "expected.txt").unlink()
        self.gate("freeze", "--worker", "repair", status=1)
        outcome = self.verify("--worker", "repair", status=1)
        self.assertEqual(set(outcome["violations"]), {"frozen-test-edited: test_edit.py",
                                                       "frozen-test-edited: tests/data/expected.txt"})
        self.assertIsNone(outcome["base_result"])
        self.assertFalse(self.gate("freeze", "--worker", "../escape", status=1)["ok"])
        self.assertIn("missing freeze receipt", self.verify("--worker", "absent", status=1)["violations"][0])

    def test_non_test_change_and_auxiliary_only_changes_require_a_regression(self):
        self.repair()
        self.write(".scratch/test_fake.py", REGRESSION)
        self.assertTrue(self.verify(status=1)["violations"][0].startswith("no-new-tests:"))
        self.write("tests/expected.json", "{}")
        self.assertTrue(self.verify(status=1)["violations"][0].startswith("no-new-tests:"))

    def grow(self):
        self.write("app.py", "def answer(): return 42\ndef added(): return 1\n")
        self.write("new_dependency.py", "def answer(): return 42\n")

    def test_syntax_error_zero_tests_and_unrelated_exceptions_are_not_clean_red(self):
        for code in ("def invalid(\n", "answer = 42\n",
                     "raise ImportError('DLL load failed')\n" + REGRESSION,
                     REGRESSION + "\n    def test_type_error(self):\n        answer(1)\n"):
            with self.subTest(code=code):
                self.write("test_answer.py", code)
                self.grow()
                outcome = self.verify(status=1)
                self.assertEqual(outcome["violations"], ["base-not-clean-failure: test_answer.py"])
                self.assertIsNone(outcome["head_result"])

    def test_unittest_missing_symbol_is_a_clean_failure_when_head_provides_it(self):
        add_test = "\n    def test_added(self):\n        self.assertEqual(app.added(), 1)\n"
        for code in ("from new_dependency import answer\n" + REGRESSION,
                     "from app import added\n" + REGRESSION,
                     "import app\n" + REGRESSION + add_test):
            with self.subTest(code=code):
                self.write("test_answer.py", code)
                self.grow()
                outcome = self.verify()
                self.assertEqual(outcome["base_result"]["cause"], "missing-symbol")
                self.assertEqual(outcome["base_result"]["runs"][0]["cause"], "missing-symbol")
                self.assertGreaterEqual(outcome["head_result"]["runs"][0]["executed"], 1)
                self.assertEqual(outcome["head_result"]["runs"][0]["failed"], 0)

    def test_assertion_failures_report_assertion_cause(self):
        self.write("test_answer.py", REGRESSION)
        self.repair()
        self.assertEqual(self.verify()["base_result"]["cause"], "assertion")

    def test_missing_symbol_still_missing_at_head_fails_on_head(self):
        for code in ("from absent_dependency import answer\n" + REGRESSION, "from app import absent\n" + REGRESSION,
                     "import app\n" + REGRESSION + "\n    def test_absent(self):\n        app.absent()\n"):
            with self.subTest(code=code):
                self.write("test_answer.py", code)
                self.grow()
                outcome = self.verify(status=1)
                self.assertEqual(outcome["violations"], ["head-not-pass: test_answer.py"])
                self.assertEqual(outcome["base_result"]["cause"], "missing-symbol")

    def test_missing_symbol_cannot_hide_a_passing_test(self):
        self.write("test_answer.py", "import app\n" + REGRESSION
                   + "\n    def test_added(self):\n        self.assertEqual(app.added(), 1)\n"
                   + "\n    def test_green(self):\n        self.assertEqual(2 + 2, 4)\n")
        self.grow()
        self.assertEqual(self.verify(status=1)["violations"], ["base-not-clean-failure: test_answer.py"])

    def test_mixed_red_and_green_cannot_qualify_the_same_changed_file(self):
        self.write("test_answer.py", REGRESSION + "\n    def test_always_green(self):\n        self.assertEqual(2 + 2, 4)\n")
        self.repair()
        self.assertIn("base-not-clean-failure: test_answer.py", self.verify(status=1)["violations"])

    def test_base_red_does_not_excuse_head_failure_or_different_case(self):
        self.write("test_answer.py", REGRESSION)
        outcome = self.verify(status=1)
        self.assertEqual(outcome["violations"], ["head-not-pass: test_answer.py"])
        self.write("test_answer.py", REGRESSION + """
if answer() == 42:
    Answers.test_replacement = Answers.test_answer
    del Answers.test_answer
""")
        self.repair()
        self.assertTrue(self.verify(status=1)["violations"][0].startswith("test-selection-changed:"))

    def test_timeout_and_missing_runner_fail_closed_and_clean_up(self):
        self.write("test_answer.py", REGRESSION + "    def test_hangs(self):\n        import time\n        time.sleep(300)\n")
        timeout = self.verify("--timeout", "0.4", status=1)
        self.assertIsNone(timeout["base_result"]["exit_code"])
        self.assertIn("timed out", timeout["base_result"]["runs"][0]["output"])
        self.assertFalse(self.verify(status=1, cmd="missing-f2p-runner {files}")["ok"])

    @unittest.skipUnless(shutil.which("node"), "Node not installed")
    def test_node_counts_executed_cases_not_failed_file_wrappers_or_skips(self):
        self.write("app.cjs", "exports.answer = 41;\n")
        self.commit()
        self.base = self.git("rev-parse", "HEAD").strip()
        self.write("app.cjs", "exports.answer = 42;\n")
        file = "__tests__/answer with spaces.test.cjs"
        self.write(file, "require('node:test')('answer', () => {\n"
                         "require('node:assert/strict').equal(require('../app.cjs').answer, 42);\n});\n")
        verdict = self.verify(cmd="node --test {files}")
        self.assertEqual(verdict["base_result"]["runs"][0]["failed"], 1)
        for code in ("require('../missing.cjs');", "const =", "",
                     "require('node:test')('answer', { skip: true }, () => {});"):
            with self.subTest(code=code):
                self.write(file, code)
                self.assertIn("base-not-clean-failure: " + file, self.verify(status=1, cmd=None)["violations"])

    @unittest.skipUnless(shutil.which("node"), "Node not installed")
    def test_node_esm_missing_export_or_module_is_a_clean_failure_when_head_provides_it(self):
        self.write("app.mjs", "export const answer = 41;\n")
        self.commit()
        self.base = self.git("rev-parse", "HEAD").strip()
        self.write("app.mjs", "export const answer = 41;\nexport const added = 42;\n")
        self.write("fresh.mjs", "export const fresh = 42;\n")
        file = "answer.test.mjs"
        body = "\ntest('answer', () => { if (value !== 42) throw new Error('wrong'); });\n"
        for imported in ("{ added as value } from './app.mjs'", "{ fresh as value } from './fresh.mjs'"):
            with self.subTest(imported=imported):
                self.write(file, "import test from 'node:test';\nimport " + imported + ";" + body)
                verdict = self.verify(cmd="node --test {files}")
                self.assertEqual(verdict["base_result"]["cause"], "missing-symbol")
                self.assertEqual(verdict["head_result"]["runs"][0]["executed"], 1)
        for imported, violation in (("{ value } from './absent.mjs'", "head-not-pass: "),
                                    ("{ absent as value } from './app.mjs'", "head-not-pass: ")):
            with self.subTest(imported=imported):
                self.write(file, "import test from 'node:test';\nimport " + imported + ";" + body)
                self.assertEqual(self.verify(status=1, cmd=None)["violations"], [violation + file])
        self.write(file, "import test from 'node:test';\nimport { added as value } from './app.mjs';\nconst =\n" + body)
        self.assertEqual(self.verify(status=1, cmd=None)["violations"], ["base-not-clean-failure: " + file])

    @unittest.skipUnless(shutil.which("node"), "Node not installed")
    def test_node_missing_method_and_commonjs_module_in_test_qualify_and_readonly_files_clean_up(self):
        self.write("app.cjs", "exports.answer = () => 41;\n")
        self.commit()
        self.base = self.git("rev-parse", "HEAD").strip()
        self.write("app.cjs", "exports.answer = () => 41;\nexports.added = () => 42;\n")
        self.write("fresh.cjs", "exports.fresh = 42;\n")
        file = "__tests__/cjs_missing.test.cjs"
        for body in (
            "require('node:test')('added', () => { require('node:assert/strict').equal(require('../app.cjs').added(), 42); });\n",
            "require('node:test')('fresh', () => { require('node:assert/strict').equal(require('../fresh.cjs').fresh, 42); });\n",
        ):
            with self.subTest(body=body):
                self.write(file, body)
                verdict = self.verify(cmd="node --test {files}")
                self.assertEqual(verdict["base_result"]["cause"], "missing-symbol")
                self.assertEqual(verdict["head_result"]["runs"][0]["executed"], 1)
        self.write(file, "require('node:test')('bad', () => { JSON.parse('{'); });\n")
        self.assertEqual(self.verify(status=1, cmd="node --test {files}")["violations"], ["base-not-clean-failure: " + file])

        # Verify remove_tree cleans up read-only files (Windows WinError 5 regression).
        ro_dir = self.root / ".scratch" / "tmp" / "ro-probe"
        ro_dir.mkdir(parents=True, exist_ok=True)
        ro_file = ro_dir / "pack.idx"
        ro_file.write_bytes(b"readonly")
        os.chmod(ro_file, 0o444)
        sys.path.insert(0, str(GATE.parent))
        try:
            import f2p_gate as fg
            fg.remove_tree(ro_dir)
        finally:
            sys.path.pop(0)
        self.assertFalse(ro_dir.exists())

    @unittest.skipUnless(shutil.which("go"), "Go not installed")
    def test_go_undefined_symbol_qualifies_but_other_build_errors_do_not(self):
        self.write("go.mod", "module example.invalid/f2p\n\ngo 1.21\n")
        self.write("pkg/app.go", "package example\nfunc answer() int { return 41 }\n")
        self.commit()
        self.base = self.git("rev-parse", "HEAD").strip()
        self.write("pkg/app.go", "package example\nfunc answer() int { return 42 }\nfunc added() {}\n")
        file = "pkg/app_test.go"
        head = 'package example\nimport "testing"\n'
        self.write(file, head + 'func TestAnswer(t *testing.T) { if answer() != 42 { t.Fatal("wrong answer") } }\n')
        result = self.verify(cmd=None)
        self.assertEqual(result["base_result"]["runs"][0]["failed"], 1)
        self.assertEqual(result["base_result"]["cause"], "assertion")
        self.write(file, head + 'func TestAnswer(t *testing.T) { added(); if answer() != 42 { t.Fatal("w") } }\n')
        result = self.verify(cmd=None)
        self.assertEqual(result["base_result"]["cause"], "missing-symbol")
        self.assertEqual(result["head_result"]["runs"][0]["failed"], 0)
        self.assertEqual(result["head_result"]["runs"][0]["executed"], 1)
        for code in ('func TestAnswer(t *testing.T) { var n int = "text"; _ = n }\n', "func TestAnswer( {\n",
                     'func TestAnswer(t *testing.T) { added(); var n int = "text"; _ = n }\n'):
            with self.subTest(code=code):
                self.write(file, head + code)
                self.assertEqual(self.verify(cmd=None, status=1)["violations"], ["base-not-clean-failure: " + file])
        self.write(file, head + 'func TestAnswer(t *testing.T) { absent() }\n')
        self.assertEqual(self.verify(cmd=None, status=1)["violations"], ["head-not-pass: " + file])

    def cargo_fixture(self):
        self.write("Cargo.toml", '[package]\nname="demo"\nversion="0.1.0"\nedition="2021"\n')
        self.write("src/lib.rs", "pub fn answer() -> i32 { 41 }\n")
        self.commit()
        self.base = self.git("rev-parse", "HEAD").strip()
        self.write("src/lib.rs", "pub fn answer() -> i32 { 42 }\npub fn added() {}\n")
        self.write("tests/answers.rs", "#[test]\nfn answer() { assert_eq!(demo::answer(), 42); }\n")

    @unittest.skipUnless(shutil.which("cargo"), "Cargo not installed")
    def test_cargo_unresolved_name_qualifies_but_other_compile_errors_do_not(self):
        self.cargo_fixture()
        result = self.verify(cmd=None)
        self.assertEqual(result["base_result"]["runs"][0]["failed"], 1)
        self.assertEqual(result["base_result"]["cause"], "assertion")
        file = "tests/answers.rs"
        self.write(file, "#[test]\nfn answer() { demo::added(); assert_eq!(demo::answer(), 42); }\n")
        result = self.verify(cmd=None)
        self.assertEqual(result["base_result"]["cause"], "missing-symbol")
        self.assertEqual(result["head_result"]["runs"][0]["executed"], 1)
        for code in ("#[test]\nfn answer() { let n: i32 = \"text\"; assert_eq!(n, 42); }\n", "#[test]\nfn answer( {\n",
                     "#[test]\nfn answer() { demo::added(); let n: i32 = \"text\"; assert_eq!(n, 42); }\n"):
            with self.subTest(code=code):
                self.write(file, code)
                self.assertEqual(self.verify(cmd=None, status=1)["violations"], ["base-not-clean-failure: " + file])
        self.write(file, "#[test]\nfn answer() { demo::absent(); }\n")
        self.assertEqual(self.verify(cmd=None, status=1)["violations"], ["head-not-pass: " + file])

    @unittest.skipUnless(shutil.which("cargo"), "Cargo not installed")
    def test_cargo_verdict_ignores_inherited_target_dir(self):
        shared = Path(self.root).parent / "shared-target"
        self.env["CARGO_TARGET_DIR"] = str(shared)
        self.cargo_fixture()
        result = self.verify(cmd=None)
        self.assertEqual(result["base_result"]["runs"][0]["failed"], 1)
        self.assertEqual(result["head_result"]["runs"][0]["failed"], 0)
        self.assertFalse(shared.exists())

    @unittest.skipUnless(importlib.util.find_spec("pytest"), "pytest not installed")
    def test_pytest_assertion_counts_and_missing_symbol_collection(self):
        file = "tests/test_answer.py"
        self.write(file, "from app import answer\ndef test_answer(): assert answer() == 42\n")
        self.repair()
        result = self.verify(cmd=f"{PYTEST} -q -- {{files}}")
        self.assertEqual(result["head_result"]["runs"][0]["executed"], 1)
        self.assertEqual(result["base_result"]["cause"], "assertion")
        self.write("new_source.py", "def answer(): return 42\n")
        self.write("app.py", "def answer(): return 42\ndef added(): return 1\n")
        for code in ("from new_source import answer\ndef test_answer(): assert answer() == 42\n",
                     "from app import added\ndef test_added(): assert added() == 1\n",
                     "import app\ndef test_added(): assert app.added() == 1\n"):
            with self.subTest(code=code):
                self.write(file, code)
                result = self.verify(cmd=None)
                self.assertEqual(result["base_result"]["cause"], "missing-symbol")
                self.assertEqual(result["head_result"]["runs"][0]["executed"], 1)

    @unittest.skipUnless(importlib.util.find_spec("pytest"), "pytest not installed")
    def test_pytest_collection_errors_other_than_missing_symbols_fail_closed(self):
        file = "tests/test_answer.py"
        self.write("app.py", "def answer(): return 42\ndef added(): return 1\n")
        for code in ("def test_answer(:\n", "import app\n1/0\ndef test_a(): pass\n",
                     "raise ImportError('DLL load failed')\ndef test_a(): pass\n", "answer = 42\n"):
            with self.subTest(code=code):
                self.write(file, code)
                result = self.verify(cmd=None, status=1)
                self.assertEqual(result["violations"], ["base-not-clean-failure: " + file])
                self.assertIn(result["base_result"]["exit_code"], {2, 5})
                self.assertIsNone(result["head_result"])
        self.write(file, "from app import absent\ndef test_a(): assert absent()\n")
        result = self.verify(cmd=None, status=1)
        self.assertEqual(result["violations"], ["head-not-pass: " + file])
        self.assertEqual(result["base_result"]["cause"], "missing-symbol")


if __name__ == "__main__":
    unittest.main()
