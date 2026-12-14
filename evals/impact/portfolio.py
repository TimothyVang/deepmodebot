"""Compare authorized policies without attributing delivered outcomes to unexecuted alternatives."""
import hashlib
import json
import math
import re
from collections import defaultdict
from statistics import mean

from evals.impact import pilot


def confidence(answer):
    lines = [line for line in answer.splitlines() if line.startswith('DMB_CONFIDENCE=')]
    if len(lines) != 1 or not answer.rstrip().endswith(lines[0]):
        return None
    match = re.fullmatch(r'DMB_CONFIDENCE=(0(?:\.\d+)?|1(?:\.0+)?)', lines[0])
    return float(match[1]) if match else None


def calibration(rows):
    pairs = []
    for row in rows:
        value = row.get('confidence')
        if value is None or row['status'] not in ('passed', 'failed'):
            continue
        if type(value) not in (float, int) or not 0 <= value <= 1:
            raise ValueError('confidence must be a probability')
        pairs.append((value, int(row['status'] == 'passed')))
    buckets = defaultdict(list)
    for predicted, outcome in pairs:
        buckets[min(9, int(predicted * 10))].append((predicted, outcome))
    bins = []
    for key, values in sorted(buckets.items()):
        predictions, outcomes = zip(*values)
        bins.append({'lower': key / 10, 'count': len(values), 'predicted': mean(predictions),
                     'observed': mean(outcomes)})
    return {'covered': len(pairs), 'assigned': len(rows), 'bins': bins,
            'brier': mean((p - y) ** 2 for p, y in pairs) if pairs else None,
            'expected_calibration_error': (sum(b['count'] * abs(b['predicted'] - b['observed'])
                                               for b in bins) / len(pairs)) if pairs else None}


def identity(plan):
    settings = plan['settings']
    ignored = {'model', 'excluded_sha256'}
    return pilot.digest({k: v for k, v in settings.items() if k not in ignored})


def history_rank(groups, lane, arm):
    from evals.impact.strategy import leaderboard
    if not groups or not groups[0]:
        raise ValueError('no historical trials')
    profile = identity(groups[0][0][0])
    seen, models = set(), None
    outcomes = defaultdict(list)
    for trials in groups:
        ranks = leaderboard(trials, lane, arm)
        batch = {r['model'] for r in ranks}
        if not batch or (models is not None and batch != models) or identity(trials[0][0]) != profile:
            raise ValueError('history requires the same runtime, model cohort, caps and skill variants')
        models = batch
        for task in trials[0][1].values():
            keys = pilot.identities(task)
            if seen.intersection(keys):
                raise ValueError('historical task reused across cycles or campaigns')
            seen.update(keys)
        for plan, tasks, records, _ in trials:
            indexed = pilot.records_by_id(plan, records)
            for assignment in plan['assignments']:
                if assignment['arm'] != arm or (lane != 'all' and tasks[assignment['task']]['lane'] != lane):
                    continue
                row = indexed.get(assignment['attempt'], {**assignment, 'status': 'missing'})
                outcomes[plan['settings']['model']].append(row)
    scores = [model_score(model, rows, len(groups)) for model, rows in outcomes.items()]
    return sorted(scores, key=lambda s: (not s['routable'], -s['all_three'], -s['pass_rate'],
                                         s['tokens_per_verified'] or math.inf, s['model']))


def model_score(model, rows, cycles):
    summary = pilot.arm_summary(rows, {})
    safe = all(r['status'] in ('passed', 'failed') and r.get('models') == [model]
               and r.get('exit') == 0 and r.get('contaminated') is False for r in rows)
    return {'model': model, 'cycles': cycles, 'routable': safe and summary['pass_rate'] > 0,
            'pass_rate': summary['pass_rate'], 'all_three': summary['all_three'],
            'tokens_per_verified': summary['tokens_per_verified'], 'assigned': summary['assigned'],
            'calibration': calibration(rows)}


def select(primary, histories, lane, allow):
    from evals.impact import campaign
    names = [primary, *histories]
    if len(set(names)) != len(names):
        raise ValueError('duplicate campaign')
    arm, groups, runs = campaign.resolve(primary)
    for name in histories:
        _, batches, keys = campaign.resolve(name)
        groups.extend(batches)
        runs.extend(keys)
    ranks = history_rank(groups, lane, arm)
    selected = next((r for r in ranks if r['routable'] and r['model'] in allow), None)
    if selected is None:
        raise ValueError('no authorized model with verified results in this lane')
    settings = groups[0][0][0]['settings']
    return {'lane': lane, 'arm': arm, 'runs': runs, 'model': selected['model'], 'campaigns': names,
            'ref': settings['refs'][arm], 'confidence': selected['pass_rate'], 'cycles': len(groups),
            'profile': identity(groups[0][0][0]), 'assigned': selected['assigned']}, settings


def compare_shadow(delivered, proposal, result, exit_code):
    if delivered['lane'] != proposal['lane']:
        raise ValueError('shadow must cover the same lane')
    outcome = None
    if (isinstance(result, dict) and result.get('run_id') and delivered['model'] in
            (result.get('model'), f"{result.get('provider')}/{result.get('model')}")):
        gates = [gate for gate in result.get('gate_verdicts', [])
                 if gate.get('run_id') == result['run_id'] and type(gate.get('attempt')) is int]
        if gates:
            last = max(gate['attempt'] for gate in gates)
            final = [gate for gate in gates if gate['attempt'] == last]
            if any(gate.get('ok') is False for gate in final):
                outcome = 'failed'
            elif (exit_code == 0 and result.get('ok') is True and result.get('status') == 'success'
                  and all(gate.get('ok') is True and gate.get('exit_code') == 0 for gate in final)):
                outcome = 'passed'
    equivalent = all(delivered[k] == proposal[k] for k in ('model', 'ref', 'profile', 'arm'))
    return {'production': delivered, 'shadow': proposal, 'same_decision': equivalent,
            'historical_probability_delta': proposal['confidence'] - delivered['confidence'],
            'production_status': outcome, 'shadow_executed': False, 'shadow_status': None}


def capture_delivery(command, env, work, selection):
    import subprocess
    import sys
    from evals.impact import run
    with (work / 'delivery.json').open('xb') as stdout:
        completed = subprocess.run(command, env=env, stdout=stdout, timeout=1500, check=False)
    raw = (work / 'delivery.json').read_bytes()
    sys.stdout.buffer.write(raw)
    run.create(work / 'outcome.json', {'exit': completed.returncode, 'selection': pilot.digest(selection),
                                       'output': hashlib.sha256(raw).hexdigest()})
    return completed.returncode


def replay_dispatch(work, proposal_name, allow):
    from evals.impact import run
    selected = run.load(work / 'selection.json')
    if selected['dry_run']:
        raise ValueError('dry run is not delivery evidence')
    outcome = run.load(work / 'outcome.json')
    raw = (work / 'delivery.json').read_bytes()
    if outcome['selection'] != pilot.digest(selected) or outcome['output'] != hashlib.sha256(raw).hexdigest():
        raise ValueError('production evidence changed')
    proposal, _ = select(proposal_name, [], selected['lane'], allow)
    return compare_shadow(selected, proposal, json.loads(raw), outcome['exit'])
