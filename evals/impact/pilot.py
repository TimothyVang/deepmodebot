"""Frozen, paired task assignment and failure-inclusive reporting."""
import hashlib
import json
import math
import random
import re
from collections import Counter, defaultdict
from statistics import mean, median

LANES = ('bugfix', 'feature', 'review', 'ui', 'workflow')
ARMS = ('baseline', 'candidate')
TRIALS = 3
EFFORT = ('active_seconds', 'review_seconds', 'rework_seconds', 'correction_turns', 'interventions')
TERMINAL = ('passed', 'failed', 'blocked', 'error', 'contaminated', 'abandoned', 'model_drift')


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, ensure_ascii=False, allow_nan=False,
                                     separators=(',', ':')).encode()).hexdigest()


def slug(value):
    if not isinstance(value, str) or not re.fullmatch('[a-z][a-z0-9-]{0,79}', value):
        raise ValueError(f'invalid identifier: {value!r}')
    return value


def validate_files(files):
    if not isinstance(files, dict) or not files:
        raise ValueError('task must supply files')
    for path, text in files.items():
        if not all(re.fullmatch(r'[a-zA-Z0-9_][\w.-]*', part) for part in path.split('/')):
            raise ValueError(f'unsafe task path: {path}')
        if not isinstance(text, str):
            raise ValueError(f'expected UTF-8 text for {path}')


def identities(case):
    normalized = ' '.join(case['prompt'].casefold().split())
    if not normalized or not case['oracle'].strip():
        raise ValueError('empty prompt or oracle')
    return {('id', slug(case['id'])), ('prompt', digest(normalized)), ('oracle', digest(case['oracle'].strip()))}


def corpus(cases, excluded=()):
    if Counter(c['lane'] for c in cases) != Counter({lane: 6 for lane in LANES}):
        raise ValueError('require six tasks in each of the five lanes')
    seen = set().union(*(identities(c) for c in excluded))
    for case in cases:
        validate_files(case['files'])
        validate_files(case['reference'])
        keys = identities(case)
        if not keys.isdisjoint(seen):
            raise ValueError(f'duplicate or development overlap: {case["id"]}')
        seen.update(keys)
    return {case['id']: case for case in cases}


def assignments(tasks, seed):
    rng = random.Random(seed)
    pairs = [(task, trial) for trial in range(1, TRIALS + 1) for task in sorted(tasks)]
    rng.shuffle(pairs)
    result = []
    for task, trial in pairs:
        for arm in rng.sample(ARMS, 2):
            result.append({'attempt': f'a{len(result) + 1:03}', 'task': task, 'trial': trial, 'arm': arm})
    return result


def manifest(tasks, seed, settings):
    return {'schema': 1, 'settings': settings, 'seed': seed, 'cases': {k: digest(v) for k, v in tasks.items()},
            'assignments': assignments(tasks, seed)}


def validate_plan(plan, tasks, pinned):
    if digest(plan) != pinned or manifest(tasks, plan['seed'], plan['settings']) != plan:
        raise ValueError('changed corpus, runtime or assignments; start a fresh experiment')


def effort_values(values):
    if set(values) != set(EFFORT):
        raise ValueError('record every effort field, using explicit zero for no intervention')
    for key, number in values.items():
        if type(number) not in (int, float) or not math.isfinite(number) or number < 0:
            raise ValueError(f'invalid {key}')
        if not key.endswith('_seconds') and type(number) is not int:
            raise ValueError(f'{key} must be an integer')
    return values


def records_by_id(plan, records):
    expected = {row['attempt']: row for row in plan['assignments']}
    fingerprint = digest(plan)
    indexed = {}
    for record in records:
        key = record['attempt']
        if key in indexed or key not in expected or record.get('manifest') != fingerprint:
            raise ValueError(f'duplicate, foreign or unbound attempt: {key}')
        if any(record.get(field) != val for field, val in expected[key].items()):
            raise ValueError(f'arm/task identity changed for {key}')
        if record['status'] not in TERMINAL:
            raise ValueError(f'invalid terminal status for {key}')
        if record['status'] != 'abandoned':
            seconds = record.get('wall_seconds')
            if type(seconds) not in (float, int) or not math.isfinite(seconds) or seconds < 0:
                raise ValueError(f'invalid elapsed time: {key}')
        if record['status'] == 'passed' and plan['settings']['mode'] == 'agent':
            if record.get('models') != [plan['settings']['model']]:
                raise ValueError(f'model drift in successful attempt: {key}')
        if record['status'] == 'passed' and (record.get('exit') != 0 or record.get('contaminated') is not False
                                             or record.get('oracle_passed') is not True):
            raise ValueError(f'inconsistent claimed success: {key}')
        indexed[key] = record
    return indexed


def effort_summary(rows, notes, passed):
    observed = [effort_values(notes[row['attempt']]) for row in rows if row['attempt'] in notes]
    totals = {field: sum(entry[field] for entry in observed) for field in EFFORT}
    seconds = sum(totals[field] for field in EFFORT if field.endswith('_seconds'))
    complete = len(observed) == len(rows)
    return {**totals, 'recorded': len(observed), 'complete': complete,
            'corrections_per_verified': totals['correction_turns'] / passed if complete and passed else None,
            'accepted_per_operator_hour': 3600 * passed / seconds if complete and seconds else None}


def measured_total(rows, field, types):
    values = [row.get(field) for row in rows]
    if any(type(value) not in types or not math.isfinite(value) or value < 0 for value in values if value is not None):
        raise ValueError(f'invalid measurement: {field}')
    return sum(values) if values and None not in values else None


def arm_summary(rows, notes):
    statuses = Counter(r['status'] for r in rows)
    first = [r['status'] == 'passed' for r in rows if r['trial'] == 1]
    successes = Counter(r['task'] for r in rows if r['status'] == 'passed')
    durations = sorted(r['wall_seconds'] for r in rows if r.get('wall_seconds') is not None)
    total = sum(durations)
    passed = statuses['passed']
    tokens = measured_total(rows, 'tokens', (int,))
    observed = {f'observed_{key}': measured_total([r for r in rows if r.get(key) is not None], key, types)
                for key, types in [('cost', (float, int)), ('tokens', (int,)), ('verification_seconds', (float, int))]}
    return {'assigned': len(rows), 'statuses': dict(statuses), 'pass_rate': passed / len(rows),
            'first_run': mean(first), 'all_three': sum(k == TRIALS for k in successes.values()) / len(first),
            **observed, 'timed': len(durations), 'worker_seconds': total,
            'p50_seconds': median(durations) if durations else None,
            'p95_seconds': durations[math.ceil(.95 * len(durations)) - 1] if durations else None,
            'accepted_per_worker_hour': 3600 * passed / total if total and len(durations) == len(rows) else None,
            'tool_calls': sum(r.get('tool_calls', 0) for r in rows),
            'helper_calls': sum(r.get('helper_calls', 0) for r in rows),
            'cost_estimate': measured_total(rows, 'cost', (float, int)),
            'verification_seconds': measured_total(rows, 'verification_seconds', (float, int)),
            'tokens': tokens,
            'tokens_per_verified': tokens / passed if tokens is not None and passed else None,
            'retried_tasks': len({r['task'] for r in rows if r.get('retries', 0)}),
            'retries': sum(r.get('retries', 0) for r in rows),
            'tool_denials': sum(r.get('tool_denials', 0) for r in rows),
            'effort': effort_summary(rows, notes, passed)}


def paired_delta(rows, seed):
    diffs = defaultdict(int)
    for row in rows:
        sign = 1 if row['arm'] == 'candidate' else -1
        diffs[row['task']] += sign * (row['status'] == 'passed')
    population = [d / TRIALS for d in diffs.values()]
    rng = random.Random(seed)
    samples = sorted(mean(rng.choices(population, k=len(population))) for _ in range(2000))
    return {'pass_rate_delta': mean(population), 'task_bootstrap_95': [samples[49], samples[1949]]}


def summarize(plan, records, notes):
    indexed = records_by_id(plan, records)
    if not set(notes).issubset(indexed):
        raise ValueError('effort must reference an observed attempt')
    rows = [indexed.get(a['attempt'], {**a, 'status': 'missing'}) for a in plan['assignments']]
    complete = all(r['status'] not in ('missing', 'model_drift', 'abandoned') for r in rows)
    arms = {arm: arm_summary([r for r in rows if r['arm'] == arm], notes) for arm in ARMS}
    intervals = [(r['started'], r['ended']) for r in rows if 'ended' in r]
    elapsed = max(end for _, end in intervals) - min(start for start, _ in intervals) if intervals else None
    return {'mode': plan['settings']['mode'], 'assigned': len(rows), 'complete': complete, 'arms': arms,
            'elapsed_seconds': elapsed, 'paired': paired_delta(rows, plan['seed']) if complete else None}
