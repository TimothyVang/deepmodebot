"""Unit tests for assets/agentic-loop/agentic_loop.py.

Run: python -B -m unittest discover -s <this dir> -p "test_*.py"
"""

from __future__ import annotations

import json
import os
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True

HERE = Path(__file__).resolve().parent
SCRIPT = HERE / "agentic_loop.py"


def _rmtree(path: Path) -> None:
    for folder, _, files in os.walk(path):
        for name in files:
            try:
                os.chmod(os.path.join(folder, name), stat.S_IREAD | stat.S_IWRITE)
            except OSError:
                pass
    shutil.rmtree(path, ignore_errors=True)


VALID_PR_BODY = """## Intent
Add deterministic agentic-loop primitives check and friction logging.

Door: two-way
Cleanup: none

## Why
Prevents architectural drift and captures recurring workflow friction automatically.

## Testing
- Ran `python -B -m unittest` (all passing); test expectations unchanged.

## System recap
Risk: medium
Touches: core (extends)

```mermaid
sequenceDiagram
    Agent->>LoopGate: hook-check
    LoopGate-->>Agent: allow
```
"""


class AgenticLoopTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = Path(tempfile.mkdtemp(prefix="agentic-loop-test-")).resolve()
        self.addCleanup(_rmtree, self.tmp)
        self.repo = self.tmp / "repo"
        self.repo.mkdir()
        subprocess.run(["git", "init", "-q", "-b", "main"], cwd=self.repo, check=True)
        subprocess.run(["git", "config", "user.email", "test@example.com"], cwd=self.repo, check=True)
        subprocess.run(["git", "config", "user.name", "Test User"], cwd=self.repo, check=True)
        (self.repo / "src").mkdir()
        (self.repo / "src" / "app.py").write_text("def run():\n    return 1\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repo, check=True)
        subprocess.run(["git", "commit", "-q", "-m", "init"], cwd=self.repo, check=True)

    def run_cli(self, *args: str, env_extra: dict[str, str] | None = None) -> subprocess.CompletedProcess[str]:
        env = {**os.environ, "PYTHONDONTWRITEBYTECODE": "1"}
        if env_extra:
            env.update(env_extra)
        return subprocess.run(
            [sys.executable, "-B", str(SCRIPT), *args],
            cwd=self.repo,
            capture_output=True,
            text=True,
            encoding="utf-8",
            timeout=20,
            env=env,
        )

    def test_primitives_init_check_rejects_broken_paths_long_summary_and_superseded_adr(self) -> None:
        init = self.run_cli("primitives", "init", "--root", str(self.repo), "--json")
        self.assertEqual(init.returncode, 0, init.stdout + init.stderr)
        ok = self.run_cli("primitives", "check", "--root", str(self.repo), "--json")
        self.assertEqual(ok.returncode, 0, ok.stdout + ok.stderr)

        adr_dir = self.repo / "docs" / "adr"
        adr_dir.mkdir(parents=True)
        (adr_dir / "0001-old.md").write_text(
            "# 0001: Old\nStatus: superseded by 0002\nDate: 2026-12-01\n## Decision\nOld.\n## Why\nOld.\n## Revisit if\nNever.\n",
            encoding="utf-8",
        )
        (adr_dir / "0002-new.md").write_text(
            "# 0002: New\nStatus: accepted\nDate: 2026-12-02\n## Decision\nUse primitives.\n## Why\nClarity.\n## Revisit if\nStack changes.\n",
            encoding="utf-8",
        )

        bad_yaml = (
            "primitives:\n"
            "  - id: core\n"
            "    name: Core\n"
            "    group: core\n"
            "    summary: " + ("x" * 130) + "\n"
            "    code: [src, missing/path]\n"
            "    adrs: [docs/adr/0001-old.md]\n"
        )
        (self.repo / ".deepmodebot" / "primitives.yaml").write_text(bad_yaml, encoding="utf-8")
        bad = self.run_cli("primitives", "check", "--root", str(self.repo), "--json")
        self.assertEqual(bad.returncode, 1)
        payload = json.loads(bad.stdout)
        joined = "\n".join(payload["errors"])
        self.assertIn("max 120", joined)
        self.assertIn("missing/path", joined)
        self.assertIn("superseded ADR", joined)

    def test_primitives_classify_rolls_up_risk_and_adrs(self) -> None:
        adr_dir = self.repo / "docs" / "adr"
        adr_dir.mkdir(parents=True)
        (adr_dir / "0001-core.md").write_text(
            "# 0001: Core\nStatus: accepted\nDate: 2026-12-02\n## Decision\nKeep core pure.\n## Why\nSpeed.\n## Revisit if\nNeed async.\n",
            encoding="utf-8",
        )
        (self.repo / ".deepmodebot").mkdir(exist_ok=True)
        (self.repo / ".deepmodebot" / "primitives.yaml").write_text(
            "primitives:\n"
            "  - id: core\n"
            "    name: Core\n"
            "    group: core\n"
            "    summary: Core application logic\n"
            "    code: [src]\n"
            "    docs: []\n"
            "    adrs: [docs/adr/0001-core.md]\n",
            encoding="utf-8",
        )
        res_ext = self.run_cli("primitives", "classify", "--root", str(self.repo), "--files", "src/app.py", "--json")
        self.assertEqual(res_ext.returncode, 0)
        ext = json.loads(res_ext.stdout)
        self.assertEqual(ext["rollup"], "extends")
        self.assertEqual(ext["risk"], "medium")
        self.assertEqual(ext["adrs_to_read"], ["docs/adr/0001-core.md"])
        self.assertIn("<!-- system-recap:start -->", ext["recap_markdown"])

        res_hi = self.run_cli("primitives", "classify", "--root", str(self.repo), "--files", "src/auth_token.py", "--json")
        hi = json.loads(res_hi.stdout)
        self.assertEqual(hi["risk"], "high")
        self.assertEqual(hi["recommended_door"], "one-way")

    def test_adr_check_catches_collisions_missing_revisit_and_dangling_supersede(self) -> None:
        adr_dir = self.repo / "docs" / "decisions"
        adr_dir.mkdir(parents=True)
        (adr_dir / "0001-a.md").write_text("# 0001: A\nStatus: accepted\nDate: 2026-12-01\n## Decision\nDo A.\n## Why\nGood.\n", encoding="utf-8")
        (adr_dir / "0001-b.md").write_text("# 0001: B\nStatus: superseded by 0099\nDate: 2026-12-01\n## Decision\nDo B.\n## Why\nGood.\n## Revisit if\nLater.\n", encoding="utf-8")
        res = self.run_cli("adr", "check", "--root", str(self.repo), "--json")
        self.assertEqual(res.returncode, 1)
        errs = "\n".join(json.loads(res.stdout)["errors"])
        self.assertIn("collision 0001", errs)
        self.assertIn("Revisit if", errs)
        self.assertIn("0099", errs)

    def test_pr_contract_validation_mermaid_and_orphan_cleanup_todo(self) -> None:
        good = self.run_cli("pr-check", "--root", str(self.repo), "--body", VALID_PR_BODY, "--json")
        self.assertEqual(good.returncode, 0, good.stdout + good.stderr)

        bad_body = "## Intent\nFix\nDoor: one-way\nCleanup: needed\n## Why\nBecause\n## Testing\nRan\n## System recap\nRisk: low\nTouches: core (extends)\n```mermaid\nsequenceDiagram\nA->>B: bad;semi\n```\n"
        bad = self.run_cli("pr-check", "--root", str(self.repo), "--body", bad_body, "--json")
        self.assertEqual(bad.returncode, 1)
        errs = "\n".join(json.loads(bad.stdout)["errors"])
        self.assertIn("linked issue number", errs)
        self.assertIn("one-way doors must be medium or high", errs)
        self.assertIn("';'", errs)

        (self.repo / "src" / "app.py").write_text("def run():\n    # TODO: remove this later\n    return 2\n", encoding="utf-8")
        orphan = self.run_cli("pr-check", "--root", str(self.repo), "--body", VALID_PR_BODY, "--diff-check", "--json")
        self.assertEqual(orphan.returncode, 1)
        self.assertIn("untracked cleanup comment", orphan.stdout)

    def test_ship_tick_state_machine_and_deploy_check(self) -> None:
        cfg_path = self.repo / ".deepmodebot" / "ship-pr.json"
        cfg_path.parent.mkdir(exist_ok=True)
        cfg_path.write_text(
            '// Ship policy\n{"reviewers":{"low":[],"medium":["codex"],"high":["codex"]},"humanApprovalFor":["high"],"autoMergeFor":["low","medium"],"mergeMethod":"squash","deployCheck":["'
            + sys.executable.replace("\\", "/")
            + '","-B","-c","import os,sys; sys.exit(0 if os.environ.get(\'SHIP_PR_SHA\')==\'deadbeef\' else 1)"]}\n',
            encoding="utf-8",
        )
        state_file = self.tmp / "state.json"

        # 1. Draft -> mark-ready (exit 10)
        state_file.write_text(json.dumps({"state": "OPEN", "isDraft": True, "mergeable": "MERGEABLE", "mergeStateStatus": "CLEAN"}), encoding="utf-8")
        r1 = self.run_cli("ship-tick", "--root", str(self.repo), "--input", str(state_file), "--risk", "low", "--json")
        self.assertEqual(r1.returncode, 10)
        p1 = json.loads(r1.stdout)
        self.assertEqual(p1["action"], "mark-ready")
        self.assertIn("simplify", p1["reason"].lower())

        # 2. One-way door escalates to high -> park-human (exit 0)
        state_file.write_text(json.dumps({"state": "OPEN", "isDraft": False, "mergeable": "MERGEABLE", "mergeStateStatus": "CLEAN", "reviews": [{"author": "codex", "state": "COMMENTED"}]}), encoding="utf-8")
        r2 = self.run_cli("ship-tick", "--root", str(self.repo), "--input", str(state_file), "--risk", "low", "--door", "one-way", "--json")
        self.assertEqual(r2.returncode, 0)
        self.assertEqual(json.loads(r2.stdout)["action"], "park-human")

        # 3. Medium with green review -> ready-to-merge (exit 10)
        r3 = self.run_cli("ship-tick", "--root", str(self.repo), "--input", str(state_file), "--risk", "medium", "--door", "two-way", "--json")
        self.assertEqual(r3.returncode, 10)
        self.assertEqual(json.loads(r3.stdout)["action"], "ready-to-merge")

        # 4. Merged -> verify-deploy, then --verify-deploy runs deployCheck with SHIP_PR_SHA -> done
        state_file.write_text(json.dumps({"state": "MERGED", "mergeSha": "deadbeef"}), encoding="utf-8")
        r4 = self.run_cli("ship-tick", "--root", str(self.repo), "--input", str(state_file), "--json")
        self.assertEqual(r4.returncode, 10)
        self.assertEqual(json.loads(r4.stdout)["action"], "verify-deploy")
        r5 = self.run_cli("ship-tick", "--root", str(self.repo), "--input", str(state_file), "--verify-deploy", "--json")
        self.assertEqual(r5.returncode, 0, r5.stdout + r5.stderr)
        self.assertEqual(json.loads(r5.stdout)["action"], "done")

    def test_friction_log_dedupe_secret_block_sweep_and_hook_stop(self) -> None:
        # Stop hook blocks when dirty and no friction logged
        blk = self.run_cli("hook-check", "--root", str(self.repo), "--event", "stop", "--session", "s1", "--dirty", "--require-friction", "--json")
        self.assertTrue(json.loads(blk.stdout)["block"])

        # Secret rejection
        sec = self.run_cli(
            "friction", "file", "--root", str(self.repo), "--title", "Token fail",
            "--what", "Used ghp_1234567890123456789012345", "--wanted", "Auth works",
            "--repro", "Run cli", "--cost", "5m", "--priority", "P1", "--session", "s1", "--json",
        )
        self.assertEqual(sec.returncode, 1)

        # File durable P1 + dedupe
        f1 = self.run_cli(
            "friction", "file", "--root", str(self.repo), "--title", "Slow seed script",
            "--what", "Seeding DB takes 4 manual clicks", "--wanted", "One-command seed CLI",
            "--repro", "Run dev and log in", "--cost", "8 min per PR",
            "--files", "src/app.py", "--priority", "P1", "--session", "s1", "--json",
        )
        self.assertEqual(f1.returncode, 0, f1.stdout + f1.stderr)
        self.assertEqual(json.loads(f1.stdout)["action"], "filed")

        f2 = self.run_cli(
            "friction", "file", "--root", str(self.repo), "--title", "Slow seed script",
            "--what", "Seeding DB takes 4 manual clicks", "--wanted", "One-command seed CLI",
            "--repro", "Run dev and log in", "--cost", "8 min per PR",
            "--files", "src/app.py", "--priority", "P1", "--session", "s1", "--json",
        )
        self.assertEqual(json.loads(f2.stdout)["action"], "reused")

        # File needs-decision P0 -> sweep parks it separately from actionable batch
        self.run_cli(
            "friction", "file", "--root", str(self.repo), "--title", "Public pricing change",
            "--what", "Pricing table mismatch", "--wanted", "Product call on tier",
            "--repro", "Open /pricing", "--cost", "blocks release",
            "--priority", "P0", "--needs-decision", "--session", "s1", "--json",
        )
        sw = json.loads(self.run_cli("friction", "sweep", "--root", str(self.repo), "--json").stdout)
        self.assertEqual(len(sw["parked_needs_decision"]), 1)
        self.assertEqual(sw["next_batch"][0]["title"], "Slow seed script")

        # Stop hook now allows session s1
        ok = self.run_cli("hook-check", "--root", str(self.repo), "--event", "stop", "--session", "s1", "--dirty", "--require-friction", "--json")
        self.assertFalse(json.loads(ok.stdout)["block"])

        # Another session s2 requires its own friction none --checked (>= 20 chars)
        short_none = self.run_cli("friction", "none", "--root", str(self.repo), "--session", "s2", "--checked", "ok", "--json")
        self.assertEqual(short_none.returncode, 1)
        good_none = self.run_cli(
            "friction", "none", "--root", str(self.repo), "--session", "s2",
            "--checked", "Checked test runtime, context bloat, and docs accuracy: zero papercuts.", "--json",
        )
        self.assertEqual(good_none.returncode, 0)
        ok2 = self.run_cli("hook-check", "--root", str(self.repo), "--event", "stop", "--session", "s2", "--dirty", "--require-friction", "--json")
        self.assertFalse(json.loads(ok2.stdout)["block"])

        # Friction sweep branches (friction-log/*) auto-skip friction requirement to prevent infinite recursion
        subprocess.run(["git", "checkout", "-q", "-b", "friction-log/sweep-20261202"], cwd=self.repo, check=True)
        sw_skip = json.loads(
            self.run_cli("hook-check", "--root", str(self.repo), "--event", "stop", "--session", "s3", "--dirty", "--require-friction", "--json").stdout
        )
        self.assertFalse(sw_skip["block"], sw_skip)
        self.assertIn("friction-log", sw_skip["status"])

    def test_hook_check_pre_pr_and_pre_merge_gates(self) -> None:
        # pre-pr without body blocks
        no_body = json.loads(
            self.run_cli("hook-check", "--root", str(self.repo), "--event", "pre-pr", "--cmd", "gh pr create --title test", "--json").stdout
        )
        self.assertTrue(no_body["block"])

        # pre-pr with valid body file allows
        bf = self.tmp / "pr.md"
        bf.write_text(VALID_PR_BODY, encoding="utf-8")
        ok_pr = json.loads(
            self.run_cli("hook-check", "--root", str(self.repo), "--event", "pre-pr", "--cmd", f'gh pr create --title test --body-file "{bf}"', "--json").stdout
        )
        self.assertFalse(ok_pr["block"], ok_pr)

        # pre-merge touching auth file blocks autonomous merge until human approved
        (self.repo / "src" / "auth_guard.py").write_text("SECRET = True\n", encoding="utf-8")
        blk_merge = json.loads(
            self.run_cli("hook-check", "--root", str(self.repo), "--event", "pre-merge", "--cmd", "gh pr merge 42 --squash", "--json").stdout
        )
        self.assertTrue(blk_merge["block"])
        self.assertIn("risk=high", blk_merge["reason"])

        ok_merge = json.loads(
            self.run_cli(
                "hook-check", "--root", str(self.repo), "--event", "pre-merge", "--cmd", "gh pr merge 42 --squash",
                "--json", env_extra={"DEEPMODEBOT_HUMAN_APPROVED": "1"},
            ).stdout
        )
        self.assertFalse(ok_merge["block"], ok_merge)


if __name__ == "__main__":
    unittest.main()
