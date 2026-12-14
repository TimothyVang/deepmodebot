"""Seeded, replayable workflows on explicitly opted-in disposable real apps."""
import argparse
from contextlib import contextmanager
import copy
import json
import math
import os
from pathlib import Path
import random
import signal
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
TARGETS = ('browser', 'desktop')
MAX_STEPS = 10000

if __package__:
    from .fuzzing import subjects
else:
    from fuzzing import subjects


class Model:
    def __init__(self):
        self.tasks = []
        self.history = []

    def apply(self, action):
        op = action['op']
        if op == 'undo':
            if self.history:
                self.tasks = self.history.pop()
            return
        if op == 'add' and not action['text'].strip():
            return
        self.history.append(copy.deepcopy(self.tasks))
        if op == 'add':
            self.tasks.append([action['text'].strip(), False])
        elif op == 'clear':
            self.tasks = []
        elif op == 'delete':
            self.tasks.pop(action['index'])
        else:
            self.tasks[action['index']][1] = not self.tasks[action['index']][1]

    def observe(self):
        return {'tasks': copy.deepcopy(self.tasks), 'count': len(self.tasks),
                'undo': bool(self.history), 'input': ''}


def _validate_plan_header(plan):
    fields = {1: {'schema', 'seed', 'actions'}, 2: {'schema', 'seed', 'subject', 'actions'}}
    if not isinstance(plan, dict) or type(plan.get('schema')) is not int or plan['schema'] not in fields:
        raise ValueError('expected schema 1 or 2 replay')
    if set(plan) != fields[plan['schema']]:
        raise ValueError('unexpected replay fields')
    if type(plan['seed']) is not int or not isinstance(plan['actions'], list) or len(plan['actions']) > MAX_STEPS:
        raise ValueError('invalid seed or action count')


def _validate_subject_actions(actions, subject):
    operations = {op['name']: op for op in subject['operations']}
    for action in actions:
        if not isinstance(action, dict) or not isinstance(action.get('op'), str) or action['op'] not in operations:
            raise ValueError('replay operation is not in subject allowlist')
        operation = operations[action['op']]
        fields = {'op', 'value'} if 'values' in operation else {'op'}
        if set(action) != fields or ('values' in operation and action['value'] not in operation['values']):
            raise ValueError('replay values are outside subject operation contract')


def _validate_builtin_action(action, task_count):
    if not isinstance(action, dict):
        raise ValueError('action must be an object')
    op = action.get('op')
    fields = {'add': {'op', 'text'}, 'toggle': {'op', 'index'}, 'delete': {'op', 'index'},
              'clear': {'op'}, 'undo': {'op'}}
    if not isinstance(op, str) or op not in fields or set(action) != fields[op]:
        raise ValueError('unknown action or extra fields; arbitrary targets are forbidden')
    if op == 'add' and (not isinstance(action['text'], str) or len(action['text']) > 256 or
                        any(char in action['text'] for char in '\x00\r\n')):
        raise ValueError('task text must be single-line, at most 256 characters')
    if op in ('toggle', 'delete') and (type(action['index']) is not int or
                                      not 0 <= action['index'] < task_count):
        raise ValueError('action index is outside the current task list')


def validate_plan(plan):
    _validate_plan_header(plan)
    if plan['schema'] == 2:
        subject = subjects.validate(plan['subject'])
        _validate_subject_actions(plan['actions'], subject)
    else:
        model = Model()
        for action in plan['actions']:
            _validate_builtin_action(action, len(model.tasks))
            model.apply(action)
    return plan


def generate(seed, steps):
    if type(seed) is not int or type(steps) is not int or not 0 <= steps <= MAX_STEPS:
        raise ValueError('seed must be integer and steps must be 0..10000')
    rng = random.Random(seed)
    model = Model()
    actions = []
    texts = ('', '   ', ' duplicate ', 'duplicate', '<img src=x onerror=alert(1)>',
             '日本語 café', '🧪 task', 'x' * 256, 'quote " & < >', '\ttrim\t')
    for _ in range(steps):
        choices = ['add', 'add', 'undo', 'clear']
        if model.tasks:
            choices += ['toggle', 'delete', 'toggle']
        op = rng.choice(choices)
        action = {'op': op}
        if op == 'add':
            action['text'] = rng.choice(texts)
        elif op in ('toggle', 'delete'):
            action['index'] = rng.randrange(len(model.tasks))
        actions.append(action)
        model.apply(action)
    return {'schema': 1, 'seed': seed, 'actions': actions}


def generate_subject(seed, steps, subject):
    if type(seed) is not int or type(steps) is not int or not 0 <= steps <= MAX_STEPS:
        raise ValueError('seed must be integer and steps must be 0..10000')
    subjects.validate(subject)
    rng = random.Random(seed)
    actions = []
    for _ in range(steps):
        operation = rng.choice(subject['operations'])
        action = {'op': operation['name']}
        if 'values' in operation:
            action['value'] = rng.choice(operation['values'])
        actions.append(action)
    return {'schema': 2, 'seed': seed, 'subject': subject, 'actions': actions}


def check_observation(expected, observed):
    if observed != expected:
        raise AssertionError(f'visible workflow invariant violated: expected {expected!r}; observed {observed!r}')


def _worker(target, plan_path, journal_path, timeout_ms):
    plan = validate_plan(json.loads(Path(plan_path).read_text(encoding='utf8')))
    subject = plan.get('subject')
    if subject is not None and subject['target'] != target:
        raise ValueError('subject target does not match requested adapter')
    if target == 'browser':
        from fuzzing.browser import Browser as Adapter
    elif subject is not None:
        Adapter = subjects.Desktop
    else:
        from fuzzing.desktop import Desktop as Adapter
    adapter = None
    model = Model()
    with Path(journal_path).open('w', encoding='utf8') as journal:
        def record(value):
            journal.write(json.dumps(value, ensure_ascii=False) + '\n')
            journal.flush()

        def observe(assertions):
            observed = (adapter.observe_subject(assertions) if target == 'browser'
                        else adapter.observe(assertions))
            record({'event': 'subject-observed', 'assertions': assertions, 'observed': observed})
            subjects.assert_values(assertions, observed)
            return observed

        try:
            arguments = (Path(journal_path).parent, timeout_ms)
            adapter = Adapter(*arguments, subject) if subject is not None else Adapter(*arguments)
            if subject is None:
                observed = adapter.observe()
                check_observation(model.observe(), observed)
            else:
                observed = observe(subject['invariants'])
            record({'event': 'initial', 'observed': observed})
            for index, action in enumerate(plan['actions']):
                record({'event': 'dispatch', 'index': index, 'action': action})
                if subject is None:
                    adapter.act(action)
                    model.apply(action)
                    observed = adapter.observe()
                    check_observation(model.observe(), observed)
                else:
                    operation = next(op for op in subject['operations'] if op['name'] == action['op'])
                    apply = adapter.act_subject if target == 'browser' else adapter.act
                    apply(operation, action.get('value'))
                    observed = observe(subject['invariants'] + operation.get('after', []))
                record({'event': 'observed', 'index': index, 'observed': observed})
            record({'event': 'passed'})
            return 0
        except Exception as error:
            record({'event': 'failed', 'error': f'{type(error).__name__}: {error}'})
            return 1
        finally:
            if adapter is not None:
                adapter.close()


def validate_run(target, plan, opt_in, timeout, action_timeout, trust_desktop):
    if not opt_in:
        raise ValueError('explicit --allow-disposable-targets opt-in is required')
    if target not in TARGETS:
        raise ValueError('only bundled disposable browser and desktop targets are allowed')
    for value in (timeout, action_timeout):
        if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value) or value <= 0:
            raise ValueError('timeouts must be positive finite seconds')
    validate_plan(plan)
    subject = plan.get('subject')
    if subject is not None:
        if subject['target'] != target:
            raise ValueError('subject target does not match requested adapter')
        if target == 'desktop' and not trust_desktop:
            raise ValueError('operator Tk source requires explicit --trust-desktop-entrypoint')


def _worker_environment(folder):
    environment = dict(os.environ, TMP=str(folder), TEMP=str(folder), TMPDIR=str(folder),
                       PYTHONDONTWRITEBYTECODE='1')
    local_packages = ROOT / '.scratch' / 'fuzz-python'
    if local_packages.is_dir():
        inherited = environment.get('PYTHONPATH')
        environment['PYTHONPATH'] = (str(local_packages) if not inherited else
                                     os.pathsep.join((str(local_packages), inherited)))
    return environment


@contextmanager
def worker_directory(scratch):
    temp = tempfile.TemporaryDirectory(prefix='workflow-fuzz-', dir=scratch)
    try:
        yield Path(temp.name)
    finally:
        deadline = time.monotonic() + 3
        while True:
            try:
                temp.cleanup()
                break
            except PermissionError as error:
                if getattr(error, 'winerror', None) != 32 or time.monotonic() >= deadline:
                    raise
                time.sleep(.05)


def run(target, plan, *, opt_in=False, timeout=30, action_timeout=2, trust_desktop=False):
    validate_run(target, plan, opt_in, timeout, action_timeout, trust_desktop)
    subject = plan.get('subject')
    scratch = ROOT / '.scratch' / 'tmp'
    scratch.mkdir(parents=True, exist_ok=True)
    started = time.monotonic()
    with worker_directory(scratch) as folder:
        plan_path, journal_path = folder / 'plan.json', folder / 'journal.jsonl'
        plan_path.write_text(json.dumps(plan, ensure_ascii=False), encoding='utf8')
        environment = _worker_environment(folder)
        command = [sys.executable, str(Path(__file__).resolve()), '--worker', target,
                   str(plan_path), str(journal_path), str(max(1, int(action_timeout * 1000)))]
        with (folder / 'stderr.txt').open('w+', encoding='utf8') as errors:
            process = subprocess.Popen(command, cwd=ROOT, env=environment, stdout=subprocess.DEVNULL,
                                       stderr=errors, start_new_session=os.name != 'nt')
            timed_out = False
            try:
                process.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                timed_out = True
                if os.name == 'nt':
                    process.kill()
                else:
                    os.killpg(process.pid, signal.SIGKILL)
                process.wait(timeout=5)
            errors.seek(0)
            diagnostic = errors.read(8192)
        events = []
        if journal_path.exists():
            for line in journal_path.read_text(encoding='utf8').splitlines():
                try:
                    events.append(json.loads(line))
                except json.JSONDecodeError:
                    break
        passed = not timed_out and process.returncode == 0 and bool(events) and events[-1]['event'] == 'passed'
        dispatched = [event['index'] for event in events if event['event'] == 'dispatch']
        prefix = plan['actions'][:dispatched[-1] + 1] if dispatched else []
        return {'schema': 1, 'target': target, 'seed': plan['seed'],
                'status': 'passed' if passed else 'timeout' if timed_out else 'failed',
                'elapsed_seconds': time.monotonic() - started, 'exit_code': process.returncode,
                'subject_identity': subjects.identity(subject) if subject is not None else None,
                'plan': plan, 'replay': dict(plan, actions=prefix) if not passed else plan,
                'events': events, 'diagnostic': diagnostic}


def main(argv=None):
    subject_format = """
Operator subject contract (schema 1):
{
  "schema": 1, "id": "counter-lab", "target": "browser",
  "entry": "C:/absolute/repository/.scratch/counter.html",
  "sha256": "<SHA-256 of entry bytes>",
  "operations": [
    {"name": "increment", "action": "click", "locator": "#increment",
     "after": [{"locator": "#count", "property": "text", "min": 0, "max": 10}]}
  ],
  "invariants": [{"locator": "#count", "property": "text", "min": 0, "max": 10}]
}
Generate digest with: python -c "import hashlib,pathlib; print(hashlib.sha256(pathlib.Path('ENTRY').read_bytes()).hexdigest())"
Entries must resolve inside this repository's .scratch, including symlink resolution.
Browser accepts UTF-8 local HTML with inline code only; all network requests are aborted.
Browser actions: click, fill, check, uncheck, select. Fill/select require "values": ["a", "b"].
Browser observables: text, value, count (matching elements), checked, enabled.
Desktop target: "desktop"; trusted .py entry must export create_app() returning a withdrawn tkinter.Tk.
Desktop actions: invoke (Button/Checkbutton/Radiobutton), fill (Entry), select (Listbox).
Desktop locators are Tk widget paths, e.g. ".increment" or ".panel.count", not screen coordinates.
Desktop observables: text (widget text), value (Entry), count (Listbox rows), checked, enabled.
Desktop select values are decimal index strings. Desktop needs --trust-desktop-entrypoint.
Assertions require locator, property and one or more: equals, one_of, min, max.
Invariants run initially and after every operation; optional operation "after" predicates run after that operation.
Failed reports retain pinned subject/contract identities, observed values and the exact failing action prefix.
Replay revalidates entry bytes; changed entry code is rejected rather than silently replayed.
Examples:
  python evals/impact/fuzz.py --target browser --subject .scratch/subject.json --steps 50 --seed 17 --allow-disposable-targets --output .scratch/failure.json
  python evals/impact/fuzz.py --target desktop --subject .scratch/tk-subject.json --steps 50 --allow-disposable-targets --trust-desktop-entrypoint
  python evals/impact/fuzz.py --target desktop --replay .scratch/failure.json --allow-disposable-targets --trust-desktop-entrypoint
Python 3.10+ with Tk; browser additionally requires the pinned Playwright dependency.
For a local-only install: py -3 -m pip install --target .scratch/fuzz-python -r evals/impact/requirements-browser.txt
Fuzz workers automatically discover and prepend .scratch/fuzz-python to PYTHONPATH while preserving inherited paths.
No global dependency installation or browser download is required with installed Chrome/Edge.
"""
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False, formatter_class=argparse.RawDescriptionHelpFormatter, epilog=(
        'Examples: python evals/impact/fuzz.py --target browser --seed 17 --steps 100 '
        '--allow-disposable-targets --output .scratch/browser-fuzz.json; '
        'replay: add --replay .scratch/browser-fuzz.json. '
        'Desktop uses withdrawn Tk widgets via invoke(), never global input or focus. '
        'Browser requires Playwright and installed Chrome/Edge (or Playwright Chromium); '
        'uses a new headless process/profile and blocks all network requests. '
        'Operator targets: --subject contract.json. The entry must be an absolute path inside repository '
        '.scratch with pinned sha256. Browser HTML is loaded offline; desktop Python must export '
        'create_app() returning a withdrawn Tk root and requires --trust-desktop-entrypoint. '
        'Trusted Python runs with your process privileges, not a security sandbox. No URLs, CDP, profiles '
        'or real-user sessions. Use --subject-format for the complete JSON contract. '
        'Python 3.10+ with Tk required; repo-local .scratch/fuzz-python is auto-discovered. '
        'A replay accepts a saved report or schema-1 plan. Exit 0=pass, 1=failure/timeout, 2=invalid input.'))
    parser.add_argument('--subject-format', action='version', version=subject_format,
                        help='print the complete operator target contract and runtime setup')
    parser.add_argument('--target', choices=TARGETS, required=True)
    parser.add_argument('--seed', type=int, default=17)
    parser.add_argument('--steps', type=int, default=100)
    parser.add_argument('--timeout', type=float, default=30, help='whole process-tree deadline in seconds')
    parser.add_argument('--action-timeout', type=float, default=2, help='browser action deadline in seconds')
    parser.add_argument('--allow-disposable-targets', action='store_true', help='required explicit target opt-in')
    parser.add_argument('--replay', type=Path)
    parser.add_argument('--subject', type=Path, help='operator-owned disposable subject contract JSON')
    parser.add_argument('--trust-desktop-entrypoint', action='store_true',
                        help='acknowledge that operator Tk code is trusted arbitrary Python')
    parser.add_argument('--output', type=Path, help='save report including failing prefix and observed states')
    args = parser.parse_args(argv)
    try:
        plan = generate(args.seed, args.steps)
        if args.subject and args.replay:
            raise ValueError('--subject and --replay are mutually exclusive; replay retains its subject identity')
        if args.subject:
            plan = generate_subject(args.seed, args.steps, json.loads(args.subject.read_text(encoding='utf8')))
        if args.replay:
            value = json.loads(args.replay.read_text(encoding='utf8'))
            plan = value.get('replay', value) if isinstance(value, dict) else value
        result = run(args.target, plan, opt_in=args.allow_disposable_targets,
                     timeout=args.timeout, action_timeout=args.action_timeout,
                     trust_desktop=args.trust_desktop_entrypoint)
        serialized = json.dumps(result, ensure_ascii=False, indent=2)
        if args.output:
            args.output.write_text(serialized + '\n', encoding='utf8')
        print(serialized)
        return 0 if result['status'] == 'passed' else 1
    except (ValueError, OSError) as error:
        parser.error(str(error))


if __name__ == '__main__':
    if len(sys.argv) == 6 and sys.argv[1] == '--worker' and sys.argv[2] in TARGETS:
        if os.name == 'nt':
            from failures import windows_job
            job = windows_job(processes=48, memory_mb=3072)
        raise SystemExit(_worker(sys.argv[2], sys.argv[3], sys.argv[4], int(sys.argv[5])))
    raise SystemExit(main())
