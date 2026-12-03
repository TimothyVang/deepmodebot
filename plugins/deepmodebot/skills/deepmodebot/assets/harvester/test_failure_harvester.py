#!/usr/bin/env python3
"""Tests for failure_harvester.py (cross-run clustering, lane circuit breaker, enforcement ladder)."""

from __future__ import annotations

import importlib
import json
import sqlite3
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
fh = importlib.import_module("failure_harvester")


class FailureHarvesterTests(unittest.TestCase):
    def test_circuit_breaker_pauses_on_consecutive_identical_signatures_and_resets_on_pass(self):
        events = [
            {"lane": "repo:a/b", "item": "pr:1", "ts": "2026-12-01T00:01:00Z", "status": "failed", "signature": "check:aaa"},
            {"lane": "repo:a/b", "item": "pr:2", "ts": "2026-12-01T00:02:00Z", "status": "failed", "signature": "check:aaa"},
            {"lane": "repo:a/b", "item": "pr:3", "ts": "2026-12-01T00:03:00Z", "status": "failed", "signature": "check:aaa"},
            {"lane": "repo:c/d", "item": "pr:4", "ts": "2026-12-01T00:01:00Z", "status": "failed", "signature": "check:bbb"},
            {"lane": "repo:c/d", "item": "pr:5", "ts": "2026-12-01T00:02:00Z", "status": "failed", "signature": "check:bbb"},
            {"lane": "repo:c/d", "item": "pr:6", "ts": "2026-12-01T00:03:00Z", "status": "passed", "signature": ""},
        ]
        breakers = fh.evaluate_circuit_breaker(events, threshold=3)
        self.assertTrue(breakers["repo:a/b"]["paused"])
        self.assertEqual(breakers["repo:a/b"]["streak"], 3)
        self.assertFalse(breakers["repo:c/d"]["paused"])
        self.assertEqual(breakers["repo:c/d"]["streak"], 0)

    def test_harvest_combines_loop_bot_and_studio_sources_and_emits_sim_hints(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            gdir = root / ".scratch" / "goals" / "fix-auth"
            gdir.mkdir(parents=True)
            for idx in (1, 2):
                (gdir / f"run{idx}-summary.json").write_text(
                    json.dumps({
                        "run_id": f"run{idx}",
                        "exit_code": 2,
                        "exit_reason": "iteration_cap",
                        "stage": "slop_guard",
                        "last_failure_signature": "slop_guard:1111222233334444",
                    }),
                    encoding="utf-8",
                )
            bot_state = root / "bot-state.json"
            bot_state.write_text(
                json.dumps({
                    "items": {
                        "o/r#pr:10": {"status": "blocked", "failureSignature": "slop_guard:1111222233334444", "updatedAt": "2026-12-03T01:00:00Z"}
                    },
                    "redMain": {
                        "o/r:main": {"sha": "abc1234", "failing": ["ci-test"], "since": "2026-12-03T02:00:00Z"}
                    },
                }),
                encoding="utf-8",
            )
            studio_db = root / ".deepmodebot" / "studio.db"
            studio_db.parent.mkdir(parents=True)
            conn = sqlite3.connect(str(studio_db))
            conn.execute(
                "CREATE TABLE gate_verdicts (id INTEGER PRIMARY KEY, run_id TEXT, thread_id TEXT, gate_name TEXT, ok INTEGER, exit_code INTEGER, fingerprint TEXT, output TEXT, created_at TEXT)"
            )
            conn.execute(
                "INSERT INTO gate_verdicts VALUES (1, 'r1', 't1', 'guardrails', 0, 1, 'guardrails:deadbeef', 'violation', '2026-12-03T03:00:00Z')"
            )
            conn.commit()
            conn.close()

            report = fh.harvest_all(root, bot_state=bot_state, studio_db=studio_db, threshold=2)
            self.assertEqual(report["total_events"], 5)
            top = report["clusters"]["signature"][0]
            self.assertEqual(top["key"], "slop_guard:1111222233334444")
            self.assertEqual(top["count"], 3)
            self.assertEqual(top["enforcement"]["rung"], "2_static_gate")
            self.assertIn("goal:fix-auth", report["paused_lanes"])
            self.assertGreaterEqual(len(report["sim_hints"]), 1)


if __name__ == "__main__":
    unittest.main()
