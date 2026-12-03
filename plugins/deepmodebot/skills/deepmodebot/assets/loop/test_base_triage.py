#!/usr/bin/env python3
"""Tests for base_triage.py (base-SHA caching, environment-vs-code triage, targeted flaky rerun)."""

from __future__ import annotations

import importlib
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
bt = importlib.import_module("base_triage")


def _init_repo(root: Path, files: dict[str, str]) -> str:
    subprocess.run(["git", "init", "-q", str(root)], check=True)
    subprocess.run(["git", "-C", str(root), "config", "user.email", "t@example.com"], check=True)
    subprocess.run(["git", "-C", str(root), "config", "user.name", "Test"], check=True)
    for rel, body in files.items():
        p = root / rel
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(body, encoding="utf-8")
    subprocess.run(["git", "-C", str(root), "add", "."], check=True)
    subprocess.run(["git", "-C", str(root), "commit", "-q", "-m", "base"], check=True)
    return subprocess.check_output(["git", "-C", str(root), "rev-parse", "HEAD"], text=True).strip()


class BaseTriageTests(unittest.TestCase):
    def test_extract_failing_tests_multi_runner(self):
        out = "\n".join([
            "FAILED tests/test_a.py::TestA::test_one - AssertionError",
            "FAIL: test_two (pkg.test_b.TestB)",
            "--- FAIL: TestGoCase (0.01s)",
            "test mod::rust_case ... FAILED",
        ])
        tests = bt.extract_failing_tests(out)
        self.assertIn("tests/test_a.py::TestA::test_one", tests)
        self.assertIn("pkg.test_b.TestB.test_two", tests)
        self.assertIn("TestGoCase", tests)
        self.assertIn("mod::rust_case", tests)

    def test_signature_ignores_timestamps_and_durations(self):
        s1 = bt.failure_signature("check", 1, "2026-12-01T10:00:00Z failed in 12.3ms at 0xdeadbeef")
        s2 = bt.failure_signature("check", 1, "2026-12-02T22:15:44Z failed in 99.1ms at 0x1234abcd")
        self.assertEqual(s1, s2)

    def test_environment_exit_78_short_circuits_without_base_run(self):
        with tempfile.TemporaryDirectory() as td:
            res = bt.triage_failure(Path(td), "pytest", 78, "ENVIRONMENT ERROR: loopback bind denied")
            self.assertEqual(res["classification"], "environment")
            self.assertTrue(res["skip_rework"])
            self.assertEqual(res["reason"], "exit_78_environment_error")

    def test_all_base_failures_classified_as_environment_and_cached(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _init_repo(root, {"a.txt": "hello\n"})
            calls = {"n": 0}

            def fake_runner(_cmd, _cwd, _timeout, _env):
                calls["n"] += 1
                return 1, "FAILED tests/test_base.py::test_already_broken\n"

            r1 = bt.triage_failure(
                root,
                "pytest",
                1,
                "FAILED tests/test_base.py::test_already_broken\n",
                runner=fake_runner,
            )
            self.assertEqual(r1["classification"], "environment")
            self.assertTrue(r1["skip_rework"])
            self.assertFalse(r1["baseline"]["cached"])
            self.assertEqual(calls["n"], 1)

            # Second call hits cache
            r2 = bt.triage_failure(
                root,
                "pytest",
                1,
                "FAILED tests/test_base.py::test_already_broken\n",
                runner=fake_runner,
            )
            self.assertTrue(r2["baseline"]["cached"])
            self.assertEqual(calls["n"], 1)

            # Self-healing invalidation when hosted base CI is green
            r3 = bt.triage_failure(
                root,
                "pytest",
                1,
                "FAILED tests/test_base.py::test_already_broken\n",
                base_ci_green=True,
                runner=lambda _c, _d, _t, _e: (0, "1 passed\n"),
            )
            self.assertEqual(r3["classification"], "lane_fault")
            self.assertFalse(r3["skip_rework"])

    def test_partial_overlap_drops_base_failures_and_keeps_new_tests(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _init_repo(root, {"a.txt": "hello\n"})
            head_out = (
                "FAILED tests/test_base.py::test_old_red\n"
                "FAILED tests/test_new.py::test_my_bug\n"
            )
            res = bt.triage_failure(
                root,
                "pytest",
                1,
                head_out,
                runner=lambda _c, _d, _t, _e: (1, "FAILED tests/test_base.py::test_old_red\n"),
            )
            self.assertEqual(res["classification"], "partial_overlap")
            self.assertFalse(res["skip_rework"])
            self.assertEqual(res["new_failing_tests"], ["tests/test_new.py::test_my_bug"])
            self.assertEqual(res["dropped_base_tests"], ["tests/test_base.py::test_old_red"])
            self.assertIn("test_my_bug", res["prompt_note"])
            self.assertIn("test_old_red", res["prompt_note"])

    def test_targeted_flaky_rerun_recovers_flake_and_reports_reproduced(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            out = "FAILED tests/test_flaky.py::test_race\n"
            captured = []

            def fake_pass(argv, _cwd, _t, _e):
                captured.append(argv)
                return 0, "1 passed\n"

            res_pass = bt.rerun_failing_tests(root, "pytest -q", out, argv_runner=fake_pass)
            self.assertEqual(res_pass["verdict"], "passed")
            self.assertEqual(res_pass["tests"], ["tests/test_flaky.py::test_race"])
            self.assertIn("tests/test_flaky.py::test_race", captured[0])

            res_fail = bt.rerun_failing_tests(
                root, "pytest -q", out, argv_runner=lambda _a, _c, _t, _e: (1, "FAILED\n")
            )
            self.assertEqual(res_fail["verdict"], "reproduced")

    def test_loop_exit_78_short_circuits_as_environment_and_steward_packet_emitted_on_cap(self):
        import json
        import os

        loop_py = Path(__file__).resolve().parent / "loop.py"
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _init_repo(root, {"ok.py": "x = 1\n"})
            bin_dir = root / "bin"
            bin_dir.mkdir()
            stub = bin_dir / "stub_omp.py"
            stub.write_text("import sys; sys.stdin.read()\n", encoding="utf-8")
            if os.name == "nt":
                (bin_dir / "omp.cmd").write_text(f'@"{sys.executable}" "{stub}" %*\r\n', encoding="utf-8")
            else:
                omp = bin_dir / "omp"
                omp.write_text(f'#!/bin/sh\nexec "{sys.executable}" "{stub}" "$@"\n', encoding="utf-8")
                omp.chmod(0o755)
            env = {**os.environ, "PATH": str(bin_dir) + os.pathsep + os.environ.get("PATH", "")}

            # 1. Check exiting 78 -> loop exits 7 (environment_error)
            (root / "chk78.py").write_text("import sys; print('ENVIRONMENT ERROR'); sys.exit(78)\n", encoding="utf-8")
            (root / "goals").mkdir()
            g78 = root / "goals" / "env78.md"
            g78.write_text(
                f'---\ngoal: env check\ncheck: "{sys.executable}" chk78.py\nprotect: chk78.py\nmax_iterations: 2\nmax_cost_usd: 1\n---\nPlan.\n',
                encoding="utf-8",
            )
            p1 = subprocess.run([sys.executable, "-B", str(loop_py), "run", "goals/env78.md", "--harness", "omp"], cwd=str(root), capture_output=True, text=True, env=env)
            self.assertEqual(p1.returncode, 7, p1.stdout + p1.stderr)
            s1 = json.loads((root / ".scratch" / "goals" / "env78" / "latest-summary.json").read_text(encoding="utf-8"))
            self.assertEqual(s1["exit_reason"], "environment_error")

            # 2. --steward on iteration_cap writes bounded steward packet + failure signature
            (root / "chk1.py").write_text("import sys; print('FAILED tests/test_x.py::test_boom'); sys.exit(1)\n", encoding="utf-8")
            gcap = root / "goals" / "cap.md"
            gcap.write_text(
                f'---\ngoal: cap check\ncheck: "{sys.executable}" chk1.py\nprotect: chk1.py\nmax_iterations: 1\nmax_cost_usd: 1\n---\nPlan.\n',
                encoding="utf-8",
            )
            p2 = subprocess.run([sys.executable, "-B", str(loop_py), "run", "goals/cap.md", "--harness", "omp", "--steward"], cwd=str(root), capture_output=True, text=True, env=env)
            self.assertEqual(p2.returncode, 2, p2.stdout + p2.stderr)
            s2 = json.loads((root / ".scratch" / "goals" / "cap" / "latest-summary.json").read_text(encoding="utf-8"))
            self.assertTrue(s2.get("last_failure_signature", "").startswith("check:"))
            self.assertTrue(s2.get("steward_packet"))
            pkt = json.loads((root / s2["steward_packet"]).read_text(encoding="utf-8"))
            self.assertIn("tests/test_x.py::test_boom", pkt["failing_checks"])


if __name__ == "__main__":
    unittest.main()
