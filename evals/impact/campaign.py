"""Run bounded recurring paired comparisons. A campaign publishes one local routing policy, never a release."""
import argparse
import json
import math
import re
import subprocess
import sys
import time
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from evals.impact import holdout, pilot, run, strategy


def evaluate(trials, alpha):
    if not trials:
        raise ValueError('no models tested')
    strategy.leaderboard(trials, 'all', 'baseline')
    outcomes = {}
    for plan, tasks, rows, _ in trials:
        settings = plan['settings']
        variant = settings.get('retire_skill') or settings.get('compress_skill')
        if bool(variant) != (settings['refs']['candidate'] == settings['refs']['baseline']):
            raise ValueError('unmatched skill ablation')
        outcomes[settings['model']] = strategy.decision(tasks, rows, variant, alpha / len(trials))
    passed = all(outcome['eligible'] for outcome in outcomes.values())
    return {'selected': 'candidate' if passed else 'baseline', 'models': outcomes}


def schedule(name, models, cycles):
    pilot.slug(name)
    if not 1 <= cycles <= 100 or not models or len(set(models)) != len(models):
        raise ValueError('require 1..100 cycles and distinct models')
    if any(not re.fullmatch(r'[\w.-]+/[\w.:@/+~-]+', model) for model in models):
        raise ValueError('use exact provider/model identities')
    return [[pilot.slug(f'{name}-c{cycle}-m{index}') for index in range(len(models))]
            for cycle in range(1, cycles + 1)]


def directory(name):
    return run.RUNS / 'campaigns' / pilot.slug(name)


def active(name):
    root = directory(name)
    manifest = run.load(root / 'schedule.json')
    if manifest['plan_only']:
        raise ValueError('a plan-only campaign is not dispatch authority')
    groups = schedule(name, manifest['models'], manifest['cycles'])
    family = manifest.get('family_size', 1)
    if type(family) is not int or family < 1:
        raise ValueError('invalid campaign family')
    results = []
    for index, group in enumerate(groups):
        state = run.load(root / f'cycle-{index + 1}.json')
        if (state['runs'] != group or state['alpha'] != .05 / (len(groups) * family)
                or state['schedule'] != pilot.digest(manifest)):
            raise ValueError('campaign changed after scheduling')
        results.append(state)
    return results


def resolve(name):
    states = active(name)
    choices, groups, runs = [], [], []
    for state in states:
        trials = [strategy.verify_trial(run.trials_root(key)) for key in state['runs']]
        if ([pilot.digest(t[0]) for t in trials] != state['plans']
                or evaluate(trials, state['alpha']) != state['decision']):
            raise ValueError('changed campaign evidence')
        choices.append(state['decision']['selected'])
        groups.append(trials)
        runs.extend(state['runs'])
    selected = 'candidate' if all(arm == 'candidate' for arm in choices) else 'baseline'
    return selected, groups, runs


def run_campaign(args):
    groups = schedule(args.id, args.model, args.cycles)
    if not math.isfinite(args.max_cost) or args.max_cost <= 0 or not re.fullmatch('[1-9][0-9]*[smh]', args.max_time):
        raise ValueError('require positive, finite attempt caps')
    if not 0 <= args.interval <= 86400:
        raise ValueError('interval must be 0..86400 seconds')
    if args.allow_model_runs:
        for model in args.model:
            run.outcome.omp_oauth_credentials(model)
    root = directory(args.id)
    root.mkdir(parents=True, exist_ok=False)
    config = SimpleNamespace(**vars(args))
    config.controls = False
    config.model = args.model[0]
    pinned = run.freeze_settings(config)
    config.baseline, config.candidate = (pinned['refs'][arm] for arm in pilot.ARMS)
    family = getattr(args, 'family_size', 1)
    manifest = {'models': args.model, 'cycles': args.cycles, 'seed': args.seed, 'settings': pinned,
                'family_size': family,
                'runs': groups, 'attempts': 180 * args.cycles * len(args.model), 'plan_only': args.plan_only}
    run.create(root / 'schedule.json', manifest)
    for index, group in enumerate(groups):
        if index and args.allow_model_runs:
            time.sleep(args.interval)
        config.seed = args.seed + index
        config.corpus = holdout.reserve(args.pool, args.history, args.exclude, config.seed)
        plans = []
        for model, key in zip(args.model, group, strict=True):
            config.model, config.id = model, key
            frozen = run.plan_run(config)
            if frozen['settings'] != {**pinned, 'model': model, 'public_controls': False,
                                     'excluded_sha256': frozen['settings']['excluded_sha256']}:
                raise ValueError('runtime drift between scheduled runs')
            plans.append(frozen['manifest'])
        if args.plan_only:
            continue
        trials = []
        for key in group:
            run.run_plan(SimpleNamespace(id=key, allow_model_runs=True, limit=180))
            trials.append(strategy.verify_trial(run.trials_root(key)))
        alpha = .05 / (args.cycles * family)
        decision = evaluate(trials, alpha)
        run.create(root / f'cycle-{index + 1}.json', {'runs': group, 'plans': plans, 'alpha': alpha,
                                                      'schedule': pilot.digest(manifest), 'decision': decision})
    if not args.plan_only:
        manifest['selected'] = resolve(args.id)[0]
    return manifest


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('--id', required=True)
    parser.add_argument('--model', required=True, action='append')
    parser.add_argument('--cycles', type=int, default=1)
    parser.add_argument('--interval', type=int, default=0, help='seconds between fresh batches')
    parser.add_argument('--seed', type=int, default=7)
    parser.add_argument('--image', default='node:24-slim')
    parser.add_argument('--baseline', required=True)
    parser.add_argument('--candidate', required=True)
    variants = parser.add_mutually_exclusive_group()
    variants.add_argument('--retire-skill')
    variants.add_argument('--compress-skill')
    parser.add_argument('--pool', type=Path, required=True)
    parser.add_argument('--history', type=Path, required=True)
    parser.add_argument('--exclude', type=Path, action='append', default=[])
    parser.add_argument('--max-cost', type=float, required=True)
    parser.add_argument('--max-time', required=True)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument('--plan-only', action='store_true', help='reserve tasks without model calls; leases remain consumed')
    mode.add_argument('--allow-model-runs', action='store_true', help='authorize 180 attempts per model per cycle')
    args = parser.parse_args()
    try:
        print(json.dumps(run_campaign(args), indent=2, allow_nan=False))
    except (OSError, RuntimeError, ValueError, KeyError, subprocess.SubprocessError) as error:
        parser.error(str(error))


if __name__ == '__main__':
    main()
