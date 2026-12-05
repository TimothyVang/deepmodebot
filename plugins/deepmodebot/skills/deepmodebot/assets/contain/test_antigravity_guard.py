"""Tests for the Antigravity write-containment hook (hooks.json and scripts/antigravity-guard.mjs)."""
import json
import os
import shutil
import stat
import subprocess
import tempfile
import time
import unittest
from pathlib import Path

from test_contain import BLOCK_PREFIX, CASES, HoldoutFixture

HERE = Path(__file__).resolve().parent
PLUGIN = HERE.parents[3]
GUARD = PLUGIN / "scripts" / "antigravity-guard.mjs"
HOOKS_JSON = PLUGIN / "hooks.json"

WRITE_TOOL_CASES = (
    ("write_file", "Path"),
    ("edit_file", "Path"),
    ("write_to_file", "TargetFile"),
    ("replace_file_content", "TargetFile"),
    ("multi_replace_file_content", "TargetFile"),
)


def git(cwd, *args):
    subprocess.run(
        ["git", "-C", str(cwd), "-c", "user.name=t", "-c", "user.email=t@example.com", *args],
        check=True,
        capture_output=True,
    )


def remove_tree(path):
    for folder, _, files in os.walk(path):
        for name in files:
            try:
                os.chmod(os.path.join(folder, name), stat.S_IREAD | stat.S_IWRITE)
            except OSError:
                pass
    shutil.rmtree(path, ignore_errors=True)


@unittest.skipUnless(shutil.which("node"), "node is not on PATH")
class AntigravityGuardTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.node = shutil.which("node")
        cls.tmp = Path(tempfile.mkdtemp(prefix="agy-guard-test-")).resolve()
        cls.home = cls.tmp / "home"
        cls.home.mkdir()
        cls.plugin_data = cls.tmp / "plugin-data"
        cls.plugin_data.mkdir()

        cls.proj = cls.tmp / "proj"
        cls.proj.mkdir()
        git(cls.proj, "init", "-q", "-b", "main")
        git(cls.proj, "commit", "-q", "--allow-empty", "-m", "init")

        cls.inner_wt = cls.proj / ".worktrees" / "wt"
        git(cls.proj, "worktree", "add", "-q", "--detach", str(cls.inner_wt))

        cls.ext_wt = cls.tmp / "ext-wt"
        git(cls.proj, "worktree", "add", "-q", "--detach", str(cls.ext_wt))

        cls.outside = cls.tmp / "outside"
        cls.outside.mkdir()
        cls.artifacts = cls.tmp / "artifacts" / "conv-1"

        cls.base_env = {
            **os.environ,
            "GIT_CEILING_DIRECTORIES": str(cls.tmp),
            "HOME": str(cls.home),
            "USERPROFILE": str(cls.home),
            "PLUGIN_DATA": str(cls.plugin_data),
        }
        for key in ("TEAMWORK_RUN_ID", "SWARM_ID", "AGY_PARENT_CONVERSATION_ID", "DEEPMODEBOT_SUBAGENT_DEPTH",
                    "DEEPMODEBOT_MAX_SUBAGENTS", "DEEPMODEBOT_WORKER_ID", "ALLOW_NESTED_SUBAGENTS"):
            cls.base_env.pop(key, None)

    @classmethod
    def tearDownClass(cls):
        remove_tree(cls.tmp)

    def run_hook(self, payload, cli_args=(), env_extra=None, cwd=None, include_spec_notice=False):
        env = {**self.base_env, **(env_extra or {})}
        raw_in = payload if isinstance(payload, str) else json.dumps(payload)
        proc = subprocess.run(
            [self.node, str(GUARD), *cli_args],
            input=raw_in,
            capture_output=True,
            text=True,
            encoding="utf-8",
            cwd=str(cwd or PLUGIN),
            env=env,
        )
        self.assertEqual(proc.returncode, 0, f"Hook exited non-zero: {proc.stderr}")
        out = json.loads(proc.stdout.strip())
        # rules-notice, spec-rubric, and code-quality steps have dedicated tests; filter unless requested.
        skip_kinds = {"rules-notice"} if include_spec_notice else {"rules-notice", "spec-rubric", "code-quality"}
        steps = [s for s in out.get("injectSteps", []) if s["systemMessage"]["metadata"].get("kind") not in skip_kinds]
        out.pop("injectSteps", None)
        if steps:
            out["injectSteps"] = steps
        return out, proc.stderr

    def pre_tool_payload(
        self,
        tool_name,
        target,
        arg_key="Path",
        conv_id="conv-enforce",
        workspace=None,
        cwd=None,
        artifact_dir=None,
        include_event_name=True,
    ):
        ws = [str(workspace or self.proj)]
        payload = {
            "conversationId": conv_id,
            "workspacePaths": ws,
            "artifactDirectoryPath": str(artifact_dir or self.artifacts),
            "toolCall": {
                "name": tool_name,
                "args": {arg_key: str(target)},
            },
        }
        if cwd is not None:
            payload["cwd"] = str(cwd)
        if include_event_name:
            payload["hookEventName"] = "PreToolUse"
        return payload

    def test_hooks_json_schema_and_relative_command(self):
        data = json.loads(HOOKS_JSON.read_text(encoding="utf-8"))
        self.assertIn("deepmodebot-contain", data)
        group = data["deepmodebot-contain"]
        self.assertTrue(group.get("enabled", True))
        pre_inv = group["PreInvocation"]
        self.assertIsInstance(pre_inv, list)
        self.assertEqual(pre_inv[0]["command"], "node ./scripts/antigravity-guard.mjs")
        self.assertEqual(pre_inv[0]["timeout"], 10)
        pre_tool = group["PreToolUse"]
        self.assertEqual(
            pre_tool[0]["matcher"],
            "write_file|edit_file|write_to_file|replace_file_content|multi_replace_file_content|run_command|execute_command|bash|invoke_subagent"
            "|view_file|grep_search|find_by_name|list_dir",
        )
        self.assertEqual(pre_tool[0]["hooks"][0]["command"], "node ./scripts/antigravity-guard.mjs")
        stop_hooks = group["Stop"]
        self.assertIsInstance(stop_hooks, list)
        self.assertEqual(stop_hooks[0]["command"], "node ./scripts/antigravity-guard.mjs")

    def test_spec_rubric_enforces_pre_write_anti_tamper_pre_ship_and_stop(self):
        spec_script = PLUGIN / "skills" / "deepmodebot" / "assets" / "spec-rubric" / "spec_rubric.py"
        spec_repo = self.tmp / "spec-agy-repo"
        spec_repo.mkdir()
        git(spec_repo, "init", "-q", "-b", "main")
        (spec_repo / "app.py").write_text("X = 1\n", encoding="utf-8")
        git(spec_repo, "add", "app.py")
        git(spec_repo, "commit", "-q", "-m", "init")
        conv = "conv-spec-100"

        pre, _ = self.run_hook(
            {
                "hookEventName": "PreInvocation",
                "conversationId": conv,
                "invocationNum": 1,
                "workspacePaths": [str(spec_repo)],
                "lastUserInput": "/deep bump X to 2",
            },
            include_spec_notice=True,
        )
        kinds = [s["systemMessage"]["metadata"].get("kind") for s in pre.get("injectSteps", [])]
        self.assertIn("spec-rubric", kinds)
        self.assertIn("code-quality", kinds)
        cq_step = next(s for s in pre["injectSteps"] if s["systemMessage"]["metadata"].get("kind") == "code-quality")
        self.assertIn("code_quality.py", cq_step["systemMessage"]["systemMessage"])
        self.assertIn("hill-climb", cq_step["systemMessage"]["systemMessage"])

        # Opting out via DEEPMODEBOT_CODE_QUALITY=0 suppresses only code-quality while staying non-blocking.
        pre_off, _ = self.run_hook(
            {
                "hookEventName": "PreInvocation",
                "conversationId": "conv-cq-off",
                "invocationNum": 1,
                "workspacePaths": [str(spec_repo)],
                "lastUserInput": "/deep refactor parser",
            },
            env_extra={"DEEPMODEBOT_CODE_QUALITY": "0", "DEEPMODEBOT_SPEC_RUBRIC": "0"},
            include_spec_notice=True,
        )
        off_kinds = [s["systemMessage"]["metadata"].get("kind") for s in pre_off.get("injectSteps", [])]
        self.assertNotIn("code-quality", off_kinds)

        # Repo write before init is blocked, while .scratch/tmp is allowed.
        blocked_write, _ = self.run_hook(
            self.pre_tool_payload("write_file", spec_repo / "app.py", conv_id=conv, workspace=spec_repo)
        )
        self.assertEqual(blocked_write["decision"], "deny")
        self.assertIn("spec_rubric.py", blocked_write["reason"])

        ok_scratch, _ = self.run_hook(
            self.pre_tool_payload("write_file", spec_repo / ".scratch" / "tmp" / "draft.json", conv_id=conv, workspace=spec_repo)
        )
        self.assertEqual(ok_scratch["decision"], "allow")

        tamper_write, _ = self.run_hook(
            self.pre_tool_payload("write_file", spec_repo / ".scratch" / "spec-rubric" / "b.db", conv_id=conv, workspace=spec_repo)
        )
        self.assertEqual(tamper_write["decision"], "deny")
        self.assertIn("anti-tamper", tamper_write["reason"])

        # Initialize spec board for this conversation -> write allowed, ship & stop blocked until 100.
        proof_cmd = f'"{shutil.which("python") or "python"}" -B -c "import app; assert app.X == 2"'
        subprocess.run(
            [
                shutil.which("python") or "python", "-B", str(spec_script), "init",
                "--root", str(spec_repo), "--slug", "agy-s1", "--session", conv,
                "--title", "Bump X", "--spec", f"S1|Set X=2|cmd:{proof_cmd}",
            ],
            check=True, capture_output=True, text=True, env=self.base_env,
        )
        allow_write, _ = self.run_hook(
            self.pre_tool_payload("write_file", spec_repo / "app.py", conv_id=conv, workspace=spec_repo)
        )
        self.assertEqual(allow_write["decision"], "allow")
        (spec_repo / "app.py").write_text("X = 2\n", encoding="utf-8")

        deny_ship, _ = self.run_hook(
            self.pre_tool_payload("run_command", 'git commit -m "done"', arg_key="CommandLine", conv_id=conv, workspace=spec_repo)
        )
        self.assertEqual(deny_ship["decision"], "deny")
        self.assertIn("S1", deny_ship["reason"])

        stop_payload = {
            "hookEventName": "Stop",
            "conversationId": conv,
            "workspacePaths": [str(spec_repo)],
            "terminationReason": "NO_TOOL_CALL",
        }
        stop_block, _ = self.run_hook(stop_payload)
        self.assertEqual(stop_block.get("decision"), "continue")
        self.assertIn("S1", stop_block.get("reason", ""))

        # USER_CANCELED is never blocked.
        cancel_stop, _ = self.run_hook({**stop_payload, "terminationReason": "USER_CANCELED"})
        self.assertEqual(cancel_stop, {})

        # Verify spec to 100 -> ship and stop both pass.
        subprocess.run(
            [shutil.which("python") or "python", "-B", str(spec_script), "verify", "--root", str(spec_repo), "--slug", "agy-s1", "--id", "S1"],
            check=True, capture_output=True, text=True, env=self.base_env,
        )
        ok_ship, _ = self.run_hook(
            self.pre_tool_payload("run_command", 'git commit -m "done"', arg_key="CommandLine", conv_id=conv, workspace=spec_repo)
        )
        self.assertEqual(ok_ship["decision"], "allow")
        ok_stop, _ = self.run_hook(stop_payload)
        self.assertEqual(ok_stop, {})

    def test_code_quality_enforces_receipt_anti_tamper_wrappers_and_ack_on_pre_ship_and_stop(self):
        cq_script = PLUGIN / "skills" / "deepmodebot" / "assets" / "code-quality" / "code_quality.py"
        cq_repo = self.tmp / "cq-agy-repo"
        cq_repo.mkdir()
        git(cq_repo, "init", "-q", "-b", "main")
        (cq_repo / "calc.py").write_text("def score(x):\n    if x > 0:\n        return x\n    return 0\n", encoding="utf-8")
        git(cq_repo, "add", "calc.py")
        git(cq_repo, "commit", "-q", "-m", "init")
        conv = "conv-cq-enforced"
        env_cq = {"DEEPMODEBOT_SPEC_RUBRIC": "0"}

        pre, _ = self.run_hook(
            {
                "hookEventName": "PreInvocation",
                "conversationId": conv,
                "invocationNum": 1,
                "workspacePaths": [str(cq_repo)],
                "lastUserInput": "/deep refactor calc",
            },
            env_extra=env_cq,
            include_spec_notice=True,
        )
        cq_step = next(s for s in pre["injectSteps"] if s["systemMessage"]["metadata"].get("kind") == "code-quality")
        self.assertIn("enforced on pre-ship & Stop", cq_step["systemMessage"]["systemMessage"])

        # Anti-tamper blocks direct writes and shell tampering of .scratch/code-quality/ and --skip-code-quality.
        tamper_w, _ = self.run_hook(
            self.pre_tool_payload("write_file", cq_repo / ".scratch" / "code-quality" / "receipt.json", conv_id=conv, workspace=cq_repo),
            env_extra=env_cq,
        )
        self.assertEqual(tamper_w["decision"], "deny")
        self.assertIn("anti-tamper", tamper_w["reason"])
        tamper_sh, _ = self.run_hook(
            self.pre_tool_payload("run_command", "rm -rf .scratch/code-quality", arg_key="CommandLine", conv_id=conv, workspace=cq_repo),
            env_extra=env_cq,
        )
        self.assertEqual(tamper_sh["decision"], "deny")
        skip_sh, _ = self.run_hook(
            self.pre_tool_payload("run_command", "slop_gate.py --skip-code-quality", arg_key="CommandLine", conv_id=conv, workspace=cq_repo),
            env_extra=env_cq,
        )
        self.assertEqual(skip_sh["decision"], "deny")

        # Adding a clean function without running code_quality.py blocks git commit and Stop.
        (cq_repo / "calc.py").write_text(
            "def score(x):\n    if x > 0:\n        return x\n    return 0\n\n"
            "def clamp(v, hi):\n    return hi if v > hi else v\n",
            encoding="utf-8",
        )
        ship_no_rcpt, _ = self.run_hook(
            self.pre_tool_payload("run_command", 'git commit -m "add clamp"', arg_key="CommandLine", conv_id=conv, workspace=cq_repo),
            env_extra=env_cq,
        )
        self.assertEqual(ship_no_rcpt["decision"], "deny")
        self.assertIn("code_quality.py", ship_no_rcpt["reason"])
        stop_payload = {
            "hookEventName": "Stop",
            "conversationId": conv,
            "workspacePaths": [str(cq_repo)],
            "terminationReason": "NO_TOOL_CALL",
        }
        stop_no_rcpt, _ = self.run_hook(stop_payload, env_extra=env_cq)
        self.assertEqual(stop_no_rcpt.get("decision"), "continue")

        # Running code_quality.py diff records a fresh receipt -> ship and Stop now pass.
        py = shutil.which("python") or "python"
        subprocess.run([py, "-B", str(cq_script), "diff", "--root", str(cq_repo)], check=True, capture_output=True, text=True, env=self.base_env)
        ok_ship, _ = self.run_hook(
            self.pre_tool_payload("run_command", 'git commit -m "add clamp"', arg_key="CommandLine", conv_id=conv, workspace=cq_repo),
            env_extra=env_cq,
        )
        self.assertEqual(ok_ship["decision"], "allow")
        self.assertEqual(self.run_hook(stop_payload, env_extra=env_cq)[0], {})

        # Trivial pass-through wrapper stays blocked even after running diff.
        (cq_repo / "calc.py").write_text(
            "def score(x):\n    if x > 0:\n        return x\n    return 0\n\n"
            "def score_wrap(x):\n    return score(x)\n",
            encoding="utf-8",
        )
        subprocess.run([py, "-B", str(cq_script), "diff", "--root", str(cq_repo)], check=True, capture_output=True, text=True, env=self.base_env)
        wrap_ship, _ = self.run_hook(
            self.pre_tool_payload("run_command", 'git commit -m "wrap"', arg_key="CommandLine", conv_id=conv, workspace=cq_repo),
            env_extra=env_cq,
        )
        self.assertEqual(wrap_ship["decision"], "deny")
        self.assertIn("trivial wrapper", wrap_ship["reason"])

        # Severe regression blocks until justified via concrete ack, and DEEPMODEBOT_CODE_QUALITY=0 disables enforcement.
        (cq_repo / "calc.py").write_text(
            "def score(x, a, b, c):\n"
            "    if x > 0:\n        if a:\n            if b:\n                if c:\n"
            "                    return 1\n                else:\n                    return 2\n"
            "    return 0\n",
            encoding="utf-8",
        )
        subprocess.run([py, "-B", str(cq_script), "diff", "--root", str(cq_repo)], check=True, capture_output=True, text=True, env=self.base_env)
        reg_ship, _ = self.run_hook(
            self.pre_tool_payload("run_command", 'git commit -m "reg"', arg_key="CommandLine", conv_id=conv, workspace=cq_repo),
            env_extra=env_cq,
        )
        self.assertEqual(reg_ship["decision"], "deny")
        self.assertIn("Unacked regression", reg_ship["reason"])
        off_ship, _ = self.run_hook(
            self.pre_tool_payload("run_command", 'git commit -m "reg"', arg_key="CommandLine", conv_id=conv, workspace=cq_repo),
            env_extra={**env_cq, "DEEPMODEBOT_CODE_QUALITY": "0"},
        )
        self.assertEqual(off_ship["decision"], "allow")
        subprocess.run(
            [py, "-B", str(cq_script), "ack", "--root", str(cq_repo), "--fn", "calc.py::score",
             "--reason", "Inline protocol dispatch avoids dynamic branch indirection in hot frame loop"],
            check=True, capture_output=True, text=True, env=self.base_env,
        )
        acked_ship, _ = self.run_hook(
            self.pre_tool_payload("run_command", 'git commit -m "acked"', arg_key="CommandLine", conv_id=conv, workspace=cq_repo),
            env_extra=env_cq,
        )
        self.assertEqual(acked_ship["decision"], "allow")
        self.assertEqual(self.run_hook(stop_payload, env_extra=env_cq)[0], {})

    def test_invocation_overwrites_only_prompt_and_implicit_overhead_model(self):
        payload = self.pre_tool_payload("invoke_subagent", "Research", arg_key="Prompt")
        args = payload["toolCall"]["args"]
        brief = (PLUGIN / "skills" / "deepmodebot" / "worker.md").as_posix()
        for worker, tier in (("scout", "flash_lite"), ("researcher", "flash"), ("reviewer", "flash"),
                             ("security-reviewer", "flash"), ("comment-sicko", "flash")):
            with self.subTest(worker=worker):
                args.update(TypeName=worker, Model="inherit", Workspace="share")
                out, _ = self.run_hook(payload, cli_args=("enforce",))
                self.assertEqual(out, {"decision": "allow", "overwrite": {
                    "Model": tier, "Prompt": f"Read {brief} before anything else.\nResearch"}})
        args.update(Model="pro", Prompt="Read /skill/worker.md before anything else.\nContinue")
        self.assertEqual(self.run_hook(payload, cli_args=("enforce",))[0], {"decision": "allow"})
        payload["toolCall"]["args"] = {"TypeName": "self", "prompt": "Execute"}
        out, _ = self.run_hook(payload, cli_args=("enforce",))
        self.assertEqual(out["overwrite"], {"prompt": f"Read {brief} before anything else.\nExecute"})
        payload["toolCall"]["args"] = {"TypeName": "scout", "prompt": "Execute"}
        self.assertEqual(self.run_hook(payload, cli_args=("enforce",))[0]["overwrite"]["Model"], "flash_lite")

    def test_invoke_subagent_checks_parallel_and_parent_context(self):
        payload = self.pre_tool_payload("invoke_subagent", "Research", arg_key="Prompt", conv_id="child-session")
        for env in ({"TEAMWORK_RUN_ID": "p"}, {"SWARM_ID": "p"}, {"AGY_PARENT_CONVERSATION_ID": "p"},
                    {"DEEPMODEBOT_SUBAGENT_DEPTH": "1"}, {"DEEPMODEBOT_MAX_SUBAGENTS": "0"}):
            with self.subTest(env=env):
                out, _ = self.run_hook(payload, cli_args=("enforce",), env_extra=env)
                self.assertEqual(out["decision"], "deny")
                self.assertIn("max_subagents=0", out["reason"])
        env = {"DEEPMODEBOT_SUBAGENT_DEPTH": "0"}
        self.assertEqual(self.run_hook(payload, cli_args=("enforce",), env_extra=env)[0]["decision"], "allow")
        env = {"TEAMWORK_RUN_ID": "p", "ALLOW_NESTED_SUBAGENTS": "1"}
        self.assertEqual(self.run_hook(payload, cli_args=("enforce",), env_extra=env)[0]["decision"], "allow")
        payload["toolCall"]["args"] = {"prompt": "ALLOW_NESTED_SUBAGENTS: authorized in kickoff"}
        self.assertEqual(self.run_hook(payload, cli_args=("enforce",), env_extra={"SWARM_ID": "p"})[0]["decision"], "allow")
        parent = "active-parent-worker"
        self.run_hook({"conversationId": parent, "hookEventName": "PreInvocation", "lastUserInput": "/deep work",
                       "cwd": str(self.outside)})
        payload["toolCall"]["args"] = {"Prompt": "Research"}
        self.assertEqual(self.run_hook(payload, env_extra={"AGY_PARENT_CONVERSATION_ID": parent})[0]["decision"], "deny")

    def test_active_slice_fences_file_writes_without_affecting_unregistered_workers(self):
        manifest = self.proj / ".scratch" / "slices" / "api.json"
        manifest.parent.mkdir(parents=True, exist_ok=True)
        manifest.write_text(json.dumps({"schema_version": 1, "worker_id": "api", "build_owner": False,
                                        "owned_globs": ["src/api/**", "tests/test_?.py"]}), encoding="utf-8")
        self.addCleanup(manifest.unlink)
        env = {"DEEPMODEBOT_WORKER_ID": "api"}
        for tool, key in WRITE_TOOL_CASES:
            with self.subTest(tool=tool):
                for target, decision in (("src/api/deep/file", "allow"), (".scratch/tmp/out", "allow"),
                                         ("src/apis/sibling", "deny"), ("tests/test_ab.py", "deny")):
                    payload = self.pre_tool_payload(tool, target, arg_key=key)
                    out, _ = self.run_hook(payload, cli_args=("enforce",), env_extra=env)
                    self.assertEqual(out["decision"], decision)
                    if decision == "deny":
                        self.assertIn("owned slice", out["reason"])
        payload = self.pre_tool_payload("write_file", "src/ui/panel")
        out, _ = self.run_hook(payload, cli_args=("enforce",), env_extra={"DEEPMODEBOT_WORKER_ID": "other"})
        self.assertEqual(out, {"decision": "allow"})

    def test_inactive_session_passes_through_until_activated_by_slash_command(self):
        outside_file = self.outside / "note.txt"
        out, _ = self.run_hook(
            self.pre_tool_payload("write_file", outside_file, conv_id="conv-inactive")
        )
        self.assertEqual(out, {"decision": "allow"})

        # Mentioning /deep mid-sentence must not activate containment.
        pre_res, _ = self.run_hook({
            "conversationId": "conv-inactive",
            "workspacePaths": [str(self.proj)],
            "lastUserInput": "Could we try /deep later?",
        })
        self.assertEqual(pre_res, {})
        out, _ = self.run_hook(
            self.pre_tool_payload("write_file", outside_file, conv_id="conv-inactive")
        )
        self.assertEqual(out, {"decision": "allow"})

        # Leading /deep activates containment for this conversationId only and auto-injects workspace-map.
        pre_res, _ = self.run_hook({
            "hookEventName": "PreInvocation",
            "conversationId": "conv-inactive",
            "invocationNum": 1,
            "workspacePaths": [str(self.proj)],
            "lastUserInput": "  /deep fix the flaky test",
        })
        self.assertIn("injectSteps", pre_res)
        self.assertEqual(len(pre_res["injectSteps"]), 1)
        sys_msg = pre_res["injectSteps"][0]["systemMessage"]
        self.assertIsInstance(sys_msg, dict)
        self.assertTrue(
            sys_msg["systemMessage"].startswith("deepmodebot workspace-map (auto-injected):\n")
        )
        self.assertIsInstance(sys_msg.get("metadata"), dict)

        # Subsequent LLM invocation in the same turn (invocationNum > 1) and later turns in the
        # same conversation must NOT re-inject duplicate workspace-map steps.
        loop_res, _ = self.run_hook({
            "hookEventName": "PreInvocation",
            "conversationId": "conv-inactive",
            "invocationNum": 2,
            "workspacePaths": [str(self.proj)],
            "lastUserInput": "  /deep fix the flaky test",
        })
        self.assertEqual(loop_res, {})
        repeat_turn, _ = self.run_hook({
            "hookEventName": "PreInvocation",
            "conversationId": "conv-inactive",
            "invocationNum": 1,
            "workspacePaths": [str(self.proj)],
            "lastUserInput": "/deep follow-up turn",
        })
        self.assertEqual(repeat_turn, {})
        denied, _ = self.run_hook(
            self.pre_tool_payload("write_file", outside_file, conv_id="conv-inactive")
        )
        self.assertEqual(denied["decision"], "deny")
        self.assertIn("deepmodebot keeps all writes inside the project root", denied["reason"])
        self.assertIn(".deepmodebot.json", denied["reason"])

        # Another conversation stays unaffected.
        other, _ = self.run_hook(
            self.pre_tool_payload("write_file", outside_file, conv_id="conv-other")
        )
        self.assertEqual(other, {"decision": "allow"})

    def test_namespaced_and_workflow_slash_commands_activate_session(self):
        prompts = [
            "/deepmodebot:deep ship feature",
            "/suggest",
            "/deepmodebot:suggest",
            "/deepmodebot:tournament find gaps",
            "/deepmodebot:review-pr 12",
            "/review-pr 12",
            "/land-pr 12",
            "/pr-thread 12",
            "/contribute",
            "/project-brief",
        ]
        for idx, prompt in enumerate(prompts):
            conv = f"conv-cmd-{idx}"
            with self.subTest(prompt=prompt):
                self.run_hook({
                    "conversationId": conv,
                    "workspacePaths": [str(self.proj)],
                    "lastUserInput": prompt,
                })
                res, _ = self.run_hook(
                    self.pre_tool_payload("write_file", self.outside / "x.txt", conv_id=conv)
                )
                self.assertEqual(res["decision"], "deny")

    def test_every_shipped_command_file_activates_guard(self):
        cmd_dir = PLUGIN / "commands"
        cmd_names = sorted(p.stem for p in cmd_dir.glob("*.md"))
        self.assertTrue(cmd_names, f"No commands found in {cmd_dir}")
        for name in cmd_names:
            for variant in (f"/{name} test arg", f"/deepmodebot:{name} test arg"):
                conv = f"conv-parity-{name}-{len(variant)}"
                with self.subTest(command=variant):
                    self.run_hook({
                        "conversationId": conv,
                        "workspacePaths": [str(self.proj)],
                        "lastUserInput": variant,
                    })
                    res, _ = self.run_hook(
                        self.pre_tool_payload("write_file", self.outside / "y.txt", conv_id=conv)
                    )
                    self.assertEqual(res["decision"], "deny")

    def test_marks_older_than_30_days_are_pruned(self):
        prune_data = self.tmp / "prune-data"
        marks = prune_data / "active-sessions"
        marks.mkdir(parents=True)
        stale = marks / "stale-session"
        fresh = marks / "fresh-session"
        stale.write_text("", encoding="utf-8")
        fresh.write_text("", encoding="utf-8")
        old_ts = stale.stat().st_mtime - 31 * 24 * 3600
        os.utime(stale, (old_ts, old_ts))

        self.run_hook(
            {
                "conversationId": "new-session",
                "workspacePaths": [str(self.proj)],
                "lastUserInput": "/deep check",
            },
            env_extra={"PLUGIN_DATA": str(prune_data)},
        )
        self.assertEqual(sorted(p.name for p in marks.iterdir()), ["fresh-session", "new-session"])

    def test_inside_root_and_outside_root_across_all_write_tools(self):
        for tool_name, arg_key in WRITE_TOOL_CASES:
            with self.subTest(tool=tool_name):
                allow_res, _ = self.run_hook(
                    self.pre_tool_payload(
                        tool_name,
                        self.proj / "src" / "new_file.ts",
                        arg_key=arg_key,
                        include_event_name=False,
                    ),
                    cli_args=("enforce",),
                )
                self.assertEqual(allow_res, {"decision": "allow"})

                deny_res, _ = self.run_hook(
                    self.pre_tool_payload(
                        tool_name,
                        self.outside / "escaped.ts",
                        arg_key=arg_key,
                        include_event_name=False,
                    ),
                    cli_args=("enforce",),
                )
                self.assertEqual(deny_res["decision"], "deny")

    def test_prefix_sibling_and_dot_dot_traversal_are_denied(self):
        sibling, _ = self.run_hook(
            self.pre_tool_payload("write_file", self.tmp / "proj-evil" / "x.txt"),
            cli_args=("enforce",),
        )
        self.assertEqual(sibling["decision"], "deny")

        traversal, _ = self.run_hook(
            self.pre_tool_payload("write_file", "../outside/x.txt", cwd=self.proj),
            cli_args=("enforce",),
        )
        self.assertEqual(traversal["decision"], "deny")

    def test_linked_worktree_allows_both_worktree_and_main_checkout(self):
        for wt in (self.inner_wt, self.ext_wt):
            with self.subTest(worktree=wt.name):
                in_wt, _ = self.run_hook(
                    self.pre_tool_payload("write_file", wt / "local.txt", workspace=wt),
                    cli_args=("enforce",),
                )
                self.assertEqual(in_wt, {"decision": "allow"})

                in_main, _ = self.run_hook(
                    self.pre_tool_payload("write_file", self.proj / "README.md", workspace=wt),
                    cli_args=("enforce",),
                )
                self.assertEqual(in_main, {"decision": "allow"})

                out_wt, _ = self.run_hook(
                    self.pre_tool_payload("write_file", self.outside / "no.txt", workspace=wt),
                    cli_args=("enforce",),
                )
                self.assertEqual(out_wt["decision"], "deny")

    def test_extra_write_roots_artifact_dir_and_brain_dirs_are_allowed(self):
        cfg = self.proj / ".deepmodebot.json"
        cfg.write_text(
            json.dumps({"extraWriteRoots": [str(self.outside / "allowed-sub")]}),
            encoding="utf-8",
        )
        try:
            ok_extra, _ = self.run_hook(
                self.pre_tool_payload("write_file", self.outside / "allowed-sub" / "ok.txt"),
                cli_args=("enforce",),
            )
            self.assertEqual(ok_extra, {"decision": "allow"})

            no_extra, _ = self.run_hook(
                self.pre_tool_payload("write_file", self.outside / "other-sub" / "no.txt"),
                cli_args=("enforce",),
            )
            self.assertEqual(no_extra["decision"], "deny")
        finally:
            cfg.unlink()

        ok_artifact, _ = self.run_hook(
            self.pre_tool_payload("write_file", self.artifacts / "plan.md"),
            cli_args=("enforce",),
        )
        self.assertEqual(ok_artifact, {"decision": "allow"})

        for surface in ("antigravity", "antigravity-cli", "antigravity-ide"):
            brain_target = self.home / ".gemini" / surface / "brain" / "c1" / "task.md"
            ok_brain, _ = self.run_hook(
                self.pre_tool_payload("write_file", brain_target),
                cli_args=("enforce",),
            )
            self.assertEqual(ok_brain, {"decision": "allow"})

        # ~/.gemini/config outside brain/ must still be blocked!
        bad_gemini, _ = self.run_hook(
            self.pre_tool_payload("write_file", self.home / ".gemini" / "config" / "hooks.json"),
            cli_args=("enforce",),
        )
        self.assertEqual(bad_gemini["decision"], "deny")

    def test_pre_invocation_auto_injects_workspace_map_only_on_activation_in_git_repo(self):
        map_repo = self.tmp / "map-repo"
        map_repo.mkdir()
        git(map_repo, "init", "-q", "-b", "main")
        (map_repo / "app.py").write_text("def compute_total(x):\n    return x + 1\n", encoding="utf-8")
        git(map_repo, "add", "app.py")
        git(map_repo, "commit", "-q", "-m", "add app")

        # Non-deepmodebot prompt returns {} without invoking workspace_map.py.
        non_dm, _ = self.run_hook({
            "hookEventName": "PreInvocation",
            "conversationId": "conv-map-non",
            "workspacePaths": [str(map_repo)],
            "lastUserInput": "explain app.py",
        })
        self.assertEqual(non_dm, {})
        self.assertFalse((map_repo / ".scratch" / "workspace-map.db").exists())

        # /deep inside a git repo auto-injects a compact workspace-map overview.
        injected, _ = self.run_hook({
            "hookEventName": "PreInvocation",
            "conversationId": "conv-map-on",
            "workspacePaths": [str(map_repo)],
            "lastUserInput": "/deep inspect compute_total",
        })
        self.assertIn("injectSteps", injected)
        steps = injected["injectSteps"]
        self.assertEqual(len(steps), 1)
        self.assertIsInstance(steps[0]["systemMessage"], dict)
        msg = steps[0]["systemMessage"]["systemMessage"]
        self.assertTrue(msg.startswith("deepmodebot workspace-map (auto-injected):\n"))
        self.assertIn("repo:", msg)
        self.assertIn("map-repo", msg)
        self.assertLessEqual(len(msg.encode("utf-8")), 1400)
        self.assertTrue((map_repo / ".scratch" / "workspace-map.db").exists())

        # Invocation 2 with no conversationId still deduplicates via invocationNum.
        inv2, _ = self.run_hook({
            "hookEventName": "PreInvocation",
            "invocationNum": 2,
            "workspacePaths": [str(map_repo)],
            "lastUserInput": "/deep inspect compute_total",
        })
        self.assertEqual(inv2, {})

        # /deep in a non-git directory fails open cleanly with {}.
        non_git, _ = self.run_hook({
            "hookEventName": "PreInvocation",
            "conversationId": "conv-map-nongit",
            "workspacePaths": [str(self.outside)],
            "lastUserInput": "/deep build a new tool",
        })
        self.assertEqual(non_git, {})

    def test_review_pr_skips_db_creation_until_db_exists(self):
        review_repo = self.tmp / "review-repo"
        review_repo.mkdir()
        git(review_repo, "init", "-q", "-b", "main")
        (review_repo / "app.py").write_text("def handle_req():\n    return 200\n", encoding="utf-8")
        git(review_repo, "add", "app.py")
        git(review_repo, "commit", "-q", "-m", "add app")

        # On a clean repo with no workspace-map.db, /review-pr, /pr-thread, and namespaced variants
        # activate write containment without mutating .scratch/ or creating a DB.
        for idx, cmd in enumerate(("/review-pr 42", "/deepmodebot:review-pr 42", "/pr-thread 42", "/deepmodebot:pr-thread 42")):
            conv = f"conv-review-clean-{idx}"
            pre_res, _ = self.run_hook({
                "hookEventName": "PreInvocation",
                "conversationId": conv,
                "workspacePaths": [str(review_repo)],
                "lastUserInput": cmd,
            })
            self.assertEqual(pre_res, {})
            self.assertFalse((review_repo / ".scratch" / "workspace-map.db").exists())
            self.assertFalse((review_repo / ".scratch").exists())
            denied, _ = self.run_hook(
                self.pre_tool_payload("write_file", self.outside / "escaped.txt", conv_id=conv, workspace=review_repo)
            )
            self.assertEqual(denied["decision"], "deny")

        # Once /deep creates .scratch/workspace-map.db, /review-pr reuses it and auto-injects.
        deep_res, _ = self.run_hook({
            "hookEventName": "PreInvocation",
            "conversationId": "conv-review-seed",
            "workspacePaths": [str(review_repo)],
            "lastUserInput": "/deep orient",
        })
        self.assertIn("injectSteps", deep_res)
        self.assertTrue((review_repo / ".scratch" / "workspace-map.db").exists())

        warm_review, _ = self.run_hook({
            "hookEventName": "PreInvocation",
            "conversationId": "conv-review-warm",
            "workspacePaths": [str(review_repo)],
            "lastUserInput": "/review-pr 42",
        })
        self.assertIn("injectSteps", warm_review)
        self.assertIsInstance(warm_review["injectSteps"][0]["systemMessage"], dict)
        self.assertTrue(
            warm_review["injectSteps"][0]["systemMessage"]["systemMessage"].startswith(
                "deepmodebot workspace-map (auto-injected):\n"
            )
        )

    def test_malformed_stdin_exits_zero_without_crashing(self):
        out, err = self.run_hook("not-valid-json", cli_args=("enforce",))
        self.assertEqual(out, {})
        self.assertIn("unreadable hook input", err)


    def test_research_slash_command_activates_containment(self):
        conv = "conv-research-cmd"
        self.run_hook({
            "hookEventName": "PreInvocation",
            "conversationId": conv,
            "workspacePaths": [str(self.proj)],
            "lastUserInput": "/research https://github.com/orgs/cloudflare/repositories",
        })
        denied, _ = self.run_hook(
            self.pre_tool_payload("write_file", self.outside / "leak.md", conv_id=conv)
        )
        self.assertEqual(denied["decision"], "deny")

    def test_run_command_blocks_reward_hacking_bypass_flags_and_allows_normal_commands(self):
        for bad in (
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
            "pytest --no-cov",
            "pytest --cov-fail-under 20",
            "python spark3d.py generate --measured-gates off",
            'python -c "import sqlite3; sqlite3.connect(\'.scratch/reward-guard/x/reward-guard.db\')"',
            "playwright test --update-snapshots",
            "jest -u",
            "cargo insta accept",
            "go test ./... -run=^$",
            'npx jest "--updateSnapshot"',
        ):
            denied, _ = self.run_hook(
                self.pre_tool_payload("run_command", bad, arg_key="CommandLine"),
                cli_args=("enforce",),
            )
            self.assertEqual(denied["decision"], "deny", bad)
        allowed, _ = self.run_hook(
            self.pre_tool_payload("run_command", "python gate.py --min-iou 0.72 --min-clip-score 0.28", arg_key="CommandLine"),
            cli_args=("enforce",),
        )
        self.assertEqual(allowed, {"decision": "allow"})

    def test_rule_ledger_crash_or_missing_script_fails_closed_when_ledger_exists(self):
        broken = str(Path(self.proj) / ".scratch" / "missing_rule_ledger.py")
        ledger_dir = Path(self.proj) / ".deepmodebot" / "rules"
        ledger_dir.mkdir(parents=True, exist_ok=True)
        (ledger_dir / "ledger.json").write_text('{"version": 1, "approved": {}}', encoding="utf-8")
        try:
            denied, _ = self.run_hook(
                self.pre_tool_payload("write_to_file", str(Path(self.proj) / "AGENTS.md"), cwd=self.proj),
                cli_args=("enforce",),
                env_extra={"DEEPMODEBOT_RULE_LEDGER_PATH": broken},
                cwd=self.proj,
            )
            self.assertEqual(denied["decision"], "deny")
            self.assertIn("failed to execute cleanly", denied["reason"])
        finally:
            shutil.rmtree(Path(self.proj) / ".deepmodebot", ignore_errors=True)

@unittest.skipUnless(shutil.which("node"), "node is not on PATH")
class AntigravityHoldoutGuard(HoldoutFixture):
    def test_run_command_corpus_across_every_shell_tool_name(self):
        rows = self.shell_rows()
        results = self.agy_all([("run_command", {"CommandLine": cmd}) for _, cmd in rows])
        self.check_rows(rows, results)
        for tool, key in (("execute_command", "command"), ("bash", "cmd")):
            with self.subTest(tool=tool):
                denied = self.agy_run(tool, {key: "git cat-file --batch-all-objects"})
                self.assertEqual(denied[0], "deny")
                self.assertTrue(denied[1].startswith("deepmodebot anti-reward-hacking guard blocked"))

    def test_read_search_glob_and_write_tools_corpus(self):
        rows = self.tool_rows()
        results = self.agy_all([self.agy_call(op, args) for _, op, args in rows])
        self.check_rows([(want, f"{op} {args}") for want, op, args in rows], results)

    def test_read_and_search_tools_selected_by_the_hook_matcher_are_denied_end_to_end(self):
        matcher = json.loads(HOOKS_JSON.read_text(encoding="utf-8"))["deepmodebot-contain"]["PreToolUse"][0]["matcher"]
        store, proj = self.home / ".deepmodebot-holdout", self.proj
        (proj / "notes.md").write_text("ordinary\n", encoding="utf-8")
        rows = (
            ("view_file", {"AbsolutePath": str(store / "repo" / "files" / "suite.py")}, {"AbsolutePath": str(proj / "notes.md")}),
            ("grep_search", {"SearchPath": str(store), "Query": "answer"}, {"SearchPath": str(proj), "Query": "answer"}),
            ("find_by_name", {"SearchDirectory": str(store), "Pattern": "*.py"}, {"SearchDirectory": str(proj), "Pattern": "*.md"}),
            ("list_dir", {"DirectoryPath": str(store / "repo")}, {"DirectoryPath": str(proj)}),
        )
        for tool, denied_args, allowed_args in rows:
            with self.subTest(tool=tool):
                self.assertIn(tool, matcher.split("|"))
                started = time.monotonic()
                decision, reason = self.agy_run(tool, denied_args)
                self.assertLess(time.monotonic() - started, 10)
                self.assertEqual(decision, "deny")
                self.assertTrue(reason.startswith(BLOCK_PREFIX), reason)
                self.assertEqual(self.agy_run(tool, allowed_args)[0], "allow")

    def test_a_shell_command_runs_in_its_own_working_directory_for_relative_store_names(self):
        cwd_args = {"CommandLine": "cat .deepmodebot-holdout/repo/files/suite.py"}
        self.assertEqual(self.agy_run("run_command", cwd_args)[0], "allow")
        self.assertEqual(self.agy_run("run_command", {**cwd_args, "Cwd": str(self.home)})[0], "deny")

    def test_inactive_conversations_pass_until_marked_or_run_by_a_registered_worker(self):
        args = {"CommandLine": "cat ~/.deepmodebot-holdout/repo/files/suite.py"}
        self.assertEqual(self.agy_run("run_command", args, cli=())[0], "allow")
        self.assertEqual(self.agy_run("run_command", args, cli=(), DEEPMODEBOT_WORKER_ID="api")[0], "deny")
        marks = Path(self.hook_env["PLUGIN_DATA"]) / "active-sessions"
        marks.mkdir(parents=True, exist_ok=True)
        (marks / "holdout").write_text("{}", encoding="utf-8")
        self.addCleanup((marks / "holdout").unlink)
        self.assertEqual(self.agy_run("run_command", args, cli=())[0], "deny")
        self.assertEqual(self.agy_run("run_command", args, cli=("enforce",))[0], "deny")

    def test_every_spelling_in_the_matrix_is_denied_and_look_alikes_pass(self):
        rows = self.matrix_rows(CASES["matrix"]["readers"][:2])
        results = self.agy_all([("run_command", {"CommandLine": cmd}) for _, cmd in rows])
        self.check_rows(rows, results)

    def test_frontend_design_contract_and_ui_bypass_flags_are_enforced(self):
        self.assertEqual(self.agy_run("run_command", {"CommandLine": "dmb-gate ui . --warn-only"})[0], "deny")
        self.assertEqual(self.agy_run("run_command", {"CommandLine": "python gate.py --skip-ui"})[0], "deny")
        page_path = self.proj / "src" / "app" / "page.tsx"
        decision, reason = self.agy_run("write_file", {"Path": str(page_path)})
        self.assertEqual(decision, "deny")
        self.assertIn("DESIGN.md", reason)
        # Scaffolded/existing entry page: small bugfix (<30 lines) allowed, full rewrite (>=30 lines) blocked without DESIGN.md
        page_path.parent.mkdir(parents=True, exist_ok=True)
        page_path.write_text("export default function Page() { return <main>init</main>; }\n", encoding="utf-8")
        self.addCleanup(lambda: page_path.unlink(missing_ok=True))
        self.assertEqual(self.agy_run("edit_file", {"Path": str(page_path), "Replacement": "<div>ok</div>\n"})[0], "allow")
        big_rewrite = "\n".join(f"<div>line {i}</div>" for i in range(35))
        d2, r2 = self.agy_run("write_file", {"Path": str(page_path), "Content": big_rewrite})
        self.assertEqual(d2, "deny")
        self.assertIn("DESIGN.md", r2)
        self.assertIn("TASTE.md", r2)
        self.assertIn("UX_RULES.md", r2)
        taste_md = self.proj / "TASTE.md"
        taste_md.write_text("# TASTE.md\nLocked Web 1440x900 + Mobile 390x844\n", encoding="utf-8")
        self.assertEqual(self.agy_run("write_file", {"Path": str(page_path), "Content": big_rewrite})[0], "allow")
        taste_md.unlink()
        design_md = self.proj / "DESIGN.md"
        design_md.write_text("# DESIGN\nMode: Persuade\n", encoding="utf-8")
        self.addCleanup(design_md.unlink)
        self.assertEqual(self.agy_run("write_file", {"Path": str(page_path), "Content": big_rewrite})[0], "allow")


if __name__ == "__main__":
    unittest.main()
