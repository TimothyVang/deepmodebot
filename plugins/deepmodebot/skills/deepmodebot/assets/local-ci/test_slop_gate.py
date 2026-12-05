"""Behavioral red-to-green tests for assets/local-ci/slop_gate.py."""

import contextlib
import importlib.util
import shutil
import sqlite3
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
        db = self.repo / ".scratch/deepmode-memory.db"
        self.assertTrue(db.is_file())
        with contextlib.closing(sqlite3.connect(db)) as conn:
            keys = [row[0] for row in conn.execute("SELECT key FROM memories WHERE kind = 'gotcha'")]
        self.assertEqual(len(keys), 1)
        self.assertTrue(keys[0].startswith("slop-gotcha:"), keys)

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

    def test_empty_test_files_ignore_comments_strings_and_non_target_helpers(self):
        empty = {
            "empty.test.mjs": "",
            "fake.spec.ts": "/* it('fake', () => {}); */\nconst text = `test('fake', () => {});`;\n",
            "test_fake.py": '# def test_fake(): ...\ntext = """\nclass TestFake:\n    def test_fake(self): ...\n"""\n',
            "fake_test.go": "package demo\n/* func TestFake(t *testing.T) {} */\nvar raw = `func TestFake(t *testing.T) {}`\n",
            "tests/fake.rs": '/* outer /* nested */ #[test] fn fake() {} */\nconst RAW: &str = r##"#[test] fn fake() {}"##;\n',
        }
        controls = {
            "real.test.mjs": "import {test} from 'node:test';\nimport assert from 'node:assert/strict';\n"
                             "function checks() { assert.equal(Number('7'), 7); }\ntest('parses a digit', checks);\n",
            "test_real.py": "import unittest\nclass Contract(unittest.TestCase):\n"
                            "    def testRoundTrip(self):\n        self.assertEqual(bytes.fromhex('71'), b'q')\n",
            "real_test.go": 'package demo\nimport "testing"\n'
                            'func TestContract(t *testing.T) { if parse() != 7 { t.Fatal("parse") } }\n',
            "tests/real.rs": '#[test]\nfn contract() { assert_eq!("7".parse::<u32>().unwrap(), Ok(7)); }\n',
            "tests/helper.py": "def format_value(value):\n    return str(value)\n",
            "tests/common/mod.rs": 'pub fn fixture() -> &\'static str { "7" }\n',
        }
        for path, text in (empty | controls).items():
            destination = self.repo / path
            destination.parent.mkdir(parents=True, exist_ok=True)
            destination.write_text(text, encoding="utf-8")
        result = sg.run_slop_gate(self.repo, run_linters=False)
        self.assertEqual(
            {(f["file"], f["severity"], f["line"], f["message"]) for f in result["findings"] if f["rule"] == "empty-test-file"},
            {(path, "P1", 1, "Test file contains no test definitions.") for path in empty},
        )

    def test_empty_test_file_detects_deletion_only_changes_and_reads_index_when_staged(self):
        test = self.repo / "contract.test.mjs"
        valid = "test('parses', () => assert.equal(Number('7'), 7));\n"
        test.write_text(valid, encoding="utf-8")
        _git(self.repo, "add", test.name)
        _git(self.repo, "commit", "-qm", "add contract test")
        test.write_text("", encoding="utf-8")
        findings = sg.run_slop_gate(self.repo, run_linters=False)["findings"]
        self.assertIn((test.name, "empty-test-file"), {(f["file"], f["rule"]) for f in findings})

        _git(self.repo, "add", test.name)
        test.write_text(valid, encoding="utf-8")
        self.assertTrue(sg.run_slop_gate(self.repo, run_linters=False)["ok"])
        findings = sg.run_slop_gate(self.repo, staged=True, run_linters=False)["findings"]
        self.assertIn((test.name, "empty-test-file"), {(f["file"], f["rule"]) for f in findings})


    def test_enriches_findings_with_guardrail_prompts_and_scans_noncode_and_game_files(self):
        (self.repo / "README.md").write_text(
            "# Project\n\nGuaranteed 100% bug-free forever. Roadmap: [TBD].\n",
            encoding="utf-8",
        )
        (self.repo / "player.gd").write_text(
            "@warning_ignore('unused_parameter')\nextends Node\nfunc _process(_d): pass\n",
            encoding="utf-8",
        )
        gdir = self.repo / ".deepmodebot" / "guardrails"
        gdir.mkdir(parents=True, exist_ok=True)
        (gdir / "ban-legacy-api.md").write_text(
            "---\n"
            "id: CUSTOM-API\n"
            "severity: P1\n"
            "surface: code\n"
            "globs: **/*.py\n"
            "pattern: legacy_connect\\(\n"
            "---\n"
            "- MUST DO: Use `connect_v2()` instead of `legacy_connect()`.\n",
            encoding="utf-8",
        )
        (self.repo / "client.py").write_text("def open_db():\n    return legacy_connect()\n", encoding="utf-8")

        res = sg.run_slop_gate(self.repo, allow_config_change=True, allow_untested=True, run_linters=False)
        self.assertFalse(res["ok"])
        gids = {f.get("guardrail_id") for f in res["findings"]}
        self.assertTrue({"AI001", "AI081", "AI095", "AI096", "CUSTOM-API"}.issubset(gids), gids)
        self.assertIn("<guardrail-directives>", res["guardrail_prompt"])
        self.assertIn("connect_v2()", res["guardrail_prompt"])

        tamper = sg.run_slop_gate(self.repo, allow_config_change=False, allow_untested=True, run_linters=False)
        self.assertIn((".deepmodebot/guardrails/ban-legacy-api.md", "config-tamper-lock"), {(f["file"], f["rule"]) for f in tamper["findings"]})

        (self.repo / "README.md").write_text("# Project\n\nStaged [TBD] item.\n", encoding="utf-8")
        _git(self.repo, "add", "README.md")
        (self.repo / "README.md").write_text("# Project\n\nClean unstaged text.\n", encoding="utf-8")
        staged_res = sg.run_slop_gate(self.repo, staged=True, allow_config_change=True, allow_untested=True, run_linters=False)
        self.assertIn(("README.md", "AI081"), {(f["file"], f.get("guardrail_id")) for f in staged_res["findings"]})

    def test_code_quality_blocks_trivial_wrappers_and_unacked_regressions_until_acked_or_disabled(self):
        cq_script = Path(__file__).resolve().parent.parent / "code-quality" / "code_quality.py"
        svc = self.repo / "svc.py"
        svc.write_text("def handle(x):\n    if x > 0:\n        return x\n    return 0\n", encoding="utf-8")
        _git(self.repo, "add", "svc.py")
        _git(self.repo, "commit", "-q", "-m", "add svc")

        # Newly added trivial pass-through wrapper fails P1.
        svc.write_text(
            "def handle(x):\n    if x > 0:\n        return x\n    return 0\n\n"
            "def handle_wrapper(x):\n    return handle(x)\n",
            encoding="utf-8",
        )
        wrap_res = sg.run_slop_gate(self.repo, allow_untested=True, run_linters=False)
        self.assertFalse(wrap_res["ok"], wrap_res)
        self.assertIn(("svc.py", "code-quality-trivial-wrapper"), {(f["file"], f["rule"]) for f in wrap_res["findings"]})

        # Severe complexity regression fails P1 until justified via code_quality.py ack.
        svc.write_text(
            "def handle(x, a, b, c):\n"
            "    if x > 0:\n        if a:\n            if b:\n                if c:\n"
            "                    return 1\n                else:\n                    return 2\n"
            "    return 0\n",
            encoding="utf-8",
        )
        reg_res = sg.run_slop_gate(self.repo, allow_untested=True, run_linters=False)
        self.assertFalse(reg_res["ok"], reg_res)
        self.assertIn(("svc.py", "code-quality-regression"), {(f["file"], f["rule"]) for f in reg_res["findings"]})

        subprocess.run(
            [sys.executable, "-B", str(cq_script), "ack", "--root", str(self.repo), "--fn", "svc.py::handle",
             "--reason", "Inline protocol dispatch keeps zero-allocation parser transitions intact"],
            check=True, capture_output=True, text=True,
        )
        acked_res = sg.run_slop_gate(self.repo, allow_untested=True, run_linters=False)
        self.assertTrue(acked_res["ok"], acked_res)

        # Explicit opt-out in .deepmodebot.json disables code-quality enforcement cleanly.
        (self.repo / ".deepmodebot.json").write_text('{"codeQuality": false}\n', encoding="utf-8")
        svc.write_text(
            "def handle(x):\n    if x > 0:\n        return x\n    return 0\n\n"
            "def handle_wrapper(x):\n    return handle(x)\n",
            encoding="utf-8",
        )
        off_res = sg.run_slop_gate(self.repo, allow_untested=True, run_linters=False)
        self.assertNotIn("code-quality-trivial-wrapper", {f["rule"] for f in off_res["findings"]})

if __name__ == "__main__":
    unittest.main()
