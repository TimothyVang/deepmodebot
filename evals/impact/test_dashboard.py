import json
import os
import subprocess
import sys
import tempfile
import threading
import unittest
from http.client import HTTPConnection
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[1]))
from evals.impact import dashboard, pilot, run


class OperatorDashboard(unittest.TestCase):
    def setUp(self):
        scratch = run.ROOT / '.scratch/tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        self.tmp = tempfile.TemporaryDirectory(dir=scratch)
        self.previous = run.RUNS
        run.RUNS = Path(self.tmp.name)
        self.root = run.RUNS / 'operator-test'
        self.root.mkdir()
        cases = run.load(HERE / 'corpus.json')
        cases[0]['prompt'] = 'PRIVATE_PROMPT_SENTINEL'
        self.plan = pilot.manifest(pilot.corpus(cases), 7, {
            'mode': 'controls', 'private': 'SECRET_SETTING', 'precise': 1000000000000000.25,
            'large': 2**1024,
        })
        run.create(self.root / 'tasks.json', cases)
        run.create(self.root / 'plan.json', self.plan)
        run.create(self.root / 'digest.json', pilot.digest(self.plan))
        self.server = dashboard.make_server(['operator-test'], port=0)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join()
        run.RUNS = self.previous
        self.tmp.cleanup()

    def request(self, path, headers=None, method='GET'):
        connection = HTTPConnection('127.0.0.1', self.server.server_port, timeout=5)
        connection.request(method, path, headers=headers or {})
        response = connection.getresponse()
        result = response.status, dict(response.getheaders()), response.read()
        connection.close()
        return result

    def test_live_partial_report_refreshes_without_exposing_source(self):
        status, headers, body = self.request('/api/state')
        self.assertEqual(status, 200)
        state = json.loads(body)['runs'][0]
        self.assertEqual(state['status'], 'partial')
        self.assertFalse(state['report']['complete'])
        self.assertEqual(state['report']['arms']['baseline']['statuses'], {'missing': 90})
        self.assertNotIn(b'PRIVATE_PROMPT_SENTINEL', body)
        self.assertNotIn(b'SECRET_SETTING', body)
        self.assertEqual(headers['Cache-Control'], 'no-store')
        assignment = self.plan['assignments'][0]
        folder = self.root / assignment['attempt']
        folder.mkdir()
        started = {**assignment, 'manifest': pilot.digest(self.plan), 'started': 10}
        run.create(folder / 'started.json', started)
        state = json.loads(self.request('/api/state')[2])['runs'][0]
        self.assertEqual(state['report']['arms'][assignment['arm']]['statuses']['abandoned'], 1)
        run.create(folder / 'result.json', {**started, 'ended': 13, 'status': 'error' if assignment['trial'] != 3 else 'contaminated', 'wall_seconds': 3,
                                          'retries': 2, 'tool_calls': 4, 'cost': .25,
                                          'verification_seconds': .5, 'tokens': 10})
        state = json.loads(self.request('/api/state')[2])['runs'][0]
        arm = state['report']['arms'][assignment['arm']]
        self.assertEqual(arm['statuses']['error'], 1)
        self.assertEqual(arm['retries'], 2)
        self.assertIsNone(arm['cost_estimate'])
        self.assertEqual(arm['observed_cost'], .25)
        self.assertEqual(arm['observed_verification_seconds'], .5)
        self.assertEqual(arm['observed_tokens'], 10)
        self.assertIsNone(arm['verification_seconds'])
        self.assertIsNone(arm['tokens'])
        self.assertEqual(arm['pass_rate'], 0)

    def test_report_distinguishes_directory_casing_from_redirects(self):
        if os.name == 'nt':
            moved = self.root.with_name('renamed-run')
            self.root.rename(moved)
            moved.rename(self.root.with_name(self.root.name.upper()))
            self.assertEqual(json.loads(self.request('/api/state')[2])['runs'][0]['status'], 'partial')
        referent = self.root.with_name('referent')
        self.root.rename(referent)
        if os.name == 'nt':
            subprocess.run(['cmd.exe', '/d', '/c', 'mklink', '/J', str(self.root), str(referent)],
                           check=True, capture_output=True)
        else:
            self.root.symlink_to(referent, target_is_directory=True)
        try:
            state = json.loads(self.request('/api/state')[2])['runs'][0]
            self.assertEqual(state['status'], 'invalid')
            self.assertNotIn('report', state)
        finally:
            if os.name == 'nt':
                self.root.rmdir()
            else:
                self.root.unlink()

    def test_report_rejects_discovered_foreign_attempt(self):
        names = ['a999']
        if os.name == 'nt':
            names.append('A999')
        for name in names:
            with self.subTest(name=name):
                folder = self.root / name
                folder.mkdir()
                started = folder / 'started.json'
                run.create(started, {'attempt': name, 'manifest': pilot.digest(self.plan)})
                try:
                    state = json.loads(self.request('/api/state')[2])['runs'][0]
                    self.assertEqual(state['status'], 'invalid')
                    self.assertNotIn('report', state)
                finally:
                    started.unlink()
                    folder.rmdir()

    def test_tampering_replaces_previous_successful_snapshot_with_invalid(self):
        self.assertEqual(json.loads(self.request('/api/state')[2])['runs'][0]['status'], 'partial')
        (self.root / 'digest.json').write_text('"wrong"', encoding='utf8')
        state = json.loads(self.request('/api/state')[2])['runs'][0]
        self.assertEqual(state['status'], 'invalid')
        self.assertNotIn('report', state)
        self.assertNotIn(str(self.root), json.dumps(state))

    def test_local_surface_rejects_rebinding_traversal_and_writes(self):
        self.assertEqual(self.request('/api/state', {'Host': 'evil.example'})[0], 403)
        self.assertEqual(self.request('/api/state', {'Origin': 'https://evil.example'})[0], 403)
        self.assertEqual(self.request('/../run.py')[0], 404)
        self.assertEqual(self.request('/api/state', method='POST')[0], 405)
        for path in ['/', '/dashboard.css', '/dashboard.js']:
            status, headers, body = self.request(path)
            self.assertEqual(status, 200)
            self.assertTrue(body)
            self.assertIn("default-src 'self'", headers['Content-Security-Policy'])

    def test_failure_store_uses_real_aggregate_without_feedback(self):
        from evals.impact import failures
        store = Path(self.tmp.name) / 'failure.sqlite'
        for source_id in ('one', 'two'):
            failures.ingest(store, self.root, {
                'source': 'verification', 'source_id': source_id,
                'message': 'PRIVATE_FAILURE_SENTINEL', 'component': 'operator',
                'artifact': {'secret': 'PRIVATE_ARTIFACT_SENTINEL'},
            }, authorized=True)
        state = dashboard.snapshot(['operator-test'], store)
        self.assertEqual(state['failures'], {
            'status': 'available', 'escaped_defects': 0, 'recurring': 1, 'counterexamples': 0,
        })
        self.assertNotIn('PRIVATE_FAILURE_SENTINEL', json.dumps(state))
        self.assertNotIn('PRIVATE_ARTIFACT_SENTINEL', json.dumps(state))
        store.write_bytes(b'not sqlite')
        self.assertEqual(dashboard.snapshot(['operator-test'], store)['failures']['status'], 'unavailable')

    def test_measured_totals_and_complete_failure_are_not_success(self):
        for assignment in self.plan['assignments']:
            folder = self.root / assignment['attempt']
            folder.mkdir()
            started = {**assignment, 'manifest': pilot.digest(self.plan), 'started': 10}
            run.create(folder / 'started.json', started)
            run.create(folder / 'result.json', {
                **started, 'ended': 13, 'status': 'error' if assignment['trial'] != 3 else 'contaminated', 'wall_seconds': 3,
                'cost': .25, 'tokens': 10, 'verification_seconds': .5,
            })
        state = json.loads(self.request('/api/state')[2])['runs'][0]
        self.assertEqual(state['status'], 'complete')
        for arm in state['report']['arms'].values():
            self.assertEqual(arm['pass_rate'], 0)
            self.assertEqual(arm['statuses'], {'error': 60, 'contaminated': 30})
            self.assertEqual(arm['cost_estimate'], 22.5)
            self.assertEqual(arm['tokens'], 900)
            self.assertEqual(arm['verification_seconds'], 45)
            self.assertIsNone(arm['tokens_per_verified'])

    def test_unknown_run_does_not_hide_valid_run(self):
        state = dashboard.snapshot(['operator-test', 'missing-run'])
        self.assertEqual([r['status'] for r in state['runs']], ['partial', 'unavailable'])
        with self.assertRaises(ValueError):
            dashboard.make_server(['../escape'], port=0)


if __name__ == '__main__':
    unittest.main()
