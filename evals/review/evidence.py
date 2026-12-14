"""Offline review evidence with independently authorized consumer verification."""
import hashlib
import json
import math
import os
import re
import subprocess
import tempfile
import threading
import time
import sys
from pathlib import Path, PurePosixPath

ROOT = Path(__file__).resolve().parents[2]
OID = re.compile(r'(?:[0-9a-f]{40}|[0-9a-f]{64})\Z')
MAX_BYTES = 16 * 1024 * 1024
MAX_FILES = 10000
COMMAND_FIELDS = {
    'text_contains': {'type', 'path', 'text'},
    'json_equals': {'type', 'path', 'pointer', 'expected'},
    'python_compiles': {'type', 'path'},
    'consumer_verifier': {'type', 'test_id'},
}


def canonical_digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(',', ':'),
                                     ensure_ascii=False, allow_nan=False).encode()).hexdigest()


def _relative(value):
    if (not isinstance(value, str) or not value or '\\' in value or ':' in value
            or re.search(r'[\x00-\x1f<>"|?*]', value) or value != str(PurePosixPath(value))
            or PurePosixPath(value).is_absolute() or '..' in PurePosixPath(value).parts
            or any(part.casefold() == '.git' for part in PurePosixPath(value).parts)
            or any(part.endswith(('.', ' ')) or re.fullmatch(r'(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\..*)?', part, re.I)
                   for part in PurePosixPath(value).parts)):
        raise ValueError('paths must be portable, canonical repository-relative files')
    return value


def _git(repo, *args, deadline=None):
    remaining = 30 if deadline is None else deadline - time.monotonic()
    if remaining <= 0:
        raise TimeoutError('evidence deadline exceeded')
    env = {k: v for k, v in os.environ.items() if not k.startswith('GIT_')}
    env.update(GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL=os.devnull, GIT_TERMINAL_PROMPT='0',
               GIT_OPTIONAL_LOCKS='0', GIT_NO_REPLACE_OBJECTS='1')
    try:
        proc = subprocess.run(['git', '-c', 'core.hooksPath=' + os.devnull,
                               '-c', 'core.fsmonitor=false', '-c', 'core.untrackedCache=false',
                               '-C', str(Path(repo).resolve()), *args],
                              env=env, capture_output=True, timeout=remaining)
    except subprocess.TimeoutExpired as exc:
        raise TimeoutError('Git evidence deadline exceeded') from exc
    if proc.returncode:
        raise RuntimeError(proc.stderr.decode('utf-8', errors='replace').strip() or 'Git object unavailable')
    return proc.stdout


def _commit(repo, oid, deadline=None):
    if not isinstance(oid, str) or not OID.fullmatch(oid):
        raise ValueError('base and head require full lowercase commit object IDs')
    resolved = _git(repo, 'rev-parse', '--verify', oid + '^{commit}', deadline=deadline).decode().strip()
    if resolved != oid:
        raise ValueError('revision must identify a commit, not a tag')
    return oid


def _entries(repo, oid, deadline=None):
    rows = _git(repo, 'ls-tree', '-rz', '--full-tree', oid, deadline=deadline).split(b'\0')
    entries = []
    folded = set()
    for row in rows:
        if not row:
            continue
        metadata, raw_path = row.split(b'\t', 1)
        mode, kind, blob = metadata.decode('ascii').split()
        path = _relative(raw_path.decode('utf-8'))
        if mode not in {'100644', '100755'} or kind != 'blob':
            raise RuntimeError('unsupported symlink or submodule in isolated worktree: ' + path)
        if path.casefold() in folded:
            raise RuntimeError('case-colliding worktree path: ' + path)
        folded.add(path.casefold())
        entries.append((path, blob, mode))
        if len(entries) > MAX_FILES:
            raise RuntimeError('worktree exceeds file admission limit')
    return entries


def _snapshot(repo, oid, destination, deadline):
    total = 0
    for path, blob, mode in _entries(repo, oid, deadline):
        size = int(_git(repo, 'cat-file', '-s', blob, deadline=deadline))
        total += size
        if total > MAX_BYTES:
            raise RuntimeError('worktree exceeds byte admission limit')
        data = _git(repo, 'cat-file', 'blob', blob, deadline=deadline)
        target = destination / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
        target.chmod(0o755 if mode == '100755' else 0o644)


def _validate_plan(plan, approval):
    if not isinstance(plan, dict):
        raise ValueError('reproduction plan must be an object')
    if canonical_digest(plan) != approval:
        raise ValueError('operator approval must equal the canonical plan SHA-256')
    if (set(plan) != {'schema', 'case_id', 'finding_sha256', 'base', 'head', 'commands'}
            or plan['schema'] != 1 or not isinstance(plan['commands'], list)
            or not 1 <= len(plan['commands']) <= 100):
        raise ValueError('invalid typed reproduction plan')
    for command in plan['commands']:
        if (not isinstance(command, dict) or not isinstance(command.get('type'), str)
                or set(command) != COMMAND_FIELDS.get(command['type'], set())):
            raise ValueError('unsupported command or unknown command fields; shell execution is forbidden')
        if command['type'] == 'consumer_verifier':
            if not isinstance(command['test_id'], str) or not command['test_id'].strip():
                raise ValueError('consumer verifier requires a test identity')
        else:
            _relative(command['path'])
        if command['type'] == 'text_contains' and (not isinstance(command['text'], str) or not command['text']):
            raise ValueError('text_contains requires nonempty text')
        if command['type'] == 'json_equals':
            pointer = command['pointer']
            if not isinstance(pointer, str) or (pointer and not pointer.startswith('/')) or re.search(r'~(?![01])', pointer):
                raise ValueError('json_equals requires a canonical JSON pointer')


def _probe(root, command):
    path = root / command['path']
    if not path.is_file() or path.is_symlink():
        raise RuntimeError('required probe input is missing: ' + command['path'])
    data = path.read_bytes()
    kind = command['type']
    if kind == 'python_compiles':
        try:
            compile(data, command['path'], 'exec', dont_inherit=True)
            return True
        except (SyntaxError, ValueError, UnicodeError):
            return False
    if kind == 'text_contains':
        return command['text'] in data.decode('utf-8')
    try:
        value = json.loads(data)
    except (ValueError, UnicodeError):
        return False
    if command['pointer']:
        for token in command['pointer'][1:].split('/'):
            token = token.replace('~1', '/').replace('~0', '~')
            if isinstance(value, list):
                if not re.fullmatch(r'0|[1-9][0-9]*', token) or int(token) >= len(value):
                    return False
                value = value[int(token)]
            elif isinstance(value, dict) and token in value:
                value = value[token]
            else:
                return False
    return canonical_digest(value) == canonical_digest(command['expected'])


def _approved_consumer(plan, verifier, approval):
    selected = [c for c in plan['commands'] if c['type'] == 'consumer_verifier']
    if not selected:
        if verifier is not None or approval is not None:
            raise ValueError('verifier authorization supplied without a consumer command')
        return None
    if (not isinstance(verifier, dict)
            or set(verifier) != {'schema', 'script', 'script_sha256', 'test_id', 'finding_sha256', 'base', 'head'}
            or verifier['schema'] != 1 or canonical_digest(verifier) != approval
            or any(verifier.get(key) != plan.get(key) for key in ('finding_sha256', 'base', 'head'))):
        raise ValueError('consumer execution requires independent verifier approval')
    if any(c['test_id'] != verifier['test_id'] for c in selected):
        raise ValueError('consumer test identity differs from independent authorization')
    return True


def _authorized_verifier(repo, verifier, approval, plan):
    if not _approved_consumer(plan, verifier, approval):
        return None
    path = Path(verifier['script'])
    if not path.is_absolute() or path.resolve().is_relative_to(Path(repo).resolve()):
        raise ValueError('operator verifier must reside outside the reviewed repository')
    data = path.read_bytes()
    if len(data) > MAX_BYTES or hashlib.sha256(data).hexdigest() != verifier['script_sha256']:
        raise ValueError('operator verifier bytes differ from authorized digest')
    return data


def _tree_digest(root):
    entries = []
    for path in sorted(root.rglob('*')):
        relative = path.relative_to(root).as_posix()
        if path.is_symlink():
            raise RuntimeError('consumer verifier mutated snapshot into a symlink')
        entries.append((relative, 'directory' if path.is_dir() else hashlib.sha256(path.read_bytes()).hexdigest(),
                        path.stat().st_mode))
    return canonical_digest(entries)


def _consumer_probe(root, script, test_id, deadline):
    env = {k: os.environ[k] for k in ('SYSTEMROOT', 'WINDIR', 'PATH', 'LANG', 'LC_ALL') if k in os.environ}
    remaining = deadline - time.monotonic()
    if remaining <= 0:
        raise TimeoutError('consumer verifier deadline exceeded')
    before = _tree_digest(root)
    with tempfile.TemporaryDirectory(prefix='consumer-tmp-', dir=root.parent) as temporary:
        env.update(TMPDIR=temporary, TMP=temporary, TEMP=temporary, HOME=temporary, USERPROFILE=temporary,
                   PYTHONDONTWRITEBYTECODE='1', PYTHONNOUSERSITE='1')
        proc = subprocess.Popen([sys.executable, '-I', '-B', str(script), '--worktree', str(root),
                                 '--test-id', test_id], cwd=temporary, env=env,
                                stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                creationflags=getattr(subprocess, 'CREATE_NO_WINDOW', 0))
        outputs = [bytearray(), bytearray()]
        overflow = threading.Event()

        def drain(stream, output):
            try:
                while True:
                    chunk = stream.read(4096)
                    if not chunk:
                        break
                    if len(output) + len(chunk) > 65536:
                        overflow.set()
                        proc.kill()
                        break
                    output.extend(chunk)
            finally:
                stream.close()

        threads = [threading.Thread(target=drain, args=(stream, output), daemon=True)
                   for stream, output in zip((proc.stdout, proc.stderr), outputs)]
        for thread in threads:
            thread.start()
        try:
            proc.wait(timeout=max(0.001, deadline - time.monotonic()))
        except subprocess.TimeoutExpired as exc:
            proc.kill()
            proc.wait()
            raise TimeoutError('consumer verifier timed out') from exc
        finally:
            for thread in threads:
                thread.join(timeout=max(0, deadline - time.monotonic()))
        if any(thread.is_alive() for thread in threads):
            raise RuntimeError('consumer verifier left output streams open')
        if overflow.is_set():
            raise RuntimeError('consumer verifier exceeded 64 KiB output limit')
        if _tree_digest(root) != before:
            raise RuntimeError('consumer verifier mutated the isolated snapshot')
        if proc.returncode != 0:
            raise RuntimeError('consumer verifier failed its result contract: exit ' + str(proc.returncode))
        try:
            result = json.loads(outputs[0])
        except (ValueError, UnicodeError) as exc:
            raise RuntimeError('consumer verifier must return one JSON result') from exc
        if (not isinstance(result, dict) or set(result) != {'schema', 'test_id', 'passed'}
                or result['schema'] != 1 or result['test_id'] != test_id or type(result['passed']) is not bool):
            raise RuntimeError('consumer verifier returned an invalid result contract')
        return result['passed']


def _require_reviewed_revisions(record, evidence):
    bindings = record.get('context_bindings')
    binding = bindings.get(evidence['case_id']) if isinstance(bindings, dict) else None
    if not isinstance(binding, dict):
        raise ValueError('reproduction requires a review context binding for this case')
    for side in ('base', 'head'):
        oid = binding.get(side)
        if not isinstance(oid, str) or not OID.fullmatch(oid) or evidence[side] != oid:
            raise ValueError(f'reproduction {side} must match the pinned review context binding')


def reproduce(repo, record, plan, approval, work_root, *, timeout=30, verifier=None, verifier_approval=None):
    _validate_plan(plan, approval)
    verifier_bytes = _authorized_verifier(repo, verifier, verifier_approval, plan)
    if isinstance(timeout, bool) or not isinstance(timeout, (int, float)) or not math.isfinite(timeout) or timeout <= 0:
        raise ValueError('timeout must be positive and finite')
    matches = [finding for result in record.get('results', [])
               if result.get('case_id') == plan['case_id'] and result.get('status') == 'valid'
               for finding in result.get('findings', [])
               if canonical_digest(finding) == plan['finding_sha256']]
    if len(matches) != 1:
        raise ValueError('plan must bind exactly one valid existing review finding')
    _require_reviewed_revisions(record, plan)
    deadline = time.monotonic() + timeout
    receipt = {'schema': 1, 'run_sha256': canonical_digest(record), 'plan_sha256': approval,
               'finding_sha256': plan['finding_sha256'], 'case_id': plan['case_id'],
               'base': plan['base'], 'head': plan['head'], 'commands': plan['commands'],
               'base_outcomes': [], 'head_outcomes': [], 'status': 'blocked',
               'actionable': False, 'blocker': None,
               'verifier': verifier, 'verifier_approval_sha256': verifier_approval}
    work_root = Path(work_root).resolve()
    work_root.mkdir(parents=True, exist_ok=True)
    try:
        for oid in (plan['base'], plan['head']):
            _commit(repo, oid, deadline)
        with tempfile.TemporaryDirectory(prefix='reproduce-', dir=work_root) as temporary:
            script = Path(temporary) / 'operator-verifier.py'
            if verifier_bytes is not None:
                script.write_bytes(verifier_bytes)
            for side in ('base', 'head'):
                tree = Path(temporary) / side
                tree.mkdir()
                _snapshot(repo, plan[side], tree, deadline)
                for _ in range(2):
                    outcomes = []
                    for command in plan['commands']:
                        if time.monotonic() >= deadline:
                            raise TimeoutError('probe deadline exceeded')
                        if command['type'] == 'consumer_verifier':
                            if hashlib.sha256(script.read_bytes()).hexdigest() != verifier['script_sha256']:
                                raise RuntimeError('authorized verifier bytes changed during execution')
                            outcomes.append(_consumer_probe(tree, script, command['test_id'], deadline))
                            if hashlib.sha256(script.read_bytes()).hexdigest() != verifier['script_sha256']:
                                raise RuntimeError('consumer verifier mutated its authorized executable')
                        else:
                            outcomes.append(_probe(tree, command))
                        if time.monotonic() >= deadline:
                            raise TimeoutError('probe deadline exceeded')
                    receipt[side + '_outcomes'].append(outcomes)
        receipt['status'] = _behavior_status(receipt)
        receipt['actionable'] = receipt['status'] == 'reproduced'
    except (OSError, RuntimeError, UnicodeError, TimeoutError) as exc:
        receipt['blocker'] = {'kind': 'timeout' if isinstance(exc, TimeoutError) else 'input_unavailable',
                              'message': str(exc), 'action': 'supply pinned readable inputs or increase the explicit deadline'}
    receipt['receipt_sha256'] = canonical_digest(receipt)
    return receipt


def change_binding(repo, base, head, context, dependencies, file_dependencies=None):
    _commit(repo, base)
    _commit(repo, head)
    if not isinstance(context, list) or len(set(context)) != len(context):
        raise ValueError('context must be a unique list of repository paths')
    if not isinstance(dependencies, dict) or any(not isinstance(k, str) or not isinstance(v, str) or not k or not v
                                                 for k, v in dependencies.items()):
        raise ValueError('dependencies must map names to exact nonempty version or digest bindings')
    trees = {side: {path: {'blob': blob, 'mode': mode} for path, blob, mode in _entries(repo, oid)}
             for side, oid in [('base', base), ('head', head)]}
    if file_dependencies is None:
        file_dependencies = {}
    if not isinstance(file_dependencies, dict):
        raise ValueError('file_dependencies must map reviewed files to explicit dependency path lists')
    for path, dependency_paths in file_dependencies.items():
        _relative(path)
        if (not isinstance(dependency_paths, list) or not all(isinstance(dep, str) for dep in dependency_paths)
                or len(set(dependency_paths)) != len(dependency_paths)):
            raise ValueError('file dependency paths must be unique lists')
        for dep in dependency_paths:
            _relative(dep)
            if dep not in trees['head'] and dep not in trees['base']:
                raise ValueError('declared dependency absent from pinned trees: ' + dep)
        if path not in trees['head'] and path not in trees['base']:
            raise ValueError('reviewed file absent from pinned trees: ' + path)
    files = {path: {'base_blob': trees['base'].get(path, {}).get('blob'),
                    'head_blob': trees['head'].get(path, {}).get('blob'),
                    'base_mode': trees['base'].get(path, {}).get('mode'),
                    'head_mode': trees['head'].get(path, {}).get('mode'),
                    'dependencies': {dep: trees['head'].get(dep) for dep in sorted(file_dependencies[path])}
                    if path in file_dependencies else None}
             for path in sorted(trees['base'].keys() | trees['head'].keys())}
    contexts = {}
    for path in sorted(context):
        _relative(path)
        contexts[path] = {side: trees[side].get(path) for side in ('base', 'head')}
        if all(value is None for value in contexts[path].values()):
            raise ValueError('context input absent from both pinned trees: ' + path)
    patch = _git(repo, 'diff', '--no-ext-diff', '--no-textconv', '--binary', '--full-index',
                 '--no-renames', '--no-color', '--src-prefix=a/', '--dst-prefix=b/',
                 '--diff-algorithm=myers', '--no-indent-heuristic', base, head, '--')
    changed = sorted(path for path in trees['base'].keys() | trees['head'].keys()
                     if trees['base'].get(path) != trees['head'].get(path))
    return {'schema': 1, 'base': base, 'head': head,
            'patch_sha256': hashlib.sha256(patch).hexdigest(), 'changed_paths': changed,
            'context': contexts, 'dependencies': dict(sorted(dependencies.items())), 'files': files}


def incremental(previous, current, diagnostics=None):
    if not isinstance(previous, dict) or not isinstance(current, dict):
        raise ValueError('incremental bindings must be objects')
    fields = ('schema', 'base', 'head', 'patch_sha256', 'changed_paths', 'context', 'dependencies', 'files')
    stale = [key for key in fields if key not in previous or key not in current or previous[key] != current[key]]
    for binding in (previous, current):
        valid = (type(binding.get('schema')) is int and binding['schema'] == 1
                 and all(isinstance(binding.get(key), str) and OID.fullmatch(binding[key]) for key in ('base', 'head'))
                 and isinstance(binding.get('patch_sha256'), str)
                 and re.fullmatch(r'[0-9a-f]{64}', binding['patch_sha256'])
                 and isinstance(binding.get('changed_paths'), list)
                 and all(isinstance(path, str) for path in binding['changed_paths'])
                 and isinstance(binding.get('context'), dict)
                 and isinstance(binding.get('dependencies'), dict)
                 and isinstance(binding.get('files'), dict))
        if not valid:
            stale.append('invalid_binding')
            break
    if set(previous) != set(fields) or set(current) != set(fields):
        stale.append('binding_schema')
    diagnostics = [] if diagnostics is None else diagnostics
    if not isinstance(diagnostics, list) or not all(isinstance(item, dict) for item in diagnostics):
        raise ValueError('incremental diagnostics must be a list of finding records')
    mode = 'full' if stale else 'reuse'
    carried = []
    review_paths = set(current.get('changed_paths', []))
    independent = (not any(key in stale for key in ('schema', 'context', 'dependencies', 'invalid_binding', 'binding_schema'))
                   and previous.get('head') == current.get('base'))
    if stale and independent:
        mode = 'delta'
        for finding in diagnostics:
            path = finding.get('file')
            old_file = previous['files'].get(path)
            new_file = current['files'].get(path)
            if (isinstance(old_file, dict) and isinstance(new_file, dict)
                    and old_file.get('head_blob') is not None
                    and old_file.get('head_blob') == new_file.get('head_blob')
                    and old_file.get('head_mode') == new_file.get('head_mode')
                    and isinstance(old_file.get('dependencies'), dict)
                    and old_file['dependencies'] == new_file.get('dependencies')):
                diagnostic = {key: finding[key] for key in ('id', 'file', 'line', 'severity', 'claim', 'evidence') if key in finding}
                carried.append({'finding': diagnostic, 'source_head': previous['head'],
                                'target_head': current['head'], 'approval': False})
            elif isinstance(path, str):
                review_paths.add(_relative(path))
    if mode == 'full':
        review_paths.update(previous.get('changed_paths', []))
        review_paths.update(item['file'] for item in diagnostics if isinstance(item.get('file'), str))
    elif mode == 'reuse':
        review_paths.clear()
    return {'mode': mode, 'stale_fields': stale, 'binding_sha256': canonical_digest(current),
            'carry_forward': carried, 'review_paths': sorted(review_paths),
            'carry_votes': False, 'carry_approval': False,
            'review_base': current.get('base'), 'review_head': current.get('head')}


def _behavior_status(receipt):
    indices = [index for index, command in enumerate(receipt['commands'])
               if command['type'] == 'consumer_verifier']
    if not indices:
        return 'inconclusive'
    base = [[row[index] for index in indices] for row in receipt['base_outcomes']]
    head = [[row[index] for index in indices] for row in receipt['head_outcomes']]
    if base[0] != base[1] or head[0] != head[1]:
        return 'inconclusive'
    if all(base[0]) and not all(head[0]):
        return 'reproduced'
    if not all(base[0]) and all(head[0]):
        return 'fixed'
    return 'inconclusive'


def _verified_receipt(receipt):
    data = {k: v for k, v in receipt.items() if k != 'receipt_sha256'}
    if receipt.get('receipt_sha256') != canonical_digest(data):
        raise ValueError('reproduction receipt digest mismatch')
    _validate_plan({k: receipt[k] for k in ('schema', 'case_id', 'finding_sha256', 'base', 'head', 'commands')},
                   receipt.get('plan_sha256'))
    _approved_consumer(receipt, receipt.get('verifier'), receipt.get('verifier_approval_sha256'))
    status = receipt.get('status')
    if status not in {'reproduced', 'fixed', 'inconclusive', 'blocked'}:
        raise ValueError('invalid reproduction status')
    if receipt.get('actionable') is not (status == 'reproduced'):
        raise ValueError('reproduction actionability contradicts its status')
    if status != 'blocked':
        base, head = receipt.get('base_outcomes'), receipt.get('head_outcomes')
        count = len(receipt['commands'])
        if any(not isinstance(rows, list) or len(rows) != 2
               or any(not isinstance(row, list) or len(row) != count or any(type(v) is not bool for v in row) for row in rows)
               for rows in (base, head)):
            raise ValueError('incomplete reproduction trials')
        if status != _behavior_status(receipt):
            raise ValueError('reproduction status contradicts trial outcomes')
    return status


def convergence(previous, binding, findings, scope, resolutions, max_rounds=3):
    if (not isinstance(previous, dict) or not isinstance(binding, dict) or not isinstance(findings, list)
            or not all(isinstance(f, dict) for f in findings) or not isinstance(scope, list)
            or not isinstance(resolutions, list)):
        raise ValueError('invalid convergence inputs')
    if type(max_rounds) is not int or max_rounds < 1:
        raise ValueError('max_rounds must be a positive integer')
    for path in scope:
        _relative(path)
    open_items = {canonical_digest(f): f for f in previous.get('open_blockers', [])}
    for finding in findings:
        if finding.get('severity') in {'P0', 'P1'}:
            open_items[canonical_digest(finding)] = finding
    for receipt in resolutions:
        if (_verified_receipt(receipt) != 'fixed' or receipt.get('base') != previous['binding']['head']
                or receipt.get('head') != binding['head']):
            raise ValueError('resolution must prove a fixed blocker between the previous and current heads')
        if receipt['finding_sha256'] not in open_items:
            raise ValueError('resolution refers to an unknown blocker')
        del open_items[receipt['finding_sha256']]
    creep = sorted(set(binding.get('changed_paths', [])) - set(scope))
    previous_round = previous.get('round', 0)
    if type(previous_round) is not int or previous_round < 0:
        raise ValueError('invalid previous review round')
    round_number = previous_round + 1
    stale = incremental(previous.get('binding', {}), binding)
    converged = not open_items and not creep and stale['mode'] == 'reuse' and not findings
    status = ('scope_creep' if creep else 'converged' if converged else
              'exhausted' if round_number > max_rounds else 'continue')
    return {'schema': 1, 'binding': binding, 'round': round_number, 'status': status,
            'converged': converged, 'open_blockers': list(open_items.values()),
            'scope_creep': creep, 'review': stale}


def reliability(run, adjudication, corpus, run_digest, reproductions):
    if __package__:
        from .run import score_data
    else:
        from run import score_data
    metrics = score_data(run, adjudication, corpus, run_digest)
    positive = set()
    for case in adjudication['cases']:
        mapped = set()
        for row in case['findings']:
            if row['adjudication'] == 'true_positive' and row['maps_to'] not in mapped:
                positive.add((case['case_id'], row['finding_sha256']))
                mapped.add(row['maps_to'])
    known = {(case['case_id'], row['finding_sha256'])
             for case in adjudication['cases'] for row in case['findings']}
    seen, reproduced = set(), set()
    statuses = {'reproduced': 0, 'fixed': 0, 'inconclusive': 0, 'blocked': 0}
    for receipt in reproductions:
        status = _verified_receipt(receipt)
        key = (receipt['case_id'], receipt['finding_sha256'])
        _require_reviewed_revisions(run, receipt)
        if receipt['run_sha256'] != run_digest or key not in known or key in seen:
            raise ValueError('reproduction is stale, duplicated, or not bound to this adjudicated run')
        seen.add(key)
        statuses[status] += 1
        if status == 'reproduced' and key in positive:
            reproduced.add(key)
    metrics.update(reproduction_statuses=statuses, verified_positive_findings=len(positive),
                   reproduced_positive_findings=len(reproduced),
                   reproducibility=len(reproduced) / len(positive) if positive else None,
                   reproduction_coverage=len(seen & positive) / len(positive) if positive else None)
    return metrics


def _load(path):
    return json.loads(Path(path).read_text(encoding='utf-8'))


def dispatch(args):
    if args.action == 'reproduce':
        run = _load(args.run)
        result = reproduce(args.repo, run, _load(args.plan), args.approve_sha256,
                           ROOT / '.worktrees' / 'review-evidence', timeout=args.timeout,
                           verifier=_load(args.verifier) if args.verifier else None,
                           verifier_approval=args.verifier_approve_sha256)
        result['run_sha256'] = hashlib.sha256(Path(args.run).read_bytes()).hexdigest()
        result['receipt_sha256'] = canonical_digest({k: v for k, v in result.items() if k != 'receipt_sha256'})
    elif args.action == 'reliability':
        run = _load(args.run)
        result = reliability(run, _load(args.adjudication), _load(run['corpus_path']),
                             hashlib.sha256(Path(args.run).read_bytes()).hexdigest(),
                             [_load(path) for path in args.reproduction])
    elif args.action == 'bind-change':
        result = change_binding(args.repo, args.base, args.head, args.context, _load(args.dependencies),
                                _load(args.file_dependencies) if args.file_dependencies else None)
    elif args.action == 'rereview':
        previous, binding = _load(args.previous), _load(args.binding)
        result = convergence(previous, binding, _load(args.findings), args.scope,
                             [_load(path) for path in args.resolution], args.max_rounds)
    else:
        result = incremental(_load(args.previous), _load(args.binding),
                             _load(args.findings) if args.findings else None)
    if args.out:
        out = Path(args.out).resolve()
        if not out.is_relative_to((ROOT / '.scratch').resolve()):
            raise ValueError('evidence output must remain under .scratch')
        out.parent.mkdir(parents=True, exist_ok=True)
        with out.open('x', encoding='utf-8') as stream:
            stream.write(json.dumps(result, indent=2, allow_nan=False) + '\n')
    print(json.dumps(result, indent=2, allow_nan=False))
    return 1 if result.get('status') in {'blocked', 'inconclusive', 'scope_creep', 'exhausted', 'continue'} else 0


def add_commands(sub):
    reproduce_parser = sub.add_parser('reproduce', help='Run only operator-approved typed offline assertions in isolated Git snapshots')
    reproduce_parser.add_argument('run')
    reproduce_parser.add_argument('--repo', required=True)
    reproduce_parser.add_argument('--plan', required=True)
    reproduce_parser.add_argument('--approve-sha256', required=True)
    reproduce_parser.add_argument('--timeout', type=float, default=30)
    reproduce_parser.add_argument('--verifier', help='independent operator verifier authorization JSON')
    reproduce_parser.add_argument('--verifier-approve-sha256', help='canonical digest of independently approved verifier')
    reliability_parser = sub.add_parser('reliability', help='Score exact adjudication and verified reproduction receipts')
    reliability_parser.add_argument('run')
    reliability_parser.add_argument('adjudication')
    reliability_parser.add_argument('--reproduction', action='append', default=[])
    bind = sub.add_parser('bind-change', help='Bind exact Git changes, source context, and dependencies')
    bind.add_argument('--repo', required=True)
    bind.add_argument('--base', required=True)
    bind.add_argument('--head', required=True)
    bind.add_argument('--context', action='append', default=[])
    bind.add_argument('--dependencies', required=True)
    bind.add_argument('--file-dependencies', help='JSON mapping reviewed paths to explicit dependency path lists, including [] for independent files')
    reuse = sub.add_parser('incremental', help='Plan exact-head reuse, dependency-bound delta review, or stale full fallback')
    reuse.add_argument('--findings', help='previous path diagnostics to consider carrying, never votes or approvals')
    review = sub.add_parser('rereview', help='Track convergence without implicitly clearing blockers')
    for parser in (reuse, review):
        parser.add_argument('--previous', required=True)
        parser.add_argument('--binding', required=True)
    review.add_argument('--findings', required=True)
    review.add_argument('--scope', action='append', required=True)
    review.add_argument('--resolution', action='append', default=[])
    review.add_argument('--max-rounds', type=int, default=3)
    for parser in (reproduce_parser, reliability_parser, bind, reuse, review):
        parser.allow_abbrev = False
        parser.add_argument('--out')
        parser.set_defaults(func=dispatch)
