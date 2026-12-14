from pathlib import Path
import shutil
import tempfile
import time
from types import SimpleNamespace
import unittest
import uuid

from evals.impact import run, scheduler


class Schedule(unittest.TestCase):
    def setUp(self):
        scratch = run.ROOT / '.scratch/tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        temp = tempfile.TemporaryDirectory(dir=scratch)
        self.addCleanup(temp.cleanup)
        self.request = Path(temp.name) / 'request.json'
        self.name = 'job-' + uuid.uuid4().hex
        self.args = SimpleNamespace(id=self.name, request=self.request, max_attempts=4, count=2, interval=1,
                                    delay=0, wall_seconds=120, budget=0, min_free_mib=1, allow_model_runs=False)
        self.root = scheduler.directory(self.name)
        self.addCleanup(self.remove_owned)

    def remove_owned(self):
        for folder in [self.root, *(run.trials_root(self.name + f'-job-{i}') for i in (1, 2))]:
            if folder.exists():
                shutil.rmtree(folder)

    def prepare(self):
        run.create(self.request, {'mode': 'controls', 'limit': 2})
        self.args.approve = scheduler.prepare(self.args)['approve']

    def test_schedule_reserves_all_attempts_and_rejects_unapproved_fields(self):
        run.create(self.request, {'mode': 'controls', 'limit': 3})
        with self.assertRaisesRegex(ValueError, 'reserved'):
            scheduler.prepare(self.args)
        self.assertFalse(self.root.exists())
        with self.assertRaisesRegex(ValueError, 'controls'):
            scheduler.freeze_request({'mode': 'controls', 'command': 'echo unsafe'})
        self.args.interval = 120
        with self.assertRaisesRegex(ValueError, 'deadline'):
            scheduler.validate_limits(self.args)

    def test_model_budget_is_reserved_before_any_provider_or_lease(self):
        run.create(self.request, {'model': ['org/one', 'org/two'], 'max_cost': .10, 'max_time': '5m',
                                  'baseline': 'HEAD~1', 'candidate': 'HEAD', 'pool': str(self.request),
                                  'history': str(self.root / 'ledger.db')})
        self.args.max_attempts = 720
        self.args.budget = 71.99
        with self.assertRaisesRegex(ValueError, 'reserved'):
            scheduler.prepare(self.args)
        self.assertFalse(self.root.exists())

    def test_cancel_prevents_dispatch_and_approval_drift_is_rejected(self):
        self.prepare()
        digest = self.args.approve
        self.args.approve = '0' * 64
        with self.assertRaisesRegex(ValueError, 'approval'):
            scheduler.launch(self.args)
        self.args.approve = digest
        self.args.action = 'cancel'
        self.assertEqual(scheduler.status(self.args)['started'], 0)
        with self.assertRaisesRegex(ValueError, 'cancelled'):
            scheduler.launch(self.args)
        self.assertFalse((self.root / 'claimed.json').exists())

    def test_resource_and_time_caps_stop_dispatch(self):
        with self.assertRaisesRegex(ValueError, 'deadline'):
            scheduler.check_window(self.request.parent, time.monotonic() - 1, 1)
        with self.assertRaisesRegex(ValueError, 'storage'):
            scheduler.check_window(self.request.parent, time.monotonic() + 10, 1 << 60)

    def test_two_real_control_runs_do_not_replay_after_completion(self):
        self.prepare()
        completed = scheduler.launch(self.args)['completed']
        self.assertEqual([r['id'] for r in completed], [self.name + '-job-1', self.name + '-job-2'])
        for record in completed:
            report = run.report(SimpleNamespace(id=record['id']))
            self.assertEqual(report['arms']['candidate']['statuses']['passed'], 1)
            self.assertEqual(report['arms']['baseline']['statuses']['failed'], 1)
        with self.assertRaises(FileExistsError):
            scheduler.launch(self.args)
        self.args.action = 'status'
        self.assertEqual(scheduler.status(self.args)['results'], 2)
