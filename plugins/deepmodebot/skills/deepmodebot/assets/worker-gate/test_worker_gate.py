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
        worker="slice-a", status="DONE", defer=False, strict=True, expected=0,
    ):
        args = ["--worker", worker] if worker else []
        if strict:
            args.append("--strict")
        receipt = {"status": status, "files_touched": list(files), "checks_ran": list(checks),
                   "deferred_to_build_owner": defer}
        return self.assert_cli("verify-receipt", *args, "--receipt-stdin", raw=json.dumps(receipt), expected=expected)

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


if __name__ == "__main__":
    unittest.main()
