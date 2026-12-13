import concurrent.futures
import hashlib
import json
import sys
import sqlite3
from contextlib import closing
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(ROOT))
from evals.impact import holdout, pilot


def cases(per_lane):
    result = []
    for lane in pilot.LANES:
        for number in range(per_lane):
            key = f'{lane}-{number}'
            token = hashlib.sha256(key.encode()).hexdigest()
            result.append({'id': key, 'lane': lane, 'prompt': f'{token} implement behavior',
                           'oracle': f'test {token}', 'files': {'solution.mjs': f'bad {token}'},
                           'reference': {'solution.mjs': f'good {token}'}})
    return result


def save(path, value):
    path.write_text(json.dumps(value), encoding='utf8')


def load(path):
    return json.loads(path.read_text(encoding='utf8'))


class HoldoutTests(unittest.TestCase):
    def setUp(self):
        scratch = ROOT / '.scratch' / 'tmp'
        scratch.mkdir(parents=True, exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(dir=scratch)
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.pool = self.root / 'incoming.json'
        self.history = self.root / 'history.db'

    def test_refresh_and_lost_output_are_never_reused(self):
        save(self.pool, cases(18))
        first_path = holdout.reserve(self.pool, self.history, [], 17)
        first = load(first_path)
        pilot.corpus(first)
        first_path.unlink()
        second = load(holdout.reserve(self.pool, self.history, [], 17))
        third = load(holdout.reserve(self.pool, self.history, [], 17))
        ids = [{case['id'] for case in group} for group in (first, second, third)]
        self.assertTrue(ids[0].isdisjoint(ids[1]))
        self.assertTrue(ids[0].isdisjoint(ids[2]))
        self.assertTrue(ids[1].isdisjoint(ids[2]))
        with self.assertRaisesRegex(ValueError, 'insufficient fresh'):
            holdout.reserve(self.pool, self.history, [], 17)

    def test_exclusions_and_normalized_collisions(self):
        incoming = cases(7)
        excluded = incoming[0].copy()
        excluded['id'] = 'development-case'
        excluded['prompt'] = incoming[0]['prompt'].upper() + '!!!'
        excluded['oracle'] = 'different oracle'
        excluded['files'] = {'solution.mjs': 'different source'}
        excluded['reference'] = {'solution.mjs': 'different reference'}
        exclude = self.root / 'development.json'
        save(exclude, [excluded])
        public = load(HERE / 'corpus.json')[0]
        incoming.append(public)
        save(self.pool, incoming)
        selected = load(holdout.reserve(self.pool, self.history, [exclude], 1))
        self.assertNotIn(incoming[0]['id'], {c['id'] for c in selected})
        self.assertNotIn(public['id'], {c['id'] for c in selected})
        pilot.corpus(selected, [excluded, public])

    def test_near_duplicate_and_id_collision_are_excluded(self):
        incoming = cases(7)
        original = incoming[0]
        near = {**original, 'id': 'previous-near', 'prompt': original['prompt'] + ' please',
                'oracle': 'unrelated oracle', 'files': {'a': 'unrelated source'},
                'reference': {'a': 'unrelated reference'}}
        same_id = {**incoming[1], 'prompt': 'unrelated prompt',
                   'oracle': 'another oracle', 'files': {'a': 'another source'},
                   'reference': {'a': 'another reference'}}
        exclude = self.root / 'previous.json'
        save(exclude, [near, same_id])
        save(self.pool, incoming)
        with self.assertRaisesRegex(ValueError, 'insufficient fresh'):
            holdout.reserve(self.pool, self.history, [exclude], 9)

    def test_pool_cannot_be_reopened_with_a_fresh_or_replaced_history(self):
        save(self.pool, cases(6))
        holdout.reserve(self.pool, self.history, [], 11)
        with self.assertRaisesRegex(ValueError, 'different lease history'):
            holdout.reserve(self.pool, self.root / 'replacement.db', [], 12)
        self.history.unlink()
        with self.assertRaisesRegex(ValueError, 'different lease history'):
            holdout.reserve(self.pool, self.history, [], 12)

    def test_directory_lease_also_binds_its_individual_files(self):
        inbox = self.root / 'inbox'
        inbox.mkdir()
        incoming = inbox / 'batch.json'
        save(incoming, cases(6))
        holdout.reserve(inbox, self.history, [], 5)
        with self.assertRaisesRegex(ValueError, 'different lease history'):
            holdout.reserve(incoming, self.root / 'new.db', [], 6)

    def test_restoring_a_same_identity_backup_cannot_reissue_a_batch(self):
        save(self.pool, cases(12))
        holdout.reserve(self.pool, self.history, [], 1)
        backup = self.root / 'backup.db'
        with closing(sqlite3.connect(self.history)) as live, closing(sqlite3.connect(backup)) as saved:
            live.backup(saved)
        holdout.reserve(self.pool, self.history, [], 2)
        backup.replace(self.history)
        with self.assertRaisesRegex(ValueError, 'rolled back'):
            holdout.reserve(self.pool, self.history, [], 2)

    def test_concurrent_leases_are_disjoint(self):
        save(self.pool, cases(12))
        with concurrent.futures.ThreadPoolExecutor(max_workers=2) as executor:
            futures = [executor.submit(holdout.reserve, self.pool, self.history, [], 3) for _ in range(2)]
            results = [load(f.result()) for f in futures]
        self.assertTrue({c['id'] for c in results[0]}.isdisjoint(c['id'] for c in results[1]))
        for result in results:
            pilot.corpus(result)

    def test_failed_reservation_does_not_consume_cases(self):
        source = cases(6)
        save(self.pool, source[:-1])
        with self.assertRaisesRegex(ValueError, 'insufficient fresh'):
            holdout.reserve(self.pool, self.history, [], 5)
        save(self.pool, source)
        self.assertEqual(len(load(holdout.reserve(self.pool, self.history, [], 5))), 30)

    def test_rejects_repository_paths(self):
        with self.assertRaisesRegex(ValueError, 'outside the repository'):
            holdout.reserve(HERE / 'corpus.json', self.history, [], 1)
        save(self.pool, cases(6))
        with self.assertRaisesRegex(ValueError, 'outside the repository'):
            holdout.reserve(self.pool, HERE / 'history.db', [], 1)


if __name__ == '__main__':
    unittest.main()
