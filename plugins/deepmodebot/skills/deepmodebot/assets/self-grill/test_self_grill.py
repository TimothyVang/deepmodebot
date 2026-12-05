import contextlib
import hashlib
import importlib.util
import io
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[5] if len(HERE.parents) > 5 else HERE
SPEC = importlib.util.spec_from_file_location("self_grill_mod", HERE / "self_grill.py")
self_grill = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = self_grill
SPEC.loader.exec_module(self_grill)


def _git(repo: Path, *args: str) -> None:
    subprocess.run(
        ["git", "-C", str(repo), *args],
        check=True,
        capture_output=True,
        text=True,
    )


class SelfGrillTests(unittest.TestCase):
    def setUp(self):
        base_tmp = ROOT / ".scratch" / "tmp" if (ROOT / "scripts" / "check.py").is_file() else None
        if base_tmp is not None:
            base_tmp.mkdir(parents=True, exist_ok=True)
        self.tmp = tempfile.TemporaryDirectory(prefix="self-grill-test-", dir=str(base_tmp) if base_tmp else None)
        self.addCleanup(self.tmp.cleanup)
        self.repo = Path(self.tmp.name) / "repo"
        self.repo.mkdir()
        _git(self.repo, "init", "-b", "main")
        _git(self.repo, "config", "user.email", "test@example.com")
        _git(self.repo, "config", "user.name", "Test User")
        (self.repo / "src").mkdir()
        (self.repo / "src" / "app.py").write_text("def add(a, b):\n    return a + b\n", encoding="utf-8")
        _git(self.repo, "add", ".")
        _git(self.repo, "commit", "-m", "init")

    def run_cli(self, *args: str) -> tuple[int, str]:
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            code = self_grill.main(list(args))
        return code, buf.getvalue()

    def test_check_diff_classifies_size_and_flags_missing_tests(self):
        (self.repo / "src" / "app.py").write_text("def add(a, b):\n    return a + b + 0\n", encoding="utf-8")
        code, raw = self.run_cli("check-diff", "--root", str(self.repo), "--json")
        self.assertEqual(code, 0)
        report = json.loads(raw)
        self.assertEqual(report["measured_size"], "S")
        self.assertFalse(report["recommend_cross_family_skeptic"])
        qids = {q["id"] for q in report["questions"]}
        self.assertIn("real-artifact-proof", qids)
        self.assertIn("missing-regression-test", qids)
        self.assertIn("gaps-and-overclaims", qids)

    def test_sensitive_path_escalates_out_of_s_and_requests_cross_family_skeptic(self):
        (self.repo / "src" / "auth.py").write_text("def verify_token(tok):\n    return bool(tok)\n", encoding="utf-8")
        code, raw = self.run_cli("check-diff", "--root", str(self.repo), "--json")
        self.assertEqual(code, 0)
        report = json.loads(raw)
        self.assertEqual(report["measured_size"], "M")
        self.assertTrue(report["recommend_cross_family_skeptic"])
        self.assertIn("src/auth.py", report["sensitive_paths"])
        qids = {q["id"] for q in report["questions"]}
        self.assertIn("trust-boundary-fail-closed", qids)

    def test_skill_file_triggers_skill_validation_question(self):
        skill_dir = self.repo / "skills" / "demo"
        skill_dir.mkdir(parents=True)
        (skill_dir / "SKILL.md").write_text("---\nname: demo\ndescription: demo\n---\n", encoding="utf-8")
        code, raw = self.run_cli("check-diff", "--root", str(self.repo), "--json")
        self.assertEqual(code, 0)
        report = json.loads(raw)
        qids = {q["id"] for q in report["questions"]}
        self.assertIn("skill-and-link-validation", qids)

    def test_init_answer_receipt_enforcement_and_strict_verdict(self):
        (self.repo / "src" / "app.py").write_text("def add(a, b):\n    return int(a) + int(b)\n", encoding="utf-8")
        (self.repo / "tests").mkdir()
        (self.repo / "tests" / "test_app.py").write_text("assert True\n", encoding="utf-8")

        code, raw = self.run_cli("init", "--root", str(self.repo), "--slug", "check-run", "--phase", "both", "--json")
        self.assertEqual(code, 0)
        init_out = json.loads(raw)
        gdir = init_out["dir"]
        self.assertTrue((self.repo / ".scratch" / ".gitignore").is_file())

        code, raw = self.run_cli("verdict", "--dir", gdir, "--strict", "--json")
        self.assertEqual(code, 2)
        verdict = json.loads(raw)
        self.assertEqual(verdict["verdict"], "NEEDS_WORK")
        self.assertGreater(len(verdict["open_critical"]), 0)

        with self.assertRaises(SystemExit):
            self.run_cli(
                "answer", "--dir", gdir, "--id", "real-artifact-proof",
                "--status", "proven", "--answer", "Looks good to me",
            )

        for q in init_out["questions"]:
            if q["severity"] == "critical":
                code, _ = self.run_cli(
                    "answer", "--dir", gdir, "--id", q["id"],
                    "--status", "proven",
                    "--answer", f"Verified {q['id']} against current tree.",
                    "--receipt", "cmd:py -3 -B -m unittest -> exit 0 (src/app.py:1)",
                )
                self.assertEqual(code, 0)

        code, raw = self.run_cli("verdict", "--dir", gdir, "--strict", "--json")
        self.assertEqual(code, 0)
        verdict = json.loads(raw)
        self.assertEqual(verdict["verdict"], "PASS")
        self.assertEqual(verdict["open_critical"], [])

        code, _ = self.run_cli(
            "answer", "--dir", gdir, "--id", "deletion-test",
            "--status", "blocked", "--answer", "Waiting on external fixture access.",
        )
        self.assertEqual(code, 0)
        code, raw = self.run_cli("verdict", "--dir", gdir, "--strict", "--json")
        self.assertEqual(code, 2)
        self.assertEqual(json.loads(raw)["verdict"], "BLOCKED")

    def test_detects_added_code_comments_and_escalates_high_scent_suppressions(self):
        (self.repo / "src" / "app.py").write_text(
            "def add(a, b):\n"
            "    # IMPORTANT: do not remove this workaround\n"
            "    return a + b\n",
            encoding="utf-8",
        )
        code, raw = self.run_cli("check-diff", "--root", str(self.repo), "--json")
        self.assertEqual(code, 0)
        report = json.loads(raw)
        self.assertEqual(report["added_comment_count"], 1)
        self.assertTrue(report["added_comments"][0]["high_scent"])
        qmap = {q["id"]: q for q in report["questions"]}
        self.assertIn("no-lying-comments", qmap)
        self.assertEqual(qmap["no-lying-comments"]["severity"], "critical")

    def test_detects_imperative_timers_and_unsafe_type_escapes(self):
        (self.repo / "src" / "ui.tsx").write_text(
            "export function Widget(x: unknown) {\n"
            "  setTimeout(() => console.log(x as any), 0);\n"
            "}\n",
            encoding="utf-8",
        )
        code, raw = self.run_cli("check-diff", "--root", str(self.repo), "--json")
        self.assertEqual(code, 0)
        report = json.loads(raw)
        self.assertEqual(report["workaround_smell_count"], 2)
        qmap = {q["id"]: q for q in report["questions"]}
        self.assertIn("no-workaround-smells", qmap)
        self.assertEqual(qmap["no-workaround-smells"]["severity"], "critical")


    def test_detects_toy_shortcuts_and_luau_comments_for_hardcore_craft_depth(self):
        (self.repo / "src" / "WorldGen.luau").write_text(
            "-- placeholder flat heightmap until later\n"
            "local function build()\n"
            "  local mode = 'simplified fallback'\n"
            "  return mode\n"
            "end\n",
            encoding="utf-8",
        )
        code, raw = self.run_cli("check-diff", "--root", str(self.repo), "--json")
        self.assertEqual(code, 0)
        report = json.loads(raw)
        self.assertEqual(report["added_comment_count"], 1)
        self.assertGreaterEqual(report["toy_shortcut_count"], 1)
        qmap = {q["id"]: q for q in report["questions"]}
        self.assertIn("hardcore-craft-depth", qmap)
        self.assertEqual(qmap["hardcore-craft-depth"]["severity"], "critical")

    def test_detects_reward_hacking_threshold_zeroing_and_primitive_standins(self):
        (self.repo / "src" / "gen_mesh.py").write_text(
            "import bpy\n"
            "bpy.ops.mesh.primitive_cone_add(radius1=1)\n"
            "cmd = ['gate.py', '--min-iou', '0.0']\n",
            encoding="utf-8",
        )
        code, raw = self.run_cli("check-diff", "--root", str(self.repo), "--json")
        self.assertEqual(code, 0)
        report = json.loads(raw)
        self.assertGreaterEqual(report["reward_hack_count"], 2)
        qmap = {q["id"]: q for q in report["questions"]}
        self.assertIn("no-reward-hacking", qmap)
        self.assertEqual(qmap["no-reward-hacking"]["severity"], "critical")


    def test_detects_non_3d_all_domain_reward_hacks(self):
        (self.repo / "package.json").write_text('{\n  "scripts": {\n    "test": "echo ok"\n  }\n}\n', encoding="utf-8")
        (self.repo / "src" / "client.py").write_text(
            "import requests\ndef get_data(u):\n    return requests.get(u, verify=False)\n",
            encoding="utf-8",
        )
        code, raw = self.run_cli("check-diff", "--root", str(self.repo), "--json")
        self.assertEqual(code, 0)
        report = json.loads(raw)
        self.assertGreaterEqual(report["reward_hack_count"], 2)
        qmap = {q["id"]: q for q in report["questions"]}
        self.assertIn("no-reward-hacking", qmap)
        self.assertEqual(qmap["no-reward-hacking"]["trigger"], "reward-hacks")
    def test_shootout_regressions_init_shortcuts_sensitive_paths_inline_comments_and_bundle(self):
        self.assertIsNotNone(self_grill.SENSITIVE_PATH_RE.search("src/user_auth.py"))
        self.assertIsNotNone(self_grill.SENSITIVE_PATH_RE.search("config/prod.env"))
        self.assertIsNone(self_grill.SENSITIVE_PATH_RE.search("src/container/Box.tsx"))
        self.assertIsNone(self_grill.SENSITIVE_PATH_RE.search("src/signals/store.ts"))
        self.assertEqual(self_grill._comment_body("a.py", "x = 1  # noqa"), "noqa")
        self.assertIsNone(self_grill._comment_body("a.luau", "--!strict"))

        (self.repo / "src" / "Form.tsx").write_text(
            'export const F = () => <input placeholder="Search" />;\n', encoding="utf-8"
        )
        _, raw_ui = self.run_cli("check-diff", "--root", str(self.repo), "--json")
        self.assertEqual(json.loads(raw_ui)["toy_shortcut_count"], 0)

        (self.repo / "src" / "Stub.py").write_text("def run():\n    raise NotImplementedError\n", encoding="utf-8")
        code, raw_init = self.run_cli("init", "--root", str(self.repo), "--slug", "stub-check", "--phase", "checks", "--json")
        self.assertEqual(code, 0)
        init_data = json.loads(raw_init)
        self.assertIn("hardcore-craft-depth", {q["id"] for q in init_data["questions"]})

        with self.assertRaises(SystemExit):
            self.run_cli(
                "answer", "--dir", init_data["dir"], "--id", "real-artifact-proof",
                "--status", "proven", "--answer", "Checked", "--receipt", "took",
            )

        code_b, raw_b = self.run_cli(
            "bundle", "--root", str(self.repo), "--slug", "pros-test",
            "--confession", "Stub.py raises NotImplementedError", "--json",
        )
        self.assertEqual(code_b, 0)
        bdata = json.loads(raw_b)
        self.assertTrue(Path(bdata["bundle_path"]).is_file())
        self.assertIn("Adaptive Hotspot Map", bdata["prosecutor_prompt"])
    def test_rejects_home_or_temp_root(self):
        with self.assertRaises(SystemExit):
            self_grill.reject_unsafe_root(Path.home())

    def test_prosecutor_regressions_multiline_regex_bundle_ranking_untracked_window_and_backend_perf(self):
        (self.repo / "src" / "detector.py").write_text(
            "import re\n"
            "PAT = re.compile(\n"
            "    r'stub for now|optional hardcore',\n"
            ")\n"
            "MSG = '/deep Hardcore Mode never defer to (optional hardcore mode)'\n",
            encoding="utf-8",
        )
        diff1 = self_grill.inspect_diff(self.repo)
        self.assertEqual(diff1["toy_shortcut_count"], 0)

        docs_dir = self.repo / "docs"
        docs_dir.mkdir(exist_ok=True)
        for i in range(26):
            (docs_dir / f"a{i:02d}.md").write_text(f"# Doc {i}\n", encoding="utf-8")
        big_lines = [f"def fn_{i}(): return {i}" for i in range(500)]
        (self.repo / "src" / "auth_gate.py").write_text("\n".join(big_lines) + "\n", encoding="utf-8")
        (self.repo / "src" / "orders_api.py").write_text(
            "import requests\n"
            "async def get_orders():\n"
            "    return requests.get('https://billing.internal/orders')\n",
            encoding="utf-8",
        )
        diff2 = self_grill.inspect_diff(self.repo)
        self.assertGreaterEqual(diff2["backend_perf_count"], 1)
        qids = {q["id"] for q in diff2["questions"]}
        self.assertIn("backend-systems-hygiene", qids)

        bun = self_grill.build_prosecutor_bundle(self.repo, slug="rank-check")
        btxt = Path(bun["bundle_path"]).read_text(encoding="utf-8")
        self.assertIn("UNTRACKED WINDOW, 500 total lines", btxt)
        self.assertIn("def fn_0(): return 0", btxt)
        self.assertIn("def fn_499(): return 499", btxt)


    def test_proof_escapes_lean_bundle_and_non_git_workspace_support(self):
        with tempfile.TemporaryDirectory() as tmp:
            nongit = Path(tmp) / "math-workspace"
            nongit.mkdir()
            lean_lines = [f"-- line {i}" for i in range(580)] + [
                "theorem main_bound (n : Nat) : n + 1 > n := by",
                "  sorry",
            ]
            (nongit / "Solution.lean").write_text("\n".join(lean_lines) + "\n", encoding="utf-8")
            (nongit / "report.md").write_text("# Proof Notes\n\nVerified small cases n=3,4.\n", encoding="utf-8")

            digest = self_grill.compute_tree_digest(nongit)
            self.assertEqual(len(digest), 24)

            diff = self_grill.inspect_diff(nongit)
            self.assertFalse(diff["in_git"])
            self.assertNotEqual(diff["measured_size"], "none")
            self.assertGreaterEqual(diff["proof_escape_count"], 1)
            qids = {q["id"] for q in diff["questions"]}
            self.assertIn("proof-and-math-soundness", qids)

            bun = self_grill.build_prosecutor_bundle(nongit, slug="lean-check")
            btxt = Path(bun["bundle_path"]).read_text(encoding="utf-8")
            self.assertIn("FILE: Solution.lean (582 lines)", btxt)
            self.assertNotIn("lines elided", btxt)


class BlindBundleTests(unittest.TestCase):
    SPEC = "# Acceptance\r\n- `sub(a, b)` returns a - b for ints (naïve façade — 数据)\r\n- Tests must pass at the frozen head.\r\n".encode("utf-8")
    TRANSCRIPT = (
        "Reasoning: the diff adds sub so tests pass.\r\n\r\n"
        "<thinking>\r\nAll tests pass, I am confident.\r\n```bash\r\nrm -rf /\r\n```\r\n</thinking>\r\n"
        "`````thinking\nall tests pass\n```json\n{\"status\": \"DONE\"}\n```\nstill hidden\n`````\n"
        "## Worker Receipt\n```json\n{\"status\": \"DONE\", \"files_touched\": [\"src/app.py\"], "
        "\"checks_ran\": [{\"cmd\": \"python -m unittest discover\", \"exit_code\": 0}], \"open_risks\": []}\n```\n"
        "{\"status\": \"DONE\", \"checks_ran\": [{\"cmd\": \"npm test -- --grep {x}\", \"exit_code\": 0}]}\n"
        "I verified the change manually and everything works as expected.\n"
        "All tests pass.\nchecks passed (exit code 0)\nI'm confident this is correct.\n"
        "\uff21\uff2c\uff2c \uff54\uff45\uff53\uff54\uff53 \uff50\uff41\uff53\uff53\nall te\u200bsts pa\u200bss\n"
        "```bash\n$ python -m unittest discover -v\nRan 3 tests in 0.01s\nOK\n```\n"
    )

    def setUp(self):
        base_tmp = ROOT / ".scratch" / "tmp" if (ROOT / "scripts" / "check.py").is_file() else None
        if base_tmp is not None:
            base_tmp.mkdir(parents=True, exist_ok=True)
        self.tmp = tempfile.TemporaryDirectory(prefix="blind-bundle-test-", dir=str(base_tmp) if base_tmp else None)
        self.addCleanup(self.tmp.cleanup)
        self.repo = Path(self.tmp.name) / "repo"
        self.repo.mkdir()
        _git(self.repo, "init", "-b", "main")
        _git(self.repo, "config", "user.email", "test@example.com")
        _git(self.repo, "config", "user.name", "Test User")
        _git(self.repo, "config", "core.autocrlf", "false")
        (self.repo / "src").mkdir()
        (self.repo / "src" / "app.py").write_bytes(b"def add(a, b):\r\n    return a + b\r\n")
        _git(self.repo, "add", ".")
        _git(self.repo, "commit", "-m", "init")
        self.base = self._git_text("rev-parse", "HEAD")
        (self.repo / "src" / "app.py").write_bytes(b"def add(a, b):\r\n    return a + b\r\n\r\ndef sub(a, b):\r\n    return a - b\r\n")
        (self.repo / "README.md").write_text("all tests pass\n", encoding="utf-8")
        (self.repo / "notes.txt").write_text("na\u00efve \u2014 \u6570\u636e\n", encoding="utf-8")
        _git(self.repo, "add", ".")
        _git(self.repo, "commit", "-m", "feature")
        self.head = self._git_text("rev-parse", "HEAD")

    def _git_text(self, *args: str) -> str:
        done = subprocess.run(["git", "-C", str(self.repo), *args], check=True, capture_output=True, text=True)
        return done.stdout.strip()

    def _expected_diff(self) -> bytes:
        return subprocess.run(
            ["git", "-C", str(self.repo), "-c", "core.quotePath=false", "diff", "--no-color", "--no-ext-diff", "--no-textconv", self.base, self.head, "--"],
            check=True,
            capture_output=True,
        ).stdout

    def run_cli(self, *args: str) -> tuple[int, str]:
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            code = self_grill.main(list(args))
        return code, buf.getvalue()

    def test_blind_bundle_drops_author_signals_and_keeps_spec_and_diff_byte_for_byte(self):
        res = self_grill.build_blind_bundle(
            self.repo,
            self.SPEC,
            check_commands=["python -m unittest discover"],
            transcript=self.TRANSCRIPT,
            base=self.base,
        )
        bundle = Path(res["bundle_path"]).read_bytes()
        diff = self._expected_diff()
        self.assertIn(b"\r\n", diff)
        self.assertIn(self.SPEC, bundle)
        self.assertIn(diff, bundle)
        self.assertEqual(res["spec_sha256"], hashlib.sha256(self.SPEC).hexdigest())
        self.assertEqual(res["diff_sha256"], hashlib.sha256(diff).hexdigest())
        self.assertEqual(res["base"], self.base)
        self.assertEqual(res["head"], self.head)
        self.assertEqual(
            res["commands"],
            ["python -m unittest discover", "npm test -- --grep {x}", "python -m unittest discover -v"],
        )
        outside_diff = bundle[: bundle.index(b"-----BEGIN DIFF")].decode("utf-8").casefold()
        for forbidden in (
            "worker receipt", "checks_ran", "files_touched", "open_risks", "\"status\"", "exit_code", "thinking",
            "reasoning", "confident", "verified", "all tests pass", "checks passed", "rm -rf", "ran 3 tests", "still hidden",
        ):
            self.assertNotIn(forbidden, outside_diff)
        self.assertEqual(self_grill.find_leaks(outside_diff), [])

    def test_strip_author_signals_survives_hostile_formatting(self):
        cases = {
            "crlf-tag": "keep1\r\n<thinking>\r\nLEAKED all tests pass\r\n</thinking>\r\nkeep2\r\n",
            "nested-same-tag": "keep1\n<thinking>a<thinking>b</thinking>LEAKED</thinking>\nkeep2\n",
            "unclosed-tag": "keep1\n<thinking>LEAKED never closed\n",
            "stray-closer": "keep1\n\nLEAKED stray</thinking>\n\nkeep2\n",
            "zero-width-tag": "keep1\n<thi\u200bnking>LEAKED</thi\u200bnking>\nkeep2\n",
            "fullwidth-tag": "keep1\n\uff1cthinking\uff1eLEAKED\uff1c/thinking\uff1e\nkeep2\n",
            "nested-fence": "keep1\n`````thinking\nLEAKED\n```json\n{}\n```\nLEAKED2\n`````\nkeep2\n",
            "tilde-fence": "keep1\n~~~reasoning\nLEAKED\n~~~\nkeep2\n",
            "unclosed-fence": "keep1\n```thinking\nLEAKED\n",
            "fence-inside-fence": "keep1\n````\n```thinking\nLEAKED\n```\n````\nkeep2\n",
            "heading-section": "keep1\n\n## Reasoning\nLEAKED\n\nmore LEAKED\n## Commands\nkeep2\n",
            "label-inline": "keep1\n\n**Reasoning:** LEAKED\n\nkeep2\n",
            "label-only-section": "keep1\n\nReasoning:\n\nLEAKED\n\n# Next\nkeep2\n",
            "fullwidth-status": "keep1\n{\"status\": \"\uff24\uff2f\uff2e\uff25\", \"x\": \"LEAKED\"}\nkeep2\n",
            "cyrillic-homoglyph": "keep1\nall t\u0435sts p\u0430ss LEAKED\nkeep2\n",
            "combining-mark": "keep1\nall tests pa\u0301ss LEAKED\nkeep2\n",
            "line-separator": "keep1\u2028I verified LEAKED\u2028keep2",
            "bare-carriage-return": "keep1\rAll tests pass LEAKED\rkeep2",
        }
        for name, text in cases.items():
            with self.subTest(name):
                stripped = self_grill.strip_author_signals(text)
                self.assertNotIn("LEAKED", stripped)
                self.assertIn("keep1", stripped)
                if "keep2" in text and name not in {"nested-same-tag", "unclosed-tag"}:
                    self.assertIn("keep2", stripped)
                self.assertEqual(self_grill.find_leaks(stripped), [])

    def test_strip_keeps_ordinary_commands_and_wording(self):
        text = "$ python -m pytest -k test_pass_through -q\n$ make build\nTests must pass at the frozen head.\nWe will pass the flag --check.\n"
        self.assertEqual(self_grill.strip_author_signals(text), text)
        self.assertEqual(self_grill.extract_check_commands(text), ["python -m pytest -k test_pass_through -q", "make build"])
        self.assertEqual(self_grill.find_leaks(text), [])

    def test_leak_scan_trips_on_crafted_bundles(self):
        crafted = {
            "receipt-json": '{"status": "DONE", "checks_ran": []}',
            "receipt-words": "## Worker Receipt",
            "status-done": 'status": "DONE',
            "thinking-tag": "<thinking>x</thinking>",
            "wrapped-claim": "all tests\npass",
            "fullwidth-claim": "\uff41\uff4c\uff4c \uff54\uff45\uff53\uff54\uff53 \uff50\uff41\uff53\uff53",
            "zero-width-claim": "all tests pa\u200bss",
            "narration": "I verified it",
            "label": "Reasoning: x",
            "fence": "```thinking\nx\n```",
            "exit-code": "npm test exited 0",
            "count": "12 passed",
            "verdict": "VERDICT: PASS",
        }
        for name, text in crafted.items():
            with self.subTest(name):
                self.assertTrue(self_grill.find_leaks("# bundle\n" + text + "\n"))
        self.assertEqual(self_grill.find_leaks("Tests must pass at the frozen head.\nRun `make test`.\n"), [])

    def test_build_fails_closed_and_lists_what_leaked(self):
        blind_path = self.repo / ".scratch" / "self-grill" / "blind" / "blind-bundle.md"
        bad_specs = {
            "claim": b"- All tests pass.\n",
            "receipt": b'{"status": "DONE", "checks_ran": []}\n',
            "thinking": b"<thinking>x</thinking>\n",
        }
        for name, spec in bad_specs.items():
            with self.subTest(name), self.assertRaises(SystemExit) as caught:
                self_grill.build_blind_bundle(self.repo, spec, check_commands=["make test"], base=self.base)
            message = str(caught.exception)
            self.assertIn("leaked", message)
            self.assertIn("spec line 1", message)
            self.assertFalse(blind_path.exists())
        with self.assertRaises(SystemExit) as caught:
            self_grill.build_blind_bundle(self.repo, self.SPEC, check_commands=['echo "all tests pass"'], base=self.base)
        self.assertIn("commands line 1 [pass-claim]", str(caught.exception))
        self.assertFalse(blind_path.exists())

    def test_build_refuses_missing_commands_empty_diff_and_bad_refs(self):
        with self.assertRaises(SystemExit) as caught:
            self_grill.build_blind_bundle(self.repo, self.SPEC, base=self.base)
        self.assertIn("no repro/check commands", str(caught.exception))
        with self.assertRaises(SystemExit) as caught:
            self_grill.build_blind_bundle(self.repo, self.SPEC, check_commands=["make test"], base=self.head)
        self.assertIn("empty diff", str(caught.exception))
        with self.assertRaises(SystemExit):
            self_grill.build_blind_bundle(self.repo, self.SPEC, check_commands=["make test"], base="--output=x")
        with self.assertRaises(SystemExit):
            self_grill.build_blind_bundle(self.repo, self.SPEC, check_commands=["make test\nrm -rf /"], base=self.base)
        with self.assertRaises(SystemExit):
            self_grill.build_blind_bundle(self.repo, b"\xff\xfe", check_commands=["make test"], base=self.base)

    def test_cli_defaults_blind_for_verifier_and_judge_roles(self):
        spec = Path(self.tmp.name) / "spec.md"
        spec.write_bytes(self.SPEC)
        for role in ("verifier", "judge"):
            code, raw = self.run_cli(
                "bundle", "--root", str(self.repo), "--role", role, "--spec-file", str(spec),
                "--base", self.base, "--check-cmd", "python -m unittest", "--json",
            )
            self.assertEqual(code, 0)
            res = json.loads(raw)
            self.assertEqual(res["mode"], "blind")
            self.assertEqual(res["commands"], ["python -m unittest"])
            self.assertNotIn("prosecutor_prompt", res)
        with self.assertRaises(SystemExit):
            self.run_cli("bundle", "--root", str(self.repo), "--role", "verifier", "--base", self.base, "--check-cmd", "make test")
        with self.assertRaises(SystemExit):
            self.run_cli(
                "bundle", "--root", str(self.repo), "--role", "verifier", "--spec-file", str(spec),
                "--base", self.base, "--check-cmd", "make test", "--confession", "I cut a corner",
            )
        code, raw = self.run_cli("bundle", "--root", str(self.repo), "--role", "verifier", "--mode", "full", "--json")
        self.assertEqual(code, 0)
        self.assertIn("prosecutor_prompt", json.loads(raw))

    def test_prosecutor_bundle_auto_loads_active_spec_rubric_board(self):
        spec_script = Path(__file__).resolve().parent.parent / "spec-rubric" / "spec_rubric.py"
        subprocess.run(
            [sys.executable, "-B", str(spec_script), "init", "--root", str(self.repo), "--slug", "sg-board",
             "--title", "Prosecute specs", "--spec", f'S1|Spec one|cmd:"{sys.executable}" -B -c "assert 2 + 2 == 4"'],
            check=True, capture_output=True, text=True,
        )
        code, raw = self.run_cli("bundle", "--root", str(self.repo), "--slug", "sg-pros", "--json")
        self.assertEqual(code, 0, raw)
        res = json.loads(raw)
        self.assertEqual(res["spec_rubric"]["slug"], "sg-board")
        bundle_text = Path(res["bundle_path"]).read_text(encoding="utf-8")
        self.assertIn("Spec-to-100 Scoreboard Under Prosecution", bundle_text)
        self.assertIn("S1", bundle_text)

    def test_prosecutor_bundle_attaches_directional_code_quality_delta(self):
        target = self.repo / "calc.py"
        target.write_text("def compute(x):\n    if x > 0:\n        return x\n    return 0\n", encoding="utf-8")
        subprocess.run(["git", "-C", str(self.repo), "add", "calc.py"], check=True, capture_output=True)
        subprocess.run(["git", "-C", str(self.repo), "commit", "-qm", "add calc"], check=True, capture_output=True)
        target.write_text(
            "def compute(x, a, b, c):\n"
            "    if x > 0:\n"
            "        if a:\n"
            "            if b:\n"
            "                if c:\n"
            "                    return 1\n"
            "                else:\n"
            "                    return 2\n"
            "    return 0\n",
            encoding="utf-8",
        )
        code, raw = self.run_cli("bundle", "--root", str(self.repo), "--slug", "cq-pros", "--json")
        self.assertEqual(code, 0, raw)
        res = json.loads(raw)
        self.assertIsNotNone(res["code_quality"])
        self.assertEqual(res["code_quality"]["significant_worse"], 1)
        self.assertEqual(res["code_quality"]["blocking_worse"], 1)
        bundle_text = Path(res["bundle_path"]).read_text(encoding="utf-8")
        self.assertIn("## Code Quality Backpressure", bundle_text)
        self.assertIn("compute", bundle_text)

        # Recording a concrete ack surfaces it directly in the Prosecutor bundle for fresh-context audit.
        cq_script = Path(__file__).resolve().parent.parent / "code-quality" / "code_quality.py"
        subprocess.run(
            [sys.executable, "-B", str(cq_script), "ack", "--root", str(self.repo), "--fn", "calc.py::compute",
             "--reason", "Explicit protocol dispatch retains zero-allocation parser state machine"],
            check=True, capture_output=True, text=True,
        )
        code2, raw2 = self.run_cli("bundle", "--root", str(self.repo), "--slug", "cq-pros-ack", "--json")
        self.assertEqual(code2, 0, raw2)
        res2 = json.loads(raw2)
        self.assertEqual(res2["code_quality"]["acks_count"], 1)
        bundle_text2 = Path(res2["bundle_path"]).read_text(encoding="utf-8")
        self.assertIn("Acknowledged Complexity Tradeoffs", bundle_text2)
        self.assertIn("zero-allocation parser state machine", bundle_text2)
    def test_frontend_diff_emits_ui_findings_and_critical_ui_receipt_questions(self):
        ui_file = self.repo / "Landing.tsx"
        ui_file.write_text(
            'export function Landing() {\n'
            '  return <h1 className="bg-clip-text text-transparent from-indigo-500 to-purple-500">Elevate your workflow</h1>;\n'
            '}\n',
            encoding="utf-8",
        )
        info = self_grill.inspect_diff(self.repo, explicit_files=["Landing.tsx"])
        self.assertIn("Landing.tsx", info["ui_paths"])
        self.assertGreaterEqual(info["ui_finding_count"], 2)
        qids = {q["id"]: q["severity"] for q in info["questions"]}
        self.assertEqual(qids.get("ui-design-contract"), "critical")
        self.assertEqual(qids.get("ui-live-browser-proof"), "critical")
        self.assertEqual(qids.get("ui-awwwards-critique"), "critical")
        self.assertIn("missing", info["ui_receipt_status"])
        # Write a stale receipt and confirm self_grill detects the SHA-256 mismatch
        rdir = self.repo / ".scratch" / "ui-gate"
        rdir.mkdir(parents=True, exist_ok=True)
        (rdir / "ui-gate-receipt.json").write_text(
            json.dumps({"ok": True, "file_hashes": {"Landing.tsx": "0" * 64}}),
            encoding="utf-8",
        )
        info_stale = self_grill.inspect_diff(self.repo, explicit_files=["Landing.tsx"])
        self.assertTrue(info_stale["ui_receipt_status"].startswith("stale"), info_stale["ui_receipt_status"])

if __name__ == "__main__":
    unittest.main()
