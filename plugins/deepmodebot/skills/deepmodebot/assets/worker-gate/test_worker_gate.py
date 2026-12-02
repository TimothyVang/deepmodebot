import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest


TOOL = Path(__file__).with_name("worker_gate.py").resolve()


def omp_run(n, command, exit_code, output):
    call = {"type": "message", "message": {"role": "assistant", "content": [
        {"type": "toolCall", "id": f"call_{n}", "name": "bash", "arguments": {"command": command}}]}}
    done = {"type": "message", "message": {
        "role": "toolResult", "toolCallId": f"call_{n}", "toolName": "bash", "isError": bool(exit_code),
        "content": [{"type": "text", "text": output}], "details": {"exitCode": exit_code} if exit_code else {}}}
    return [call, done]


def claude_run(n, command, exit_code, output):
    call = {"type": "assistant", "message": {"role": "assistant", "content": [
        {"type": "tool_use", "id": f"toolu_{n}", "name": "Bash", "input": {"command": command}}]}}
    text = f"Exit code {exit_code}\n{output}" if exit_code else output
    done = {"type": "user", "message": {"role": "user", "content": [
        {"type": "tool_result", "tool_use_id": f"toolu_{n}", "content": text, "is_error": bool(exit_code)}]}}
    return [call, done]


def remove_readonly(func, path, _error):
    os.chmod(path, stat.S_IWRITE | stat.S_IREAD)
    func(path)


class WorkerGateTests(unittest.TestCase):
    def setUp(self):
        self.repo = Path(tempfile.mkdtemp(prefix="worker-gate-")).resolve()
        self.addCleanup(shutil.rmtree, self.repo, onerror=remove_readonly)
        self.git("init", "-q")
        self.put("src/api/old.py", "original\n")
        self.put(".gitignore", "*.log\n")
        self.git("add", ".")
        self.git("commit", "-qm", "base")

    def put(self, path, text):
        file = self.repo / path
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(text, encoding="utf-8")
        return file

    def git(self, *args):
        return subprocess.run(["git", "-c", "user.name=Tester", "-c", "user.email=test@example.com",
                               "-c", "commit.gpgsign=false", *args], cwd=self.repo,
                              check=True, capture_output=True, text=True).stdout.strip()

    def assert_cli(self, action, *args, raw=None, expected=0):
        run = subprocess.run([sys.executable, "-B", str(TOOL), action, "--root", str(self.repo), "--json", *args],
                             cwd=self.repo, input=raw, capture_output=True, text=True, encoding="utf-8")
        self.assertEqual(run.returncode, expected, run.stdout + run.stderr)
        response = json.loads(run.stdout)
        self.assertIs(response["ok"], expected == 0)
        return response

    def init_slice(self, worker="slice-a", patterns="src/api/**", *args, expected=0):
        return self.assert_cli("init-slice", "--worker", worker, "--owned", patterns, *args, expected=expected)

    def assert_receipt(
        self, files=(), checks=({"cmd": "python -B -m unittest test_api", "exit_code": 0},), *,
        worker="slice-a", status="DONE", defer=False, strict=True, extra=(), expected=0,
    ):
        args = ["--worker", worker] if worker else []
        if strict:
            args.append("--strict")
        receipt = {"status": status, "files_touched": list(files), "checks_ran": list(checks),
                   "deferred_to_build_owner": defer}
        return self.assert_cli("verify-receipt", *args, *extra, "--receipt-stdin", raw=json.dumps(receipt),
                               expected=expected)

    def test_captures_head_and_refuses_replacement_without_force(self):
        info = self.init_slice("slice-a_2.0", "src/api/**, docs/", "--build-owner")
        saved = json.loads(Path(info["path"]).read_text(encoding="utf-8"))
        self.assertEqual(saved["base_head"], self.git("rev-parse", "HEAD"))
        self.assertEqual(saved["schema_version"], 1)
        self.assertEqual(saved["worker_id"], "slice-a_2.0")
        self.assertEqual(saved["owned_globs"], ["src/api/**", "docs"])
        self.assertTrue(saved["build_owner"])
        self.assertIn("T", saved["created_at"])
        self.assertIn("--force", self.init_slice("slice-a_2.0", "src/ui/**", expected=1)["reason"])
        self.init_slice("slice-a_2.0", "src/ui/**", "--force")
        self.assertEqual(json.loads(Path(info["path"]).read_text(encoding="utf-8"))["owned_globs"], ["src/ui/**"])

    def test_rejects_invalid_worker_id_and_non_relative_globs(self):
        self.init_slice("../escape", expected=1)
        self.init_slice(patterns="src/api/**,../other", expected=1)
        self.init_slice(patterns="", expected=1)
        self.assertFalse((self.repo / ".scratch" / "slices").exists())

    def test_matches_segment_globs_and_directory_prefixes_but_not_siblings(self):
        self.init_slice(patterns=r"src\api\**,tests/test_?.py,docs,lib/*.ts,src/**/contract.json")
        for path in ("src/api/route.py", "src/api/deep/route.py", "tests/test_a.py", "docs/nested/file",
                     "lib/main.ts", "src/contract.json", "src/a/b/contract.json", str(self.repo / ".scratch" / "output")):
            with self.subTest(path=path):
                self.assert_cli("check-write", "--worker", "slice-a", "--path", path)
        for path in ("src/apis/route.py", "tests/test_ab.py", "docsets/intro.md", "lib/x/main.ts", "src/ui/edit.py",
                     ".scratch-copy/tmp", "src/api/../../README.md", "../outside"):
            with self.subTest(path=path):
                out = self.assert_cli("check-write", "--worker", "slice-a", "--path", path, expected=2)
                self.assertIn("outside", out["reason"])

    def test_no_manifest_is_not_authority_for_a_cli_write_check(self):
        result = self.assert_cli("check-write", "--worker", "missing", "--path", "src/api/old.py", expected=2)
        self.assertIn("no slice manifest", result["reason"])

    def test_symlink_targets_cannot_escape_owned_globs(self):
        self.init_slice()
        target = self.put("src/private/new.py", "private")
        link = self.repo / "src" / "api" / "linked.py"
        try:
            link.symlink_to(target)
        except OSError:
            self.skipTest("symlinks need privileges on this machine")
        self.assert_cli("check-write", "--worker", "slice-a", "--path", str(link), expected=2)

    def test_reports_dirty_staged_and_untracked_files_without_ignored_scratch(self):
        self.init_slice()
        self.put("src/api/old.py", "unstaged\n")
        self.put("src/api/staged.py", "staged\n")
        self.git("add", "src/api/staged.py")
        self.put("src/api/local.py", "untracked\n")
        self.put("src/api/debug.log", "ignored\n")
        result = self.assert_receipt(["src/api/staged.py"], expected=1)
        self.assertEqual(result["violations"], ["undeclared dirty file: src/api/local.py",
                                                "undeclared dirty file: src/api/old.py"])
        self.assert_receipt(["src/api/staged.py", "src/api/local.py", "src/api/old.py"])

    def test_declared_foreign_edit_still_fails(self):
        self.init_slice()
        self.put("src/ui/panel.py", "untracked\n")
        result = self.assert_receipt(["src/ui/panel.py"], expected=1)
        self.assertEqual(result["violations"], ["out-of-slice file: src/ui/panel.py"])

    def test_committed_rename_is_checked_against_the_captured_baseline(self):
        self.init_slice()
        self.git("mv", "src/api/old.py", "src/api/new.py")
        self.git("commit", "-qm", "rename")
        self.assert_receipt(["src/api/new.py", "src/api/old.py"])
        self.assert_receipt([], worker=None)

    def test_baseline_can_be_unborn(self):
        self.repo = self.repo / "new-repo"
        self.repo.mkdir()
        self.git("init", "-q")
        self.assertIsNone(self.init_slice()["base_head"])
        self.put("src/api/first.py", "first\n")
        self.git("add", "src/api/first.py")
        self.git("commit", "-qm", "first")
        self.assert_receipt(["src/api/first.py"])

    def test_done_requires_success_and_does_not_ignore_failed_checks(self):
        self.init_slice()
        result = self.assert_receipt(checks=[{"cmd": "check api", "exit_code": 0},
                                     {"cmd": "check consumer", "exit_code": 7}], defer=True, expected=1)
        self.assertEqual(result["violations"], ["failed check (7): check consumer"])
        self.assert_receipt(checks=[], expected=1)
        self.assert_receipt(checks=[{"cmd": "check consumer", "exit_code": False}], expected=1)
        self.assert_receipt(checks=[{"cmd": "check consumer", "exit_code": 7}], status="BLOCKED")

    def test_only_a_registered_non_build_owner_can_defer_checks(self):
        self.init_slice()
        self.assert_receipt(checks=[], defer=True)
        self.init_slice("builder", "src/api/**", "--build-owner")
        self.assert_receipt(checks=[], defer=True, worker="builder", expected=1)
        self.assert_receipt(checks=[], defer=True, worker=None, expected=1)

    def test_strict_rejects_a_declared_path_with_no_git_change(self):
        self.init_slice()
        out = self.assert_receipt(["src/api/old.py"], expected=1)
        self.assertEqual(out["violations"], ["declared file has no Git change: src/api/old.py"])
        self.assert_receipt(["src/api/old.py"], strict=False)

    def test_raw_file_and_fenced_transcript_use_the_same_receipt_contract(self):
        receipt = {"status": "NEEDS_CONTRACT_CHANGE", "files_touched": [], "checks_ran": []}
        raw = self.put(".scratch/raw.json", json.dumps(receipt))
        transcript = self.put(".scratch/transcript.md", "Example:\n```json\n{\"info\": 3}\n```\n\nWorker Receipt\n"
                              + "```json\n" + json.dumps(receipt) + "\n```\n")
        self.assert_cli("verify-receipt", "--receipt-file", str(raw))
        self.assert_cli("verify-receipt", "--from-text", str(transcript), "--strict")
        self.assert_receipt(status="UNKNOWN", worker=None, expected=1)

    def trace(self, *runs, name="trace.jsonl"):
        rows = []
        for n, (command, exit_code, output) in enumerate(runs):
            rows += omp_run(n, command, exit_code, output)
        return self.put(f".scratch/{name}", "".join(json.dumps(r) + "\n" for r in rows))

    def transcript_receipt(self, trace, checks, *, status="DONE", fmt=None, expected=0):
        extra = ["--transcript", str(trace)] + (["--transcript-format", fmt] if fmt else [])
        return self.assert_receipt(checks=checks, status=status, worker=None, strict=False, extra=extra,
                                   expected=expected)

    def test_transcript_confirms_claimed_checks_and_exit_codes(self):
        trace = self.trace(("python -B -m unittest test_api", 0, "OK"))
        result = self.transcript_receipt(trace, [{"cmd": "python -B -m unittest test_api", "exit_code": 0}])
        self.assertEqual((result["violations"], result["warnings"]), ([], []))

    def test_transcript_flags_a_claimed_check_that_never_ran(self):
        trace = self.trace(("ruff check .", 0, "clean"))
        result = self.transcript_receipt(trace, [{"cmd": "ruff check .", "exit_code": 0},
                                                 {"cmd": "pytest", "exit_code": 0}], expected=1)
        self.assertEqual(result["violations"], ["receipt-check-not-run: pytest"])

    def test_transcript_flags_an_exit_code_the_run_did_not_have(self):
        trace = self.trace(("pytest", 1, "1 failed"))
        result = self.transcript_receipt(trace, [{"cmd": "pytest", "exit_code": 0}], expected=1)
        self.assertEqual(result["violations"], ["receipt-exit-mismatch: pytest claimed 0 saw 1"])

    def test_transcript_accepts_the_command_inside_a_chained_command(self):
        trace = self.trace(("cd repo && python -B -m pytest -q && echo done", 0, "ok"))
        ok = self.transcript_receipt(trace, [{"cmd": "python -B -m pytest -q", "exit_code": 0}])
        self.assertEqual(ok["violations"], [])
        partial = self.transcript_receipt(trace, [{"cmd": "python -B -m pyte", "exit_code": 0}], expected=1)
        self.assertEqual(partial["violations"], ["receipt-check-not-run: python -B -m pyte"])

    def test_transcript_rejects_a_claim_that_only_appears_as_text_in_a_command(self):
        for command in ("echo pytest", "true # pytest", 'python -c "print(\'pytest\')"', 'echo "a && pytest"'):
            with self.subTest(command):
                result = self.transcript_receipt(self.trace((command, 0, "pytest")),
                                                 [{"cmd": "pytest", "exit_code": 0}], expected=1)
                self.assertEqual(result["violations"], ["receipt-check-not-run: pytest"])

    def test_transcript_matches_the_claim_at_the_start_of_a_chained_segment(self):
        trace = self.trace(("cd sub && pytest -q tests/", 0, "ok"))
        result = self.transcript_receipt(trace, [{"cmd": "pytest -q", "exit_code": 0}])
        self.assertEqual(result["violations"], [])
        longer = self.transcript_receipt(self.trace(("pytest -q", 0, "ok")),
                                         [{"cmd": "pytest -q tests/", "exit_code": 0}], expected=1)
        self.assertEqual(longer["violations"], ["receipt-check-not-run: pytest -q tests/"])

    def test_transcript_flags_an_exit_masked_by_or_true(self):
        trace = self.trace(("pytest || true", 0, "1 failed"))
        result = self.transcript_receipt(trace, [{"cmd": "pytest", "exit_code": 0}], expected=1)
        self.assertEqual(len(result["violations"]), 1)
        self.assertTrue(result["violations"][0].startswith("receipt-exit-masked: pytest"))

    def test_unresolved_repeat_failure_blocks_done_but_only_warns_otherwise(self):
        trace = self.trace(*[("pytest -q", 1, "1 failed in 0.1s")] * 3)
        message = "loop-detected: pytest -q failed 3 times identically"
        done = self.transcript_receipt(trace, [{"cmd": "pytest -q", "exit_code": 1}], expected=1)
        self.assertIn(message, done["violations"])
        blocked = self.transcript_receipt(trace, [{"cmd": "pytest -q", "exit_code": 1}], status="BLOCKED")
        self.assertEqual((blocked["violations"], blocked["warnings"]), ([], [message]))

    def test_loop_followed_by_a_fix_and_a_success_is_only_a_warning(self):
        trace = self.trace(*[("pytest -q", 1, "1 failed")] * 3, ("sed -i s/a/b/ src/api/old.py", 0, ""),
                           ("pytest -q", 0, "1 passed"))
        result = self.transcript_receipt(trace, [{"cmd": "pytest -q", "exit_code": 0}])
        self.assertEqual(result["warnings"], ["loop-detected: pytest -q failed 3 times identically"])

    def test_transcript_that_cannot_be_parsed_fails_closed(self):
        good = [{"cmd": "pytest", "exit_code": 0}]
        for name, text in (("empty.jsonl", ""), ("corrupt.jsonl", '{"type": "message"\n'), ("odd.jsonl", '{"a": 1}\n')):
            with self.subTest(name):
                trace = self.put(f".scratch/{name}", text)
                result = self.transcript_receipt(trace, good, expected=1)
                self.assertNotIn("violations", result)
                self.assertTrue(result["reason"])
        missing = self.repo / ".scratch" / "missing.jsonl"
        self.assertIn("cannot read transcript", self.transcript_receipt(missing, good, expected=1)["reason"])

    def test_explicit_transcript_format_is_honored(self):
        rows = claude_run(1, "pytest", 0, "ok")
        trace = self.put(".scratch/claude.jsonl", "".join(json.dumps(r) + "\n" for r in rows))
        ok = self.transcript_receipt(trace, [{"cmd": "pytest", "exit_code": 0}], fmt="claude")
        self.assertEqual(ok["violations"], [])
        wrong = self.transcript_receipt(trace, [{"cmd": "pytest", "exit_code": 0}], fmt="omp", expected=1)
        self.assertEqual(wrong["violations"], ["receipt-check-not-run: pytest"])

    def test_tool_output_is_never_echoed(self):
        trace = self.trace(("pytest", 1, "api_key=SECRET-TOKEN-8841"), ("pytest", 1, "api_key=SECRET-TOKEN-8841"),
                           ("pytest", 1, "api_key=SECRET-TOKEN-8841"))
        result = self.transcript_receipt(trace, [{"cmd": "pytest", "exit_code": 0}], expected=1)
        self.assertNotIn("SECRET-TOKEN-8841", json.dumps(result))

    def test_without_a_transcript_the_result_has_no_warnings_key(self):
        self.assertNotIn("warnings", self.assert_receipt(worker=None, strict=False))


if __name__ == "__main__":
    unittest.main()
