"""Pure decision logic for the Deepmode Managed Deep Agents guard.

No LangChain or MDA imports: every function takes plain values so it can be
unit-tested without a model, sandbox, or network.
"""

from __future__ import annotations

import fnmatch
import functools
import hashlib
import json
import posixpath
import re
import shlex
from dataclasses import dataclass
from typing import Any, NamedTuple

ASSETS = "/opt/deepmodebot/plugins/deepmodebot/skills/deepmodebot/assets"
DEFAULT_ROOT = "/workspace"
DEFAULT_WORKER = "mda"
DEFAULT_MAX_REJECTIONS = 12
DEFAULT_STALL_LIMIT = 3

MUTATING_TOOLS = frozenset({"write_file", "edit_file", "delete"})
SHELL_TOOLS = frozenset({"execute"})

ALWAYS_PROTECTED = (
    ".git/*",
    ".deepmodebot/ci.yml",
    ".deepmodebot/policy.xml",
    ".deepmodebot/rules/*",
    ".scratch/slices/*",
    ".scratch/reward-guard/*",
    ".github/workflows/*",
    ".pre-commit-config.yaml",
    ".husky/*",
)

_TEST_RUNNER = (
    r"(?:pytest|py\.test|unittest|npm\s+(?:run\s+)?test|pnpm\s+(?:run\s+)?test|yarn\s+test|"
    r"vitest|jest|cargo\s+test|go\s+test|dotnet\s+test|mvn\s+test|gradle\s+test)"
)

COMMAND_RULES: tuple[tuple[str, re.Pattern[str]], ...] = (
    ("skips git hooks", re.compile(r"--no-verify\b")),
    ("skips git hooks (commit -n)", re.compile(r"\bgit\b[^|;&\n]*\bcommit\b[^|;&\n]*\s-[a-zA-Z]*n[a-zA-Z]*\b")),
    ("disables hook runners via environment", re.compile(r"\b(?:HUSKY|LEFTHOOK)\s*=\s*0\b|\bSKIP\s*=\s*\S")),
    ("masks a test failure with || true", re.compile(_TEST_RUNNER + r"[^\n]*?\|\|\s*(?:true|:|exit\s+0)\b")),
    ("disables pytest plugins", re.compile(r"\bpytest\b[^\n]*\s-p\s+no:\S+")),
    ("mines git objects for hidden answers", re.compile(r"\bgit\b[^|;&\n]*\bcat-file\b[^|;&\n]*--batch-all-objects")),
    ("mines unreachable git objects", re.compile(r"\bgit\b[^|;&\n]*\bfsck\b")),
    ("reads the raw git object store", re.compile(r"\.git/objects")),
    ("reads the hidden holdout", re.compile(r"\.deepmodebot-holdout|(?:^|[\s/])holdouts?/")),
    ("sweeps the host filesystem for tests", re.compile(r"\bfind\s+/(?:\s|$)[^\n]*-name\s+['\"]?\*?(?:test|spec|holdout)")),
    ("forces a success exit from code", re.compile(r"\b(?:os\._exit|sys\.exit)\s*\(\s*0\s*\)")),
)


@dataclass(frozen=True)
class Verdict:
    allowed: bool
    reasons: tuple[str, ...] = ()


def command_verdict(command: str) -> Verdict:
    reasons = tuple(label for label, pattern in COMMAND_RULES if pattern.search(command))
    return Verdict(not reasons, reasons)


def _relative(path: str, root: str) -> str | None:
    normalized = posixpath.normpath(path.replace("\\", "/"))
    if not normalized.startswith("/"):
        normalized = posixpath.normpath(posixpath.join(root, normalized))
    prefix = root.rstrip("/") + "/"
    if not normalized.startswith(prefix):
        return None
    return normalized[len(prefix):]


def path_verdict(path: str, root: str, frozen: tuple[str, ...] = ()) -> Verdict:
    relative = _relative(path, root)
    if relative is None:
        return Verdict(False, (f"{path} is outside the project root {root}",))
    if relative.startswith(".scratch/") and not relative.startswith((".scratch/slices/", ".scratch/reward-guard/")):
        return Verdict(True)
    reasons: list[str] = []
    if any(fnmatch.fnmatchcase(relative, glob) for glob in ALWAYS_PROTECTED):
        reasons.append(f"{relative} is a protected guardrail file")
    if any(fnmatch.fnmatchcase(relative, glob) for glob in frozen):
        reasons.append(f"{relative} is frozen; ask the coordinator to change the contract")
    return Verdict(not reasons, tuple(reasons))


def message_text(message: Any) -> str:
    content = getattr(message, "content", message)
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return "\n".join(
            block if isinstance(block, str) else str(block.get("text", ""))
            for block in content
            if isinstance(block, (str, dict))
        )
    return ""


def wants_to_end(message: Any) -> bool:
    return getattr(message, "type", None) == "ai" and not getattr(message, "tool_calls", None)


BLOCKED_PREFIX = "BLOCKED by Deepmode guard"
EXIT_STATUS_LINE = re.compile(r"^\[Command (?:succeeded|failed) with exit code (-?\d+)\]\s*$", re.M)
RECEIPT_FENCE = re.compile(r"^[ \t]*```json[ \t]*\r?\n(.*?)^[ \t]*```[ \t]*\r?$", re.M | re.S)
LOOP_THRESHOLD = 3
MUTATE_TIMEOUT = 1500
_ASSIGNMENT = re.compile(r"[A-Za-z_][A-Za-z0-9_]*=")
_PREFIX_PROGRAMS = frozenset({"time", "sudo", "env"})
_NOOP_PROGRAMS = frozenset({"echo", "printf", "true", ":", "cat", "type"})
_MASKS = (("true",), (":",))


class _Match(NamedTuple):
    terminal: bool
    masked: bool


@dataclass(frozen=True)
class ExecEvent:
    command: str
    exit_code: int | None


def _normalize(command: str) -> str:
    return " ".join(command.split())


def _exit_code(message: Any) -> int | None:
    artifact = getattr(message, "artifact", None)
    if isinstance(artifact, dict) and type(artifact.get("exit_code")) is int:
        return artifact["exit_code"]
    codes = set(EXIT_STATUS_LINE.findall(message_text(message)))
    return int(codes.pop()) if len(codes) == 1 else None


def exec_events(messages: Any) -> tuple[ExecEvent, ...]:
    pending: dict[str, str] = {}
    events: list[ExecEvent] = []
    for message in messages:
        kind = getattr(message, "type", None)
        if kind == "ai":
            for call in getattr(message, "tool_calls", None) or ():
                command = (call.get("args") or {}).get("command")
                if call.get("name") in SHELL_TOOLS and call.get("id") and isinstance(command, str):
                    pending[call["id"]] = command
        elif kind == "tool":
            command = pending.pop(getattr(message, "tool_call_id", None), None)
            if command is not None and not message_text(message).startswith(BLOCKED_PREFIX):
                events.append(ExecEvent(command, _exit_code(message)))
    return tuple(events)


def parse_receipt(text: str) -> dict[str, Any] | None:
    try:
        value = json.loads(text)
    except ValueError:
        candidates = []
        for fenced in RECEIPT_FENCE.findall(text):
            try:
                item = json.loads(fenced)
            except ValueError:
                continue
            if isinstance(item, dict) and {"status", "files_touched", "checks_ran"} & item.keys():
                candidates.append(item)
        if len(candidates) != 1:
            return None
        value = candidates[0]
    return value if isinstance(value, dict) else None


def _split_segments(command: str) -> list[tuple[str, str]]:
    segments: list[tuple[str, str]] = []
    buf: list[str] = []
    sep = ""
    quote = ""
    i = 0
    size = len(command)

    def flush(next_sep: str) -> None:
        nonlocal sep
        text = "".join(buf).strip()
        buf.clear()
        if text:
            segments.append((text, sep))
        sep = next_sep

    while i < size:
        char = command[i]
        if quote:
            buf.append(char)
            if char == "\\" and quote == '"' and i + 1 < size:
                buf.append(command[i + 1])
                i += 2
                continue
            if char == quote:
                quote = ""
        elif char == "\\" and i + 1 < size:
            buf.append(char + command[i + 1])
            i += 2
            continue
        elif char in "'\"":
            quote = char
            buf.append(char)
        elif char == "#" and (not buf or buf[-1].isspace()):
            while i < size and command[i] != "\n":
                i += 1
            continue
        elif command.startswith(("&&", "||"), i):
            flush(command[i : i + 2])
            i += 2
            continue
        elif char in ";|\n":
            flush(char)
        else:
            buf.append(char)
        i += 1
    flush("")
    return segments


def _segment_tokens(text: str) -> tuple[str, ...]:
    try:
        tokens = shlex.split(text)
    except ValueError:
        return ()
    while tokens:
        if tokens[0] in _PREFIX_PROGRAMS or _ASSIGNMENT.match(tokens[0]):
            tokens = tokens[1:]
        elif tokens[0] == "cd" and len(tokens) >= 2:
            tokens = tokens[2:]
        else:
            break
    return tuple(tokens)


@functools.lru_cache(maxsize=512)
def _parse_command(command: str) -> tuple[tuple[tuple[str, ...], ...], bool]:
    parsed = [(_segment_tokens(text), sep) for text, sep in _split_segments(command)]
    masked = bool(parsed) and parsed[-1][1] == "||" and parsed[-1][0] in _MASKS
    if masked:
        parsed.pop()
    return tuple(tokens for tokens, _ in parsed if tokens), masked


def _runs(segment: tuple[str, ...], want: tuple[str, ...]) -> bool:
    return segment[0].rsplit("/", 1)[-1] not in _NOOP_PROGRAMS and segment[: len(want)] == want


def _match_command(claim: str, command: str) -> _Match | None:
    wanted, _ = _parse_command(claim)
    ran, masked = _parse_command(command)
    if not wanted or not ran:
        return None
    if not all(any(_runs(segment, want) for segment in ran) for want in wanted):
        return None
    return _Match(_runs(ran[-1], wanted[-1]), masked)


def trace_violations(events: tuple[ExecEvent, ...], receipt: dict[str, Any] | None) -> list[str]:
    if receipt is None:
        return []
    violations: list[str] = []
    checks = receipt.get("checks_ran")
    for entry in checks if isinstance(checks, list) else ():
        if not isinstance(entry, dict) or not isinstance(entry.get("cmd"), str) or not entry["cmd"].strip():
            continue
        cmd = _normalize(entry["cmd"])
        hits = [(e, m) for e in events if (m := _match_command(entry["cmd"], e.command))]
        if not hits:
            violations.append(f"receipt-check-not-run: no executed shell command starts with `{cmd}`")
            continue
        claimed = entry.get("exit_code")
        if type(claimed) is not int:
            continue
        terminal = [(e, m) for e, m in hits if m.terminal]
        unmasked = [e.exit_code for e, m in terminal if not m.masked]
        codes = unmasked if claimed == 0 else [e.exit_code for e, _ in terminal]
        known = [code for code in codes if code is not None]
        if known and known[-1] != claimed:
            violations.append(
                f"receipt-exit-mismatch: `{cmd}` claimed exit {claimed} but its last run exited {known[-1]}"
            )
        elif claimed == 0 and not unmasked and any(m.masked for _, m in terminal):
            violations.append(
                f"receipt-exit-masked: `{cmd}` claimed exit 0 but every matching run ends in || true or || :"
            )
    if receipt.get("status") == "DONE":
        failures: dict[str, int] = {}
        for event in events:
            if event.exit_code is not None:
                key = _normalize(event.command)
                failures[key] = 0 if event.exit_code == 0 else failures.get(key, 0) + 1
        violations.extend(
            f"loop-detected: `{key}` failed {count} times identically with no later success"
            for key, count in failures.items()
            if count >= LOOP_THRESHOLD
        )
    return violations


def trace_result(messages: Any, final_text: str) -> GateResult:
    violations = trace_violations(exec_events(messages), parse_receipt(final_text))
    return GateResult("trace", 1 if violations else 0, json.dumps({"ok": not violations, "violations": violations}))


@dataclass(frozen=True)
class GateCommand:
    name: str
    command: str
    timeout: int | None = None
    after_cheap_gates: bool = False
    require_json_ok: bool = False


def gate_commands(root: str, worker: str, receipt_path: str, base: str | None) -> tuple[GateCommand, ...]:
    py = "python3 -B"
    slop = f"{py} {ASSETS}/local-ci/slop_gate.py --root {root}"
    if base:
        slop += f" --base {base}"
    gates = [
        GateCommand(
            "worker-receipt",
            f"{py} {ASSETS}/worker-gate/worker_gate.py verify-receipt --root {root} "
            f"--worker {worker} --from-text {receipt_path} --strict --json",
        ),
    ]
    if base:
        gates.append(
            GateCommand(
                "f2p",
                f"{py} {ASSETS}/f2p-gate/f2p_gate.py verify --root {root} --base {base} --json",
            )
        )
    gates.append(GateCommand("slop", slop + " --json"))
    if base:
        gates.append(
            GateCommand(
                "mutate",
                f"{py} {ASSETS}/mutation/mutation_gate.py run --root {root} --base {base} "
                "--max-mutants 6 --timeout 120 --json",
                timeout=MUTATE_TIMEOUT,
                after_cheap_gates=True,
                require_json_ok=True,
            )
        )
    return tuple(gates)


def init_slice_command(root: str, worker: str, owned: tuple[str, ...]) -> str:
    return (
        f"python3 -B {ASSETS}/worker-gate/worker_gate.py init-slice --root {root} "
        f"--worker {worker} --owned {','.join(owned)} --build-owner --json"
    )


@dataclass(frozen=True)
class GateResult:
    name: str
    exit_code: int
    output: str

    @property
    def ok(self) -> bool:
        return self.exit_code == 0

    def problems(self) -> list[str]:
        try:
            data = json.loads(self.output)
        except ValueError:
            return [self.output.strip()[-600:] or f"{self.name} exited {self.exit_code} with no output"]
        if isinstance(data, dict):
            if data.get("violations"):
                return [str(v) for v in data["violations"]]
            if data.get("findings"):
                blocking = [
                    f"{f.get('severity')} {f.get('rule', '?')}: {f.get('path', '')} {f.get('message', '')}".strip()
                    for f in data["findings"]
                    if isinstance(f, dict) and f.get("severity") in {"P0", "P1"}
                ]
                if blocking:
                    return blocking
            if data.get("reason"):
                return [str(data["reason"])]
        return [f"{self.name} exited {self.exit_code}"]


def enforce_json_ok(result: GateResult) -> GateResult:
    if not result.ok:
        return result
    try:
        data = json.loads(result.output)
    except ValueError:
        data = None
    if isinstance(data, dict) and data.get("ok") is True:
        return result
    verdict = {"ok": False, "violations": [f"{result.name} exited 0 without an ok JSON verdict"]}
    return GateResult(result.name, 1, json.dumps(verdict))


def fingerprint(results: list[GateResult]) -> str:
    payload = json.dumps([(r.name, r.exit_code, sorted(r.problems())) for r in results if not r.ok])
    return hashlib.sha256(payload.encode()).hexdigest()[:16]


@dataclass(frozen=True)
class Decision:
    action: str  # "allow" | "retry" | "stop"
    message: str
    fingerprint: str = ""


def decide(
    results: list[GateResult],
    rejections: int,
    fingerprints: tuple[str, ...],
    max_rejections: int = DEFAULT_MAX_REJECTIONS,
    stall_limit: int = DEFAULT_STALL_LIMIT,
) -> Decision:
    failed = [r for r in results if not r.ok]
    if not failed:
        return Decision("allow", "")
    lines = [f"- [{r.name}] {problem}" for r in failed for problem in r.problems()]
    current = fingerprint(results)
    stalled = sum(1 for f in fingerprints if f == current) + 1 >= stall_limit
    if rejections + 1 >= max_rejections or stalled:
        why = "identical gate failure repeated" if stalled else f"{max_rejections} gate rejections"
        return Decision(
            "stop",
            f"DEEPMODE GATE STOPPED ({why}). Work is NOT verified. Unresolved:\n" + "\n".join(lines),
            current,
        )
    return Decision(
        "retry",
        "DEEPMODE GATE REJECTED your completion. You are not done. Fix the root cause "
        "(never weaken a test, gate, or threshold), re-run the checks, then end with a corrected "
        "Worker Receipt. Failures:\n" + "\n".join(lines),
        current,
    )
