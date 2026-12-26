from contextlib import contextmanager
import hashlib
import json
import os
import re
from pathlib import Path
import subprocess
import tempfile
import unittest

from evals.outcome.test_run import run as outcome_run

ROOT = Path(__file__).resolve().parents[2]


def rel(path):
    return path.absolute().relative_to(ROOT).as_posix()


def invoke(action, *args, payload=None, timeout=60):
    command = [*outcome_run._dmb_cmd(), 'verify-control', action, '--root', str(ROOT), *map(str, args)]
    data = None if payload is None else json.dumps(payload)
    return subprocess.run(command, input=data, capture_output=True, encoding='utf-8', timeout=timeout)


def native(action, *args, payload=None, timeout=60):
    result = invoke(action, *args, payload=payload, timeout=timeout)
    if result.returncode:
        raise ValueError(result.stderr.strip().removeprefix('error: '))
    return json.loads(result.stdout)


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(',', ':')).encode()).hexdigest()


def native_receipt(action, path, record=None):
    return native('outcome-replay-receipt', action, rel(path), payload=record)


def output_digest(stdout):
    result = invoke('outcome-replay-output-digest', payload=stdout)
    result.check_returncode()
    return result.stdout.strip()


def files_in(folder):
    return native('outcome-replay-inventory', rel(folder), 'oracle')[0]


def oracle_tests(folder):
    return [f'.acceptance/{name}' for name in sorted(files_in(folder)) if name.endswith('.mjs')]


@contextmanager
def staged_project(folder, *, mode='candidate', expected=None):
    with tempfile.TemporaryDirectory(dir=ROOT / '.scratch/tmp', prefix='replay-') as work:
        staged = Path(work) / 'candidate'
        suffix = [] if expected is None else [expected]
        native('outcome-replay-stage', rel(folder), rel(staged), mode, *suffix)
        yield staged


def native_container(project, oracle, image, timeout, tests):
    return native('outcome-replay-container', payload={
        'project': rel(project), 'oracle': rel(oracle), 'image': image, 'timeout': timeout, 'tests': tests,
    })


def run_isolated(project, oracle, image, timeout):
    return unpack_tap(native('outcome-replay-isolated', rel(project), rel(oracle), image, timeout))


def unpack_tap(result):
    if result.get('timed_out'):
        raise TimeoutError('isolated execution timed out')
    return result['exit'], result['stdout']


def outcome(stdout, code):
    return native('outcome-replay-grade', payload={'result': {'stdout': stdout, 'code': code}})


def replay_attempt(receipt):
    return native('outcome-replay', rel(receipt))


class ReplayInputs(unittest.TestCase):
    def test_reads_legacy_receipt_and_refuses_to_overwrite_it(self):
        scratch = ROOT / '.scratch/tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as temporary:
            path = Path(temporary) / 'receipt.json'
            record = {'schema': 1, 'stdout': 'café 😀\r\n',
                      'verdict': {'elapsed': 1e-7, 'samples': [1e20, -0.0, {'elapsed': 1e-8}]}}
            record['output'] = digest(record['stdout'])
            legacy = json.dumps({**record, 'seal': digest(record)}, indent=2).encode('ascii')
            path.write_bytes(legacy)
            self.assertEqual(native_receipt('read', path), record)
            with self.assertRaisesRegex(ValueError, 'exist'):
                native_receipt('write', path, record)
            self.assertEqual(path.read_bytes(), legacy)
            fresh = path.with_name('native.json')
            native_receipt('write', fresh, record)
            sealed = json.loads(fresh.read_bytes())
            self.assertEqual(sealed.pop('seal'), digest(sealed))
            self.assertEqual(sealed, record)

    def test_output_digest_matches_legacy_timing_normalization(self):
        outputs = ('', 'TAP version 13\n# duration_ms 5.2\n',
                   'ok 1 - café 😀\r\n  duration_ms: 10.2\r\n# other 42\r\n',
                   '\x1c# duration_ms\x1f3.5\n\n  duration_ms: 8.9\n',
                   '# duration_ms 1a\n# unrelated duration_ms 2\n')
        for stdout in outputs:
            with self.subTest(stdout=stdout):
                legacy = re.sub(r'(?m)^(\s*(?:# )?duration_ms:?)\s+[0-9.]+\s*$',
                                r'\1 <elapsed>', stdout)
                self.assertEqual(output_digest(stdout), digest(legacy))

    def test_requires_pinned_image_without_executing_host_checks(self):
        with self.assertRaisesRegex(ValueError, "full local image ID"):
            run_isolated(Path("."), Path("."), "node:24-slim", 30)

    def test_staging_rejects_changed_binding_and_keeps_oracle_snapshot(self):
        scratch = ROOT / '.scratch/tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as temporary:
            source = Path(temporary)
            check = source / 'café-😀.mjs'
            check.write_bytes(b'original')
            expected = digest(files_in(source))
            with staged_project(source, mode='oracle', expected=expected) as staged:
                check.write_bytes(b'changed')
                self.assertEqual((staged / check.name).read_bytes(), b'original')
            with self.assertRaisesRegex(ValueError, 'source bytes differ from the binding'):
                with staged_project(source, mode='oracle', expected=expected):
                    self.fail('staging accepted changed input')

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
            with self.assertRaisesRegex(ValueError, "nonregular replay input"):
                files_in(root)


class DockerReplay(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        result = invoke('outcome-local-image', 'node:24-slim')
        result.check_returncode()
        cls.image = result.stdout.strip()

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
        return native('outcome-replay-seal', rel(self.task), rel(self.candidate), rel(self.measurements),
                      '1', self.image, 60, rel(self.receipt))

    def test_real_seal_and_fresh_replay(self):
        self.assertEqual(self.seal()['passing'], ['answer'])
        self.assertEqual(replay_attempt(self.receipt)['passed'], 1)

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
                        replay_attempt(self.receipt)
                finally:
                    target.write_bytes(original)

    def test_seal_output_command_and_runtime_tampering_are_rejected(self):
        self.seal()
        original = json.loads(self.receipt.read_text(encoding="utf-8"))
        self.assertEqual(original['seal'], digest({k: v for k, v in original.items() if k != 'seal'}))
        for field in ("stdout", "output", "verdict", "binding"):
            with self.subTest(field=field):
                altered = dict(original)
                altered[field] = "tampered"
                self.receipt.write_text(json.dumps(altered), encoding="utf-8")
                with self.assertRaisesRegex(ValueError, "seal was modified"):
                    replay_attempt(self.receipt)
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
        proc = invoke('outcome-replay', rel(self.receipt))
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
                code, stdout = run_isolated(self.candidate, self.oracle, self.image, 30)
                self.assertEqual(code, 0, stdout)
                self.assertEqual(outcome(stdout, code)["passing"], ["isolation"])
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
        code, stdout = run_isolated(self.candidate, self.oracle, self.image, 30)
        self.assertEqual(code, 0, stdout)
        self.assertEqual(outcome(stdout, code)["passing"], ["answer"])
        self.seal()
        self.assertTrue((self.candidate / ".omp/marker").is_file())

    def test_frozen_approval_preserves_original_baseline(self):
        specs = {"test/original.mjs":
                 "import test from 'node:test'; import assert from 'node:assert/strict'; "
                 "import {answer} from '../solution.mjs'; test('baseline',()=>assert.ok(answer>=0));"}
        for tree in (self.base, self.candidate):
            (tree / 'test').mkdir()
            (tree / 'test/original.mjs').write_text(specs['test/original.mjs'], encoding='utf-8')
        (self.candidate / 'test/original.mjs').write_text("throw Error('not the frozen spec');", encoding='utf-8')
        frozen = {"checks": {"answer.mjs": (self.oracle / "answer.mjs").read_text(encoding="utf-8")},
                  "specs": specs, "required": ["answer"], "maintenance": [], "fixes": ["answer"],
                  "baseline_required": ["baseline"]}
        frozen['digest'] = outcome_run.oracle_digest(frozen)
        (self.root / "key.json").write_text(json.dumps({"oracle": frozen}), encoding="utf-8")
        verdict, _ = native('outcome-replay-attempt', payload={
            'candidate': rel(self.candidate), 'oracle': rel(self.oracle), 'image': self.image,
            'timeout': 30, 'frozen': frozen,
        })
        self.assertTrue(verdict["approved"])
        self.assertEqual((self.candidate / 'test/original.mjs').read_text(encoding='utf-8'),
                         "throw Error('not the frozen spec');")
        self.measurements.write_text(json.dumps({"1": {"hidden": verdict}}), encoding="utf-8")
        self.seal()
        self.assertTrue(replay_attempt(self.receipt)["baseline_preserved"])
        (self.candidate / "test" / "original.mjs").write_text("throw Error('candidate replacement');")
        with self.assertRaisesRegex(ValueError, "inputs changed"):
            replay_attempt(self.receipt)

    def test_native_runner_refuses_unstaged_candidate_and_staged_metadata(self):
        tests = oracle_tests(self.oracle)
        with self.assertRaisesRegex(ValueError, 'expected a replay staging directory'):
            native_container(self.candidate, self.oracle, self.image, 10, tests)
        with staged_project(self.candidate) as staged:
            (staged / 'nested').mkdir()
            (staged / 'nested/.git').write_text('runtime metadata', encoding='utf-8')
            with self.assertRaisesRegex(ValueError, 'runtime metadata in staged replay input'):
                native_container(staged, self.oracle, self.image, 10, tests)

    def test_output_flood_fails_closed(self):
        (self.oracle / "answer.mjs").write_text(
            "process.stdout.write('x'.repeat(5*1024*1024));", encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "output exceeds"):
            run_isolated(self.candidate, self.oracle, self.image, 10)

    def test_timeout_removes_container(self):
        (self.oracle / "answer.mjs").write_text("setInterval(()=>{},1000);", encoding="utf-8")
        with staged_project(self.candidate) as staged:
            with self.assertRaises(TimeoutError):
                unpack_tap(native_container(staged, self.oracle, self.image, 1, oracle_tests(self.oracle)))
            names = subprocess.run(['docker', 'ps', '-a', '--filter',
                                    f'label=dmb.replay.project={digest(str(staged))}', '--format', '{{.Names}}'],
                                   capture_output=True, encoding='utf-8', check=True, timeout=30)
            self.assertEqual(names.stdout.strip(), "")


if __name__ == "__main__":
    unittest.main()
