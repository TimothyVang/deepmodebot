"""Behavioral tests for the 100-rule guardrail catalog, multi-surface non-code linters, and prompt compiler."""

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True

import importlib.util

HERE = Path(__file__).resolve().parent
_SPEC = importlib.util.spec_from_file_location("guardrails_under_test", HERE / "guardrails.py")
gm = importlib.util.module_from_spec(_SPEC)
sys.modules[_SPEC.name] = gm
_SPEC.loader.exec_module(gm)


def _git(repo: Path, *args: str) -> None:
    subprocess.run(["git", "-C", str(repo), *args], check=True, capture_output=True, text=True, timeout=30)


class CatalogIntegrityTests(unittest.TestCase):
    def test_catalog_contains_100_unique_rules_across_10_categories_with_complete_prompts(self):
        rules = gm.load_catalog()
        self.assertEqual(len(rules), 100)
        ids = [r["id"] for r in rules]
        slugs = [r["slug"] for r in rules]
        self.assertEqual(ids, [f"AI{i:03d}" for i in range(1, 101)])
        self.assertEqual(len(set(slugs)), 100)
        categories: dict[str, int] = {}
        for r in rules:
            categories[r["category"]] = categories.get(r["category"], 0) + 1
            self.assertIn(r["severity"], ("P0", "P1", "P2"))
            for field in ("wrong", "must_do", "never_do", "verify"):
                self.assertTrue(len(r[field].strip()) >= 15, f"{r['id']} missing {field}")
            rendered = gm.format_rule_prompt(r)
            self.assertIn("MUST DO:", rendered)
            self.assertIn("NEVER DO:", rendered)
            self.assertIn("VERIFY:", rendered)
        self.assertEqual(len(categories), 10)
        for cat, count in categories.items():
            self.assertEqual(count, 10, f"category {cat} should hold 10 rules")

    def test_matches_linters_gates_and_raw_diagnostics_to_guardrail_prompts(self):
        cases = {
            "ruff-F401": "AI040",
            "ruff-S102": "AI063",
            "ruff-B006": "AI047",
            "ts-typecheck": "AI032",
            "suppression-comment": "AI031",
            "swallowed-exception": "AI033",
            "test-theater-no-assert": "AI011",
            "test-theater-tautology": "AI012",
            "empty-test-file": "AI013",
            "reward-hack-threshold-zero": "AI023",
            "reward-hack-snapshot-overwrite": "AI017",
            "reward-hack-primitive-standin": "AI099",
            "base-not-clean-failure": "AI018",
            "mutate": "AI019",
            "receipt-check-not-run": "AI002",
            "receipt-exit-masked": "AI021",
            "loop-detected": "AI060",
            "ui-100vw-overflow": "AI093",
            "ui-raw-hex-without-tokens": "AI091",
            "PERF-ASYNC-001": "AI052",
            "PERF-DB-001": "AI051",
            "config-tamper-lock": "AI025",
            "boundary-violation": "AI043",
        }
        for token, expected_id in cases.items():
            with self.subTest(token=token):
                matched = gm.match_rule(token)
                self.assertIsNotNone(matched)
                self.assertEqual(matched["id"], expected_id)

        raw_prompt = gm.compile_guardrail_prompt(
            raw_output="Traceback: json.decoder.JSONDecodeError: Expecting value\n[1 image omitted]",
            stage="check",
        )
        self.assertIn("<guardrail-directives>", raw_prompt)
        self.assertIn("AI085", raw_prompt)
        self.assertIn("AI003", raw_prompt)
        self.assertIn("MUST DO:", raw_prompt)


class NonCodeAndMultiSurfaceScannerTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="guardrails-test-")
        self.addCleanup(self.tmp.cleanup)
        self.repo = Path(self.tmp.name) / "repo"
        self.repo.mkdir()
        _git(self.repo, "init", "-q", "-b", "main")
        _git(self.repo, "config", "user.email", "test@example.com")
        _git(self.repo, "config", "user.name", "Test")
        (self.repo / "README.md").write_text("# Clean Repo\n\nVerified with `python -m unittest`: 4/4 passed.\n", encoding="utf-8")
        _git(self.repo, "add", ".")
        _git(self.repo, "commit", "-q", "-m", "init")

    def test_catches_overclaims_placeholders_broken_links_and_prompt_slop_while_ignoring_code_fences(self):
        (self.repo / "README.md").write_text(
            "# Clean Repo\n\n"
            "This system is 100% bug-free and zero bugs guaranteed.\n"
            "Architecture details: [TBD] and [see missing](docs/missing.md).\n"
            "Render status: [1 image omitted: limit] looks clean.\n"
            "```markdown\n"
            "[TBD] inside fenced code block is ignored and [fake](nowhere.md) is ignored.\n"
            "```\n",
            encoding="utf-8",
        )
        (self.repo / "AGENTS.md").write_text(
            "# Agent Rules\n"
            "- Try to run the test suite if possible before committing.\n"
            "- Read helper at C:\\Users\\johndoe\\secret\\tool.py when needed.\n",
            encoding="utf-8",
        )
        (self.repo / "docs/specs").mkdir(parents=True)
        (self.repo / "docs/specs/feature.md").write_text("# Feature Spec\nJust build a nice button.\n", encoding="utf-8")

        res = gm.scan_guardrails(self.repo, run_linters=False)
        self.assertFalse(res["ok"])
        ids = {f["guardrail_id"] for f in res["findings"]}
        self.assertIn("AI001", ids)
        self.assertIn("AI003", ids)
        self.assertIn("AI081", ids)
        self.assertIn("AI082", ids)
        self.assertIn("AI071", ids)
        self.assertIn("AI074", ids)
        self.assertIn("AI083", ids)
        self.assertIn("<guardrail-directives>", res["guardrail_prompt"])

    def test_catches_invalid_configs_manifest_pending_and_game_scene_shortcuts(self):
        (self.repo / "broken.json").write_text('{"a": 1, }\n', encoding="utf-8")
        (self.repo / "live.json").write_text('{"api_key": "CHANGEME"}\n', encoding="utf-8")
        (self.repo / "manifest.json").write_text(
            json.dumps({"product": "x", "slices": [], "inventory": [{"id": "slice-2", "status": "pending"}]}),
            encoding="utf-8",
        )
        (self.repo / "project.godot").write_text("[application]\nconfig/name=\"Demo\"\n", encoding="utf-8")
        (self.repo / "level.tscn").write_text(
            '[gd_scene format=3]\n[ext_resource type="Script" path="res://scripts/missing.gd" id="1"]\n',
            encoding="utf-8",
        )
        (self.repo / "actor.gd").write_text(
            "@warning_ignore('unused_parameter')\n"
            "extends Node\n"
            "func _process(delta):\n"
            "    var s = load('res://icon.svg')\n",
            encoding="utf-8",
        )
        (self.repo / "idle.gd").write_text("extends Node\nfunc _physics_process(_delta): pass\n", encoding="utf-8")
        (self.repo / "engine.cpp").write_text(
            "#pragma warning(disable: 4996)\nint* bad(const int* p) { return const_cast<int*>(p); }\n",
            encoding="utf-8",
        )

        res = gm.scan_guardrails(self.repo, run_linters=False)
        self.assertFalse(res["ok"])
        ids = {f["guardrail_id"] for f in res["findings"]}
        self.assertTrue({"AI085", "AI086", "AI084", "AI097", "AI095", "AI098", "AI096", "AI032"}.issubset(ids), ids)

    def test_custom_repo_guardrail_markdown_triggers_custom_prompt_for_files_and_linters(self):
        gdir = self.repo / ".deepmodebot" / "guardrails"
        gdir.mkdir(parents=True)
        (gdir / "no-wip-copy.md").write_text(
            "---\n"
            "id: CUSTOM-WIP\n"
            "severity: P1\n"
            "surface: docs\n"
            "globs: docs/**/*.md, README.md\n"
            "pattern: \\bCOMING SOON\\b\n"
            "linter: custom-wip-lint\n"
            "---\n"
            "- MUST DO: Replace COMING SOON copy with shipped behavior and CLI examples.\n"
            "- NEVER DO: Hide unbuilt scope behind teaser copy.\n"
            "- VERIFY: Run `deepmodebot gate guardrails` and confirm 0 findings.\n",
            encoding="utf-8",
        )
        (self.repo / "README.md").write_text("# App\n\nAnalytics dashboard COMING SOON.\n", encoding="utf-8")

        res = gm.scan_guardrails(self.repo, run_linters=False)
        self.assertFalse(res["ok"])
        custom_hits = [f for f in res["findings"] if f["guardrail_id"] == "CUSTOM-WIP"]
        self.assertEqual(len(custom_hits), 1)
        self.assertIn("Replace COMING SOON copy", res["guardrail_prompt"])

        matched = gm.match_rule("custom-wip-lint", root=self.repo)
        self.assertIsNotNone(matched)
        self.assertEqual(matched["id"], "CUSTOM-WIP")

    def test_clean_controls_pass_with_zero_findings(self):
        (self.repo / "docs/specs").mkdir(parents=True)
        (self.repo / "docs/specs/clean.md").write_text(
            "# Spec\n\n## Acceptance Criteria\n- Passes `python -m unittest`.\n\n## Non-Goals\n- Hosted SaaS.\n",
            encoding="utf-8",
        )
        (self.repo / "config.example.json").write_text('{"api_key": "CHANGEME"}\n', encoding="utf-8")
        (self.repo / "tsconfig.json").write_text('{\n  // comment allowed in tsconfig\n  "compilerOptions": {"strict": true}\n}\n', encoding="utf-8")
        res = gm.scan_guardrails(self.repo, run_linters=False)
        self.assertTrue(res["ok"], res["findings"])
        self.assertEqual(res["findings"], [])

    def test_prosecutor_regressions_redos_dotfiles_staged_index_links_jsonc_and_code_cheats(self):
        import time
        (self.repo / ".omp").mkdir(exist_ok=True)
        (self.repo / ".omp/RULES.md").write_text(
            "-" + (" " * 45_000) + "keep strict checks\n"
            "- Always run migrations first.\n"
            "- Never run migrations first.\n",
            encoding="utf-8",
        )
        t0 = time.monotonic()
        dot_res = gm.scan_guardrails(self.repo, explicit_files=[".omp/RULES.md"], run_linters=False)
        self.assertLess(time.monotonic() - t0, 1.0)
        self.assertIn("AI073", {f["guardrail_id"] for f in dot_res["findings"]})

        (self.repo / "docs").mkdir(parents=True, exist_ok=True)
        (self.repo / "docs/my spec.md").write_text("# Spec\n", encoding="utf-8")
        (self.repo / "docs/guide.md").write_text(
            "See [Insert records](/README.md), [Fill in the form](my%20spec.md), and [Escape](../../../outside.md).\n"
            "````markdown\n```text\n[TBD] inside nested fence\n```\n````\n",
            encoding="utf-8",
        )
        (self.repo / "tsconfig.build.json").write_text('{\n  // build comment\n  "extends": "./tsconfig.json"\n}\n', encoding="utf-8")
        (self.repo / "api.py").write_text(
            "import pickle, yaml\n"
            "allow_origins = ['*']\n"
            "allow_credentials = True\n"
            "def query_user(cur, uid, raw):\n"
            "    pickle.loads(raw)\n"
            "    yaml.load(raw)\n"
            "    return cur.execute(f'SELECT * FROM users WHERE id = {uid}')\n",
            encoding="utf-8",
        )
        res = gm.scan_guardrails(self.repo, run_linters=False)
        ids = {f["guardrail_id"] for f in res["findings"]}
        self.assertIn("AI067", ids)
        self.assertNotIn("AI082", ids)
        self.assertNotIn("AI085", ids)
        self.assertTrue({"AI064", "AI066", "AI068"}.issubset(ids), ids)

        (self.repo / "README.md").write_text("# Clean Repo\n\nStaged [TBD] leak.\n", encoding="utf-8")
        _git(self.repo, "add", "README.md")
        (self.repo / "README.md").write_text("# Clean Repo\n\nUnstaged looks clean.\n", encoding="utf-8")
        staged_res = gm.scan_guardrails(self.repo, staged=True, run_linters=False)
        self.assertIn("AI081", {f["guardrail_id"] for f in staged_res["findings"]})


if __name__ == "__main__":
    unittest.main()
