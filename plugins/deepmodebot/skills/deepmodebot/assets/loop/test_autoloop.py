"""End-to-end tests for assets/loop/autoloop.py (5-hour autonomous closed-loop engine).

Uses a deterministic local Python stub via --harness-cmd so zero model tokens are spent.
Run: python -B -m unittest discover -s <this dir> -p "test_autoloop.py"
"""

from __future__ import annotations

import importlib.util
import json
import os
import shutil
import stat
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path

sys.dont_write_bytecode = True

HERE = Path(__file__).resolve().parent
AUTOLOOP = HERE / "autoloop.py"
LOOP_PY = HERE / "loop.py"
AGENTIC_LOOP = HERE.parent / "agentic-loop" / "agentic_loop.py"

def _load_autoloop():
    spec = importlib.util.spec_from_file_location("dmb_test_autoloop_mod", AUTOLOOP)
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


al_mod = _load_autoloop()


def _rmtree(path: Path) -> None:
    for folder, _, files in os.walk(path):
        for name in files:
            try:
                os.chmod(os.path.join(folder, name), stat.S_IREAD | stat.S_IWRITE)
            except OSError:
                pass
    shutil.rmtree(path, ignore_errors=True)


STUB_SCRIPT = r'''
import os, sys
from pathlib import Path

prompt = sys.stdin.read()
mode = os.environ.get("AUTOLOOP_STUB_MODE", "good")
counter_file = Path(".scratch/autoloop/stub_calls.txt")
counter_file.parent.mkdir(parents=True, exist_ok=True)
calls = int(counter_file.read_text(encoding="utf-8").strip()) if counter_file.exists() else 0
calls += 1
counter_file.write_text(str(calls), encoding="utf-8")

# Verify prompt always carries routing + Spec-to-100 directives
assert "spec_rubric.py" in prompt and "Auto-routed mode:" in prompt, "missing required loop prompt context"

if mode == "fail_first_wave" and "Unstable task" in prompt:
    Path("src/bad_temp.py").write_text("BROKEN\n", encoding="utf-8")
    Path("tests_ok.flag").write_text("FAIL\n", encoding="utf-8")
    print("simulated failing wave")
    sys.exit(0)

if "Add widget alpha" in prompt:
    Path("src/alpha.py").write_text("def alpha() -> int:\n    return 1\n", encoding="utf-8")
elif "Add widget beta" in prompt:
    Path("src/beta.py").write_text("def beta() -> int:\n    return 2\n", encoding="utf-8")
else:
    Path(f"src/wave_{calls}.py").write_text(f"WAVE = {calls}\n", encoding="utf-8")

Path("tests_ok.flag").write_text("OK\n", encoding="utf-8")
print(f"stub completed call {calls}")
'''


class AutoloopTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = Path(tempfile.mkdtemp(prefix="dmb-autoloop-test-")).resolve()
        self.addCleanup(_rmtree, self.tmp)
        self.remote = self.tmp / "remote.git"
        self.repo = self.tmp / "repo"
        self.stub = self.tmp / "stub_harness.py"
        self.stub.write_text(STUB_SCRIPT, encoding="utf-8")

        subprocess.run(["git", "init", "--bare", "-q", str(self.remote)], check=True)
        self.repo.mkdir()
        subprocess.run(["git", "init", "-q", "-b", "main"], cwd=self.repo, check=True)
        subprocess.run(["git", "config", "user.email", "test@example.com"], cwd=self.repo, check=True)
        subprocess.run(["git", "config", "user.name", "Test User"], cwd=self.repo, check=True)
        (self.repo / "src").mkdir()
        (self.repo / "src" / "app.py").write_text("def run() -> int:\n    return 1\n", encoding="utf-8")
        (self.repo / "tests_ok.flag").write_text("OK\n", encoding="utf-8")
        (self.repo / ".gitignore").write_text(".scratch/\n__pycache__/\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repo, check=True)
        subprocess.run(["git", "commit", "-q", "-m", "init"], cwd=self.repo, check=True)
        subprocess.run(["git", "remote", "add", "origin", str(self.remote)], cwd=self.repo, check=True)
        subprocess.run(["git", "push", "-q", "-u", "origin", "main"], cwd=self.repo, check=True)

        self.check_cmd = (
            f'"{sys.executable}" -B -c "from pathlib import Path; import sys; '
            "sys.exit(0 if Path('tests_ok.flag').read_text(encoding='utf-8').strip() == 'OK' else 1)\""
        )
        self.harness_cmd = f'"{sys.executable}" -B "{self.stub}"'

    def run_cli(
        self,
        *args: str,
        script: Path = AUTOLOOP,
        env_extra: dict[str, str] | None = None,
    ) -> subprocess.CompletedProcess[str]:
        env = {**os.environ, "PYTHONDONTWRITEBYTECODE": "1"}
        if env_extra:
            env.update(env_extra)
        return subprocess.run(
            [sys.executable, "-B", str(script), *args],
            cwd=self.repo,
            capture_output=True,
            text=True,
            encoding="utf-8",
            timeout=60,
            env=env,
        )

    def test_priority_order_and_needs_decision_parking(self) -> None:
        # Queue P2 then P0 in roadmap
        self.assertEqual(
            self.run_cli("queue-add", "--root", str(self.repo), "--title", "Low item", "--prompt", "Low work", "--priority", "P2", "--json").returncode,
            0,
        )
        self.assertEqual(
            self.run_cli("queue-add", "--root", str(self.repo), "--title", "Urgent item", "--prompt", "High work", "--priority", "P0", "--json").returncode,
            0,
        )
        # File a P0 needs-decision friction item (must be parked) and a P1 actionable friction item
        self.assertEqual(
            self.run_cli(
                "friction", "file", "--root", str(self.repo), "--title", "Public pricing call",
                "--what", "Pricing mismatch", "--wanted", "Product signoff", "--repro", "Open page",
                "--cost", "release block", "--priority", "P0", "--needs-decision", "--session", "t1", "--json",
                script=AGENTIC_LOOP,
            ).returncode,
            0,
        )
        f1 = self.run_cli(
            "friction", "file", "--root", str(self.repo), "--title", "Slow seed command",
            "--what", "Takes 5 minutes", "--wanted", "10s CLI seed", "--repro", "Run seed",
            "--cost", "5m per PR", "--priority", "P1", "--session", "t1", "--json",
            script=AGENTIC_LOOP,
        )
        self.assertEqual(f1.returncode, 0, f1.stdout + f1.stderr)
        fid = json.loads(f1.stdout)["id"]

        # Add steer + break check
        self.assertEqual(self.run_cli("steer", "Prioritize checkout latency", "--root", str(self.repo)).returncode, 0)
        (self.repo / "tests_ok.flag").write_text("FAIL\n", encoding="utf-8")

        # Tier 0: REPAIR_BROKEN_GATE wins over steer, friction, and roadmap
        p0 = json.loads(self.run_cli("plan", "--root", str(self.repo), "--check", self.check_cmd, "--json").stdout)
        self.assertEqual(p0["wave"]["tier"], "REPAIR_BROKEN_GATE")

        # Fix check -> Tier 1: OPERATOR_STEER wins
        (self.repo / "tests_ok.flag").write_text("OK\n", encoding="utf-8")
        p1 = json.loads(self.run_cli("plan", "--root", str(self.repo), "--check", self.check_cmd, "--json").stdout)
        self.assertEqual(p1["wave"]["tier"], "OPERATOR_STEER")
        self.assertIn("checkout latency", p1["wave"]["title"])

        # Clear steer -> Tier 2: FRICTION_SWEEP picks P1 actionable and skips P0 needs-decision
        (self.repo / ".scratch" / "autoloop" / "steer.txt").unlink()
        p2 = json.loads(self.run_cli("plan", "--root", str(self.repo), "--check", self.check_cmd, "--json").stdout)
        self.assertEqual(p2["wave"]["tier"], "FRICTION_SWEEP")
        self.assertIn("Slow seed command", p2["wave"]["title"])

        # Resolve friction -> Tier 3: ROADMAP_QUEUE picks P0 before P2
        self.assertEqual(
            self.run_cli("friction", "resolve", "--root", str(self.repo), "--id", fid, "--resolution", "fixed", "--json", script=AGENTIC_LOOP).returncode,
            0,
        )
        p3 = json.loads(self.run_cli("plan", "--root", str(self.repo), "--check", self.check_cmd, "--json").stdout)
        self.assertEqual(p3["wave"]["tier"], "ROADMAP_QUEUE")
        self.assertEqual(p3["wave"]["title"], "Urgent item")

        # Clear roadmap -> Tier 4: HIGHEST_VALUE_DISCOVERY
        (self.repo / ".scratch" / "autoloop" / "roadmap_queue.json").write_text("[]\n", encoding="utf-8")
        p4 = json.loads(self.run_cli("plan", "--root", str(self.repo), "--check", self.check_cmd, "--json").stdout)
        self.assertEqual(p4["wave"]["tier"], "HIGHEST_VALUE_DISCOVERY")

    def test_autoroute_and_sensitive_escalation(self) -> None:
        ui_route = al_mod.route_wave(
            self.repo,
            {"tier": "ROADMAP_QUEUE", "title": "Polish React dashboard UI layout", "prompt": "Fix mobile CSS grid spacing", "files": ["src/app.py"]},
        )
        self.assertEqual(ui_route["door"], "two-way")
        self.assertEqual(ui_route["risk"], "low")
        self.assertTrue(any("frontend-ui" in s for s in ui_route["reference_skills"]), ui_route["reference_skills"])

        auth_route = al_mod.route_wave(
            self.repo,
            {"tier": "ROADMAP_QUEUE", "title": "Rotate JWT OAuth signing key", "prompt": "Change auth token validation and billing migration", "files": ["src/auth.py"]},
        )
        self.assertEqual(auth_route["risk"], "high")
        self.assertEqual(auth_route["door"], "one-way")

    def test_continuous_multi_wave_auto_push_and_branch_safety(self) -> None:
        self.run_cli("queue-add", "--root", str(self.repo), "--title", "Add widget alpha", "--prompt", "Implement alpha helper", "--priority", "P0")
        self.run_cli("queue-add", "--root", str(self.repo), "--title", "Add widget beta", "--prompt", "Implement beta helper", "--priority", "P1")

        res = self.run_cli(
            "run", "--root", str(self.repo), "--hours", "5", "--max-waves", "2", "--cooldown", "0",
            "--auto-push", "--check", self.check_cmd, "--fast-check", "", "--harness-cmd", self.harness_cmd, "--json",
        )
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        payload = json.loads(res.stdout)
        self.assertTrue(payload["ok"])
        self.assertTrue(payload["branch"].startswith("autoloop/"), payload)
        self.assertEqual(payload["waves_completed"], 2)
        self.assertEqual(len(payload["commits_pushed"]), 2)
        self.assertEqual(payload["deferred_count"], 0)

        # Verify remote bare repo actually received both commits on the autoloop branch (main untouched)
        cnt = subprocess.run(
            ["git", "--git-dir", str(self.remote), "rev-list", "--count", f"main..{payload['branch']}"],
            capture_output=True, text=True, check=True,
        ).stdout.strip()
        self.assertEqual(int(cnt), 2)
        # Verify .scratch was NEVER committed
        committed_files = subprocess.run(
            ["git", "--git-dir", str(self.remote), "ls-tree", "-r", "--name-only", payload["branch"]],
            capture_output=True, text=True, check=True,
        ).stdout.splitlines()
        self.assertIn("src/alpha.py", committed_files)
        self.assertIn("src/beta.py", committed_files)
        self.assertFalse(any(f.startswith(".scratch/") for f in committed_files), committed_files)

        # Verify observability files
        hb = json.loads((self.repo / ".scratch" / "autoloop" / "heartbeat.json").read_text(encoding="utf-8"))
        self.assertEqual(hb["state"], "completed_max_waves")
        self.assertEqual(hb["waves_completed"], 2)
        self.assertTrue((self.repo / ".scratch" / "autoloop" / "STATUS.md").is_file())
        hist_lines = (self.repo / ".scratch" / "autoloop" / "history.jsonl").read_text(encoding="utf-8").strip().splitlines()
        self.assertEqual(len(hist_lines), 2)

    def test_rollback_defer_and_advance_to_next_highest_value_wave(self) -> None:
        self.run_cli("queue-add", "--root", str(self.repo), "--title", "Unstable task", "--prompt", "Will fail check twice", "--priority", "P0")
        self.run_cli("queue-add", "--root", str(self.repo), "--title", "Add widget beta", "--prompt", "Implement beta helper", "--priority", "P1")

        res = self.run_cli(
            "run", "--root", str(self.repo), "--hours", "5", "--max-waves", "3", "--cooldown", "0",
            "--auto-push", "--check", self.check_cmd, "--fast-check", "", "--harness-cmd", self.harness_cmd, "--json",
            env_extra={"AUTOLOOP_STUB_MODE": "fail_first_wave"},
        )
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        payload = json.loads(res.stdout)
        # Attempt 1 fails -> retry, Attempt 2 fails -> rollback + defer, Wave 3 completes beta and pushes!
        self.assertEqual(payload["deferred_count"], 1, payload)
        self.assertEqual(payload["waves_completed"], 1, payload)
        self.assertEqual(len(payload["commits_pushed"]), 1, payload)
        self.assertFalse((self.repo / "src" / "bad_temp.py").exists())
        self.assertTrue((self.repo / "src" / "beta.py").is_file())

        # Deferred friction item must be parked as needs_decision so it does NOT re-trigger Tier 2
        sw = json.loads(self.run_cli("friction", "sweep", "--root", str(self.repo), "--json", script=AGENTIC_LOOP).stdout)
        self.assertEqual(len(sw["next_batch"]), 0)
        self.assertEqual(len(sw["parked_needs_decision"]), 1)

    def test_guards_deadline_stop_rival_pid_env_and_tail_rate_limit(self) -> None:
        # 1. Expired deadline exits cleanly with completed_window
        past = str(time.time() - 10)
        exp = self.run_cli("run", "--root", str(self.repo), "--deadline-epoch", past, "--harness-cmd", self.harness_cmd, "--json")
        self.assertEqual(exp.returncode, 0, exp.stdout + exp.stderr)
        hb = json.loads((self.repo / ".scratch" / "autoloop" / "heartbeat.json").read_text(encoding="utf-8"))
        self.assertEqual(hb["state"], "completed_window")

        # 2. STOP sentinel halts gracefully
        self.assertEqual(self.run_cli("stop", "--root", str(self.repo)).returncode, 0)
        stp = self.run_cli("run", "--root", str(self.repo), "--hours", "5", "--harness-cmd", self.harness_cmd, "--json")
        self.assertEqual(stp.returncode, 0)
        hb2 = json.loads((self.repo / ".scratch" / "autoloop" / "heartbeat.json").read_text(encoding="utf-8"))
        self.assertEqual(hb2["state"], "stopped_by_operator")
        (self.repo / ".scratch" / "autoloop" / "STOP").unlink()

        # 3. Rival-PID guard blocks another live PID and ignores terminal states
        hb_path = self.repo / ".scratch" / "autoloop" / "heartbeat.json"
        rival_proc = subprocess.Popen([sys.executable, "-B", "-c", "import time; time.sleep(15)"])
        try:
            hb_path.write_text(json.dumps({"pid": rival_proc.pid, "state": "running_wave"}), encoding="utf-8")
            self.assertIsNotNone(al_mod.check_rival_daemon(self.repo))
            hb_path.write_text(json.dumps({"pid": rival_proc.pid, "state": "completed_window"}), encoding="utf-8")
            self.assertIsNone(al_mod.check_rival_daemon(self.repo))
        finally:
            rival_proc.terminate()
            rival_proc.wait(timeout=5)
        # 4. Sanitized child env strips API keys and isolates TMP
        old_key = os.environ.get("OPENAI_API_KEY")
        os.environ["OPENAI_API_KEY"] = "sk-test-secret"
        try:
            cenv = al_mod.build_child_env(self.repo)
            self.assertNotIn("OPENAI_API_KEY", cenv)
            self.assertEqual(cenv["PYTHONDONTWRITEBYTECODE"], "1")
            self.assertIn(".scratch", cenv["TMP"])
        finally:
            if old_key is None:
                os.environ.pop("OPENAI_API_KEY", None)
            else:
                os.environ["OPENAI_API_KEY"] = old_key

        # 5. Tail-only rate-limit detection avoids false positives in early logs
        huge_ok = "historical line mentioning 429 once\n" + ("normal build output\n" * 300)
        self.assertEqual(al_mod.classify_tail_failure("", huge_ok), (None, None))
        kind, wait = al_mod.classify_tail_failure("HTTP 429 Too Many Requests\nRetry-After: 45", "")
        self.assertEqual(kind, "rate_limit")
        self.assertEqual(wait, 45.0)
        q_kind, _ = al_mod.classify_tail_failure("Error: quota exhausted for current period", "")
        self.assertEqual(q_kind, "quota_exhausted")

        # 6. loop.py delegates `loop.py autoloop plan`
        deleg = self.run_cli("autoloop", "plan", "--root", str(self.repo), "--no-probe-gates", "--json", script=LOOP_PY)
        self.assertEqual(deleg.returncode, 0, deleg.stdout + deleg.stderr)
        self.assertTrue(json.loads(deleg.stdout)["ok"])


if __name__ == "__main__":
    unittest.main()
