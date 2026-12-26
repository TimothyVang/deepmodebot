import hashlib
import json
import subprocess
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
        snapshot = run.skill_snapshot('HEAD')
        retired = 'tournament'
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / 'skills'
            active = run.install_snapshot(path, snapshot, retired)
            self.assertNotIn(retired, active)
            self.assertFalse((path / retired).exists())
            self.assertIn('deepmodebot', active)
            self.assertTrue((path / 'deepmodebot/SKILL.md').is_file())

    def test_native_snapshot_preserves_pinned_tar_bytes(self):
        snapshot = run.skill_snapshot('HEAD')
        brand = json.loads(subprocess.check_output(['git', 'show', f'{snapshot["ref"]}:brand/brand.json'], cwd=run.ROOT))
        expected = subprocess.check_output(['git', 'archive', '--mtime=2000-01-01T00:00:00Z',
                                            f'{snapshot["ref"]}:plugins/{brand["slug"]}/skills'], cwd=run.ROOT)
        self.assertEqual(snapshot['archive'], expected)

    def test_native_delivery_binds_selection_and_refuses_overwrite(self):
        scratch = run.ROOT / '.scratch/tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as temp:
            root = Path(temp)
            work = root / '.scratch/impact/dispatch/delivery'
            skill = work / 'skills/example'
            skill.mkdir(parents=True)
            (skill / 'SKILL.md').write_text('Example skill.', encoding='utf8')
            repo = root / 'target'
            subprocess.run(['git', 'clone', '-q', '--shared', '--no-checkout', '--', str(run.ROOT), str(repo)], check=True)
            selection = {'model': 'maven-gpt/ri.language-model-service..language-model.gpt-6-2-sol',
                         'dry_run': True, 'lane': 'workflow', 'note': 'évidence', 'accounting_cap': 0.25}
            packet = {'repo': str(repo), 'selection_digest': pilot.digest(selection), 'model': selection['model'],
                      'dry_run': True, 'max_cost': 0.25, 'max_time': '30s', 'skills': ['example'], 'prompt': 'Inspect this task.'}
            path = work / 'selection.json'
            path.write_text(json.dumps({**selection, 'dry_run': False}), encoding='utf8')
            command = [*run.dmb_command(), 'verify-control', 'impact-delivery', '--root', str(root), 'delivery']
            changed = subprocess.run(command, input=json.dumps(packet), capture_output=True, encoding='utf8', timeout=20)
            self.assertEqual(changed.returncode, 2, changed.stdout)
            self.assertIn('selection changed', changed.stderr)
            self.assertFalse((work / 'delivery.json').exists())
            refused = subprocess.run([*command, '--allow-model-runs'], input=json.dumps(packet), capture_output=True,
                                     encoding='utf8', timeout=20)
            self.assertEqual(refused.returncode, 2, refused.stdout)
            self.assertIn('does not match explicit model-run permission', refused.stderr)
            path.write_text(json.dumps(selection), encoding='utf8')
            changed_cap = subprocess.run(command, input=json.dumps({**packet, 'max_cost': 1}),
                                         capture_output=True, encoding='utf8', timeout=20)
            self.assertEqual(changed_cap.returncode, 2, changed_cap.stdout)
            self.assertIn('selection changed', changed_cap.stderr)
            self.assertFalse((work / 'delivery.json').exists())
            delivered = subprocess.run(command, input=json.dumps(packet), capture_output=True, encoding='utf8', timeout=20)
            self.assertEqual(delivered.returncode, 0, delivered.stderr)
            self.assertEqual(json.loads(delivered.stdout), 0)
            raw = (work / 'delivery.json').read_bytes()
            plan = json.loads(raw)
            self.assertTrue(plan['dry_run'])
            self.assertEqual(plan['model'], selection['model'])
            self.assertEqual(plan['sandbox_tier'], 'worktree')
            self.assertTrue(plan['force_gates'])
            self.assertIn('--no-skills', plan['effective_extra_args'])
            self.assertIn(f'--skill={skill}', plan['effective_extra_args'])
            self.assertEqual(json.loads((work / 'outcome.json').read_bytes()),
                             {'exit': 0, 'selection': pilot.digest(selection), 'output': hashlib.sha256(raw).hexdigest()})
            reused = subprocess.run(command, input=json.dumps(packet), capture_output=True, encoding='utf8', timeout=20)
            self.assertEqual(reused.returncode, 2, reused.stdout)
            self.assertIn('evidence already exists', reused.stderr)
            self.assertEqual((work / 'delivery.json').read_bytes(), raw)

    def test_native_impact_attempt_rejects_missing_consent_or_reused_output(self):
        scratch = run.ROOT / '.scratch/tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as temp:
            root = Path(temp)
            evidence = root / 'events.jsonl'
            evidence.write_bytes(b'previous attempt\n')
            packet = {'model': 'maven-gpt/ri.language-model-service..language-model.gpt-6-2-sol',
                      'max_cost': 0.25, 'max_time': '30s', 'skills': ['example'], 'prompt': 'Inspect this task.'}
            command = [*run.dmb_command(), 'verify-control', 'impact-attempt', '--root', str(root), '.']
            denied = subprocess.run(command, input=json.dumps(packet), capture_output=True, encoding='utf8', timeout=20)
            self.assertEqual(denied.returncode, 2, denied.stdout)
            self.assertIn('--allow-model-runs', denied.stderr)
            reused = subprocess.run([*command, '--allow-model-runs'], input=json.dumps(packet), capture_output=True,
                                    encoding='utf8', timeout=20)
            self.assertEqual(reused.returncode, 2, reused.stdout)
            self.assertIn('evidence already exists', reused.stderr)
            self.assertEqual(evidence.read_bytes(), b'previous attempt\n')
            self.assertFalse((root / 'command.json').exists())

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
