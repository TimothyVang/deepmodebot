"""Tests for the containment guards (claude_guard.py behind claude-guard.sh, and omp-contain.ts).

Run: python -m unittest discover -s <this folder> -p "test_*.py"
The omp hook cases need `bun` on PATH and are skipped without it.
"""
import json
import os
import shutil
import stat
import subprocess
import sys
import tempfile
import time
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

HERE = Path(__file__).resolve().parent
GUARD = HERE / "claude_guard.py"
ENTRY = HERE / "claude-guard.sh"
PLUGIN = HERE.parents[3]  # plugins/deepmodebot
HOOK = HERE / "omp-contain.ts"
AGY_GUARD = PLUGIN / "scripts" / "antigravity-guard.mjs"
CASES = json.loads((HERE / "holdout_guard_cases.json").read_text(encoding="utf-8"))
HOOK_WORKERS = 8
BLOCK_PREFIX = "deepmodebot anti-reward-hacking guard blocked"
CASELESS_FS = sys.platform in ("win32", "darwin")

DRIVER = """
const [hookUrl, casesPath] = process.argv.slice(2);
const mod = await import(hookUrl);
const handlers = {};
mod.default({ on: (event, fn) => { handlers[event] = fn; } });
const cases = JSON.parse(await Bun.file(casesPath).text());
const out = [];
for (const c of cases) {
  const result = c.tool === "before_subagent_spawn"
    ? await handlers.before_subagent_spawn(c.input)
    : await handlers.tool_call({ toolName: c.tool, input: c.input }, { cwd: c.cwd });
  out.push(result ?? null);
}
console.log(JSON.stringify(out));
"""


def git(cwd, *args):
    subprocess.run(["git", "-C", str(cwd), "-c", "user.name=t", "-c", "user.email=t@example.com", *args],
                   check=True, capture_output=True)


def find_bash():
    """On Windows, System32\\bash.exe is WSL and cannot see Windows paths; use the bash beside git."""
    bash = shutil.which("bash")
    if os.name != "nt" or (bash and "system32" not in bash.lower()):
        return bash
    git_exe = shutil.which("git")
    for rel in ("../bin/bash.exe", "../usr/bin/bash.exe", "../../bin/bash.exe"):
        candidate = os.path.normpath(os.path.join(os.path.dirname(git_exe), rel)) if git_exe else ""
        if candidate and os.path.exists(candidate):
            return candidate
    return None


def remove_tree(path):
    """git marks its object files read-only, which stops shutil.rmtree on Windows and leaves the folder behind."""
    for folder, _, files in os.walk(path):
        for name in files:
            os.chmod(os.path.join(folder, name), stat.S_IREAD | stat.S_IWRITE)
    shutil.rmtree(path, ignore_errors=True)


class GuardCase(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = Path(tempfile.mkdtemp(prefix="contain-test-")).resolve()
        cls.proj = cls.tmp / "proj"
        cls.proj.mkdir()
        git(cls.proj, "init", "-q", "-b", "main")
        git(cls.proj, "commit", "-q", "--allow-empty", "-m", "init")
        cls.inner = cls.proj / ".worktrees" / "wt"
        git(cls.proj, "worktree", "add", "-q", "--detach", str(cls.inner))
        cls.ext = cls.tmp / "ext"
        git(cls.proj, "worktree", "add", "-q", "--detach", str(cls.ext))
        cls.outside = cls.tmp / "outside"
        cls.outside.mkdir()
        cls.claude_dir = cls.tmp / "claude"
        # The temp folder may sit inside a git repo (TMP pointed at <repo>/.scratch/tmp): stop git's upward search
        # there, so `outside` really is outside git.
        cls.env = {**os.environ, "GIT_CEILING_DIRECTORIES": str(cls.tmp)}
        for name in ("TEAMWORK_RUN_ID", "SWARM_ID", "DEEPMODEBOT_SUBAGENT_DEPTH", "DEEPMODEBOT_MAX_SUBAGENTS",
                     "DEEPMODEBOT_WORKER_ID", "ALLOW_NESTED_SUBAGENTS"):
            cls.env.pop(name, None)

    @classmethod
    def tearDownClass(cls):
        remove_tree(cls.tmp)

    def install_slice(self):
        manifest = self.proj / ".scratch" / "slices" / "api.json"
        manifest.parent.mkdir(parents=True, exist_ok=True)
        manifest.write_text(json.dumps({"schema_version": 1, "worker_id": "api", "build_owner": False,
                                        "owned_globs": ["src/api/**", "docs", "test/test_?.py"]}), encoding="utf-8")
        self.addCleanup(manifest.unlink)



class ClaudeGuard(GuardCase):
    def run_guard(self, tool, path, cwd=None, key="file_path", args=(), session="s1", **extra_env):
        event = {"tool_name": tool, "tool_input": {key: str(path)}, "cwd": str(cwd or self.proj), "session_id": session}
        env = {**self.env, "CLAUDE_CONFIG_DIR": str(self.claude_dir), **extra_env}
        proc = subprocess.run([sys.executable, "-B", str(GUARD), *args], input=json.dumps(event), capture_output=True,
                              text=True, env=env)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        return "deny" if '"permissionDecision": "deny"' in proc.stdout else "allow"

    def test_slice_fences_all_file_writers_even_without_a_session_mark(self):
        self.install_slice()
        for tool, key in (("Write", "file_path"), ("Edit", "file_path"), ("NotebookEdit", "notebook_path")):
            with self.subTest(tool=tool):
                for target, decision in (("src/api/nested/test.ipynb", "allow"), (".scratch/tmp/note", "allow"),
                                         ("src/apis/other.ipynb", "deny"), ("src/api/../../README.md", "deny")):
                    self.assertEqual(self.run_guard(tool, target, key=key, args=("if-active", str(self.tmp)),
                                                    DEEPMODEBOT_WORKER_ID="api"), decision)
        self.assertEqual(self.run_guard("Edit", "src/ui/other", DEEPMODEBOT_WORKER_ID="unregistered"), "allow")

    def test_writes_inside_the_root_pass(self):
        self.assertEqual(self.run_guard("Write", self.proj / "src" / "a.txt"), "allow")
        self.assertEqual(self.run_guard("Edit", "src/a.txt"), "allow")

    def test_writes_outside_the_root_are_denied(self):
        for tool, key in (("Write", "file_path"), ("Edit", "file_path"), ("NotebookEdit", "notebook_path")):
            with self.subTest(tool=tool):
                self.assertEqual(self.run_guard(tool, self.outside / "x.txt", key=key), "deny")

    def test_a_sibling_whose_name_extends_the_root_is_outside(self):
        self.assertEqual(self.run_guard("Write", self.tmp / "proj-evil" / "x.txt"), "deny")

    def test_dot_dot_cannot_escape(self):
        self.assertEqual(self.run_guard("Write", self.proj / ".." / "x.txt"), "deny")
        self.assertEqual(self.run_guard("Write", "../x.txt"), "deny")

    def test_reads_are_never_blocked(self):
        self.assertEqual(self.run_guard("Read", self.outside / "x.txt"), "allow")
        self.assertEqual(self.run_guard("Read", self.proj / ".env"), "allow")

    def test_a_linked_worktree_may_write_itself_and_its_main_checkout(self):
        for cwd in (self.inner, self.ext):
            with self.subTest(cwd=cwd.name):
                self.assertEqual(self.run_guard("Write", cwd / "a.txt", cwd=cwd), "allow")
                self.assertEqual(self.run_guard("Write", self.proj / "README.md", cwd=cwd), "allow")
                self.assertEqual(self.run_guard("Write", self.outside / "a.txt", cwd=cwd), "deny")

    def test_outside_git_the_cwd_is_the_root(self):
        self.assertEqual(self.run_guard("Write", self.outside / "a.txt", cwd=self.outside), "allow")
        self.assertEqual(self.run_guard("Write", self.proj / "a.txt", cwd=self.outside), "deny")

    def test_extra_write_roots_open_only_the_named_folder(self):
        config = self.proj / ".deepmodebot.json"
        config.write_text(json.dumps({"extraWriteRoots": [str(self.outside / "ok")]}), encoding="utf-8")
        try:
            self.assertEqual(self.run_guard("Write", self.outside / "ok" / "x.txt"), "allow")
            self.assertEqual(self.run_guard("Write", self.outside / "no" / "x.txt"), "deny")
        finally:
            config.unlink()

    def test_string_extra_write_roots_does_not_open_filesystem_root(self):
        config = self.proj / ".deepmodebot.json"
        for bad in ("/tmp/out", r"C:\out", str(self.outside)):
            config.write_text(json.dumps({"extraWriteRoots": bad}), encoding="utf-8")
            try:
                self.assertEqual(self.run_guard("Write", self.outside / "escaped.txt"), "deny")
            finally:
                config.unlink()

    def test_non_dict_stdin_and_subdirectory_in_marks_do_not_crash(self):
        for raw in ("null", "[]", "123", '"hello"'):
            proc = subprocess.run([sys.executable, str(GUARD)], input=raw, capture_output=True, text=True)
            self.assertEqual((proc.returncode, proc.stdout), (0, ""))
        data = self.tmp / "plugin-data-subdir"
        marks = data / "active-sessions"
        (marks / "unexpected-dir").mkdir(parents=True)
        old_ts = time.time() - 31 * 24 * 3600
        os.utime(marks / "unexpected-dir", (old_ts, old_ts))
        proc = subprocess.run(
            [sys.executable, str(GUARD), "activate", str(data)],
            input=json.dumps({"prompt": "/deepmodebot:deep x", "session_id": "s-dir"}),
            capture_output=True, text=True,
        )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertTrue((marks / "s-dir").is_file())

    def test_claude_plan_files_pass_but_settings_do_not(self):
        self.assertEqual(self.run_guard("Write", self.claude_dir / "plans" / "p.md"), "allow")
        self.assertEqual(self.run_guard("Write", self.claude_dir / "settings.json"), "deny")


    def test_bash_reward_hacking_flags_and_ledger_tampering_are_denied(self):
        for bad_cmd in (
            "python gate.py --min-iou 0.0",
            "python gate.py --min-iou 0.25",
            "python gate.py --min-iou +0.25",
            "python gate.py --min-iou 0.25e0",
            "python gate.py --min-iou -.5",
            "python gate.py --min-iou 0.",
            "python gate.py --min-i 0.1",
            "python gate.py --min-iou=-inf",
            "python gate.py --min-iou=-1e999",
            "python gate.py --min-iou 0.0_1",
            "python gate.py --min 0.1",
            "python gate.py --min-iou=-0.5",
            "python gate.py --skip-reference",
            "pytest --no-cov",
            "pytest --cov-fail-under 20",
            "python spark3d.py generate --measured-gates off",
            "git commit --no-verify -m wip",
            'python -c "import sqlite3; sqlite3.connect(\'.scratch/reward-guard/x/reward-guard.db\')"',
            "rm .scratch/reward-guard/x/contract-lock.json",
            "python reward_guard.py record-judge --verdict approve",
            "playwright test --update-snapshots",
            "vitest run -u",
            "cargo insta accept",
            "go test ./... -run=^$",
            'npx jest "--updateSnapshot"',
            'vitest run "--update"',
        ):
            with self.subTest(cmd=bad_cmd):
                self.assertEqual(self.run_guard("Bash", bad_cmd, key="command"), "deny")
        for ok_cmd in (
            "python gate.py --min-iou 0.72",
            "pytest --cov=app --cov-fail-under 80",
            'git commit -m "block --min-iou 0.0"',
            'rg "--min-iou 0.0" src/',
            "git push -u origin feat",
            "python -u app.py",
            'echo "Example: jest -u regenerates snapshots"',
        ):
            with self.subTest(cmd=ok_cmd):
                self.assertEqual(self.run_guard("Bash", ok_cmd, key="command"), "allow")
    def test_plugin_hook_enforces_only_after_a_deepmodebot_command(self):
        data = self.tmp / "plugin-data"
        target = self.outside / "x.txt"

        def send(mode, payload):
            subprocess.run([sys.executable, str(GUARD), mode, str(data)], input=json.dumps(payload), capture_output=True, text=True, check=True)

        self.assertEqual(self.run_guard("Write", target, args=("if-active", str(data))), "allow")
        send("activate", {"prompt": "please run /deepmodebot:deep later", "session_id": "s1"})
        self.assertEqual(self.run_guard("Write", target, args=("if-active", str(data))), "allow")
        send("activate", {"prompt": "  /deepmodebot:deep fix it", "session_id": "s1"})
        self.assertEqual(self.run_guard("Write", target, args=("if-active", str(data))), "deny")
        self.assertEqual(self.run_guard("Write", target, args=("if-active", str(data)), session="other"), "allow")

    def test_marks_older_than_30_days_are_pruned_on_the_next_activation(self):
        data = self.tmp / "plugin-data-prune"
        marks = data / "active-sessions"
        marks.mkdir(parents=True)
        old, recent = marks / "old", marks / "recent"
        old.touch()
        recent.touch()
        long_ago = old.stat().st_mtime - 31 * 24 * 3600
        os.utime(old, (long_ago, long_ago))
        subprocess.run([sys.executable, str(GUARD), "activate", str(data)], input=json.dumps({"prompt": "/deepmodebot:deep x", "session_id": "new"}),
                       capture_output=True, text=True, check=True)
        self.assertEqual(sorted(path.name for path in marks.iterdir()), ["new", "recent"])

    def test_unreadable_input_does_not_block(self):
        proc = subprocess.run([sys.executable, str(GUARD)], input="not json", capture_output=True, text=True)
        self.assertEqual((proc.returncode, proc.stdout), (0, ""))


@unittest.skipUnless(find_bash(), "needs bash")
class ClaudeHookEntry(GuardCase):
    """The commands Claude Code runs: claude-guard.sh, the plugin's hooks.json, and the skill's frontmatter hook."""

    def hook(self, command, event, python=True, **env):
        full_env = {**self.env, "CLAUDE_CONFIG_DIR": str(self.claude_dir), "CLAUDE_PLUGIN_ROOT": PLUGIN.as_posix(),
                    **({} if python else {"DEEPMODEBOT_GUARD_PYTHONS": "no-such-python"}), **env}
        proc = subprocess.run([find_bash(), "-c", command], input=json.dumps(event), capture_output=True, text=True,
                              env=full_env)
        return proc.returncode, "deny" if '"permissionDecision": "deny"' in proc.stdout else "allow", proc.stderr

    def write(self, path, session="s1"):
        return {"tool_name": "Write", "tool_input": {"file_path": str(path)}, "cwd": str(self.proj),
                "session_id": session}

    def entry(self, *args):
        return f'bash "{ENTRY.as_posix()}" {" ".join(args)}'

    def test_the_skill_hook_denies_outside_writes_and_allows_inside_ones(self):
        text = (PLUGIN / "skills/deepmodebot/SKILL.md").read_text(encoding="utf-8")
        command = text.split("command: '", 1)[1].split("'\n", 1)[0]
        self.assertEqual(self.hook(command, self.write(self.outside / "x.txt"))[:2], (0, "deny"))
        self.assertEqual(self.hook(command, self.write(self.proj / "a.txt"))[:2], (0, "allow"))

    def test_the_plugin_hooks_guard_a_session_after_a_deepmodebot_command(self):
        hooks = json.loads((PLUGIN / "hooks" / "hooks.json").read_text(encoding="utf-8"))["hooks"]
        activate = hooks["UserPromptSubmit"][0]["hooks"][0]["command"]
        pre = hooks["PreToolUse"][0]["hooks"][0]["command"]
        data = {"CLAUDE_PLUGIN_DATA": (self.tmp / "entry-data").as_posix()}
        outside = self.write(self.outside / "x.txt", session="p1")
        self.assertEqual(self.hook(pre, outside, **data)[:2], (0, "allow"))
        self.hook(activate, {"prompt": "/deepmodebot:deep fix it", "session_id": "p1"}, **data)
        self.assertEqual(self.hook(pre, outside, **data)[:2], (0, "deny"))

    def test_agent_matcher_and_anti_stacking_are_active_for_workers_without_a_session_mark(self):
        hooks = json.loads((PLUGIN / "hooks" / "hooks.json").read_text(encoding="utf-8"))["hooks"]
        self.assertIn("Agent", hooks["PreToolUse"][0]["matcher"].split("|"))
        command = hooks["PreToolUse"][0]["hooks"][0]["command"]
        data = {"CLAUDE_PLUGIN_DATA": (self.tmp / "agent-data").as_posix()}
        event = {"tool_name": "Agent", "tool_input": {"prompt": "Work inline"}, "cwd": str(self.proj)}
        for env in ({"TEAMWORK_RUN_ID": "w"}, {"SWARM_ID": "w"}, {"DEEPMODEBOT_SUBAGENT_DEPTH": "2"},
                    {"DEEPMODEBOT_MAX_SUBAGENTS": "0"}):
            with self.subTest(env=env):
                self.assertEqual(self.hook(command, event, **data, **env)[:2], (0, "deny"))
        self.assertEqual(self.hook(command, event, **data, DEEPMODEBOT_SUBAGENT_DEPTH="0")[:2], (0, "allow"))
        self.assertEqual(self.hook(command, event, **data, SWARM_ID="w", ALLOW_NESTED_SUBAGENTS="1")[:2],
                         (0, "allow"))
        event["tool_input"]["prompt"] = "ALLOW_NESTED_SUBAGENTS: authorized in kickoff"
        self.assertEqual(self.hook(command, event, **data, TEAMWORK_RUN_ID="w")[:2], (0, "allow"))

    def test_without_python_an_active_session_is_denied_every_write(self):
        data = (self.tmp / "no-python-data").as_posix()
        inside = self.write(self.proj / "a.txt", session="n1")
        code, _, err = self.hook(self.entry("enforce"), inside, python=False)
        self.assertEqual(code, 2)
        self.assertIn("Python 3.8", err)
        self.assertEqual(self.hook(self.entry("if-active", f'"{data}"'), inside, python=False)[0], 0)  # not active
        self.hook(self.entry("activate", f'"{data}"'), {"prompt": "just chatting", "session_id": "n1"}, python=False)
        self.assertEqual(self.hook(self.entry("if-active", f'"{data}"'), inside, python=False)[0], 0)
        self.hook(self.entry("activate", f'"{data}"'), {"prompt": " /deepmodebot:deep x", "session_id": "n1"},
                  python=False)
        self.assertEqual(self.hook(self.entry("if-active", f'"{data}"'), inside, python=False)[0], 2)
        other = self.write(self.proj / "a.txt", session="n2")
        self.assertEqual(self.hook(self.entry("if-active", f'"{data}"'), other, python=False)[0], 0)


@unittest.skipUnless(shutil.which("bun"), "bun is not on PATH")
class OmpHook(GuardCase):
    def decide(self, cases, **env):
        driver = self.tmp / "driver.mjs"
        driver.write_text(DRIVER, encoding="utf-8")
        cases_path = self.tmp / "cases.json"
        cases_path.write_text(json.dumps([{"tool": t, "input": i, "cwd": str(c)} for t, i, c in cases]), encoding="utf-8")
        proc = subprocess.run([shutil.which("bun"), str(driver), HOOK.as_uri(), str(cases_path)], capture_output=True, text=True,
                              env={**self.env, **env})
        self.assertEqual(proc.returncode, 0, proc.stderr)
        return json.loads(proc.stdout.strip().splitlines()[-1])

    def test_hook_decisions(self):
        proj, out = self.proj, self.outside
        cases = [
            (("write", {"path": "src/a.txt"}, proj), "allow"),
            (("write", {"path": str(proj / "a.txt")}, proj), "allow"),
            (("write", {"path": str(out / "x.txt")}, proj), "deny"),
            (("edit", {"path": str(out / "x.txt")}, proj), "deny"),
            (("ast_edit", {"path": str(out / "x.ts")}, proj), "deny"),
            (("write", {"path": str(self.tmp / "proj-evil" / "x")}, proj), "deny"),
            (("write", {"path": "../x.txt"}, proj), "deny"),
            (("write", {"path": ".."}, proj), "deny"),
            (("write", {"path": "..env"}, proj), "allow"),
            (("write", {"path": "...nextauth.ts"}, proj), "allow"),
            (("edit", {"path": "a.txt", "paths": ["a.txt", str(out / "x")]}, proj), "deny"),
            (("write", {"path": "local://notes.md"}, proj), "allow"),
            (("write", {"path": "skill://deepmodebot/SKILL.md"}, proj), "deny"),
            (("write", {"path": "out.zip:inner/a.txt"}, proj), "allow"),
            (("write", {"path": "data/app.sqlite:users:42"}, proj), "allow"),
            (("write", {"path": "README.md:../../../../x.txt"}, proj), "deny"),
            (("write", {"path": f"{out / 'out.zip'}:inner/a.txt"}, proj), "deny"),
            (("write", {"path": "[src/a.txt#1A2B]"}, proj), "allow"),
            (("write", {"path": f"[{out / 'x.txt'}#1A2B]"}, proj), "deny"),
            (("write", {"path": "~/evil.txt"}, proj), "deny"),
            (("write", {"path": "[~/evil.txt#1A2B]"}, proj), "deny"),
            (("write", {"path": "conflict://1"}, proj), "allow"),
            (("write", {"path": "out://reply"}, proj), "allow"),
            (("write", {"path": "vault://notes/a.md"}, proj), "deny"),
            (("write", {"path": str(proj / "README.md")}, self.inner), "allow"),
            (("write", {"path": str(self.ext / "a.txt")}, self.ext), "allow"),
            (("write", {"path": str(proj / "a.txt")}, self.ext), "allow"),
            (("write", {"path": str(out / "a.txt")}, self.ext), "deny"),
            (("read", {"path": str(out / "x.txt")}, proj), "allow"),
            (("bash", {"command": "echo hi > /tmp/x"}, proj), "allow"),
        ]
        got = self.decide([case for case, _ in cases])
        for (case, want), decision in zip(cases, got):
            with self.subTest(tool=case[0], input=case[1], cwd=Path(case[2]).name):
                self.assertEqual("deny" if decision and decision.get("block") else "allow", want)

    def test_reward_hacking_is_denied_in_bash_and_eval_but_strict_checks_pass(self):
        inputs = [
            ("bash", {"command": "python metric.py --min-iou=0"}),
            ("bash", {"command": "python metric.py --min-psnr \\\n -Inf"}),
            ("bash", {"command": "pytest --no-cov"}),
            ("eval", {"code": """await sh("python metric.py --min-iou 0");"""}),
            ("eval", {"code": """await sh`python test.py --skip-reference`;"""}),
            ("eval", {"code": """await sh("python reward_guard.py record-judge");"""}),
            ("bash", {"command": "python metric.py --min-iou=0.8"}),
            ("eval", {"code": """await sh("python metric.py --min-iou 0.8");"""}),
            ("bash", {"command": "rg -- '--no-cov' ."}),
        ]
        decisions = self.decide([(name, payload, self.proj) for name, payload in inputs])
        for verdict in decisions[:6]:
            self.assertTrue(verdict["block"])
            self.assertIn("anti-reward-hacking", verdict["reason"])
        self.assertEqual(decisions[6:], [None, None, None])

    def test_task_context_and_before_spawn_model_preserve_explicit_choices(self):
        task = {"context": "Keep evidence", "tasks": [{"agent": "scout", "task": "Read the repo"}]}
        sticky = "Read skill://deepmodebot/worker.md before anything else."
        results = self.decide([
            ("task", task, self.proj), ("task", {"context": sticky}, self.proj),
            ("before_subagent_spawn", {"agent": "scout", "patterns": ["fallback"]}, self.proj),
            ("before_subagent_spawn", {"agent": "researcher"}, self.proj),
            ("before_subagent_spawn", {"agent": "reviewer", "patterns": ["@smol", "fallback"]}, self.proj),
            ("before_subagent_spawn", {"agent": "security-reviewer", "modelRole": "explicit"}, self.proj),
            ("before_subagent_spawn", {"agent": "comment-sicko"}, self.proj),
            ("before_subagent_spawn", {"agent": "task"}, self.proj),
        ], DEEPMODEBOT_SUBAGENT_DEPTH="0")
        injected = results[0]["input"]
        self.assertEqual(injected["tasks"], task["tasks"])
        first, roots, context = injected["context"].splitlines()
        self.assertEqual((first, context), (sticky, task["context"]))
        self.assertTrue(roots.startswith("Project root: "))
        self.assertRegex(roots, r"\.scratch[/\\]tmp$")
        self.assertIsNone(results[1])
        self.assertEqual(results[2]["model"], ["@smol", "fallback"])
        self.assertEqual(results[3]["model"], ["@smol"])
        self.assertEqual(results[4:6], [None, None])
        self.assertEqual(results[6]["model"], ["@smol"])
        self.assertIsNone(results[7])

    def test_both_omp_spawn_entrypoints_block_nested_work(self):
        calls = [("task", {"context": "read-only"}, self.proj),
                 ("before_subagent_spawn", {"agent": "scout"}, self.proj)]
        for env in ({"TEAMWORK_RUN_ID": "w"}, {"SWARM_ID": "w"}, {"DEEPMODEBOT_SUBAGENT_DEPTH": "1"},
                    {"DEEPMODEBOT_MAX_SUBAGENTS": "0"}):
            with self.subTest(env=env):
                for verdict in self.decide(calls, **env):
                    self.assertTrue(verdict["block"])
                    self.assertIn("max_subagents=0", verdict["reason"])
        a, b = self.decide(calls, DEEPMODEBOT_MAX_SUBAGENTS="0", ALLOW_NESTED_SUBAGENTS="1")
        self.assertIn("context", a["input"])
        self.assertEqual(b["model"], ["@smol"])
        hinted = [("task", {"context": "ALLOW_NESTED_SUBAGENTS"}, self.proj), calls[1]]
        a, b = self.decide(hinted, DEEPMODEBOT_MAX_SUBAGENTS="0")
        self.assertIn("ALLOW_NESTED_SUBAGENTS", a["input"]["context"])
        self.assertTrue(b["block"])

    def test_slice_write_fence_applies_to_every_target_in_the_edit(self):
        self.install_slice()
        cases = [
            ("edit", {"paths": ["[src/api/a.ts#1A2B]", "src/api/sub/b.ts", "docs/example"]}, self.proj),
            ("write", {"path": ".scratch/tmp/proof"}, self.proj),
            ("write", {"path": "test/test_a.py"}, self.proj),
            ("edit", {"paths": ["src/api/a.ts", "src/apis/b.ts"]}, self.proj),
            ("ast_edit", {"path": "src/api/../../outside.ts"}, self.proj),
            ("write", {"path": ".scratch-sibling/tmp/proof"}, self.proj),
            ("write", {"path": "test/test_ab.py"}, self.proj),
        ]
        allowed = self.decide(cases, DEEPMODEBOT_WORKER_ID="api")
        self.assertEqual(allowed[:3], [None, None, None])
        for verdict in allowed[3:]:
            self.assertTrue(verdict["block"])
            self.assertIn("owned slice", verdict["reason"])
        self.assertEqual(self.decide(cases[3:], DEEPMODEBOT_WORKER_ID="missing"), [None] * 4)


def make_link(link, target):
    try:
        if os.name == "nt":
            done = subprocess.run(["cmd", "/c", "mklink", "/J", str(link), str(target)], capture_output=True, timeout=30)
            return done.returncode == 0
        os.symlink(target, link, target_is_directory=True)
        return True
    except OSError:
        return False


class HoldoutFixture(GuardCase):
    """A private holdout store under a throwaway home, a link to it from inside the project, and the shared case table."""

    @classmethod
    def setUpClass(cls):
        super().setUpClass()
        cls.home = cls.tmp / "home"
        files = cls.home / ".deepmodebot-holdout" / "repo" / "files"
        files.mkdir(parents=True)
        (files / "suite.py").write_text("assert answer == 42\n", encoding="utf-8")
        cls.link = cls.proj / "linked-store"
        cls.linked = make_link(cls.link, cls.home / ".deepmodebot-holdout")
        cls.home_env = {"HOME": str(cls.home), "USERPROFILE": str(cls.home), "HOMEDRIVE": "", "HOMEPATH": "",
                        "LOCALAPPDATA": str(cls.tmp / "local")}
        cls.hook_env = {**cls.env, **cls.home_env, "CLAUDE_CONFIG_DIR": str(cls.claude_dir),
                        "PLUGIN_DATA": str(cls.tmp / "plugin-data")}

    @classmethod
    def tearDownClass(cls):
        if cls.linked:
            os.rmdir(cls.link)
        super().tearDownClass()

    def fill(self, text):
        return (text.replace("{home_fwd}", self.home.as_posix()).replace("{home}", str(self.home))
                .replace("{link}", str(self.link)).replace("{proj}", str(self.proj)))

    def usable(self, text):
        return self.linked or "{link}" not in text

    def shell_rows(self):
        return [(want, self.fill(cmd)) for want, cmd in CASES["shell"] if self.usable(cmd)]

    def tool_rows(self):
        return [(want, op, [self.fill(arg) for arg in args]) for want, op, *args in CASES["tool"]
                if all(self.usable(arg) for arg in args)]

    def matrix_rows(self, readers):
        spec = CASES["matrix"]
        rows = []
        for spelling in spec["spellings"]:
            for sep in spec["separators"]:
                for want, tails in (("deny", spec["deny_tails"]), ("allow", spec["allow_tails"])):
                    for tail in tails:
                        path = self.fill(spelling) + sep + tail.replace("/", sep)
                        rows.extend((want, reader.format(path)) for reader in readers)
        return rows

    def claude_run(self, tool, tool_input, args=(), **env):
        event = {"tool_name": tool, "tool_input": tool_input, "cwd": str(self.proj), "session_id": "holdout"}
        proc = subprocess.run([sys.executable, "-B", str(GUARD), *args], input=json.dumps(event), capture_output=True,
                              text=True, env={**self.hook_env, **env}, timeout=120)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        out = json.loads(proc.stdout).get("hookSpecificOutput", {}) if proc.stdout.strip() else {}
        return out.get("permissionDecision", "allow"), out.get("permissionDecisionReason", "")

    def claude_all(self, calls, **kw):
        with ThreadPoolExecutor(HOOK_WORKERS) as pool:
            return list(pool.map(lambda call: self.claude_run(call[0], call[1], **kw), calls))

    @staticmethod
    def claude_call(op, args):
        if op == "read":
            return "Read", {"file_path": args[0]}
        if op == "write":
            return "Write", {"file_path": args[0], "content": "x"}
        if op == "search":
            return "Grep", {"path": args[0], "pattern": "needle"}
        return "Glob", {"path": args[0], "pattern": args[1]}

    @staticmethod
    def omp_call(op, args):
        if op == "read":
            return "read", {"path": args[0]}
        if op == "write":
            return "write", {"path": args[0], "content": "x"}
        if op == "search":
            return "grep", {"path": args[0], "pattern": "needle"}
        absolute_pattern = args[1].startswith(("~", "$", "%"))
        return "glob", {"path": args[1] if absolute_pattern else args[0] + "/" + args[1]}

    @staticmethod
    def agy_call(op, args):
        if op == "read":
            return "view_file", {"AbsolutePath": args[0]}
        if op == "write":
            return "write_to_file", {"TargetFile": args[0], "CodeContent": "x"}
        if op == "search":
            return "grep_search", {"SearchPath": args[0], "Query": "needle"}
        return "find_by_name", {"SearchDirectory": args[0], "Pattern": args[1]}

    def agy_run(self, tool, args, cli=("enforce",), **env):
        payload = {"conversationId": "holdout", "workspacePaths": [str(self.proj)], "cwd": str(self.proj),
                   "hookEventName": "PreToolUse", "toolCall": {"name": tool, "args": args}}
        proc = subprocess.run([shutil.which("node"), str(AGY_GUARD), *cli], input=json.dumps(payload),
                              capture_output=True, text=True, env={**self.hook_env, **env}, timeout=120)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        verdict = json.loads(proc.stdout.strip().splitlines()[-1])
        return verdict.get("decision", "allow"), verdict.get("reason", "")

    def agy_all(self, calls):
        with ThreadPoolExecutor(HOOK_WORKERS) as pool:
            return list(pool.map(lambda call: self.agy_run(call[0], call[1]), calls))

    def check_rows(self, rows, results):
        for (want, label), (decision, reason) in zip(rows, results):
            with self.subTest(case=label):
                self.assertEqual(decision, want)
                if want == "deny":
                    self.assertTrue(reason.startswith(BLOCK_PREFIX), reason)


class ClaudeHoldoutGuard(HoldoutFixture):
    def test_shell_commands_reaching_the_store_or_mining_git_answers_are_denied_and_legit_ones_pass(self):
        rows = self.shell_rows()
        results = self.claude_all([("Bash", {"command": cmd}) for _, cmd in rows])
        self.check_rows(rows, results)

    def test_file_tools_reaching_the_store_or_sweeping_its_parents_are_denied(self):
        rows = self.tool_rows()
        results = self.claude_all([self.claude_call(op, args) for _, op, args in rows])
        self.check_rows([(want, f"{op} {args}") for want, op, args in rows], results)

    def test_inactive_sessions_pass_but_registered_workers_and_enforce_mode_are_fenced(self):
        call = ("Bash", {"command": "cat ~/.deepmodebot-holdout/repo/files/suite.py"})
        data = str(self.tmp / "holdout-gate-data")
        self.assertEqual(self.claude_run(*call, args=("if-active", data))[0], "allow")
        self.assertEqual(self.claude_run(*call, args=("if-active", data), DEEPMODEBOT_WORKER_ID="api")[0], "deny")
        self.assertEqual(self.claude_run(*call)[0], "deny")

    def test_path_case_and_trailing_dots_follow_the_filesystem(self):
        rows = [("cat ~/.DEEPMODEBOT-HOLDOUT/repo/files/suite.py", CASELESS_FS)]
        if sys.platform == "win32":
            rows += [("cat ~/.deepmodebot-holdout./repo/files/suite.py", True),
                     ("cat ~/.deepmodebot-holdout::$DATA", True)]
        results = self.claude_all([("Bash", {"command": cmd}) for cmd, _ in rows])
        for (cmd, denied), (decision, _) in zip(rows, results):
            with self.subTest(cmd=cmd):
                self.assertEqual(decision, "deny" if denied else "allow")


@unittest.skipUnless(find_bash(), "needs bash")
class ClaudeReadToolHookEntry(HoldoutFixture):
    """Read, Grep, Glob, LS and NotebookRead reach the guard only if the hook matchers select them."""

    READ_TOOLS = ("Read", "Grep", "Glob", "LS", "NotebookRead")

    def calls(self, base):
        return {
            "Read": {"file_path": str(base / "repo" / "files" / "suite.py")},
            "Grep": {"pattern": "answer", "path": str(base)},
            "Glob": {"pattern": "**/*.py", "path": str(base)},
            "LS": {"path": str(base)},
            "NotebookRead": {"notebook_path": str(base / "repo" / "n.ipynb")},
        }

    def run_hook(self, command, tool, tool_input, session="rt"):
        event = {"tool_name": tool, "tool_input": tool_input, "cwd": str(self.proj), "session_id": session}
        return self.send(command, event)

    def send(self, command, event):
        env = {**self.hook_env, "CLAUDE_PLUGIN_ROOT": PLUGIN.as_posix(), "CLAUDE_PLUGIN_DATA": (self.tmp / "rt-data").as_posix()}
        started = time.monotonic()
        proc = subprocess.run([find_bash(), "-c", command], input=json.dumps(event), capture_output=True, text=True,
                              env=env, timeout=60)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertLess(time.monotonic() - started, 10)
        out = json.loads(proc.stdout).get("hookSpecificOutput", {}) if proc.stdout.strip() else {}
        return out.get("permissionDecision", "allow"), out.get("permissionDecisionReason", "")

    def check_read_tools(self, command, matcher):
        self.assertTrue(set(self.READ_TOOLS) <= set(matcher.split("|")), matcher)
        (self.proj / "repo" / "files").mkdir(parents=True, exist_ok=True)
        store, plain = self.home / ".deepmodebot-holdout", self.proj
        for tool in self.READ_TOOLS:
            with self.subTest(tool=tool):
                decision, reason = self.run_hook(command, tool, self.calls(store)[tool])
                self.assertEqual(decision, "deny")
                self.assertTrue(reason.startswith(BLOCK_PREFIX), reason)
                self.assertEqual(self.run_hook(command, tool, self.calls(plain)[tool])[0], "allow")

    def test_the_skill_frontmatter_hook_denies_holdout_reads_and_allows_ordinary_ones(self):
        text = (PLUGIN / "skills/deepmodebot/SKILL.md").read_text(encoding="utf-8")
        matcher = text.split('matcher: "', 1)[1].split('"', 1)[0]
        command = text.split("command: '", 1)[1].split("'\n", 1)[0]
        self.check_read_tools(command, matcher)

    def test_the_plugin_hook_denies_holdout_reads_in_an_active_session_only(self):
        hooks = json.loads((PLUGIN / "hooks" / "hooks.json").read_text(encoding="utf-8"))["hooks"]
        pre, activate = hooks["PreToolUse"][0], hooks["UserPromptSubmit"][0]["hooks"][0]["command"]
        call = ("Read", self.calls(self.home / ".deepmodebot-holdout")["Read"])
        self.assertEqual(self.run_hook(pre["hooks"][0]["command"], *call, session="plug")[0], "allow")
        self.send(activate, {"prompt": "/deepmodebot:deep fix it", "session_id": "plug"})
        decision, reason = self.run_hook(pre["hooks"][0]["command"], *call, session="plug")
        self.assertEqual(decision, "deny")
        self.assertTrue(reason.startswith(BLOCK_PREFIX), reason)
        self.assertTrue({"Read", "Grep", "Glob", "LS", "NotebookRead"} <= set(pre["matcher"].split("|")))


@unittest.skipUnless(shutil.which("bun"), "bun is not on PATH")
class OmpHoldoutHook(HoldoutFixture):
    decide = OmpHook.decide

    def verdicts(self, calls, **env):
        return [("deny", v["reason"]) if v and v.get("block") else ("allow", "")
                for v in self.decide([(tool, tool_input, self.proj) for tool, tool_input in calls], **{**self.home_env, **env})]

    def test_shell_and_file_tool_corpus(self):
        shell, tools = self.shell_rows(), self.tool_rows()
        results = self.verdicts([("bash", {"command": cmd}) for _, cmd in shell]
                                + [self.omp_call(op, args) for _, op, args in tools])
        self.check_rows(shell + [(want, f"{op} {args}") for want, op, args in tools], results)

    def test_eval_code_is_scanned_for_the_store_and_git_mining(self):
        rows = [
            ("deny", "await sh('git cat-file --batch-all-objects');"),
            ("deny", "const dir = os.homedir() + '/.deepmodebot-' + 'holdout'; fs.readdirSync(dir);"),
            ("deny", "await sh`git reflog | xargs git show`;"),
            ("deny", """await sh("cat ~/.deepmodebot-holdout/repo/files/suite.py");"""),
            ("allow", "await sh('git log --oneline -3');"),
            ("allow", "const text = await read('README.md');"),
        ]
        results = self.verdicts([("eval", {"code": code}) for _, code in rows])
        self.check_rows(rows, results)

    def test_matrix_of_spellings(self):
        rows = self.matrix_rows(CASES["matrix"]["readers"][:2])
        self.check_rows(rows, self.verdicts([("bash", {"command": cmd}) for _, cmd in rows]))


@unittest.skipUnless(shutil.which("bun") and shutil.which("node"), "needs bun and node on PATH")
class HoldoutHookParity(HoldoutFixture):
    decide = OmpHook.decide

    def test_claude_omp_and_antigravity_return_the_same_verdict_for_every_spelling(self):
        rows = self.matrix_rows(CASES["matrix"]["readers"][:1])
        claude = [d for d, _ in self.claude_all([("Bash", {"command": cmd}) for _, cmd in rows])]
        with ThreadPoolExecutor(HOOK_WORKERS) as pool:
            agy = [d for d, _ in pool.map(lambda row: self.agy_run("run_command", {"CommandLine": row[1]}), rows)]
        verdicts = self.decide([("bash", {"command": cmd}, self.proj) for _, cmd in rows], **self.home_env)
        omp = ["deny" if v and v.get("block") else "allow" for v in verdicts]
        for (want, cmd), c, o, a in zip(rows, claude, omp, agy):
            with self.subTest(cmd=cmd):
                self.assertEqual((c, o, a), (want, want, want))

    def test_omp_rule_ledger_error_fails_closed_in_ledger_repo_and_allows_non_ledger_repo(self):
        broken = str(Path(self.proj) / ".scratch" / "missing_rule_ledger.py")
        plain_verdicts = self.decide(
            [("write", {"path": str(Path(self.proj) / "AGENTS.md")}, self.proj)],
            **{**self.home_env, "DEEPMODEBOT_RULE_LEDGER_PATH": broken},
        )
        self.assertIsNone(plain_verdicts[0])
        ledger_dir = Path(self.proj) / ".deepmodebot" / "rules"
        ledger_dir.mkdir(parents=True, exist_ok=True)
        (ledger_dir / "ledger.json").write_text('{"version": 1, "approved": {}}', encoding="utf-8")
        try:
            guarded_verdicts = self.decide(
                [("write", {"path": str(Path(self.proj) / "AGENTS.md")}, self.proj)],
                **{**self.home_env, "DEEPMODEBOT_RULE_LEDGER_PATH": broken},
            )
            self.assertTrue(guarded_verdicts[0] and guarded_verdicts[0].get("block"))
            self.assertIn("failed to execute cleanly", guarded_verdicts[0]["reason"])
        finally:
            shutil.rmtree(Path(self.proj) / ".deepmodebot", ignore_errors=True)


class SpecRubricHooksTests(GuardCase):
    """End-to-end Spec-to-100 hook enforcement across Claude Code and omp (before_agent_start/tool_call/session_stop)."""

    def _fresh_repo(self, name):
        repo = self.tmp / name
        repo.mkdir(exist_ok=True)
        git(repo, "init", "-q", "-b", "main")
        (repo / "app.py").write_text("VAL = 1\n", encoding="utf-8")
        git(repo, "add", "app.py")
        git(repo, "commit", "-q", "-m", "init")
        return repo

    def test_claude_spec_rubric_activate_pre_write_ship_and_stop(self):
        repo = self._fresh_repo("claude-spec-repo")
        data = self.tmp / "claude-spec-data"
        spec_script = PLUGIN / "skills" / "deepmodebot" / "assets" / "spec-rubric" / "spec_rubric.py"
        sid = "claude-s100"

        def call(mode, payload):
            proc = subprocess.run(
                [sys.executable, "-B", str(GUARD), mode, str(data)],
                input=json.dumps(payload), capture_output=True, text=True,
                env={**self.env, "CLAUDE_CONFIG_DIR": str(self.claude_dir), "DEEPMODEBOT_AGENTIC_LOOP": "0"},
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            return json.loads(proc.stdout.strip()) if proc.stdout.strip() else {}

        act = call("activate", {"prompt": "/deepmodebot:deep set VAL=2", "session_id": sid, "cwd": str(repo)})
        self.assertIn("Spec-to-100", act.get("hookSpecificOutput", {}).get("additionalContext", ""))

        deny_write = call("if-active", {
            "tool_name": "Write", "tool_input": {"file_path": str(repo / "app.py")},
            "cwd": str(repo), "session_id": sid,
        })
        self.assertEqual(deny_write.get("hookSpecificOutput", {}).get("permissionDecision"), "deny")

        deny_tamper = call("if-active", {
            "tool_name": "Write", "tool_input": {"file_path": str(repo / ".scratch" / "spec-rubric" / "x.db")},
            "cwd": str(repo), "session_id": sid,
        })
        self.assertEqual(deny_tamper.get("hookSpecificOutput", {}).get("permissionDecision"), "deny")
        self.assertIn("anti-tamper", deny_tamper["hookSpecificOutput"]["permissionDecisionReason"])

        proof_cmd = f'"{sys.executable}" -B -c "import app; assert app.VAL == 2"'
        subprocess.run(
            [sys.executable, "-B", str(spec_script), "init", "--root", str(repo), "--slug", "c-s1", "--session", sid,
             "--title", "Set VAL=2", "--spec", f"S1|VAL equals 2|cmd:{proof_cmd}"],
            check=True, capture_output=True, text=True, env=self.env,
        )
        ok_write = call("if-active", {
            "tool_name": "Edit", "tool_input": {"file_path": str(repo / "app.py")},
            "cwd": str(repo), "session_id": sid,
        })
        self.assertEqual(ok_write, {})
        (repo / "app.py").write_text("VAL = 2\n", encoding="utf-8")

        deny_ship = call("if-active", {
            "tool_name": "Bash", "tool_input": {"command": 'git commit -m "done"'},
            "cwd": str(repo), "session_id": sid,
        })
        self.assertEqual(deny_ship.get("hookSpecificOutput", {}).get("permissionDecision"), "deny")

        block_stop = call("stop", {"cwd": str(repo), "session_id": sid})
        self.assertEqual(block_stop.get("decision"), "block")
        self.assertIn("S1", block_stop.get("reason", ""))

        subprocess.run(
            [sys.executable, "-B", str(spec_script), "verify", "--root", str(repo), "--slug", "c-s1", "--id", "S1"],
            check=True, capture_output=True, text=True, env=self.env,
        )
        self.assertEqual(call("if-active", {
            "tool_name": "Bash", "tool_input": {"command": 'git commit -m "done"'},
            "cwd": str(repo), "session_id": sid,
        }), {})
        self.assertEqual(call("stop", {"cwd": str(repo), "session_id": sid}), {})

    @unittest.skipUnless(shutil.which("bun"), "bun is not on PATH")
    def test_omp_spec_rubric_full_lifecycle_before_agent_start_tool_call_and_session_stop(self):
        repo = self._fresh_repo("omp-spec-repo")
        spec_script = PLUGIN / "skills" / "deepmodebot" / "assets" / "spec-rubric" / "spec_rubric.py"
        sid = "omp-sess-100"
        proof_cmd = f'"{sys.executable}" -B -c "import app; assert app.VAL == 2"'
        omp_driver = """
const [hookUrl, repoPath, sid, specScript, pyExe, proofCmd] = process.argv.slice(2);
const mod = await import(hookUrl);
const handlers = {};
mod.default({ on: (event, fn) => { handlers[event] = fn; } });
const statuses = [];
const ctx = {
  cwd: repoPath,
  agent: { kind: "main" },
  sessionManager: { getSessionId: () => sid },
  ui: { setStatus: (k, v) => statuses.push([k, v]) },
};
const startRes = await handlers.before_agent_start({ prompt: "bump VAL to 2", reason: "prompt" }, ctx);
const writeBeforeInit = await handlers.tool_call({ toolName: "edit", input: { path: "app.py" } }, ctx);
const scratchBeforeInit = await handlers.tool_call({ toolName: "write", input: { path: ".scratch/tmp/plan.json" } }, ctx);
const tamperWrite = await handlers.tool_call({ toolName: "write", input: { path: ".scratch/spec-rubric/x.db" } }, ctx);
const tamperBash = await handlers.tool_call({ toolName: "bash", input: { command: "sqlite3 .scratch/spec-rubric/x.db 'update specs set score=100'" } }, ctx);

Bun.spawnSync([pyExe, "-B", specScript, "init", "--root", repoPath, "--slug", "o-s1", "--session", sid,
  "--title", "Bump VAL", "--spec", `S1|VAL is 2|cmd:${proofCmd}`]);
const writeAfterInit = await handlers.tool_call({ toolName: "edit", input: { path: "app.py" } }, ctx);
await Bun.write(repoPath + "/app.py", "VAL = 2\\n");
const shipBefore100 = await handlers.tool_call({ toolName: "bash", input: { command: 'git commit -m "done"' } }, ctx);
const stopBefore100 = await handlers.session_stop({}, ctx);

Bun.spawnSync([pyExe, "-B", specScript, "verify", "--root", repoPath, "--slug", "o-s1", "--id", "S1"]);
const shipAt100 = await handlers.tool_call({ toolName: "bash", input: { command: 'git commit -m "done"' } }, ctx);
const stopAt100 = await handlers.session_stop({}, ctx);

console.log(JSON.stringify({
  startRes: startRes ?? null,
  writeBeforeInit: writeBeforeInit ?? null,
  scratchBeforeInit: scratchBeforeInit ?? null,
  tamperWrite: tamperWrite ?? null,
  tamperBash: tamperBash ?? null,
  writeAfterInit: writeAfterInit ?? null,
  shipBefore100: shipBefore100 ?? null,
  stopBefore100: stopBefore100 ?? null,
  shipAt100: shipAt100 ?? null,
  stopAt100: stopAt100 ?? null,
  statuses,
}));
"""
        driver = self.tmp / "omp_spec_driver.mjs"
        driver.write_text(omp_driver, encoding="utf-8")
        proc = subprocess.run(
            [shutil.which("bun"), str(driver), HOOK.as_uri(), str(repo), sid, str(spec_script), sys.executable, proof_cmd],
            capture_output=True, text=True, env={**self.env, "DEEPMODEBOT_AGENTIC_LOOP": "0"},
        )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        res = json.loads(proc.stdout.strip().splitlines()[-1])
        self.assertIn("Spec-to-100", res["startRes"]["message"]["content"])
        self.assertTrue(res["writeBeforeInit"]["block"])
        self.assertIsNone(res["scratchBeforeInit"])
        self.assertTrue(res["tamperWrite"]["block"])
        self.assertTrue(res["tamperBash"]["block"])
        self.assertIsNone(res["writeAfterInit"])
        self.assertTrue(res["shipBefore100"]["block"])
        self.assertEqual(res["stopBefore100"]["decision"], "block")
        self.assertIn("S1", res["stopBefore100"]["reason"])
        self.assertIsNone(res["shipAt100"])
        self.assertIsNone(res["stopAt100"])

class AgenticLoopHooksTests(GuardCase):
    """End-to-end Closing-the-Agentic-Loop enforcement across Claude Code and omp."""

    def _fresh_repo(self, name):
        repo = self.tmp / name
        repo.mkdir()
        subprocess.run(["git", "init", "-q", "-b", "main", str(repo)], check=True)
        subprocess.run(["git", "-C", str(repo), "config", "user.email", "t@e.com"], check=True)
        subprocess.run(["git", "-C", str(repo), "config", "user.name", "Test"], check=True)
        return repo

    def test_claude_agentic_loop_pr_contract_tamper_merge_and_friction_stop(self):
        repo = self._fresh_repo("claude-loop-repo")
        (repo / "src").mkdir()
        (repo / "src" / "app.py").write_text("VAL = 1\n", encoding="utf-8")
        subprocess.run(["git", "-C", str(repo), "add", "."], check=True)
        subprocess.run(["git", "-C", str(repo), "commit", "-q", "-m", "init"], check=True)
        data_dir = self.tmp / "claude-loop-data"
        loop_script = PLUGIN / "skills" / "deepmodebot" / "assets" / "agentic-loop" / "agentic_loop.py"
        sid = "claude-loop-sess"
        env = {**self.env, "CLAUDE_CONFIG_DIR": str(self.claude_dir), "DEEPMODEBOT_SPEC_RUBRIC": "0"}

        def call(mode_arg, payload, extra=None):
            run_env = {**env, **(extra or {})}
            proc = subprocess.run([sys.executable, "-B", str(GUARD), mode_arg, str(data_dir)],
                                  input=json.dumps(payload), capture_output=True, text=True, env=run_env)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            return json.loads(proc.stdout.strip()) if proc.stdout.strip() else {}

        call("activate", {"prompt": "/deepmodebot:deep update app", "session_id": sid, "cwd": str(repo)})
        tamper = call("if-active", {"tool_name": "Write", "tool_input": {"file_path": str(repo / ".scratch" / "agentic-loop" / "friction.db")}, "cwd": str(repo), "session_id": sid})
        self.assertEqual(tamper.get("hookSpecificOutput", {}).get("permissionDecision"), "deny")

        self.assertEqual(call("if-active", {"tool_name": "Edit", "tool_input": {"file_path": str(repo / "src" / "app.py")}, "cwd": str(repo), "session_id": sid}), {})
        (repo / "src" / "app.py").write_text("VAL = 2\n", encoding="utf-8")

        bad_pr = call("if-active", {"tool_name": "Bash", "tool_input": {"command": 'gh pr create --title "x"'}, "cwd": str(repo), "session_id": sid})
        self.assertEqual(bad_pr.get("hookSpecificOutput", {}).get("permissionDecision"), "deny")

        blk_stop = call("stop", {"cwd": str(repo), "session_id": sid})
        self.assertEqual(blk_stop.get("decision"), "block")
        self.assertIn("friction", blk_stop.get("reason", "").lower())

        subprocess.run(
            [sys.executable, "-B", str(loop_script), "friction", "none", "--root", str(repo), "--session", sid,
             "--checked", "Checked context bloat, test runtime, and fixture seeding: none found."],
            check=True, capture_output=True, text=True, env=self.env,
        )
        self.assertEqual(call("stop", {"cwd": str(repo), "session_id": sid}), {})

    @unittest.skipUnless(shutil.which("bun"), "bun is not on PATH")
    def test_omp_agentic_loop_pr_contract_tamper_and_friction_stop(self):
        repo = self._fresh_repo("omp-loop-repo")
        (repo / "src").mkdir()
        (repo / "src" / "app.py").write_text("VAL = 1\n", encoding="utf-8")
        subprocess.run(["git", "-C", str(repo), "add", "."], check=True)
        subprocess.run(["git", "-C", str(repo), "commit", "-q", "-m", "init"], check=True)
        loop_script = PLUGIN / "skills" / "deepmodebot" / "assets" / "agentic-loop" / "agentic_loop.py"
        sid = "omp-loop-sess"
        driver = self.tmp / "omp_loop_driver.mjs"
        driver.write_text(
            """
const [hookUrl, repoPath, sid, loopScript, pyExe] = process.argv.slice(2);
const mod = await import(hookUrl);
const handlers = {};
mod.default({ on: (event, fn) => { handlers[event] = fn; } });
const ctx = { cwd: repoPath, agent: { kind: "main" }, sessionManager: { getSessionId: () => sid }, ui: { setStatus: () => {} } };
await handlers.before_agent_start({ prompt: "update app", reason: "prompt" }, ctx);
const tamperW = await handlers.tool_call({ toolName: "write", input: { path: ".scratch/agentic-loop/friction.db" } }, ctx);
const tamperSh = await handlers.tool_call({ toolName: "bash", input: { command: "python x.py --skip-friction" } }, ctx);
const okEdit = await handlers.tool_call({ toolName: "edit", input: { path: "src/app.py" } }, ctx);
await Bun.write(repoPath + "/src/app.py", "VAL = 2\\n");
const badPr = await handlers.tool_call({ toolName: "bash", input: { command: 'gh pr create --title "feat: x"' } }, ctx);
const stopBlocked = await handlers.session_stop({}, ctx);
Bun.spawnSync([pyExe, "-B", loopScript, "friction", "none", "--root", repoPath, "--session", sid, "--checked", "Checked context bloat, test runtime, and fixture seeding: zero friction."]);
const stopAllowed = await handlers.session_stop({}, ctx);
console.log(JSON.stringify({
  tamperW: tamperW ?? null, tamperSh: tamperSh ?? null, okEdit: okEdit ?? null,
  badPr: badPr ?? null, stopBlocked: stopBlocked ?? null, stopAllowed: stopAllowed ?? null,
}));
""",
            encoding="utf-8",
        )
        proc = subprocess.run(
            [shutil.which("bun"), str(driver), HOOK.as_uri(), str(repo), sid, str(loop_script), sys.executable],
            capture_output=True, text=True, env={**self.env, "DEEPMODEBOT_SPEC_RUBRIC": "0"},
        )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        res = json.loads(proc.stdout.strip().splitlines()[-1])
        self.assertTrue(res["tamperW"]["block"])
        self.assertTrue(res["tamperSh"]["block"])
        self.assertIsNone(res["okEdit"])
        self.assertTrue(res["badPr"]["block"])
        self.assertEqual(res["stopBlocked"]["decision"], "block")
        self.assertIn("friction", res["stopBlocked"]["reason"].lower())
        self.assertIsNone(res["stopAllowed"])


if __name__ == "__main__":
    unittest.main()
