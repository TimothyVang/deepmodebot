"""Reserve fresh private impact corpora without reusing previously leased cases."""
import argparse
import hashlib
import json
import os
import random
import re
import sqlite3
import sys
import unicodedata
import uuid
from contextlib import closing
from difflib import SequenceMatcher
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(ROOT))
from evals.impact import pilot


def _private(path):
    path = path.resolve()
    if path.is_relative_to(ROOT) and not path.is_relative_to(ROOT / '.scratch'):
        raise ValueError('private corpus and history must be outside the repository or in .scratch')
    return path


def _load(path):
    value = json.loads(path.read_text(encoding='utf8'))
    if not isinstance(value, list):
        raise ValueError(f'corpus must be a JSON array: {path}')
    return value


def _normalize(value):
    return ' '.join(re.findall(r'\w+', unicodedata.normalize('NFKC', value).casefold()))


def _fingerprint(case):
    pilot.validate_files(case['files'])
    pilot.validate_files(case['reference'])
    pilot.identities(case)
    if case['lane'] not in pilot.LANES:
        raise ValueError('unknown task lane')
    prompt = _normalize(case['prompt'])
    oracle = _normalize(case['oracle'])
    if not prompt or not oracle:
        raise ValueError('empty normalized prompt or oracle')
    def file_digest(files):
        normalized = {unicodedata.normalize('NFKC', name).casefold(): _normalize(text)
                      for name, text in files.items()}
        return hashlib.sha256(json.dumps(normalized, sort_keys=True, ensure_ascii=False).encode()).hexdigest()
    return (case['id'], prompt, oracle, file_digest(case['files']), file_digest(case['reference']))


def _collides(candidate, seen):
    for other in seen:
        if (candidate[0] == other[0] or candidate[1] == other[1] or candidate[2] == other[2]
                or candidate[3] == other[3] or candidate[4] == other[4]
                or SequenceMatcher(None, candidate[1], other[1], autojunk=False).ratio() >= .90):
            return True
    return False


def write_marker(path, value, *, initial=False):
    with path.open('x' if initial else 'a', encoding='ascii', newline='\n') as handle:
        handle.write(json.dumps(value) + '\n')
        handle.flush()
        os.fsync(handle.fileno())


def check_history(db, history, sources, previous):
    db.execute('CREATE TABLE IF NOT EXISTS history_identity (singleton INTEGER PRIMARY KEY CHECK(singleton=1), '
               'identity TEXT NOT NULL)')
    db.execute('INSERT OR IGNORE INTO history_identity VALUES (1, ?)', (uuid.uuid4().hex,))
    dbid = db.execute('SELECT identity FROM history_identity WHERE singleton=1').fetchone()[0]
    identity = pilot.digest([dbid, os.path.normcase(str(history))])
    markers = set()
    for source in sources:
        source = _private(source)
        marker = source / '.lease-history' if source.is_dir() else source.with_name(f'.{source.name}.lease-history')
        if not marker.exists():
            write_marker(marker, [identity, len(previous), pilot.digest(previous)], initial=True)
        if marker.is_symlink():
            raise ValueError('unsafe lease marker')
        entries = marker.read_text(encoding='ascii').splitlines()
        if not entries:
            raise ValueError('incomplete lease marker')
        saved, count, digest = json.loads(entries[-1])
        if saved != identity:
            raise ValueError('private pool is bound to a different lease history')
        if type(count) is not int or not 0 <= count <= len(previous) or pilot.digest(previous[:count]) != digest:
            raise ValueError('lease history was rolled back or altered')
        markers.add(marker)
    return identity, markers


def choose(candidates, blocked):
    selected = []
    counts = {lane: 0 for lane in pilot.LANES}
    for case, fingerprint in candidates:
        lane = case['lane']
        if counts[lane] == 6 or _collides(fingerprint, blocked):
            continue
        selected.append(case)
        counts[lane] += 1
        blocked.append(fingerprint)
        if len(selected) == 6 * len(pilot.LANES):
            return selected
    raise ValueError(f'insufficient fresh cases per lane: {counts}')


def reserve(pool: Path, history: Path, exclude: list[Path], seed: int) -> Path:
    """Permanently lease 30 cases; an interrupted lease is deliberately never reclaimed.

    ``pool`` is a JSON array or a directory of JSON arrays. ``history`` is a
    private SQLite database shared by every campaign using this pool.
    """
    pool, history = _private(Path(pool)), _private(Path(history))
    if history == pool or (pool.is_dir() and history.is_relative_to(pool)):
        raise ValueError('history must be separate from the incoming pool')
    sources = sorted(pool.glob('*.json')) if pool.is_dir() else [pool]
    if not sources:
        raise ValueError('incoming pool is empty')
    incoming = [case for source in sources for case in _load(_private(source))]
    excluded = [case for path in [HERE / 'corpus.json', *map(Path, exclude)] for case in _load(path)]
    blocked = [_fingerprint(case) for case in excluded]
    candidates = [(case, _fingerprint(case)) for case in incoming]
    random.Random(seed).shuffle(candidates)
    history.parent.mkdir(parents=True, exist_ok=True)
    output_dir = history.parent / (history.name + '.reservations')
    output_dir.mkdir(parents=True, exist_ok=True)
    output = output_dir / (uuid.uuid4().hex + '.json')
    with closing(sqlite3.connect(str(history), timeout=60, isolation_level=None)) as db:
        db.execute('PRAGMA synchronous=FULL')
        db.execute('BEGIN IMMEDIATE')
        try:
            db.execute('CREATE TABLE IF NOT EXISTS leases (id TEXT NOT NULL, prompt TEXT NOT NULL, '
                       'oracle TEXT NOT NULL, files TEXT NOT NULL, reference TEXT NOT NULL)')
            previous = db.execute('SELECT id, prompt, oracle, files, reference FROM leases ORDER BY rowid').fetchall()
            selected = choose(candidates, blocked + previous)
            pilot.corpus(selected, excluded)
            identity, markers = check_history(db, history, [pool, *sources] if pool.is_dir() else sources, previous)
            leased = [_fingerprint(case) for case in selected]
            db.executemany('INSERT INTO leases VALUES (?, ?, ?, ?, ?)', leased)
            previous.extend(leased)
            commitment = [identity, len(previous), pilot.digest(previous)]
            for marker in markers:
                write_marker(marker, commitment)
            db.execute('COMMIT')
        except BaseException:
            db.execute('ROLLBACK')
            raise
    # A crash after commit can lose this output, but cannot make the lease reusable.
    with output.open('x', encoding='utf8', newline='\n') as stream:
        json.dump(selected, stream, ensure_ascii=False, allow_nan=False, indent=2)
        stream.write('\n')
    return output


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('--pool', required=True, type=Path)
    parser.add_argument('--history', required=True, type=Path)
    parser.add_argument('--exclude', action='append', type=Path, default=[])
    parser.add_argument('--seed', required=True, type=int)
    args = parser.parse_args()
    print(reserve(args.pool, args.history, args.exclude, args.seed))


if __name__ == '__main__':
    main()
