import json
import subprocess
from pathlib import Path
import tempfile
import time
import unittest

import sys

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from evals.impact import recovery


class RecoveryTest(unittest.TestCase):
    def setUp(self):
        scratch = ROOT / '.scratch' / 'tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(dir=scratch)
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.target = self.root / 'live.txt'
        self.deploy = self.root / 'new.txt'
        self.rollback = self.root / 'old.txt'
        self.probe = self.root / 'probe.py'
        self.target.write_text('good')
        self.rollback.write_text('good')
        self.deploy.write_text('bad')
        self.probe.write_text("import json, pathlib, sys\n"
                              "print(json.dumps({'value': 10 if pathlib.Path(sys.argv[1]).read_text() == 'bad' else 1}))\n")

    def approval(self, duration=6, interval=3):
        return recovery.create_approval(self.target, self.deploy, self.rollback, self.probe,
                                        time.time() + 30, duration, interval, 5, 2)

    def receipt(self, approval):
        return Path(str(self.target) + '.recovery-' + recovery.approval_digest(approval) + '.json')

    def test_actual_deployment_regression_rolls_back_once(self):
        approval = self.approval()
        digest = recovery.approval_digest(approval)
        result = recovery.run(approval, digest)
        self.assertEqual(result['state'], 'rolled_back')
        self.assertEqual(result['baseline'], 1)
        self.assertEqual(result['observed'], 10)
        self.assertEqual(self.target.read_text(), 'good')
        self.assertEqual(json.loads(self.receipt(approval).read_text()), result)
        with self.assertRaises(FileExistsError):
            recovery.run(approval, digest)
        self.assertEqual(json.loads(self.receipt(approval).read_text()), result)

    def test_healthy_deployment_is_monitored_until_deadline(self):
        self.deploy.write_text('acceptable')
        approval = self.approval(duration=2)
        start = time.monotonic()
        result = recovery.run(approval, recovery.approval_digest(approval))
        self.assertEqual(result['state'], 'healthy')
        self.assertGreaterEqual(time.monotonic() - start, 2)
        self.assertEqual(self.target.read_text(), 'acceptable')

    def test_drift_rejects_deployment_and_records_failure(self):
        approval = self.approval()
        self.deploy.write_text('changed')
        with self.assertRaisesRegex(ValueError, 'deploy drifted'):
            recovery.run(approval, recovery.approval_digest(approval))
        self.assertEqual(self.target.read_text(), 'good')
        self.assertEqual(json.loads(self.receipt(approval).read_text())['state'], 'error')

    def test_probe_drift_after_deployment_fails_closed(self):
        self.probe.write_text("import json, pathlib, sys\n"
                              "p = pathlib.Path(sys.argv[1])\n"
                              "if p.read_text() == 'bad': p.with_name('old.txt').write_text('tampered')\n"
                              "print(json.dumps({'value': 10 if p.read_text() == 'bad' else 1}))\n")
        approval = self.approval()
        with self.assertRaisesRegex(ValueError, 'rollback drifted'):
            recovery.run(approval, recovery.approval_digest(approval))
        self.assertEqual(self.target.read_text(), 'bad')
        self.assertEqual(json.loads(self.receipt(approval).read_text())['state'], 'error')

    def test_digest_and_target_lock_prevent_unapproved_or_concurrent_run(self):
        approval = self.approval()
        with self.assertRaisesRegex(ValueError, 'digest mismatch'):
            recovery.run(approval, '0' * 64)
        lock = Path(str(self.target) + '.recovery-lock')
        lock.mkdir()
        with self.assertRaises(FileExistsError):
            recovery.run(approval, recovery.approval_digest(approval))
        self.assertEqual(self.target.read_text(), 'good')
        self.assertFalse(self.receipt(approval).exists())

    def test_unhealthy_baseline_prevents_deployment(self):
        self.probe.write_text("print('{\"value\": 10}')\n")
        approval = self.approval()
        with self.assertRaisesRegex(ValueError, 'baseline is not healthy'):
            recovery.run(approval, recovery.approval_digest(approval))
        self.assertEqual(self.target.read_text(), 'good')
        self.assertEqual(json.loads(self.receipt(approval).read_text())['state'], 'error')

    def test_failed_probe_does_not_deploy(self):
        self.probe.write_text("raise SystemExit(1)\n")
        approval = self.approval()
        with self.assertRaises(subprocess.CalledProcessError):
            recovery.run(approval, recovery.approval_digest(approval))
        self.assertEqual(self.target.read_text(), 'good')
        self.assertEqual(json.loads(self.receipt(approval).read_text())['state'], 'error')


if __name__ == '__main__':
    unittest.main()
