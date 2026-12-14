import contextlib
import io
import json
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import time
import unittest

from evals.impact import failures, transfer

ROOT = Path(__file__).resolve().parents[2]


class TransferLifecycle(unittest.TestCase):
    def setUp(self):
        scratch = ROOT / '.scratch' / 'tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(dir=scratch)
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.source = self.root / 'private-source'
        self.target = self.root / 'target'
        self.source.mkdir()
        self.target.mkdir()
        self.failures = self.root / 'failures.sqlite3'
        self.issuer = self.root / 'issuer.sqlite3'
        self.receiver = self.root / 'receiver.sqlite3'
        self.candidate = self.root / 'candidate.json'
        self.create_evidence()

    def create_evidence(self, lesson='boundary-validation', lane='backend'):
        metric, expected = transfer.PREDICATES[lesson]
        baseline = {'engineering': {'lane': lane, metric: 1 - expected},
                    'private': 'secret source and command'}
        candidate = {'engineering': {'lane': lane, metric: expected},
                     'private': 'secret source and command'}
        self.candidate.write_text(json.dumps(candidate), encoding='utf8')
        self.task = failures.ingest(self.failures, self.source, {
            'source': 'verification', 'source_id': lesson + ':' + lane, 'message': 'private customer source',
            'artifact': baseline}, authorized=True)['task']
        failures.confirm(self.failures, self.task, [
            {'pointer': '/engineering/lane', 'op': 'equals', 'expected': lane},
            {'pointer': '/engineering/' + metric, 'op': 'equals', 'expected': expected}], authorized=True)
        failures.replay(self.failures, self.task, self.candidate, authorized=True)

    def issue(self, **changes):
        args = dict(store=self.issuer, project=self.source, failure_store=self.failures,
                    task=self.task, candidate=self.candidate, lesson='boundary-validation',
                    lane='backend', authorized=True)
        args.update(changes)
        return transfer.intake(**args)

    def accept(self, bundle, **changes):
        args = dict(store=self.receiver, project=self.target, source_store=self.issuer,
                    source_project=self.source, failure_store=self.failures, candidate=self.candidate,
                    bundle=bundle, authorized=True, source_authorized=True)
        args.update(changes)
        return transfer.import_lesson(**args)

    def test_real_evidence_exports_imports_and_changes_next_task_advice(self):
        self.assertEqual(transfer.recommend(self.receiver, 'backend'), [])
        bundle = self.issue()
        output = self.root / 'public.json'
        transfer.export_lesson(self.issuer, self.source, self.failures, self.candidate,
                               bundle, output, authorized=True)
        serialized = output.read_text(encoding='ascii')
        for private in ('private', 'secret source', 'command', str(self.source), self.task):
            self.assertNotIn(private, serialized)
        self.accept(transfer.load_bundle(output))
        self.assertEqual(transfer.recommend(self.receiver, 'backend', project=self.source), [])
        self.assertEqual(transfer.recommend(self.receiver, 'backend', project=self.target),
                         transfer.recommend(self.receiver, 'backend'))
        self.assertEqual(transfer.recommend(self.receiver, 'backend'), [
            'boundary-validation: Validate untrusted inputs at the boundary and test rejected inputs.'])
        self.assertEqual(transfer.recommend(self.receiver, 'frontend'), [])
        with contextlib.closing(sqlite3.connect(self.receiver)) as db, db:
            values = str(db.execute('SELECT * FROM accepted').fetchall())
        self.assertNotIn('secret source', values)
        self.assertNotIn(str(self.source), values)

    def test_authorization_is_separate_for_both_projects(self):
        with self.assertRaises(PermissionError):
            self.issue(authorized=False)
        self.assertFalse(self.issuer.exists())
        bundle = self.issue()
        for changes in ({'authorized': False}, {'source_authorized': False}):
            with self.subTest(changes=changes), self.assertRaises(PermissionError):
                self.accept(bundle, **changes)
        self.assertFalse(self.receiver.exists())
        with self.assertRaises(ValueError):
            self.accept(bundle, project=self.source)
        with self.assertRaises(ValueError):
            self.accept(bundle, source_project=self.target)

    def test_no_unconfirmed_or_non_green_claims(self):
        with contextlib.closing(sqlite3.connect(self.failures)) as db, db:
            db.execute('UPDATE tasks SET green=NULL WHERE id=?', (self.task,))
        with self.assertRaises(ValueError):
            self.issue()
        self.assertFalse(self.issuer.exists())

    def test_candidate_is_replayed_not_trusted_from_counts(self):
        self.candidate.write_text('{"accepted":false}', encoding='utf8')
        with self.assertRaises(ValueError):
            self.issue()
        self.assertFalse(self.issuer.exists())

    def test_source_revocation_and_missing_evidence_block_import(self):
        bundle = self.issue()
        with contextlib.closing(sqlite3.connect(self.failures)) as db, db:
            db.execute('UPDATE tasks SET green=NULL WHERE id=?', (self.task,))
        with self.assertRaises(ValueError):
            self.accept(bundle)
        self.assertFalse(self.receiver.exists())
        with self.assertRaises(FileNotFoundError):
            self.accept(bundle, failure_store=self.root / 'missing.sqlite3')

    def test_manipulated_counterexample_rejected(self):
        with contextlib.closing(sqlite3.connect(self.failures)) as db, db:
            db.execute('UPDATE counterexamples SET artifact_sha=?', ('0' * 64,))
        with self.assertRaises(ValueError):
            self.issue()

    def test_receipt_replay_and_reissuing_same_evidence_rejected(self):
        bundle = self.issue()
        with self.assertRaises(ValueError):
            self.issue()
        self.accept(bundle)
        with self.assertRaises(ValueError):
            self.accept(bundle)
        self.assertEqual(len(transfer.recommend(self.receiver, 'backend')), 1)

    def test_private_fields_free_text_and_forged_taxonomy_rejected(self):
        bundle = self.issue()
        for changes in ({'source': 'secret'}, {'command': 'echo stolen'},
                        {'lesson': 'run private shell'}, {'lane': 'private-repo'},
                        {'confirmed': True}, {'assertions': 0}, {'threshold': 0},
                        {'signature': '0' * 64}, {'lesson': 'state-invariants'}):
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                self.accept(dict(bundle, **changes))
        self.assertFalse(self.receiver.exists())
        raw = self.root / 'duplicate.json'
        raw.write_text('{"version":1,"version":1}', encoding='ascii')
        with self.assertRaises(ValueError):
            transfer.load_bundle(raw)

    def test_stale_and_future_receipts_rejected_even_with_valid_signature(self):
        bundle = self.issue()
        for issued in (int(time.time()) - transfer.TTL - 1, int(time.time()) + 1000):
            altered = dict(bundle, issued=issued, expires=issued + transfer.TTL)
            altered['signature'] = transfer.sign(transfer.key(self.issuer),
                                                 {k: v for k, v in altered.items() if k != 'signature'})
            with self.assertRaises(ValueError):
                self.accept(altered)
        self.accept(bundle)
        stale = dict(bundle, issued=1, expires=1 + transfer.TTL)
        seal = transfer.sign(transfer.key(self.receiver), [failures.project_id(self.target), stale])
        with contextlib.closing(sqlite3.connect(self.receiver)) as db, db:
            db.execute('UPDATE accepted SET payload=?,seal=?', (failures.canonical(stale), seal))
        self.assertEqual(transfer.recommend(self.receiver, 'backend'), [])

    def test_tampered_local_acceptance_cannot_change_advice(self):
        bundle = self.issue()
        self.accept(bundle)
        bundle['lesson'] = 'resource-lifecycle'
        with contextlib.closing(sqlite3.connect(self.receiver)) as db, db:
            db.execute('UPDATE accepted SET payload=?', (failures.canonical(bundle),))
        self.assertEqual(transfer.recommend(self.receiver, 'backend'), [])

    def test_general_lane_advice_and_invalid_lane(self):
        self.create_evidence(lesson='regression-oracle', lane='general')
        self.accept(self.issue(lane='general', lesson='regression-oracle'))
        self.assertEqual(transfer.recommend(self.receiver, 'security'), [
            'regression-oracle: Preserve a failing counterexample and run its independent regression oracle.'])
        with self.assertRaises(ValueError):
            transfer.recommend(self.receiver, 'run command')

    def test_lesson_and_lane_must_match_actual_regression(self):
        for changes in ({'lesson': 'resource-lifecycle'}, {'lesson': 'state-invariants'},
                        {'lesson': 'regression-oracle'}, {'lesson': 'deterministic-replay'},
                        {'lane': 'security'}, {'lane': 'general'}):
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                self.issue(**changes)
        self.assertFalse(self.issuer.exists())

    def test_generic_green_artifact_does_not_justify_any_public_lesson(self):
        task = failures.ingest(self.failures, self.source, {
            'source': 'verification', 'source_id': 'generic', 'message': 'generic failure',
            'artifact': {'accepted': False}}, authorized=True)['task']
        failures.confirm(self.failures, task,
                         [{'pointer': '/accepted', 'op': 'equals', 'expected': True}], authorized=True)
        self.candidate.write_text('{"accepted":true}', encoding='utf8')
        failures.replay(self.failures, task, self.candidate, authorized=True)
        for lesson in transfer.ADVICE:
            with self.subTest(lesson=lesson), self.assertRaises(ValueError):
                self.issue(task=task, lesson=lesson)
        self.assertFalse(self.issuer.exists())

    def test_unrelated_failure_with_already_passing_metric_is_not_a_lesson(self):
        baseline = {'engineering': {'lane': 'backend', 'invalid_inputs_rejected': 1}, 'accepted': False}
        task = failures.ingest(self.failures, self.source, {
            'source': 'verification', 'source_id': 'unrelated', 'message': 'unrelated failure',
            'artifact': baseline}, authorized=True)['task']
        failures.confirm(self.failures, task, [
            {'pointer': '/engineering/lane', 'op': 'equals', 'expected': 'backend'},
            {'pointer': '/engineering/invalid_inputs_rejected', 'op': 'equals', 'expected': 1},
            {'pointer': '/accepted', 'op': 'equals', 'expected': True}], authorized=True)
        self.candidate.write_text(json.dumps(dict(baseline, accepted=True)), encoding='utf8')
        failures.replay(self.failures, task, self.candidate, authorized=True)
        with self.assertRaises(ValueError):
            self.issue(task=task)
        self.assertFalse(self.issuer.exists())

    def test_each_public_predicate_produces_only_its_matching_advice(self):
        for lesson in transfer.ADVICE:
            if lesson == 'boundary-validation':
                continue
            with self.subTest(lesson=lesson):
                self.create_evidence(lesson=lesson)
                self.accept(self.issue(lesson=lesson))
                advice = transfer.recommend(self.receiver, 'backend')
                self.assertIn(lesson + ': ' + transfer.ADVICE[lesson], advice)

    def test_cli_end_to_end_and_fail_closed_arguments(self):
        bundle = self.issue()
        bundle_path = self.root / 'bundle.json'
        bundle_path.write_text(failures.canonical(bundle), encoding='ascii')
        output = self.root / 'export.json'
        command = [sys.executable, '-B', '-m', 'evals.impact.transfer']
        exported = subprocess.run([*command, '--store', str(self.issuer), 'export', '--authorize',
                                   '--project', str(self.source), '--failure-store', str(self.failures),
                                   '--candidate', str(self.candidate), '--bundle', str(bundle_path),
                                   '--output', str(output)], cwd=ROOT, capture_output=True, timeout=10)
        self.assertEqual(exported.returncode, 0, exported.stderr.decode())
        imported = subprocess.run([*command, '--store', str(self.receiver), 'import', '--authorize',
                                   '--authorize-source', '--project', str(self.target), '--source-store',
                                   str(self.issuer), '--source-project', str(self.source), '--failure-store',
                                   str(self.failures), '--candidate', str(self.candidate), '--bundle', str(output)],
                                  cwd=ROOT, capture_output=True, timeout=10)
        self.assertEqual(imported.returncode, 0, imported.stderr.decode())
        recommended = subprocess.run([*command, '--store', str(self.receiver), 'recommend', '--lane', 'backend',
                                      '--project', str(self.target)],
                                     cwd=ROOT, capture_output=True, timeout=10)
        self.assertEqual(recommended.returncode, 0)
        self.assertIn('Validate untrusted inputs', json.loads(recommended.stdout)[0])
        for argv in (['--store', str(self.receiver), 'recommend'],
                     ['--store', str(self.receiver), 'recommend', '--lane', 'backend', '--command', 'echo']):
            with self.subTest(argv=argv), contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                transfer.main(argv)


if __name__ == '__main__':
    unittest.main()
