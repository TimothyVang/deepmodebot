"""Single-use approved local file deployment and health-based rollback.

A trusted local Python probe receives the target path and prints JSON with a
finite numeric ``value``. Higher values are worse; probe errors are not health.
"""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import subprocess
import sys
import time
import uuid


def _canonical(value):
    return json.dumps(value, sort_keys=True, separators=(',', ':'), allow_nan=False).encode()


def _hash(data):
    return hashlib.sha256(data).hexdigest()


def _file(path):
    p = Path(path)
    if p.is_symlink() or not p.is_file():
        raise ValueError(f'expected a regular non-symlink file: {p}')
    return p.read_bytes()


def _absolute(path):
    p = Path(path).absolute()
    if p.resolve() != p:
        raise ValueError(f'symlinked or non-normalized path: {p}')
    return str(p)


def _sync_dir(path):
    if os.name != 'nt':
        fd = os.open(path, os.O_RDONLY)
        try:
            os.fsync(fd)
        finally:
            os.close(fd)


def _write_exclusive(path, data):
    with open(path, 'xb') as f:
        f.write(data)
        f.flush()
        os.fsync(f.fileno())
    _sync_dir(Path(path).parent)


def _replace(path, data):
    path = Path(path)
    temp = path.with_name('.' + path.name + '.' + uuid.uuid4().hex + '.tmp')
    try:
        _write_exclusive(temp, data)
        if path.exists():
            os.chmod(temp, path.stat().st_mode)
        os.replace(temp, path)
        _sync_dir(path.parent)
    finally:
        if temp.exists():
            temp.unlink()


def create_approval(target, deploy, rollback, probe, expires, duration, interval, threshold, baseline_max):
    paths = {name: _absolute(path) for name, path in
             (('target', target), ('deploy', deploy), ('rollback', rollback), ('probe', probe))}
    if len(set(paths.values())) != 4:
        raise ValueError('target, deploy, rollback and probe must be distinct')
    values = [float(expires), float(duration), float(interval), float(threshold), float(baseline_max)]
    if not all(math.isfinite(x) for x in values) or values[0] <= time.time() or min(values[1:4]) <= 0:
        raise ValueError('expiry must be future and duration, interval and threshold positive')
    contents = {name: _file(path) for name, path in paths.items()}
    if contents['target'] != contents['rollback']:
        raise ValueError('rollback artifact must match the current target')
    if contents['deploy'] == contents['rollback']:
        raise ValueError('deployment must change the target')
    return {'schema': 1, 'paths': paths, 'sha256': {k: _hash(v) for k, v in contents.items()},
            'expires': values[0], 'duration': values[1], 'interval': values[2], 'threshold': values[3],
            'baseline_max': values[4], 'nonce': uuid.uuid4().hex}


def approval_digest(approval):
    return _hash(_canonical(approval))


def _probe(approval, timeout):
    result = subprocess.run([sys.executable, approval['paths']['probe'], approval['paths']['target']],
                            capture_output=True, timeout=timeout, check=True)
    value = json.loads(result.stdout)['value']
    if isinstance(value, bool) or not isinstance(value, (float, int)) or not math.isfinite(value):
        raise ValueError('probe value must be a finite number')
    return value


def _verify(approval, target_hash):
    if time.time() >= approval['expires']:
        raise ValueError('approval expired')
    for name, path in approval['paths'].items():
        if _absolute(path) != path or _hash(_file(path)) != (target_hash if name == 'target' else approval['sha256'][name]):
            raise ValueError(f'{name} drifted')


def run(approval, digest):
    if approval_digest(approval) != digest:
        raise ValueError('approval digest mismatch')
    paths = approval['paths']
    if set(paths) != {'target', 'deploy', 'rollback', 'probe'} or set(approval['sha256']) != set(paths):
        raise ValueError('invalid approval')
    if approval['schema'] != 1 or len(set(paths.values())) != 4:
        raise ValueError('invalid approval')
    numbers = [approval[k] for k in ('expires', 'duration', 'interval', 'threshold', 'baseline_max')]
    if any(isinstance(x, bool) or not isinstance(x, (int, float)) or not math.isfinite(x) for x in numbers) or min(numbers[1:4]) <= 0:
        raise ValueError('invalid approval parameters')
    target = _absolute(paths['target'])
    lock = Path(target + '.recovery-lock')
    receipt_path = Path(target + '.recovery-' + digest + '.json')
    if str(receipt_path) in paths.values():
        raise ValueError('receipt conflicts with approved files')
    lock.mkdir()
    receipt = {'approval': digest, 'state': 'started', 'target': target}
    created = False
    try:
        _write_exclusive(receipt_path, _canonical(receipt))
        created = True
        def record(state, **extra):
            receipt.update(state=state, **extra)
            _replace(receipt_path, _canonical(receipt))

        _verify(approval, approval['sha256']['target'])
        baseline = _probe(approval, min(approval['interval'], approval['expires'] - time.time()))
        _verify(approval, approval['sha256']['target'])
        if baseline > approval['baseline_max']:
            raise ValueError('baseline is not healthy')
        if time.time() + approval['duration'] >= approval['expires']:
            raise ValueError('approval expires before monitoring deadline')
        deploy = _file(paths['deploy'])
        if _hash(deploy) != approval['sha256']['deploy']:
            raise ValueError('deploy drifted')
        record('deploying', baseline=baseline)
        _replace(target, deploy)
        record('monitoring')
        deadline = time.monotonic() + approval['duration']
        while time.monotonic() < deadline:
            _verify(approval, approval['sha256']['deploy'])
            value = _probe(approval, max(0.001, min(approval['interval'], deadline - time.monotonic())))
            _verify(approval, approval['sha256']['deploy'])
            if value - baseline >= approval['threshold']:
                rollback = _file(paths['rollback'])
                if _hash(rollback) != approval['sha256']['rollback']:
                    raise ValueError('rollback drifted')
                record('rolling_back', observed=value)
                _verify(approval, approval['sha256']['deploy'])
                _replace(target, rollback)
                record('rolled_back', observed=value)
                return receipt
            time.sleep(min(approval['interval'], max(0, deadline - time.monotonic())))
        _verify(approval, approval['sha256']['deploy'])
        record('healthy', baseline=baseline)
        return receipt
    except Exception as exc:
        if created:
            record('error', failed_phase=receipt['state'], error=f'{type(exc).__name__}: {exc}')
        raise
    finally:
        lock.rmdir()


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    sub = parser.add_subparsers(dest='command', required=True)
    approve = sub.add_parser('approve', allow_abbrev=False)
    for name in ('target', 'deploy', 'rollback', 'probe', 'output'):
        approve.add_argument('--' + name, required=True)
    approve.add_argument('--expires', type=float, required=True, help='Unix timestamp')
    for name in ('duration', 'interval', 'threshold', 'baseline-max'):
        approve.add_argument('--' + name, type=float, required=True)
    execute = sub.add_parser('run', allow_abbrev=False)
    for name in ('approval', 'digest'):
        execute.add_argument('--' + name, required=True)
    args = parser.parse_args(argv)
    if args.command == 'approve':
        manifest = create_approval(args.target, args.deploy, args.rollback, args.probe,
                                   args.expires, args.duration, args.interval, args.threshold, args.baseline_max)
        output = _absolute(args.output)
        if output in manifest['paths'].values():
            raise ValueError('approval must be separate from approved files')
        _write_exclusive(output, _canonical(manifest))
        print(approval_digest(manifest))
    else:
        manifest = json.loads(_file(args.approval))
        print(json.dumps(run(manifest, args.digest), sort_keys=True))


if __name__ == '__main__':
    main()
