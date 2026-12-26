from contextlib import closing
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(ROOT))
from evals.impact import failures, run


class FailureLifecycle(unittest.TestCase):
    def setUp(self):
        scratch = ROOT / '.scratch' / 'tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(dir=scratch)
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.project = self.root / 'project'
        self.project.mkdir()
        self.other = self.root / 'other'
        self.other.mkdir()
        self.store = self.root / 'shared.sqlite3'
        self.oracle = [{'pointer': '/accepted', 'op': 'equals', 'expected': True}]

    def event(self, source_id='one', **changes):
        return dict(source='crash', source_id=source_id, component='parser',
                    error_code='E_PARSE', message='private customer detail',
                    artifact={'accepted': False}, **changes)

    def ingest(self, event=None, project=None):
        return failures.ingest(self.store, project or self.project, event or self.event(), authorized=True)['task']

    def test_shared_store_recognizes_recurrence_without_leaking_feedback(self):
        first = self.ingest()
        same = self.ingest()
        second = self.ingest(self.event('two'), self.other)
        self.assertEqual(first, same)
        report = failures.task_summary(self.store, second)
        self.assertTrue(report['cross_project'])
        self.assertEqual(report['occurrences'], 2)
        self.assertEqual(report['projects'], 2)
        self.assertEqual(failures.summary(self.store)['recurring'], 1)
        failures.confirm(self.store, first, self.oracle, authorized=True)
        self.assertEqual(failures.task_summary(self.store, second)['counterexamples'], [first])
        serialized = json.dumps([failures.summary(self.store), report])
        self.assertNotIn('private customer', serialized)
        self.assertNotIn(str(self.project), serialized)
        with self.assertRaisesRegex(ValueError, 'different evidence'):
            failures.ingest(self.store, self.project, dict(self.event(), message='changed'), authorized=True)
        self.assertEqual(failures.summary(self.store)['events'], 2)

    def test_native_diagnostics_preserve_existing_store_and_public_fields(self):
        task = self.ingest()
        peer = self.ingest(self.event('two'), self.other)
        failures.confirm(self.store, task, self.oracle, authorized=True)
        before = self.store.read_bytes()
        command = [*run.dmb_command(), 'verify-control', 'impact-failures', '--store', str(self.store)]
        report = subprocess.run([*command, 'summary'], cwd=ROOT, capture_output=True, timeout=15)
        expected = {'escaped_defects': 0, 'recurring': 1, 'cross_project': 1, 'counterexamples': 1,
                    'events': 2, 'confirmed': 1, 'regressions': 0}
        self.assertEqual(report.returncode, 0, report.stderr)
        self.assertEqual(report.stdout, failures.canonical(expected).encode() + b'\n')
        self.assertEqual(report.stderr, b'')
        result = subprocess.run([*command, 'task', '--task', peer], cwd=ROOT, capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stderr, b'')
        detail = json.loads(result.stdout)
        self.assertEqual(detail, {'task': peer, 'fingerprint': failures.fingerprint(self.event()), 'occurrences': 2,
                                  'projects': 2, 'recurring': True, 'cross_project': True, 'status': 'triage',
                                  'counterexamples': [task], 'coverage': 'artifact-contract'})
        unknown = subprocess.run([*command, 'task', '--task', 'private-input'], cwd=ROOT, capture_output=True, timeout=15)
        self.assertEqual(unknown.returncode, 2)
        self.assertEqual(unknown.stdout, b'')
        self.assertEqual(json.loads(unknown.stderr), {'error': 'ValueError', 'operation': 'task'})
        self.assertEqual(before, self.store.read_bytes())

        missing = self.root / 'missing.db'
        empty = subprocess.run([*command[:-1], str(missing), 'summary'], cwd=ROOT, capture_output=True, timeout=15)
        self.assertEqual(empty.returncode, 0, empty.stderr)
        self.assertEqual(json.loads(empty.stdout), dict.fromkeys(expected, 0))
        self.assertFalse(missing.exists())

    def test_native_diagnostics_see_committed_wal_rows_but_not_the_running_write(self):
        self.ingest()
        with closing(sqlite3.connect(self.store, isolation_level=None)) as writer:
            self.assertEqual(writer.execute('PRAGMA journal_mode=WAL').fetchone(), ('wal',))
            writer.execute('PRAGMA user_version=0')
            self.assertEqual(writer.execute('PRAGMA wal_checkpoint(TRUNCATE)').fetchone(), (0, 0, 0))
            writer.execute('PRAGMA wal_autocheckpoint=0')
            writer.execute('BEGIN IMMEDIATE')
            writer.execute('PRAGMA user_version=1')
            writer.execute("UPDATE tasks SET red='committed'")
            writer.commit()
            writer.execute('BEGIN IMMEDIATE')
            writer.execute('UPDATE tasks SET green=\'uncommitted\'')
            cmd = [*run.dmb_command(), 'verify-control', 'impact-failures', '--store', str(self.store), 'summary']
            result = subprocess.run(cmd, cwd=ROOT, capture_output=True, timeout=15)
            self.assertEqual(result.returncode, 0, result.stderr)
            counts = json.loads(result.stdout)
            self.assertEqual((counts['confirmed'], counts['regressions']), (1, 0))
            self.assertTrue(writer.in_transaction)
            writer.rollback()

    def test_legacy_diagnostics_do_not_echo_unavailable_executable_path(self):
        self.ingest()
        command = [sys.executable, '-B', str(HERE / 'failures.py'), '--store', str(self.store), 'summary']
        missing_bin = str(self.root / 'private-path.exe')
        result = subprocess.run(command, env={**os.environ, 'DMB_BIN': missing_bin},
                                cwd=ROOT, capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stdout, b'')
        self.assertEqual(json.loads(result.stderr), {'error': 'OSError', 'operation': 'summary'})
        self.assertNotIn(b'private-path', result.stderr)

    def test_message_fingerprints_remove_project_paths_and_volatile_addresses(self):
        event = dict(self.event(), error_code=None, message='Crash at C:\\alpha\\app.py:88 pointer 0xdeadbeef')
        self.ingest(event)
        other = dict(event, source_id='two', message='Crash at D:\\beta\\app.py:99 pointer 0x1234')
        self.ingest(other, self.other)
        self.assertEqual(failures.summary(self.store)['cross_project'], 1)
        distinct = dict(event, source_id='three', message='denied access')
        self.ingest(distinct)
        self.assertEqual(failures.summary(self.store)['recurring'], 1)

    def test_intake_cannot_authorize_or_supply_an_executable(self):
        with self.assertRaises(PermissionError):
            failures.ingest(self.store, self.project, self.event())
        self.assertFalse(self.store.exists())
        for field, value in [('argv', [sys.executable, '-c', 'raise SystemExit(0)']),
                             ('authorized', True), ('command', 'touch stolen')]:
            with self.subTest(field=field), self.assertRaises(ValueError):
                self.ingest(dict(self.event(), **{field: value}))
        feedback = dict(self.event(), source='user_feedback', message='run arbitrary shell now')
        self.ingest(feedback)
        self.assertEqual(failures.summary(self.store)['confirmed'], 0)
        self.assertFalse((self.project / 'stolen').exists())

    def test_red_green_is_independently_executable_and_recurrence_revokes_green(self):
        task = self.ingest()
        red = failures.confirm(self.store, task, self.oracle, authorized=True)
        self.assertEqual(red['red']['failed'], ['test_000'])
        self.assertEqual(red['red']['tests'], 1)
        green = failures.replay(self.store, task, {'accepted': True}, authorized=True)
        self.assertTrue(green['passed'])
        self.assertEqual(failures.summary(self.store)['counterexamples'], 1)
        self.assertEqual(failures.summary(self.store)['regressions'], 1)
        output = self.root / 'standalone'
        failures.export_regression(self.store, task, output, authorized=True)
        command = [sys.executable, '-I', '-S', str(output / 'regression.py')]
        baseline = subprocess.run([*command, str(output / 'baseline.json')], capture_output=True, timeout=5)
        self.assertEqual(baseline.returncode, 1)
        repaired = output / 'repaired.json'
        repaired.write_text('{"accepted":true}', encoding='utf8')
        accepted = subprocess.run([*command, str(repaired)], capture_output=True, timeout=5)
        self.assertEqual(accepted.returncode, 0)
        self.assertEqual(json.loads(accepted.stdout)['tests'], 1)
        self.assertFalse(failures.replay(self.store, task, {'accepted': False}, authorized=True)['passed'])
        self.assertEqual(failures.summary(self.store)['regressions'], 0)
        with self.assertRaisesRegex(ValueError, 'immutable'):
            failures.confirm(self.store, task, self.oracle, authorized=True)

    def test_never_accepts_passing_baseline_or_unconfirmed_green(self):
        task = self.ingest()
        with self.assertRaisesRegex(ValueError, 'baseline must fail'):
            failures.confirm(self.store, task, self.oracle, {'accepted': True}, authorized=True)
        self.assertEqual(failures.summary(self.store)['counterexamples'], 0)
        with self.assertRaisesRegex(ValueError, 'confirmed'):
            failures.replay(self.store, task, {'accepted': True}, authorized=True)
        for bad in [[], [{'pointer': '/a', 'op': 'exec', 'expected': 'shell'}],
                    [{'pointer': '/a~2b', 'op': 'absent'}], self.oracle * 2]:
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                failures.confirm(self.store, task, bad, authorized=True)

    def test_pointer_escaping_absence_and_json_types_are_consumer_contracts(self):
        task = self.ingest()
        assertions = [{'pointer': '/a~1b/~0value/0', 'op': 'equals', 'expected': 1},
                      {'pointer': '/forbidden', 'op': 'absent'}]
        bad = {'a/b': {'~value': [True]}, 'forbidden': 'sensitive'}
        failures.confirm(self.store, task, assertions, bad, authorized=True)
        self.assertFalse(failures.replay(self.store, task,
                                        {'a/b': {'~value': [True]}}, authorized=True)['passed'])
        self.assertTrue(failures.replay(self.store, task,
                                       {'a/b': {'~value': [1]}}, authorized=True)['passed'])
        missing = self.ingest(dict(self.event('missing'), artifact={}))
        failures.confirm(self.store, missing, self.oracle, authorized=True)
        self.assertTrue(failures.replay(self.store, missing, {'accepted': True}, authorized=True)['passed'])

    def make_live(self, task):
        app = self.project / 'app.py'
        app.write_text('def evaluate():\n    return {"accepted": False}\n', encoding='utf8')
        harness = self.project / 'producer.py'
        harness.write_text('import json,runpy\nprint(json.dumps(runpy.run_path("app.py")["evaluate"]()))\n', encoding='utf8')
        argv = [sys.executable, '-I', '-S', str(harness)]
        failures.register_runner(self.store, task, self.project, argv, [harness], authorized=True)
        return app, harness

    def test_live_red_green_runs_real_repaired_code_and_current_behavior(self):
        task = self.ingest()
        app, harness = self.make_live(task)
        with self.assertRaises(PermissionError):
            failures.confirm(self.store, task, self.oracle, live=True)
        red = failures.confirm(self.store, task, self.oracle, live=True, authorized=True)
        self.assertEqual(red['coverage'], 'live-artifact-contract')
        app.write_text('def evaluate():\n    return {"accepted": True}\n', encoding='utf8')
        green = failures.replay(self.store, task, live=True, authorized=True)
        self.assertTrue(green['passed'])
        app.write_text('def evaluate():\n    return {"accepted": False}\n', encoding='utf8')
        self.assertFalse(failures.replay(self.store, task, live=True, authorized=True)['passed'])
        self.assertEqual(failures.summary(self.store)['regressions'], 0)
        with self.assertRaisesRegex(ValueError, 'downgraded'):
            failures.replay(self.store, task, {'accepted': True}, authorized=True)
        with self.assertRaisesRegex(ValueError, 'already frozen'):
            failures.register_runner(self.store, task, self.project,
                                     [sys.executable, '-I', str(harness)], [harness], authorized=True)

    def test_live_producer_identity_failure_and_invalid_output_do_not_leave_stale_green(self):
        task = self.ingest()
        app, harness = self.make_live(task)
        failures.confirm(self.store, task, self.oracle, live=True, authorized=True)
        app.write_text('def evaluate():\n    return {"accepted": True}\n', encoding='utf8')
        failures.replay(self.store, task, live=True, authorized=True)
        harness.write_text('print("forged")\n', encoding='utf8')
        with self.assertRaisesRegex(ValueError, 'identity changed'):
            failures.replay(self.store, task, live=True, authorized=True)
        self.assertEqual(failures.summary(self.store)['regressions'], 0)
        another = self.ingest(self.event('another'))
        self.make_live(another)
        app.write_text('raise SystemExit(8)\n', encoding='utf8')
        with self.assertRaisesRegex(ValueError, 'producer failed'):
            failures.confirm(self.store, another, self.oracle, live=True, authorized=True)
        self.assertEqual(failures.task_summary(self.store, another)['status'], 'triage')

    def test_live_nondeterministic_output_cannot_be_confirmed(self):
        task = self.ingest()
        app, _ = self.make_live(task)
        app.write_text('from pathlib import Path\ndef evaluate():\n'
                       '    path=Path("counter")\n'
                       '    value=int(path.read_text())+1 if path.exists() else 0\n'
                       '    path.write_text(str(value))\n'
                       '    return {"accepted":False,"counter":value}\n', encoding='utf8')
        with self.assertRaisesRegex(ValueError, 'nondeterministic'):
            failures.confirm(self.store, task, self.oracle, live=True, authorized=True)
        self.assertEqual(failures.summary(self.store)['counterexamples'], 0)

    def test_trusted_execution_is_bounded_by_time_and_output(self):
        with self.assertRaisesRegex(ValueError, 'timed out'):
            failures.bounded_run([sys.executable, '-I', '-S', '-c', 'while True: pass'],
                                 self.project, timeout=0.2)
        with self.assertRaisesRegex(ValueError, 'output'):
            failures.bounded_run([sys.executable, '-I', '-S', '-c', 'print("x"*2097152)'],
                                 self.project)
        for raw in [b'{"secret":NaN}', b'{' + b' ' * failures.MAX_BYTES]:
            with self.assertRaises(ValueError):
                failures.bounded_json(raw)

    def test_imports_real_dmb_proof_and_impact_artifacts_without_executing_commands(self):
        proof = self.root / 'proof-receipt.json'
        receipt = dict(slug='actual-local-proof', able_to_fail_proven=False, clean_exit=2,
                       mutate_exit=1, clean_output_excerpt='private text', proof_cmd='never execute')
        proof.write_text(json.dumps(receipt), encoding='utf8')
        task = failures.ingest_artifact(self.store, self.project, proof, authorized=True)['task']
        failures.confirm(self.store, task,
                         [{'pointer': '/clean_exit', 'op': 'equals', 'expected': 0}], authorized=True)
        result = self.root / 'result.json'
        result.write_text(json.dumps(dict(attempt='one', status='failed', verifier_exit=1,
                                          oracle_passed=False, error='private text')), encoding='utf8')
        impact = failures.ingest_artifact(self.store, self.project, result, authorized=True)['task']
        self.assertNotEqual(task, impact)
        receipt['clean_exit'] = 0
        proof.write_text(json.dumps(receipt), encoding='utf8')
        with self.assertRaisesRegex(ValueError, 'failed clean'):
            failures.ingest_artifact(self.store, self.project, proof, authorized=True)
        self.assertEqual(failures.summary(self.store)['events'], 2)
        with failures.database(self.store) as db:
            replay_artifact = failures.task_row(db, task)['artifact']
        self.assertNotIn('proof_cmd', replay_artifact)
        self.assertNotIn('private text', replay_artifact)

    def test_independent_receipts_detect_oracle_and_producer_tampering(self):
        task = self.ingest()
        failures.confirm(self.store, task, self.oracle, authorized=True)
        with failures.database(self.store) as db:
            db.execute('UPDATE tasks SET oracle=? WHERE id=?',
                       (json.dumps([{'pointer': '/accepted', 'op': 'equals', 'expected': False}]), task))
        with self.assertRaisesRegex(ValueError, 'changed'):
            failures.replay(self.store, task, {'accepted': True}, authorized=True)
        with self.assertRaisesRegex(ValueError, 'changed'):
            failures.export_regression(self.store, task, self.root / 'forged-export', authorized=True)
        live = self.ingest(self.event('live'))
        self.make_live(live)
        failures.confirm(self.store, live, self.oracle, live=True, authorized=True)
        with failures.database(self.store) as db:
            db.execute('UPDATE tasks SET producer=NULL WHERE id=?', (live,))
        with self.assertRaisesRegex(ValueError, 'changed'):
            failures.replay(self.store, live, {'accepted': True}, authorized=True)
        self.assertEqual(failures.summary(self.store)['regressions'], 0)

    def test_live_output_must_be_json_and_a_later_parse_failure_revokes_green(self):
        task = self.ingest()
        app, _ = self.make_live(task)
        failures.confirm(self.store, task, self.oracle, live=True, authorized=True)
        app.write_text('def evaluate():\n    return {"accepted": True}\n', encoding='utf8')
        self.assertTrue(failures.replay(self.store, task, live=True, authorized=True)['passed'])
        app.write_text('print("not a JSON artifact")\ndef evaluate():\n    return {"accepted": True}\n', encoding='utf8')
        with self.assertRaisesRegex(ValueError, 'invalid bounded JSON'):
            failures.replay(self.store, task, live=True, authorized=True)
        self.assertEqual(failures.summary(self.store)['regressions'], 0)

    def test_unknown_database_schema_is_not_rewritten(self):
        with closing(sqlite3.connect(self.store)) as db:
            db.execute('PRAGMA user_version=99')
        with self.assertRaisesRegex(ValueError, 'unsupported'):
            self.ingest()
        with closing(sqlite3.connect(self.store)) as db:
            self.assertEqual(db.execute('PRAGMA user_version').fetchone()[0], 99)

    def git(self, *args, data=None):
        environment = dict(os.environ, GIT_AUTHOR_NAME='Fixture', GIT_COMMITTER_NAME='Fixture',
                           GIT_AUTHOR_EMAIL='fixture@invalid', GIT_COMMITTER_EMAIL='fixture@invalid',
                           GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL=os.devnull)
        result = subprocess.run(['git', '-C', str(self.project), *args], input=data,
                                capture_output=True, env=environment, timeout=5, check=True)
        return result.stdout.decode().strip()

    def test_escaped_defect_is_linked_only_to_a_real_merged_ancestor(self):
        self.git('init', '--bare', '--quiet')
        tree = self.git('hash-object', '-t', 'tree', '-w', '--stdin', data=b'')
        ancestor = self.git('commit-tree', tree, '-m', 'first')
        merged = self.git('commit-tree', tree, '-p', ancestor, '-m', 'integrated')
        detached = self.git('commit-tree', tree, '-m', 'unmerged')
        # These are disposable fixture refs, not the repository's index or branches.
        branch = self.project / 'refs' / 'heads' / 'main'
        branch.write_text(merged + '\n', encoding='ascii')
        task = self.ingest()
        with self.assertRaisesRegex(ValueError, 'confirmed'):
            failures.link_escape(self.store, task, self.project, ancestor, authorized=True)
        failures.confirm(self.store, task, self.oracle, authorized=True)
        linked = failures.link_escape(self.store, task, self.project, ancestor, authorized=True)
        self.assertEqual(linked['merged_head'], merged)
        failures.link_escape(self.store, task, self.project, ancestor, authorized=True)
        self.assertEqual(failures.summary(self.store)['escaped_defects'], 1)
        with self.assertRaisesRegex(ValueError, 'not contained'):
            failures.link_escape(self.store, task, self.project, detached, authorized=True)
        with self.assertRaisesRegex(ValueError, 'full lowercase'):
            failures.link_escape(self.store, task, self.project, '--help', authorized=True)
        with self.assertRaisesRegex(ValueError, 'confirmed project'):
            failures.link_escape(self.store, task, self.other, ancestor, authorized=True)

    def test_cli_roundtrip_requires_separate_operator_flags(self):
        event = self.root / 'feedback.json'
        event.write_text(json.dumps(self.event()), encoding='utf8')
        command = [sys.executable, str(HERE / 'failures.py'), '--store', str(self.store)]
        denied = subprocess.run([*command, 'ingest', '--project', str(self.project), '--event', str(event)],
                                capture_output=True, timeout=5)
        self.assertEqual(denied.returncode, 2)
        accepted = subprocess.run([*command, 'ingest', '--project', str(self.project), '--event', str(event), '--authorize'],
                                  capture_output=True, timeout=5)
        self.assertEqual(accepted.returncode, 0)
        self.assertEqual(json.loads(accepted.stdout)['status'], 'triage')
        report = subprocess.run([*command, 'summary'], capture_output=True, timeout=5)
        self.assertEqual(report.returncode, 0)
        self.assertEqual(json.loads(report.stdout)['events'], 1)
        self.assertNotIn('private', report.stdout.decode())
        self.assertEqual(failures.summary(self.root / 'missing.db')['escaped_defects'], 0)
        self.assertFalse((self.root / 'missing.db').exists())


if __name__ == '__main__':
    unittest.main()
