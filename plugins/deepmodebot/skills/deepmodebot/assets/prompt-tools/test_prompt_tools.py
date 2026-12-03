import contextlib
import importlib.util
import io
import json
import subprocess
import sys
import tempfile
import unittest
import unittest.mock
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[5] if len(HERE.parents) > 5 else HERE
SPEC = importlib.util.spec_from_file_location("prompt_tools_mod", HERE / "prompt_tools.py")
prompt_tools = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = prompt_tools
SPEC.loader.exec_module(prompt_tools)


def _git(repo: Path, *args: str) -> None:
    subprocess.run(
        ["git", "-C", str(repo), *args],
        check=True,
        capture_output=True,
        text=True,
    )


class PromptToolsTests(unittest.TestCase):
    def setUp(self):
        base_tmp = ROOT / ".scratch" / "tmp" if (ROOT / "scripts" / "check.py").is_file() else None
        if base_tmp is not None:
            base_tmp.mkdir(parents=True, exist_ok=True)
        self.tmp = tempfile.TemporaryDirectory(prefix="prompt-tools-test-", dir=str(base_tmp) if base_tmp else None)
        self.addCleanup(self.tmp.cleanup)
        self.repo = Path(self.tmp.name) / "repo"
        self.repo.mkdir()
        _git(self.repo, "init", "-b", "main")
        _git(self.repo, "config", "user.email", "test@example.com")
        _git(self.repo, "config", "user.name", "Test User")
        (self.repo / "src").mkdir()
        (self.repo / "src" / "app.py").write_text("def run():\n    return 1\n", encoding="utf-8")
        (self.repo / "README.md").write_text("# Demo\n\nSimple demo.\n", encoding="utf-8")
        _git(self.repo, "add", ".")
        _git(self.repo, "commit", "-m", "init")

    def run_cli(self, *args: str, stdin_text: str | None = None) -> tuple[int, str]:
        buf = io.StringIO()
        if stdin_text is not None:
            with contextlib.redirect_stdout(buf), unittest.mock.patch.object(sys, "stdin", io.StringIO(stdin_text)):
                code = prompt_tools.main(list(args))
        else:
            with contextlib.redirect_stdout(buf):
                code = prompt_tools.main(list(args))
        return code, buf.getvalue()

    def test_upgrade_converts_sloppy_compound_prompt_into_full_scope_deepmode_prompt(self):
        raw_prompt = "optimzie auth naetc also add stripe billing also check gaps"
        code, out = self.run_cli("upgrade", "--stdin", "--root", str(self.repo), "--json", stdin_text=raw_prompt)
        self.assertEqual(code, 0)
        parsed = json.loads(out)
        self.assertTrue(parsed["needs_upgrade"])
        self.assertIn("multi_part_unnumbered", parsed["weaknesses"])
        self.assertIn("missing_acceptance_oracle", parsed["weaknesses"])
        self.assertIn("contains_typos_or_fragments", parsed["weaknesses"])
        self.assertEqual(len(parsed["decoded_deliverables"]), 3)
        self.assertIn("1. optimzie auth naetc", parsed["upgraded_prompt"])
        self.assertIn("2. add stripe billing", parsed["upgraded_prompt"])
        self.assertIn("3. check gaps", parsed["upgraded_prompt"])
        self.assertIn("Audit for gaps and overclaims", parsed["upgraded_prompt"])
        self.assertIn("self_grill.py check-diff", parsed["upgraded_prompt"])

    def test_suggest_detects_overclaims_broken_links_diff_gaps_and_debt(self):
        (self.repo / "README.md").write_text(
            "# Demo\n\n"
            "This tool is 100% bug-free and never fails.\n"
            "See [missing guide](docs/does-not-exist.md).\n",
            encoding="utf-8",
        )
        (self.repo / "src" / "auth.py").write_text(
            "def login(token):\n"
            "    # TODO: handle expired tokens\n"
            "    return bool(token)\n",
            encoding="utf-8",
        )
        (self.repo / "src" / "ui.tsx").write_text(
            "export function Box(v: unknown) {\n"
            "  setTimeout(() => console.log(v as any), 0);\n"
            "}\n",
            encoding="utf-8",
        )
        (self.repo / "SAMPLE.template.md").write_text(
            "See [Roadmap](../ROADMAP.md) and [Issues]({{REPO_URL}}/issues).\n",
            encoding="utf-8",
        )

        code, out = self.run_cli("suggest", "--root", str(self.repo), "--limit", "10", "--json")
        self.assertEqual(code, 0)
        report = json.loads(out)
        self.assertGreaterEqual(report["overclaim_hits"], 1)
        self.assertGreaterEqual(report["broken_link_hits"], 1)
        self.assertGreaterEqual(report["debt_marker_hits"], 1)

        titles = " ".join(s["title"].lower() for s in report["suggestions"])
        self.assertIn("broken documentation links", titles)
        self.assertIn("overclaims", titles)
        self.assertIn("sensitive paths", titles)
        self.assertIn("comment", titles)
        self.assertIn("workaround", titles)
        for item in report["suggestions"]:
            self.assertTrue(item["prompt"].startswith("/deep "))
            self.assertTrue(len(item["evidence"]) >= 1)
        self.assertTrue(report["hardcore_mode"])
        self.assertIn("hardcore", {s["kind"] for s in report["suggestions"]})

    def test_upgrade_promotes_optional_hardcore_mode_into_mandatory_deliverable(self):
        raw_prompt = (
            "1. Upgrade src/shared/WorldGen.luau to 3D Volumetric Density Field + Hydraulic Erosion\n"
            "2. Add pure-Luau 3D WFC Modular Architecture Solver (src/shared/WFCBuilder.luau)\n"
            "3. (Optional hardcore mode) Replace Roblox Terrain with Surface Nets / Dual Contouring EditableMesh"
        )
        code, out = self.run_cli("upgrade", "--stdin", "--root", str(self.repo), "--json", stdin_text=raw_prompt)
        self.assertEqual(code, 0)
        parsed = json.loads(out)
        self.assertTrue(parsed["hardcore_mode"])
        self.assertTrue(parsed["promoted_optional_hardcore"])
        self.assertIn("watered_down_or_optional_hardcore", parsed["weaknesses"])
        self.assertIn("[HARDCORE MODE ON]", parsed["upgraded_prompt"])
        self.assertIn("[Hardcore mandatory] Replace Roblox Terrain with Surface Nets", parsed["upgraded_prompt"])
        self.assertIn("Hardcore Mode by default", parsed["upgraded_prompt"])

    def test_shootout_regressions_negation_optionally_inline_hardcore_and_100_percent(self):
        res_neg = prompt_tools.upgrade_prompt("Build 3D solver; do NOT ship a minimal MVP or quick hack", root=self.repo)
        self.assertTrue(res_neg["hardcore_mode"])

        res_opt = prompt_tools.upgrade_prompt("1. Add login endpoint\n2. Optionally emit debug metrics", root=self.repo)
        self.assertNotIn("[Hardcore mandatory] ly", res_opt["upgraded_prompt"])
        self.assertIn("2. Optionally emit debug metrics", res_opt["upgraded_prompt"])

        res_inline = prompt_tools.upgrade_prompt("Build terrain (Optional hardcore mode: add hydraulic erosion)", root=self.repo)
        self.assertTrue(res_inline["promoted_optional_hardcore"])
        self.assertIn("[Hardcore mandatory: add hydraulic erosion]", res_inline["upgraded_prompt"])

        (self.repo / "README.md").write_text("# Demo\n\nThis engine is 100% reliable.\nSee [artifact](artifact://ok).\n", encoding="utf-8")
        sug = prompt_tools.suggest_prompts(self.repo, limit=10)
        self.assertGreaterEqual(sug["overclaim_hits"], 1)
        self.assertEqual(sug["broken_link_hits"], 0)


    def test_prosecutor_regressions_backticks_plus_untested_stems_and_backend_perf_suggest(self):
        bt = prompt_tools.upgrade_prompt("optimzie `src/auth.py` also add stripe billing also check gaps", root=self.repo)
        self.assertEqual(len(bt["decoded_deliverables"]), 3)
        self.assertIn("multi_part_unnumbered", bt["weaknesses"])

        plus_res = prompt_tools.upgrade_prompt("Add Postgres 18 plus pgvector search in src/db.py", root=self.repo)
        self.assertEqual(len(plus_res["decoded_deliverables"]), 1)
        self.assertIn("high-scale-server-optimization.md", plus_res["upgraded_prompt"])

        (self.repo / "src" / "payments").mkdir(parents=True, exist_ok=True)
        (self.repo / "src" / "payments" / "client.py").write_text(
            "async def charge_all(db, ids):\n"
            "    out = []\n"
            "    for oid in ids:\n"
            "        out.append(await db.fetchrow('SELECT * FROM charges WHERE id = $1', oid))\n"
            "    return out\n",
            encoding="utf-8",
        )
        (self.repo / "tests").mkdir(exist_ok=True)
        (self.repo / "tests" / "test_unrelated.py").write_text(
            "def test_math():\n    client = 123\n    assert client == 123\n",
            encoding="utf-8",
        )
        sug = prompt_tools.suggest_prompts(self.repo, limit=10)
        self.assertGreaterEqual(sug["perf_audit_hits"], 1)
        kinds = {s["kind"] for s in sug["suggestions"]}
        self.assertIn("perf", kinds)
        perf_card = next(s for s in sug["suggestions"] if s["kind"] == "perf")
        self.assertIn("high-scale-server-optimization.md", perf_card["prompt"])
        gap_cards = [s for s in sug["suggestions"] if s["kind"] == "gap"]
        self.assertTrue(any("src/payments" in " ".join(s["evidence"]) for s in gap_cards))

    def test_suggest_surfaces_gap_audit_flag_drift_and_hollow_stubs(self):
        (self.repo / "scripts").mkdir(exist_ok=True)
        (self.repo / "scripts" / "runner_cli.py").write_text(
            "import argparse\np = argparse.ArgumentParser()\np.add_argument('--root')\n",
            encoding="utf-8",
        )
        (self.repo / "README.md").write_text(
            "# Demo\n\nRun `python scripts/runner_cli.py --root . --missing-opt`.\n",
            encoding="utf-8",
        )
        (self.repo / "src" / "stubbed.py").write_text(
            "def sync_orders():\n    pass\n",
            encoding="utf-8",
        )
        sug = prompt_tools.suggest_prompts(self.repo, limit=10)
        self.assertGreaterEqual(sug["gap_audit_hits"], 2)
        titles = " ".join(s["title"].lower() for s in sug["suggestions"])
        self.assertIn("flag drift", titles)
        self.assertIn("hollow stub", titles)

    def test_clarify_distinguishes_ambiguous_human_goals_from_concrete_autopilot_tasks(self):
        code_vague, out_vague = self.run_cli("clarify", "--prompt", "/deep make this better", "--root", str(self.repo), "--json")
        self.assertEqual(code_vague, 0)
        vague = json.loads(out_vague)
        self.assertTrue(vague["needs_clarification"])
        self.assertIn("underspecified_scope", vague["signals"])
        self.assertEqual(vague["harness_question_tools"]["agy"], "ask_question")
        self.assertTrue(vague["questions"][0]["options"][0].startswith("(Recommended)"))

        code_clear, out_clear = self.run_cli(
            "clarify",
            "--prompt",
            "/deep fix auth token validation in src/app.py and prove tests pass",
            "--root",
            str(self.repo),
            "--json",
        )
        self.assertEqual(code_clear, 0)
        self.assertFalse(json.loads(out_clear)["needs_clarification"])

        override = prompt_tools.analyze_ambiguity("/deep improve things, don't ask questions just do it", root=self.repo)
        self.assertFalse(override["needs_clarification"])


    def test_suggest_default_full_scope_reveals_all_subsystems_and_capability_gaps(self):
        (self.repo / "ROADMAP.md").write_text(
            "# Roadmap\n\n- [ ] Ship multi-region WebSocket session resume\n- [ ] Add tenant audit export\n",
            encoding="utf-8",
        )
        for sub, body in (
            ("billing", "import openai\nasync def bill(db, ids):\n    for i in ids:\n        await db.fetchrow('SELECT * FROM inv WHERE id = $1', i)\n"),
            ("search", "def reindex():\n    pass\n"),
            ("api", "from fastapi import FastAPI\napp = FastAPI()\n@app.post('/pay')\ndef pay():\n    return {'ok': True}\n"),
        ):
            d = self.repo / "src" / sub
            d.mkdir(parents=True, exist_ok=True)
            (d / "service.py").write_text(body + ("\n" * 230), encoding="utf-8")

        code, out = self.run_cli("suggest", "--root", str(self.repo), "--json")
        self.assertEqual(code, 0)
        res = json.loads(out)
        self.assertTrue(res["full_scope"])
        self.assertFalse(res["truncated"])
        self.assertEqual(len(res["suggestions"]), res["total_leverage_tasks"])
        self.assertGreaterEqual(res["total_leverage_tasks"], 7)
        self.assertGreaterEqual(res["roadmap_unchecked_hits"], 2)

        kinds = {s["kind"] for s in res["suggestions"]}
        self.assertIn("capability", kinds)
        self.assertIn("hardcore", kinds)
        hardcore_subs = {s["subsystem"] for s in res["suggestions"] if s["kind"] == "hardcore"}
        self.assertTrue({"src/billing", "src/search", "src/api"}.issubset(hardcore_subs), hardcore_subs)
        for item in res["suggestions"]:
            self.assertIn("leverage_score", item)
            self.assertIn("wave", item)
            self.assertIn("subsystem", item)

    def test_suggest_ignores_pr_templates_non_ui_string_literals_and_negated_overclaims(self):
        gh = self.repo / ".github"
        gh.mkdir(parents=True, exist_ok=True)
        (gh / "PULL_REQUEST_TEMPLATE.md").write_text(
            "## Checklist\n- [ ] One issue, one branch, one PR\n- [ ] Tests pass locally\n",
            encoding="utf-8",
        )
        (self.repo / "SKILL.md").write_text(
            "# Guard\n- Keep 100% deterministic checks; hook never fails open.\n- Never claim production-ready without proof.\n- [ ] Verify receipt\n",
            encoding="utf-8",
        )
        (self.repo / "src" / "linter.py").write_text(
            'MSG = "Unsafe `as any` type escape"\ndef check(x):\n    return bool(x)\n',
            encoding="utf-8",
        )
        (self.repo / "tests").mkdir(exist_ok=True)
        (self.repo / "tests" / "test_linter.py").write_text(
            "from src.linter import check\ndef test_ok():\n    assert check(1)\n",
            encoding="utf-8",
        )
        docs_demo = self.repo / "docs" / "assets" / "demo"
        docs_demo.mkdir(parents=True, exist_ok=True)
        (docs_demo / "preview.js").write_text("setInterval(() => {}, 1000);\n", encoding="utf-8")

        res = prompt_tools.suggest_prompts(self.repo, limit=0)
        self.assertEqual(res["roadmap_unchecked_hits"], 0)
        self.assertEqual(res["overclaim_hits"], 0)
        titles = " ".join(s["title"].lower() for s in res["suggestions"])
        self.assertNotIn("imperative-timer", titles)
        self.assertNotIn("unsafe cast", titles)
        gap_ev = [ev for s in res["suggestions"] if s["kind"] == "gap" for ev in s["evidence"]]
        self.assertNotIn("docs/assets/demo", gap_ev)
        self.assertNotIn("src", gap_ev)
if __name__ == "__main__":
    unittest.main()
