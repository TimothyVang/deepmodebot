"""Prepare and run finite impact schedules locally. No background installation or implicit provider calls."""
import argparse
import json
import math
import multiprocessing
import os
import shutil
import signal
import subprocess
import time
from decimal import Decimal
from pathlib import Path
from types import SimpleNamespace

from evals.impact import campaign, failures, pilot, run


def directory(name):
    return run.RUNS / 'schedules' / pilot.slug(name)


def validate_limits(args):
    for field in ('count', 'wall_seconds', 'max_attempts', 'min_free_mib', 'interval', 'delay'):
        value = getattr(args, field)
        if type(value) is not int or value < (0 if field in ('interval', 'delay') else 1):
            raise ValueError(f'invalid {field}')
    if args.count > 100 or args.wall_seconds > 7 * 86400 or not math.isfinite(args.budget) or args.budget < 0:
        raise ValueError('require finite nonnegative budget, at most 100 runs and a seven-day deadline')
    if args.delay + (args.count - 1) * args.interval >= args.wall_seconds:
        raise ValueError('schedule cannot fit inside wall deadline')


def freeze_request(request):
    if not isinstance(request, dict):
        raise ValueError('expected experiment object')
    if request.get('mode') == 'controls':
        if set(request) - {'mode', 'limit', 'seed', 'image'}:
            raise ValueError('controls cannot request model or command options')
        limit = request.get('limit', 2)
        if type(limit) is not int or not 1 <= limit <= 180:
            raise ValueError('control limit must be 1..180')
        return {**request, 'limit': limit}, limit, Decimal(0)
    required = {'model', 'baseline', 'candidate', 'pool', 'history', 'max_cost', 'max_time'}
    optional = {'exclude', 'retire_skill', 'compress_skill', 'seed', 'image'}
    if not required <= request.keys() or request.keys() - required - optional:
        raise ValueError('provide only supported impact campaign fields')
    models = request['model']
    if not isinstance(models, list) or not models or not all(isinstance(m, str) for m in models):
        raise ValueError('model must be an array of authorized provider/model names')
    campaign.schedule('check', models, 1)
    price = request['max_cost']
    if type(price) not in (int, float) or not math.isfinite(price) or price <= 0:
        raise ValueError('positive finite per-attempt accounting cap required')
    frozen = {**request, 'mode': 'campaign', 'exclude': [str(Path(p).resolve(strict=True)) for p in request.get('exclude', [])]}
    frozen['pool'] = str(Path(request['pool']).resolve(strict=True))
    frozen['history'] = str(Path(request['history']).resolve())
    refs = run.comparison_settings(SimpleNamespace(**request))['refs']
    frozen.update(refs)
    slots = 180 * len(models)
    return frozen, slots, Decimal(str(price)) * slots


def prepare(args):
    validate_limits(args)
    request, attempts, reservation = freeze_request(run.load(args.request))
    if attempts * args.count > args.max_attempts or reservation * args.count > Decimal(str(args.budget)):
        raise ValueError('total reserved cost or attempts exceed authorized limits')
    if type(request.get('seed', 7)) is not int:
        raise ValueError('integer seed required')
    image = request.get('image', 'node:24-slim')
    if not isinstance(image, str) or image.startswith('-'):
        raise ValueError('invalid verifier image')
    request['image'] = run.replay.local_image(image)
    request['family_size'] = args.count
    if request['mode'] == 'campaign':
        run.freeze_settings(SimpleNamespace(**{**request, 'model': request['model'][0], 'controls': False}))
    root = directory(args.id)
    start = int(time.time()) + args.delay
    jobs = [{'id': pilot.slug(f'{args.id}-job-{i+1}'), 'due': start + i * args.interval,
             'seed': request.get('seed', 7) + i} for i in range(args.count)]
    plan = {'id': args.id, 'request': request, 'jobs': jobs, 'deadline': start - args.delay + args.wall_seconds,
            'min_free_mib': args.min_free_mib, 'reserved_attempts': attempts * args.count,
            'reserved_cost': str(reservation * args.count), 'max_attempts': args.max_attempts,
            'budget': args.budget, 'version': 1}
    root.mkdir(parents=True, exist_ok=False)
    run.create(root / 'plan.json', plan)
    return {k: plan[k] for k in ('id', 'reserved_cost', 'reserved_attempts', 'deadline')} | {'approve': pilot.digest(plan)}


def experiment(root, job, request):
    if os.name == 'nt':
        failures.windows_job(processes=96, memory_mb=6144)
    else:
        os.setsid()
    if request['mode'] == 'controls':
        config = SimpleNamespace(id=job['id'], seed=job['seed'], controls=True, image=request['image'],
                                 corpus=run.DEFAULT, exclude=[], limit=request['limit'], allow_model_runs=False)
        run.plan_run(config)
        result = run.run_plan(config)
        if len(result['attempted']) != config.limit or any(status not in ('passed', 'failed')
                                                         for _, status in result['attempted']):
            raise ValueError('control experiment failed to complete')
    else:
        args = dict(request, pool=Path(request['pool']), history=Path(request['history']),
                    exclude=list(map(Path, request['exclude'])), seed=job['seed'], id=job['id'],
                    plan_only=False, allow_model_runs=True, cycles=1, interval=0)
        result = campaign.run_campaign(SimpleNamespace(**args))
    run.create(root / f"{job['id']}.result.json", result)


def stop(process):
    if process.is_alive():
        if os.name == 'nt':
            process.kill()
        else:
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                process.kill()
    process.join(timeout=5)
    if process.is_alive():
        raise RuntimeError('experiment termination not confirmed')


def check_window(root, deadline, free_mib):
    if (root / 'cancel').exists():
        raise ValueError('schedule cancelled')
    if time.monotonic() >= deadline:
        raise ValueError('wall deadline exceeded')
    if shutil.disk_usage(root).free < free_mib * 1024 * 1024:
        raise ValueError('insufficient free storage')


def execute(root, plan, job, deadline):
    while True:
        check_window(root, deadline, plan['min_free_mib'])
        remaining = job['due'] - time.time()
        if remaining <= 0:
            break
        time.sleep(min(remaining, .25))
    run.create(root / f"{job['id']}.started.json", {'started': time.time(), 'plan': pilot.digest(plan)})
    worker = multiprocessing.get_context('spawn').Process(target=experiment, args=(root, job, plan['request']))
    worker.start()
    try:
        while worker.is_alive():
            check_window(root, deadline, plan['min_free_mib'])
            worker.join(timeout=.2)
        check_window(root, deadline, plan['min_free_mib'])
        if worker.exitcode != 0:
            raise ValueError('experiment failed; remaining dispatch stopped')
        result = run.load(root / f"{job['id']}.result.json")
        return {'id': job['id'], 'result_sha256': pilot.digest(result), 'ended': time.time()}
    finally:
        stop(worker)


def launch(args):
    root = directory(args.id)
    plan = run.load(root / 'plan.json')
    if plan['id'] != args.id or pilot.digest(plan) != args.approve:
        raise ValueError('approval is not bound to this schedule')
    if plan['request']['mode'] == 'campaign' and not args.allow_model_runs:
        raise ValueError('model schedule requires explicit --allow-model-runs')
    deadline = time.monotonic() + (plan['deadline'] - time.time())
    check_window(root, deadline, plan['min_free_mib'])
    run.create(root / 'claimed.json', {'approval': args.approve, 'started': time.time()})
    completed = []
    try:
        for job in plan['jobs']:
            completed.append(execute(root, plan, job, deadline))
        run.create(root / 'completed.json', completed)
    except (Exception, KeyboardInterrupt) as error:
        run.create(root / 'stopped.json', {'reason': type(error).__name__, 'completed': completed})
        raise
    return {'id': args.id, 'completed': completed}


def status(args):
    root = directory(args.id)
    plan = run.load(root / 'plan.json')
    if args.action == 'cancel':
        if (root / 'completed.json').exists():
            raise ValueError('schedule already completed')
        run.create(root / 'cancel', {'requested': time.time()})
    state = next((label for file, label in [('completed.json', 'completed'), ('stopped.json', 'stopped'),
                  ('cancel', 'cancel_requested'), ('claimed.json', 'claimed')] if (root / file).exists()), 'prepared')
    return {'id': args.id, 'state': state, 'scheduled': len(plan['jobs']),
            'started': len(list(root.glob('*.started.json'))), 'results': len(list(root.glob('*.result.json')))}


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    sub = parser.add_subparsers(dest='action', required=True)
    for name, func in [('prepare', prepare), ('run', launch), ('cancel', status), ('status', status)]:
        cmd = sub.add_parser(name, allow_abbrev=False)
        cmd.set_defaults(func=func)
        cmd.add_argument('--id', required=True)
        if name == 'prepare':
            cmd.add_argument('--request', type=Path, required=True)
            cmd.add_argument('--budget', type=float, required=True)
            for option in ('max-attempts', 'count', 'wall-seconds'):
                cmd.add_argument('--' + option, type=int, required=True)
            cmd.add_argument('--interval', type=int, default=0)
            cmd.add_argument('--delay', type=int, default=0)
            cmd.add_argument('--min-free-mib', type=int, default=512)
        if name == 'run':
            cmd.add_argument('--approve', required=True)
            cmd.add_argument('--allow-model-runs', action='store_true')
    args = parser.parse_args()
    try:
        print(json.dumps(args.func(args), indent=2, allow_nan=False))
    except (ValueError, OSError, TypeError, KeyError, RuntimeError, subprocess.SubprocessError) as error:
        parser.error(str(error))


if __name__ == '__main__':
    main()
