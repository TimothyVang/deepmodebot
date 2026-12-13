import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from evals.impact import pilot, run, strategy
from evals.impact.test_holdout import cases


def trial(model='provider/one', *, retire=False, seed=7):
    tasks = pilot.corpus(cases(6))
    settings = {'mode': 'agent', 'model': model, 'public_controls': False,
                'refs': {'baseline': 'a', 'candidate': 'a' if retire else 'b'},
                'retire_skill': 'optional' if retire else None}
    plan = pilot.manifest(tasks, seed, settings)
    identity = pilot.digest(plan)
    rows = [{**a, 'manifest': identity, 'models': [model], 'status': 'passed', 'wall_seconds': 2,
             'exit': 0, 'oracle_passed': True, 'contaminated': False,
             'tokens': 100 if a['arm'] == 'baseline' else 80} for a in plan['assignments']]
    return plan, tasks, rows, {}


def fail(rows, arm, names):
    for row in rows:
        if row['task'] in names and row['arm'] == arm:
            row.update(status='failed', oracle_passed=False)


class Strategy(unittest.TestCase):
    def test_rank_changes_by_lane_and_missing_attempts_do_not_win(self):
        a, b = trial(), trial('provider/two')
        fail(a[2], 'baseline', {'review-1'})
        fail(b[2], 'baseline', {'ui-2'})
        self.assertEqual(strategy.leaderboard([a, b], 'review', 'baseline')[0]['model'], 'provider/two')
        self.assertEqual(strategy.leaderboard([a, b], 'ui', 'baseline')[0]['model'], 'provider/one')
        b[2].remove(next(r for r in b[2] if r['arm'] == 'baseline' and r['task'] == 'review-0'))
        ranked = strategy.leaderboard([a, b], 'review', 'baseline')
        self.assertEqual(ranked[0]['model'], 'provider/one')
        self.assertFalse(ranked[1]['routable'])
        self.assertEqual(ranked[1]['statuses']['missing'], 1)
        for other in [a, trial('provider/two', seed=9), trial('provider/two', retire=True)]:
            with self.assertRaisesRegex(ValueError, 'same paired'):
                strategy.leaderboard([a, other], 'ui', 'baseline')

    def test_skill_omission_changes_actual_explicit_load_paths(self):
        snapshot = run.outcome.skill_snapshot('HEAD')
        retired = next(name for name in snapshot['skills'] if name != 'deepmodebot')
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / 'skills'
            flags = run.install_snapshot(path, snapshot, retired)
            self.assertIn('--no-skills', flags)
            self.assertFalse((path / retired).exists())
            self.assertIn(f'--skill={path / "deepmodebot"}', flags)
            self.assertTrue((path / 'deepmodebot/SKILL.md').is_file())

    def test_ablation_requires_real_savings_and_no_quality_loss(self):
        _, tasks, rows, _ = trial(retire=True)
        self.assertTrue(strategy.decision(tasks, rows, True, .05)['eligible'])
        fail(rows, 'candidate', ['bugfix-0'])
        self.assertFalse(strategy.decision(tasks, rows, True, .05)['eligible'])
        rows[0].pop('tokens')
        with self.assertRaisesRegex(ValueError, 'token'):
            strategy.decision(tasks, rows, True, .05)
        _, tasks, rows, _ = trial(retire=True)
        for row in rows:
            row['tokens'] = 100
        self.assertFalse(strategy.decision(tasks, rows, True, .05)['eligible'])

    def test_retirement_cannot_claim_savings_from_failed_work(self):
        _, tasks, rows, _ = trial(retire=True)
        for arm in pilot.ARMS:
            fail(rows, arm, list(tasks)[:-1])
        self.assertFalse(strategy.decision(tasks, rows, True, .05)['eligible'])

    def test_repetitions_are_not_independent_observations(self):
        _, tasks, rows, _ = trial()
        fail(rows, 'baseline', list(tasks)[:4])
        result = strategy.decision(tasks, rows, False, .05)
        self.assertEqual(result['one_sided_sign_p'], 1 / 16)
        self.assertFalse(result['eligible'])
        fail(rows, 'baseline', list(tasks)[:20])
        self.assertTrue(strategy.decision(tasks, rows, False, .05)['eligible'])
        fail(rows, 'candidate', ['workflow-1'])
        self.assertFalse(strategy.decision(tasks, rows, False, .05)['eligible'])
        for bad in (rows[1:], rows + rows[:1], [dict(rows[0], status='blocked'), *rows[1:]]):
            with self.assertRaises(ValueError):
                strategy.decision(tasks, bad, False, .05)
