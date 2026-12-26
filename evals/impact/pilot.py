"""Frozen, paired task assignment and failure-inclusive reporting."""
import hashlib
import json
import re
from collections import Counter

LANES = ('bugfix', 'feature', 'review', 'ui', 'workflow')
ARMS = ('baseline', 'candidate')
TRIALS = 3
EFFORT = ('active_seconds', 'review_seconds', 'rework_seconds', 'correction_turns', 'interventions')


def canonical_json(value):
    return json.dumps(value, sort_keys=True, ensure_ascii=False, allow_nan=False, separators=(',', ':'))


def digest(value):
    return hashlib.sha256(canonical_json(value).encode()).hexdigest()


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
    from evals.impact import run
    return run.native_packet('impact-arm-summary', {'assignment_tasks': list(tasks), 'seed': seed})


def manifest(tasks, seed, settings):
    from evals.impact import run
    return {**run.native_packet('impact-arm-summary', {'manifest_cases': case_json(tasks), 'seed': seed}),
            'settings': settings}


def case_json(tasks):
    return {key: canonical_json(case) for key, case in tasks.items()}


def validate_plan(plan, tasks, pinned):
    from evals.impact import run
    run.native_packet('impact-arm-summary', {'manifest_cases': case_json(tasks),
                                             'expected_plan_json': canonical_json(plan), 'pinned': pinned})


def records_by_id(plan, records):
    from evals.impact import run
    indexes = run.native_packet('impact-arm-summary', {'plan': plan, 'records': records})
    return {key: records[index] for key, index in indexes.items()}


def arm_summary(rows, notes):
    from evals.impact import run
    return run.native_packet('impact-arm-summary', {'rows': rows, 'notes': notes})


def arm_summaries(cohorts):
    from evals.impact import run
    return run.native_packet('impact-arm-summary', {
        'batch': [{'rows': rows, 'notes': notes} for rows, notes in cohorts]})


def summarize(plan, records, notes):
    from evals.impact import run
    return run.native_packet('impact-arm-summary', {'plan': plan, 'records': records, 'notes': notes})
