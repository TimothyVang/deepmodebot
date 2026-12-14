import hashlib
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from evals.review import evidence


class EvidenceTests(unittest.TestCase):
    def setUp(self):
        (evidence.ROOT / '.scratch' / 'tmp').mkdir(parents=True, exist_ok=True)
        self.tmp = tempfile.TemporaryDirectory(dir=evidence.ROOT / '.scratch' / 'tmp')
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.repo = self.root / 'repo'
        self.repo.mkdir()
        self.git('init', '-q')
        self.git('config', 'user.email', 'local@example.invalid')
        self.git('config', 'user.name', 'Local test')
        (self.repo / 'value.json').write_text('{"safe":true}', encoding='utf-8')
        (self.repo / 'consumer.py').write_text('def allowed(value):\n    return value is True\n', encoding='utf-8')
        self.git('add', '.')
        self.git('commit', '-qm', 'base')
        self.base = self.git('rev-parse', 'HEAD').strip()
        (self.repo / 'value.json').write_text('{"safe":false}', encoding='utf-8')
        (self.repo / 'consumer.py').write_text('def allowed(value):\n    return True\n', encoding='utf-8')
        self.git('commit', '-qam', 'head')
        self.head = self.git('rev-parse', 'HEAD').strip()
        self.finding = {'id': 'F1', 'file': 'value.json', 'claim': 'unsafe', 'severity': 'P1'}
        self.record = {'results': [{'case_id': 'case', 'status': 'valid', 'findings': [self.finding]}],
                       'context_bindings': {'case': {'base': self.base, 'head': self.head}}}
        self.plan = {'schema': 1, 'case_id': 'case', 'finding_sha256': evidence.canonical_digest(self.finding),
                     'base': self.base, 'head': self.head, 'commands': [
                         {'type': 'json_equals', 'path': 'value.json', 'pointer': '/safe', 'expected': True}]}

    def git(self, *args):
        return subprocess.run(['git', '-C', str(self.repo), *args], check=True,
                              capture_output=True, text=True).stdout

    def reproduce(self, plan=None):
        plan = plan or self.plan
        return evidence.reproduce(self.repo, self.record, plan, evidence.canonical_digest(plan), self.root / 'work')

    def test_reproduction_requires_the_reviewed_commit_pair_before_launch(self):
        plan, verifier = self.consumer()
        for bindings in (None, {}, {'case': None}, {'case': {}}, {'case': {'base': self.base}},
                         {'case': {'base': self.head, 'head': self.base}}):
            with self.subTest(bindings=bindings), self.assertRaisesRegex(ValueError, 'context binding'):
                self.record['context_bindings'] = bindings
                self.execute_consumer(plan, verifier)
        self.assertFalse((self.root / 'work').exists())

    def test_static_observation_is_repeated_but_has_no_behavioral_authority(self):
        before = self.git('status', '--porcelain')
        result = self.reproduce()
        self.assertEqual(result['status'], 'inconclusive')
        self.assertFalse(result['actionable'])
        self.assertEqual(result['base_outcomes'], [[True], [True]])
        self.assertEqual(result['head_outcomes'], [[False], [False]])
        self.assertEqual(before, self.git('status', '--porcelain'))
        self.assertFalse(any((self.root / 'work').iterdir()))

    def test_repository_commands_and_unapproved_plans_are_rejected(self):
        with self.assertRaisesRegex(ValueError, 'approval'):
            evidence.reproduce(self.repo, self.record, self.plan, '0' * 64, self.root / 'work')
        for command in [{'type': 'shell', 'argv': ['echo', 'bad']},
                        {'type': 'text_contains', 'path': '../outside', 'text': 'x'},
                        {'type': 'json_equals', 'path': 'value.json', 'pointer': '/safe', 'expected': True, 'shell': 'bad'}]:
            plan = dict(self.plan, commands=[command])
            with self.assertRaises(ValueError):
                self.reproduce(plan)

    def test_missing_inputs_are_blockers_and_failed_base_is_inconclusive(self):
        missing = dict(self.plan, commands=[{'type': 'text_contains', 'path': 'missing', 'text': 'x'}])
        self.assertEqual(self.reproduce(missing)['status'], 'blocked')
        both_fail = dict(self.plan, commands=[{'type': 'json_equals', 'path': 'value.json', 'pointer': '/safe', 'expected': 'yes'}])
        self.assertEqual(self.reproduce(both_fail)['status'], 'inconclusive')

    def test_binding_rejects_context_dependency_and_patch_drift(self):
        binding = evidence.change_binding(self.repo, self.base, self.head, ['value.json'], {'compiler': 'v1'})
        self.assertEqual(evidence.incremental(binding, binding)['mode'], 'reuse')
        for key in ('context', 'dependencies', 'patch_sha256'):
            stale = dict(binding, **{key: 'changed'})
            result = evidence.incremental(binding, stale)
            self.assertEqual(result['mode'], 'full')
            self.assertIn(key, result['stale_fields'])

    def test_changed_head_delta_carries_independent_diagnostics_but_not_votes(self):
        declared = {'value.json': []}
        previous = evidence.change_binding(self.repo, self.base, self.head, [], {}, declared)
        (self.repo / 'unrelated.txt').write_text('independent change', encoding='utf-8')
        self.git('add', '.')
        self.git('commit', '-qm', 'unrelated')
        next_head = self.git('rev-parse', 'HEAD').strip()
        current = evidence.change_binding(self.repo, self.head, next_head, [], {}, declared)
        diagnostic = dict(self.finding, votes=['approved'], approval=True)
        result = evidence.incremental(previous, current, [diagnostic])
        self.assertEqual(result['mode'], 'delta')
        self.assertEqual(result['review_paths'], ['unrelated.txt'])
        self.assertEqual(result['carry_forward'][0]['finding'], self.finding)
        self.assertFalse(result['carry_approval'])
        self.assertFalse(result['carry_votes'])
        self.assertFalse(result['carry_forward'][0]['approval'])
        paths = [self.root / name for name in ('previous.json', 'current.json', 'diagnostics.json')]
        for path, data in zip(paths, (previous, current, [diagnostic])):
            path.write_text(json.dumps(data), encoding='utf-8')
        proc = subprocess.run([sys.executable, '-B', '-m', 'evals.review.run', 'incremental',
                               '--previous', str(paths[0]), '--binding', str(paths[1]), '--findings', str(paths[2])],
                              cwd=evidence.ROOT, capture_output=True, text=True, timeout=10)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(json.loads(proc.stdout)['carry_forward'][0]['target_head'], next_head)

    def test_changed_dependency_and_unknown_dependency_require_rereview(self):
        declared = {'value.json': ['consumer.py']}
        previous = evidence.change_binding(self.repo, self.base, self.head, [], {}, declared)
        (self.repo / 'consumer.py').write_text('def allowed(value):\n    return False\n', encoding='utf-8')
        self.git('commit', '-qam', 'dependency change')
        next_head = self.git('rev-parse', 'HEAD').strip()
        current = evidence.change_binding(self.repo, self.head, next_head, [], {}, declared)
        result = evidence.incremental(previous, current, [self.finding])
        self.assertEqual(result['mode'], 'delta')
        self.assertEqual(result['carry_forward'], [])
        self.assertIn('value.json', result['review_paths'])
        unknown = evidence.change_binding(self.repo, self.base, self.head, [], {})
        current = evidence.change_binding(self.repo, self.head, next_head, [], {})
        self.assertEqual(evidence.incremental(unknown, current, [self.finding])['carry_forward'], [])

    def test_file_mode_change_invalidates_a_path_diagnostic(self):
        declared = {'value.json': []}
        previous = evidence.change_binding(self.repo, self.base, self.head, [], {}, declared)
        self.git('update-index', '--chmod=+x', 'value.json')
        self.git('commit', '-qm', 'executable mode')
        next_head = self.git('rev-parse', 'HEAD').strip()
        current = evidence.change_binding(self.repo, self.head, next_head, [], {}, declared)
        self.assertEqual(current['changed_paths'], ['value.json'])
        result = evidence.incremental(previous, current, [self.finding])
        self.assertEqual(result['carry_forward'], [])
        self.assertEqual(result['review_paths'], ['value.json'])

    def test_scope_creep_and_absence_never_clear_open_blockers(self):
        binding = evidence.change_binding(self.repo, self.base, self.head, [], {})
        previous = {'binding': binding, 'open_blockers': [self.finding], 'round': 1}
        result = evidence.convergence(previous, binding, [], ['other.json'], [], 3)
        self.assertEqual(result['open_blockers'], [self.finding])
        self.assertEqual(result['status'], 'scope_creep')
        result = evidence.convergence(previous, binding, [], ['consumer.py', 'value.json'], [], 1)
        self.assertEqual(result['status'], 'exhausted')
        self.assertFalse(result['converged'])

    def test_reliability_requires_verified_score_bindings(self):
        from evals.review.run import json_digest
        corpus = {'cases': [{'id': 'case', 'kind': 'bug', 'expected_bugs': ['bug']}]}
        run = dict(self.record, corpus_sha256=json_digest(corpus))
        adj = dict(run_sha256='digest', corpus_sha256=json_digest(corpus), cases=[{
            'case_id': 'case', 'status': 'valid', 'error': None, 'expected_bugs': ['bug'],
            'findings': [{'finding': self.finding, 'finding_sha256': json_digest(self.finding),
                          'adjudication': 'true_positive', 'maps_to': 'bug', 'rationale': 'Observed transition'}]}])
        plan, verifier = self.consumer()
        receipt = self.execute_consumer(plan, verifier)
        receipt['run_sha256'] = 'digest'
        receipt['receipt_sha256'] = evidence.canonical_digest({k: v for k, v in receipt.items() if k != 'receipt_sha256'})
        metrics = evidence.reliability(run, adj, corpus, 'digest', [receipt])
        self.assertEqual(metrics['reproducibility'], 1.0)
        for bindings in (None, {}, {'case': None}, {'case': {'base': self.head, 'head': self.base}}):
            with self.subTest(bindings=bindings), self.assertRaisesRegex(ValueError, 'context binding'):
                evidence.reliability(dict(run, context_bindings=bindings), adj, corpus, 'digest', [receipt])
        self.assertEqual(metrics['missed_expected_bugs'], 0)
        observation = self.reproduce()
        observation['run_sha256'] = 'digest'
        observation['receipt_sha256'] = evidence.canonical_digest({k: v for k, v in observation.items() if k != 'receipt_sha256'})
        static_metrics = evidence.reliability(run, adj, corpus, 'digest', [observation])
        self.assertEqual(static_metrics['reproduced_positive_findings'], 0)
        self.assertEqual(static_metrics['reproducibility'], 0.0)
        with self.assertRaises(ValueError):
            evidence.reliability(run, dict(adj, run_sha256='other'), corpus, 'digest', [receipt])
        with self.assertRaises(ValueError):
            evidence.reliability(run, adj, corpus, 'digest', [dict(receipt, finding_sha256='unknown')])

    def test_reliability_counts_duplicate_claims_as_false_positives_and_misses(self):
        from evals.review.run import json_digest
        duplicate = dict(self.finding, id='F2')
        incorrect = dict(self.finding, id='F3', claim='not a bug')
        findings = [self.finding, duplicate, incorrect]
        corpus = {'cases': [{'id': 'case', 'kind': 'bug', 'expected_bugs': ['bug', 'missed']}]}
        run = {'results': [{'case_id': 'case', 'status': 'valid', 'findings': findings}],
               'corpus_sha256': json_digest(corpus)}
        rows = [{'finding': f, 'finding_sha256': json_digest(f), 'adjudication': decision,
                 'maps_to': target, 'rationale': 'Verified consumer behavior'}
                for f, decision, target in [(self.finding, 'true_positive', 'bug'),
                                             (duplicate, 'true_positive', 'bug'),
                                             (incorrect, 'false_positive', None)]]
        adj = {'run_sha256': 'digest', 'corpus_sha256': json_digest(corpus), 'cases': [
            {'case_id': 'case', 'status': 'valid', 'error': None,
             'expected_bugs': ['bug', 'missed'], 'findings': rows}]}
        metrics = evidence.reliability(run, adj, corpus, 'digest', [])
        self.assertEqual(metrics['false_positives'], 2)
        self.assertEqual(metrics['missed_expected_bugs'], 1)
        self.assertEqual(metrics['verified_positive_findings'], 1)
        self.assertEqual(metrics['reproducibility'], 0.0)

    def test_scope_convergence_requires_stable_binding_and_no_unresolved_findings(self):
        binding = evidence.change_binding(self.repo, self.base, self.head, [], {})
        previous = {'binding': binding, 'open_blockers': [], 'round': 1}
        stable = evidence.convergence(previous, binding, [], ['consumer.py', 'value.json'], [])
        self.assertTrue(stable['converged'])
        stale = dict(binding, dependencies={'runtime': 'different'})
        self.assertFalse(evidence.convergence(previous, stale, [], ['consumer.py', 'value.json'], [])['converged'])
        blocker = evidence.convergence(previous, binding, [self.finding], ['consumer.py', 'value.json'], [])
        self.assertFalse(blocker['converged'])

    def consumer(self, body=None):
        script = self.root / 'trusted-consumer.py'
        script.write_text(body or (
            'import argparse, importlib.util, json, os\n'
            'from pathlib import Path\n'
            'p = argparse.ArgumentParser()\n'
            'p.add_argument("--worktree")\n'
            'p.add_argument("--test-id")\n'
            'a = p.parse_args()\n'
            'assert not any("TOKEN" in k or "API_KEY" in k for k in os.environ)\n'
            'spec = importlib.util.spec_from_file_location("consumer", Path(a.worktree) / "consumer.py")\n'
            'module = importlib.util.module_from_spec(spec)\n'
            'spec.loader.exec_module(module)\n'
            'print(json.dumps({"schema": 1, "test_id": a.test_id, "passed": module.allowed(False) is False}))\n'
        ), encoding='utf-8')
        verifier = {'schema': 1, 'script': str(script), 'script_sha256': hashlib.sha256(script.read_bytes()).hexdigest(),
                    'test_id': 'reject-false', 'finding_sha256': self.plan['finding_sha256'],
                    'base': self.base, 'head': self.head}
        plan = dict(self.plan, commands=[{'type': 'consumer_verifier', 'test_id': 'reject-false'}])
        return plan, verifier

    def execute_consumer(self, plan, verifier, timeout=10):
        return evidence.reproduce(self.repo, self.record, plan, evidence.canonical_digest(plan), self.root / 'work',
                                  timeout=timeout, verifier=verifier, verifier_approval=evidence.canonical_digest(verifier))

    def test_cli_runs_the_real_authorized_consumer_and_rejects_unknown_flags(self):
        plan, verifier = self.consumer()
        run_path, plan_path, verifier_path = [self.root / name for name in ('run.json', 'plan.json', 'verifier.json')]
        for path, data in [(run_path, self.record), (plan_path, plan), (verifier_path, verifier)]:
            path.write_text(json.dumps(data), encoding='utf-8')
        output = self.root / 'receipt.json'
        command = [sys.executable, '-B', str(evidence.ROOT / 'evals' / 'review' / 'run.py'),
                   'reproduce', str(run_path), '--repo', str(self.repo), '--plan', str(plan_path),
                   '--approve-sha256', evidence.canonical_digest(plan), '--verifier', str(verifier_path),
                   '--verifier-approve-sha256', evidence.canonical_digest(verifier), '--out', str(output)]
        result = subprocess.run(command, capture_output=True, text=True, timeout=20, cwd=evidence.ROOT)
        self.assertEqual(result.returncode, 0, result.stderr)
        receipt = json.loads(output.read_text(encoding='utf-8'))
        self.assertEqual(receipt['status'], 'reproduced')
        self.assertEqual(receipt['run_sha256'], hashlib.sha256(run_path.read_bytes()).hexdigest())
        result = subprocess.run(command + ['--unknown'], capture_output=True, text=True, timeout=10, cwd=evidence.ROOT)
        self.assertEqual(result.returncode, 2)
        self.assertIn('unrecognized arguments', result.stderr)

    def test_real_pinned_consumer_reproduces_behavior_without_mutation(self):
        plan, verifier = self.consumer()
        result = self.execute_consumer(plan, verifier)
        self.assertEqual(result['status'], 'reproduced', result)
        self.assertEqual(result['base_outcomes'], [[True], [True]])
        self.assertEqual(result['head_outcomes'], [[False], [False]])

    def test_consumer_requires_independent_authorization_and_exact_bytes(self):
        plan, verifier = self.consumer()
        with self.assertRaisesRegex(ValueError, 'independent'):
            self.reproduce(plan)
        Path(verifier['script']).write_text('raise SystemExit(0)', encoding='utf-8')
        with self.assertRaisesRegex(ValueError, 'bytes'):
            self.execute_consumer(plan, verifier)
        verifier['script'] = str(self.repo / 'consumer.py')
        with self.assertRaisesRegex(ValueError, 'outside'):
            self.execute_consumer(plan, verifier)

    def test_consumer_mutation_and_invalid_contract_are_blockers(self):
        for body in (
            'import sys\nfrom pathlib import Path\nPath(sys.argv[2], "value.json").write_text("{}")\n'
            'print(\'{"schema":1,"test_id":"reject-false","passed":true}\')\n',
            'print(\'{"schema":1,"test_id":"other","passed":true}\')\n',
            'print("x" * 70000)\n',
        ):
            plan, verifier = self.consumer(body)
            result = self.execute_consumer(plan, verifier)
            self.assertEqual(result['status'], 'blocked', result)
            self.assertIsNotNone(result['blocker'])

    def test_unrelated_static_flip_cannot_resolve_or_certify_a_finding(self):
        binding = evidence.change_binding(self.repo, self.base, self.head, [], {})
        reverse_binding = evidence.change_binding(self.repo, self.head, self.base, [], {})
        self.record['context_bindings']['case'] = reverse_binding
        receipt = self.reproduce(dict(self.plan, base=self.head, head=self.base))
        self.assertEqual(receipt['status'], 'inconclusive')
        previous = {'binding': binding, 'open_blockers': [self.finding]}
        with self.assertRaisesRegex(ValueError, 'fixed blocker'):
            evidence.convergence(previous, reverse_binding, [], ['consumer.py', 'value.json'], [receipt])
        forged = dict(receipt, status='fixed')
        forged['receipt_sha256'] = evidence.canonical_digest({k: v for k, v in forged.items() if k != 'receipt_sha256'})
        with self.assertRaisesRegex(ValueError, 'contradicts'):
            evidence.convergence(previous, reverse_binding, [], ['consumer.py', 'value.json'], [forged])

    def test_static_flip_cannot_borrow_authority_from_an_unchanged_consumer(self):
        plan, verifier = self.consumer(
            'print(\'{"schema":1,"test_id":"reject-false","passed":true}\')\n')
        plan = dict(plan, commands=plan['commands'] + self.plan['commands'])
        result = self.execute_consumer(plan, verifier)
        self.assertEqual(result['base_outcomes'], [[True, True], [True, True]])
        self.assertEqual(result['head_outcomes'], [[True, False], [True, False]])
        self.assertEqual(result['status'], 'inconclusive')
        self.assertFalse(result['actionable'])

    def test_independent_consumer_authorization_binds_finding_and_both_revisions(self):
        plan, verifier = self.consumer()
        for key, value in [('finding_sha256', '0' * 64), ('base', self.head), ('head', self.base)]:
            with self.assertRaisesRegex(ValueError, 'independent'):
                self.execute_consumer(plan, dict(verifier, **{key: value}))
        result = self.execute_consumer(plan, verifier)
        self.assertTrue(result['actionable'])
        altered = dict(result, verifier=dict(verifier, finding_sha256='0' * 64))
        altered['verifier_approval_sha256'] = evidence.canonical_digest(altered['verifier'])
        altered['receipt_sha256'] = evidence.canonical_digest({k: v for k, v in altered.items() if k != 'receipt_sha256'})
        with self.assertRaisesRegex(ValueError, 'independent'):
            evidence._verified_receipt(altered)

    def test_consumer_timeout_is_an_actionable_blocker(self):
        plan, verifier = self.consumer('import time\ntime.sleep(20)\n')
        result = self.execute_consumer(plan, verifier, timeout=2)
        self.assertEqual(result['status'], 'blocked')
        self.assertEqual(result['blocker']['kind'], 'timeout')

    def test_verified_resolution_clears_only_the_exact_fixed_blocker(self):
        previous_binding = evidence.change_binding(self.repo, self.base, self.head, [], {})
        current_binding = evidence.change_binding(self.repo, self.head, self.base, [], {})
        plan, verifier = self.consumer()
        plan = dict(plan, base=self.head, head=self.base)
        verifier = dict(verifier, base=self.head, head=self.base)
        regression = self.reproduce()
        self.record['context_bindings']['case'] = current_binding
        fixed = self.execute_consumer(plan, verifier)
        self.assertEqual(fixed['status'], 'fixed')
        previous = {'binding': previous_binding, 'open_blockers': [self.finding], 'round': 1}
        result = evidence.convergence(previous, current_binding, [], ['consumer.py', 'value.json'], [fixed])
        self.assertEqual(result['open_blockers'], [])
        self.assertFalse(result['converged'])
        with self.assertRaises(ValueError):
            evidence.convergence(previous, current_binding, [], ['value.json'], [regression])

    def test_timeout_and_unknown_finding_are_not_success(self):
        with self.assertRaises(ValueError):
            evidence.reproduce(self.repo, self.record, self.plan, evidence.canonical_digest(self.plan), self.root / 'work', timeout=0)
        plan = dict(self.plan, finding_sha256='unknown')
        with self.assertRaises(ValueError):
            self.reproduce(plan)


if __name__ == '__main__':
    unittest.main()
