"""Pure decision logic for the Deepmode Managed Deep Agents guard.

No LangChain or MDA imports: every function takes plain values so it can be
unit-tested without a model, sandbox, or network.
"""

from __future__ import annotations

import fnmatch
import hashlib
import json
import posixpath
import re
from dataclasses import dataclass
from typing import Any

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


@dataclass(frozen=True)
class GateCommand:
    name: str
    command: str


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
        GateCommand("slop", slop + " --json"),
    ]
    if base:
        gates.append(
            GateCommand(
                "f2p",
                f"{py} {ASSETS}/f2p-gate/f2p_gate.py verify --root {root} --base {base} --json",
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
