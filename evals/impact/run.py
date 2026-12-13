"""Compare pinned skill snapshots on fresh paired tasks. Never run model calls during planning."""
import argparse
import io
import json
import math
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
from pathlib import Path
from types import SimpleNamespace

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(ROOT))
from evals.impact import pilot
from evals.outcome import replay
from evals.outcome import run as outcome

RUNS = ROOT / '.scratch/impact'
DEFAULT = HERE / 'corpus.json'


def load(path):
    return json.loads(path.read_text(encoding='utf8'))


def create(path, value):
    with path.open('x', encoding='utf8') as f:
        json.dump(value, f, indent=2, allow_nan=False)
        f.write('\n')


def trials_root(name):
    return RUNS / pilot.slug(name)


def freeze_settings(args):
    image = replay.local_image(args.image)
    if args.controls:
        if args.model or args.baseline or args.candidate:
            raise ValueError('controls use the original and reference trees, never agents')
        return {'mode': 'controls', 'image': image}
    if not all([args.model, args.baseline, args.candidate, args.max_cost, args.max_time]):
        raise ValueError('provide --model, --baseline, --candidate, --max-cost and --max-time or use --controls')
    if not math.isfinite(args.max_cost) or args.max_cost <= 0 or not re.fullmatch('[1-9][0-9]*[smh]', args.max_time):
        raise ValueError('require positive caps, e.g. --max-cost 1 --max-time 5m')
    refs = {arm: outcome.skill_snapshot(getattr(args, arm))['ref'] for arm in pilot.ARMS}
    if refs['candidate'] == refs['baseline']:
        raise ValueError('choose distinct pinned revisions')
    return {'mode': 'agent', 'model': args.model, 'refs': refs, 'image': image,
            'max_cost': args.max_cost, 'max_time': args.max_time,
            'omp': subprocess.check_output(['omp', '--version'], text=True, timeout=20).strip()}


def plan_run(args):
    source = load(args.corpus)
    excluded = [case for path in args.exclude for case in load(path)]
    if not args.controls and args.corpus.resolve() != DEFAULT.resolve():
        excluded.extend(load(DEFAULT))
    tasks = pilot.corpus(source, excluded)
    settings = freeze_settings(args)
    settings['excluded_sha256'] = pilot.digest(excluded)
    settings['public_controls'] = args.corpus.resolve() == DEFAULT.resolve()
    plan = pilot.manifest(tasks, args.seed, settings)
    root = trials_root(args.id)
    root.mkdir(parents=True, exist_ok=False)
    create(root / 'tasks.json', source)
    create(root / 'plan.json', plan)
    fingerprint = pilot.digest(plan)
    create(root / 'digest.json', fingerprint)
    return {'manifest': fingerprint, 'assignments': len(plan['assignments']), 'settings': settings}


def read_plan(root):
    plan = load(root / 'plan.json')
    tasks = pilot.corpus(load(root / 'tasks.json'))
    pilot.validate_plan(plan, tasks, load(root / 'digest.json'))
    return plan, tasks


def materialize(folder, files):
    for name, text in files.items():
        dest = folder / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(text.encode('utf8'))


def prepare_agent(project, snapshot, prompt):
    skills = project / '.omp/skills'
    skills.mkdir(parents=True)
    with tarfile.open(fileobj=io.BytesIO(snapshot['archive'])) as tar:
        tar.extractall(skills, filter='data')
    return snapshot['body'].replace('$ARGUMENTS', prompt)


def friction(folder):
    retries = denials = 0
    paths = [folder / 'events.jsonl', *sorted((folder / 'sessions').glob('*/*.jsonl'))]
    for path in paths:
        with path.open(encoding='utf8', errors='replace') as events:
            for line in events:
                try:
                    item = json.loads(line)
                except ValueError:
                    continue
                retries += item.get('type') in ('auto_retry_start', 'retry_start')
                denials += item.get('type') in ('tool_denied', 'permission_denied')
    return {'retries': retries, 'tool_denials': denials}

def agent_result(folder, settings, snapshot, prompt):
    project = folder / 'project'
    request = prepare_agent(project, snapshot, prompt)
    model = settings['model']
    outcome.runtime_config(folder, model)
    cmd = outcome.omp_command(shutil.which('omp') or 'omp', folder, SimpleNamespace(**settings), model,
                              ['--skills', ','.join(snapshot['skills'])]) + [request]
    create(folder / 'command.json', cmd)
    with (folder / 'events.jsonl').open('xb') as stdout, (folder / 'stderr.txt').open('xb') as stderr:
        proc = subprocess.run(cmd, cwd=project, env=outcome.child_env(project), stdout=stdout, stderr=stderr)
    answer, cost, models, calls = outcome.read_run(folder)
    hits = outcome.outside_paths(calls, project)
    result = {**friction(folder), 'exit': proc.returncode, 'models': models, 'cost': cost, 'contaminated': bool(hits),
              'outside_paths': hits, 'tool_calls': len(calls), 'helper_calls': sum('helper' in c for c in calls)}
    if proc.returncode or not answer:
        result['status'] = 'error'
    elif hits:
        result['status'] = 'contaminated'
    elif models != [model]:
        result['status'] = 'model_drift'
    return result


def grade(folder, case, image):
    oracle = folder / 'oracle'
    materialize(oracle, {'check.mjs': case['oracle']})
    status, tap = replay.run_isolated(folder / 'project', oracle, image, 60)
    (folder / 'verification.tap').write_bytes(tap.encode())
    return grade_tap(tap, status, case)


def grade_tap(tap, status, case):
    report = outcome.parse_tap(tap, status)
    names = sorted(r['name'] for r in report['results'])
    expected = sorted(re.findall(r'''(?m)^\s*test\(\s*['"]([^'"\n]+)['"]\s*,''', case['oracle']))
    accepted = report['valid'] and len(expected) >= 2 and names == expected and report['pass'] == len(expected)
    return {'status': 'passed' if accepted else 'failed', 'oracle_passed': accepted, 'observed': names,
            'verifier_exit': status, 'tap_sha256': pilot.digest(tap)}


def control_verdict(case, original, reference):
    expected = re.findall(r'''(?m)^\s*test\(\s*['"]([^'"\n]+)['"]\s*,''', case['oracle'])
    maintenance = {name for name in expected if name.endswith(' preserves existing behavior')}
    repair = {name for name in expected if name.endswith(' meets requested behavior')}
    if len(expected) != len(set(expected)) or not maintenance or not repair:
        raise ValueError('oracle requires unique named maintenance and repair tests')
    results = []
    for status, tap in (original, reference):
        parsed = outcome.parse_tap(tap, 0)
        rows = parsed['results']
        if (not parsed['valid'] or status not in (0, 1) or
                sorted(r['name'] for r in rows) != sorted(expected) or
                any(not r['executed'] for r in rows) or
                (status == 0) != all(r['ok'] for r in rows)):
            raise ValueError('incomplete, malformed or inconsistent control')
        results.append({r['name']: r['ok'] for r in rows})
    before, after = results
    if not all(before[name] for name in maintenance) or not any(not before[name] for name in repair):
        raise ValueError('original must pass maintenance and fail repair')
    if not all(after.values()):
        raise ValueError('reference must pass all checks')
    return {'maintenance': sorted(maintenance), 'repair': sorted(repair),
            'original': before, 'reference': after}


def preflight(root, plan, tasks):
    evidence = root / 'preflight'
    evidence.mkdir(exist_ok=True)
    session = Path(tempfile.mkdtemp(prefix='check-', dir=evidence))
    started = time.monotonic()
    results = {}
    for task in sorted({row['task'] for row in plan['assignments']}):
        case = tasks[task]
        controls, errors = [], []
        task_dir = session / task
        task_dir.mkdir()
        for label in ('original', 'reference'):
            folder = task_dir / label
            folder.mkdir()
            begin = time.monotonic()
            try:
                materialize(folder / 'project', case['files'])
                if label == 'reference':
                    materialize(folder / 'project', case['reference'])
                result = grade(folder, case, plan['settings']['image'])
                controls.append((result['verifier_exit'], (folder / 'verification.tap').read_text(encoding='utf8')))
            except (OSError, RuntimeError, ValueError, subprocess.SubprocessError) as error:
                errors.append(f'{label}: {error}')
                result = {'status': 'blocked', 'error': str(error)}
            create(folder / 'result.json', {**result, 'wall_seconds': time.monotonic() - begin})
        try:
            if errors:
                raise ValueError('; '.join(errors))
            results[task] = {'status': 'passed', **control_verdict(case, *controls)}
        except ValueError as error:
            results[task] = {'status': 'failed', 'error': str(error)}
    summary = {'manifest': pilot.digest(plan), 'wall_seconds': time.monotonic() - started, 'tasks': results}
    create(session / 'summary.json', summary)
    if any(result['status'] != 'passed' for result in results.values()) or not results:
        raise ValueError(f'preflight failed; see {session}')
    return {'evidence': str(session), 'tasks': len(results), 'wall_seconds': summary['wall_seconds']}


def preflight_plan(args):
    root = trials_root(args.id)
    plan, tasks = read_plan(root)
    return preflight(root, plan, tasks)


def execute(folder, case, arm, settings, snapshots):
    project = folder / 'project'
    materialize(project, case['files'])
    result = {'exit': 0, 'contaminated': False}
    if settings['mode'] == 'controls':
        if arm == 'candidate':
            materialize(project, case['reference'])
    else:
        result = agent_result(folder, settings, snapshots[arm], case['prompt'])
    if 'status' not in result:
        result.update(grade(folder, case, settings['image']))
    return result


def attempt(root, plan, assignment, case, snapshots):
    folder = root / assignment['attempt']
    folder.mkdir()
    started = time.monotonic()
    record = {**assignment, 'manifest': pilot.digest(plan), 'started': time.time()}
    create(folder / 'started.json', record)
    try:
        result = execute(folder, case, assignment['arm'], plan['settings'], snapshots)
    except (OSError, RuntimeError, ValueError, subprocess.SubprocessError, tarfile.TarError) as error:
        result = {'status': 'blocked', 'error': str(error)}
    record.update(result, wall_seconds=time.monotonic() - started, ended=time.time())
    create(folder / 'result.json', record)
    return record


def run_plan(args):
    root = trials_root(args.id)
    plan, tasks = read_plan(root)
    settings = plan['settings']
    snapshots = {}
    if settings['mode'] == 'agent':
        if not args.allow_model_runs:
            raise ValueError('live runs require --allow-model-runs')
        preflight(root, plan, tasks)
        if subprocess.check_output(['omp', '--version'], text=True, timeout=20).strip() != settings['omp']:
            raise ValueError('omp version changed since planning')
        outcome.omp_oauth_credentials(settings['model'])
        snapshots = {arm: outcome.skill_snapshot(ref) for arm, ref in settings['refs'].items()}
    attempted = []
    for assignment in plan['assignments']:
        if (root / assignment['attempt']).exists():
            continue
        row = attempt(root, plan, assignment, tasks[assignment['task']], snapshots)
        attempted.append([row['attempt'], row['status']])
        if row['status'] in ('blocked', 'model_drift') or len(attempted) == args.limit:
            break
    return {'mode': settings['mode'], 'attempted': attempted}


def note(args):
    root = trials_root(args.id)
    plan, _ = read_plan(root)
    if args.attempt not in {r['attempt'] for r in plan['assignments']}:
        raise ValueError('unknown attempt')
    path = root / args.attempt
    if not (path / 'started.json').is_file():
        raise ValueError('attempt was never started')
    values = pilot.effort_values({k: getattr(args, k) for k in pilot.EFFORT})
    create(path / 'effort.json', {'manifest': pilot.digest(plan), 'attempt': args.attempt, **values})
    return values


def read_attempt(folder, tasks):
    started = load(folder / 'started.json')
    if started['attempt'] != folder.name:
        raise ValueError('attempt directory changed')
    if not (folder / 'result.json').exists():
        return {**started, 'status': 'abandoned'}
    row = load(folder / 'result.json')
    if any(row.get(k) != v for k, v in started.items()) or row['attempt'] != folder.name:
        raise ValueError('attempt identity changed')
    if row['status'] in ('passed', 'failed'):
        tap = (folder / 'verification.tap').read_bytes().decode()
        verified = grade_tap(tap, row['verifier_exit'], tasks[row['task']])
        if any(row.get(key) != value for key, value in verified.items()):
            raise ValueError('altered verifier output')
    return row


def report(args):
    root = trials_root(args.id)
    plan, tasks = read_plan(root)
    records, notes = [], {}
    for folder in sorted(root.glob('a[0-9]*')):
        row = read_attempt(folder, tasks)
        records.append(row)
        if (folder / 'effort.json').exists():
            values = load(folder / 'effort.json')
            if values.pop('manifest') != row['manifest'] or values.pop('attempt') != folder.name:
                raise ValueError('effort identity changed')
            notes[folder.name] = values
    return pilot.summarize(plan, records, notes)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    cmds = parser.add_subparsers(required=True)
    for name, func in [('plan', plan_run), ('preflight', preflight_plan), ('run', run_plan),
                       ('effort', note), ('report', report)]:
        cmd = cmds.add_parser(name)
        cmd.set_defaults(func=func)
        cmd.add_argument('--id', required=True)
        if name == 'plan':
            cmd.add_argument('--corpus', type=Path, default=DEFAULT)
            cmd.add_argument('--exclude', type=Path, action='append', default=[])
            cmd.add_argument('--seed', type=int, default=7)
            cmd.add_argument('--controls', action='store_true')
            cmd.add_argument('--image', default='node:24-slim')
            for option in ('model', 'candidate', 'baseline', 'max-time'):
                cmd.add_argument('--' + option)
            cmd.add_argument('--max-cost', type=float)
        elif name == 'run':
            cmd.add_argument('--allow-model-runs', action='store_true')
            cmd.add_argument('--limit', type=int, choices=range(1, 181), default=180, metavar='1..180')
        elif name == 'effort':
            cmd.add_argument('--attempt', required=True)
            for field in pilot.EFFORT:
                cmd.add_argument('--' + field.replace('_', '-'), type=float if field.endswith('_seconds') else int,
                                 required=True)
    args = parser.parse_args()
    try:
        result = args.func(args)
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        parser.error(str(error))
    print(json.dumps(result, indent=2, allow_nan=False))
    if any(status in ('blocked', 'model_drift') for _, status in result.get('attempted', [])):
        return 2
    if result.get('complete') is False:
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
