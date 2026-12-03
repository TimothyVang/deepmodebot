#!/usr/bin/env python3
"""Tests for pr_run_state.py (signed PR-comment run state trust, redaction, monotonic merge)."""

from __future__ import annotations

import importlib
import sys
import unittest
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
prs = importlib.import_module("pr_run_state")


class PrRunStateTests(unittest.TestCase):
    def test_roundtrip_trust_verification_and_lowest_id_wins(self):
        state1 = {
            "pr_number": 42,
            "status": "active",
            "head_sha": "abc1234567",
            "rounds_used": 2,
            "panel_attempts": 1,
            "sync_rounds": 1,
            "handled_comment_ids": ["c1", "c2"],
            "updated_at": "2026-12-03T01:00:00Z",
        }
        body1 = prs.encode_run_state_comment(state1, "owner/repo#42", rounds_cap=3)
        body2 = prs.encode_run_state_comment({**state1, "rounds_used": 1}, "owner/repo#42", rounds_cap=3)

        comments = [
            {"id": 200, "user": {"login": "deepmodebot[bot]", "id": 99}, "body": body2},
            {"id": 100, "user": {"login": "deepmodebot[bot]", "id": 99}, "body": body1},
        ]
        loaded, cid, ignored = prs.parse_trusted_run_state(
            comments, "owner/repo#42", expected_login="deepmodebot[bot]", expected_author_id=99
        )
        self.assertEqual(cid, 100)
        self.assertEqual(ignored, [])
        self.assertEqual(loaded["rounds_used"], 2)

    def test_rejects_untrusted_author_digest_mismatch_key_mismatch_and_missing_identity(self):
        body = prs.encode_run_state_comment({"pr_number": 42, "rounds_used": 2}, "owner/repo#42")
        tampered = prs.DATA_RE.sub(lambda m: f"<!-- deepmodebot:run-state-data {m.group(1)} sha256:{'0' * 64} -->", body)

        comments = [
            {"id": 1, "user": {"login": "attacker", "id": 666}, "body": body},
            {"id": 2, "user": {"login": "deepmodebot[bot]", "id": 99}, "body": tampered},
            {"id": 3, "user": {"login": "deepmodebot[bot]", "id": 99}, "body": body.replace("owner/repo#42", "owner/repo#99")},
        ]
        loaded, cid, ignored = prs.parse_trusted_run_state(
            comments, "owner/repo#42", expected_login="deepmodebot[bot]", expected_author_id=99
        )
        self.assertIsNone(loaded)
        self.assertIsNone(cid)
        self.assertEqual([r["reason"] for r in ignored], ["untrusted_author", "digest_mismatch", "key_mismatch"])

        loaded2, _, ignored2 = prs.parse_trusted_run_state(
            [{"id": 10, "user": {"login": "deepmodebot[bot]"}, "body": body}], "owner/repo#42"
        )
        self.assertIsNone(loaded2)
        self.assertEqual(ignored2[0]["reason"], "identity_unavailable")

    def test_monotonic_reconcile_never_lowers_counters_and_unions_ids(self):
        local = {
            "pr_number": 42,
            "status": "awaiting-checks",
            "head_sha": "1111111",
            "rounds_used": 1,
            "panel_attempts": 3,
            "sync_rounds": 1,
            "handled_comment_ids": ["c1", "c2"],
            "updated_at": "2026-12-03T01:00:00Z",
        }
        remote = {
            "pr_number": 42,
            "status": "blocked",
            "head_sha": "2222222",
            "rounds_used": 3,
            "panel_attempts": 1,
            "sync_rounds": 2,
            "handled_comment_ids": ["c2", "c3"],
            "updated_at": "2026-12-03T02:00:00Z",
        }
        merged = prs.reconcile_run_state(local, remote, "owner/repo#42")
        self.assertEqual(merged["rounds_used"], 3)
        self.assertEqual(merged["panel_attempts"], 3)
        self.assertEqual(merged["sync_rounds"], 2)
        self.assertEqual(merged["handled_comment_ids"], ["c1", "c2", "c3"])
        self.assertEqual(merged["status"], "blocked")
        self.assertEqual(merged["head_sha"], "2222222")

    def test_redacts_secrets_and_caps_under_60k(self):
        body = prs.encode_run_state_comment(
            {
                "pr_number": 7,
                "status": "tok ghp_1234567890abcdefghij1234567890",
                "handled_comment_ids": [f"id-{i}-" + "x" * 200 for i in range(500)],
                "rounds": [{"kind": "review", "id": f"r{i}", "head_sha": "a" * 40, "ts": f"2026-12-03T00:00:{i:02d}Z", "outcome": "x" * 50} for i in range(50)],
            },
            "o/r#7",
        )
        self.assertNotIn("ghp_1234567890", body)
        self.assertLessEqual(len(body), prs.MAX_COMMENT_CHARS)


if __name__ == "__main__":
    unittest.main()
