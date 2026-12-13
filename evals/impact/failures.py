"""Local, opt-in failure intake and independently replayed artifact-contract regressions.

The store is an explicit SQLite filename, shared only among projects the operator
chooses. Feedback is data, never a command. Live producers require a separate
operator authorization and pinned executable/harness identities.
"""
import argparse
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time

MAX_BYTES = 1024 * 1024
MAX_ASSERTIONS = 64
TIMEOUT = 10
SOURCES = ('crash', 'failed_build', 'user_feedback', 'verification')
COMMIT = re.compile(r'(?:[0-9a-f]{40}|[0-9a-f]{64})\Z')

# This standalone verifier deliberately has no imports from the intake process.
REGRESSION = '''import io,json,sys,unittest
from pathlib import Path

def load(name):
    raw=Path(name).read_bytes()
    if len(raw)>1048576: raise ValueError('artifact too large')
    return json.loads(raw,parse_constant=lambda x: (_ for _ in ()).throw(ValueError('nonfinite')))

def value_at(value,pointer):
    for part in pointer.split('/')[1:] if pointer else []:
        part=part.replace('~1','/').replace('~0','~')
        if isinstance(value,list):
            if not part.isascii() or not part.isdigit() or (len(part)>1 and part.startswith('0')): raise KeyError(part)
            value=value[int(part)]
        elif isinstance(value,dict): value=value[part]
        else: raise KeyError(part)
    return value

artifact=load(sys.argv[1])
oracle=load(Path(__file__).with_name('oracle.json'))
class Regression(unittest.TestCase): pass
for index,assertion in enumerate(oracle):
    def check(self,a=assertion):
        try: actual=value_at(artifact,a['pointer'])
        except (KeyError,IndexError):
            self.assertEqual(a['op'],'absent','missing required value')
            return
        self.assertEqual(a['op'],'equals','value must be absent')
        self.assertEqual(json.dumps(actual,sort_keys=True,allow_nan=False,separators=(',',':')),
                         json.dumps(a['expected'],sort_keys=True,allow_nan=False,separators=(',',':')))
    setattr(Regression,'test_%03d'%index,check)
result=unittest.TextTestRunner(stream=io.StringIO()).run(unittest.defaultTestLoader.loadTestsFromTestCase(Regression))
print(json.dumps({'tests':result.testsRun,'failed':[t._testMethodName for t,_ in result.failures],
                  'errors':[t._testMethodName for t,_ in result.errors]}))
sys.exit(0 if result.wasSuccessful() else 1)
'''


def canonical(value):
    try:
        return json.dumps(value, sort_keys=True, ensure_ascii=True, allow_nan=False,
                          separators=(',', ':'))
    except (RecursionError, TypeError) as error:
        raise ValueError('require bounded JSON data') from error


def sha(value):
    return hashlib.sha256(value if isinstance(value, bytes) else value.encode()).hexdigest()


def bounded_json(raw):
    if len(raw) > MAX_BYTES:
        raise ValueError('JSON exceeds the local intake limit')
    try:
        value = json.loads(raw, parse_constant=lambda _: (_ for _ in ()).throw(ValueError('nonfinite JSON')))
        canonical(value)
    except (RecursionError, UnicodeError, json.JSONDecodeError) as error:
        raise ValueError('invalid bounded JSON') from error
    return value


def load(path):
    with Path(path).open('rb') as stream:
        return bounded_json(stream.read(MAX_BYTES + 1))


def project_id(project):
    project = Path(project).resolve(strict=True)
    if not project.is_dir():
        raise ValueError('project must be an existing directory')
    return sha(os.path.normcase(str(project)))


def authorize(authorized):
    if authorized is not True:
        raise PermissionError('explicit operator authorization is required')


@contextmanager
def database(store, create=False):
    store = Path(store)
    if not store.exists() and not create:
        raise FileNotFoundError('explicit failure store does not exist')
    if create:
        store.parent.mkdir(parents=True, exist_ok=True)
    connection = sqlite3.connect(store, timeout=10)
    try:
        connection.execute('PRAGMA foreign_keys=ON')
        version = connection.execute('PRAGMA user_version').fetchone()[0]
        if version not in (0, 1):
            raise ValueError('unsupported failure store schema')
        if create:
            connection.execute('PRAGMA journal_mode=WAL')
            connection.executescript('''
                CREATE TABLE IF NOT EXISTS events (
                    id TEXT PRIMARY KEY, project TEXT NOT NULL, fingerprint TEXT NOT NULL,
                    source TEXT NOT NULL, source_id TEXT NOT NULL, payload_sha TEXT NOT NULL,
                    artifact TEXT, created INTEGER NOT NULL, UNIQUE(project,source,source_id));
                CREATE INDEX IF NOT EXISTS recurring ON events(fingerprint,project);
                CREATE TABLE IF NOT EXISTS tasks (
                    id TEXT PRIMARY KEY REFERENCES events(id), oracle TEXT, verifier_sha TEXT,
                    baseline TEXT, producer TEXT, red TEXT, green TEXT);
                CREATE TABLE IF NOT EXISTS counterexamples (
                    task TEXT PRIMARY KEY REFERENCES tasks(id), fingerprint TEXT NOT NULL,
                    artifact_sha TEXT NOT NULL, oracle_sha TEXT NOT NULL);
                CREATE TABLE IF NOT EXISTS escapes (
                    task TEXT NOT NULL REFERENCES tasks(id), commit_sha TEXT NOT NULL,
                    merged_head TEXT NOT NULL, merged_ref TEXT NOT NULL,
                    PRIMARY KEY(task,commit_sha));
                PRAGMA user_version=1;
            ''')
        if connection.execute('PRAGMA user_version').fetchone()[0] != 1:
            raise ValueError('unsupported failure store schema')
        connection.row_factory = sqlite3.Row
        with connection:
            yield connection
    finally:
        connection.close()


def fingerprint(event):
    code = event.get('error_code')
    component = event.get('component', '')
    message = event.get('message', '')
    if not all(isinstance(v, str) for v in (component, message)) or not (message.strip() or code):
        raise ValueError('failure needs a message or stable error_code')
    if code is not None and (not isinstance(code, str) or not re.fullmatch(r'[\w.:-]{1,128}', code)):
        raise ValueError('invalid stable error_code')
    if not isinstance(component, str) or len(component) > 256:
        raise ValueError('invalid component')
    # Structured error codes avoid text heuristics when available. No raw message is retained.
    normalized = message.casefold()
    normalized = re.sub(r'\b(?:[a-z]:[\\/]|/)[^\s\"\'<>]+', '<path>', normalized)
    normalized = re.sub(r'\b[0-9a-f]{8}-[0-9a-f-]{27,}\b|0x[0-9a-f]+|\b\d+(?:\.\d+)*\b', '#', normalized)
    normalized = ' '.join(normalized.split())
    return sha(canonical([component.casefold().strip(), code or normalized]))


def ingest(store, project, event, *, authorized=False):
    authorize(authorized)
    if not isinstance(event, dict) or len(canonical(event).encode()) > MAX_BYTES:
        raise ValueError('invalid bounded event')
    if set(event) - {'source', 'source_id', 'message', 'component', 'error_code', 'artifact'}:
        raise ValueError('unknown intake fields; commands and authorization cannot come from feedback')
    source = event.get('source')
    source_id = event.get('source_id')
    if source not in SOURCES or not isinstance(source_id, str) or not 1 <= len(source_id) <= 256:
        raise ValueError('require source and stable source_id')
    project_hash, signature = project_id(project), fingerprint(event)
    event_hash = sha(canonical(event))
    identity = sha(canonical([project_hash, source, source_id]))
    artifact = canonical(event['artifact']) if 'artifact' in event else None
    with database(store, create=True) as db:
        previous = db.execute('SELECT payload_sha FROM events WHERE id=?', (identity,)).fetchone()
        if previous and previous['payload_sha'] != event_hash:
            raise ValueError('source_id already names different evidence')
        db.execute('INSERT OR IGNORE INTO events VALUES (?,?,?,?,?,?,?,?)',
                   (identity, project_hash, signature, source, sha(source_id), event_hash,
                    artifact, int(time.time())))
        db.execute('INSERT OR IGNORE INTO tasks(id) VALUES (?)', (identity,))
    return task_summary(store, identity)


def ingest_artifact(store, project, artifact, *, authorized=False):
    """Adapt real dmb verify-proof receipts and evals/impact result.json files, without executing proof_cmd."""
    authorize(authorized)
    value = load(artifact)
    if not isinstance(value, dict):
        raise ValueError('verification artifact must be an object')
    if {'able_to_fail_proven', 'clean_exit', 'mutate_exit', 'slug'} <= value.keys():
        if type(value['clean_exit']) is not int or value['clean_exit'] == 0:
            raise ValueError('only a failed clean verification is a regression input')
        component = 'dmb.verify-proof'
        message = value.get('clean_output_excerpt') or canonical([value['slug'], value['clean_exit']])
    elif {'status', 'verifier_exit', 'attempt'} <= value.keys():
        if value['status'] not in ('failed', 'error') or type(value['verifier_exit']) is not int:
            raise ValueError('artifact does not describe a failed verifier')
        component = 'dmb.impact'
        message = value.get('error') or canonical([value.get('task', value['attempt']), value['verifier_exit']])
    else:
        raise ValueError('unsupported local verification artifact')
    # Commands and excerpts stay outside the replay artifact. Preserve only verifier observations.
    observation = {key: value[key] for key in
                   ('clean_exit', 'mutate_exit', 'able_to_fail_proven', 'status', 'verifier_exit',
                    'oracle_passed', 'contaminated') if key in value}
    return ingest(store, project, {'source': 'verification', 'source_id': sha(canonical(value)),
                                  'component': component, 'message': message,
                                  'artifact': observation}, authorized=True)


def task_row(db, task):
    row = db.execute('SELECT tasks.*, events.project, events.fingerprint, events.artifact '
                     'FROM tasks JOIN events ON tasks.id=events.id WHERE tasks.id=?', (task,)).fetchone()
    if row is None:
        raise ValueError('unknown failure task')
    return row


def task_summary(store, task):
    with database(store) as db:
        row = task_row(db, task)
        counts = db.execute('SELECT count(*),count(DISTINCT project) FROM events WHERE fingerprint=?',
                            (row['fingerprint'],)).fetchone()
        related = [r[0] for r in db.execute('SELECT task FROM counterexamples WHERE fingerprint=? ORDER BY task',
                                          (row['fingerprint'],))]
        return {'task': task, 'fingerprint': row['fingerprint'], 'occurrences': counts[0],
                'projects': counts[1], 'recurring': counts[0] > 1, 'cross_project': counts[1] > 1,
                'status': 'green' if row['green'] else 'confirmed' if row['red'] else 'triage',
                'counterexamples': related,
                'coverage': 'live-artifact-contract' if row['producer'] else 'artifact-contract'}


def summary(store: Path) -> dict:
    """Dashboard contract. Aggregates only; never return feedback, paths, argv or artifact values."""
    if not Path(store).exists():
        return dict(escaped_defects=0, recurring=0, counterexamples=0, events=0,
                    cross_project=0, confirmed=0, regressions=0)
    with database(store) as db:
        count = lambda query: db.execute(query).fetchone()[0]
        return {'escaped_defects': count('SELECT count(DISTINCT task) FROM escapes'),
                'recurring': count('SELECT count(*) FROM (SELECT fingerprint FROM events GROUP BY fingerprint HAVING count(*)>1)'),
                'cross_project': count('SELECT count(*) FROM (SELECT fingerprint FROM events GROUP BY fingerprint HAVING count(DISTINCT project)>1)'),
                'counterexamples': count('SELECT count(*) FROM counterexamples'),
                'events': count('SELECT count(*) FROM events'),
                'confirmed': count('SELECT count(*) FROM tasks WHERE red IS NOT NULL'),
                'regressions': count('SELECT count(*) FROM tasks WHERE green IS NOT NULL')}


def validate_oracle(assertions):
    if not isinstance(assertions, list) or not 1 <= len(assertions) <= MAX_ASSERTIONS:
        raise ValueError('require 1..64 independent artifact assertions')
    pointers = set()
    for item in assertions:
        if not isinstance(item, dict) or item.get('op') not in ('equals', 'absent'):
            raise ValueError('oracle operations are equals and absent')
        fields = {'pointer', 'op', 'expected'} if item['op'] == 'equals' else {'pointer', 'op'}
        pointer = item.get('pointer')
        if set(item) != fields or not isinstance(pointer, str) or len(pointer) > 1024:
            raise ValueError('invalid assertion fields')
        if (pointer and not pointer.startswith('/')) or re.search(r'~(?![01])', pointer):
            raise ValueError('invalid JSON pointer')
        if pointer in pointers:
            raise ValueError('duplicate assertion pointer')
        pointers.add(pointer)
    if len(canonical(assertions).encode()) > MAX_BYTES:
        raise ValueError('oracle exceeds input limit')
    return canonical(assertions)


def kill_tree(process):
    if process.poll() is None:
        if os.name == 'nt':
            process.kill()  # The live supervisor's pre-created Job Object owns all descendants.
        else:
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass


def bounded_run(argv, cwd, *, timeout=TIMEOUT, env=None):
    if not 0 < timeout <= TIMEOUT:
        raise ValueError('execution timeout must be in (0,10] seconds')
    with subprocess.Popen(argv, cwd=cwd, env=env, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                          start_new_session=os.name != 'nt') as process:
        outputs, overflow = [bytearray(), bytearray()], threading.Event()
        def drain(pipe, output):
            while True:
                data = pipe.read(4096)
                if not data:
                    return
                if len(output) + len(data) > MAX_BYTES:
                    overflow.set()
                    kill_tree(process)
                    return
                output.extend(data)
        threads = [threading.Thread(target=drain, args=(pipe, output), daemon=True)
                   for pipe, output in zip((process.stdout, process.stderr), outputs)]
        for thread in threads:
            thread.start()
        try:
            process.wait(timeout=timeout)
        except subprocess.TimeoutExpired as error:
            kill_tree(process)
            process.wait()
            raise ValueError('bounded execution timed out') from error
        finally:
            # Kill any descendants still holding output pipes, even if the producer exited.
            if os.name != 'nt':
                try:
                    os.killpg(process.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
            for thread in threads:
                thread.join(timeout=1)
        if overflow.is_set() or any(thread.is_alive() for thread in threads):
            raise ValueError('bounded execution exceeded output or descendant limits')
        return process.returncode, bytes(outputs[0])


def windows_job(*, processes=8, memory_mb=512):
    """Put the supervisor in a kill-on-close job BEFORE it can create a producer."""
    import ctypes
    from ctypes import wintypes
    class Basic(ctypes.Structure):
        _fields_ = [('process_time', ctypes.c_int64), ('job_time', ctypes.c_int64),
                    ('flags', wintypes.DWORD), ('min_working', ctypes.c_size_t),
                    ('max_working', ctypes.c_size_t), ('active', wintypes.DWORD),
                    ('affinity', ctypes.c_size_t), ('priority', wintypes.DWORD),
                    ('scheduling', wintypes.DWORD)]
    class IO(ctypes.Structure):
        _fields_ = [(name, ctypes.c_uint64) for name in
                    ('read_ops', 'write_ops', 'other_ops', 'read_bytes', 'write_bytes', 'other_bytes')]
    class Extended(ctypes.Structure):
        _fields_ = [('basic', Basic), ('io', IO), ('process_memory', ctypes.c_size_t),
                    ('job_memory', ctypes.c_size_t), ('peak_process', ctypes.c_size_t),
                    ('peak_job', ctypes.c_size_t)]
    api = ctypes.WinDLL('kernel32', use_last_error=True)
    api.CreateJobObjectW.argtypes = (ctypes.c_void_p, wintypes.LPCWSTR)
    api.CreateJobObjectW.restype = wintypes.HANDLE
    api.GetCurrentProcess.restype = wintypes.HANDLE
    api.SetInformationJobObject.argtypes = (wintypes.HANDLE, ctypes.c_int, ctypes.c_void_p, wintypes.DWORD)
    api.AssignProcessToJobObject.argtypes = (wintypes.HANDLE, wintypes.HANDLE)
    handle = api.CreateJobObjectW(None, None)
    limits = Extended()
    limits.basic.flags = 0x2000 | 0x8 | 0x200  # kill-on-close, active process and job memory limits
    limits.basic.active = processes
    limits.job_memory = memory_mb * 1024 * 1024
    if not handle or not api.SetInformationJobObject(handle, 9, ctypes.byref(limits), ctypes.sizeof(limits)):
        raise OSError('cannot establish bounded producer job')
    if not api.AssignProcessToJobObject(handle, api.GetCurrentProcess()):
        raise OSError('cannot contain producer job')
    return handle


def live_supervisor(plan_path):
    plan = load(plan_path)
    handle = windows_job() if os.name == 'nt' else None
    if os.name != 'nt':
        import resource
        resource.setrlimit(resource.RLIMIT_CPU, (TIMEOUT, TIMEOUT))
        resource.setrlimit(resource.RLIMIT_FSIZE, (MAX_BYTES, MAX_BYTES))
        resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
    env = {key: value for key, value in os.environ.items()
           if key.upper() in {'SYSTEMROOT', 'WINDIR', 'PATH', 'HOME', 'USERPROFILE', 'TEMP', 'TMP'}}
    env.update(PYTHONHASHSEED='0', PYTHONNOUSERSITE='1', TZ='UTC', LC_ALL='C',
               TEMP=str(Path(plan_path).parent), TMP=str(Path(plan_path).parent))
    # Hold the non-inheritable job handle until supervisor exit; close-on-exit kills descendants.
    result = subprocess.run(plan['argv'], cwd=plan['project'], env=env, stdin=subprocess.DEVNULL,
                            check=False, timeout=TIMEOUT)
    return result.returncode


def file_sha(path):
    path = Path(path).resolve(strict=True)
    if not path.is_file():
        raise ValueError('runner identity must name a regular file')
    digest = hashlib.sha256()
    with path.open('rb') as stream:
        for block in iter(lambda: stream.read(65536), b''):
            digest.update(block)
    return digest.hexdigest()


def executable_path(path):
    path = Path(path)
    if os.name == 'nt' and os.path.normcase(str(path)) == os.path.normcase(sys.executable):
        import ctypes
        from ctypes import wintypes
        api = ctypes.WinDLL('kernel32', use_last_error=True)
        api.GetModuleFileNameW.argtypes = (wintypes.HMODULE, wintypes.LPWSTR, wintypes.DWORD)
        api.GetModuleFileNameW.restype = wintypes.DWORD
        buffer = ctypes.create_unicode_buffer(32768)
        size = api.GetModuleFileNameW(None, buffer, len(buffer))
        if not size or size == len(buffer):
            raise OSError('cannot identify running interpreter image')
        path = Path(buffer.value)
    return path.resolve(strict=True)


def register_runner(store, task, project, argv, harnesses, *, authorized=False):
    """Trust is supplied separately by the operator, never obtained from intake fields.

    Harnesses are immutable producer scripts. Code/config under test may change;
    producer output must be one bounded JSON document with successful exit status.
    This is containment/resource bounding, not a security sandbox for hostile code.
    """
    authorize(authorized)
    if not isinstance(argv, list) or not argv or len(argv) > 64 or not all(isinstance(a, str) and len(a) <= 4096 for a in argv):
        raise ValueError('require a bounded operator argv')
    executable = Path(argv[0])
    if not executable.is_absolute() or executable.stem.casefold() in {'cmd', 'powershell', 'pwsh', 'bash', 'sh', 'zsh'}:
        raise ValueError('require an absolute non-shell executable')
    if not harnesses:
        raise ValueError('pin at least one independently trusted producer harness')
    paths = [executable_path(executable)]
    for harness in harnesses:
        path = Path(harness).resolve(strict=True)
        path.relative_to(Path(project).resolve(strict=True))
        paths.append(path)
    identities = {str(path): file_sha(path) for path in paths}
    plan = {'project': str(Path(project).resolve(strict=True)), 'argv': [str(paths[0]), *argv[1:]],
            'identities': identities}
    with database(store) as db:
        db.execute('BEGIN IMMEDIATE')
        row = task_row(db, task)
        if row['project'] != project_id(project) or row['red']:
            raise ValueError('wrong project or regression already frozen')
        if any(str(path) not in plan['argv'][1:] for path in paths[1:]):
            raise ValueError('every pinned harness must be an explicit argv argument')
        db.execute('UPDATE tasks SET producer=? WHERE id=?', (canonical(plan), task))
    return {'task': task, 'producer_sha': sha(canonical(plan))}


@contextmanager
def workspace(store):
    root = Path(store).resolve().parent / '.failure-runs'
    root.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=root) as folder:
        yield Path(folder)


def observation(store, row, artifact, live, authorized):
    if live:
        authorize(authorized)
        if artifact is not None or not row['producer']:
            raise ValueError('live replay needs a separately registered producer, not a snapshot')
        plan = json.loads(row['producer'])
        if project_id(plan['project']) != row['project']:
            raise ValueError('producer project identity changed')
        for path, identity in plan['identities'].items():
            if file_sha(path) != identity:
                raise ValueError('trusted producer identity changed')
        with workspace(store) as folder:
            manifest = folder / 'producer.json'
            manifest.write_text(canonical(plan), encoding='utf8')
            code, raw = bounded_run([sys.executable, '-I', '-S', str(Path(__file__).resolve()),
                                     '_capture', str(manifest)], folder)
            if code != 0:
                raise ValueError('live producer failed; not a clean regression assertion')
            return canonical(bounded_json(raw))
    if row['producer']:
        raise ValueError('registered live regression cannot be downgraded to static snapshots')
    if artifact is None:
        if row['baseline'] is not None:
            return row['baseline']
        if row['artifact'] is None:
            raise ValueError('failure needs a replay artifact')
        return row['artifact']
    value = load(artifact) if isinstance(artifact, (str, Path)) else artifact
    text = canonical(value)
    if len(text.encode()) > MAX_BYTES:
        raise ValueError('artifact exceeds input limit')
    return text


def run_regression(store, oracle, artifact):
    with workspace(store) as folder:
        (folder / 'regression.py').write_text(REGRESSION, encoding='utf8')
        (folder / 'oracle.json').write_text(oracle, encoding='utf8')
        target = folder / 'artifact.json'
        target.write_text(artifact, encoding='utf8')
        code, raw = bounded_run([sys.executable, '-I', '-S', str(folder / 'regression.py'), str(target)], folder)
        result = bounded_json(raw)
        count = len(json.loads(oracle))
        if (not isinstance(result, dict) or result.get('tests') != count or result.get('errors')
                or not isinstance(result.get('failed'), list) or code != bool(result['failed'])):
            raise ValueError('independent verifier failed or did not execute all assertions')
        return {'tests': count, 'failed': result['failed'], 'artifact_sha': sha(artifact),
                'oracle_sha': sha(oracle), 'verifier_sha': sha(REGRESSION)}


def regression_receipt(store, row, oracle, artifact):
    result = run_regression(store, oracle, artifact)
    return {**result, 'producer_sha': sha(row['producer']) if row['producer'] else None,
            'project': row['project'], 'task': row['id']}


def confirm(store, task, assertions, baseline=None, *, live=False, authorized=False):
    authorize(authorized)
    oracle = validate_oracle(assertions)
    with database(store) as db:
        db.execute('BEGIN IMMEDIATE')
        row = task_row(db, task)
        if row['red']:
            raise ValueError('confirmed regression is immutable')
        artifact = observation(store, row, baseline, live, authorized)
        repeated = observation(store, row, baseline, live, authorized)
        if artifact != repeated:
            raise ValueError('nondeterministic baseline producer')
        red = regression_receipt(store, row, oracle, artifact)
        if not red['failed']:
            raise ValueError('baseline must fail at least one actual assertion')
        if regression_receipt(store, row, oracle, artifact) != red:
            raise ValueError('independent baseline replay disagreed')
        db.execute('UPDATE tasks SET oracle=?,verifier_sha=?,baseline=?,red=? WHERE id=? AND red IS NULL',
                   (oracle, sha(REGRESSION), artifact, canonical(red), task))
        db.execute('INSERT INTO counterexamples VALUES (?,?,?,?)',
                   (task, row['fingerprint'], sha(artifact), sha(oracle)))
    return {'task': task, 'red': red, 'coverage': 'live-artifact-contract' if live else 'artifact-contract'}


def replay(store, task, candidate=None, *, live=False, authorized=False):
    authorize(authorized)
    with database(store) as db:
        row = task_row(db, task)
        if not row['red']:
            raise ValueError('require a confirmed regression')
        db.execute('UPDATE tasks SET green=NULL WHERE id=?', (task,))
    with database(store) as db:
        db.execute('BEGIN IMMEDIATE')
        row = task_row(db, task)
        if not row['red'] or row['verifier_sha'] != sha(REGRESSION):
            raise ValueError('require a confirmed regression with the same independent verifier')
        red = regression_receipt(store, row, row['oracle'], row['baseline'])
        if canonical(red) != row['red']:
            raise ValueError('frozen counterexample or oracle changed')
        artifact = observation(store, row, candidate, live, authorized)
        if artifact != observation(store, row, candidate, live, authorized):
            raise ValueError('nondeterministic candidate producer')
        green = regression_receipt(store, row, row['oracle'], artifact)
        if green != regression_receipt(store, row, row['oracle'], artifact):
            raise ValueError('independent candidate replay disagreed')
        # A later recurrence invalidates the earlier green receipt.
        db.execute('UPDATE tasks SET green=? WHERE id=?', (None if green['failed'] else canonical(green), task))
    return {'task': task, 'passed': not green['failed'], 'red': red, 'current': green,
            'coverage': 'live-artifact-contract' if live else 'artifact-contract'}


def export_regression(store, task, output, *, authorized=False):
    authorize(authorized)
    with database(store) as db:
        row = task_row(db, task)
        if not row['red'] or row['verifier_sha'] != sha(REGRESSION):
            raise ValueError('require confirmed current verifier')
        if canonical(regression_receipt(store, row, row['oracle'], row['baseline'])) != row['red']:
            raise ValueError('frozen counterexample or oracle changed')
        output = Path(output)
        output.mkdir(parents=True, exist_ok=False)
        for name, text in (('regression.py', REGRESSION), ('oracle.json', row['oracle']),
                           ('baseline.json', row['baseline'])):
            (output / name).write_text(text, encoding='utf8')
    return {'task': task, 'verifier_sha': sha(REGRESSION), 'oracle_sha': sha(row['oracle']),
            'usage': 'python -I -S regression.py <fresh-artifact.json>'}


def link_escape(store, task, project, commit, merged_ref='refs/heads/main', *, authorized=False):
    authorize(authorized)
    if not isinstance(commit, str) or not COMMIT.fullmatch(commit):
        raise ValueError('escaped commit must be a full lowercase object identity')
    if not re.fullmatch(r'refs/(?:heads|remotes)/[A-Za-z0-9_./-]+', merged_ref) or '..' in merged_ref:
        raise ValueError('require an explicit merged branch reference')
    with database(store) as db:
        row = task_row(db, task)
        if row['project'] != project_id(project) or not row['red']:
            raise ValueError('escaped defect requires its confirmed project failure')
        env = dict(os.environ, GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL=os.devnull,
                   GIT_NO_REPLACE_OBJECTS='1', GIT_OPTIONAL_LOCKS='0')
        git = ['git', '-C', str(Path(project).resolve()), '--no-replace-objects']
        code, head = bounded_run([*git, 'rev-parse', '--verify', merged_ref + '^{commit}'], project, env=env)
        head = head.decode('ascii', errors='replace').strip()
        if code != 0 or not COMMIT.fullmatch(head):
            raise ValueError('merged branch does not resolve to a local commit')
        code, _ = bounded_run([*git, 'merge-base', '--is-ancestor', commit, head], project, env=env)
        if code != 0:
            raise ValueError('escaped commit is not contained in the merged branch')
        db.execute('INSERT OR IGNORE INTO escapes VALUES (?,?,?,?)', (task, commit, head, merged_ref))
    return {'task': task, 'escaped_commit': commit, 'merged_head': head, 'merged_ref': merged_ref}


def command_parser():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('--store', type=Path, required=True, help='explicit shared SQLite filename')
    commands = parser.add_subparsers(dest='action', required=True)
    commands.add_parser('summary', allow_abbrev=False)
    inspect = commands.add_parser('task', allow_abbrev=False)
    inspect.add_argument('--task', required=True)
    for name in ('ingest', 'ingest-artifact', 'register-runner', 'confirm', 'replay', 'export', 'link-escape'):
        command = commands.add_parser(name, allow_abbrev=False)
        command.add_argument('--authorize', action='store_true', help='operator authorization, never from feedback')
        if name in ('ingest', 'ingest-artifact', 'register-runner', 'link-escape'):
            command.add_argument('--project', type=Path, required=True)
        if name not in ('ingest', 'ingest-artifact'):
            command.add_argument('--task', required=True)
        if name == 'ingest':
            command.add_argument('--event', type=Path, required=True)
        if name == 'ingest-artifact':
            command.add_argument('--artifact', type=Path, required=True)
        if name == 'register-runner':
            command.add_argument('--harness', type=Path, action='append', required=True)
            command.add_argument('--argv', type=Path, required=True, help='separate operator JSON argv, not an intake artifact')
        if name == 'confirm':
            command.add_argument('--oracle', type=Path, required=True)
        if name in ('confirm', 'replay'):
            command.add_argument('--artifact', type=Path)
            command.add_argument('--live', action='store_true')
        if name == 'export':
            command.add_argument('--output', type=Path, required=True)
        if name == 'link-escape':
            command.add_argument('--commit', required=True)
            command.add_argument('--merged-ref', default='refs/heads/main')
    return parser


def main(argv=None):
    parser = command_parser()
    args = parser.parse_args(argv)
    try:
        if args.action == 'summary':
            result = summary(args.store)
        elif args.action == 'task':
            result = task_summary(args.store, args.task)
        elif args.action == 'ingest':
            result = ingest(args.store, args.project, load(args.event), authorized=args.authorize)
        elif args.action == 'ingest-artifact':
            result = ingest_artifact(args.store, args.project, args.artifact, authorized=args.authorize)
        elif args.action == 'register-runner':
            result = register_runner(args.store, args.task, args.project, load(args.argv), args.harness, authorized=args.authorize)
        elif args.action == 'confirm':
            result = confirm(args.store, args.task, load(args.oracle), args.artifact, live=args.live, authorized=args.authorize)
        elif args.action == 'replay':
            result = replay(args.store, args.task, args.artifact, live=args.live, authorized=args.authorize)
        elif args.action == 'export':
            result = export_regression(args.store, args.task, args.output, authorized=args.authorize)
        else:
            result = link_escape(args.store, args.task, args.project, args.commit, args.merged_ref, authorized=args.authorize)
        print(canonical(result))
        return 1 if result.get('passed') is False else 0
    except (OSError, ValueError, PermissionError, sqlite3.Error, subprocess.SubprocessError) as error:
        # Do not expose feedback, command output, executable paths or artifact contents in errors.
        print(canonical({'error': type(error).__name__, 'operation': args.action}), file=sys.stderr)
        return 2


if __name__ == '__main__':
    if len(sys.argv) == 3 and sys.argv[1] == '_capture':
        sys.exit(live_supervisor(sys.argv[2]))
    sys.exit(main())
