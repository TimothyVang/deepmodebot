"""Compare pinned skill snapshots on fresh paired tasks. Never run model calls during planning."""
import argparse
import base64
import hashlib
import importlib
import io
import json
import math
import os
import re
import subprocess
import sys
import tarfile
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
if not __package__:
    sys.path.insert(0, str(ROOT))
pilot = importlib.import_module('evals.impact.pilot')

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


def dmb_command():
    exe = os.environ.get('DMB_BIN')
    return [exe] if exe else ['node', str(ROOT / 'bin/deepmodebot.mjs')]


def omp_oauth_credentials(model):
    agent_dir = (os.environ.get('OMP_AGENT_DIR') or os.environ.get('PI_CODING_AGENT_DIR')
                 or str(Path.home() / '.omp/agent'))
    result = subprocess.run([*dmb_command(), 'pr-agent', 'check-oauth', '--agent-dir', agent_dir, '--model', model],
                            capture_output=True, encoding='utf8', timeout=60)
    if result.returncode:
        raise RuntimeError((result.stderr or result.stdout).strip() or f'check-oauth exited {result.returncode}')


def replay_cli(command, *args, timeout):
    result = subprocess.run([*dmb_command(), 'verify-control', command, '--root', str(ROOT), *args],
                            capture_output=True, text=True, encoding='utf-8', timeout=timeout)
    if result.returncode:
        raise ValueError(result.stderr.strip().removeprefix('error: '))
    return result.stdout


def local_image(image):
    return replay_cli('outcome-local-image', image, timeout=35).strip()


def freeze_settings(args):
    image = local_image(args.image)
    if args.controls:
        if any(getattr(args, k, None) for k in ('model', 'baseline', 'candidate', 'retire_skill', 'compress_skill')):
            raise ValueError('controls use the original and reference trees, never agents')
        return {'mode': 'controls', 'image': image}
    if not all([args.model, args.baseline, args.candidate, args.max_cost, args.max_time]):
        raise ValueError('provide --model, --baseline, --candidate, --max-cost and --max-time or use --controls')
    if not math.isfinite(args.max_cost) or args.max_cost <= 0 or not re.fullmatch('[1-9][0-9]*[smh]', args.max_time):
        raise ValueError('require positive caps, e.g. --max-cost 1 --max-time 5m')
    return {'mode': 'agent', 'model': args.model, **comparison_settings(args), 'image': image,
            'confidence_protocol': 1,
            'max_cost': args.max_cost, 'max_time': args.max_time,
            'omp': subprocess.check_output(['omp', '--version'], text=True, timeout=20).strip()}


def skill_snapshot(reference):
    snapshot = json.loads(replay_cli('impact-skill-snapshot', reference, timeout=60))
    snapshot['archive'] = base64.b64decode(snapshot['archive'], validate=True)
    with tarfile.open(fileobj=io.BytesIO(snapshot['archive'])) as archive:
        snapshot['skills'] = sorted(member.name.split('/')[0] for member in archive
                                    if member.isfile() and re.fullmatch(r'[^/]+/SKILL\.md', member.name))
    return snapshot


def comparison_settings(args):
    retire = getattr(args, 'retire_skill', None)
    compress = getattr(args, 'compress_skill', None)
    if retire and compress:
        raise ValueError('test one skill change at a time')
    settings = {'retire_skill': retire, 'compress_skill': compress}
    snapshots = {arm: skill_snapshot(getattr(args, arm)) for arm in pilot.ARMS}
    refs = {arm: value['ref'] for arm, value in snapshots.items()}
    if bool(retire or compress) != (refs['candidate'] == refs['baseline']):
        raise ValueError('skill variants require identical revisions; other comparisons require distinct revisions')
    candidate = variant(snapshots['candidate'], settings)
    settings['candidate_sha256'] = hashlib.sha256(candidate['archive']).hexdigest()
    return {**settings, 'refs': refs}


def variant(snapshot, settings):
    from evals.impact import skills
    retire, compress = settings.get('retire_skill'), settings.get('compress_skill')
    if retire:
        skills.validate_retirement(snapshot, retire)
        snapshot = {**snapshot, 'retired': retire}
    elif compress:
        snapshot = skills.compress(snapshot, compress)
        if snapshot['compression']['bytes_saved'] <= 0:
            raise ValueError('compression produced no verified reduction')
    expected = settings.get('candidate_sha256')
    if expected and hashlib.sha256(snapshot['archive']).hexdigest() != expected:
        raise ValueError('candidate skill bytes changed after planning')
    return snapshot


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


def install_snapshot(directory, snapshot, retired=None):
    if retired:
        from evals.impact.skills import validate_retirement
        validate_retirement(snapshot, retired)
    directory.mkdir(parents=True)
    with tarfile.open(fileobj=io.BytesIO(snapshot['archive'])) as tar:
        tar.extractall(directory, members=(m for m in tar if m.name.split('/')[0] != retired), filter='data')
    active = [skill for skill in snapshot['skills'] if skill != retired]
    if not active or any(not (directory / name / 'SKILL.md').is_file() for name in active):
        raise ValueError('incomplete skill snapshot')
    return active


def prepare_agent(project, snapshot, prompt):
    skills = project / '.omp/skills'
    active = install_snapshot(skills, snapshot, snapshot.get('retired'))
    return snapshot['body'].replace('$ARGUMENTS', prompt), active


def read_trace(folder):
    return json.loads(replay_cli('impact-trace', folder.absolute().relative_to(ROOT).as_posix(), timeout=60))


def agent_result(folder, settings, snapshot, prompt):
    project = folder / 'project'
    request, active = prepare_agent(project, snapshot, prompt)
    if settings.get('confidence_protocol') == 1:
        request += ('\nBefore independent verification, predict the probability your answer passes all checks.'
                    ' End your reply with exactly DMB_CONFIDENCE=<probability from 0 to 1>.')
    cap = settings['max_time']
    seconds = int(cap[:-1]) * {'s': 1, 'm': 60, 'h': 3600}[cap[-1]]
    packet = {key: settings[key] for key in ('model', 'max_cost', 'max_time')}
    result = native_packet('impact-attempt', {**packet, 'skills': active, 'prompt': request},
                           folder.absolute().relative_to(ROOT).as_posix(), '--allow-model-runs', timeout=seconds + 45)
    if settings.get('confidence_protocol') != 1:
        result['confidence'] = None
    return result


def grade(folder, case, image):
    folder = folder.absolute()
    oracle = folder / 'oracle'
    paths = [(folder / 'project').relative_to(ROOT).as_posix(), oracle.relative_to(ROOT).as_posix()]
    materialize(oracle, {'check.mjs': case['oracle']})
    result = json.loads(replay_cli('outcome-replay-isolated', *paths, image, '60', timeout=120))
    if result.get('timed_out'):
        raise TimeoutError('isolated execution timed out')
    status, tap = result['exit'], result['stdout']
    (folder / 'verification.tap').write_bytes(tap.encode())
    return grade_tap(tap, status, case)


def native_packet(command, packet, *args, timeout=30, relay_stderr=False):
    result = subprocess.run([*dmb_command(), 'verify-control', command, '--root', str(ROOT), *args],
                            input=json.dumps(packet), stdout=subprocess.PIPE,
                            stderr=None if relay_stderr else subprocess.PIPE, encoding='utf-8', timeout=timeout)
    if result.returncode:
        raise ValueError((result.stderr or f'{command} exited {result.returncode}').strip().removeprefix('error: '))
    return json.loads(result.stdout)


def grade_tap(tap, status, case):
    return native_packet('impact-grade', {'action': 'grade', 'oracle': case['oracle'],
                                         'tap': {'stdout': tap, 'code': status}})


def control_verdict(case, original, reference):
    return native_packet('impact-grade', {'action': 'control', 'oracle': case['oracle'],
                                         'original': {'code': original[0], 'stdout': original[1]},
                                         'reference': {'code': reference[0], 'stdout': reference[1]}})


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
        start = time.monotonic()
        result.update(grade(folder, case, settings['image']))
        result['verification_seconds'] = time.monotonic() - start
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
        omp_oauth_credentials(settings['model'])
        snapshots = {arm: skill_snapshot(ref) for arm, ref in settings['refs'].items()}
        snapshots['candidate'] = variant(snapshots['candidate'], settings)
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
    values = {k: getattr(args, k) for k in pilot.EFFORT}
    native_packet('impact-arm-summary', {'effort_note': values, 'run_id': args.id,
                                         'attempt': args.attempt, 'expected_plan_json': pilot.canonical_json(plan)})
    return values


def checked_attempts(folders, tasks):
    from itertools import islice
    folders = iter(folders)
    oracles = {task: case['oracle'] for task, case in tasks.items()}
    while batch := tuple(islice(folders, 16)):
        rows = native_packet('impact-grade', {'action': 'read_attempts', 'oracles': oracles,
                                              'folders': evidence_folders(batch)})
        for folder, (row, effort) in zip(batch, rows, strict=True):
            yield folder, row, effort


def evidence(root):
    plan, tasks = read_plan(root)
    records, notes = [], {}
    for folder, row, effort in checked_attempts(sorted(root.glob('a[0-9]*')), tasks):
        records.append(row)
        if effort is not None:
            notes[folder.name] = effort
    return plan, tasks, records, notes


def evidence_folders(folders):
    return [folder.absolute().relative_to(ROOT).as_posix() for folder in folders]


def report(args):
    root = trials_root(args.id)
    plan = load(root / 'plan.json')
    tasks = pilot.corpus(load(root / 'tasks.json'))
    return native_packet('impact-arm-summary', {
        'expected_plan_json': pilot.canonical_json(plan),
        'manifest_cases': pilot.case_json(tasks),
        'evidence_source': root.absolute().relative_to(ROOT).as_posix(),
    })


def main():
    tools = ('strategy', 'campaign', 'holdout', 'failures', 'recovery', 'fuzz', 'dashboard',
             'contracts', 'skills', 'transfer', 'scheduler')
    if len(sys.argv) > 1 and sys.argv[1] in tools:
        import runpy
        name = sys.argv.pop(1)
        runpy.run_module('evals.impact.' + name, run_name='__main__', alter_sys=True)
        return 0
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False,
                                     epilog='Operator commands: ' + ', '.join(tools) + '. Pass <command> --help.')
    cmds = parser.add_subparsers(required=True)
    for name, func in [('plan', plan_run), ('preflight', preflight_plan), ('run', run_plan),
                       ('effort', note), ('report', report)]:
        cmd = cmds.add_parser(name, allow_abbrev=False)
        cmd.set_defaults(func=func)
        cmd.add_argument('--id', required=True)
        if name == 'plan':
            cmd.add_argument('--corpus', type=Path, default=DEFAULT)
            cmd.add_argument('--exclude', type=Path, action='append', default=[])
            cmd.add_argument('--seed', type=int, default=7)
            cmd.add_argument('--controls', action='store_true')
            variant_flags = cmd.add_mutually_exclusive_group()
            variant_flags.add_argument('--retire-skill', help='compare a revision to itself without this optional skill')
            variant_flags.add_argument('--compress-skill', help='compare a revision to a deterministic compact variant')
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
