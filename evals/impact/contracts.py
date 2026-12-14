"""Generate independent JSON-in/JSON-out consumer probes and run mutation evidence.

The specification contains a command, explicit examples and assumptions, and bounded
properties. Each command invocation receives one JSON value on stdin and must return
exactly one JSON value on stdout. Execution requires --trust-programs.
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
MAX_CASES = 256
PROBE = 'test_dmb_contract_probe.py'


def _json(value):
    return json.dumps(value, sort_keys=True, separators=(',', ':'), allow_nan=False)


def validate(spec):
    if not isinstance(spec, dict) or set(spec) != {'command', 'examples', 'assumptions', 'properties'}:
        raise ValueError('spec requires command, examples, assumptions and properties')
    command = spec['command']
    if not isinstance(command, list) or not command or any(not isinstance(x, str) or not x or '\x00' in x for x in command):
        raise ValueError('command must be a nonempty argv array')
    total = 0
    for name in ('examples', 'assumptions'):
        entries = spec[name]
        if not isinstance(entries, list):
            raise ValueError(name + ' must be an array')
        for entry in entries:
            if not isinstance(entry, dict) or set(entry) != {'input', 'output'}:
                raise ValueError(name + ' entries require input and output')
            _json(entry)
        total += len(entries)
    properties = spec['properties']
    if not isinstance(properties, list):
        raise ValueError('properties must be an array')
    for prop in properties:
        if not isinstance(prop, dict):
            raise ValueError('invalid property')
        if prop.get('kind') == 'integer_range':
            if set(prop) != {'kind', 'min', 'max', 'invalid'} or type(prop['min']) is not int or type(prop['max']) is not int or prop['min'] > prop['max'] or not isinstance(prop['invalid'], list):
                raise ValueError('integer_range requires integer min/max and invalid array')
            if prop['max'] - prop['min'] > MAX_CASES - 4:
                raise ValueError('integer range exceeds probe budget')
            if any(type(x) is int and prop['min'] <= x <= prop['max'] for x in prop['invalid']):
                raise ValueError('invalid inputs overlap integer range')
            total += prop['max'] - prop['min'] + 3 + len(prop['invalid'])
        elif prop.get('kind') == 'idempotent':
            if set(prop) != {'kind', 'inputs'} or not isinstance(prop['inputs'], list) or not prop['inputs']:
                raise ValueError('idempotent requires nonempty inputs')
            total += 2 * len(prop['inputs'])
        else:
            raise ValueError('unknown property kind')
        _json(prop)
    if not 0 < total <= MAX_CASES:
        raise ValueError('probe budget must be between 1 and 256 invocations')
    return spec


# This program is copied into the isolated repository and does not import evaluator code.
_PROBE = r'''import json, subprocess, sys
from pathlib import Path
SPEC = json.loads(SPEC_LITERAL)
MARKER = MARKER_LITERAL
def invalid(message):
    if MARKER:
        Path(MARKER).write_text(message, encoding='utf-8')
    raise AssertionError(message)
def encode(x):
    return json.dumps(x, sort_keys=True, separators=(',', ':'), allow_nan=False)
def observe(value):
    try:
        p = subprocess.run(SPEC['command'], input=encode(value), text=True, capture_output=True, timeout=5)
    except (OSError, subprocess.TimeoutExpired):
        invalid('program could not produce an observation')
    if p.returncode != 0:
        invalid('program failed: ' + p.stderr[-1000:])
    try:
        return json.loads(p.stdout, parse_constant=lambda x: (_ for _ in ()).throw(ValueError(x)))
    except (ValueError, TypeError):
        invalid('invalid JSON observation')
def equal(a, b):
    return encode(a) == encode(b)
def check(value, expected):
    actual = observe(value)
    if not equal(actual, expected):
        raise AssertionError('input %r expected %r observed %r' % (value, expected, actual))
for case in SPEC['examples'] + SPEC['assumptions']:
    check(case['input'], case['output'])
for prop in SPEC['properties']:
    if prop['kind'] == 'integer_range':
        lo, hi = prop['min'], prop['max']
        for n in range(lo - 1, hi + 2):
            check(n, lo <= n <= hi)
        for value in prop['invalid']:
            check(value, False)
    else:
        for value in prop['inputs']:
            first = observe(value)
            if not equal(first, observe(first)):
                raise AssertionError('idempotence violated for %r' % (value,))
print('contract probes passed')
'''


def generate(spec, marker=None):
    validate(spec)
    return _PROBE.replace('SPEC_LITERAL', repr(_json(spec)), 1).replace('MARKER_LITERAL', repr(marker), 1)


def _quote(word):
    if '"' in word or '\n' in word or '\r' in word:
        raise ValueError('unsupported character in executable path')
    return '"' + word.replace('\\', '/') + '"'


def validate_result(result, exit_code):
    if not isinstance(result, dict) or type(result.get('ok')) is not bool or not isinstance(result.get('mutants'), list):
        raise ValueError('invalid mutation observation')
    records = result['mutants']
    if any(not isinstance(r, dict) or r.get('status') not in ('killed', 'survived', 'invalid', 'timeout') for r in records):
        raise ValueError('invalid mutant status')
    killed = sum(r['status'] == 'killed' for r in records)
    invalid = sum(r['status'] == 'invalid' for r in records)
    survivors = sum(r['status'] == 'survived' for r in records)
    timeouts = sum(r['status'] == 'timeout' for r in records)
    if (type(result.get('killed')) is not int or result['killed'] != killed or
            type(result.get('invalid')) is not int or result['invalid'] != invalid or
            not all(isinstance(result.get(k), list) for k in ('survived', 'survived_boundary', 'timeouts', 'violations')) or
            len(result['survived']) + len(result['survived_boundary']) != survivors or len(result['timeouts']) != timeouts or
            exit_code not in (0, 1) or (exit_code == 0) != result['ok']):
        raise ValueError('inconsistent mutation observation')
    return bool(result['ok'] and not result['violations'] and killed > 0 and not invalid and not survivors and not timeouts)

def run(root, base, spec, *, trust_programs=False, dmb='dmb', max_mutants=8, timeout=30):
    validate(spec)
    if not trust_programs:
        raise ValueError('executing trusted programs requires --trust-programs')
    if not isinstance(base, str) or not base or base.startswith('-'):
        raise ValueError('base must be a git revision')
    if type(max_mutants) is not int or not 1 <= max_mutants <= 100 or type(timeout) is not int or not 1 <= timeout <= 300:
        raise ValueError('invalid mutation limits')
    root = Path(root).resolve(strict=True)
    scratch = ROOT / '.scratch' / 'tmp'
    scratch.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='contracts-', dir=scratch) as temp:
        clone = Path(temp) / 'repo'
        env = os.environ.copy()
        env.update(TMPDIR=str(scratch), TMP=str(scratch), TEMP=str(scratch), GIT_TERMINAL_PROMPT='0')
        subprocess.run(['git', 'clone', '--quiet', '--no-hardlinks', '--', str(root), str(clone)],
                       check=True, env=env, capture_output=True, timeout=timeout)
        listing = subprocess.run(['git', '-C', str(root), 'ls-files', '-z', '--cached', '--others', '--exclude-standard'],
                                 check=True, env=env, capture_output=True, timeout=timeout).stdout
        paths = set(os.fsdecode(p) for p in listing.split(b'\0') if p)
        if PROBE in paths or (root / PROBE).exists():
            raise ValueError('reserved probe filename already exists')
        for name in paths:
            src, dst = root / name, clone / name
            if src.is_symlink():
                raise ValueError('symlinks are not supported in isolated inputs')
            if src.is_file():
                dst.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(src, dst)
            elif dst.is_file() or dst.is_symlink():
                dst.unlink()
        marker = Path(temp) / 'invalid-observation'
        (clone / PROBE).write_text(generate(spec, str(marker)), encoding='utf-8')
        cmd = [_quote(sys.executable), '-B', PROBE]
        gate = subprocess.run([dmb, 'gate', 'mutate', 'run', '--root', str(clone), '--base', base,
                               '--test-cmd', ' '.join(cmd), '--max-mutants', str(max_mutants),
                               '--timeout', str(timeout), '--min-score', '1', '--json'],
                              capture_output=True, text=True, env=env,
                              timeout=timeout * (max_mutants * 4 + 2) + 30)
        try:
            result = json.loads(gate.stdout)
        except ValueError as error:
            raise ValueError('invalid mutation gate JSON: ' + gate.stderr[-1000:]) from error
        passed = validate_result(result, gate.returncode)
        invalid_observation = marker.read_text(encoding='utf-8') if marker.exists() else None
        return {'ok': passed and invalid_observation is None, 'gate': result,
                'invalid_observation': invalid_observation}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('--root', required=True)
    parser.add_argument('--base', required=True)
    parser.add_argument('--spec', required=True, help='JSON consumer contract')
    parser.add_argument('--trust-programs', action='store_true')
    parser.add_argument('--dmb', default='dmb')
    parser.add_argument('--max-mutants', type=int, default=8)
    parser.add_argument('--timeout', type=int, default=30)
    args = parser.parse_args(argv)
    try:
        spec = json.loads(Path(args.spec).read_text(encoding='utf-8'))
        result = run(args.root, args.base, spec, trust_programs=args.trust_programs,
                     dmb=args.dmb, max_mutants=args.max_mutants, timeout=args.timeout)
    except (ValueError, OSError, subprocess.SubprocessError) as error:
        parser.exit(2, str(error) + '\n')
    print(json.dumps(result, sort_keys=True))
    return 0 if result['ok'] else 1


if __name__ == '__main__':
    sys.exit(main())
