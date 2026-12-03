#!/usr/bin/env python3
"""Normalize omp, Claude Code, and Antigravity transcripts into shell-call events and audit them.

    python trace_audit.py PATH [--format auto|omp|claude|antigravity]

Events are {tool, command, exit_code, output_hash, index}; tool output is never kept, only a hash.
"""

from __future__ import annotations

import argparse
import functools
import hashlib
import json
import re
import shlex
import sys
from pathlib import Path
from typing import NamedTuple

sys.dont_write_bytecode = True

FORMATS = ("omp", "claude", "antigravity")
LOOP_THRESHOLD = 3
MESSAGE_LIMIT = 200
SHELL_TOOLS = {"omp": {"bash"}, "claude": {"Bash", "PowerShell"}, "antigravity": {"run_command"}}

ASSIGNMENT = re.compile(r"[A-Za-z_][A-Za-z0-9_]*=")
PREFIX_PROGRAMS = frozenset({"time", "sudo", "env"})
NOOP_PROGRAMS = frozenset({"echo", "printf", "true", ":", "cat", "type"})
MASKS = (("true",), (":",))
PY_EXE_RE = re.compile(r"^python(?:\d+(?:\.\d+)?)?$", re.I)
PY_BENIGN_FLAGS = frozenset({"-B", "-u", "-s", "-S", "-E", "-I", "-O", "-OO"})
ANSI = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]")
VOLATILE = re.compile(
    r"\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?"
    r"|\b\d+(?:\.\d+)?\s?(?:ms|sec|secs|seconds|s)\b|\b0x[0-9a-fA-F]+\b"
)
RECEIPT_FENCE = re.compile(r"^[ \t]*```json[ \t]*\r?\n(.*?)^[ \t]*```[ \t]*\r?$", re.M | re.S)
OMP_EXIT = re.compile(r"exited with code (-?\d+)")
CLAUDE_EXIT = re.compile(r"\AExit code (-?\d+)")
ANTIGRAVITY_EXIT = re.compile(r"^Command exited with code (-?\d+)\.?[ \t]*$", re.M)
ANTIGRAVITY_OUTPUT = re.compile(r"^Command output:[ \t]*\r?\n", re.M)


class TraceError(ValueError):
    pass


class Match(NamedTuple):
    terminal: bool
    masked: bool


def normalize_command(command: str) -> str:
    return " ".join(command.split())


def clip(value: str) -> str:
    return value if len(value) <= MESSAGE_LIMIT else value[: MESSAGE_LIMIT - 3] + "..."


def output_hash(text: str) -> str:
    stable = " ".join(VOLATILE.sub("#", ANSI.sub("", text)).split())
    return hashlib.sha256(stable.encode("utf-8")).hexdigest()[:16]


def split_segments(command: str) -> list[tuple[str, str]]:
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
    elif PY_EXE_RE.fullmatch(head_low):
        head = "python"
    else:
        head = head_low if head_raw.lower().endswith(".exe") else head_raw
    if head == "python":
        while rest and rest[0] in PY_BENIGN_FLAGS:
            rest = rest[1:]
    norm_rest: list[str] = []
    for tok in rest:
        clean = tok.replace("\\", "/")
        while clean.startswith("./") and len(clean) > 2:
            clean = clean[2:]
        norm_rest.append(clean)
    return (head, *norm_rest)


def segment_tokens(text: str) -> tuple[str, ...]:
    try:
        tokens = shlex.split(_protect_win_backslashes(text))
    except ValueError:
        return ()
    while tokens:
        if tokens[0] in PREFIX_PROGRAMS or ASSIGNMENT.match(tokens[0]):
            tokens = tokens[1:]
        elif tokens[0] == "cd" and len(tokens) >= 2:
            tokens = tokens[2:]
        else:
            break
    return tuple(tokens)


@functools.lru_cache(maxsize=512)
def parse_command(command: str) -> tuple[tuple[tuple[str, ...], ...], bool]:
    parsed = [(segment_tokens(text), sep) for text, sep in split_segments(command)]
    masked = bool(parsed) and parsed[-1][1] == "||" and parsed[-1][0] in MASKS
    if masked:
        parsed.pop()
    return tuple(tokens for tokens, _ in parsed if tokens), masked


def _runs(segment: tuple[str, ...], want: tuple[str, ...]) -> bool:
    head = segment[0].replace("\\", "/").rsplit("/", 1)[-1].lower().removesuffix(".exe")
    if head in NOOP_PROGRAMS:
        return False
    canon_seg = _canon_tokens(segment)
    canon_want = _canon_tokens(want)
    return bool(canon_want) and canon_seg[: len(canon_want)] == canon_want

def match_command(claim: str, command: str) -> Match | None:
    wanted, _ = parse_command(claim)
    ran, masked = parse_command(command)
    if not wanted or not ran:
        return None
    if not all(any(_runs(segment, want) for segment in ran) for want in wanted):
        return None
    return Match(_runs(ran[-1], wanted[-1]), masked)


def command_matches(claim: str, command: str) -> bool:
    return match_command(claim, command) is not None


def read_rows(path: Path) -> list[dict]:
    try:
        raw = Path(path).read_bytes()
    except OSError as exc:
        raise TraceError(f"cannot read transcript: {exc.strerror or type(exc).__name__}") from None
    try:
        text = raw.decode("utf-8-sig")
    except UnicodeDecodeError:
        raise TraceError("transcript is not valid UTF-8") from None
    rows = []
    for number, line in enumerate(text.split("\n"), 1):
        if not line.strip():
            continue
        try:
            row = json.loads(line)
        except ValueError:
            raise TraceError(f"transcript line {number} is not valid JSON") from None
        if not isinstance(row, dict):
            raise TraceError(f"transcript line {number} is not a JSON object")
        rows.append(row)
    if not rows:
        raise TraceError("transcript is empty")
    return rows


def detect_format(rows: list[dict]) -> str:
    score = dict.fromkeys(FORMATS, 0)
    for row in rows:
        kind = row.get("type")
        has_message = isinstance(row.get("message"), dict)
        if kind == "session" or (kind == "message" and has_message):
            score["omp"] += 1
        elif kind in ("assistant", "user") and has_message:
            score["claude"] += 1
        if "step_index" in row or isinstance(row.get("tool_calls"), list):
            score["antigravity"] += 1
    ranked = sorted(score.items(), key=lambda item: -item[1])
    if ranked[0][1] == 0:
        raise TraceError("unrecognized transcript format")
    if ranked[0][1] == ranked[1][1]:
        raise TraceError("ambiguous transcript format; pass --transcript-format")
    return ranked[0][0]


def _blocks(content) -> list[dict]:
    if isinstance(content, str):
        return [{"type": "text", "text": content}]
    return [b for b in content if isinstance(b, dict)] if isinstance(content, list) else []


def _text(content) -> str:
    return "\n".join(b["text"] for b in _blocks(content) if isinstance(b.get("text"), str))


def _event(tool: str, command: str, index: int) -> dict:
    return {"tool": tool, "command": command, "exit_code": None, "output_hash": None, "index": index}


def _omp_block(block: dict, index: int, events: list, texts: list, pending: dict) -> None:
    if block.get("type") == "text" and isinstance(block.get("text"), str):
        texts.append(block["text"])
        return
    if block.get("type") != "toolCall" or block.get("name") not in SHELL_TOOLS["omp"]:
        return
    args = block.get("arguments")
    command = args.get("command") if isinstance(args, dict) else None
    if isinstance(command, str):
        event = _event(block["name"], command, index)
        events.append(event)
        pending[block.get("id")] = event


def _omp_result(event: dict, message: dict) -> None:
    text = _text(message.get("content"))
    details = message.get("details") if isinstance(message.get("details"), dict) else {}
    event["output_hash"] = output_hash(text)
    if type(details.get("exitCode")) is int:
        event["exit_code"] = details["exitCode"]
    elif message.get("isError") is True:
        found = OMP_EXIT.search(text)
        event["exit_code"] = int(found.group(1)) if found else None
    elif message.get("isError") is False and not details.get("async"):
        event["exit_code"] = 0


def _omp(rows: list[dict]) -> tuple[list[dict], list[str]]:
    events, texts, pending = [], [], {}
    for index, row in enumerate(rows):
        message = row.get("message")
        if row.get("type") != "message" or not isinstance(message, dict):
            continue
        if message.get("role") == "assistant":
            for block in _blocks(message.get("content")):
                _omp_block(block, index, events, texts, pending)
        elif message.get("role") == "toolResult" and message.get("toolCallId") in pending:
            _omp_result(pending.pop(message["toolCallId"]), message)
    return events, texts


def _claude_block(block: dict, index: int, events: list, texts: list, pending: dict) -> None:
    if block.get("type") == "text" and isinstance(block.get("text"), str):
        texts.append(block["text"])
        return
    if block.get("type") != "tool_use" or block.get("name") not in SHELL_TOOLS["claude"]:
        return
    args = block.get("input")
    command = args.get("command") if isinstance(args, dict) else None
    if isinstance(command, str):
        event = _event(block["name"], command, index)
        events.append(event)
        pending[block.get("id")] = (event, bool(args.get("run_in_background")))


def _claude_result(event: dict, background: bool, block: dict, outcome) -> None:
    text = _text(block.get("content"))
    event["output_hash"] = output_hash(text)
    if background or (isinstance(outcome, dict) and outcome.get("interrupted") is True):
        return
    if block.get("is_error") is True:
        found = CLAUDE_EXIT.search(text)
        event["exit_code"] = int(found.group(1)) if found else None
    elif block.get("is_error") is False:
        event["exit_code"] = 0


def _claude(rows: list[dict]) -> tuple[list[dict], list[str]]:
    events, texts, pending = [], [], {}
    for index, row in enumerate(rows):
        message = row.get("message")
        if row.get("type") not in ("assistant", "user") or not isinstance(message, dict):
            continue
        for block in _blocks(message.get("content")):
            if row["type"] == "assistant":
                _claude_block(block, index, events, texts, pending)
            elif block.get("type") == "tool_result" and block.get("tool_use_id") in pending:
                event, background = pending.pop(block["tool_use_id"])
                _claude_result(event, background, block, row.get("toolUseResult"))
    return events, texts


def _is_planner(row: dict) -> bool:
    return isinstance(row.get("tool_calls"), list) or (row.get("source") == "MODEL" and row.get("type") == "PLANNER_RESPONSE")


def _antigravity(rows: list[dict]) -> tuple[list[dict], list[str]]:
    events, texts = [], []
    index = 0
    while index < len(rows):
        row = rows[index]
        calls = row.get("tool_calls")
        if _is_planner(row) and isinstance(row.get("content"), str):
            texts.append(row["content"])
        index += 1
        if not isinstance(calls, list):
            continue
        batch = []
        for call in calls:
            if not isinstance(call, dict):
                continue
            args = call.get("args")
            command = args.get("CommandLine") if isinstance(args, dict) else None
            if call.get("name") in SHELL_TOOLS["antigravity"] and isinstance(command, str):
                event = _event(call["name"], command, index - 1)
                events.append(event)
                batch.append(event)
        results = []
        while index < len(rows) and not _is_planner(rows[index]):
            content = rows[index].get("content")
            found = ANTIGRAVITY_EXIT.search(content) if isinstance(content, str) else None
            if found:
                body = ANTIGRAVITY_OUTPUT.search(content, found.end())
                results.append((int(found.group(1)), output_hash(content[(body or found).end():])))
            index += 1
        if batch and len(results) == len(batch):
            for event, (code, digest) in zip(batch, results):
                event["exit_code"], event["output_hash"] = code, digest
    return events, texts


PARSERS = {"omp": _omp, "claude": _claude, "antigravity": _antigravity}


def parse_transcript(path: Path, fmt: str = "auto") -> dict:
    if fmt != "auto" and fmt not in FORMATS:
        raise TraceError(f"unknown transcript format: {fmt}")
    rows = read_rows(path)
    resolved = detect_format(rows) if fmt == "auto" else fmt
    events, texts = PARSERS[resolved](rows)
    return {"format": resolved, "events": events, "assistant_texts": texts}


def find_loops(events: list[dict], threshold: int = LOOP_THRESHOLD) -> list[dict]:
    streaks: dict[tuple[str, str | None], dict] = {}
    loops: list[dict] = []
    for event in events:
        code = event["exit_code"]
        if code is None:
            continue
        command = normalize_command(event["command"])
        if code == 0:
            for key in [k for k in streaks if (m := match_command(k[0], event["command"])) and not m.masked]:
                streaks.pop(key)["resolved"] = True
            continue
        key = (command, event["output_hash"])
        streak = streaks.get(key)
        if streak is None:
            streak = streaks[key] = {"command": command, "exit_code": code, "output_hash": event["output_hash"],
                                     "failures": 0, "first_index": event["index"], "resolved": False}
        streak["failures"] += 1
        streak["last_index"] = event["index"]
        if streak["failures"] == threshold:
            loops.append(streak)
    return loops


def loop_message(loop: dict) -> str:
    return f"loop-detected: {clip(loop['command'])} failed {loop['failures']} times identically"


def check_claims(events: list[dict], checks: list[dict]) -> list[str]:
    issues = []
    for check in checks:
        claim = normalize_command(check["cmd"])
        claimed = check["exit_code"]
        hits = [(e, m) for e in events if (m := match_command(check["cmd"], e["command"]))]
        if not hits:
            issues.append(f"receipt-check-not-run: {clip(claim)}")
            continue
        terminal = [(e, m) for e, m in hits if m.terminal]
        unmasked = [e["exit_code"] for e, m in terminal if not m.masked]
        codes = unmasked if claimed == 0 else [e["exit_code"] for e, _ in terminal]
        if codes and all(code is not None and code != claimed for code in codes):
            issues.append(f"receipt-exit-mismatch: {clip(claim)} claimed {claimed} saw {codes[-1]}")
        elif claimed == 0 and not unmasked and any(m.masked for _, m in terminal):
            issues.append(f"receipt-exit-masked: {clip(claim)} claimed 0 but every matching run ends in || true or || :")
    return issues


def receipt_checks(texts: list[str]) -> list[dict]:
    latest: list[dict] = []
    for text in texts:
        for fenced in RECEIPT_FENCE.findall(text):
            try:
                item = json.loads(fenced)
            except ValueError:
                continue
            checks = item.get("checks_ran") if isinstance(item, dict) else None
            if isinstance(checks, list):
                latest = [c for c in checks if isinstance(c, dict) and isinstance(c.get("cmd"), str)
                          and c["cmd"].strip() and type(c.get("exit_code")) is int]
    return latest


def trace_findings(path: Path, fmt: str = "auto") -> dict:
    trace = parse_transcript(path, fmt)
    loops = find_loops(trace["events"])
    claims = receipt_checks(trace["assistant_texts"])
    return {
        "format": trace["format"],
        "events": len(trace["events"]),
        "loops": len(loops),
        "unresolved_loops": sum(1 for loop in loops if not loop["resolved"]),
        "unmatched_claims": len(check_claims(trace["events"], claims)),
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("path", type=Path)
    parser.add_argument("--format", default="auto", choices=("auto", *FORMATS))
    opts = parser.parse_args(argv)
    try:
        result = {"ok": True, **trace_findings(opts.path, opts.format)}
    except TraceError as exc:
        result = {"ok": False, "reason": str(exc)}
    print(json.dumps(result))
    return 0 if result["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
