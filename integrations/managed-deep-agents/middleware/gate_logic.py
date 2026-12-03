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
    ".deepmodebot/guardrails/*",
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
_OVERCLAIM_RE = re.compile(
    r"\b(?:100%\s+(?:bug[- ]free|accurate|reliable|safe|guaranteed|error[- ]free)"
    r"|zero\s+(?:bugs|defects|hallucinations)\s+guaranteed"
    r"|completely\s+bug[- ]free)\b",
    re.I,
)
_OMITTED_IMAGE_RE = re.compile(r"\[(?:\d+\s+)?images?\s+omitted\b", re.I)
_ANY_FENCE_RE = re.compile(r"^[ \t]*(`{3,}|~{3,}).*?^[ \t]*\1[ \t]*\r?$", re.M | re.S)
_INLINE_CODE_RE = re.compile(r"`[^`\n]+`")
_GATE_GUARDRAIL_PROMPTS: dict[str, str] = {
    "trace": (
        "[AI002/AI021/AI060 · trace-and-epistemic-guard]\n"
        "- MUST DO: Run every claimed check unmasked after your last edit, stop repeating identical failing commands, and replace universal 100% guarantees with measured counts.\n"
        "- NEVER DO: Mask exits with `|| true`, echo check names, or claim visual proof when images were omitted.\n"
        "- VERIFY: Confirm every `checks_ran` entry matches a real executed command and exit code."
    ),
    "worker-receipt": (
        "[AI029/AI049 · worker-receipt-and-slice-fence]\n"
        "- MUST DO: Declare every modified file inside owned globs and finish with a valid fenced JSON Worker Receipt.\n"
        "- NEVER DO: Touch out-of-slice files or fabricate receipt entries.\n"
        "- VERIFY: Run `worker_gate.py verify-receipt --strict`."
    ),
    "f2p": (
        "[AI018 · fail-to-pass-oracle]\n"
        "- MUST DO: Write a regression test that fails cleanly on BASE (reproducing the bug/missing feature) and passes on HEAD.\n"
        "- NEVER DO: Ship tests that already pass on unpatched BASE or weaken frozen tests.\n"
        "- VERIFY: Run `f2p_gate.py verify --root /workspace --base <base>`."
    ),
    "slop": (
        "[AI031-AI098 · code-and-noncode-guardrails]\n"
        "- MUST DO: Fix every reported code, config, doc, prompt, UI, or security finding at its root cause following its `Fix:` directive.\n"
        "- NEVER DO: Add `# noqa`/`@ts-ignore`, swallow exceptions, leave TODO/placeholders, or edit guardrail configs.\n"
        "- VERIFY: Run `slop_gate.py --root /workspace` and confirm P0=0, P1=0."
    ),
    "mutate": (
        "[AI019 · surviving-mutant-hollow-test]\n"
        "- MUST DO: Add boundary and branch-discriminating assertions that fail when each surviving mutant line is altered.\n"
        "- NEVER DO: Lower `--min-score` or pad lines without behavioral assertions.\n"
        "- VERIFY: Re-run `mutation_gate.py` on the changed lines."
    ),
}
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


_PY_EXE_RE = re.compile(r"^python(?:\d+(?:\.\d+)?)?$", re.I)
_PY_BENIGN_FLAGS = frozenset({"-B", "-u", "-s", "-S", "-E", "-I", "-O", "-OO"})


def _protect_win_backslashes(text: str) -> str:
    return re.sub(r'\\(?![\\"\' \x09\r\n])', "/", text)


def _canon_tokens(tokens: tuple[str, ...]) -> tuple[str, ...]:
    if not tokens:
        return ()
    head_raw = tokens[0].replace("\\", "/").rsplit("/", 1)[-1]
    head_low = head_raw[:-4].lower() if head_raw.lower().endswith(".exe") else head_raw.lower()
    rest = list(tokens[1:])
    if head_low == "py":
        if rest and re.fullmatch(r"-3(?:\.\d+)?", rest[0]):
            rest = rest[1:]
        head = "python"
    elif _PY_EXE_RE.fullmatch(head_low):
        head = "python"
    else:
        head = head_low if head_raw.lower().endswith(".exe") else head_raw
    if head == "python":
        while rest and rest[0] in _PY_BENIGN_FLAGS:
            rest = rest[1:]
    norm_rest: list[str] = []
    for tok in rest:
        clean = tok.replace("\\", "/")
        while clean.startswith("./") and len(clean) > 2:
            clean = clean[2:]
        norm_rest.append(clean)
    return (head, *norm_rest)


def _segment_tokens(text: str) -> tuple[str, ...]:
    try:
        tokens = shlex.split(_protect_win_backslashes(text))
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
    head = segment[0].replace("\\", "/").rsplit("/", 1)[-1].lower().removesuffix(".exe")
    if head in _NOOP_PROGRAMS:
        return False
    canon_seg = _canon_tokens(segment)
    canon_want = _canon_tokens(want)
    return bool(canon_want) and canon_seg[: len(canon_want)] == canon_want

def _match_command(claim: str, command: str) -> _Match | None:
    wanted, _ = _parse_command(claim)
    ran, masked = _parse_command(command)
    if not wanted or not ran:
        return None
    if not all(any(_runs(segment, want) for segment in ran) for want in wanted):
        return None
    return _Match(_runs(ran[-1], wanted[-1]), masked)


def trace_violations(events: tuple[ExecEvent, ...], receipt: dict[str, Any] | None, final_text: str = "") -> list[str]:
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
        prose = _INLINE_CODE_RE.sub(" ", _ANY_FENCE_RE.sub(" ", RECEIPT_FENCE.sub("", final_text or "")))
        if _OVERCLAIM_RE.search(prose):
            violations.append("epistemic-overclaim: final summary claims an unbacked 100%/bug-free guarantee (AI001)")
        if _OMITTED_IMAGE_RE.search(prose):
            violations.append("epistemic-overclaim: final summary cites omitted image output as proof (AI003)")
    return violations


def trace_result(messages: Any, final_text: str) -> GateResult:
    violations = trace_violations(exec_events(messages), parse_receipt(final_text), final_text)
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
                blocking = []
                for f in data["findings"]:
                    if isinstance(f, dict) and f.get("severity") in {"P0", "P1"}:
                        loc = f.get("path") or f.get("file") or ""
                        gid = f"[{f['guardrail_id']}] " if f.get("guardrail_id") else ""
                        fix = f" -> Fix: {f['fix']}" if f.get("fix") else ""
                        blocking.append(f"{f.get('severity')} {gid}{f.get('rule', '?')}: {loc} {f.get('message', '')}{fix}".strip())
                if blocking:
                    return blocking
            if data.get("reason"):
                return [str(data["reason"])]
        return [f"{self.name} exited {self.exit_code}"]


    def guardrail_prompt(self) -> str:
        try:
            data = json.loads(self.output)
        except ValueError:
            return ""
        return str(data.get("guardrail_prompt") or "").strip() if isinstance(data, dict) else ""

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
    directives: list[str] = []
    for r in failed:
        rich = r.guardrail_prompt()
        if rich:
            directives.append(rich)
        elif r.name in _GATE_GUARDRAIL_PROMPTS:
            directives.append(_GATE_GUARDRAIL_PROMPTS[r.name])
    directive_block = (
        "\n\nMANDATORY GUARDRAIL DIRECTIVES (you MUST follow every step below):\n" + "\n\n".join(dict.fromkeys(directives))
        if directives else ""
    )
    return Decision(
        "retry",
        "DEEPMODE GATE REJECTED your completion. You are not done. Fix the root cause "
        "(never weaken a test, gate, or threshold), re-run the checks, then end with a corrected "
        "Worker Receipt. Failures:\n" + "\n".join(lines) + directive_block,
        current,
    )
