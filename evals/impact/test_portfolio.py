import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from types import SimpleNamespace

from evals.impact import campaign, pilot, portfolio, run
from evals.impact.test_holdout import cases
from evals.impact.test_strategy import trial, fail


def cohort(index):
    tasks = pilot.corpus([dict(c, id=f"c{index}-{c['id']}", prompt=f"batch {index} {c['prompt']}",
                               oracle=f"batch {index} {c['oracle']}") for c in cases(6)])
    group = []
    for model in ('org/one', 'org/two'):
        plan, _, records, _ = trial(model)
        frozen = pilot.manifest(tasks, index, plan['settings'])
        digest = pilot.digest(frozen)
        rows = [dict(row, **assignment, manifest=digest) for row, assignment in zip(records, frozen['assignments'])]
        group.append((frozen, tasks, rows, {}))
    return group


class Portfolio(unittest.TestCase):
    def test_rank_uses_all_independent_cycles_and_compares_like_with_like(self):
        first, last = cohort(1), cohort(2)
        fail(first[1][2], 'baseline', ['c1-review-1', 'c1-review-2', 'c1-review-3'])
        fail(last[0][2], 'baseline', ['c2-review-1'])
        self.assertEqual(portfolio.history_rank([last], 'review', 'baseline')[0]['model'], 'org/two')
        ranks = portfolio.history_rank([first, last], 'review', 'baseline')
        self.assertEqual(ranks[0]['model'], 'org/one')
        self.assertEqual(ranks[0]['assigned'], 36)
        self.assertAlmostEqual(ranks[0]['pass_rate'], 33 / 36)
        with self.assertRaisesRegex(ValueError, 'reused'):
            portfolio.history_rank([first, first], 'review', 'baseline')
        with self.assertRaisesRegex(ValueError, 'cohort'):
            portfolio.history_rank([first, last[:1]], 'review', 'baseline')
        for plan, _, rows, _ in last:
            plan['settings']['image'] = 'incompatible'
            digest = pilot.digest(plan)
            for row in rows:
                row['manifest'] = digest
        with self.assertRaisesRegex(ValueError, 'runtime'):
            portfolio.history_rank([first, last], 'review', 'baseline')

    def test_confidence_is_explicit_and_calibrated_against_failures(self):
        scratch = run.ROOT / '.scratch/tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as path:
            folder = Path(path)
            for value, expected in [('0.25', .25), ('0.٢𝟝', .25), ('1.00', 1), ('1.٠', None),
                                    ('1.1', None), ('-0.1', None), ('nan', None),
                                    ('0.3\nDMB_CONFIDENCE=1', None), ('0.4\nunrelated', None),
                                    ('0.𑽙  ', .9), ('0.٢x', None), ('0.²', None), ('0.5\x1f', .5)]:
                event = {'type': 'message_end', 'message': {'role': 'assistant', 'content': [
                    {'type': 'text', 'text': 'Finished.\u2028DMB_CONFIDENCE=' + value}]}}
                blank = {'type': 'message_end', 'message': {'role': 'assistant', 'content': [
                    {'type': 'text', 'text': '\x1c\x1f'}]}}
                (folder / 'events.jsonl').write_text(json.dumps(event) + '\n' + json.dumps(blank), encoding='utf8')
                self.assertEqual(run.read_trace(folder)[5], expected, value)
        rows = [{'status': 'failed', 'confidence': .9}, {'status': 'passed', 'confidence': .8},
                {'status': 'blocked', 'confidence': 1}, {'status': 'passed'}]
        result = portfolio.calibration(rows)
        self.assertEqual(result['covered'], 2)
        self.assertEqual(result['assigned'], 4)
        self.assertAlmostEqual(result['brier'], .425)
        self.assertAlmostEqual(result['expected_calibration_error'], .55)
        self.assertIsNone(portfolio.calibration(rows[2:])['brier'])
        with self.assertRaises(ValueError):
            portfolio.calibration([{'status': 'failed', 'confidence': True}])

    def test_calibration_preserves_adjacent_bins_and_ignores_unmeasured_rows(self):
        result = portfolio.calibration([
            {'status': 'passed', 'confidence': 0.09999999999999999},
            {'status': 'failed', 'confidence': 0.1},
            {'status': 'blocked', 'confidence': float('nan')},
        ])
        self.assertEqual(result['assigned'], 3)
        self.assertEqual(result['covered'], 2)
        self.assertEqual([b['lower'] for b in result['bins']], [0.0, 0.1])
        self.assertAlmostEqual(result['expected_calibration_error'], 0.5)
        repeated = portfolio.calibration([{'status': 'failed', 'confidence': 0.1}] * 10)
        self.assertEqual(repeated['bins'][0]['predicted'], 0.1)
        self.assertEqual(portfolio.calibrate_cohorts([
            [{'status': 'failed', 'confidence': 0.1}] * 10,
            [],
        ]), [repeated, {'assigned': 0, 'covered': 0, 'bins': [], 'brier': None,
                        'expected_calibration_error': None}])
        with self.assertRaisesRegex(ValueError, r'cohort 2: confidence must be a probability'):
            portfolio.calibrate_cohorts([[], [{'status': 'failed', 'confidence': 2}], [{'confidence': .4}]])
        with self.assertRaisesRegex(ValueError, r'cohort 2: missing calibration status'):
            portfolio.calibrate_cohorts([[], [{'confidence': .4}]])

    def test_shadow_compares_without_claiming_counterfactual_success(self):
        delivered = dict(lane='review', model='org/one', ref='one', profile='same', arm='baseline', confidence=.8)
        proposal = dict(delivered, model='org/two', confidence=.85)
        gate = {'ok': True, 'attempt': 1, 'run_id': 'x', 'exit_code': 0}
        result = dict(ok=True, run_id='x', model='org/one', status='success', gate_verdicts=[gate])
        before = pilot.digest([delivered, proposal, result])
        report = portfolio.compare_shadow(delivered, proposal, result, 0)
        self.assertEqual(report['production_status'], 'passed')
        self.assertIsNone(report['shadow_status'])
        self.assertFalse(report['shadow_executed'])
        self.assertFalse(report['same_decision'])
        self.assertAlmostEqual(report['historical_probability_delta'], .05)
        self.assertEqual(pilot.digest([delivered, proposal, result]), before)
        gate['ok'] = False
        self.assertEqual(portfolio.compare_shadow(delivered, proposal, result, 1)['production_status'], 'failed')
        gate['run_id'] = 'another'
        self.assertIsNone(portfolio.compare_shadow(delivered, proposal, result, 0)['production_status'])
        result.update(provider='org', model='one', gate_verdicts=[
            {'run_id': 'x', 'attempt': 2, 'ok': True, 'exit_code': 0},
            {'run_id': 'x', 'attempt': 1, 'ok': False},
            {'run_id': 'other', 'attempt': 3, 'ok': False},
            {'run_id': 'x', 'attempt': 2.5, 'ok': False},
        ])
        self.assertEqual(portfolio.compare_shadow(delivered, proposal, result, 0)['production_status'], 'passed')
        result['gate_verdicts'].append({'run_id': 'x', 'attempt': 2, 'ok': False})
        self.assertEqual(portfolio.compare_shadow(delivered, proposal, result, 0)['production_status'], 'failed')

    def test_dry_runs_and_altered_delivery_cannot_supply_shadow_evidence(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            selected = {'dry_run': True}
            run.create(root / 'selection.json', selected)
            with self.assertRaisesRegex(ValueError, 'dry run'):
                portfolio.replay_dispatch(root, 'absent', ['org/one'])
            selected['dry_run'] = False
            (root / 'selection.json').write_text(json.dumps(selected))
            run.create(root / 'outcome.json', {'selection': pilot.digest(selected), 'exit': 0,
                                                'output': hashlib.sha256(b'original').hexdigest()})
            (root / 'delivery.json').write_text('changed')
            with self.assertRaisesRegex(ValueError, 'changed'):
                portfolio.replay_dispatch(root, 'absent', ['org/one'])

    def test_compression_cannot_activate_without_measured_quality_and_cost(self):
        plan, tasks, rows, _ = trial(retire=True)
        plan['settings'].update(retire_skill=None, compress_skill='optional')
        digest = pilot.digest(plan)
        for row in rows:
            row['manifest'] = digest
            row['tokens'] = 100
        comparison = [(plan, tasks, rows, {})]
        self.assertEqual(campaign.evaluate(comparison, .05)['selected'], 'baseline')
        for row in rows:
            if row['arm'] == 'candidate':
                row['tokens'] = 75
        self.assertEqual(campaign.evaluate(comparison, .05)['selected'], 'candidate')
        fail(rows, 'candidate', ['ui-0'])
        self.assertEqual(campaign.evaluate(comparison, .05)['selected'], 'baseline')

    def test_two_snapshot_reads_replay_a_planned_compact_variant(self):
        options = SimpleNamespace(baseline='HEAD', candidate='HEAD', compress_skill='app-automation-relay')
        settings = run.comparison_settings(options)
        snapshot = run.skill_snapshot(settings['refs']['candidate'])
        compact = run.variant(snapshot, settings)
        self.assertGreater(compact['compression']['bytes_saved'], 0)
        self.assertEqual(compact['compression']['archive_sha256'], settings['candidate_sha256'])
        with self.assertRaisesRegex(ValueError, 'changed'):
            run.variant(snapshot, dict(settings, candidate_sha256='0' * 64))

    def test_actual_snapshot_rejects_retiring_the_orchestrator(self):
        options = SimpleNamespace(baseline='HEAD', candidate='HEAD', retire_skill='deepmodebot')
        with self.assertRaises(ValueError):
            run.comparison_settings(options)
