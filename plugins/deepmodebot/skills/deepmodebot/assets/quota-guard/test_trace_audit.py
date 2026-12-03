import json
import shutil
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from trace_audit import (
    TraceError,
    check_claims,
    command_matches,
    find_loops,
    output_hash,
    parse_transcript,
    trace_findings,
)

SECRET = "SECRET-TOKEN-8841"


def omp_run(n, command, exit_code=0, output="ok", **result):
    call = {"type": "message", "id": f"a{n}", "message": {"role": "assistant", "content": [
        {"type": "toolCall", "id": f"call_{n}", "name": "bash", "arguments": {"command": command}}]}}
    details = {"exitCode": exit_code} if exit_code else {}
    done = {"type": "message", "id": f"r{n}", "message": {
        "role": "toolResult", "toolCallId": f"call_{n}", "toolName": "bash",
        "content": [{"type": "text", "text": output}], "details": details, "isError": bool(exit_code), **result}}
    return [call, done]


def claude_run(n, command, exit_code=0, output="ok", **tool_input):
    call = {"type": "assistant", "message": {"role": "assistant", "content": [
        {"type": "tool_use", "id": f"toolu_{n}", "name": "Bash", "input": {"command": command, **tool_input}}]}}
    text = f"Exit code {exit_code}\n{output}" if exit_code else output
    done = {"type": "user", "message": {"role": "user", "content": [
        {"type": "tool_result", "tool_use_id": f"toolu_{n}", "content": text, "is_error": bool(exit_code)}]}}
    return [call, done]


def antigravity_step(step, commands=(), content=None):
    row = {"step_index": step, "source": "MODEL", "type": "PLANNER_RESPONSE", "status": "DONE"}
    if commands:
        row["tool_calls"] = [{"name": "run_command", "args": {"CommandLine": c}} for c in commands]
    if content is not None:
        row["content"] = content
    return row


def antigravity_result(step, exit_code, output="ok"):
    return {"step_index": step, "source": "MODEL", "type": "GENERIC", "status": "DONE",
            "content": f"Ran in cwd\nCommand exited with code {exit_code}.\nCommand output:\n{output}"}


def event(command, exit_code, digest, index):
    return {"tool": "bash", "command": command, "exit_code": exit_code, "output_hash": digest, "index": index}


class TraceAuditTests(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="trace-audit-"))
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)

    def write(self, rows, name="trace.jsonl"):
        path = self.tmp / name
        path.write_text("\n".join(json.dumps(r) for r in rows) + "\n", encoding="utf-8")
        return path

    def test_omp_events_pair_results_and_skip_non_shell_and_async(self):
        read_call = {"type": "message", "message": {"role": "assistant", "content": [
            {"type": "toolCall", "id": "r1", "name": "read", "arguments": {"path": "x"}}]}}
        background = omp_run(3, "npm run dev")
        background[1]["message"]["details"] = {"async": True}
        rows = [{"type": "session", "id": "s"}, read_call, *omp_run(1, "pytest -q", 0, SECRET),
                *omp_run(2, "pytest -q", 1, f"1 failed {SECRET}"), *background]
        trace = parse_transcript(self.write(rows))
        self.assertEqual(trace["format"], "omp")
        self.assertEqual([(e["command"], e["exit_code"]) for e in trace["events"]],
                         [("pytest -q", 0), ("pytest -q", 1), ("npm run dev", None)])
        self.assertEqual([e["index"] for e in trace["events"]], [2, 4, 6])
        self.assertNotIn(SECRET, json.dumps(trace["events"]))
        self.assertTrue(all(len(e["output_hash"]) == 16 for e in trace["events"]))

    def test_omp_error_without_exit_code_field_reads_the_message_text(self):
        rows = omp_run(1, "make", 0, "boom\nexited with code 7", isError=True)
        self.assertEqual(parse_transcript(self.write(rows), "omp")["events"][0]["exit_code"], 7)

    def test_claude_events_read_exit_code_prefix_and_background_runs(self):
        rows = [*claude_run(1, "npm test", 0), *claude_run(2, "npm test", 2, f"fail {SECRET}"),
                *claude_run(3, "npm start", 0, run_in_background=True)]
        trace = parse_transcript(self.write(rows))
        self.assertEqual(trace["format"], "claude")
        self.assertEqual([e["exit_code"] for e in trace["events"]], [0, 2, None])
        self.assertNotIn(SECRET, json.dumps(trace["events"]))

    def test_antigravity_events_pair_batch_results_in_order_and_refuse_ambiguous_batches(self):
        rows = [antigravity_step(0, ["pytest -q"]), antigravity_result(1, 4, f"bad {SECRET}"),
                antigravity_step(2, ["cargo test", "cargo clippy"]),
                antigravity_result(3, 0), antigravity_result(4, 101),
                antigravity_step(5, ["a", "b"]), antigravity_result(6, 0)]
        trace = parse_transcript(self.write(rows))
        self.assertEqual(trace["format"], "antigravity")
        self.assertEqual([(e["command"], e["exit_code"]) for e in trace["events"]],
                         [("pytest -q", 4), ("cargo test", 0), ("cargo clippy", 101), ("a", None), ("b", None)])
        self.assertNotIn(SECRET, json.dumps(trace["events"]))

    def test_explicit_format_overrides_detection(self):
        path = self.write(omp_run(1, "pytest", 0))
        self.assertEqual(parse_transcript(path, "claude")["events"], [])

    def test_corrupt_empty_and_unrecognized_transcripts_fail_closed(self):
        (self.tmp / "empty.jsonl").write_text("\n \n", encoding="utf-8")
        (self.tmp / "corrupt.jsonl").write_text(json.dumps(omp_run(1, "x")[0]) + "\n{not json\n", encoding="utf-8")
        (self.tmp / "array.jsonl").write_text("[1, 2]\n", encoding="utf-8")
        (self.tmp / "binary.jsonl").write_bytes(b"\xff\xfe\x00bad")
        (self.tmp / "unknown.jsonl").write_text('{"hello": "world"}\n', encoding="utf-8")
        for name in ("empty", "corrupt", "array", "binary", "unknown"):
            with self.subTest(name), self.assertRaises(TraceError):
                parse_transcript(self.tmp / f"{name}.jsonl")
        with self.assertRaises(TraceError):
            parse_transcript(self.tmp / "missing.jsonl")
        with self.assertRaises(TraceError):
            parse_transcript(self.tmp / "unknown.jsonl", "codex")

    def test_ambiguous_mixed_format_is_refused(self):
        rows = [omp_run(1, "x")[0], claude_run(1, "x")[0]]
        with self.assertRaisesRegex(TraceError, "ambiguous"):
            parse_transcript(self.write(rows))

    def test_command_match_requires_the_claim_to_start_a_shell_segment(self):
        self.assertTrue(command_matches("pytest -q", "cd  repo &&\n pytest -q | tail"))
        self.assertTrue(command_matches("pytest -q", "cd sub && pytest -q tests/"))
        self.assertTrue(command_matches("pytest", "FOO=1 time sudo env BAR=2 pytest -x"))
        self.assertTrue(command_matches("pytest && ruff check .", "pytest -q; ruff check . src"))
        for hostile in ("pytest2", "mypytest", "echo pytest-cov", "pytest/x", "pytest_x"):
            self.assertFalse(command_matches("pytest", hostile), hostile)
        self.assertFalse(command_matches("pytest -q", "pytest -qq"))
        self.assertFalse(command_matches("pytest -q tests/", "pytest -q"))
        self.assertFalse(command_matches("", "anything"))

    def test_printers_comments_and_quoted_text_never_satisfy_a_claim(self):
        for hostile in ("echo pytest", "true # pytest", 'python -c "print(\'pytest\')"', "printf pytest",
                        "cat pytest", ": pytest", "echo ok && echo pytest", "ls # && pytest",
                        'echo "a && pytest"', "echo 'x; pytest'", "pytest_runner", "git log --grep pytest"):
            self.assertFalse(command_matches("pytest", hostile), hostile)
        self.assertFalse(command_matches("pytest && ruff check .", "pytest && echo ruff check ."))
        self.assertTrue(command_matches("pytest", 'echo "a && b" && pytest'))

    def test_masked_claim_exit_is_reported_separately(self):
        for command in ("pytest || true", "cd x && pytest -q || :"):
            events = [event(command, 0, "ok", 0)]
            self.assertEqual(len(check_claims(events, [{"cmd": "pytest", "exit_code": 0}])), 1, command)
            self.assertTrue(check_claims(events, [{"cmd": "pytest", "exit_code": 0}])[0]
                            .startswith("receipt-exit-masked"))
        masked = [event("pytest || true", 0, "ok", 0)]
        self.assertTrue(check_claims(masked, [{"cmd": "pytest", "exit_code": 1}])[0].startswith("receipt-exit-mismatch"))
        self.assertEqual(check_claims(masked + [event("pytest", 0, "ok", 1)], [{"cmd": "pytest", "exit_code": 0}]), [])

    def test_exit_only_compared_for_the_whole_command_or_its_last_segment(self):
        events = [event("pytest | tail", 1, "h", 0), event("pytest && echo done", 1, "h", 1)]
        self.assertEqual(check_claims(events, [{"cmd": "pytest", "exit_code": 0}]), [])

    def test_masked_success_does_not_resolve_a_failure_loop(self):
        events = [event("pytest", 1, "h", i) for i in range(3)] + [event("pytest || true", 0, "ok", 3)]
        self.assertFalse(find_loops(events)[0]["resolved"])

    def test_output_hash_ignores_timings_but_not_failure_counts(self):
        a = output_hash("\x1b[31m1 failed\x1b[0m in 0.35s at 2026-01-02T03:04:05Z")
        b = output_hash("1 failed  in 12.9s at 2026-02-03T04:05:06Z")
        self.assertEqual(a, b)
        self.assertNotEqual(a, output_hash("2 failed in 0.35s at 2026-01-02T03:04:05Z"))

    def test_loop_needs_three_identical_failures(self):
        two = [event("pytest", 1, "h", 0), event("pytest", 1, "h", 1)]
        self.assertEqual(find_loops(two), [])
        varying = [event("pytest", 1, f"h{i}", i) for i in range(5)]
        self.assertEqual(find_loops(varying), [])
        three = [event("pytest", 1, "h", i) for i in range(3)]
        (loop,) = find_loops(three)
        self.assertEqual((loop["command"], loop["failures"], loop["resolved"]), ("pytest", 3, False))

    def test_loop_counts_near_consecutive_failures_and_final_total(self):
        events = [event("pytest", 1, "h", 0), event("ls", 0, "x", 1), event("pytest", 1, "h", 2),
                  event("git status", 0, "y", 3), event("pytest", 1, "h", 4), event("pytest", 1, "h", 5)]
        (loop,) = find_loops(events)
        self.assertEqual((loop["failures"], loop["first_index"], loop["last_index"]), (4, 0, 5))

    def test_success_of_the_same_command_resolves_and_resets_the_streak(self):
        fixed = [event("pytest", 1, "h", i) for i in range(3)] + [event("cd x && pytest", 0, "ok", 3)]
        self.assertTrue(find_loops(fixed)[0]["resolved"])
        interleaved = [event("pytest", 1, "h", 0), event("pytest", 1, "h", 1), event("pytest", 0, "ok", 2),
                       event("pytest", 1, "h", 3), event("pytest", 1, "h", 4)]
        self.assertEqual(find_loops(interleaved), [])
        unrelated = [event("pytest", 1, "h", i) for i in range(3)] + [event("ruff check", 0, "ok", 3)]
        self.assertFalse(find_loops(unrelated)[0]["resolved"])

    def test_unknown_exit_codes_never_count_as_failures(self):
        self.assertEqual(find_loops([event("pytest", None, None, i) for i in range(5)]), [])

    def test_claims_flag_missing_commands_and_exit_mismatches(self):
        events = [event("cd r && pytest -q", 1, "h", 0), event("npm run build", None, None, 1)]
        checks = [{"cmd": "pytest  -q", "exit_code": 0}, {"cmd": "cargo test", "exit_code": 0},
                  {"cmd": "npm run build", "exit_code": 0}, {"cmd": "cd r && pytest -q", "exit_code": 1}]
        self.assertEqual(check_claims(events, checks), [
            "receipt-exit-mismatch: pytest -q claimed 0 saw 1", "receipt-check-not-run: cargo test"])

    def test_claim_is_satisfied_by_any_matching_run(self):
        events = [event("pytest", 1, "h", 0), event("pytest", 0, "ok", 1)]
        self.assertEqual(check_claims(events, [{"cmd": "pytest", "exit_code": 0}]), [])

    def test_trace_findings_counts_loops_and_unmatched_receipt_claims(self):
        receipt = '```json\n{"status": "DONE", "files_touched": [], "checks_ran": [' \
                  '{"cmd": "pytest", "exit_code": 0}, {"cmd": "ruff check", "exit_code": 0}]}\n```'
        rows = [antigravity_step(0, ["pytest"]), antigravity_result(1, 1, "boom"),
                antigravity_step(2, ["pytest"]), antigravity_result(3, 1, "boom"),
                antigravity_step(4, ["pytest"]), antigravity_result(5, 1, "boom"),
                antigravity_step(6, content=receipt)]
        found = trace_findings(self.write(rows), "antigravity")
        self.assertEqual(found, {"format": "antigravity", "events": 3, "loops": 1,
                                 "unresolved_loops": 1, "unmatched_claims": 2})

    def test_trace_findings_without_a_receipt_has_no_claims(self):
        found = trace_findings(self.write([antigravity_step(0, ["pytest"]), antigravity_result(1, 0)]), "antigravity")
        self.assertEqual((found["events"], found["unmatched_claims"]), (1, 0))

    def test_windows_backslashes_and_python_flags_match_honest_worker_claims(self):
        events = [
            event(r"C:\Python313\python.exe -B -m unittest discover -s .\tests", 0, "ok", 0),
            event(r"py -3 -B plugins\gate.py --root C:\repo\sub", 0, "ok2", 1),
        ]
        claims = [
            {"cmd": "python -m unittest discover -s tests", "exit_code": 0},
            {"cmd": "python3 plugins/gate.py --root C:/repo/sub", "exit_code": 0},
        ]
        self.assertEqual(check_claims(events, claims), [])
        noop = [event(r"echo python -m unittest discover -s tests", 0, "ok", 0)]
        self.assertEqual(check_claims(noop, [claims[0]]), ["receipt-check-not-run: python -m unittest discover -s tests"])


if __name__ == "__main__":
    unittest.main()
