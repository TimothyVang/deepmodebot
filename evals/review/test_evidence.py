import hashlib
import json
import subprocess
import tempfile
import unittest
from pathlib import Path

from evals.review.test_run import ROOT, _dmb_cmd, json_digest


class EvidenceTests(unittest.TestCase):
    def setUp(self):
        (ROOT / '.scratch' / 'tmp').mkdir(parents=True, exist_ok=True)
        self.tmp = tempfile.TemporaryDirectory(dir=ROOT / '.scratch' / 'tmp')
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
        self.plan = {'schema': 1, 'case_id': 'case', 'finding_sha256': json_digest(self.finding),
                     'base': self.base, 'head': self.head, 'commands': [
                         {'type': 'json_equals', 'path': 'value.json', 'pointer': '/safe', 'expected': True}]}

    def git(self, *args):
        return subprocess.run(['git', '-C', str(self.repo), *args], check=True,
                              capture_output=True, text=True).stdout

    def reproduce(self, plan=None):
        plan = plan or self.plan
        return self.invoke_reproduction(plan)

    def invoke_reproduction(self, plan, verifier=None, timeout=30, approval=None):
        run_path, plan_path = [self.root / name for name in ('run-input.json', 'plan-input.json')]
        for path, value in ((run_path, self.record), (plan_path, plan)):
            path.write_text(json.dumps(value), encoding='utf-8')
        command = [*_dmb_cmd(), 'verify-control', 'review-reproduce', '--root', str(self.root),
                   str(run_path), '--repo', str(self.repo), '--plan', str(plan_path),
                   '--approve-sha256', approval or json_digest(plan), '--timeout', str(timeout)]
        if verifier is not None:
            path = self.root / 'approved-verifier.json'
            path.write_text(json.dumps(verifier), encoding='utf-8')
            command.extend(['--verifier', str(path), '--verifier-approve-sha256', json_digest(verifier)])
        result = subprocess.run(command, cwd=ROOT, capture_output=True, encoding='utf-8', timeout=35)
        if result.returncode == 2:
            raise ValueError(result.stderr.strip())
        self.assertIn(result.returncode, (0, 1), result.stderr)
        return json.loads(result.stdout)

    def test_reproduction_requires_the_reviewed_commit_pair_before_launch(self):
        plan, verifier = self.consumer()
        for bindings in (None, {}, {'case': None}, {'case': {}}, {'case': {'base': self.base}},
                         {'case': {'base': self.head, 'head': self.base}}):
            with self.subTest(bindings=bindings), self.assertRaisesRegex(ValueError, 'context binding'):
                self.record['context_bindings'] = bindings
                self.execute_consumer(plan, verifier)
        self.assertFalse((self.root / '.worktrees' / 'review-evidence').exists())

    def test_static_observation_is_repeated_but_has_no_behavioral_authority(self):
        before = self.git('status', '--porcelain')
        result = self.reproduce()
        self.assertEqual(result['status'], 'inconclusive')
        self.assertFalse(result['actionable'])
        self.assertEqual(result['base_outcomes'], [[True], [True]])
        self.assertEqual(result['head_outcomes'], [[False], [False]])
        self.assertEqual(before, self.git('status', '--porcelain'))
        self.assertFalse(any((self.root / '.worktrees' / 'review-evidence').iterdir()))

    def test_repository_commands_and_unapproved_plans_are_rejected(self):
        with self.assertRaisesRegex(ValueError, 'approval'):
            self.invoke_reproduction(self.plan, approval='0' * 64)
        for command in [{'type': 'shell', 'argv': ['echo', 'bad']},
                        {'type': 'text_contains', 'path': '../outside', 'text': 'x'},
                        {'type': 'json_equals', 'path': 'value.json', 'pointer': '/safe', 'expected': True, 'shell': 'bad'}]:
            plan = dict(self.plan, commands=[command])
            with self.assertRaises(ValueError):
                self.reproduce(plan)

    def test_subject_compilation_is_static_and_never_executes_the_file(self):
        path = self.repo / 'example.py'
        path.write_text('raise RuntimeError("must not execute")\n', encoding='utf-8')
        self.git('add', 'example.py')
        self.git('commit', '-qm', 'valid subject syntax')
        base = self.git('rev-parse', 'HEAD').strip()
        path.write_text('def invalid(:\n', encoding='utf-8')
        self.git('commit', '-qam', 'invalid subject syntax')
        head = self.git('rev-parse', 'HEAD').strip()
        self.record['context_bindings']['case'] = {'base': base, 'head': head}
        result = self.reproduce(dict(self.plan, base=base, head=head, commands=[
            {'type': 'python_compiles', 'path': 'example.py'}]))
        self.assertEqual(result['status'], 'inconclusive')
        self.assertEqual(result['base_outcomes'], [[True], [True]])
        self.assertEqual(result['head_outcomes'], [[False], [False]])

    def test_missing_inputs_are_blockers_and_failed_base_is_inconclusive(self):
        missing = dict(self.plan, commands=[{'type': 'text_contains', 'path': 'missing', 'text': 'x'}])
        self.assertEqual(self.reproduce(missing)['status'], 'blocked')
        both_fail = dict(self.plan, commands=[{'type': 'json_equals', 'path': 'value.json', 'pointer': '/safe', 'expected': 'yes'}])
        self.assertEqual(self.reproduce(both_fail)['status'], 'inconclusive')

    def bind_change(self, base, head, context, dependencies, file_dependencies=None):
        deps = self.root / 'tool-dependencies.json'
        deps.write_text(json.dumps(dependencies), encoding='utf-8')
        args = [*_dmb_cmd(), 'verify-control', 'review-bind-change', '--repo', str(self.repo),
                '--base', base, '--head', head, '--dependencies', str(deps)]
        for item in context:
            args.extend(['--context', item])
        if file_dependencies is not None:
            file_deps = self.root / 'file-dependencies.json'
            file_deps.write_text(json.dumps(file_dependencies), encoding='utf-8')
            args.extend(['--file-dependencies', str(file_deps)])
        proc = subprocess.run(args, cwd=ROOT, capture_output=True, encoding='utf-8', timeout=10)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        return json.loads(proc.stdout)

    def test_native_binding_ignores_uncommitted_files(self):
        before = self.bind_change(self.base, self.head, ['value.json'], {}, {'value.json': []})
        (self.repo / 'value.json').write_text('dirty', encoding='utf-8')
        (self.repo / '.gitattributes').write_text('*.json -diff\n', encoding='utf-8')
        order = self.root / 'diff-order.txt'
        order.write_text('value.json\n', encoding='utf-8')
        self.git('config', 'diff.orderFile', order.as_posix())
        self.git('config', 'diff.context', '0')
        after = self.bind_change(self.base, self.head, ['value.json'], {}, {'value.json': []})
        self.assertEqual(before, after)
        self.assertEqual(after['changed_paths'], ['consumer.py', 'value.json'])
        self.assertEqual(after['files']['value.json']['dependencies'], {})
        self.assertIsNone(after['files']['consumer.py']['dependencies'])
        self.assertEqual(after['context']['value.json']['head']['blob'],
                         self.git('rev-parse', self.head + ':value.json').strip())

    def test_native_binding_uses_head_attributes_not_index(self):
        attrs = self.repo / '.gitattributes'
        attrs.write_text('*.json -diff\n', encoding='utf-8')
        self.git('add', '.gitattributes')
        self.git('commit', '-qm', 'pin binary attribute')
        head = self.git('rev-parse', 'HEAD').strip()
        binary_patch = subprocess.check_output(['git', '-C', str(self.repo), f'--attr-source={head}',
                                               'diff', '--binary', '--full-index', '--no-indent-heuristic',
                                               self.base, head, '--'])
        self.assertIn(b'GIT binary patch', binary_patch)
        attrs.write_text('*.json diff\n', encoding='utf-8')
        self.git('add', '.gitattributes')
        result = self.bind_change(self.base, head, [], {})
        self.assertEqual(result['patch_sha256'], hashlib.sha256(binary_patch).hexdigest())

    def convergence(self, previous, binding, findings, scope, resolutions, max_rounds=3):
        packet = dict(previous=previous, binding=binding, findings=findings, scope=scope,
                      resolutions=resolutions, max_rounds=max_rounds)
        proc = subprocess.run([*_dmb_cmd(), 'verify-control', 'review-rereview', '--stdin'],
                              input=json.dumps(packet), cwd=ROOT, capture_output=True,
                              encoding='utf-8', timeout=10)
        if proc.returncode not in (0, 1):
            raise ValueError(proc.stderr.strip())
        result = json.loads(proc.stdout)
        self.assertEqual(proc.returncode, 0 if result['converged'] else 1)
        return result

    def test_rereview_file_options_write_nonconverged_evidence(self):
        binding = self.bind_change(self.base, self.head, [], {})
        previous, current, findings, output = [self.root / n for n in
                                               ('previous.json', 'current.json', 'findings.json', 'rereview.json')]
        previous.write_text(json.dumps({'binding': binding, 'open_blockers': [self.finding]}), encoding='utf-8')
        current.write_text(json.dumps(binding), encoding='utf-8')
        findings.write_text('[]', encoding='utf-8')
        args = [*_dmb_cmd(), 'verify-control', 'review-rereview', '--previous', str(previous),
                '--binding', str(current), '--findings', str(findings), '--scope', 'consumer.py',
                '--scope', 'value.json', '--out', str(output)]
        result = subprocess.run(args, cwd=ROOT, capture_output=True, encoding='utf-8', timeout=10)
        self.assertEqual(result.returncode, 1, result.stderr)
        saved = json.loads(output.read_text(encoding='utf-8'))
        self.assertEqual(saved, json.loads(result.stdout))
        self.assertEqual(saved['open_blockers'], [self.finding])
        repeated = subprocess.run(args, cwd=ROOT, capture_output=True, encoding='utf-8', timeout=10)
        self.assertEqual(repeated.returncode, 2, repeated.stderr)
        self.assertEqual(json.loads(output.read_text(encoding='utf-8')), saved)

    def incremental(self, previous, binding, findings=None):
        proc = subprocess.run([*_dmb_cmd(), 'verify-control', 'review-incremental', '--stdin'],
                              input=json.dumps({'previous': previous, 'binding': binding, 'findings': findings}),
                              cwd=ROOT, capture_output=True, encoding='utf-8', timeout=10)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        return json.loads(proc.stdout)

    def test_binding_rejects_context_dependency_and_patch_drift(self):
        binding = self.bind_change(self.base, self.head, ['value.json'], {'compiler': 'v1'})
        self.assertEqual(self.incremental(binding, binding)['mode'], 'reuse')
        for key in ('context', 'dependencies', 'patch_sha256'):
            stale = dict(binding, **{key: 'changed'})
            result = self.incremental(binding, stale)
            self.assertEqual(result['mode'], 'full')
            self.assertIn(key, result['stale_fields'])

    def test_changed_head_delta_carries_independent_diagnostics_but_not_votes(self):
        declared = {'value.json': []}
        previous = self.bind_change(self.base, self.head, [], {}, declared)
        (self.repo / 'unrelated.txt').write_text('independent change', encoding='utf-8')
        self.git('add', '.')
        self.git('commit', '-qm', 'unrelated')
        next_head = self.git('rev-parse', 'HEAD').strip()
        current = self.bind_change(self.head, next_head, [], {}, declared)
        diagnostic = dict(self.finding, votes=['approved'], approval=True)
        result = self.incremental(previous, current, [diagnostic])
        self.assertEqual(result['mode'], 'delta')
        self.assertEqual(result['review_paths'], ['unrelated.txt'])
        self.assertEqual(result['carry_forward'][0]['finding'], self.finding)
        self.assertFalse(result['carry_approval'])
        self.assertFalse(result['carry_votes'])
        self.assertFalse(result['carry_forward'][0]['approval'])
        paths = [self.root / name for name in ('previous.json', 'current.json', 'diagnostics.json')]
        for path, data in zip(paths, (previous, current, [diagnostic])):
            path.write_text(json.dumps(data), encoding='utf-8')
        proc = subprocess.run([*_dmb_cmd(), 'verify-control', 'review-incremental',
                               '--previous', str(paths[0]), '--binding', str(paths[1]), '--findings', str(paths[2])],
                              cwd=ROOT, capture_output=True, text=True, timeout=10)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(json.loads(proc.stdout)['carry_forward'][0]['target_head'], next_head)

    def test_changed_dependency_and_unknown_dependency_require_rereview(self):
        declared = {'value.json': ['consumer.py']}
        previous = self.bind_change(self.base, self.head, [], {}, declared)
        (self.repo / 'consumer.py').write_text('def allowed(value):\n    return False\n', encoding='utf-8')
        self.git('commit', '-qam', 'dependency change')
        next_head = self.git('rev-parse', 'HEAD').strip()
        current = self.bind_change(self.head, next_head, [], {}, declared)
        result = self.incremental(previous, current, [self.finding])
        self.assertEqual(result['mode'], 'delta')
        self.assertEqual(result['carry_forward'], [])
        self.assertIn('value.json', result['review_paths'])
        unknown = self.bind_change(self.base, self.head, [], {})
        current = self.bind_change(self.head, next_head, [], {})
        self.assertEqual(self.incremental(unknown, current, [self.finding])['carry_forward'], [])

    def test_file_mode_change_invalidates_a_path_diagnostic(self):
        declared = {'value.json': []}
        previous = self.bind_change(self.base, self.head, [], {}, declared)
        self.git('update-index', '--chmod=+x', 'value.json')
        self.git('commit', '-qm', 'executable mode')
        next_head = self.git('rev-parse', 'HEAD').strip()
        current = self.bind_change(self.head, next_head, [], {}, declared)
        self.assertEqual(current['changed_paths'], ['value.json'])
        result = self.incremental(previous, current, [self.finding])
        self.assertEqual(result['carry_forward'], [])
        self.assertEqual(result['review_paths'], ['value.json'])

    def test_scope_creep_and_absence_never_clear_open_blockers(self):
        binding = self.bind_change(self.base, self.head, [], {})
        previous = {'binding': binding, 'open_blockers': [self.finding], 'round': 1}
        result = self.convergence(previous, binding, [], ['other.json'], [], 3)
        self.assertEqual(result['open_blockers'], [self.finding])
        self.assertEqual(result['status'], 'scope_creep')
        result = self.convergence(previous, binding, [], ['consumer.py', 'value.json'], [], 1)
        self.assertEqual(result['status'], 'exhausted')
        self.assertFalse(result['converged'])

    def reliability(self, run, adjudication, corpus, run_digest, receipts):
        packet = dict(run=run, adjudication=adjudication, corpus=corpus,
                      run_digest=run_digest, reproductions=receipts)
        proc = subprocess.run([*_dmb_cmd(), 'verify-control', 'review-reliability', '--stdin'],
                              input=json.dumps(packet), cwd=ROOT, capture_output=True,
                              encoding='utf-8', timeout=10)
        if proc.returncode:
            raise ValueError(proc.stderr.strip())
        return json.loads(proc.stdout)

    def test_reliability_requires_verified_score_bindings(self):
        from evals.review.test_run import json_digest
        corpus = {'cases': [{'id': 'case', 'kind': 'bug', 'expected_bugs': ['bug']}]}
        run = dict(self.record, corpus_sha256=json_digest(corpus))
        adj = dict(run_sha256='digest', corpus_sha256=json_digest(corpus), cases=[{
            'case_id': 'case', 'status': 'valid', 'error': None, 'expected_bugs': ['bug'],
            'findings': [{'finding': self.finding, 'finding_sha256': json_digest(self.finding),
                          'adjudication': 'true_positive', 'maps_to': 'bug', 'rationale': 'Observed transition'}]}])
        plan, verifier = self.consumer()
        receipt = self.execute_consumer(plan, verifier)
        receipt['run_sha256'] = 'digest'
        receipt['receipt_sha256'] = json_digest({k: v for k, v in receipt.items() if k != 'receipt_sha256'})
        metrics = self.reliability(run, adj, corpus, 'digest', [receipt])
        self.assertEqual(metrics['reproducibility'], 1.0)
        for bindings in (None, {}, {'case': None}, {'case': {'base': self.head, 'head': self.base}}):
            with self.subTest(bindings=bindings), self.assertRaisesRegex(ValueError, 'context binding'):
                self.reliability(dict(run, context_bindings=bindings), adj, corpus, 'digest', [receipt])
        self.assertEqual(metrics['missed_expected_bugs'], 0)
        observation = self.reproduce()
        observation['run_sha256'] = 'digest'
        observation['receipt_sha256'] = json_digest({k: v for k, v in observation.items() if k != 'receipt_sha256'})
        static_metrics = self.reliability(run, adj, corpus, 'digest', [observation])
        self.assertEqual(static_metrics['reproduced_positive_findings'], 0)
        self.assertEqual(static_metrics['reproducibility'], 0.0)
        with self.assertRaises(ValueError):
            self.reliability(run, dict(adj, run_sha256='other'), corpus, 'digest', [receipt])
        with self.assertRaises(ValueError):
            self.reliability(run, adj, corpus, 'digest', [dict(receipt, finding_sha256='unknown')])

    def test_reliability_counts_duplicate_claims_as_false_positives_and_misses(self):
        from evals.review.test_run import json_digest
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
        metrics = self.reliability(run, adj, corpus, 'digest', [])
        self.assertEqual(metrics['false_positives'], 2)
        self.assertEqual(metrics['missed_expected_bugs'], 1)
        self.assertEqual(metrics['verified_positive_findings'], 1)
        self.assertEqual(metrics['reproducibility'], 0.0)

    def test_reliability_file_command_binds_raw_run_bytes(self):
        corpus = {'cases': [{'id': 'case', 'kind': 'bug', 'expected_bugs': ['bug']}]}
        corpus_file, run_file, adj_file, out = (self.root / name for name in
                                               ('corpus.json', 'run.json', 'adj.json', 'metrics.json'))
        corpus_file.write_text(json.dumps(corpus), encoding='utf-8')
        run = {'corpus_path': str(corpus_file), 'corpus_sha256': json_digest(corpus),
               'results': [{'case_id': 'case', 'status': 'valid', 'findings': []}]}
        run_file.write_text(json.dumps(run), encoding='utf-8')
        adj = {'run_sha256': hashlib.sha256(run_file.read_bytes()).hexdigest(),
               'corpus_sha256': run['corpus_sha256'], 'cases': [
                   {'case_id': 'case', 'status': 'valid', 'error': None,
                    'expected_bugs': ['bug'], 'findings': []}]}
        adj_file.write_text(json.dumps(adj), encoding='utf-8')
        args = [*_dmb_cmd(), 'verify-control', 'review-reliability', str(run_file), str(adj_file)]
        proc = subprocess.run(args + ['--out', str(out)], cwd=ROOT, capture_output=True,
                              encoding='utf-8', timeout=10)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        report = json.loads(proc.stdout)
        self.assertEqual(json.loads(out.read_text(encoding='utf-8')), report)
        self.assertEqual(report['missed_expected_bugs'], 1)
        self.assertIsNone(report['reproduction_coverage'])
        run_file.write_bytes(run_file.read_bytes() + b'\n')
        stale = subprocess.run(args, cwd=ROOT, capture_output=True, encoding='utf-8', timeout=10)
        self.assertEqual(stale.returncode, 2, stale.stderr)
        self.assertIn('exact run', stale.stderr)

    def test_scope_convergence_requires_stable_binding_and_no_unresolved_findings(self):
        binding = self.bind_change(self.base, self.head, [], {})
        previous = {'binding': binding, 'open_blockers': [], 'round': 1}
        stable = self.convergence(previous, binding, [], ['consumer.py', 'value.json'], [])
        self.assertTrue(stable['converged'])
        stale = dict(binding, dependencies={'runtime': 'different'})
        self.assertFalse(self.convergence(previous, stale, [], ['consumer.py', 'value.json'], [])['converged'])
        blocker = self.convergence(previous, binding, [self.finding], ['consumer.py', 'value.json'], [])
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
        return self.invoke_reproduction(plan, verifier=verifier, timeout=timeout)

    def test_cli_runs_the_real_authorized_consumer_and_rejects_unknown_flags(self):
        plan, verifier = self.consumer()
        run_path, plan_path, verifier_path = [self.root / name for name in ('run.json', 'plan.json', 'verifier.json')]
        for path, data in [(run_path, self.record), (plan_path, plan), (verifier_path, verifier)]:
            path.write_text(json.dumps(data), encoding='utf-8')
        output = self.root / 'receipt.json'
        command = [*_dmb_cmd(), 'verify-control', 'review-reproduce',
                   str(run_path), '--repo', str(self.repo), '--plan', str(plan_path),
                   '--approve-sha256', json_digest(plan), '--verifier', str(verifier_path),
                   '--verifier-approve-sha256', json_digest(verifier), f'--out={output}']
        result = subprocess.run(command, capture_output=True, text=True, timeout=20, cwd=ROOT)
        self.assertEqual(result.returncode, 0, result.stderr)
        receipt = json.loads(output.read_text(encoding='utf-8'))
        self.assertEqual(receipt['status'], 'reproduced')
        self.assertEqual(receipt['run_sha256'], hashlib.sha256(run_path.read_bytes()).hexdigest())
        self.assertEqual(receipt, json.loads(result.stdout))
        original = output.read_bytes()
        repeated = subprocess.run(command, capture_output=True, text=True, timeout=20, cwd=ROOT)
        self.assertEqual(repeated.returncode, 2, repeated.stderr)
        self.assertEqual(original, output.read_bytes())
        result = subprocess.run(command + ['--unknown'], capture_output=True, text=True, timeout=10, cwd=ROOT)
        self.assertEqual(result.returncode, 2)
        self.assertIn('unrecognized arguments', result.stderr)

    def test_real_pinned_consumer_reproduces_behavior_without_mutation(self):
        plan, verifier = self.consumer()
        result = self.execute_consumer(plan, verifier)
        self.assertEqual(result['status'], 'reproduced', result)
        self.assertEqual(result['base_outcomes'], [[True], [True]])
        self.assertEqual(result['head_outcomes'], [[False], [False]])

    def test_consumer_accepts_utf16_result_from_approved_verifier(self):
        plan, verifier = self.consumer(
            'import json, sys\nfrom pathlib import Path\n'
            'value = json.loads(Path(sys.argv[2], "value.json").read_bytes())\n'
            'response = {"schema": 1.0, "test_id": sys.argv[4], "passed": value["safe"]}\n'
            'sys.stdout.buffer.write(json.dumps(response).encode("utf-16"))\n')
        result = self.execute_consumer(plan, verifier)
        self.assertEqual(result['status'], 'reproduced', result)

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
        binding = self.bind_change(self.base, self.head, [], {})
        reverse_binding = self.bind_change(self.head, self.base, [], {})
        self.record['context_bindings']['case'] = reverse_binding
        receipt = self.reproduce(dict(self.plan, base=self.head, head=self.base))
        self.assertEqual(receipt['status'], 'inconclusive')
        previous = {'binding': binding, 'open_blockers': [self.finding]}
        with self.assertRaisesRegex(ValueError, 'fixed blocker'):
            self.convergence(previous, reverse_binding, [], ['consumer.py', 'value.json'], [receipt])
        forged = dict(receipt, status='fixed')
        forged['receipt_sha256'] = json_digest({k: v for k, v in forged.items() if k != 'receipt_sha256'})
        with self.assertRaisesRegex(ValueError, 'contradicts'):
            self.convergence(previous, reverse_binding, [], ['consumer.py', 'value.json'], [forged])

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
        altered['verifier_approval_sha256'] = json_digest(altered['verifier'])
        altered['receipt_sha256'] = json_digest({k: v for k, v in altered.items() if k != 'receipt_sha256'})
        with self.assertRaisesRegex(ValueError, 'independent'):
            binding = self.bind_change(self.base, self.head, [], {})
            self.convergence({'binding': binding}, binding, [], ['consumer.py', 'value.json'], [altered])

    def test_consumer_timeout_is_an_actionable_blocker(self):
        plan, verifier = self.consumer('import time\ntime.sleep(20)\n')
        result = self.execute_consumer(plan, verifier, timeout=2)
        self.assertEqual(result['status'], 'blocked')
        self.assertEqual(result['blocker']['kind'], 'timeout')

    def test_verified_resolution_clears_only_the_exact_fixed_blocker(self):
        previous_binding = self.bind_change(self.base, self.head, [], {})
        current_binding = self.bind_change(self.head, self.base, [], {})
        plan, verifier = self.consumer()
        plan = dict(plan, base=self.head, head=self.base)
        verifier = dict(verifier, base=self.head, head=self.base)
        regression = self.reproduce()
        self.record['context_bindings']['case'] = current_binding
        fixed = self.execute_consumer(plan, verifier)
        self.assertEqual(fixed['status'], 'fixed')
        previous = {'binding': previous_binding, 'open_blockers': [self.finding], 'round': 1}
        result = self.convergence(previous, current_binding, [], ['consumer.py', 'value.json'], [fixed])
        self.assertEqual(result['open_blockers'], [])
        self.assertFalse(result['converged'])
        with self.assertRaises(ValueError):
            self.convergence(previous, current_binding, [], ['value.json'], [regression])

    def test_timeout_and_unknown_finding_are_not_success(self):
        with self.assertRaises(ValueError):
            self.invoke_reproduction(self.plan, timeout=0)
        plan = dict(self.plan, finding_sha256='unknown')
        with self.assertRaises(ValueError):
            self.reproduce(plan)


if __name__ == '__main__':
    unittest.main()
