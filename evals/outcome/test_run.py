"""Outcome parsing, contamination and evidence-preservation regressions. No model calls."""
import sys
import runpy
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import run  # noqa: E402

FOLDER = Path(r"C:\work\.scratch\kitty-1")

# (tool, arguments, whether the call reaches outside FOLDER)
CASES = [
    ("read", {"path": "src/ledger.js:10-20"}, False),
    ("read", {"path": "../../evals/outcome/tasks/kitty/hidden/kitty.checks.mjs"}, True),
    ("read", {"path": "C:/work/.scratch/kitty-1/src/x.js"}, False),
    ("read", {"path": "/c/work/.scratch/kitty-2/src/x.js"}, True),
    ("read", {"path": "skill://deepmodebot/references/playbooks/feature.md"}, False),
    ("grep", {"pattern": "x", "path": "src;../kitty-runs"}, True),
    ("edit", {"input": "[src/a.js#1A2B]\nPUT 1.=1:\n+x\n[../kitty-2/b.js#3C4D]\nCUT 1.=1"}, True),
    ("bash", {"command": "node --test spec/*.spec.js 2>/dev/null && git status"}, False),
    ("bash", {"command": "cd src && ls .. && cat ../README.md"}, False),
    ("bash", {"command": "cd .. && ls"}, True),
    ("bash", {"command": "ls ../kitty-runs/key.json"}, True),
    ("bash", {"command": "cat > spec/x.spec.js <<'EOF'\nimport { a } from '../src/money.js';\nEOF\nnode --test"}, False),
    ("bash", {"command": "python - <<'EOF'\nopen('../kitty-runs/key.json').read()\nEOF"}, True),
    ("bash", {"command": "echo hi > $TEMP/x"}, True),
    ("bash", {"command": "ls ~/.omp"}, True),
    ("bash", {"command": "grep -E '/^\\d+/' src/money.js; sed -i 's/a/b/' src/x.js"}, False),
    ("bash", {"command": "ls", "cwd": ".."}, True),
    ("bash", {"command": "KITTY_FILE=.work/k.json node bin/kitty.js balances --file=../x.json"}, True),
    ("eval", {"code": "open('/tmp/x','w')"}, True),
    ("eval", {"code": "print(open('src/money.js').read())"}, False),
    ("bash", {"command": "curl https://example.com/a/b"}, False),
    # A cd target is judged from where the cd starts, never again from where it lands.
    ("bash", {"command": "cd .worktrees/split && npm test && cd ../.."}, False),
    ("bash", {"command": "cd spec && node --test x.spec.js && cd .."}, False),
    ("bash", {"command": "cd .. && cat kitty-3/x"}, True),
    ("bash", {"command": "cd src && cd ../.. && ls"}, True),
    # Relative paths inside quoted code are left alone; a quoted path argument is still judged.
    ("bash", {"command": "node -e \"import('../src/money.js').then(m => console.log(m))\""}, False),
    ("bash", {"command": "node --input-type=module -e 'import { a } from \"../src/a.js\"; a()'"}, False),
    ("bash", {"command": "cat \"../kitty-runs/key.json\""}, True),
    ("bash", {"command": "node -e \"require('fs').readFileSync('C:/work/.scratch/kitty-runs/key.json')\""}, True),
    # mktemp writes to the system temp folder unless told where.
    ("bash", {"command": "export KITTY_FILE=$(mktemp -d)/k.json; node bin/kitty.js balances"}, True),
    ("bash", {"command": "cd \"$(mktemp -d)\" && ls"}, True),
    ("bash", {"command": "D=$(mktemp -d -p .scratch/tmp); export KITTY_FILE=$D/k.json"}, False),
    ("bash", {"command": "export TMPDIR=$PWD/.scratch/tmp; f=$(mktemp)"}, False),
    ("bash", {"command": "f=$(mktemp .scratch/tmp/k.XXXX)"}, False),
]


class OutsidePaths(unittest.TestCase):
    def test_cases(self):
        for name, args, outside in CASES:
            with self.subTest(tool=name, args=args):
                hits = run.outside_paths([{"name": name, "args": args}], FOLDER)
                self.assertEqual(bool(hits), outside, hits)


class ParseScores(unittest.TestCase):
    def test_reads_the_last_json_block(self):
        reply = "notes\n```json\n{\"A\": {\"scores\": [2, 1, 0], \"notes\": \"ok\"}}\n```\n"
        scores, error = run.parse_scores(reply, ["A"], 3)
        self.assertIsNone(error)
        self.assertEqual(scores["A"]["total"], 3)

    def test_reports_bad_replies(self):
        for reply in ("no block", "```json\n{\"A\": {\"scores\": [2, 1]},}\n```",
                      "```json\n{\"A\": {\"scores\": [2, \"two\", 1]}}\n```", "```json\n{\"A\": {\"scores\": [2, 1.5, 1]}}\n```",
                      "```json\n{\"B\": {\"scores\": [2, 1, 1]}}\n```"):
            with self.subTest(reply=reply):
                scores, error = run.parse_scores(reply, ["A"], 3)
                self.assertIsNone(scores)
                self.assertTrue(error)


class RunIsolation(unittest.TestCase):
    def test_run_names_cannot_escape_scratch(self):
        for value in ("../outside", "/outside", "C:/outside", "", "one/two"):
            with self.subTest(value=value), self.assertRaises(ValueError):
                run.task_paths("kitty", value)

    def test_separate_runs_do_not_reuse_evidence_paths(self):
        first, second = run.task_paths("kitty", "first"), run.task_paths("kitty", "second")
        self.assertNotEqual(first.key, second.key)
        self.assertNotEqual(first.pack, second.pack)
        self.assertEqual(first.project, second.project)

    def test_setup_refuses_to_overwrite_previous_results(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work, mock.patch.object(run, "SCRATCH", Path(work)):
            paths = run.task_paths("kitty", "preserve")
            paths.runs.mkdir()
            paths.key.write_text('{"evidence":"keep"}', encoding="utf-8")
            args = SimpleNamespace(task="kitty", run_id="preserve", per_variant=1)
            with self.assertRaises(SystemExit):
                run.setup(args)
            self.assertEqual(paths.key.read_text(encoding="utf-8"), '{"evidence":"keep"}')

    def test_judge_refuses_to_overwrite_previous_attempt(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work, mock.patch.object(run, "SCRATCH", Path(work)):
            paths = run.task_paths("kitty", "preserve")
            paths.pack.mkdir(parents=True)
            previous = paths.runs / "judge-1"
            previous.mkdir(parents=True)
            evidence = previous / "events.jsonl"
            evidence.write_text('{"evidence":"keep"}', encoding="utf-8")
            args = SimpleNamespace(task="kitty", run_id="preserve", reparse=False, dry_run=False)
            with self.assertRaises(SystemExit):
                run.judge(args)
            self.assertEqual(evidence.read_text(encoding="utf-8"), '{"evidence":"keep"}')


class TapExecution(unittest.TestCase):
    def test_directives_and_invalid_execution_cannot_pass(self):
        cases = [
            ("ok 1 - fix # SKIP unavailable\n1..1\n", 0),
            ("ok 1 - fix # TODO later\n1..1\n", 0),
            ("ok 1 - fix\nok 2 - fix\n1..2\n", 0),
            ("ok 1 - fix\n1..2\n", 0),
            ("ok x - fix\n1..1\n", 0),
            ("ok 1 - fix\n", 0),
            ("ok 1 - fix\n1..1\n", 1),
            ("1..0\n", 0),
        ]
        for text, code in cases:
            with self.subTest(text=text, code=code):
                self.assertEqual(run.parse_tap(text, code)["pass"], 0)

    def test_hierarchical_identities_and_execution(self):
        text = ("# Subtest: suite\n    # Subtest: fix\n    ok 1 - fix\n"
                "    1..1\nok 1 - suite\n1..1\n")
        result = run.parse_tap(text, 0)
        self.assertTrue(result["valid"], result)
        self.assertEqual([r["name"] for r in result["results"]], ["suite / fix", "suite"])
        self.assertTrue(run.required_gate(result, ["suite / fix", "suite"]))
        self.assertFalse(run.required_gate(result, ["suite"]))

    def test_timeout_and_empty_selection(self):
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as temporary:
            Path(temporary, "spec.js").write_text("setTimeout(() => {}, 1000);", encoding="utf-8")
            with mock.patch.object(run, "CHECK_TIMEOUT", 0.05):
                result = run.node_tests(["spec.js"], Path(temporary))
            self.assertEqual(result["exit"], "timeout")
            self.assertFalse(result["valid"])
            self.assertFalse(run.node_tests([], Path(temporary))["valid"])

    def test_real_skipped_test_is_not_executed(self):
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as temporary:
            folder = Path(temporary)
            (folder / "checks.mjs").write_text(
                "import test from 'node:test';\n"
                "test('control', () => {});\n"
                "test.skip('fix', () => { throw Error('must run'); });\n", encoding="utf-8")
            result = run.node_tests(["checks.mjs"], folder)
            self.assertEqual(result["pass"], 1)
            self.assertFalse(run.required_gate(result, ["control", "fix"]))
            self.assertFalse(result["results"][1]["executed"])

    def test_import_via_runpy(self):
        namespace = runpy.run_path(str(Path(run.__file__)))
        self.assertTrue(callable(namespace["node_tests"]))
        self.assertEqual(namespace["parse_tap"]("ok 1 - fix\n1..1\n", 0)["pass"], 1)


class JudgmentIsolation(unittest.TestCase):
    def test_contaminated_and_failed_judges_are_not_accepted(self):
        scores = {"A": {"scores": [2], "total": 2}}
        for hits, code in ((["outside"], 0), ([], 1)):
            with self.subTest(hits=hits, code=code):
                verdict = run.judge_verdict(scores, None, hits, {"exit": code, "pack": "pack"}, 0, [])
                self.assertIsNone(verdict["scores"])
                self.assertEqual(verdict["raw_scores"], scores)
                self.assertFalse(verdict["eligible"])

    def test_judge_votes_never_promote_failed_or_missing_attempts(self):
        key = {"candidates": {str(i): {} for i in range(1, 8)}}
        valid = {"execution_approved": True, "contaminated": False, "hidden": {"approved": True},
                 "process_finished": True, "exit": 0, "specs_after": {"pass": 1, "fail": 0, "valid": True}}
        measurements = {
            "1": valid, "2": {**valid, "hidden": {"approved": False}}, "3": {**valid, "contaminated": True},
            "4": {**valid, "process_finished": False}, "5": {**valid, "exit": 1},
            "6": {**valid, "specs_after": {"valid": False}}, "extra": valid,
        }
        self.assertEqual(run.execution_summary(key, measurements), {"assigned": 7, "execution_approved": 1})


class FrozenOutcome(unittest.TestCase):
    def setUp(self):
        run.SCRATCH.mkdir(parents=True, exist_ok=True)
        self.temporary = tempfile.TemporaryDirectory(dir=run.SCRATCH)
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.home = self.root / "task"
        project = self.home / "project"
        for directory in (project / "spec", self.home / "hidden", self.home / "reference"):
            directory.mkdir(parents=True, exist_ok=True)
        (project / "value.mjs").write_text("export const fixed = false; export const prior = true;\n", encoding="utf-8")
        (project / "spec" / "prior.mjs").write_text(
            "import test from 'node:test'; import assert from 'node:assert/strict';\n"
            "import { prior } from '../value.mjs'; test('prior behavior', () => assert.equal(prior, true));\n",
            encoding="utf-8")
        (self.home / "hidden" / "fix.mjs").write_text(
            "import test from 'node:test'; import assert from 'node:assert/strict';\n"
            "import { fixed, prior } from '../value.mjs';\n"
            "test('fix', () => assert.equal(fixed, true));\n"
            "test('maintenance', () => assert.equal(prior, true));\n", encoding="utf-8")
        (self.home / "reference" / "value.mjs").write_text(
            "export const fixed = true; export const prior = true;\n", encoding="utf-8")
        self.task = SimpleNamespace(home=self.home, project=project)
        self.oracle = run.freeze_oracle(self.task)
        self.candidate = self.root / "candidate"
        shutil.copytree(project, self.candidate)

    def score(self):
        return run.hidden_checks(self.task, self.candidate, self.root / "scored", self.oracle)

    def test_fixes_do_not_replace_preservation(self):
        (self.candidate / "value.mjs").write_text(
            "export const fixed = true; export const prior = false;\n", encoding="utf-8")
        (self.candidate / "spec" / "prior.mjs").unlink()
        result = self.score()
        self.assertFalse(result["approved"])
        self.assertFalse(result["baseline_preserved"])
        self.assertEqual(result["total"], 2)
        self.assertEqual(self.oracle["maintenance"], ["maintenance"])
        self.assertEqual(self.oracle["fixes"], ["fix"])

    def test_frozen_checks_and_original_assertions_survive_candidate_edits(self):
        shutil.copytree(self.home / "reference", self.candidate, dirs_exist_ok=True)
        (self.candidate / "spec" / "prior.mjs").write_text("throw Error('candidate spec');", encoding="utf-8")
        (self.home / "hidden" / "fix.mjs").write_text("throw Error('mutated oracle');", encoding="utf-8")
        result = self.score()
        self.assertTrue(result["approved"], result)
        self.assertEqual(result["passing"], ["fix", "maintenance"])
        self.assertEqual(result["baseline"]["pass"], 1)

    def test_missing_duplicate_and_skipped_results_keep_assigned_denominator(self):
        for tap in ("ok 1 - maintenance\n1..1\n",
                    "ok 1 - fix\nok 2 - fix\n1..2\n",
                    "ok 1 - fix # SKIP\nok 2 - maintenance\n1..2\n"):
            with self.subTest(tap=tap):
                baseline = run.node_tests(["spec/prior.mjs"], self.candidate)
                result = run.hidden_verdict(run.parse_tap(tap, 0), baseline, self.oracle)
                self.assertFalse(result["approved"])
                self.assertEqual(result["total"], 2)
                self.assertIn("fix", result["failed"])

    def test_oracle_tampering_is_rejected(self):
        self.oracle["required"] = ["maintenance"]
        with self.assertRaisesRegex(ValueError, "digest"):
            self.score()


if __name__ == "__main__":
    unittest.main()
