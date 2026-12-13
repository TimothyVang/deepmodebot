import json
import sys
import tempfile
import unittest
from collections import Counter
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[1]))
from evals.impact import pilot, run


class ImpactPilot(unittest.TestCase):
    def setUp(self):
        self.cases = run.load(HERE / 'corpus.json')
        self.tasks = pilot.corpus(self.cases)
        self.plan = pilot.manifest(self.tasks, 8, {'mode': 'agent', 'model': 'p/agent'})
        self.digest = pilot.digest(self.plan)
        self.rows = [{**a, 'manifest': self.digest, 'wall_seconds': 2, 'started': 10, 'ended': 12,
                      'models': ['p/agent'], 'status': 'passed', 'exit': 0, 'oracle_passed': True,
                      'contaminated': False} for a in self.plan['assignments']]

    def test_pairs_are_complete_randomized_and_bound_to_runtime_and_oracle(self):
        pairs = Counter((a['task'], a['trial'], a['arm']) for a in self.plan['assignments'])
        self.assertEqual(pairs, Counter((task, i, arm) for task in self.tasks for i in (1, 2, 3)
                                        for arm in ('baseline', 'candidate')))
        self.assertNotEqual(self.plan['assignments'], pilot.assignments(self.tasks, 42))
        self.assertEqual({c['arm'] for c in self.rows[::2]}, set(pilot.ARMS))
        pilot.validate_plan(self.plan, self.tasks, self.digest)
        with self.assertRaises(ValueError):
            pilot.validate_plan({**self.plan, 'settings': {'model': 'other'}}, self.tasks, self.digest)
        self.cases[0]['oracle'] += '\n// changed'
        with self.assertRaises(ValueError):
            pilot.validate_plan(self.plan, self.tasks, self.digest)

    def test_rejects_overlap_traversal_and_unbalanced_lanes(self):
        for case in [dict(self.cases[0], id='renamed'), dict(self.cases[0], prompt='different')]:
            with self.assertRaisesRegex(ValueError, 'overlap'):
                pilot.corpus(self.cases, [case])
        with self.assertRaisesRegex(ValueError, 'six'):
            pilot.corpus(self.cases[:-1])
        self.cases[0]['files']['../escape'] = 'wrong'
        with self.assertRaisesRegex(ValueError, 'unsafe'):
            pilot.corpus(self.cases)

    def test_missing_or_abandoned_attempts_are_not_dropped(self):
        self.rows[0]['status'] = 'abandoned'
        summary = pilot.summarize(self.plan, self.rows[:-2], {})
        self.assertFalse(summary['complete'])
        self.assertIsNone(summary['paired'])
        arm = summary['arms'][self.rows[0]['arm']]
        self.assertEqual(arm['statuses'], {'passed': 88, 'abandoned': 1, 'missing': 1})
        self.assertEqual(arm['pass_rate'], 88/90)
        self.assertIsNone(arm['accepted_per_worker_hour'])
        self.assertIsNone(arm['effort']['accepted_per_operator_hour'])

    def test_task_level_reliability_and_measured_operator_work(self):
        notes = {}
        for row in self.rows:
            notes[row['attempt']] = dict(active_seconds=10, review_seconds=20, rework_seconds=10,
                                          correction_turns=1, interventions=2)
            if row['arm'] == 'baseline' and row['trial'] == 2:
                row.update(status='error', exit=9, wall_seconds=8, ended=18, retries=2)
        report = pilot.summarize(self.plan, self.rows, notes)
        base = report['arms']['baseline']
        self.assertEqual(base['first_run'], 1)
        self.assertEqual(base['all_three'], 0)
        self.assertEqual(base['p95_seconds'], 8)
        self.assertEqual(base['worker_seconds'], 360)
        self.assertEqual(base['accepted_per_worker_hour'], 600)
        self.assertEqual(base['effort']['accepted_per_operator_hour'], 60)
        self.assertEqual(base['effort']['correction_turns'], 90)
        self.assertEqual(base['retries'], 60)
        self.assertEqual(report['elapsed_seconds'], 8)
        self.assertEqual(report['paired']['task_bootstrap_95'], [1/3, 1/3])
        notes[self.rows[0]['attempt']]['active_seconds'] = -1
        with self.assertRaisesRegex(ValueError, 'active_seconds'):
            pilot.summarize(self.plan, self.rows, notes)

    def test_tainted_misbound_and_duplicate_results_never_pass(self):
        for change in [dict(oracle_passed=False), dict(contaminated=True), dict(exit=1), dict(models=['other']),
                       dict(arm='foreign'), dict(wall_seconds=float('nan')), dict(manifest='stale')]:
            with self.subTest(change=change), self.assertRaises(ValueError):
                pilot.summarize(self.plan, [{**self.rows[0], **change}], {})
        with self.assertRaisesRegex(ValueError, 'duplicate'):
            pilot.summarize(self.plan, self.rows + [self.rows[0]], {})

    def test_saved_tap_is_regraded_not_trusted(self):
        root = run.ROOT / '.scratch/tmp'
        root.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            row = self.rows[0]
            folder = Path(tmp) / row['attempt']
            folder.mkdir()
            run.create(folder / 'started.json', {'attempt': row['attempt']})
            self.assertEqual(run.read_attempt(folder, self.tasks)['status'], 'abandoned')
            tap = 'TAP version 13\n1..0\n'
            (folder / 'verification.tap').write_text(tap, encoding='utf8')
            run.create(folder / 'result.json', {**row, 'tap_sha256': pilot.digest(tap), 'verifier_exit': 0})
            with self.assertRaisesRegex(ValueError, 'altered verifier'):
                run.read_attempt(folder, self.tasks)

    def test_real_tap_identity_and_skip_handling(self):
        case = {'oracle': "test('keep', fn);\ntest('fix', fn);"}
        tap = 'TAP version 13\nok 1 - keep\nok 2 - fix\n1..2\n'
        self.assertTrue(run.grade_tap(tap, 0, case)['oracle_passed'])
        for value in ['other', 'keep', 'fix # SKIP', 'fix # TODO']:
            self.assertFalse(run.grade_tap(tap.replace('fix', value), 0, case)['oracle_passed'])
        self.assertFalse(run.grade_tap(tap, 1, case)['oracle_passed'])

    def test_preflight_rejects_bad_controls_before_agent_dispatch(self):
        case = self.cases[0]
        keep = case['id'] + ' preserves existing behavior'
        fix = case['id'] + ' meets requested behavior'
        good = f'TAP version 13\nok 1 - {keep}\nok 2 - {fix}\n1..2\n'
        broken = good.replace(f'ok 2 - {fix}', f'not ok 2 - {fix}')
        run.control_verdict(case, (1, broken), (0, good))
        for original, reference in [
            ((0, good), (0, good)), ((1, broken), (1, broken)),
            ((1, broken.replace('ok 1', 'not ok 1')), (0, good)),
            ((1, broken.replace(keep, 'other')), (0, good)),
            ((1, broken.replace(fix, fix + ' # SKIP')), (0, good)),
            ((124, broken), (0, good)), ((1, broken.replace('1..2', '1..3')), (0, good)),
        ]:
            with self.subTest(original=original, reference=reference), self.assertRaises(ValueError):
                run.control_verdict(case, original, reference)
        with self.assertRaises(ValueError):
            run.control_verdict({**case, 'oracle': case['oracle'].replace(keep, 'other')},
                                (1, broken), (0, good))
        root = run.ROOT / '.scratch/tmp'
        root.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=root) as tmp, patch.object(run, 'RUNS', Path(tmp)):
            folder = Path(tmp) / 'test'
            folder.mkdir()
            plan = pilot.manifest(self.tasks, 8, {'mode': 'agent', 'image': 'unverified-tag'})
            run.create(folder / 'plan.json', plan)
            run.create(folder / 'digest.json', pilot.digest(plan))
            run.create(folder / 'tasks.json', self.cases)
            with self.assertRaisesRegex(ValueError, 'preflight failed'):
                run.run_plan(SimpleNamespace(id='test', allow_model_runs=True, limit=1))
            self.assertFalse(any(folder.glob('a[0-9]*')))
            summary = run.load(next(folder.glob('preflight/*/summary.json')))
            self.assertEqual(set(summary['tasks']), set(self.tasks))
            self.assertTrue(all(row['status'] == 'failed' for row in summary['tasks'].values()))

    def test_control_inputs_are_byte_identical_across_hosts(self):
        root = run.ROOT / '.scratch/tmp'
        root.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            files = {'source.mjs': 'const label = "café";\n', 'nested/crlf.mjs': 'let n = 3;\r\n'}
            run.materialize(Path(tmp), files)
            for name, source in files.items():
                self.assertEqual((Path(tmp) / name).read_bytes(), source.encode('utf8'))

    def test_sandbox_preflight_and_rejection(self):
        root = run.ROOT / '.scratch/tmp'
        root.mkdir(parents=True, exist_ok=True)
        case = self.cases[0]
        image = run.replay.local_image('node:24-slim')
        plan = {'assignments': [{'task': case['id']}], 'settings': {'image': image}}
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            evidence = run.preflight(Path(tmp), plan, {case['id']: case})
            summary = run.load(Path(evidence['evidence']) / 'summary.json')
            self.assertEqual(summary['tasks'][case['id']]['status'], 'passed')
            self.assertGreaterEqual(summary['wall_seconds'], 0)
            green = {**case, 'files': case['reference']}
            with self.assertRaisesRegex(ValueError, 'preflight failed'):
                run.preflight(Path(tmp), plan, {case['id']: green})

    def test_tool_denials_and_helper_retries_are_counted(self):
        root = run.ROOT / '.scratch/tmp'
        root.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            folder = Path(tmp)
            helper = folder / 'sessions' / 'helper'
            helper.mkdir(parents=True)
            (folder / 'events.jsonl').write_text(json.dumps({'type': 'tool_denied'}), encoding='utf8')
            (helper / 'log.jsonl').write_text(json.dumps({'type': 'auto_retry_start'}), encoding='utf8')
            self.assertEqual(run.friction(folder), {'retries': 1, 'tool_denials': 1, 'tokens': None})
            event = {'type': 'message_end', 'message': {'role': 'assistant', 'usage': {'totalTokens': 70}}}
            (folder / 'events.jsonl').write_text(json.dumps(event), encoding='utf8')
            event['message']['usage'] = {'input': 10, 'output': 5, 'cacheRead': 20}
            (helper / 'log.jsonl').write_text(json.dumps(event), encoding='utf8')
            self.assertEqual(run.friction(folder)['tokens'], 105)
            event['message']['usage'] = {}
            (helper / 'log.jsonl').write_text(json.dumps(event), encoding='utf8')
            self.assertIsNone(run.friction(folder)['tokens'])

    def test_failures_cost_tokens_and_corrections_missing_is_not_zero(self):
        rows = [row for row in self.rows if row['arm'] == 'baseline']
        for row in rows:
            row.update(tokens=200, verification_seconds=0.5)
        rows[0]['status'] = 'failed'
        notes = {r['attempt']: dict.fromkeys(pilot.EFFORT, 1) for r in rows}
        arm = pilot.arm_summary(rows, notes)
        self.assertEqual(arm['tokens_per_verified'], 18000/89)
        self.assertEqual(arm['effort']['corrections_per_verified'], 90/89)
        self.assertEqual(arm['verification_seconds'], 45)
        del notes[rows[0]['attempt']]
        del rows[0]['tokens']
        arm = pilot.arm_summary(rows, notes)
        self.assertIsNone(arm['tokens_per_verified'])
        self.assertIsNone(arm['effort']['corrections_per_verified'])
        rows[0]['tokens'] = -1
        with self.assertRaisesRegex(ValueError, 'tokens'):
            pilot.arm_summary(rows, notes)
