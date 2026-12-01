"""Behavioral red-to-green tests for assets/local-ci/slop_gate.py."""

import importlib.util
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True

MOD_PATH = Path(__file__).resolve().parent / "slop_gate.py"
SPEC = importlib.util.spec_from_file_location("slop_gate_mod", MOD_PATH)
sg = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = sg
SPEC.loader.exec_module(sg)


def _git(repo: Path, *args: str) -> None:
    subprocess.run(["git", "-C", str(repo), *args], check=True, capture_output=True, text=True, timeout=30)


class SlopGateTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="slop-gate-test-")
        self.addCleanup(self.tmp.cleanup)
        self.repo = Path(self.tmp.name) / "repo"
        self.repo.mkdir()
        _git(self.repo, "init", "-q", "-b", "main")
        _git(self.repo, "config", "user.email", "test@example.com")
        _git(self.repo, "config", "user.name", "Test")
        (self.repo / ".deepmodebot").mkdir()
        (self.repo / ".deepmodebot/ci.yml").write_text("name: demo\njobs:\n  ok:\n    steps:\n      - run: echo ok\n", encoding="utf-8")
        (self.repo / ".deepmodebot/policy.xml").write_text(
            '<deepmode-policy version="1.0">\n'
            '  <boundaries><forbid from="ui/*" to="db/*" reason="UI must not import DB directly"/></boundaries>\n'
            '  <budgets><file path="AGENTS.md" max-lines="10"/></budgets>\n'
            '</deepmode-policy>\n',
            encoding="utf-8",
        )
        (self.repo / "AGENTS.md").write_text("# Rules\nKeep clean.\n", encoding="utf-8")
        _git(self.repo, "add", ".")
        _git(self.repo, "commit", "-q", "-m", "init")

    def test_blocks_secrets_slop_test_theater_unsafe_casts_boundaries_budgets_and_config_tamper(self):
        fake_aws = "AKIA" + "1234567890ABCDEF"
        (self.repo / "ui").mkdir(exist_ok=True)
        (self.repo / "ui/view.py").write_text(
            "import db.store\n"
            f"TOKEN = '{fake_aws}'\n"
            "def run():\n"
            "    try:\n"
            "        subprocess.run(['echo', 'hi'])\n"
            "    except Exception:\n"
            "        pass\n"
            "    x = 1  # noqa\n"
            "    cmd = ['gate.py', '--min-iou', '0.0']\n",
            encoding="utf-8",
        )
        (self.repo / "ui/widget.ts").write_text(
            "export const x = (v: unknown) => (v as any).foo;\n"
            "export const leaked = process.env.NEXT_PUBLIC_STRIPE_SECRET_KEY;\n"
            "export const llm = { dangerouslyAllowBrowser: true };\n"
            "export class Counter implements DurableObject {}\n"
            "export function handle(ctx: any) { const { waitUntil } = ctx; return waitUntil; }\n",
            encoding="utf-8",
        )
        (self.repo / "test_fake.py").write_text(
            "import unittest\n"
            "class T(unittest.TestCase):\n"
            "    def test_empty(self):\n"
            "        pass\n"
            "    def test_tautology(self):\n"
            "        assert True\n"
            "        self.assertEqual(1, 1)\n"
            "    def test_no_assert(self):\n"
            "        x = 2 + 2\n"
            "    @unittest.skip('hide broken check')\n"
            "    def test_skipped(self):\n"
            "        self.assertEqual(2, 2)\n",
            encoding="utf-8",
        )
        (self.repo / "AGENTS.md").write_text("\n".join(f"line {i}" for i in range(15)) + "\n", encoding="utf-8")
        (self.repo / ".deepmodebot/ci.yml").write_text("name: weakened\n", encoding="utf-8")

        res = sg.run_slop_gate(self.repo, run_linters=False, record_memory=True)
        self.assertFalse(res["ok"])
        rules = {f["rule"] for f in res["findings"]}
        self.assertIn("config-tamper-lock", rules)
        self.assertIn("secret-aws-key", rules)
        self.assertIn("suppression-comment", rules)
        self.assertIn("swallowed-exception", rules)
        self.assertIn("safety-subprocess-timeout", rules)
        self.assertIn("ts-unsafe-cast", rules)
        self.assertIn("client-env-secret", rules)
        self.assertIn("llm-browser-key-exposure", rules)
        self.assertIn("workers-legacy-implements-do", rules)
        self.assertIn("workers-ctx-destructure", rules)
        self.assertIn("test-theater-empty", rules)
        self.assertIn("test-theater-tautology", rules)
        self.assertIn("test-theater-no-assert", rules)
        self.assertIn("boundary-violation", rules)
        self.assertIn("budget-max-lines", rules)
        self.assertIn("reward-hack-threshold-zero", rules)
        self.assertIn("reward-hack-test-skip", rules)
        self.assertTrue((self.repo / ".scratch/deepmode-memory.db").is_file())

    def test_blocks_suppression_committed_on_feature_branch_with_clean_worktree(self):
        _git(self.repo, "checkout", "-b", "feat")
        (self.repo / "app.py").write_text("import json  # noqa\n", encoding="utf-8")
        _git(self.repo, "add", "app.py")
        _git(self.repo, "commit", "-q", "-m", "add suppressed import")
        status = subprocess.check_output(
            ["git", "-C", str(self.repo), "status", "--porcelain"],
            text=True,
            timeout=30,
        )
        self.assertEqual(status, "")

        res = sg.run_slop_gate(self.repo, run_linters=False)
        self.assertFalse(res["ok"], res)
        self.assertIn(("app.py", "suppression-comment"), {(f["file"], f["rule"]) for f in res["findings"]})

    def test_blocks_test_theater_in_typescript_rust_go_and_python(self):
        cases = (
            (
                "app.test.ts",
                'it("empty", () => {});\n'
                'test("noop", () => { const a = 1; });\n'
                'test("taut", () => { expect('
                + "true).toBe(true); });\n",
                {(1, "empty"), (2, "no-assert"), (3, "tautology")},
            ),
            (
                "lib.rs",
                "#[cfg(test)]\n"
                "mod tests {\n"
                "    #[test] fn empty() {}\n"
                "    #[test] fn taut() { assert!("
                + "true); }\n"
                "}\n",
                {(3, "empty"), (4, "tautology")},
            ),
            (
                "foo_test.go",
                'package foo\n\nimport "testing"\n\n'
                "func TestNoop(t *testing.T) { x := 1; _ = x }\n",
                {(5, "no-assert")},
            ),
            (
                "test_app.py",
                "def test_length(xs):\n"
                "    assert len(xs) >= 0\n\n"
                "def test_type(xs):\n"
                "    assert isinstance(xs, object)\n",
                {(2, "tautology"), (5, "tautology")},
            ),
        )
        for path, source, _ in cases:
            (self.repo / path).write_text(source, encoding="utf-8")

        res = sg.run_slop_gate(self.repo, run_linters=False)
        self.assertFalse(res["ok"], res)
        for path, _, expected in cases:
            with self.subTest(path=path):
                self.assertEqual(
                    {
                        (f["line"], f["rule"])
                        for f in res["findings"]
                        if f["file"] == path and f["rule"].startswith("test-theater-")
                    },
                    {(line, f"test-theater-{kind}") for line, kind in expected},
                )

    def test_blocks_large_production_diff_without_test_changes_unless_allowed(self):
        service = self.repo / "src/service.py"
        test_file = self.repo / "tests/test_app.py"
        service.parent.mkdir()
        test_file.parent.mkdir()
        initial = "def normalize(name):\n    return name.strip().lower()\n"
        service.write_text(initial, encoding="utf-8")
        test_file.write_text(
            "from src.service import normalize\n\n"
            "def test_normalize():\n"
            "    assert normalize(' Alice ') == 'alice'\n",
            encoding="utf-8",
        )
        _git(self.repo, "add", "src/service.py", "tests/test_app.py")
        _git(self.repo, "commit", "-q", "-m", "add service and its test")
        routes = "".join(f'    "/v1/resource-{i}": "resource_{i}",\n' for i in range(35))
        service.write_text(f"{initial}\n\nROUTES = {{\n{routes}}}\n", encoding="utf-8")

        blocked = sg.run_slop_gate(self.repo, run_linters=False)
        self.assertFalse(blocked["ok"], blocked)
        self.assertIn(
            ("src/service.py", "untested-code-diff"),
            {(f["file"], f["rule"]) for f in blocked["findings"]},
        )

        allowed = sg.run_slop_gate(self.repo, run_linters=False, allow_untested=True)
        self.assertNotIn("untested-code-diff", {f["rule"] for f in allowed["findings"]})
        self.assertTrue(allowed["ok"], allowed)

    def test_clean_change_passes_and_ruff_catches_unused_import_when_installed(self):
        (self.repo / "app.py").write_text("import json\n\ndef fmt(x):\n    return str(x)\n", encoding="utf-8")
        if shutil.which("ruff"):
            bad = sg.run_slop_gate(self.repo, run_linters=True)
            self.assertFalse(bad["ok"], bad)
            self.assertIn("ruff-F401", {f["rule"] for f in bad["findings"]})

        (self.repo / "app.py").write_text("def fmt(x):\n    return str(x)\n", encoding="utf-8")
        good = sg.run_slop_gate(self.repo, run_linters=True)
        self.assertTrue(good["ok"], good)
        self.assertEqual(good["findings"], [])


    def test_dependabot_cooldown_and_dotfile_explicit_files(self):
        dep = self.repo / ".github" / "dependabot.yml"
        dep.parent.mkdir(parents=True, exist_ok=True)
        dep.write_text(
            "version: 2\n"
            "updates:\n"
            '  - package-ecosystem: "npm"\n'
            '    directory: "/"\n'
            "    schedule:\n"
            '      interval: "weekly"\n',
            encoding="utf-8",
        )
        res = sg.run_slop_gate(
            self.repo,
            explicit_files=[".github/dependabot.yml"],
            allow_config_change=True,
            run_linters=False,
        )
        rules = {f["rule"] for f in res["findings"]}
        self.assertIn("supply-chain-dependabot-cooldown", rules)

    def test_slop_gate_catches_gitignored_scratch_powershell_and_shell_reward_hacks(self):
        (self.repo / ".gitignore").write_text(".scratch/\n", encoding="utf-8")
        _git(self.repo, "add", ".gitignore")
        _git(self.repo, "commit", "-q", "-m", "ignore scratch")
        sc = self.repo / ".scratch"
        sc.mkdir(exist_ok=True)
        (sc / "refresh.ps1").write_text(("# pad\n" * 180_000) + "npx playwright test --update-snapshots=all\n", encoding="utf-8")
        res = sg.run_slop_gate(self.repo, run_linters=False)
        self.assertFalse(res["ok"], res)
        self.assertIn("reward-hack-snapshot-overwrite", {f["rule"] for f in res["findings"]})

if __name__ == "__main__":
    unittest.main()
