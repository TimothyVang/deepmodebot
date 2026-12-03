"""Unit tests for assets/setup/project_setup.py."""

import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.dont_write_bytecode = True

MOD_PATH = Path(__file__).resolve().parent / "project_setup.py"
SPEC = importlib.util.spec_from_file_location("project_setup_mod", MOD_PATH)
ps = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = ps
SPEC.loader.exec_module(ps)


class ProjectSetupTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="dmb-setup-test-")
        self.addCleanup(self.tmp.cleanup)
        # Rule approval registers repos under the home folder: keep that out of the real one.
        env = mock.patch.dict(os.environ, {"GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
                                           "HOME": self.tmp.name, "USERPROFILE": self.tmp.name})
        env.start()
        self.addCleanup(env.stop)
        self.repo = Path(self.tmp.name) / "demo"
        self.repo.mkdir()
        subprocess.run(["git", "init", "-q", "-b", "main"], cwd=self.repo, check=True)
        (self.repo / "package.json").write_text(
            json.dumps({"name": "demo", "scripts": {"test": "node -e \"console.log('ok')\""}}),
            encoding="utf-8",
        )

    def test_bootstrap_creates_ci_policy_memory_and_agents_claude_idempotently(self):
        before = ps.check_setup(self.repo)
        self.assertFalse(before["initialized"])
        self.assertIn(".deepmodebot/ci.yml", before["missing"])

        res1 = ps.bootstrap_project(self.repo)
        self.assertTrue(res1["ok"])
        self.assertTrue((self.repo / ".deepmodebot/ci.yml").is_file())
        self.assertTrue((self.repo / ".deepmodebot/policy.xml").is_file())
        self.assertTrue((self.repo / ".scratch/deepmode-memory.db").is_file())
        self.assertEqual(json.loads((self.repo / ".deepmodebot/sim.json").read_text(encoding="utf-8"))["problems"], [])
        policy_txt = (self.repo / ".deepmodebot/policy.xml").read_text(encoding="utf-8")
        self.assertIn('<sim required="true"', policy_txt)
        self.assertIn('<agentic-loop required="true"', policy_txt)
        agents = (self.repo / "AGENTS.md").read_text(encoding="utf-8")
        claude = (self.repo / "CLAUDE.md").read_text(encoding="utf-8")
        self.assertIn(".deepmodebot/ci.yml", agents)
        self.assertIn(".deepmodebot/policy.xml", agents)
        self.assertIn("deepmode-memory.db", agents)
        self.assertIn("@AGENTS.md", claude)

        after = ps.check_setup(self.repo)
        self.assertTrue(after["initialized"], after)
        res2 = ps.bootstrap_project(self.repo)
        self.assertEqual(res2["actions"], [])

        res3 = ps.bootstrap_project(self.repo, with_dependabot=True)
        self.assertIn("created .github/dependabot.yml", res3["actions"])
        dep = (self.repo / ".github/dependabot.yml").read_text(encoding="utf-8")
        self.assertIn('package-ecosystem: "npm"', dep)
        self.assertIn("default-days: 7", dep)

        res4 = ps.bootstrap_project(self.repo, install_hooks=True)
        self.assertIn("installed .git/hooks/pre-commit", res4["actions"])
        hook = (self.repo / ".git/hooks/pre-commit").read_text(encoding="utf-8")
        self.assertIn("deepmodebot:slop-gate", hook)

    def test_hooks_are_not_written_where_core_hooks_path_makes_git_skip_them(self):
        subprocess.run(["git", "config", "core.hooksPath", ".githooks"], cwd=self.repo, check=True)
        res = ps.bootstrap_project(self.repo, install_hooks=True)
        note = next(a for a in res["actions"] if "pre-commit" in a)
        self.assertIn("core.hooksPath=.githooks", note)
        self.assertIn("rule_ledger.py check --root . --staged", note)
        self.assertFalse((self.repo / ".git/hooks/pre-commit").exists())

    def test_with_owner_rule_approval_on_managed_rule_files_are_proposed_not_written(self):
        rl = ps._load("dmb_rule_ledger", "rules/rule_ledger.py")
        (self.repo / "AGENTS.md").write_text("# Team rules\n- Small PRs.\n", encoding="utf-8")
        rl.init_ledger(self.repo)
        res = ps.bootstrap_project(self.repo)
        self.assertEqual((self.repo / "AGENTS.md").read_text(encoding="utf-8"), "# Team rules\n- Small PRs.\n")
        self.assertFalse((self.repo / ".deepmodebot/policy.xml").exists())
        agents_mod = ps._load("dmb_agents_md", "agents-md/agents_md.py")
        expected = [".deepmodebot/policy.xml", *agents_mod.planned(str(self.repo), overwrite=False)]
        proposed = [a for a in res["actions"] if a.startswith("proposed ")]
        self.assertEqual([a.split()[1] for a in proposed], expected)
        self.assertCountEqual([p["item"] for p in rl.load_proposals(self.repo)], expected)

    def test_generated_bootstrap_ci_requires_wired_behavioral_tests(self):
        ci = self.repo / ".deepmodebot/ci.yml"
        ci.parent.mkdir()
        ci.write_text(ps._synthesize_ci_yml("demo", {}), encoding="utf-8")
        command = [sys.executable, "-B", str(ps.ASSETS_DIR / "local-ci/local_ci.py"),
                   "run", "--root", str(self.repo), "--job", "verify-tests", "--json"]
        (self.repo / "vendor").mkdir()
        (self.repo / "vendor/ignored.py").write_text("x = 1\n", encoding="utf-8")
        blank = subprocess.run(command, capture_output=True, text=True, timeout=15)
        self.assertEqual(blank.returncode, 0, blank.stdout + blank.stderr)

        (self.repo / "app.py").write_text("x = 1\n", encoding="utf-8")
        blocked = subprocess.run(command, capture_output=True, text=True, timeout=15)
        self.assertEqual(blocked.returncode, 1, blocked.stdout + blocked.stderr)
        step = json.loads(blocked.stdout)["jobs"][0]["steps"][0]
        self.assertIn("source code but no test files", step["tail"])
        self.assertIn(".deepmodebot/ci.yml", step["tail"])

        (self.repo / "test_app.py").write_text("from app import x\n\ndef test_default():\n    assert x == 1\n", encoding="utf-8")
        unwired = subprocess.run(command, capture_output=True, text=True, timeout=15)
        self.assertEqual(unwired.returncode, 1, unwired.stdout + unwired.stderr)
        self.assertIn("no test command is configured", unwired.stdout)

    def test_frontend_repo_wires_ui_gate_into_ci_and_pre_commit_hook(self):
        (self.repo / "index.html").write_text("<!doctype html><html lang='en'><head><meta name='viewport' content='width=device-width'></head><body><h1>Hi</h1></body></html>\n", encoding="utf-8")
        res = ps.bootstrap_project(self.repo, install_hooks=True)
        self.assertTrue(res["ok"])
        ci_text = (self.repo / ".deepmodebot/ci.yml").read_text(encoding="utf-8")
        self.assertIn("ui-gate:", ci_text)
        self.assertIn("skills", ci_text)
        self.assertIn("ui_audit.py", ci_text)
        self.assertIn("needs: [tests, anti-slop, ui-gate]", ci_text)
        hook_text = (self.repo / ".git/hooks/pre-commit").read_text(encoding="utf-8")
        self.assertIn("ui_check()", hook_text)
        self.assertIn("skills/frontend-ui/scripts/ui_audit.py", hook_text)


if __name__ == "__main__":
    unittest.main()
