"""Rank matched model trials, evaluate a challenge, or dispatch through the selected campaign."""
import argparse
import json
import math
import subprocess
import sys
from pathlib import Path
from statistics import mean

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from evals.impact import pilot, portfolio, run, transfer


def paired_sign(values):
    wins = sum(value > 0 for value in values)
    n = wins + sum(value < 0 for value in values)
    return sum(math.comb(n, k) for k in range(wins, n + 1)) / (2 ** n)


def token_savings(pairs):
    groups = [list(pair[arm].values()) for pair in pairs.values() for arm in pilot.ARMS]
    totals = iter(run.native_packet('impact-arm-summary', {'token_groups': groups}))
    savings = []
    for used, reduced in zip(totals, totals, strict=True):
        if not used or not reduced:
            raise ValueError('skill ablation requires complete token evidence')
        savings.append(1 - reduced / used)
    if len(savings) != len(pairs):
        raise ValueError('incomplete paired token totals')
    return savings


def decision(tasks, records, retirement, alpha):
    if not 0 < alpha <= .05:
        raise ValueError('invalid promotion threshold')
    pairs = {name: {arm: {} for arm in pilot.ARMS} for name in tasks}
    for row in records:
        arm = pairs[row['task']][row['arm']]
        if (row['status'] not in ('passed', 'failed') or row.get('contaminated') is not False
                or row.get('exit') != 0 or row['trial'] in arm):
            raise ValueError('promotion requires independent, clean, completed task pairs')
        arm[row['trial']] = row
    if len(tasks) != 30 or any(set(arm) != {1, 2, 3} for pair in pairs.values() for arm in pair.values()):
        raise ValueError('incomplete paired experiment')
    quality = {}
    for name, pair in pairs.items():
        before, after = (sum(row['status'] == 'passed' for row in pair[arm].values()) for arm in pilot.ARMS)
        quality[name] = (after - before) / pilot.TRIALS
    effect = token_savings(pairs) if retirement else list(quality.values())
    lanes = {lane: mean(delta for name, delta in quality.items() if tasks[name]['lane'] == lane)
             for lane in pilot.LANES}
    p = paired_sign(effect)
    safe = min(quality.values()) >= 0 if retirement else min(lanes.values()) >= 0
    reliable = not retirement or all(r['status'] == 'passed' for r in records)
    return {'eligible': safe and reliable and p <= alpha and mean(effect) >= .05,
            'metric': 'relative_token_saving' if retirement else 'pass_rate_gain',
            'effect': mean(effect), 'one_sided_sign_p': p, 'alpha': alpha,
            'quality_by_lane': lanes, 'worst_task_delta': min(quality.values())}


def leaderboard(trials, lane, arm):
    workloads, cohort = {}, None
    for plan, tasks, records, notes in trials:
        settings = plan['settings']
        if settings['mode'] != 'agent' or settings.get('public_controls') is not False:
            raise ValueError('model evidence requires private agent trials')
        model = settings['model']
        identity = pilot.digest({**plan, 'settings': {k: v for k, v in settings.items() if k != 'model'}})
        if model in workloads or (cohort is not None and cohort != identity):
            raise ValueError('models require distinct identities and the same paired workload and runtime')
        cohort = identity
        indexed = pilot.records_by_id(plan, records)
        rows = [indexed.get(a['attempt'], {**a, 'status': 'missing'}) for a in plan['assignments']
                if a['arm'] == arm and (lane == 'all' or tasks[a['task']]['lane'] == lane)]
        workloads[model] = (rows, notes)
    summaries = pilot.arm_summaries(workloads.values())
    ranks = []
    for (model, (rows, _)), summary in zip(workloads.items(), summaries, strict=True):
        summary['routable'] = (summary['pass_rate'] > 0 and all(
            row['status'] in ('passed', 'failed') and row.get('models') == [model]
            and row.get('exit') == 0 and row.get('contaminated') is False for row in rows))
        ranks.append({'model': model, **summary})
    return sorted(ranks, key=lambda row: (not row['routable'], -row['all_three'], -row['pass_rate'],
                                                    row['tokens_per_verified'] or math.inf, row['model']))


def verify_trial(root):
    plan, tasks, records, notes = run.evidence(root)
    settings = plan['settings']
    pilot.corpus(list(tasks.values()), run.load(run.DEFAULT))
    pilot.records_by_id(plan, records)
    if settings['mode'] != 'agent' or settings.get('public_controls') is not False:
        raise ValueError('controls cannot be promoted')
    controls = verify_controls(root, plan, tasks)
    for row in records:
        verify_record(root, settings, row, controls)
    return plan, tasks, records, notes


def verify_controls(root, plan, tasks):
    sessions = sorted((root / 'preflight').glob('check-*/summary.json'))
    if not sessions:
        raise ValueError('no calibrated original and reference')
    for path in sessions:
        summary = run.load(path)
        if summary['manifest'] != pilot.digest(plan) or set(summary['tasks']) != set(tasks):
            raise ValueError('control manifest mismatch')
        for name, case in tasks.items():
            controls = []
            for label in ('original', 'reference'):
                folder = path.parent / name / label
                controls.append((run.load(folder / 'result.json')['verifier_exit'],
                                 (folder / 'verification.tap').read_bytes().decode()))
            if summary['tasks'][name] != {'status': 'passed', **run.control_verdict(case, *controls)}:
                raise ValueError('changed controls')
    return summary['tasks']


def verify_record(root, settings, row, controls):
    folder = root / row['attempt']
    answer, _, models, calls, usage, confidence = run.read_trace(folder)
    if settings.get('confidence_protocol') == 1 and row.get('confidence') != confidence:
        raise ValueError('confidence changed after verification')
    if (not answer or models != [settings['model']] or row.get('models') != models
            or run.native_packet('outcome-audit', {'calls': calls, 'folder': str(folder / 'project')})
            or usage['tokens'] != row.get('tokens')):
        raise ValueError('unverified or drifted execution record')
    tap = (folder / 'verification.tap').read_bytes().decode()
    parsed = run.native_packet('outcome-parse-tap', {'stdout': tap, 'code': 0})
    expected = controls[row['task']]['reference']
    if (not parsed['valid'] or sorted(row['observed']) != sorted(expected)
            or not all(r['executed'] for r in parsed['results'])
            or row['verifier_exit'] != int(row['status'] != 'passed')
            or all(r['ok'] for r in parsed['results']) != (row['status'] == 'passed')):
        raise ValueError('inconclusive verifier cannot count as a baseline loss')



def dispatch(args):
    selection, settings = portfolio.select(args.campaign, args.history_campaign, args.lane, args.allow_model)
    selected, arm = selection['model'], selection['arm']
    if subprocess.check_output(['omp', '--version'], text=True, timeout=20).strip() != settings['omp']:
        raise ValueError('omp version changed since comparison')
    if not args.dry_run:
        run.omp_oauth_credentials(selected)
    snapshot = run.skill_snapshot(settings['refs'][arm])
    if arm == 'candidate':
        snapshot = run.variant(snapshot, settings)
    retired = snapshot.get('retired')
    lessons = transfer.recommend(args.lessons, args.lesson_lane, project=args.repo) if args.lessons else []
    work = run.RUNS / 'dispatch' / pilot.slug(args.id)
    work.mkdir(parents=True, exist_ok=False)
    active = run.install_snapshot(work / 'skills', snapshot, retired)
    selection.update(retired=retired, dry_run=args.dry_run, lesson_count=len(lessons),
                     delivery_profile='guarded-project', estimate_scope='isolated-impact-trials',
                     max_attempts=1, accounting_cap=settings['max_cost'])
    print('Routing uses isolated benchmark evidence. Delivery retains project rules and extensions; '
          'its success probability is not measured by that benchmark.', file=sys.stderr)
    run.create(work / 'selection.json', selection)
    request = snapshot['body'].replace('$ARGUMENTS', args.prompt)
    if lessons:
        request += '\nValidated engineering lessons:\n' + '\n'.join(lessons)
    packet = {'repo': str(args.repo.resolve(strict=True)), 'skills': active, 'prompt': request,
              'max_time': settings['max_time'], 'max_cost': settings['max_cost'],
              'selection_digest': pilot.digest(selection), 'dry_run': args.dry_run, 'model': selected}
    consent = [] if args.dry_run else ['--allow-model-runs']
    status = run.native_packet('impact-delivery', packet, args.id, *consent, timeout=1545, relay_stderr=True)
    sys.stdout.buffer.write((work / 'delivery.json').read_bytes())
    return status


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    sub = parser.add_subparsers(dest='command', required=True)
    rank = sub.add_parser('rank', allow_abbrev=False)
    rank.add_argument('--run', action='append', required=True)
    rank.add_argument('--lane', choices=(*pilot.LANES, 'all'), default='all')
    rank.add_argument('--arm', choices=pilot.ARMS, required=True)
    shadow = sub.add_parser('shadow', allow_abbrev=False, help='compare a policy with a recorded production decision without dispatch')
    shadow.add_argument('--dispatch', required=True)
    shadow.add_argument('--campaign', required=True)
    shadow.add_argument('--allow-model', action='append', required=True)
    route = sub.add_parser('dispatch', allow_abbrev=False)
    route.add_argument('--lane', choices=pilot.LANES, required=True)
    route.add_argument('--allow-model', action='append', required=True)
    route.add_argument('--campaign', required=True)
    route.add_argument('--history-campaign', action='append', default=[])
    route.add_argument('--lessons', type=Path)
    route.add_argument('--lesson-lane', choices=transfer.LANES, default='general')
    route.add_argument('--id', required=True)
    route.add_argument('--repo', type=Path, required=True)
    route.add_argument('--prompt', required=True)
    mode = route.add_mutually_exclusive_group(required=True)
    mode.add_argument('--dry-run', action='store_true')
    mode.add_argument('--allow-model-runs', action='store_true')
    args = parser.parse_args()
    try:
        if args.command == 'dispatch':
            return dispatch(args)
        if args.command == 'shadow':
            work = run.RUNS / 'dispatch' / pilot.slug(args.dispatch)
            print(json.dumps(portfolio.replay_dispatch(work, args.campaign, args.allow_model), indent=2))
            return 0
        print(json.dumps(leaderboard([run.evidence(run.trials_root(name)) for name in args.run],
                                     args.lane, args.arm), indent=2, allow_nan=False))
        return 0
    except (OSError, RuntimeError, ValueError, KeyError, subprocess.SubprocessError) as e:
        parser.error(str(e))


if __name__ == '__main__':
    sys.exit(main())
