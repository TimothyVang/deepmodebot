"""Unit and integration tests for spec_rubric.py (Spec-to-100 Rubric Ledger & Hook Engine)."""

from __future__ import annotations

import json
import os
import shutil
import sqlite3
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
SCRIPT = HERE / "spec_rubric.py"


def _git(cwd: Path, *args: str) -> None:
    subprocess.run(
        ["git", "-C", str(cwd), "-c", "user.name=t", "-c", "user.email=t@example.com", *args],
        check=True,
        capture_output=True,
    )


def _rm_tree(path: Path) -> None:
    for folder, _, files in os.walk(path):
        for name in files:
            try:
                os.chmod(os.path.join(folder, name), stat.S_IREAD | stat.S_IWRITE)
            except OSError:
                pass
    shutil.rmtree(path, ignore_errors=True)


class SpecRubricTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = Path(tempfile.mkdtemp(prefix="spec-rubric-test-")).resolve()
        self.repo = self.tmp / "repo"
        self.repo.mkdir()
        _git(self.repo, "init", "-q", "-b", "main")
        (self.repo / "app.py").write_text("VALUE = 1\n", encoding="utf-8")
        _git(self.repo, "add", "app.py")
        _git(self.repo, "commit", "-q", "-m", "init")
        self.env = {**os.environ, "GIT_CEILING_DIRECTORIES": str(self.tmp), "PYTHONDONTWRITEBYTECODE": "1"}

    def tearDown(self) -> None:
        _rm_tree(self.tmp)

    def run_cli(self, *args: str) -> subprocess.CompletedProcess:
        return subprocess.run(
            [sys.executable, "-B", str(SCRIPT), *args],
            capture_output=True,
            text=True,
            encoding="utf-8",
            env=self.env,
        )

    def test_init_rejects_trivial_and_reward_hack_proof_commands(self) -> None:
        for bad in (
            "S1|Bad echo|cmd:echo ok",
            "S1|Bad true|cmd:true",
            "S1|Bad exit|cmd:exit 0",
            "S1|Bad mask|cmd:pytest || true",
            "S1|Bad nocov|cmd:pytest --no-cov",
            "S1|Bad bypass|cmd:python check.py --skip-gates",
            'S1|Bad py pass|cmd:python -c "pass"',
            'S1|Bad py print|cmd:py -3 -B -c "print(\'ok\')"',
            'S1|Bad py sysexit|cmd:python3 -c "import sys; sys.exit(0)"',
            'S1|Bad node empty|cmd:node -e ""',
            'S1|Bad node log|cmd:node -e "console.log(\'ok\')"',
            'S1|Bad bash true|cmd:bash -c "true"',
            'S1|Bad nested py|cmd:sh -c "python -c pass"',
        ):
            with self.subTest(spec=bad):
                res = self.run_cli("init", "--root", str(self.repo), "--slug", "bad", "--title", "test", "--spec", bad)
                self.assertEqual(res.returncode, 2, res.stdout + res.stderr)

    def test_update_caps_wip_at_80_and_enforces_anchored_tiers_and_deltas(self) -> None:
        init_res = self.run_cli(
            "init", "--root", str(self.repo), "--slug", "demo", "--session", "sess-1", "--title", "Fix app",
            "--spec", f'S1|Value is 2|cmd:"{sys.executable}" -B -c "import app; assert app.VALUE == 2"',
            "--subcheck", "S1|c1|update constant",
            "--subcheck", "S1|c2|run verification",
            "--json",
        )
        self.assertEqual(init_res.returncode, 0, init_res.stderr)
        data = json.loads(init_res.stdout)
        self.assertFalse(data["passed"])
        self.assertEqual(data["specs"][0]["score"], 0)
        self.assertTrue((self.repo / ".scratch" / "spec-rubric" / "demo.md").is_file())

        for forbidden in ("81", "95", "100"):
            res = self.run_cli(
                "update", "--root", str(self.repo), "--slug", "demo", "--id", "S1",
                "--score", forbidden, "--gap", "pretend done", "--next", "claim done",
            )
            self.assertEqual(res.returncode, 2)
            self.assertIn("forbidden", res.stderr.lower())

        non_anchor = self.run_cli(
            "update", "--root", str(self.repo), "--slug", "demo", "--id", "S1",
            "--score", "63", "--gap", "missing edge check", "--next", "add check",
        )
        self.assertEqual(non_anchor.returncode, 2)

        short_gap = self.run_cli(
            "update", "--root", str(self.repo), "--slug", "demo", "--id", "S1",
            "--score", "50", "--gap", "wip", "--next", "finish implementation",
        )
        self.assertEqual(short_gap.returncode, 2)

        sub_upd = self.run_cli(
            "update", "--root", str(self.repo), "--slug", "demo", "--id", "S1",
            "--check", "c1=pass", "--gap", "verification command not run yet",
            "--next", "run spec_rubric.py verify --id S1", "--json",
        )
        self.assertEqual(sub_upd.returncode, 0, sub_upd.stderr)
        self.assertEqual(json.loads(sub_upd.stdout)["specs"][0]["score"], 40)

        cap_upd = self.run_cli(
            "update", "--root", str(self.repo), "--slug", "demo", "--id", "S1",
            "--score", "80", "--gap", "awaiting proof command execution",
            "--next", "run spec_rubric.py verify --id S1", "--json",
        )
        self.assertEqual(cap_upd.returncode, 0, cap_upd.stderr)
        self.assertEqual(json.loads(cap_upd.stdout)["specs"][0]["score"], 80)

    def test_verify_reaches_100_detects_staleness_and_demotes_regressions(self) -> None:
        s1_cmd = f'"{sys.executable}" -B -c "import app; assert app.VALUE == 2"'
        s2_cmd = f'"{sys.executable}" -B -c "import app; assert app.EXTRA == 9"'
        self.assertEqual(
            self.run_cli(
                "init", "--root", str(self.repo), "--slug", "two", "--session", "sess-2", "--title", "Two specs",
                "--spec", f"S1|Set VALUE=2|cmd:{s1_cmd}",
                "--spec", f"S2|Set EXTRA=9|cmd:{s2_cmd}",
            ).returncode,
            0,
        )

        fail_v = self.run_cli("verify", "--root", str(self.repo), "--slug", "two", "--id", "S1", "--json")
        self.assertEqual(fail_v.returncode, 1)
        self.assertFalse(json.loads(fail_v.stdout)["ok"])

        (self.repo / "app.py").write_text("VALUE = 2\n", encoding="utf-8")
        pass_s1 = self.run_cli("verify", "--root", str(self.repo), "--slug", "two", "--id", "S1", "--json")
        self.assertEqual(pass_s1.returncode, 0, pass_s1.stderr)
        self.assertEqual(json.loads(pass_s1.stdout)["verify"]["score"], 100)

        # Editing repo to satisfy S2 makes S1 stale until reverify-all runs!
        (self.repo / "app.py").write_text("VALUE = 2\nEXTRA = 9\n", encoding="utf-8")
        pass_s2 = self.run_cli("verify", "--root", str(self.repo), "--slug", "two", "--id", "S2", "--json")
        self.assertEqual(pass_s2.returncode, 0, pass_s2.stderr)

        stale_v = self.run_cli("verdict", "--root", str(self.repo), "--slug", "two", "--strict", "--json")
        self.assertEqual(stale_v.returncode, 1)
        stale_data = json.loads(stale_v.stdout)
        self.assertEqual(stale_data["stale_ids"], ["S1"])

        rev_ok = self.run_cli("reverify-all", "--root", str(self.repo), "--slug", "two", "--json")
        self.assertEqual(rev_ok.returncode, 0, rev_ok.stdout + rev_ok.stderr)
        self.assertTrue(json.loads(rev_ok.stdout)["ok"])

        final_v = self.run_cli("verdict", "--root", str(self.repo), "--slug", "two", "--strict", "--json")
        self.assertEqual(final_v.returncode, 0, final_v.stdout)
        self.assertEqual(json.loads(final_v.stdout)["verdict"], "SPEC_RUBRIC_100_PASSED")

        # Introduce a regression in S1 and verify reverify-all demotes S1 back below 100.
        (self.repo / "app.py").write_text("VALUE = 0\nEXTRA = 9\n", encoding="utf-8")
        rev_fail = self.run_cli("reverify-all", "--root", str(self.repo), "--slug", "two", "--json")
        self.assertEqual(rev_fail.returncode, 1)
        demoted = {s["id"]: s for s in json.loads(rev_fail.stdout)["board"]["specs"]}
        self.assertEqual(demoted["S1"]["score"], 50)
        self.assertEqual(demoted["S1"]["status"], "open")
        self.assertEqual(demoted["S2"]["score"], 100)

    def test_tampering_with_sqlite_scores_or_deleting_spec_is_detected(self) -> None:
        s1_cmd = f'"{sys.executable}" -B -c "import app; assert app.VALUE == 1"'
        self.assertEqual(
            self.run_cli(
                "init", "--root", str(self.repo), "--slug", "tamper", "--title", "Integrity test",
                "--spec", f"S1|Keep VALUE=1|cmd:{s1_cmd}",
                "--spec", f"S2|Second check|cmd:{s1_cmd}",
            ).returncode,
            0,
        )
        db_file = self.repo / ".scratch" / "spec-rubric" / "tamper.db"
        with sqlite3.connect(str(db_file)) as conn:
            conn.execute("UPDATE specs SET score = 100, status = 'verified' WHERE id = 'S1'")
            conn.commit()
        v1 = self.run_cli("verdict", "--root", str(self.repo), "--slug", "tamper", "--strict", "--json")
        self.assertEqual(v1.returncode, 1)
        self.assertIn("S1", json.loads(v1.stdout)["tampered_ids"])

        with sqlite3.connect(str(db_file)) as conn:
            conn.execute("DELETE FROM specs WHERE id = 'S2'")
            conn.commit()
        v2 = self.run_cli("verdict", "--root", str(self.repo), "--slug", "tamper", "--strict", "--json")
        self.assertEqual(v2.returncode, 1)
        self.assertFalse(json.loads(v2.stdout)["lock_ok"])

    def test_artifact_and_critic_proof_and_block_semantics(self) -> None:
        report = self.repo / "report.md"
        report.write_text("# Verified Report\nDetails here.\n", encoding="utf-8")
        self.assertEqual(
            self.run_cli(
                "init", "--root", str(self.repo), "--slug", "art", "--title", "Docs",
                "--spec", "S1|Write report|artifact:report.md",
                "--spec", "S2|Deploy prod|critic:report.md",
            ).returncode,
            0,
        )
        missing_critic = self.run_cli("verify", "--root", str(self.repo), "--slug", "art", "--id", "S1")
        self.assertEqual(missing_critic.returncode, 2)

        ok_art = self.run_cli(
            "verify", "--root", str(self.repo), "--slug", "art", "--id", "S1",
            "--critic-verdict", "approve",
            "--critic-notes", "Fresh verifier confirmed report covers all required sections accurately.",
            "--json",
        )
        self.assertEqual(ok_art.returncode, 0, ok_art.stderr)

        blk = self.run_cli(
            "block", "--root", str(self.repo), "--slug", "art", "--id", "S2",
            "--evidence", "Production deploy credentials are owner-only hard stop.",
            "--unblock", "Owner supplies credentials or runs deploy manually.",
            "--json",
        )
        self.assertEqual(blk.returncode, 0, blk.stderr)

        strict_no_block = self.run_cli("verdict", "--root", str(self.repo), "--slug", "art", "--strict", "--json")
        self.assertEqual(strict_no_block.returncode, 1)
        strict_allow_block = self.run_cli(
            "verdict", "--root", str(self.repo), "--slug", "art", "--strict", "--allow-blocked", "--json"
        )
        self.assertEqual(strict_allow_block.returncode, 0, strict_allow_block.stdout)

    def test_hook_check_pre_write_pre_ship_and_stop(self) -> None:
        # 1. Pre-write requires board when --require-board is set, except .scratch/ (non spec-rubric).
        need_board = json.loads(self.run_cli(
            "hook-check", "--root", str(self.repo), "--event", "pre-write",
            "--session", "s-hook", "--target", "app.py", "--require-board", "--strict-session", "--json",
        ).stdout)
        self.assertTrue(need_board["block"])
        self.assertIn("spec_rubric.py", need_board["reason"])

        scratch_ok = json.loads(self.run_cli(
            "hook-check", "--root", str(self.repo), "--event", "pre-write",
            "--session", "s-hook", "--target", ".scratch/tmp/plan.json", "--require-board", "--strict-session", "--json",
        ).stdout)
        self.assertFalse(scratch_ok["block"])

        tamper_deny = json.loads(self.run_cli(
            "hook-check", "--root", str(self.repo), "--event", "pre-write",
            "--session", "s-hook", "--target", ".scratch/spec-rubric/foo.db", "--json",
        ).stdout)
        self.assertTrue(tamper_deny["block"])
        self.assertIn("anti-tamper", tamper_deny["reason"])

        # 2. Initialize board -> pre-write allows app.py, while pre-ship and stop block until 100.
        s1_cmd = f'"{sys.executable}" -B -c "import app; assert app.VALUE == 1"'
        self.assertEqual(
            self.run_cli(
                "init", "--root", str(self.repo), "--slug", "hk", "--session", "s-hook", "--title", "Hook test",
                "--spec", f"S1|Check app|cmd:{s1_cmd}",
            ).returncode,
            0,
        )
        allow_write = json.loads(self.run_cli(
            "hook-check", "--root", str(self.repo), "--event", "pre-write",
            "--session", "s-hook", "--target", "app.py", "--require-board", "--strict-session", "--json",
        ).stdout)
        self.assertFalse(allow_write["block"])

        block_ship = json.loads(self.run_cli(
            "hook-check", "--root", str(self.repo), "--event", "pre-ship",
            "--session", "s-hook", "--strict-session", "--json",
        ).stdout)
        self.assertTrue(block_ship["block"])

        block_stop = json.loads(self.run_cli(
            "hook-check", "--root", str(self.repo), "--event", "stop",
            "--session", "s-hook", "--dirty", "--require-board", "--strict-session", "--json",
        ).stdout)
        self.assertTrue(block_stop["block"])
        self.assertIn("S1", block_stop["reason"])

        # 3. Verify to 100 -> pre-ship and stop allow!
        self.assertEqual(self.run_cli("verify", "--root", str(self.repo), "--slug", "hk", "--id", "S1").returncode, 0)
        allow_ship = json.loads(self.run_cli(
            "hook-check", "--root", str(self.repo), "--event", "pre-ship",
            "--session", "s-hook", "--strict-session", "--json",
        ).stdout)
        self.assertFalse(allow_ship["block"])

        allow_stop = json.loads(self.run_cli(
            "hook-check", "--root", str(self.repo), "--event", "stop",
            "--session", "s-hook", "--dirty", "--require-board", "--strict-session", "--json",
        ).stdout)
        self.assertFalse(allow_stop["block"])

    def test_dotfile_edits_and_staged_index_changes_mark_verified_specs_stale(self) -> None:
        wf = self.repo / ".github" / "workflows" / "ci.yml"
        wf.parent.mkdir(parents=True)
        wf.write_text("name: v1\n", encoding="utf-8")
        _git(self.repo, "add", ".github/workflows/ci.yml")
        _git(self.repo, "commit", "-q", "-m", "add workflow")

        # Leave dotfile already dirty when verifying S1, then mutate it again before shipping.
        wf.write_text("name: v2\n", encoding="utf-8")
        s1_cmd = f'"{sys.executable}" -B -c "import app; assert app.VALUE == 1"'
        self.assertEqual(
            self.run_cli("init", "--root", str(self.repo), "--slug", "dot", "--title", "Dotfile", "--spec", f"S1|Check|cmd:{s1_cmd}").returncode,
            0,
        )
        self.assertEqual(self.run_cli("verify", "--root", str(self.repo), "--slug", "dot", "--id", "S1").returncode, 0)
        self.assertEqual(self.run_cli("verdict", "--root", str(self.repo), "--slug", "dot", "--strict").returncode, 0)

        wf.write_text("name: v3-tampered\n", encoding="utf-8")
        stale_dot = self.run_cli("verdict", "--root", str(self.repo), "--slug", "dot", "--strict", "--json")
        self.assertEqual(stale_dot.returncode, 1)
        self.assertEqual(json.loads(stale_dot.stdout)["stale_ids"], ["S1"])

        # Reverify with both staged and unstaged changes on app.py (MM), then change only the staged blob.
        (self.repo / "app.py").write_text("VALUE = 1\n# staged v1\n", encoding="utf-8")
        _git(self.repo, "add", "app.py")
        (self.repo / "app.py").write_text("VALUE = 1\n# unstaged work\n", encoding="utf-8")
        self.assertEqual(self.run_cli("reverify-all", "--root", str(self.repo), "--slug", "dot").returncode, 0)
        self.assertEqual(self.run_cli("verdict", "--root", str(self.repo), "--slug", "dot", "--strict").returncode, 0)

        # Swap staged blob without changing working-tree bytes (status stays MM, worktree digest unchanged).
        (self.repo / "app.py").write_text("VALUE = 999\n# staged v2\n", encoding="utf-8")
        _git(self.repo, "add", "app.py")
        (self.repo / "app.py").write_text("VALUE = 1\n# unstaged work\n", encoding="utf-8")
        stale_idx = self.run_cli("verdict", "--root", str(self.repo), "--slug", "dot", "--strict", "--json")
        self.assertEqual(stale_idx.returncode, 1)
        self.assertEqual(json.loads(stale_idx.stdout)["stale_ids"], ["S1"])


if __name__ == "__main__":
    unittest.main()
