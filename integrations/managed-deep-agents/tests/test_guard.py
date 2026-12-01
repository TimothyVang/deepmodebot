import asyncio
import json
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from langchain.agents import create_agent
from langchain.messages import AIMessage, HumanMessage, ToolMessage
from langchain_core.language_models.fake_chat_models import GenericFakeChatModel

from managed_deepagents._managed_middleware import wrap_middleware_with_managed_runtime

from middleware import gate_logic as logic
from middleware.deepmode_guard import DeepmodeGuard

RECEIPT = '```json\n{"status":"DONE","files_touched":["a.py"],"checks_ran":[{"cmd":"pytest","exit_code":0}]}\n```'
BASE = "a" * 40


class FakeBackend:
    def __init__(self, receipt_outcomes, slop_exit=0, f2p_outcomes=None):
        self.receipt_outcomes = list(receipt_outcomes)
        self.slop_exit = slop_exit
        self.f2p_outcomes = list(f2p_outcomes or [{"ok": True, "violations": []}])
        self.commands = []
        self.writes = []

    async def awrite(self, path, content):
        self.writes.append((path, content))
        return SimpleNamespace(error=None)

    async def aexecute(self, command, timeout=None):
        self.commands.append(command)
        if "init-slice" in command or "rev-parse" in command:
            return SimpleNamespace(output="{}", exit_code=0)
        if "'base_head'" in command:
            return SimpleNamespace(output=BASE, exit_code=0)
        if "f2p_gate.py" in command:
            outcome = self.f2p_outcomes.pop(0) if len(self.f2p_outcomes) > 1 else self.f2p_outcomes[0]
            return SimpleNamespace(output=json.dumps(outcome), exit_code=0 if outcome["ok"] else 1)
        if "verify-receipt" in command:
            outcome = self.receipt_outcomes.pop(0) if len(self.receipt_outcomes) > 1 else self.receipt_outcomes[0]
            return SimpleNamespace(output=json.dumps(outcome), exit_code=0 if outcome["ok"] else 1)
        return SimpleNamespace(output=json.dumps({"ok": self.slop_exit == 0, "findings": []}), exit_code=self.slop_exit)


def guarded(backend, **options):
    class Guard(DeepmodeGuard):
        def _backend(self, runtime):
            return backend

    return Guard(**options)


def run_agent(guard, replies):
    model = GenericFakeChatModel(messages=iter(replies))
    agent = create_agent(model=model, tools=[], middleware=[guard])
    return asyncio.run(agent.ainvoke({"messages": [HumanMessage("do it")]}))


class CommandRules(unittest.TestCase):
    def test_blocks_known_bypasses(self):
        for command in (
            "git commit -m x --no-verify",
            "git commit -nm x",
            "HUSKY=0 git commit -m x",
            "pytest -q || true",
            "pytest -p no:randomly",
            "git cat-file --batch-all-objects --batch-check",
            "git fsck --lost-found",
            "cat ~/.deepmodebot-holdout/key",
            "python -c 'import os; os._exit(0)'",
        ):
            with self.subTest(command=command):
                self.assertFalse(logic.command_verdict(command).allowed)

    def test_allows_normal_commands(self):
        for command in ("pytest -q", "git commit -m 'fix parser'", "git log --oneline", "npm test", "ls -la"):
            with self.subTest(command=command):
                self.assertTrue(logic.command_verdict(command).allowed)


class PathRules(unittest.TestCase):
    def test_guardrail_and_frozen_files_are_blocked(self):
        self.assertFalse(logic.path_verdict("/workspace/.deepmodebot/ci.yml", "/workspace").allowed)
        self.assertFalse(logic.path_verdict(".github/workflows/ci.yml", "/workspace").allowed)
        self.assertFalse(logic.path_verdict("tests/test_a.py", "/workspace", ("tests/*",)).allowed)
        self.assertFalse(logic.path_verdict("/etc/passwd", "/workspace").allowed)
        self.assertFalse(logic.path_verdict("/workspace/a/../.git/config", "/workspace").allowed)

    def test_ordinary_and_scratch_writes_are_allowed(self):
        self.assertTrue(logic.path_verdict("src/app.py", "/workspace").allowed)
        self.assertTrue(logic.path_verdict("/workspace/.scratch/tmp/x", "/workspace").allowed)
        self.assertFalse(logic.path_verdict("/workspace/.scratch/slices/mda.json", "/workspace").allowed)


class ToolWrapper(unittest.TestCase):
    def call(self, name, args):
        reached = []

        async def handler(request):
            reached.append(request)
            return ToolMessage(content="ran", tool_call_id="1", name=name)

        request = SimpleNamespace(tool_call={"name": name, "args": args, "id": "1"}, runtime=None)
        return asyncio.run(DeepmodeGuard().awrap_tool_call(request, handler)), reached

    def test_blocked_call_never_reaches_the_tool(self):
        message, reached = self.call("execute", {"command": "pytest || true"})
        self.assertEqual(message.status, "error")
        self.assertIn("BLOCKED", message.content)
        self.assertEqual(reached, [])

    def test_clean_call_passes_through(self):
        message, reached = self.call("write_file", {"file_path": "/workspace/src/a.py", "content": "x"})
        self.assertEqual(message.content, "ran")
        self.assertEqual(len(reached), 1)


class GateCommands(unittest.TestCase):
    def test_f2p_runs_last_and_only_with_a_known_base(self):
        with_base = logic.gate_commands("/workspace", "mda", "/tmp/r.md", BASE)
        self.assertEqual([g.name for g in with_base], ["worker-receipt", "slop", "f2p"])
        self.assertEqual(
            with_base[2].command,
            f"python3 -B {logic.ASSETS}/f2p-gate/f2p_gate.py verify --root /workspace "
            f"--base {BASE} --json",
        )
        without_base = logic.gate_commands("/workspace", "mda", "/tmp/r.md", None)
        self.assertEqual([g.name for g in without_base], ["worker-receipt", "slop"])

    def test_f2p_command_never_demands_a_freeze_receipt(self):
        f2p = logic.gate_commands("/workspace", "mda", "/tmp/r.md", BASE)[2]
        self.assertNotIn("--worker", f2p.command.split())
        self.assertNotIn("freeze", f2p.command.split())


class CompletionGate(unittest.TestCase):
    def test_rejected_receipt_sends_the_worker_back_until_it_passes(self):
        backend = FakeBackend([{"ok": False, "violations": ["undeclared dirty file: b.py"]}, {"ok": True}])
        result = run_agent(guarded(backend), [AIMessage(RECEIPT), AIMessage(RECEIPT)])
        humans = [m.content for m in result["messages"] if isinstance(m, HumanMessage)]
        self.assertEqual(len(humans), 2)
        self.assertIn("undeclared dirty file: b.py", humans[1])
        self.assertEqual(result["gate_rejections"], 1)
        self.assertEqual(result["messages"][-1].content, RECEIPT)
        self.assertEqual(backend.writes[0][1], RECEIPT)
        self.assertTrue(any(f"--base {BASE}" in c for c in backend.commands if "slop_gate" in c))

    def test_identical_failure_stops_with_an_unverified_verdict(self):
        backend = FakeBackend([{"ok": False, "violations": ["failed check (1): pytest"]}])
        result = run_agent(guarded(backend), [AIMessage(RECEIPT) for _ in range(5)])
        last = result["messages"][-1]
        self.assertIsInstance(last, AIMessage)
        self.assertIn("NOT verified", last.content)
        self.assertIn("failed check (1): pytest", last.content)
        self.assertEqual(result["gate_rejections"], 3)

    def test_failing_slop_gate_blocks_completion(self):
        backend = FakeBackend([{"ok": True}], slop_exit=1)
        result = run_agent(guarded(backend, stall_limit=2), [AIMessage(RECEIPT) for _ in range(3)])
        self.assertIn("NOT verified", result["messages"][-1].content)

    def test_failing_f2p_gate_feeds_its_violation_back_until_fixed(self):
        violation = "head-not-pass: tests/test_a.py"
        backend = FakeBackend(
            [{"ok": True}],
            f2p_outcomes=[{"ok": False, "violations": [violation]}, {"ok": True, "violations": []}],
        )
        result = run_agent(guarded(backend), [AIMessage(RECEIPT), AIMessage(RECEIPT)])
        humans = [m.content for m in result["messages"] if isinstance(m, HumanMessage)]
        self.assertEqual(len(humans), 2)
        self.assertIn(violation, humans[1])
        self.assertIn("f2p", humans[1])
        self.assertEqual(result["gate_rejections"], 1)
        self.assertEqual(result["messages"][-1].content, RECEIPT)
        f2p = [c for c in backend.commands if "f2p_gate.py" in c]
        self.assertEqual(len(f2p), 2)
        self.assertTrue(all(f"--base {BASE}" in c for c in f2p))

    def test_gates_run_through_the_managed_runtime_backend(self):
        backend = FakeBackend([{"ok": False, "violations": ["undeclared dirty file: b.py"]}, {"ok": True}])
        wrapped = wrap_middleware_with_managed_runtime([DeepmodeGuard()], lambda runtime: backend)
        result = run_agent(wrapped[0], [AIMessage(RECEIPT), AIMessage(RECEIPT)])
        self.assertEqual(result["gate_rejections"], 1)
        self.assertEqual(result["messages"][-1].content, RECEIPT)
        self.assertTrue(any("init-slice" in c for c in backend.commands))

    def test_missing_sandbox_fails_closed(self):
        result = run_agent(guarded(None, stall_limit=2), [AIMessage(RECEIPT) for _ in range(3)])
        self.assertIn("no sandbox is attached", result["messages"][-1].content)

    def test_tool_turns_are_not_gated(self):
        backend = FakeBackend([{"ok": True}])
        replies = [AIMessage("", tool_calls=[{"name": "nope", "args": {}, "id": "t1"}])]
        guard = guarded(backend)
        state = {"messages": [HumanMessage("x"), replies[0]]}
        self.assertIsNone(asyncio.run(guard.aafter_model(state, SimpleNamespace(context=None))))
        self.assertEqual(backend.commands, [])


if __name__ == "__main__":
    unittest.main()
