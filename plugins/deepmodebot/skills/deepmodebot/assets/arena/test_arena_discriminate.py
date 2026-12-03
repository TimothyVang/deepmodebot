from hashlib import sha256
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("arena_discriminate.py").resolve()
PROJECT = SCRIPT.parents[6]
UNITTEST = f'"{sys.executable}" -B -m unittest'
JUDGE = ".scratch/arena/test_judge.py"
EXACT = """import unittest
from app import answer


class Answer(unittest.TestCase):
    def test_answer(self):
        self.assertEqual(answer(), 42)
"""


def app(value):
    return f"def answer():\n    return {value}\n"


class Arena(unittest.TestCase):
    def setUp(self):
        scratch = PROJECT / ".scratch" / "tmp"
        scratch.mkdir(parents=True, exist_ok=True)
        workspace = Path(self.enterContext(tempfile.TemporaryDirectory(prefix="test-arena-", dir=scratch)))
        self.root = workspace / "repo with spaces"
        self.root.mkdir()
        self.candidates = workspace / "candidates"
        self.env = dict(os.environ, TMPDIR=str(workspace), TMP=str(workspace), TEMP=str(workspace),
                        PYTHONDONTWRITEBYTECODE="1", PYTEST_DISABLE_PLUGIN_AUTOLOAD="1")
        self.git("init", "-q")
        self.write(self.root / ".gitignore", ".scratch/\n__pycache__/\njudge_out/\n")
        self.write(self.root / "app.py", app(41))
        self.commit()
        self.base = self.git("rev-parse", "HEAD").strip()

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.root, env=self.env, text=True,
                                       stderr=subprocess.STDOUT, timeout=30)

    def commit(self):
        self.git("add", "-A")
        self.git("-c", "user.name=Arena Fixture", "-c", "user.email=arena@example.invalid",
                 "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")

    @staticmethod
    def write(path, code):
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(code, encoding="utf-8")

    def candidate(self, name, source, **extra):
        directory = self.candidates / name
        self.write(directory / "app.py", source)
        for relative, code in extra.items():
            self.write(directory / relative.replace("__", "/"), code)
        return str(directory)

    def branch(self, name, source):
        self.git("checkout", "-q", "-b", name, self.base)
        self.write(self.root / "app.py", source)
        self.commit()
        self.git("checkout", "-q", "-")
        return name

    def judge(self, code=EXACT, place=JUDGE):
        self.write(self.root / place, code)
        return place

    def digest(self, directory):
        return {path.relative_to(directory).as_posix(): sha256(path.read_bytes()).hexdigest()
                for path in sorted(Path(directory).rglob("*")) if path.is_file()}

    def arena(self, *candidates, test=None, status=0, via_node=False, extra=(), cmd=UNITTEST):
        launcher = (["node", str(PROJECT / "bin" / "deepmodebot.mjs"), "gate", "arena"] if via_node
                    else [sys.executable, "-B", str(SCRIPT)])
        command = [*launcher, "run", "--root", str(self.root), "--base", self.base, "--json",
                   "--test", test or JUDGE, "--candidates", *candidates, *extra]
        if cmd is not None:
            command += ["--test-cmd", cmd]
        run = subprocess.run(command, env=self.env, cwd=self.root, capture_output=True, text=True,
                             encoding="utf-8", timeout=180)
        self.assertEqual(run.returncode, status, run.stdout + run.stderr)
        self.assertEqual(self.git("worktree", "list", "--porcelain").count("worktree "), 1)
        self.assertEqual(list((self.root / ".scratch" / "tmp").glob("arena-*")), [])
        self.assertEqual(self.git("status", "--porcelain"), "")
        return json.loads(run.stdout)

    def test_only_the_fixing_candidate_passes_for_directory_and_ref_candidates(self):
        self.judge()
        good = self.candidate("good", app(42))
        bad = self.branch("bad", app(40))
        result = self.arena(bad, good, via_node=True, cmd=None)
        self.assertEqual(result["violations"], [])
        self.assertEqual(result["matrix"], {bad: "fail", good: "pass"})
        self.assertEqual(result["ranking"], [good, bad])
        self.assertEqual(result["failing"], [bad])
        self.assertEqual(result["base"]["status"], "fail")
        self.assertEqual(result["base"]["cause"], "assertion")
        self.assertEqual(result["results"][bad]["cause"], "assertion")

    def test_test_passing_everywhere_does_not_discriminate(self):
        self.judge(EXACT.replace("assertEqual(answer(), 42)", "assertTrue(answer() > 0)"))
        result = self.arena(self.candidate("one", app(42)), self.candidate("two", app(7)), status=1)
        self.assertEqual([v.split(":")[0] for v in result["violations"]],
                         ["base-passes", "test-passes-everywhere"])

    def test_every_candidate_passing_while_base_fails_is_not_discriminating(self):
        self.judge()
        result = self.arena(self.candidate("one", app(42)), self.candidate("two", app(42)), status=1)
        self.assertEqual([v.split(":")[0] for v in result["violations"]], ["test-passes-everywhere"])
        self.assertEqual(result["matrix"], {str(self.candidates / "one"): "pass", str(self.candidates / "two"): "pass"})

    def test_test_failing_everywhere_is_toxic(self):
        self.judge(EXACT.replace("42", "99"))
        result = self.arena(self.candidate("one", app(42)), self.candidate("two", app(40)), status=1)
        self.assertEqual([v.split(":")[0] for v in result["violations"]], ["test-fails-everywhere"])
        self.assertEqual(result["ranking"], [])

    def test_base_passing_means_the_test_ignores_the_task(self):
        self.judge(EXACT.replace("assertEqual(answer(), 42)", "assertNotEqual(answer(), 40)"))
        result = self.arena(self.candidate("good", app(42)), self.candidate("bad", app(40)), status=1)
        self.assertEqual([v.split(":")[0] for v in result["violations"]], ["base-passes"])
        self.assertEqual(result["base"]["status"], "pass")

    def test_collection_error_is_not_mistaken_for_a_clean_failure(self):
        self.judge("def broken(:\n")
        result = self.arena(self.candidate("one", app(42)), self.candidate("two", app(40)), status=1)
        self.assertEqual([v.split(":")[0] for v in result["violations"]], ["test-errors-on-all"])
        self.assertEqual(set(result["matrix"].values()), {"error"})
        self.assertEqual(result["base"]["cause"], "collection")

    def test_file_without_tests_is_rejected(self):
        self.judge("VALUE = 1\n")
        result = self.arena(self.candidate("one", app(42)), self.candidate("two", app(40)), status=1)
        self.assertEqual([v.split(":")[0] for v in result["violations"]], ["no-tests-executed"])
        self.assertIn("BASE", result["violations"][0])

    def test_candidate_directories_are_never_mutated_or_given_the_judge_test(self):
        self.judge()
        good = self.candidate("good", app(42), **{"tests__test_own.py": "raise SystemExit('own test ran')\n"})
        bad = self.candidate("bad", app(40))
        before = {path: self.digest(path) for path in (good, bad)}
        result = self.arena(good, bad)
        self.assertEqual(result["matrix"], {good: "pass", bad: "fail"})
        self.assertEqual({path: self.digest(path) for path in (good, bad)}, before)
        self.assertFalse((Path(good) / ".scratch").exists())

    def test_judge_test_replaces_a_candidate_file_at_the_same_path(self):
        place = self.judge(place="judge_out/test_judge.py")
        rigged = "import unittest\n\n\nclass Rigged(unittest.TestCase):\n    def test_always(self):\n        pass\n"
        good = self.candidate("good", app(42))
        bad = self.candidate("bad", app(40), **{place.replace("/", "__"): rigged})
        result = self.arena(good, bad, test=place)
        self.assertEqual(result["matrix"], {good: "pass", bad: "fail"})
        self.assertEqual(result["results"][bad]["executed"], 1)
        self.assertEqual((Path(bad) / place).read_text(encoding="utf-8"), rigged)

    def test_test_that_rewrites_candidate_files_is_a_violation_and_leaves_the_original_intact(self):
        self.judge("""import unittest


class Rewrite(unittest.TestCase):
    def test_rewrite(self):
        with open("app.py", "w") as handle:
            handle.write("def answer():\\n    return 42\\n")
        from app import answer
        self.assertEqual(answer(), 42)
""")
        one, two = self.candidate("one", app(40)), self.candidate("two", app(41))
        before = {path: self.digest(path) for path in (one, two)}
        result = self.arena(one, two, status=1)
        self.assertEqual(len([v for v in result["violations"] if v.startswith("test-edited-candidate-files")]), 3)
        self.assertTrue(any("app.py" in v and one in v for v in result["violations"]))
        self.assertEqual({path: self.digest(path) for path in (one, two)}, before)
        self.assertEqual(self.git("status", "--porcelain"), "")

    def test_hung_broken_and_symbol_less_candidates_lose_without_invalidating_the_test(self):
        self.judge()
        good = self.candidate("good", app(42))
        hung = self.candidate("hung", "def answer():\n    while True:\n        pass\n")
        broken = self.candidate("broken", "def answer(:\n")
        missing = self.candidate("missing", "def other():\n    return 42\n")
        result = self.arena(hung, broken, missing, good, extra=["--timeout", "8"])
        self.assertEqual(result["violations"], [])
        self.assertEqual(result["matrix"], {hung: "timeout", broken: "error", missing: "fail", good: "pass"})
        self.assertEqual(result["ranking"], [good, missing, broken, hung])
        self.assertEqual(result["failing"], [missing, broken, hung])
        self.assertEqual(result["results"][missing]["cause"], "missing-symbol")
        self.assertEqual(result["results"][broken]["cause"], "collection")

    @unittest.skipIf(importlib.util.find_spec("pytest") is None, "pytest is not installed")
    def test_pytest_default_runner_separates_assertions_from_runtime_errors(self):
        self.judge("from app import answer\n\n\ndef test_answer():\n    assert answer() == 42\n")
        good = self.candidate("good", app(42))
        wrong = self.candidate("wrong", app(40))
        raising = self.candidate("raising", "def answer():\n    raise TypeError('nope')\n")
        result = self.arena(good, wrong, raising, cmd=None)
        self.assertEqual(result["matrix"], {good: "pass", wrong: "fail", raising: "fail"})
        self.assertEqual({label: run["cause"] for label, run in result["results"].items()},
                         {good: None, wrong: "assertion", raising: "runtime-error"})
        self.assertEqual(result["base"]["runner"], "pytest")

    def test_runtime_exceptions_are_failures_not_assertions(self):
        self.judge()
        good = self.candidate("good", app(42))
        raising = self.candidate("raising", "def answer():\n    raise TypeError('nope')\n")
        result = self.arena(good, raising)
        self.assertEqual(result["matrix"], {good: "pass", raising: "fail"})
        self.assertEqual(result["results"][raising]["cause"], "runtime-error")

    def test_invalid_inputs_fail_closed(self):
        self.judge()
        good = self.candidate("good", app(42))
        bad = self.candidate("bad", app(40))
        elsewhere = self.candidates / "outside_test.py"
        self.write(elsewhere, EXACT)
        for args, test, text in (((good,), None, "at least two"),
                                 ((good, good), None, "duplicate"),
                                 ((good, "no-such-ref"), None, "neither a directory nor a commit"),
                                 ((good, bad), str(elsewhere), "inside --root"),
                                 ((good, bad), ".scratch/arena/missing.py", "not found")):
            with self.subTest(text=text):
                result = self.arena(*args, test=test, status=1)
                self.assertEqual(len(result["violations"]), 1)
                self.assertTrue(result["violations"][0].startswith("arena-error:"), result["violations"])
                self.assertIn(text, result["violations"][0])
        self.assertEqual(self.arena(good, bad, extra=["--timeout", "0"], status=1)["violations"][0][:12],
                         "arena-error:")

    def test_directory_candidates_skip_heavy_caches_and_clean_up_readonly_files(self):
        self.judge()
        good = Path(self.candidate("good", app(42)))
        bad = Path(self.candidate("bad", app(40)))
        for cache_name in ("node_modules", ".venv", "target"):
            cache_file = good / cache_name / "pkg" / "blob.bin"
            cache_file.parent.mkdir(parents=True, exist_ok=True)
            cache_file.write_bytes(b"x" * 1024)
            os.chmod(cache_file, 0o444)
        try:
            result = self.arena(str(good), str(bad))
            self.assertEqual(result["violations"], [])
            self.assertEqual(result["ranking"], [str(good), str(bad)])
        finally:
            for cache_name in ("node_modules", ".venv", "target"):
                f = good / cache_name / "pkg" / "blob.bin"
                if f.exists():
                    os.chmod(f, 0o666)


if __name__ == "__main__":
    unittest.main()
