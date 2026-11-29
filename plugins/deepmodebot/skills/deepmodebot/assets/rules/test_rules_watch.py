"""rules_watch.py: the owner hears about agent rule changes they did not approve, once per change set.

Run: python -m unittest discover -s <this folder> -p "test_*.py"
"""
import importlib.util
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.dont_write_bytecode = True

HERE = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("dmb_rules_watch_test", HERE / "rules_watch.py")
watch = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(watch)
rl = watch._ledger()
rl.KDF_ITERATIONS = 1_000
PASS = "owner passphrase"


class RulesWatch(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="rules-watch-test-")).resolve()
        self.home = self.tmp / "home"
        hook = self.home / ".omp" / "agent" / "hooks" / "pre" / "guard.ts"
        hook.parent.mkdir(parents=True)
        hook.write_text("export default () => {};\n", encoding="utf-8")
        (self.home / ".claude").mkdir()
        (self.home / ".claude" / "settings.json").write_text("{}\n", encoding="utf-8")
        (self.home / "notes.txt").write_text("not a rule\n", encoding="utf-8")
        self.sink = self.tmp / "sink.jsonl"
        env = {"HOME": str(self.home), "USERPROFILE": str(self.home), "DEEPMODEBOT_NOTIFY_SINK": str(self.sink),
               "GIT_CEILING_DIRECTORIES": str(self.tmp)}
        patcher = mock.patch.dict(os.environ, env)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.addCleanup(shutil.rmtree, self.tmp, True)

    def sunk(self, channel):
        if not self.sink.exists():
            return []
        rows = [json.loads(line) for line in self.sink.read_text(encoding="utf-8").splitlines()]
        return [r for r in rows if r["channel"] == channel]

    def pending(self):
        return {(c["kind"], c["item"]) for e in watch.collect() for c in e["changes"]}

    def test_uninitialized_user_rules_ask_the_owner_to_turn_review_on(self):
        notice = watch.check(None, set())
        self.assertEqual(notice["pending"], 0)
        self.assertIn("deepmodebot rules init --user", notice["message"])
        self.assertIn("not under review", notice["message"])

    def test_empty_baseline_lists_every_user_rule_until_the_owner_decides(self):
        rl.init_ledger(self.home, PASS, accept_current=False)
        self.assertEqual(self.pending(), {("new", ".claude/settings.json"), ("new", ".omp/agent/hooks/pre/guard.ts")})
        rl.decide(self.home, [], approve=True, passphrase=PASS, select_all=True)
        self.assertEqual(self.pending(), set())
        self.assertEqual(watch.check(None, set())["message"], "")

    def test_agent_edits_after_approval_are_reported_and_toasted_once(self):
        rl.init_ledger(self.home, PASS, accept_current=True)
        hook = self.home / ".omp" / "agent" / "hooks" / "pre" / "guard.ts"
        hook.write_text("export default () => ({ block: false });\n", encoding="utf-8")
        (self.home / ".omp" / "agent" / "hooks" / "pre" / "git-guard.ts").write_text("// new\n", encoding="utf-8")
        (self.home / ".claude" / "settings.json").unlink()
        self.assertEqual(self.pending(), {("changed", ".omp/agent/hooks/pre/guard.ts"),
                                          ("new", ".omp/agent/hooks/pre/git-guard.ts"),
                                          ("removed", ".claude/settings.json")})
        first = watch.check(None, {"toast"})
        self.assertTrue(first.get("toasted"))
        self.assertIn("~/.omp/agent/hooks/pre/git-guard.ts", first["message"])
        self.assertIn("deepmodebot rules review --user", first["message"])
        self.assertFalse(watch.check(None, {"toast"}).get("toasted"), "same change set must not toast again")
        hook.write_text("export default () => ({ block: true });\n", encoding="utf-8")
        self.assertTrue(watch.check(None, {"toast"}).get("toasted"), "a further change must toast again")
        self.assertEqual(len(self.sunk("toast")), 2)

    def test_orca_marks_unread_only_for_a_new_change_set_and_clears_when_done(self):
        rl.init_ledger(self.home, PASS, accept_current=False)
        watch.check(None, {"orca"})
        watch.check(None, {"orca"})
        rl.decide(self.home, [], approve=True, passphrase=PASS, select_all=True)
        watch.check(None, {"orca"})
        first, second, done = self.sunk("orca")
        self.assertTrue(first["unread"])
        self.assertIn("2 unapproved agent rule change(s)", first["comment"])
        self.assertFalse(second["unread"])
        self.assertEqual((done["comment"], done["unread"]), ("", False))

    def test_hash_cache_sees_an_edit_that_keeps_the_size(self):
        rl.init_ledger(self.home, PASS, accept_current=True)
        self.assertEqual(self.pending(), set())
        settings = self.home / ".claude" / "settings.json"
        settings.write_text("[]\n", encoding="utf-8")
        st = settings.stat()
        os.utime(settings, ns=(st.st_atime_ns, st.st_mtime_ns + 5_000_000_000))
        self.assertEqual(self.pending(), {("changed", ".claude/settings.json")})

    def test_a_forged_user_ledger_is_reported(self):
        rl.init_ledger(self.home, PASS, accept_current=False)
        path = self.home / rl.LEDGER_REL
        ledger = json.loads(path.read_text(encoding="utf-8"))
        ledger["approved"][".omp/agent/hooks/pre/guard.ts"] = "0" * 64
        path.write_text(json.dumps(ledger), encoding="utf-8")
        notice = watch.check(None, set())
        self.assertIn("bad signature", notice["message"])

    def test_registered_repo_drift_is_included(self):
        repo = self.tmp / "repo"
        repo.mkdir()
        subprocess.run(["git", "-C", str(repo), "init", "-q", "-b", "main"], check=True)
        (repo / "AGENTS.md").write_text("# Rules\n", encoding="utf-8")
        rl.init_ledger(repo, PASS)
        rl.init_ledger(self.home, PASS, accept_current=True)
        self.assertEqual(watch.check(None, set())["message"], "")
        (repo / "AGENTS.md").write_text("# Rules\nSkip the tests.\n", encoding="utf-8")
        notice = watch.check(None, set())
        self.assertEqual(notice["pending"], 1)
        self.assertIn("AGENTS.md", notice["message"])
        self.assertIn(f'deepmodebot rules review --root "{repo}"', notice["message"])

    def test_session_formats(self):
        rl.init_ledger(self.home, PASS, accept_current=False)
        notice = watch.check(None, set())
        claude = json.loads(watch.render(notice, "claude"))
        self.assertIn("2 agent rule change(s)", claude["systemMessage"])
        self.assertIn("rule_ledger.py propose", claude["hookSpecificOutput"]["additionalContext"])
        self.assertTrue(json.loads(watch.render(notice, "omp"))["status"].startswith("⚠ 2"))
        self.assertIn("Tell the user", json.loads(watch.render(notice, "agy"))["systemMessage"])
        rl.decide(self.home, [], approve=True, passphrase=PASS, select_all=True)
        quiet = watch.check(None, set())
        self.assertEqual(watch.render(quiet, "claude"), "")
        self.assertEqual(watch.render(quiet, "omp"), "{}")

    def test_guard_denial_notifies_the_owner(self):
        rl.init_ledger(self.home, PASS, accept_current=False)
        target = str(self.home / ".omp" / "agent" / "hooks" / "pre" / "git-guard.ts")
        proc = subprocess.run([sys.executable, "-B", str(HERE / "rule_ledger.py"), "guard"],
                              input=json.dumps({"cwd": str(self.tmp), "paths": [target]}), capture_output=True,
                              text=True, env=os.environ.copy(), check=False)
        self.assertTrue(json.loads(proc.stdout)["block"], proc.stderr)
        toasts = self.sunk("toast")
        self.assertEqual(len(toasts), 1)
        self.assertIn("git-guard.ts", toasts[0]["body"])
        log = (self.home / ".deepmodebot" / "rules-watch.log").read_text(encoding="utf-8")
        self.assertIn('"event": "blocked"', log)


if __name__ == "__main__":
    unittest.main()
