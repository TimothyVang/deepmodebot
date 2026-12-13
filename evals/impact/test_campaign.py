import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from evals.impact import campaign, pilot
from evals.impact.test_strategy import fail, trial


class Campaign(unittest.TestCase):
    def test_predeclared_attempts_and_model_identity(self):
        groups = campaign.schedule('repeat', ['org/one', 'org/two'], 3)
        self.assertEqual(len(set(sum(groups, []))), 6)
        for models, cycles in [([], 1), (['one'], 2), (['org/one'], 0), (['org/x', 'org/x'], 3)]:
            with self.assertRaises(ValueError):
                campaign.schedule('rerun', models, cycles)

    def test_multiple_comparisons_and_dissent_retain_baseline(self):
        first, second = trial(), trial('provider/two')
        for item in (first, second):
            fail(item[2], 'baseline', list(item[1])[:5])
        self.assertEqual(campaign.evaluate([first], .05)['selected'], 'candidate')
        self.assertEqual(campaign.evaluate([first, second], .05)['selected'], 'baseline')
        fail(first[2], 'baseline', list(first[1])[:15])
        self.assertEqual(campaign.evaluate([first, second], .05)['selected'], 'baseline')
        fail(second[2], 'baseline', list(second[1])[:15])
        self.assertEqual(campaign.evaluate([first, second], .05)['selected'], 'candidate')
        second[2][0]['manifest'] = 'stale'
        with self.assertRaisesRegex(ValueError, 'unbound'):
            campaign.evaluate([first, second], .05)

    def test_controls_and_drift_can_never_promote(self):
        for change in [{'mode': 'controls'}, {'public_controls': True}]:
            plan, tasks, records, notes = trial()
            plan['settings'].update(change)
            for row in records:
                row['manifest'] = pilot.digest(plan)
            with self.assertRaisesRegex(ValueError, 'private'):
                campaign.evaluate([(plan, tasks, records, notes)], .05)
        live = trial()
        live[2][0]['status'] = 'model_drift'
        with self.assertRaisesRegex(ValueError, 'clean'):
            campaign.evaluate([live], .05)
