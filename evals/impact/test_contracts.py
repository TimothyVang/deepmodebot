import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from evals.impact import contracts


class ContractTests(unittest.TestCase):
    def setUp(self):
        scratch = contracts.ROOT / '.scratch' / 'tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(prefix='contract-test-', dir=scratch)
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / 'repo'
        self.root.mkdir()
        self.env = os.environ.copy()
        self.env.update(TMP=str(scratch), TEMP=str(scratch), TMPDIR=str(scratch),
                        GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL=os.devnull)
        self.git('init', '-q')
        self.git('config', 'user.name', 'Contract Fixture')
        self.git('config', 'user.email', 'fixture@example.invalid')
        self.subject = self.root / 'subject.py'
        self.subject.write_text('import json, sys\nx = json.load(sys.stdin)\nprint(json.dumps(False))\n')
        self.git('add', 'subject.py')
        self.git('commit', '-qm', 'fixture base')
        self.base = self.git('rev-parse', 'HEAD').strip()
        self.spec = {'command': [sys.executable, '-B', 'subject.py'],
                     'examples': [{'input': 2, 'output': True}],
                     'assumptions': [{'input': 'bad', 'output': False}],
                     'properties': [{'kind': 'integer_range', 'min': 1, 'max': 3,
                                     'invalid': [None, '3', True]}]}

    def git(self, *args):
        return subprocess.run(['git', '-C', str(self.root), *args], check=True,
                              capture_output=True, text=True, env=self.env).stdout

    def subject_source(self, expression):
        self.subject.write_text('import json, sys\nx = json.load(sys.stdin)\n'
                                'print(json.dumps(' + expression + '))\n')

    def test_generated_probe_exercises_boundaries_and_invalid_observations(self):
        script = self.root / 'probe.py'
        script.write_text(contracts.generate(self.spec))
        self.subject_source('type(x) is int and 1 <= x <= 3')
        good = subprocess.run([sys.executable, '-B', str(script)], cwd=self.root, capture_output=True)
        self.assertEqual(good.returncode, 0, good.stderr)
        self.subject_source('type(x) is int and 1 < x <= 3')
        bad = subprocess.run([sys.executable, '-B', str(script)], cwd=self.root, capture_output=True)
        self.assertNotEqual(bad.returncode, 0)
        self.subject.write_text('print("not json")\n')
        invalid = subprocess.run([sys.executable, '-B', str(script)], cwd=self.root, capture_output=True)
        self.assertNotEqual(invalid.returncode, 0)
        self.assertIn(b'invalid JSON observation', invalid.stderr)

    def test_real_mutation_kills_and_rejects_survivors_and_zero_mutants(self):
        self.subject_source('type(x) is int and 1 <= x <= 3')
        result = contracts.run(self.root, self.base, self.spec, trust_programs=True, max_mutants=2)
        self.assertTrue(result['ok'], result)
        self.assertGreater(result['gate']['killed'], 0)
        self.subject_source('type(x) is int and 1 <= x <= 3 and (True or x == 42)')
        result = contracts.run(self.root, self.base, self.spec, trust_programs=True, max_mutants=30)
        self.assertFalse(result['ok'])
        self.assertTrue(result['gate']['survived'] or result['gate']['survived_boundary'], result)
        self.subject_source('False')
        result = contracts.run(self.root, self.base, self.spec, trust_programs=True, max_mutants=2)
        self.assertFalse(result['ok'])
        self.assertEqual(result['gate']['killed'], 0)
        self.assertFalse((self.root / contracts.PROBE).exists())

    def test_control_failure_and_opt_in_fail_closed(self):
        self.subject_source('x == 100')
        with self.assertRaisesRegex(ValueError, 'trust-programs'):
            contracts.run(self.root, self.base, self.spec)
        result = contracts.run(self.root, self.base, self.spec, trust_programs=True)
        self.assertFalse(result['ok'])
        self.assertTrue(any('baseline-red' in v for v in result['gate']['violations']))

    def test_cli_runs_generated_contract(self):
        self.subject_source('type(x) is int and 1 <= x <= 3')
        spec_path = Path(self.temp.name) / 'spec.json'
        spec_path.write_text(json.dumps(self.spec), encoding='utf-8')
        cmd = [sys.executable, '-B', str(contracts.ROOT / 'evals' / 'impact' / 'contracts.py'),
               '--root', str(self.root), '--base', self.base, '--spec', str(spec_path),
               '--trust-programs', '--max-mutants', '2']
        result = subprocess.run(cmd, capture_output=True, text=True, env=self.env)
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertTrue(json.loads(result.stdout)['ok'])
        unknown = subprocess.run(cmd + ['--unknown'], capture_output=True, text=True, env=self.env)
        self.assertEqual(unknown.returncode, 2)

    def test_generated_idempotence_and_schema_guards(self):
        spec = {'command': [sys.executable, '-B', 'subject.py'], 'examples': [],
                'assumptions': [], 'properties': [{'kind': 'idempotent', 'inputs': [0, 3]}]}
        script = self.root / 'probe.py'
        script.write_text(contracts.generate(spec))
        self.subject_source('min(x, 1)')
        self.assertEqual(subprocess.run([sys.executable, '-B', str(script)], cwd=self.root).returncode, 0)
        self.subject_source('x + 1')
        self.assertNotEqual(subprocess.run([sys.executable, '-B', str(script)], cwd=self.root,
                                           capture_output=True).returncode, 0)
        for bad in ({}, dict(spec, unknown=True), dict(spec, properties=[]),
                    dict(spec, properties=[{'kind': 'integer_range', 'min': 0, 'max': 1000, 'invalid': []}])):
            with self.assertRaises(ValueError):
                contracts.generate(bad)
        with self.assertRaises(ValueError):
            contracts.validate_result({'ok': True, 'mutants': []}, 0)


if __name__ == '__main__':
    unittest.main()
