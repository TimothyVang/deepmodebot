import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import replay

ROOT = Path(__file__).resolve().parents[2]


class ReplayInputs(unittest.TestCase):
    def test_requires_pinned_image_without_executing_host_checks(self):
        with self.assertRaisesRegex(ValueError, "full local image ID"):
            replay.run_isolated(Path("."), Path("."), "node:24-slim", 30)

    def test_links_are_rejected(self):
        scratch = ROOT / ".scratch" / "tmp"
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as temporary:
            root = Path(temporary)
            (root / "real").mkdir()
            try:
                (root / "link").symlink_to(root / "real", target_is_directory=True)
            except OSError:
                if os.name != "nt":
                    raise
                subprocess.run(["cmd", "/c", "mklink", "/J", str(root / "link"), str(root / "real")],
                               capture_output=True, text=True, check=True, timeout=10)
            with self.assertRaisesRegex(ValueError, "nonregular input"):
                replay.files_in(root)


class DockerReplay(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.image = replay.local_image("node:24-slim")

    def setUp(self):
        scratch = ROOT / ".scratch" / "tmp"
        scratch.mkdir(parents=True, exist_ok=True)
        self.temporary = tempfile.TemporaryDirectory(prefix="replay-proof-", dir=scratch)
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.task = self.root / "task"
        self.base = self.task / "project"
        self.oracle = self.task / "hidden"
        self.candidate = self.root / "candidate"
        for directory in (self.base, self.oracle, self.candidate):
            directory.mkdir(parents=True)
        (self.task / "prompt.txt").write_text("Return 42.", encoding="utf-8")
        (self.base / "solution.mjs").write_text("export const answer = 0;", encoding="utf-8")
        (self.candidate / "solution.mjs").write_text("export const answer = 42;", encoding="utf-8")
        (self.oracle / "answer.mjs").write_text(
            "import test from 'node:test'; import assert from 'node:assert/strict';\n"
            "import {answer} from '../solution.mjs';\n"
            "test('answer', () => assert.equal(answer,42));\n", encoding="utf-8")
        self.measurements = self.root / "measurements.json"
        self.measurements.write_text(json.dumps({"1": {"hidden": {
            "passed": 1, "total": 1, "exit": 0, "failed": [], "passing": ["answer"]}}}), encoding="utf-8")
        self.receipt = self.root / "receipt.json"

    def seal(self):
        return replay.seal_attempt(self.task, self.candidate, self.measurements, "1", self.receipt, self.image)

    def test_real_seal_and_fresh_replay(self):
        sealed = subprocess.run([sys.executable, "-B", str(Path(replay.__file__)), "seal",
                                 "--task-dir", str(self.task), "--candidate-dir", str(self.candidate),
                                 "--measurements", str(self.measurements), "--candidate", "1",
                                 "--image", self.image, "--receipt", str(self.receipt)],
                                capture_output=True, text=True, timeout=60)
        self.assertEqual(sealed.returncode, 0, sealed.stderr)
        self.assertEqual(replay.replay_attempt(self.receipt)["passing"], ["answer"])
        proc = subprocess.run([sys.executable, "-B", str(Path(replay.__file__)), "replay",
                               "--receipt", str(self.receipt)], capture_output=True, text=True, timeout=60)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(json.loads(proc.stdout)["passed"], 1)

    def test_changed_inputs_are_rejected(self):
        self.seal()
        targets = [self.base / "solution.mjs", self.candidate / "solution.mjs",
                   self.oracle / "answer.mjs", self.task / "prompt.txt", self.measurements]
        for target in targets:
            with self.subTest(target=target.name):
                original = target.read_bytes()
                target.write_bytes(original + b"\n ")
                try:
                    with self.assertRaisesRegex(ValueError, "inputs changed"):
                        replay.replay_attempt(self.receipt)
                finally:
                    target.write_bytes(original)

    def test_seal_output_command_and_runtime_tampering_are_rejected(self):
        self.seal()
        original = json.loads(self.receipt.read_text(encoding="utf-8"))
        for field in ("stdout", "output", "verdict", "binding"):
            with self.subTest(field=field):
                altered = dict(original)
                altered[field] = "tampered"
                self.receipt.write_text(json.dumps(altered), encoding="utf-8")
                with self.assertRaisesRegex(ValueError, "seal was modified"):
                    replay.replay_attempt(self.receipt)
        self.receipt.write_text(json.dumps(original), encoding="utf-8")

    def test_saved_verdict_mismatch_fails_without_receipt(self):
        (self.candidate / "solution.mjs").write_text("export const answer = 7;", encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "saved verdict mismatch"):
            self.seal()
        self.assertFalse(self.receipt.exists())

    def test_output_change_fails_cli_even_when_verdict_matches(self):
        (self.oracle / "answer.mjs").write_text(
            "import test from 'node:test'; import {randomUUID} from 'node:crypto';\n"
            "console.log(randomUUID()); test('answer',()=>{});", encoding="utf-8")
        self.seal()
        proc = subprocess.run([sys.executable, "-B", str(Path(replay.__file__)), "replay",
                               "--receipt", str(self.receipt)], capture_output=True, text=True, timeout=60)
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("output mismatch", proc.stderr)

    def test_runtime_has_no_credentials_privileges_network_or_writable_checks(self):
        (self.oracle / "answer.mjs").write_text(
            "import test from 'node:test'; import assert from 'node:assert/strict';\n"
            "import fs from 'node:fs'; import os from 'node:os';\n"
            "test('isolation',()=>{assert.equal(process.getuid(),65534);\n"
            "assert.equal(process.env.REPLAY_SECRET,undefined);\n"
            "assert.equal(Object.keys(os.networkInterfaces()).join(','),'lo');\n"
            "assert.throws(()=>fs.writeFileSync('/base/solution.mjs','bad'));\n"
            "assert.throws(()=>fs.writeFileSync('/work/.acceptance/answer.mjs','bad'));\n"
            "assert.throws(()=>fs.writeFileSync('/root/leak','bad'));\n"
            "const status=fs.readFileSync('/proc/self/status','utf8');\n"
            "assert.match(status,/CapEff:\\s+0+/); assert.match(status,/NoNewPrivs:\\s+1/);\n"
            "assert.equal(fs.existsSync('/work/marker'),false);fs.writeFileSync('/work/marker','ok');});",
            encoding="utf-8")
        old = os.environ.get("REPLAY_SECRET")
        os.environ["REPLAY_SECRET"] = "disposable-fixture-secret"
        try:
            for _ in range(2):
                code, stdout = replay.run_isolated(self.candidate, self.oracle, self.image, 30)
                self.assertEqual(code, 0, stdout)
                self.assertEqual(replay.outcome(stdout, code)["passing"], ["isolation"])
        finally:
            if old is None:
                os.environ.pop("REPLAY_SECRET", None)
            else:
                os.environ["REPLAY_SECRET"] = old
        self.assertEqual((self.candidate / "solution.mjs").read_text(), "export const answer = 42;")

    def test_direct_and_sealed_runs_never_mount_candidate_metadata(self):
        for name in (".omp", ".scratch", ".worktrees", "node_modules", "nested/.git"):
            directory = self.candidate / name
            directory.mkdir(parents=True)
            (directory / "marker").write_text("private", encoding="utf-8")
        (self.candidate / ".git").write_text("gitdir: private", encoding="utf-8")
        (self.oracle / "answer.mjs").write_text(
            "import test from 'node:test'; import assert from 'node:assert/strict';"
            "import fs from 'node:fs'; import {answer} from '../solution.mjs';"
            "test('answer', () => { assert.equal(answer,42);"
            "for (const root of ['/base','/work'])"
            "for (const name of ['.git','.omp','.scratch','.worktrees','node_modules','nested/.git'])"
            "assert.equal(fs.existsSync(`${root}/${name}`),false,`${root}/${name}`); });",
            encoding="utf-8")
        code, stdout = replay.run_isolated(self.candidate, self.oracle, self.image, 30)
        self.assertEqual(code, 0, stdout)
        self.assertEqual(replay.outcome(stdout, code)["passing"], ["answer"])
        self.seal()
        self.assertTrue((self.candidate / ".omp/marker").is_file())

    def test_frozen_approval_preserves_original_baseline(self):
        specs = {"test/original.mjs":
                 "import test from 'node:test'; import assert from 'node:assert/strict'; "
                 "import {answer} from '../solution.mjs'; test('baseline',()=>assert.ok(answer>=0));"}
        replay.restore_specs(self.base, specs)
        replay.restore_specs(self.candidate, specs)
        module = replay.runner()
        frozen = {"checks": {"answer.mjs": (self.oracle / "answer.mjs").read_text(encoding="utf-8")},
                  "specs": specs, "required": ["answer"], "maintenance": [], "fixes": ["answer"],
                  "baseline_required": ["baseline"]}
        frozen["digest"] = module.oracle_digest(frozen)
        (self.root / "key.json").write_text(json.dumps({"oracle": frozen}), encoding="utf-8")
        verdict, _ = replay.execute_attempt(self.task, self.candidate, self.image, 30, frozen)
        self.assertTrue(verdict["approved"])
        self.measurements.write_text(json.dumps({"1": {"hidden": verdict}}), encoding="utf-8")
        self.seal()
        self.assertTrue(replay.replay_attempt(self.receipt)["baseline_preserved"])
        (self.candidate / "test" / "original.mjs").write_text("throw Error('candidate replacement');")
        with self.assertRaisesRegex(ValueError, "inputs changed"):
            replay.replay_attempt(self.receipt)

    def test_output_flood_fails_closed(self):
        (self.oracle / "answer.mjs").write_text(
            "process.stdout.write('x'.repeat(5*1024*1024));", encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "output exceeds"):
            replay.run_isolated(self.candidate, self.oracle, self.image, 10)

    def test_timeout_removes_container(self):
        (self.oracle / "answer.mjs").write_text("setInterval(()=>{},1000);", encoding="utf-8")
        with self.assertRaises(TimeoutError):
            replay.run_isolated(self.candidate, self.oracle, self.image, 1)
        names = replay.docker(["ps", "-a", "--filter",
                               f"label=dmb.replay.project={replay.digest(str(self.candidate))}",
                               "--format", "{{.Names}}"])
        self.assertEqual(names.stdout.strip(), "")


if __name__ == "__main__":
    unittest.main()
