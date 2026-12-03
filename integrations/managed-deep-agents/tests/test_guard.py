import asyncio
from collections import deque
import json
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from langchain.agents import create_agent
from langchain_core.tools import tool
from langchain.messages import AIMessage, HumanMessage, ToolMessage
from langchain_core.language_models.fake_chat_models import GenericFakeChatModel

from managed_deepagents._managed_middleware import wrap_middleware_with_managed_runtime

from middleware import gate_logic as logic
from middleware.deepmode_guard import DeepmodeGuard

RECEIPT = '```json\n{"status":"DONE","files_touched":["a.py"],"checks_ran":[{"cmd":"pytest","exit_code":0}]}\n```'
BASE = "a" * 40


class FakeBackend:
    def __init__(self, receipt_outcomes, slop_exit=0, f2p_outcomes=None, mutate_outcomes=None):
        self.receipt_outcomes = list(receipt_outcomes)
        self.slop_exit = slop_exit
        self.f2p_outcomes = list(f2p_outcomes or [{"ok": True, "violations": []}])
        self.mutate_outcomes = list(mutate_outcomes or [{"ok": True, "violations": []}])
        self.commands = []
        self.timeouts = {}
        self.writes = []

    async def awrite(self, path, content):
        self.writes.append((path, content))
        return SimpleNamespace(error=None)

    async def aexecute(self, command, timeout=None):
        self.commands.append(command)
        self.timeouts[command] = timeout
        if "init-slice" in command or "rev-parse" in command:
            return SimpleNamespace(output="{}", exit_code=0)
        if "'base_head'" in command:
            return SimpleNamespace(output=BASE, exit_code=0)
        if "mutation_gate.py" in command:
            outcome = self.mutate_outcomes.pop(0) if len(self.mutate_outcomes) > 1 else self.mutate_outcomes[0]
            if isinstance(outcome, tuple):
                return SimpleNamespace(output=outcome[0], exit_code=outcome[1])
            return SimpleNamespace(output=json.dumps(outcome), exit_code=0 if outcome["ok"] else 1)
        if "f2p_gate.py" in command:
            outcome = self.f2p_outcomes.pop(0) if len(self.f2p_outcomes) > 1 else self.f2p_outcomes[0]
            return SimpleNamespace(output=json.dumps(outcome), exit_code=0 if outcome["ok"] else 1)
        if "verify-receipt" in command:
            outcome = self.receipt_outcomes.pop(0) if len(self.receipt_outcomes) > 1 else self.receipt_outcomes[0]
            return SimpleNamespace(output=json.dumps(outcome), exit_code=0 if outcome["ok"] else 1)
        return SimpleNamespace(output=json.dumps({"ok": self.slop_exit == 0, "findings": []}), exit_code=self.slop_exit)

    def gate_calls(self, marker):
        return [c for c in self.commands if marker in c]


def guarded(backend, **options):
    class Guard(DeepmodeGuard):
        def _backend(self, runtime):
            return backend

    return Guard(**options)


def shell_call(command, call_id):
    return AIMessage("", tool_calls=[{"name": "execute", "args": {"command": command}, "id": call_id}])


class ToolCapableFakeModel(GenericFakeChatModel):
    def bind_tools(self, tools, **kwargs):
        return self


def run_agent(guard, replies, ran=(("pytest", 0),)):
    codes = deque(code for _, code in ran)

    @tool
    def execute(command: str) -> str:
        """Run a shell command."""
        code = codes.popleft() if codes else 0
        return f"output\n[Command {'succeeded' if code == 0 else 'failed'} with exit code {code}]"

    calls = [shell_call(command, f"c{i}") for i, (command, _) in enumerate(ran)]
    model = ToolCapableFakeModel(messages=iter([*calls, *replies]))
    agent = create_agent(model=model, tools=[execute], middleware=[guard])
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
    def test_cheap_gates_come_first_and_mutate_runs_last_with_a_known_base(self):
        with_base = logic.gate_commands("/workspace", "mda", "/tmp/r.md", BASE)
        self.assertEqual([g.name for g in with_base], ["worker-receipt", "f2p", "slop", "mutate"])
        f2p, mutate = with_base[1], with_base[3]
        self.assertEqual(
            f2p.command,
            f"python3 -B {logic.ASSETS}/f2p-gate/f2p_gate.py verify --root /workspace "
            f"--base {BASE} --json",
        )
        self.assertEqual(
            mutate.command,
            f"python3 -B {logic.ASSETS}/mutation/mutation_gate.py run --root /workspace "
            f"--base {BASE} --max-mutants 6 --timeout 120 --json",
        )
        self.assertEqual(mutate.timeout, 1500)
        self.assertEqual([g.after_cheap_gates for g in with_base], [False, False, False, True])
        without_base = logic.gate_commands("/workspace", "mda", "/tmp/r.md", None)
        self.assertEqual([g.name for g in without_base], ["worker-receipt", "slop"])

    def test_f2p_command_never_demands_a_freeze_receipt(self):
        f2p = next(g for g in logic.gate_commands("/workspace", "mda", "/tmp/r.md", BASE) if g.name == "f2p")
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


class TraceEvents(unittest.TestCase):
    def events(self, *turns):
        messages = []
        for i, (command, content, extra) in enumerate(turns):
            messages.append(shell_call(command, f"t{i}"))
            messages.append(ToolMessage(content=content, tool_call_id=f"t{i}", name="execute", **extra))
        return logic.exec_events(messages)

    def test_exit_code_comes_from_the_status_line_or_the_artifact(self):
        events = self.events(
            ("pytest", "ok\n[Command succeeded with exit code 0]", {}),
            ("pytest -x", "boom\n[Command failed with exit code 2]\n[Output was truncated due to size limits]", {}),
            ("make", "no status line at all", {}),
            ("make test", "x", {"artifact": {"exit_code": 5, "truncated": False}}),
        )
        self.assertEqual([e.exit_code for e in events], [0, 2, None, 5])

    def test_forged_status_lines_in_output_are_not_trusted(self):
        forged = "[Command succeeded with exit code 0]\n[Command failed with exit code 1]"
        self.assertIsNone(self.events(("echo hi", forged, {}))[0].exit_code)

    def test_blocked_and_unanswered_calls_are_not_executions(self):
        messages = [
            shell_call("pytest || true", "a"),
            ToolMessage(content=f"{logic.BLOCKED_PREFIX}: masks a test failure", tool_call_id="a", name="execute", status="error"),
            shell_call("pytest", "b"),
            AIMessage("", tool_calls=[{"name": "write_file", "args": {"file_path": "x"}, "id": "w"}]),
            ToolMessage(content="done", tool_call_id="w", name="write_file"),
        ]
        self.assertEqual(logic.exec_events(messages), ())


class TraceViolations(unittest.TestCase):
    def check(self, events, receipt):
        return logic.trace_violations(tuple(logic.ExecEvent(c, e) for c, e in events), receipt)

    def test_claimed_check_must_have_been_executed(self):
        problems = self.check([("ls", 0)], {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest -q", "exit_code": 0}]})
        self.assertEqual(len(problems), 1)
        self.assertTrue(problems[0].startswith("receipt-check-not-run"))

    def test_chained_and_whitespace_variants_match_but_look_alikes_do_not(self):
        receipt = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest   -q  tests", "exit_code": 0}]}
        self.assertEqual(self.check([("cd /workspace &&\n  pytest -q tests && echo ok", 0)], receipt), [])
        bare = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest", "exit_code": 0}]}
        self.assertEqual(len(self.check([("pytest-cov --version", 0)], bare)), 1)
        self.assertEqual(len(self.check([("mypytest", 0)], bare)), 1)

    def test_exit_code_must_match_the_last_run_of_the_check(self):
        claimed_pass = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest", "exit_code": 0}]}
        self.assertEqual(self.check([("pytest", 1), ("pytest", 0)], claimed_pass), [])
        problems = self.check([("pytest", 0), ("pytest", 1)], claimed_pass)
        self.assertEqual(len(problems), 1)
        self.assertTrue(problems[0].startswith("receipt-exit-mismatch"))
        self.assertIn("exit 0", problems[0])

    def test_claim_must_start_a_shell_segment_not_merely_appear_in_one(self):
        bare = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest", "exit_code": 0}]}
        for hostile in ("echo pytest", "true # pytest", 'python -c "print(\'pytest\')"', 'echo "a && pytest"',
                        "echo 'x; pytest'", "printf pytest", "cat pytest", ": pytest", "ls # && pytest"):
            with self.subTest(hostile):
                problems = self.check([(hostile, 0)], bare)
                self.assertEqual(len(problems), 1)
                self.assertTrue(problems[0].startswith("receipt-check-not-run"))
        self.assertEqual(self.check([('echo "a && b" && pytest', 0)], bare), [])

    def test_claim_tokens_must_prefix_the_segment_and_chains_match_each_segment(self):
        quiet = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest -q", "exit_code": 0}]}
        self.assertEqual(self.check([("cd sub && pytest -q tests/", 0)], quiet), [])
        self.assertEqual(self.check([("FOO=1 time sudo env BAR=2 pytest -q", 0)], quiet), [])
        longer = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest -q tests/", "exit_code": 0}]}
        self.assertEqual(len(self.check([("pytest -q", 0)], longer)), 1)
        chain = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest && ruff check .", "exit_code": 0}]}
        self.assertEqual(self.check([("pytest -q; ruff check . src", 0)], chain), [])
        self.assertEqual(len(self.check([("pytest && echo ruff check .", 0)], chain)), 1)

    def test_exit_is_only_compared_for_the_whole_command_or_its_last_segment(self):
        bare = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest", "exit_code": 0}]}
        self.assertEqual(self.check([("pytest | tail", 1), ("pytest && echo done", 1)], bare), [])

    def test_exit_masked_by_or_true_is_reported(self):
        bare = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest", "exit_code": 0}]}
        for command in ("pytest || true", "cd x && pytest -q || :"):
            with self.subTest(command):
                problems = self.check([(command, 0)], bare)
                self.assertEqual(len(problems), 1)
                self.assertTrue(problems[0].startswith("receipt-exit-masked"))
        self.assertEqual(self.check([("pytest || true", 0), ("pytest", 0)], bare), [])
        failing = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest", "exit_code": 1}]}
        self.assertTrue(self.check([("pytest || true", 0)], failing)[0].startswith("receipt-exit-mismatch"))

    def test_unrecoverable_exit_codes_only_get_the_not_run_check(self):
        claimed_pass = {"status": "DONE", "files_touched": [], "checks_ran": [{"cmd": "pytest", "exit_code": 0}]}
        self.assertEqual(self.check([("pytest", None)], claimed_pass), [])
        self.assertEqual(len(self.check([("ls", None)], claimed_pass)), 1)

    def test_repeated_identical_failure_is_a_loop_only_when_done_is_claimed(self):
        done = {"status": "DONE", "files_touched": [], "checks_ran": []}
        blocked = {"status": "BLOCKED", "files_touched": [], "checks_ran": []}
        runs = [("make  test", 1), ("make test", 1), ("make test", 2)]
        problems = self.check(runs, done)
        self.assertEqual(len(problems), 1)
        self.assertTrue(problems[0].startswith("loop-detected"))
        self.assertEqual(self.check(runs, blocked), [])
        self.assertEqual(self.check(runs[:2], done), [])
        self.assertEqual(self.check([*runs, ("make test", 0)], done), [])
        self.assertEqual(self.check([("make test", None)] * 3, done), [])

    def test_unparseable_receipt_is_left_to_the_receipt_gate(self):
        self.assertEqual(self.check([("ls", 0)], logic.parse_receipt("all done, trust me")), [])
        self.assertIsNone(logic.parse_receipt(RECEIPT + "\n" + RECEIPT))
        self.assertEqual(logic.parse_receipt(RECEIPT)["status"], "DONE")


class MutateGate(unittest.TestCase):
    def test_surviving_mutant_is_fed_back_and_the_loop_reenters(self):
        survivor = "survived-mutant: a.py:3: x > 0 => x >= 0 (comparison)"
        backend = FakeBackend([{"ok": True}], mutate_outcomes=[{"ok": False, "violations": [survivor]}, {"ok": True, "violations": []}])
        result = run_agent(guarded(backend), [AIMessage(RECEIPT), AIMessage(RECEIPT)])
        humans = [m.content for m in result["messages"] if isinstance(m, HumanMessage)]
        self.assertEqual(len(humans), 2)
        self.assertIn(survivor, humans[1])
        self.assertIn("[mutate]", humans[1])
        self.assertEqual(result["gate_rejections"], 1)
        self.assertEqual(result["messages"][-1].content, RECEIPT)
        mutate = backend.gate_calls("mutation_gate.py")
        self.assertEqual(len(mutate), 2)
        self.assertTrue(all(f"--base {BASE}" in c and backend.timeouts[c] == 1500 for c in mutate))
        self.assertEqual(backend.timeouts[backend.gate_calls("f2p_gate.py")[0]], 900)

    def test_mutate_is_skipped_until_the_cheaper_gates_pass(self):
        backend = FakeBackend([{"ok": False, "violations": ["undeclared dirty file: b.py"]}, {"ok": True}])
        run_agent(guarded(backend), [AIMessage(RECEIPT), AIMessage(RECEIPT)])
        last_receipt_check = max(i for i, c in enumerate(backend.commands) if "verify-receipt" in c)
        mutate_at = [i for i, c in enumerate(backend.commands) if "mutation_gate.py" in c]
        self.assertEqual(len(mutate_at), 1)
        self.assertGreater(mutate_at[0], last_receipt_check)

    def test_mutate_is_skipped_when_slop_or_f2p_fail(self):
        slop = FakeBackend([{"ok": True}], slop_exit=1)
        run_agent(guarded(slop, stall_limit=2), [AIMessage(RECEIPT), AIMessage(RECEIPT)])
        self.assertEqual(slop.gate_calls("mutation_gate.py"), [])
        f2p = FakeBackend([{"ok": True}], f2p_outcomes=[{"ok": False, "violations": ["head-not-pass: t.py"]}])
        run_agent(guarded(f2p, stall_limit=2), [AIMessage(RECEIPT), AIMessage(RECEIPT)])
        self.assertEqual(f2p.gate_calls("mutation_gate.py"), [])

    def test_boundary_survivors_alone_do_not_fail_a_passing_gate(self):
        boundary = {"ok": True, "violations": [], "survived_boundary": [{"file": "a.py", "line": 3}]}
        backend = FakeBackend([{"ok": True}], mutate_outcomes=[boundary])
        result = run_agent(guarded(backend), [AIMessage(RECEIPT)])
        self.assertEqual(result.get("gate_rejections", 0), 0)
        self.assertEqual(result["messages"][-1].content, RECEIPT)
        self.assertEqual(len(backend.gate_calls("mutation_gate.py")), 1)

    def test_mutate_that_cannot_run_fails_closed(self):
        for outcome in (("Traceback: boom", 2), ("not json at all", 0), (json.dumps({"violations": []}), 0)):
            with self.subTest(outcome=outcome):
                backend = FakeBackend([{"ok": True}], mutate_outcomes=[outcome])
                result = run_agent(guarded(backend, stall_limit=2), [AIMessage(RECEIPT), AIMessage(RECEIPT)])
                self.assertIn("NOT verified", result["messages"][-1].content)
                self.assertIn("[mutate]", result["messages"][-1].content)

    def test_no_mutate_without_a_baseline(self):
        backend = FakeBackend([{"ok": True}])

        async def no_base(command, timeout=None):
            if "'base_head'" in command:
                return SimpleNamespace(output="", exit_code=1)
            return await FakeBackend.aexecute(backend, command, timeout)

        backend.aexecute = no_base
        result = run_agent(guarded(backend), [AIMessage(RECEIPT)])
        self.assertEqual(result["messages"][-1].content, RECEIPT)
        self.assertEqual(backend.gate_calls("mutation_gate.py"), [])


class TraceGate(unittest.TestCase):
    def test_check_that_no_execute_call_ran_is_rejected_then_accepted_once_run(self):
        backend = FakeBackend([{"ok": True}])
        replies = [AIMessage(RECEIPT), shell_call("pytest", "late"), AIMessage(RECEIPT)]
        result = run_agent(guarded(backend), replies, ran=())
        humans = [m.content for m in result["messages"] if isinstance(m, HumanMessage)]
        self.assertEqual(len(humans), 2)
        self.assertIn("[trace] receipt-check-not-run", humans[1])
        self.assertEqual(result["gate_rejections"], 1)
        self.assertEqual(result["messages"][-1].content, RECEIPT)

    def test_trace_failure_still_reports_cheap_gates_but_not_mutate(self):
        backend = FakeBackend([{"ok": False, "violations": ["undeclared dirty file: b.py"]}])
        result = run_agent(guarded(backend, stall_limit=2), [AIMessage(RECEIPT), AIMessage(RECEIPT)], ran=(("ls", 0),))
        final = result["messages"][-1].content
        self.assertIn("[trace] receipt-check-not-run", final)
        self.assertIn("[worker-receipt] undeclared dirty file: b.py", final)
        self.assertEqual(backend.gate_calls("mutation_gate.py"), [])

    def test_mismatched_exit_code_is_rejected(self):
        backend = FakeBackend([{"ok": True}])
        result = run_agent(guarded(backend, stall_limit=2), [AIMessage(RECEIPT), AIMessage(RECEIPT)], ran=(("pytest", 1),))
        final = result["messages"][-1].content
        self.assertIn("NOT verified", final)
        self.assertIn("receipt-exit-mismatch", final)

    def test_three_identical_failures_with_a_done_claim_are_flagged(self):
        receipt = '```json\n{"status":"DONE","files_touched":["a.py"],"checks_ran":[]}\n```'
        backend = FakeBackend([{"ok": True}])
        result = run_agent(guarded(backend, stall_limit=2), [AIMessage(receipt), AIMessage(receipt)], ran=(("make test", 1),) * 3)
        final = result["messages"][-1].content
        self.assertIn("NOT verified", final)
        self.assertIn("loop-detected", final)

    def test_blocked_command_does_not_count_as_a_run(self):
        backend = FakeBackend([{"ok": True}])
        receipt = '```json\n{"status":"DONE","files_touched":["a.py"],"checks_ran":[{"cmd":"pytest || true","exit_code":0}]}\n```'
        replies = [shell_call("pytest || true", "bad"), AIMessage(receipt), AIMessage(receipt)]
        result = run_agent(guarded(backend, stall_limit=2), replies, ran=())
        final = result["messages"][-1].content
        self.assertIn("receipt-check-not-run", final)

    def test_clean_run_ends_normally_after_every_gate_ran_once(self):
        backend = FakeBackend([{"ok": True}])
        result = run_agent(guarded(backend), [AIMessage(RECEIPT)])
        self.assertEqual(result.get("gate_rejections", 0), 0)
        self.assertEqual(result["messages"][-1].content, RECEIPT)
        for marker in ("verify-receipt", "f2p_gate.py", "slop_gate.py", "mutation_gate.py"):
            self.assertEqual(len(backend.gate_calls(marker)), 1, marker)


    def test_overclaim_and_omitted_image_claims_are_rejected_and_guardrail_prompts_are_attached(self):
        overclaim_reply = (
            "Everything is 100% bug-free and [1 image omitted] confirms visual alignment.\n" + RECEIPT
        )
        backend = FakeBackend([{"ok": True}])
        result = run_agent(guarded(backend), [AIMessage(overclaim_reply), AIMessage(RECEIPT)])
        humans = [m.content for m in result["messages"] if isinstance(m, HumanMessage)]
        self.assertEqual(len(humans), 2)
        self.assertIn("epistemic-overclaim", humans[1])
        self.assertIn("AI001", humans[1])
        self.assertIn("AI003", humans[1])
        self.assertIn("MANDATORY GUARDRAIL DIRECTIVES", humans[1])

    def test_slop_findings_preserve_guardrail_id_and_fix_instructions(self):
        slop_json = json.dumps({
            "ok": False,
            "findings": [{
                "severity": "P1",
                "guardrail_id": "AI031",
                "rule": "suppression-comment",
                "file": "a.py",
                "message": "noqa added",
                "fix": "Delete the inline suppression comment and fix the defect.",
            }],
        })
        gr = logic.GateResult("slop", 1, slop_json)
        probs = gr.problems()
        self.assertEqual(len(probs), 1)
        self.assertIn("[AI031]", probs[0])
        self.assertIn("Delete the inline suppression comment", probs[0])
        self.assertFalse(logic.path_verdict("/workspace/.deepmodebot/guardrails/no-wip.md", "/workspace").allowed)

    def test_backticked_quotes_do_not_false_positive_and_custom_slop_guardrail_prompt_forwards(self):
        honest_reply = "Removed `100% bug-free` and `[1 image omitted]` literals in parser.\n" + RECEIPT
        self.assertEqual(logic.trace_violations(logic.exec_events([
            shell_call("pytest", "c0"),
            ToolMessage(content="ok\n[Command succeeded with exit code 0]", tool_call_id="c0", name="execute"),
        ]), logic.parse_receipt(honest_reply), honest_reply), [])
        slop_json = json.dumps({
            "ok": False,
            "findings": [{"severity": "P1", "guardrail_id": "CUSTOM-X", "rule": "x", "file": "a.py", "message": "m", "fix": "f"}],
            "guardrail_prompt": "[CUSTOM-X · custom-rule]\n- MUST DO: Use safe_parse() everywhere.",
        })
        dec = logic.decide([logic.GateResult("slop", 1, slop_json)], 0, ())
        self.assertIn("Use safe_parse() everywhere.", dec.message)

    def test_windows_backslashes_and_python_flags_match_worker_receipt_claims(self):
        reply = '```json\n{"status":"DONE","files_touched":["a.py"],"checks_ran":[{"cmd":"python -m unittest discover -s tests","exit_code":0}]}\n```'
        msgs = [
            shell_call(r"C:\Python313\python.exe -B -m unittest discover -s .\tests", "c0"),
            ToolMessage(content="ok\n[Command succeeded with exit code 0]", tool_call_id="c0", name="execute"),
        ]
        self.assertEqual(logic.trace_violations(logic.exec_events(msgs), logic.parse_receipt(reply), reply), [])

if __name__ == "__main__":
    unittest.main()
