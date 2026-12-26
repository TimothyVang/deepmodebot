"""Compare authorized policies without attributing delivered outcomes to unexecuted alternatives."""
import hashlib
import json
import math
from collections import defaultdict

from evals.impact import pilot


def calibration_packet(rows):
    packet = []
    for row in rows:
        value = row.get('confidence')
        if value is None or ('status' in row and row['status'] not in ('passed', 'failed')):
            packet.append({})
        elif 'status' not in row:
            packet.append({'confidence': value})
        else:
            packet.append({'status': row['status'], 'confidence': value})
    return packet


def calibration(rows):
    from evals.impact import run
    return run.native_packet('impact-calibration', calibration_packet(rows))


def calibrate_cohorts(cohorts):
    from evals.impact import run
    return run.native_packet('impact-calibration', {'cohorts': [calibration_packet(rows) for rows in cohorts]})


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
    calibrations = calibrate_cohorts(outcomes.values())
    summaries = pilot.arm_summaries((rows, {}) for rows in outcomes.values())
    scores = [model_score(model, rows, len(groups), metrics, summary)
              for (model, rows), metrics, summary in zip(outcomes.items(), calibrations, summaries, strict=True)]
    return sorted(scores, key=lambda s: (not s['routable'], -s['all_three'], -s['pass_rate'],
                                         s['tokens_per_verified'] or math.inf, s['model']))


def model_score(model, rows, cycles, metrics, summary):
    safe = all(r['status'] in ('passed', 'failed') and r.get('models') == [model]
               and r.get('exit') == 0 and r.get('contaminated') is False for r in rows)
    return {'model': model, 'cycles': cycles, 'routable': safe and summary['pass_rate'] > 0,
            'pass_rate': summary['pass_rate'], 'all_three': summary['all_three'],
            'tokens_per_verified': summary['tokens_per_verified'], 'assigned': summary['assigned'],
            'calibration': metrics}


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
    from evals.impact import run
    return run.native_packet('impact-shadow', {'delivered': delivered, 'proposal': proposal,
                                              'result': result, 'exit_code': exit_code})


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
