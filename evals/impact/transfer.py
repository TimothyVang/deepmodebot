"""Opt-in, local-only transfer of public engineering taxonomy, never source or commands."""
import argparse
from contextlib import contextmanager
import hashlib
import hmac
import json
import os
from pathlib import Path
import re
import secrets
import sqlite3
import sys
import time

from evals.impact import failures

TTL = 7 * 24 * 60 * 60
MAX_BYTES = 4096
LANES = ('general', 'backend', 'frontend', 'data', 'infrastructure', 'security')
ADVICE = {
    'boundary-validation': 'Validate untrusted inputs at the boundary and test rejected inputs.',
    'state-invariants': 'State explicit invariants and test invalid state transitions.',
    'regression-oracle': 'Preserve a failing counterexample and run its independent regression oracle.',
    'resource-lifecycle': 'Bound resource use and test cleanup on failure paths.',
    'deterministic-replay': 'Use deterministic inputs and replay the regression before accepting changes.',
}
PREDICATES = {
    'boundary-validation': ('invalid_inputs_rejected', 1),
    'state-invariants': ('invalid_transitions_rejected', 1),
    'regression-oracle': ('counterexamples_detected', 1),
    'resource-lifecycle': ('resources_outstanding', 0),
    'deterministic-replay': ('replay_mismatches', 0),
}
HEX = re.compile(r'[0-9a-f]{64}\Z')
FIELDS = {'version', 'receipt', 'issued', 'expires', 'lesson', 'lane', 'confirmed',
          'green', 'assertions', 'threshold', 'signature'}


def digest(value):
    return hashlib.sha256(failures.canonical(value).encode('ascii')).hexdigest()


def validate(bundle):
    if not isinstance(bundle, dict) or set(bundle) != FIELDS:
        raise ValueError('closed public receipt schema required')
    if any(type(bundle[key]) is not int for key in
           ('version', 'issued', 'expires', 'confirmed', 'green', 'assertions', 'threshold')):
        raise ValueError('receipt counts and thresholds must be integers')
    if (bundle['version'] != 1 or not isinstance(bundle['lesson'], str)
            or not isinstance(bundle['lane'], str)
            or bundle['lesson'] not in ADVICE or bundle['lane'] not in LANES
            or bundle['confirmed'] != 1 or bundle['green'] != 1 or bundle['threshold'] != 1
            or not 1 <= bundle['assertions'] <= failures.MAX_ASSERTIONS):
        raise ValueError('unsupported taxonomy or insufficient evidence')
    if any(not isinstance(bundle[key], str) or not HEX.fullmatch(bundle[key])
           for key in ('receipt', 'signature')):
        raise ValueError('invalid opaque receipt identity')
    now = int(time.time())
    if not 0 <= bundle['issued'] <= now or bundle['expires'] != bundle['issued'] + TTL or now >= bundle['expires']:
        raise ValueError('stale or future receipt')
    return bundle


def load_bundle(path):
    with Path(path).open('rb') as stream:
        raw = stream.read(MAX_BYTES + 1)
    if len(raw) > MAX_BYTES:
        raise ValueError('receipt exceeds public schema limit')
    def pairs(items):
        result = {}
        for key, value in items:
            if key in result:
                raise ValueError('duplicate receipt field')
            result[key] = value
        return result
    return validate(json.loads(raw, object_pairs_hook=pairs))


@contextmanager
def database(store, create=False):
    store = Path(store)
    if create:
        store.parent.mkdir(parents=True, exist_ok=True)
    elif not store.is_file():
        raise FileNotFoundError('explicit transfer store missing')
    db = sqlite3.connect(store, timeout=5)
    db.row_factory = sqlite3.Row
    try:
        version = db.execute('PRAGMA user_version').fetchone()[0]
        if version not in (0, 1):
            raise ValueError('unsupported transfer schema')
        if create:
            db.executescript('''
                CREATE TABLE IF NOT EXISTS issued (
                    receipt TEXT PRIMARY KEY, project TEXT NOT NULL, task TEXT NOT NULL,
                    evidence TEXT NOT NULL, payload TEXT NOT NULL);
                CREATE TABLE IF NOT EXISTS accepted (
                    receipt TEXT PRIMARY KEY, project TEXT NOT NULL, payload TEXT NOT NULL,
                    seal TEXT NOT NULL);
                PRAGMA user_version=1;
            ''')
        if db.execute('PRAGMA user_version').fetchone()[0] != 1:
            raise ValueError('unsupported transfer schema')
        with db:
            yield db
    finally:
        db.close()


def key(store, create=False):
    path = Path(str(Path(store).resolve()) + '.key')
    if create:
        try:
            fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        except FileExistsError:
            pass
        else:
            with os.fdopen(fd, 'wb') as stream:
                stream.write(secrets.token_bytes(32))
    with path.open('rb') as stream:
        value = stream.read(33)
    if len(value) != 32:
        raise ValueError('invalid local trust key')
    return value


def sign(secret, value):
    return hmac.new(secret, failures.canonical(value).encode('ascii'), hashlib.sha256).hexdigest()


def verify_signature(store, bundle):
    unsigned = {k: v for k, v in bundle.items() if k != 'signature'}
    if not hmac.compare_digest(sign(key(store), unsigned), bundle['signature']):
        raise ValueError('receipt authentication failed')


def evidence(failure_store, project, task, candidate, lesson, lane):
    """Independently replay both artifacts; green SQLite claims alone are insufficient."""
    project_hash = failures.project_id(project)
    artifact = failures.canonical(failures.load(candidate))
    with failures.database(failure_store) as db:
        row = failures.task_row(db, task)
        if (row['project'] != project_hash or not row['red'] or not row['green']
                or row['verifier_sha'] != failures.sha(failures.REGRESSION)):
            raise ValueError('confirmed current green project evidence required')
        oracle = failures.validate_oracle(json.loads(row['oracle']))
        red = failures.regression_receipt(failure_store, row, oracle, row['baseline'])
        green = failures.regression_receipt(failure_store, row, oracle, artifact)
        counterexample = db.execute('SELECT * FROM counterexamples WHERE task=?', (task,)).fetchone()
        if (not red['failed'] or green['failed'] or failures.canonical(red) != row['red']
                or failures.canonical(green) != row['green'] or counterexample is None
                or counterexample['fingerprint'] != row['fingerprint']
                or counterexample['artifact_sha'] != red['artifact_sha']
                or counterexample['oracle_sha'] != red['oracle_sha']):
            raise ValueError('missing or manipulated regression evidence')
        metric, expected = PREDICATES[lesson]
        lane_assertion = {'pointer': '/engineering/lane', 'op': 'equals', 'expected': lane}
        metric_assertion = {'pointer': '/engineering/' + metric, 'op': 'equals', 'expected': expected}
        assertions = json.loads(oracle)
        if lane_assertion not in assertions or metric_assertion not in assertions:
            raise ValueError('lesson-specific metric and lane oracle required')
        metric_index = assertions.index(metric_assertion)
        if 'test_%03d' % metric_index not in red['failed']:
            raise ValueError('lesson-specific assertion must fail on baseline')
        observations = []
        for raw in (row['artifact'], row['baseline'], artifact):
            value = json.loads(raw)
            observation = value.get('engineering') if isinstance(value, dict) else None
            if (not isinstance(observation, dict) or observation.get('lane') != lane
                    or type(observation.get(metric)) is not int
                    or not 0 <= observation[metric] <= 1000000):
                raise ValueError('public engineering observations required in original and replay artifacts')
            observations.append(observation[metric])
        if observations[0] != observations[1] or observations[2] != expected:
            raise ValueError('lesson evidence must match original failure and passing metric')
        return digest([red, green]), green['tests']


def intake(store, project, failure_store, task, candidate, lesson, lane, *, authorized=False):
    failures.authorize(authorized)
    if not isinstance(lesson, str) or not isinstance(lane, str) or lesson not in ADVICE or lane not in LANES:
        raise ValueError('approved public lesson and lane required')
    proof, assertions = evidence(failure_store, project, task, candidate, lesson, lane)
    project_hash = failures.project_id(project)
    now = int(time.time())
    bundle = dict(version=1, receipt=secrets.token_hex(32), issued=now, expires=now + TTL,
                  lesson=lesson, lane=lane, confirmed=1, green=1, assertions=assertions, threshold=1)
    with database(store, create=True) as db:
        # One receipt per real regression prevents repeated intake inflating transferable counts.
        if db.execute('SELECT 1 FROM issued WHERE project=? AND task=?', (project_hash, task)).fetchone():
            raise ValueError('regression already issued')
        bundle['signature'] = sign(key(store, create=True), bundle)
        db.execute('INSERT INTO issued VALUES (?,?,?,?,?)',
                   (bundle['receipt'], project_hash, task, proof, failures.canonical(bundle)))
    return bundle


def verified_issue(store, project, failure_store, candidate, bundle):
    validate(bundle)
    verify_signature(store, bundle)
    with database(store) as db:
        row = db.execute('SELECT * FROM issued WHERE receipt=?', (bundle['receipt'],)).fetchone()
        if row is None or row['project'] != failures.project_id(project) or row['payload'] != failures.canonical(bundle):
            raise ValueError('receipt not issued for authorized source project')
        proof, assertions = evidence(failure_store, project, row['task'], candidate,
                                     bundle['lesson'], bundle['lane'])
        if proof != row['evidence'] or assertions != bundle['assertions']:
            raise ValueError('evidence changed since intake')


def export_lesson(store, project, failure_store, candidate, bundle, output, *, authorized=False):
    failures.authorize(authorized)
    verified_issue(store, project, failure_store, candidate, bundle)
    # Exclusive creation prevents accidental overwrite of unrelated local artifacts.
    with Path(output).open('x', encoding='ascii') as stream:
        stream.write(failures.canonical(bundle) + '\n')
    return bundle


def import_lesson(store, project, source_store, source_project, failure_store, candidate,
                  bundle, *, authorized=False, source_authorized=False):
    failures.authorize(authorized)
    failures.authorize(source_authorized)
    project_hash = failures.project_id(project)
    if project_hash == failures.project_id(source_project):
        raise ValueError('transfer requires distinct explicitly authorized projects')
    verified_issue(source_store, source_project, failure_store, candidate, bundle)
    payload = failures.canonical(bundle)
    with database(store, create=True) as db:
        if db.execute('SELECT 1 FROM accepted WHERE receipt=?', (bundle['receipt'],)).fetchone():
            raise ValueError('replayed receipt')
        seal = sign(key(store, create=True), [project_hash, bundle])
        db.execute('INSERT INTO accepted VALUES (?,?,?,?)', (bundle['receipt'], project_hash, payload, seal))
    return {'lesson': bundle['lesson'], 'lane': bundle['lane'], 'confirmed': 1, 'green': 1}


def recommend(store: Path, lane: str, *, project=None) -> list[str]:
    """Consume only explicitly imported, authenticated, fresh public lessons."""
    if lane not in LANES:
        raise ValueError('approved public lane required')
    if not Path(store).exists():
        return []
    lessons = set()
    recipient = failures.project_id(project) if project is not None else None
    with database(store) as db:
        secret = key(store)
        for row in db.execute('SELECT * FROM accepted'):
            if recipient is not None and row['project'] != recipient:
                continue
            try:
                bundle = validate(json.loads(row['payload']))
                if (row['receipt'] != bundle['receipt'] or not HEX.fullmatch(row['project'])
                        or not hmac.compare_digest(sign(secret, [row['project'], bundle]), row['seal'])):
                    continue
                if bundle['lane'] in ('general', lane):
                    lessons.add(bundle['lesson'])
            except (ValueError, TypeError, KeyError):
                continue
    return [lesson + ': ' + ADVICE[lesson] for lesson in sorted(lessons)]


def command_parser():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('--store', type=Path, required=True)
    commands = parser.add_subparsers(dest='action', required=True)
    rec = commands.add_parser('recommend', allow_abbrev=False)
    rec.add_argument('--lane', choices=LANES, required=True)
    rec.add_argument('--project', type=Path, default=Path.cwd())
    for name in ('intake', 'export', 'import'):
        command = commands.add_parser(name, allow_abbrev=False)
        command.add_argument('--authorize', action='store_true')
        command.add_argument('--project', type=Path, required=True)
        command.add_argument('--failure-store', type=Path, required=True)
        command.add_argument('--candidate', type=Path, required=True)
        if name == 'intake':
            command.add_argument('--task', required=True)
            command.add_argument('--lesson', choices=tuple(ADVICE), required=True)
            command.add_argument('--lane', choices=LANES, required=True)
        else:
            command.add_argument('--bundle', type=Path, required=True)
        if name == 'export':
            command.add_argument('--output', type=Path, required=True)
        if name == 'import':
            command.add_argument('--source-store', type=Path, required=True)
            command.add_argument('--source-project', type=Path, required=True)
            command.add_argument('--authorize-source', action='store_true')
    return parser


def main(argv=None):
    args = command_parser().parse_args(argv)
    try:
        if args.action == 'recommend':
            result = recommend(args.store, args.lane, project=args.project)
        elif args.action == 'intake':
            result = intake(args.store, args.project, args.failure_store, args.task, args.candidate,
                            args.lesson, args.lane, authorized=args.authorize)
        elif args.action == 'export':
            result = export_lesson(args.store, args.project, args.failure_store, args.candidate,
                                   load_bundle(args.bundle), args.output, authorized=args.authorize)
        else:
            result = import_lesson(args.store, args.project, args.source_store, args.source_project,
                                   args.failure_store, args.candidate, load_bundle(args.bundle),
                                   authorized=args.authorize, source_authorized=args.authorize_source)
        print(failures.canonical(result))
        return 0
    except (OSError, ValueError, TypeError, KeyError, sqlite3.Error) as error:
        print(failures.canonical({'error': type(error).__name__, 'operation': args.action}), file=sys.stderr)
        return 2


if __name__ == '__main__':
    sys.exit(main())
