"""Unit tests for assets/local-ci/local_ci.py."""

import importlib.util
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True

MOD_PATH = Path(__file__).resolve().parent / "local_ci.py"
SPEC = importlib.util.spec_from_file_location("local_ci_mod", MOD_PATH)
lci = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = lci
SPEC.loader.exec_module(lci)

SAMPLE_CI = """name: sample-ci
on: [local-edit, pre-pr]
env:
  DEMO_FLAG: "1"
jobs:
  lint:
    inputs: ["src/*.txt"]
    steps:
      - name: check flag
        run: python -B -c "import os; assert os.environ['DEMO_FLAG'] == '1'"
  unit:
    inputs: ["src/*.txt"]
    steps:
      - name: pass
        run: python -B -c "print('ok')"
  summary:
    needs: [lint, unit]
    steps:
      - name: final
        run: python -B -c "print('done')"
"""


class LocalCiTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="local-ci-test-")
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        (self.root / "src").mkdir()
        (self.root / "src/a.txt").write_text("hello", encoding="utf-8")
        (self.root / ".deepmodebot").mkdir()
        self.ci = self.root / ".deepmodebot/ci.yml"
        self.ci.write_text(SAMPLE_CI, encoding="utf-8")

    def test_dag_waves_run_and_merkle_cache_hit_and_invalidation(self):
        doc = lci.parse_yaml_lite(SAMPLE_CI)
        self.assertEqual(lci.validate_workflow(doc), [])
        self.assertEqual(lci.plan_dag(doc), [["lint", "unit"], ["summary"]])

        r1 = lci.run_workflow(self.root, self.ci, use_cache=True)
        self.assertTrue(r1["ok"], r1)
        by_id1 = {j["id"]: j["status"] for j in r1["jobs"]}
        self.assertEqual(by_id1, {"lint": "passed", "unit": "passed", "summary": "passed"})
        r2 = lci.run_workflow(self.root, self.ci, use_cache=True)
        self.assertTrue(r2["ok"])
        by_id2 = {j["id"]: j["status"] for j in r2["jobs"]}
        self.assertEqual(by_id2["lint"], "cached")
        self.assertEqual(by_id2["unit"], "cached")

        (self.root / "src/a.txt").write_text("changed", encoding="utf-8")
        r3 = lci.run_workflow(self.root, self.ci, use_cache=True)
        by_id3 = {j["id"]: j["status"] for j in r3["jobs"]}
        self.assertEqual(by_id3["lint"], "passed")

    def test_merkle_rejects_parent_traversal_inputs(self):
        with self.assertRaises(ValueError):
            lci.compute_job_merkle(self.root, "evil", {"inputs": ["../outside.txt"], "steps": [{"run": "echo hi"}]}, {})

    def test_cycle_detection_rejects_cyclic_dag(self):
        cyclic = """name: bad
jobs:
  a:
    needs: [b]
    steps:
      - name: s
        run: echo a
  b:
    needs: [a]
    steps:
      - name: s
        run: echo b
"""
        doc = lci.parse_yaml_lite(cyclic)
        errs = lci.validate_workflow(doc)
        self.assertTrue(any("cycle" in e for e in errs), errs)

    def test_continue_on_error_requires_job_or_workflow_opt_in(self):
        yaml = """name: demo
jobs:
  lint:
    steps:
      - run: python -B -c "raise SystemExit(7)"
        continue-on-error: true
"""
        self.ci.write_text(yaml, encoding="utf-8")
        blocked = lci.run_workflow(self.root, self.ci)
        self.assertFalse(blocked["ok"])
        self.assertIn("continue-on-error: true", blocked["errors"][0])
        for allowed in ("allow-soft-fail: true\n" + yaml,
                        yaml.replace("  lint:\n", "  lint:\n    allow-soft-fail: true\n")):
            self.ci.write_text(allowed, encoding="utf-8")
            result = lci.run_workflow(self.root, self.ci)
            self.assertTrue(result["ok"], result)
            self.assertEqual(result["jobs"][0]["steps"][0]["exit_code"], 7)
        self.ci.write_text(yaml.replace("error: true", 'error: "false"'), encoding="utf-8")
        self.assertFalse(lci.run_workflow(self.root, self.ci)["ok"])

    def test_zero_counts_and_masked_collection_or_build_errors(self):
        for command, output, diagnostic in (
            ("pytest -q", "collected 0 items", "executed tests: pytest."),
            ("python3.12 -B -m pytest -q", "=== no tests ran in 0.01s ===", "executed tests: pytest."),
            ("pytest || echo done", "ERROR collecting tests/test_app.py\n1 error during collection\n1 passed", "failure: pytest."),
            ("pytest -k absent", "collected 8 items / 8 deselected / 0 selected", "executed tests: pytest."),
            ("python -B -m unittest discover", "Ran 0 tests in 0.000s\n\nOK", "executed tests: unittest."),
            ("py -3 -m unittest || echo done", "ERROR: a (unittest.loader._FailedTest.a)\nRan 1 test", "failure: unittest."),
            ("node --test", "# tests 0\n# pass 0", "executed tests: node."),
            ("node --test --test-reporter=spec", "ℹ tests 2\nℹ pass 0\nℹ skipped 2", "executed tests: node."),
            ("npm test", "# tests 0\n# pass 0", "executed tests: package-manager."),
            ("pnpm --filter app run test", "No test files found, exiting with code 0", "executed tests: package-manager."),
            ("yarn test", "No tests found, exiting with code 0", "executed tests: package-manager."),
            ("npx jest --passWithNoTests", "No tests found, exiting with code 0", "executed tests: jest/vitest."),
            ("vitest run --passWithNoTests", "No test files found, exiting with code 0", "executed tests: jest/vitest."),
            ("vitest run", "Tests  1 passed (1)\nUnhandled Errors", "failure: jest/vitest."),
            ("cargo +stable test", "running 0 tests\ntest result: ok. 0 passed; 0 failed", "executed tests: cargo."),
            ("cargo test", "running 2 tests\ntest result: ok. 0 passed; 0 failed; 2 ignored", "executed tests: cargo."),
            ("cargo test || echo done", "test result: ok. 1 passed; 0 failed;\nerror: could not compile `app`", "failure: cargo."),
            ("go test ./...", "?\ta\t[no test files]\n?\tb\t[no test files]", "executed tests: go."),
            ("go -C src test ./...", "ok\ta\t0.018s [no tests to run]", "executed tests: go."),
            ("go test ./... || echo done", "ok\ta\t0.018s\nFAIL\tb [build failed]", "failure: go."),
            ("go test -json", '{"Action":"pass","Package":"a","Elapsed":0.001}', "executed tests: go."),
            ("dotnet test", "Passed! - Failed: 0, Passed: 0, Skipped: 0, Total: 0", "executed tests: dotnet."),
            ("dotnet test", "Test summary: total: 4, failed: 0, succeeded: 0, skipped: 4", "executed tests: dotnet."),
            ("mvn clean test", "[INFO] Tests run: 0, Failures: 0, Errors: 0, Skipped: 0", "executed tests: maven."),
            ("./mvnw test", "[ERROR] COMPILATION ERROR", "failure: maven."),
            ("gradle test", "> Task :test NO-SOURCE\nBUILD SUCCESSFUL", "executed tests: gradle."),
            ("./gradlew :app:test", "> Task :app:test\n0 tests completed", "executed tests: gradle."),
        ):
            with self.subTest(command=command, output=output):
                self.assertTrue((lci._test_count_failure(command, output) or "").endswith(diagnostic))

    def test_accepts_mixed_packages_and_ignores_unknown_commands(self):
        for command, output in (
            (r'"C:\repo name\venv\Scripts\pytest.exe" -q', "\x1b[32m=== 1 passed in 0.1s ===\x1b[0m"),
            ("npm test", "# tests 3\n# pass 3"),
            ("pnpm run test", "Tests: 1 passed, 1 total"),
            ("vitest run", "Tests  1 passed (1)"),
            ("cargo test", "running 0 tests\ntest result: ok. 0 passed; 0 failed;\nrunning 1 test\ntest result: ok. 1 passed; 0 failed;"),
            ("go test ./...", "?\tempty\t[no test files]\nok\tactual\t0.017s\n?\tlast\t[no test files]"),
            ("go test -json", '{"Action":"pass","Test":"TestContract","Package":"a","Elapsed":0.001}'),
            ("dotnet test", "Passed! - Failed: 0, Passed: 2, Skipped: 1, Total: 3"),
            ("mvn test", "[INFO] Tests run: 3, Failures: 0, Errors: 0, Skipped: 1"),
            ("gradle test", "> Task :old:test NO-SOURCE\nContract > roundTrip PASSED"),
            ('''python -c "print('quoted ; pytest')" && echo done''', "collected 0 items"),
            ("node fixture.js --test", "# tests 0"),
            ("custom-runner test", "no tests ran"),
        ):
            with self.subTest(command=command, output=output):
                self.assertIsNone(lci._test_count_failure(command, output))
        self.assertIn("executed tests: pytest", lci._test_count_failure("echo ready && pytest -q", "collected 0 items"))

    def test_allow_zero_tests_is_step_local_and_invalidates_cached_pass(self):
        workflow = """name: count
jobs:
  unit:
    inputs:
      - src/*.txt
    steps:
      - run: python -B -m unittest discover -s src || echo done
"""
        explicit = workflow + "        allow_zero_tests: true\n"
        self.ci.write_text(explicit, encoding="utf-8")
        self.assertTrue(lci.run_workflow(self.root, self.ci, use_cache=True)["ok"])
        self.ci.write_text(explicit.replace("true", '"true"'), encoding="utf-8")
        result = lci.run_workflow(self.root, self.ci, use_cache=True)
        self.assertFalse(result["ok"], result)
        failed = result["jobs"][0]["steps"][0]
        self.assertEqual(failed["exit_code"], 1)
        self.assertIn("executed tests: unittest", failed["tail"])
        self.assertIn("Ran 0 tests", failed["tail"])
        self.ci.write_text(explicit + "      - run: python -B -m unittest discover -s src || echo done\n", encoding="utf-8")
        result = lci.run_workflow(self.root, self.ci, use_cache=True)
        self.assertEqual([step["ok"] for step in result["jobs"][0]["steps"]], [True, False])
        self.ci.write_text(workflow, encoding="utf-8")
        (self.root / "src/test_contract.py").write_text(
            "import unittest\nfrom pathlib import Path\nclass Contract(unittest.TestCase):\n"
            "    def test_input_exists(self):\n        self.assertTrue(Path('src/a.txt').is_file())\n",
            encoding="utf-8",
        )
        self.assertTrue(lci.run_workflow(self.root, self.ci, use_cache=True)["ok"])


if __name__ == "__main__":
    unittest.main()
