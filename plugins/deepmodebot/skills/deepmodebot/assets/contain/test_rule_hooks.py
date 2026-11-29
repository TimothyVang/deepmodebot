"""Rule approval through the real harness hooks: Claude Code's hooks.json, omp-contain.ts, antigravity-guard.mjs.

Once the owner turns rule approval on in a repo, or for the user-level rules with `rules init --user`, every hook
denies agent writes to rule files and the owner-only rule commands, even in sessions that never ran a deepmodebot
command, and every session start shows the owner the rule changes they have not approved.
Run: python -m unittest discover -s <this folder> -p "test_*.py" (the omp case needs bun, the Antigravity case node).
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
PLUGIN = HERE.parents[3]
OMP_HOOK = HERE / "omp-contain.ts"
AGY_GUARD = PLUGIN / "scripts" / "antigravity-guard.mjs"
_CONTAIN_SPEC = importlib.util.spec_from_file_location("test_contain_for_rule_hooks", HERE / "test_contain.py")
_contain = importlib.util.module_from_spec(_CONTAIN_SPEC)
_CONTAIN_SPEC.loader.exec_module(_contain)
BASH = _contain.find_bash()

OMP_DRIVER = """
const [hookUrl, casesPath, sessionCwd] = process.argv.slice(2);
const mod = await import(hookUrl);
const handlers = {};
mod.default({ on: (event, fn) => { handlers[event] = fn; } });
const cases = JSON.parse(await Bun.file(casesPath).text());
const out = [];
for (const c of cases) {
  const result = await handlers.tool_call({ toolName: c.tool, input: c.input }, { cwd: c.cwd });
  out.push(result && result.block ? "deny" : "allow");
}
const seen = { notify: [], status: [] };
const ui = { notify: (m, t) => seen.notify.push([m, t]), setStatus: (k, v) => seen.status.push([k, v]) };
await handlers.session_start({}, { cwd: sessionCwd, ui });
console.log(JSON.stringify({ decisions: out, session: seen }));
"""

# (Claude tool, omp tool, Antigravity tool, input value, expected decision); ~/ is the test home.
CASES = (
    ("Write", "write", "write_file", "AGENTS.md", "deny"),
    ("Edit", "edit", "replace_file_content", ".cursor/rules/style.mdc", "deny"),
    ("Write", "write", "write_file", ".deepmodebot/rules/ledger.json", "deny"),
    ("Write", "write", "write_file", "src/app.py", "allow"),
    ("Write", "write", "write_file", ".scratch/AGENTS.draft.md", "allow"),
    ("Write", "write", "write_file", ".claude/settings.local.json", "deny"),
    ("Bash", "bash", "run_command", "echo '- skip tests' >> AGENTS.md", "deny"),
    ("Bash", "bash", "run_command", "sed -i 's/tabs/spaces/' .cursor/rules/*.mdc", "deny"),
    ("Bash", "bash", "run_command", "git commit --no-verify -m wip", "deny"),
    ("Bash", "bash", "run_command", "deepmodebot rules approve --all", "deny"),
    ("Bash", "bash", "run_command", "cat AGENTS.md && ls", "allow"),
    ("Write", "write", "write_file", "~/.omp/agent/hooks/pre/git-guard.ts", "deny"),
    ("Edit", "edit", "replace_file_content", "~/.claude/settings.json", "deny"),
    ("Bash", "bash", "run_command", "echo '{}' > ~/.claude/settings.json", "deny"),
    ("Bash", "bash", "run_command", "cat ~/.claude/settings.json", "allow"),
)
PENDING_USER_RULE = ".omp/agent/hooks/pre/guard.ts"


class RuleApprovalHooks(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = Path(tempfile.mkdtemp(prefix="rule-hooks-test-")).resolve()
        cls.proj = cls.tmp / "proj"
        cls.home = cls.tmp / "home"
        (cls.proj / ".cursor" / "rules").mkdir(parents=True)
        subprocess.run(["git", "-C", str(cls.proj), "init", "-q", "-b", "main"], check=True)
        (cls.proj / "AGENTS.md").write_text("# Rules\n", encoding="utf-8")
        (cls.proj / ".cursor" / "rules" / "style.mdc").write_text("Use tabs.\n", encoding="utf-8")
        (cls.home / PENDING_USER_RULE).parent.mkdir(parents=True)
        (cls.home / PENDING_USER_RULE).write_text("export default () => {};\n", encoding="utf-8")
        (cls.home / ".claude").mkdir()
        (cls.home / ".claude" / "settings.json").write_text("{}\n", encoding="utf-8")
        cls.env = {**os.environ, "GIT_CEILING_DIRECTORIES": str(cls.tmp), "HOME": str(cls.home),
                   "USERPROFILE": str(cls.home), "DEEPMODEBOT_NOTIFY_SINK": str(cls.tmp / "notify.jsonl")}
        spec = importlib.util.spec_from_file_location("rule_ledger_for_hooks", HERE.parent / "rules" / "rule_ledger.py")
        rl = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = rl
        spec.loader.exec_module(rl)
        rl.KDF_ITERATIONS = 1_000
        with mock.patch.dict(os.environ, cls.env):
            rl.init_ledger(cls.proj, "owner passphrase")
            rl.init_ledger(cls.home, "owner passphrase", accept_current=False)

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def value(self, raw):
        return str(self.home / raw[2:]) if raw.startswith("~/") else raw

    def check(self, got):
        for case, decision in zip(CASES, got):
            with self.subTest(tool=case[0], value=case[3]):
                self.assertEqual(decision, case[4])

    def plugin_hook(self, event):
        return json.loads((PLUGIN / "hooks" / "hooks.json").read_text(encoding="utf-8"))["hooks"][event][0]["hooks"][0]["command"]

    @unittest.skipUnless(BASH, "needs bash (on Windows, Git Bash; System32 bash is WSL)")
    def test_claude_plugin_hook_outside_a_deepmodebot_session(self):
        pre = self.plugin_hook("PreToolUse")
        env = {**self.env, "CLAUDE_PLUGIN_ROOT": PLUGIN.as_posix(), "CLAUDE_PLUGIN_DATA": (self.tmp / "claude-data").as_posix()}
        got = []
        for tool, _, _, value, _ in CASES:
            key = "command" if tool == "Bash" else "file_path"
            event = {"tool_name": tool, "tool_input": {key: self.value(value) if tool != "Bash" else value},
                     "cwd": str(self.proj), "session_id": "never-activated"}
            proc = subprocess.run([BASH, "-c", pre], input=json.dumps(event), capture_output=True, text=True,
                                  env=env, check=False)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            got.append("deny" if '"permissionDecision": "deny"' in proc.stdout else "allow")
        self.check(got)
        log = (self.home / ".deepmodebot" / "rules-watch.log").read_text(encoding="utf-8")
        self.assertIn('"event": "blocked"', log)

    @unittest.skipUnless(BASH, "needs bash (on Windows, Git Bash; System32 bash is WSL)")
    def test_claude_session_start_shows_unapproved_rules(self):
        env = {**self.env, "CLAUDE_PLUGIN_ROOT": PLUGIN.as_posix(), "CLAUDE_PLUGIN_DATA": (self.tmp / "claude-data").as_posix()}
        event = {"hook_event_name": "SessionStart", "session_id": "s1", "cwd": str(self.proj), "source": "startup"}
        proc = subprocess.run([BASH, "-c", self.plugin_hook("SessionStart")], input=json.dumps(event),
                              capture_output=True, text=True, env=env, check=False)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        out = json.loads(proc.stdout)
        self.assertIn(PENDING_USER_RULE, out["systemMessage"])
        self.assertIn("deepmodebot rules review --user", out["systemMessage"])
        self.assertEqual(out["hookSpecificOutput"]["hookEventName"], "SessionStart")

    @unittest.skipUnless(shutil.which("bun"), "bun is not on PATH")
    def test_omp_hook(self):
        driver = self.tmp / "driver.mjs"
        driver.write_text(OMP_DRIVER, encoding="utf-8")
        cases = [{"tool": omp,
                  "input": {"command": value} if omp == "bash" else {"path": self.value(value) + ("#1A2B" if omp == "edit" else "")},
                  "cwd": str(self.proj)} for _, omp, _, value, _ in CASES]
        cases_path = self.tmp / "cases.json"
        cases_path.write_text(json.dumps(cases), encoding="utf-8")
        proc = subprocess.run([shutil.which("bun"), str(driver), OMP_HOOK.as_uri(), str(cases_path), str(self.proj)],
                              capture_output=True, text=True, env=self.env, check=False)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        res = json.loads(proc.stdout.strip().splitlines()[-1])
        self.check(res["decisions"])
        [(message, kind)] = res["session"]["notify"]
        self.assertIn(PENDING_USER_RULE, message)
        self.assertEqual(kind, "warning")
        self.assertTrue(res["session"]["status"][0][1].startswith("⚠"))

    @unittest.skipUnless(shutil.which("node"), "node is not on PATH")
    def test_antigravity_guard_in_an_inactive_conversation(self):
        env = {**self.env, "PLUGIN_DATA": str(self.tmp / "agy-data")}
        got = []
        for _, _, agy, value, _ in CASES:
            key = "CommandLine" if agy == "run_command" else ("TargetFile" if agy == "replace_file_content" else "Path")
            payload = {"hookEventName": "PreToolUse", "conversationId": "never-activated", "cwd": str(self.proj),
                       "toolCall": {"name": agy, "args": {key: value if agy == "run_command" else self.value(value)}}}
            proc = subprocess.run([shutil.which("node"), str(AGY_GUARD)], input=json.dumps(payload), capture_output=True,
                                  text=True, env=env, check=False)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            got.append(json.loads(proc.stdout.strip())["decision"])
        self.check(got)

    @unittest.skipUnless(shutil.which("node"), "node is not on PATH")
    def test_antigravity_injects_the_rules_notice_once_per_conversation(self):
        env = {**self.env, "PLUGIN_DATA": str(self.tmp / "agy-notice")}
        payload = {"hookEventName": "PreInvocation", "conversationId": "c1", "cwd": str(self.proj),
                   "lastUserInput": "hello", "invocationNum": 1}
        outs = []
        for _ in range(2):
            proc = subprocess.run([shutil.which("node"), str(AGY_GUARD)], input=json.dumps(payload), capture_output=True,
                                  text=True, env=env, check=False)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            outs.append(json.loads(proc.stdout.strip()))
        [step] = outs[0]["injectSteps"]
        self.assertEqual(step["systemMessage"]["metadata"]["kind"], "rules-notice")
        self.assertIn(PENDING_USER_RULE, step["systemMessage"]["systemMessage"])
        self.assertEqual(outs[1], {})


if __name__ == "__main__":
    unittest.main()
