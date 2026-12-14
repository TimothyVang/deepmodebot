import copy
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[1]))
from evals.impact import fuzz


class WorkflowFuzz(unittest.TestCase):
    def test_worker_environment_prepends_repo_local_dependencies_and_preserves_pythonpath(self):
        scratch = fuzz.ROOT / '.scratch' / 'tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as directory:
            root = Path(directory)
            dependency_path = root / '.scratch' / 'fuzz-python'
            dependency_path.mkdir(parents=True)
            folder = root / 'worker'
            with patch.object(fuzz, 'ROOT', root), patch.dict(
                    os.environ, {'PYTHONPATH': 'inherited-path'}, clear=True):
                environment = fuzz._worker_environment(folder)
        self.assertEqual(environment['PYTHONPATH'].split(os.pathsep),
                         [str(dependency_path), 'inherited-path'])
        self.assertEqual(environment['TMP'], str(folder))
        self.assertEqual(environment['TEMP'], str(folder))
        self.assertEqual(environment['TMPDIR'], str(folder))
        self.assertEqual(environment['PYTHONDONTWRITEBYTECODE'], '1')

    def test_seed_reproduces_workflow_and_covers_mutations(self):
        plan = fuzz.generate(17, 120)
        self.assertEqual(plan, fuzz.generate(17, 120))
        self.assertNotEqual(plan, fuzz.generate(18, 120))
        self.assertEqual({a['op'] for a in plan['actions']}, {'add', 'toggle', 'delete', 'undo', 'clear'})
        fuzz.validate_plan(plan)

    def test_only_opted_in_disposable_targets_can_launch(self):
        plan = fuzz.generate(2, 1)
        with self.assertRaisesRegex(ValueError, 'opt-in'):
            fuzz.run('browser', plan)
        for target in ('https://example.com', 'cdp', 'user-profile'):
            with self.assertRaisesRegex(ValueError, 'bundled disposable'):
                fuzz.run(target, plan, opt_in=True)
        for timeout in (0, -1, float('nan'), float('inf'), True):
            with self.assertRaisesRegex(ValueError, 'timeouts'):
                fuzz.run('desktop', plan, opt_in=True, timeout=timeout)

    def test_replay_rejects_targets_and_invalid_state_transitions(self):
        for actions in ([{'op': []}],
                        [{'op': 'navigate', 'url': 'https://example.com'}],
                        [{'op': 'delete', 'index': 0}],
                        [{'op': 'clear', 'target': 'user'}],
                        [{'op': 'add', 'text': 'x' * 257}],
                        [{'op': 'add', 'text': '\x00'}]):
            with self.subTest(actions=actions), self.assertRaises(ValueError):
                fuzz.validate_plan({'schema': 1, 'seed': 0, 'actions': actions})

    def test_invariants_detect_wrong_rendered_count_and_undo(self):
        expected = {'tasks': [['task', False]], 'count': 1, 'undo': True, 'input': ''}
        with self.assertRaisesRegex(AssertionError, 'visible workflow invariant'):
            fuzz.check_observation(expected, dict(expected, count=0))
        with self.assertRaises(AssertionError):
            fuzz.check_observation(expected, dict(expected, undo=False))

    def test_real_browser_and_native_desktop_observe_identical_workflows(self):
        actions = [
            {'op': 'undo'}, {'op': 'add', 'text': '  '},
            {'op': 'add', 'text': '  café 日本語  '},
            {'op': 'add', 'text': '<img src=x onerror=alert(1)>'},
            {'op': 'toggle', 'index': 0}, {'op': 'delete', 'index': 1},
            {'op': 'undo'}, {'op': 'clear'}, {'op': 'undo'},
        ]
        edge_plan = {'schema': 1, 'seed': 91, 'actions': actions}
        reports = []
        for target in fuzz.TARGETS:
            with self.subTest(target=target):
                report = fuzz.run(target, edge_plan, opt_in=True, timeout=20)
                self.assertEqual(report['status'], 'passed', report)
                final = [e['observed'] for e in report['events'] if e['event'] == 'observed'][-1]
                self.assertEqual(final, {'tasks': [['café 日本語', True],
                                                 ['<img src=x onerror=alert(1)>', False]],
                                         'count': 2, 'undo': True, 'input': ''})
                reports.append(final)
                seeded = fuzz.run(target, fuzz.generate(17, 60), opt_in=True, timeout=20)
                self.assertEqual(seeded['status'], 'passed', seeded)
        self.assertEqual(reports[0], reports[1])

    def test_timeout_is_failed_and_retains_replayable_attempt(self):
        report = fuzz.run('desktop', fuzz.generate(17, 100), opt_in=True, timeout=0.001)
        self.assertEqual(report['status'], 'timeout')
        self.assertNotEqual(report['exit_code'], 0)
        self.assertEqual(report['plan'], fuzz.generate(17, 100))
        fuzz.validate_plan(report['replay'])
        rerun = fuzz.run('desktop', report['replay'], opt_in=True, timeout=10)
        self.assertEqual(rerun['status'], 'passed', rerun)

    def test_operator_subjects_pin_identity_and_replay_real_invariant_failures(self):
        sources = {
            'browser': ('counter.html', '''<!doctype html><meta charset="utf-8">
<output id="count">0</output><button id="increment">Increment</button>
<script>document.querySelector('#increment').onclick = () => {
const count = document.querySelector('#count');
count.textContent = String(Number(count.textContent) + 1);
};</script>'''),
            'desktop': ('counter.py', '''import tkinter as tk
def create_app():
    root = tk.Tk()
    root.withdraw()
    count = tk.Label(root, name='count', text='0')
    count.pack()
    def increment():
        count.config(text=str(int(count.cget('text')) + 1))
    tk.Button(root, name='increment', text='Increment', command=increment).pack()
    return root
'''),
        }
        scratch = fuzz.ROOT / '.scratch' / 'tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as directory:
            for target, (filename, source) in sources.items():
                with self.subTest(target=target):
                    entry = Path(directory) / filename
                    entry.write_text(source, encoding='utf8')
                    locator = '#count' if target == 'browser' else '.count'
                    subject = {
                        'schema': 1, 'id': 'operator-counter', 'target': target,
                        'entry': str(entry.resolve()),
                        'sha256': hashlib.sha256(entry.read_bytes()).hexdigest(),
                        'operations': [{'name': 'increment',
                                        'action': 'click' if target == 'browser' else 'invoke',
                                        'locator': '#increment' if target == 'browser' else '.increment',
                                        'after': [{'locator': locator, 'property': 'text', 'min': 1}]}],
                        'invariants': [{'locator': locator, 'property': 'text', 'min': 0, 'max': 2}],
                    }
                    plan = fuzz.generate_subject(71, 5, subject)
                    self.assertEqual(plan, fuzz.generate_subject(71, 5, subject))
                    if target == 'desktop':
                        with self.assertRaisesRegex(ValueError, 'trust-desktop-entrypoint'):
                            fuzz.run(target, plan, opt_in=True)
                    passed = fuzz.run(target, dict(plan, actions=plan['actions'][:2]),
                                      opt_in=True, trust_desktop=True, timeout=15)
                    self.assertEqual(passed['status'], 'passed', passed)
                    failed = fuzz.run(target, plan, opt_in=True, trust_desktop=True, timeout=15)
                    self.assertEqual(failed['status'], 'failed', failed)
                    self.assertIn('subject invariant violated', failed['events'][-1]['error'])
                    self.assertEqual(failed['replay']['actions'], [{'op': 'increment'}] * 3)
                    self.assertEqual(failed['subject_identity']['entry_sha256'], subject['sha256'])
                    observed = [e for e in failed['events'] if e['event'] == 'subject-observed'][-1]
                    self.assertEqual(observed['observed'], ['3', '3'])
                    replayed = fuzz.run(target, failed['replay'], opt_in=True,
                                        trust_desktop=True, timeout=15)
                    self.assertEqual(replayed['status'], 'failed', replayed)
                    self.assertEqual(replayed['replay'], failed['replay'])
                    entry.write_text(source + '\n', encoding='utf8')
                    with self.assertRaisesRegex(ValueError, 'identity changed'):
                        fuzz.validate_plan(plan)

    def test_subject_contract_rejects_unscoped_files_and_unlisted_operations(self):
        scratch = fuzz.ROOT / '.scratch' / 'tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as directory:
            entry = Path(directory) / 'subject.html'
            entry.write_text('<button id="x">Safe</button>', encoding='utf8')
            subject = {'schema': 1, 'id': 'safe-subject', 'target': 'browser',
                       'entry': str(entry.resolve()), 'sha256': hashlib.sha256(entry.read_bytes()).hexdigest(),
                       'operations': [{'name': 'press', 'action': 'click', 'locator': '#x'}],
                       'invariants': [{'locator': '#x', 'property': 'text', 'equals': 'Safe'}]}
            plan = fuzz.generate_subject(1, 1, subject)
            for action in ({'op': 'navigate'}, {'op': 'press', 'value': 'outside-contract'}):
                with self.assertRaises(ValueError):
                    fuzz.validate_plan(dict(plan, actions=[action]))
            invalid = copy.deepcopy(subject)
            invalid['entry'] = str((HERE / 'fuzz.py').resolve())
            with self.assertRaisesRegex(ValueError, 'inside repository .scratch'):
                fuzz.generate_subject(1, 1, invalid)
            invalid = copy.deepcopy(subject)
            invalid['invariants'] = []
            with self.assertRaisesRegex(ValueError, 'at least one'):
                fuzz.generate_subject(1, 1, invalid)
            invalid = copy.deepcopy(subject)
            invalid['operations'][0]['action'] = 'evaluate'
            with self.assertRaisesRegex(ValueError, 'allowed application-native'):
                fuzz.generate_subject(1, 1, invalid)

    def test_cli_saves_observations_and_replays_report_on_real_desktop(self):
        scratch = fuzz.ROOT / '.scratch' / 'tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as folder:
            output = Path(folder) / 'receipt.json'
            command = [sys.executable, str(HERE / 'fuzz.py'), '--target', 'desktop',
                       '--allow-disposable-targets', '--steps', '8', '--seed', '23',
                       '--output', str(output)]
            first = subprocess.run(command, capture_output=True, text=True, timeout=20)
            self.assertEqual(first.returncode, 0, first.stderr + first.stdout)
            report = json.loads(output.read_text(encoding='utf8'))
            self.assertEqual(report['status'], 'passed')
            second = subprocess.run(command + ['--replay', str(output)], capture_output=True,
                                    text=True, timeout=20)
            self.assertEqual(second.returncode, 0, second.stderr + second.stdout)
            self.assertEqual(json.loads(second.stdout)['plan'], report['plan'])


if __name__ == '__main__':
    unittest.main()
