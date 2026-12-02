"""Server-side Deepmode guard for a Managed Deep Agent.

Runs outside the model's control, so a worker cannot talk its way past it:

* ``awrap_tool_call`` blocks reward-hack shell commands and writes to guardrail or frozen files.
* ``abefore_model`` records the Git baseline once the repo exists.
* ``aafter_model`` refuses to let the run end until the Deepmode gates pass inside the sandbox,
  feeding the failures back to the model until they do, an identical failure repeats, or the cap hits.
  The ``trace`` pseudo-gate cross-checks the final Worker Receipt against the run's ``execute`` calls,
  and the slow ``mutate`` gate runs once, only after every cheaper gate passed.
"""

from __future__ import annotations

import asyncio
import shlex
from collections.abc import Awaitable, Callable
from typing import Any

from langchain.agents.middleware import AgentMiddleware, AgentState, hook_config
from langchain.messages import AIMessage, HumanMessage, ToolMessage
from langchain.tools.tool_node import ToolCallRequest
from langgraph.config import get_config
from langgraph.types import Command
from typing_extensions import NotRequired

from middleware import gate_logic as logic


class DeepmodeState(AgentState):
    slice_ready: NotRequired[bool]
    gate_rejections: NotRequired[int]
    gate_fingerprints: NotRequired[list[str]]


def _top_level() -> bool:
    configurable = (get_config().get("configurable") or {})
    return "|" not in str(configurable.get("checkpoint_ns") or "")


def _run_context(runtime: Any) -> dict[str, Any]:
    context = getattr(runtime, "context", None)
    return context if isinstance(context, dict) else {}


class DeepmodeGuard(AgentMiddleware[DeepmodeState]):
    state_schema = DeepmodeState

    def __init__(
        self,
        *,
        root: str = logic.DEFAULT_ROOT,
        worker: str = logic.DEFAULT_WORKER,
        owned: tuple[str, ...] = ("**",),
        frozen: tuple[str, ...] = (),
        max_rejections: int = logic.DEFAULT_MAX_REJECTIONS,
        stall_limit: int = logic.DEFAULT_STALL_LIMIT,
        gate_timeout: int = 900,
    ) -> None:
        super().__init__()
        self.root = root
        self.worker = worker
        self.owned = owned
        self.frozen = frozen
        self.max_rejections = max_rejections
        self.stall_limit = stall_limit
        self.gate_timeout = gate_timeout

    def _config(self, runtime: Any) -> tuple[str, str, tuple[str, ...], tuple[str, ...]]:
        context = _run_context(runtime)
        return (
            str(context.get("repo_root") or self.root),
            str(context.get("worker_id") or self.worker),
            tuple(context.get("owned_globs") or self.owned),
            tuple(context.get("frozen_globs") or self.frozen),
        )

    async def awrap_tool_call(
        self,
        request: ToolCallRequest,
        handler: Callable[[ToolCallRequest], Awaitable[ToolMessage | Command]],
    ) -> ToolMessage | Command:
        name = request.tool_call["name"]
        args = request.tool_call.get("args") or {}
        verdict = logic.Verdict(True)
        if name in logic.SHELL_TOOLS:
            verdict = logic.command_verdict(str(args.get("command", "")))
        elif name in logic.MUTATING_TOOLS:
            root, _, _, frozen = self._config(request.runtime)
            verdict = logic.path_verdict(str(args.get("file_path", "")), root, frozen)
        if verdict.allowed:
            return await handler(request)
        return ToolMessage(
            content=f"{logic.BLOCKED_PREFIX}: " + "; ".join(verdict.reasons)
            + ". Fix the root cause instead of bypassing the check.",
            tool_call_id=request.tool_call["id"],
            name=name,
            status="error",
        )

    def _backend(self, runtime: Any) -> Any:
        return getattr(runtime, "backend", None)

    async def _execute(
        self, backend: Any, command: str, *, name: str | None = None, timeout: int | None = None
    ) -> logic.GateResult:
        name = name or command.split(maxsplit=1)[0]
        try:
            response = await backend.aexecute(command, timeout=timeout or self.gate_timeout)
        except Exception as exc:  # gate infrastructure failure must fail closed
            return logic.GateResult(name, 127, f"{type(exc).__name__}: {exc}")
        exit_code = response.exit_code if response.exit_code is not None else 1
        return logic.GateResult(name, exit_code, response.output or "")

    async def _ensure_slice(self, backend: Any, root: str, worker: str, owned: tuple[str, ...]) -> bool:
        base = f"git -C {shlex.quote(root)} rev-parse --verify HEAD"
        init = logic.init_slice_command(root, worker, owned)
        result = await self._execute(backend, f"{base} >/dev/null 2>&1 && ({init} || test -f {shlex.quote(root)}/.scratch/slices/{worker}.json)")
        return result.ok

    @hook_config(can_jump_to=[])
    async def abefore_model(self, state: DeepmodeState, runtime: Any) -> dict[str, Any] | None:
        backend = self._backend(runtime)
        if state.get("slice_ready") or backend is None or not _top_level():
            return None
        root, worker, owned, _ = self._config(runtime)
        if await self._ensure_slice(backend, root, worker, owned):
            return {"slice_ready": True}
        return None

    @hook_config(can_jump_to=["model", "end"])
    async def aafter_model(self, state: DeepmodeState, runtime: Any) -> dict[str, Any] | None:
        last = state["messages"][-1]
        if not logic.wants_to_end(last) or not _top_level():
            return None
        root, worker, owned, _ = self._config(runtime)
        backend = self._backend(runtime)
        results = await self._run_gates(backend, state, root, worker, owned, logic.message_text(last))
        rejections = state.get("gate_rejections", 0)
        seen = tuple(state.get("gate_fingerprints", ()))
        decision = logic.decide(results, rejections, seen, self.max_rejections, self.stall_limit)
        if decision.action == "allow":
            return None
        update: dict[str, Any] = {
            "gate_rejections": rejections + 1,
            "gate_fingerprints": [*seen, decision.fingerprint],
        }
        if decision.action == "retry":
            return {**update, "messages": [HumanMessage(decision.message)], "jump_to": "model"}
        return {**update, "messages": [AIMessage(decision.message)], "jump_to": "end"}

    async def _run_gates(
        self,
        backend: Any,
        state: DeepmodeState,
        root: str,
        worker: str,
        owned: tuple[str, ...],
        final_text: str,
    ) -> list[logic.GateResult]:
        trace = logic.trace_result(state["messages"], final_text)
        if backend is None:
            return [trace, logic.GateResult("sandbox", 1, "no sandbox is attached; the gates cannot run")]
        if not state.get("slice_ready") and not await self._ensure_slice(backend, root, worker, owned):
            return [
                trace,
                logic.GateResult(
                    "baseline",
                    1,
                    f"no Git repo with a baseline commit at {root}; clone or `git init` and commit a baseline, then continue",
                ),
            ]
        receipt_path = f"{root}/.scratch/receipt-{worker}.md"
        written = await backend.awrite(receipt_path, final_text)
        if getattr(written, "error", None):
            return [trace, logic.GateResult("receipt", 1, f"cannot stage receipt: {written.error}")]
        base_result = await self._execute(
            backend,
            "python3 -B -c \"import json;print(json.load(open('"
            + f"{root}/.scratch/slices/{worker}.json"
            + "'))['base_head'] or '')\"",
        )
        base = base_result.output.strip() if base_result.ok else None
        gates = logic.gate_commands(root, worker, receipt_path, base)
        results = [trace, *await self._run_batch(backend, [g for g in gates if not g.after_cheap_gates])]
        if all(r.ok for r in results):
            results.extend(await self._run_batch(backend, [g for g in gates if g.after_cheap_gates]))
        return results

    async def _run_batch(self, backend: Any, gates: list[logic.GateCommand]) -> list[logic.GateResult]:
        results = await asyncio.gather(*(
            self._execute(backend, gate.command, name=gate.name, timeout=gate.timeout) for gate in gates
        ))
        return [logic.enforce_json_ok(r) if g.require_json_ok else r for g, r in zip(gates, results)]
