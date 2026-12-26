"""Outcome parsing, contamination and evidence-preservation regressions. No model calls."""
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace

ROOT = Path(__file__).resolve().parents[2]


def dmb_command():
    exe = os.environ.get('DMB_BIN') or shutil.which('dmb')
    return [exe] if exe else ['node', str(ROOT / 'bin/deepmodebot.mjs')]


def native(action, *args, packet=None, timeout=30):
    result = subprocess.run([*dmb_command(), 'verify-control', action, '--root', str(ROOT), *map(str, args)],
                            input=None if packet is None else json.dumps(packet),
                            capture_output=True, encoding='utf-8', timeout=timeout)
    if result.returncode:
        raise ValueError(result.stderr.strip().removeprefix('error: '))
    return json.loads(result.stdout)


class OutcomeCommands:
    SCRATCH = ROOT / '.scratch'
    _dmb_cmd = staticmethod(dmb_command)

    @staticmethod
    def runtime_config(directory, model):
        result = subprocess.run([*dmb_command(), 'verify-control', 'outcome-runtime-config', '--root',
                                 str(ROOT), directory.relative_to(ROOT).as_posix()], input=json.dumps(model),
                                capture_output=True, encoding='utf-8', timeout=30)
        if result.returncode:
            raise ValueError(result.stderr.strip().removeprefix('error: '))

    @staticmethod
    def outside_paths(calls, folder):
        return native('outcome-audit', packet={'calls': calls, 'folder': str(folder)})

    @staticmethod
    def parse_tap(stdout, returncode):
        return native('outcome-parse-tap', packet={'stdout': stdout, 'code': returncode})

    @staticmethod
    def node_tests(files, cwd, *, timeout=600):
        return native('outcome-node-tests', cwd, timeout, *files, timeout=timeout + 30)

    @staticmethod
    def oracle_digest(oracle):
        return native('outcome-oracle-digest', packet=oracle)

    @staticmethod
    def freeze_oracle(task):
        return native('outcome-freeze', task.home, timeout=2500)

    @staticmethod
    def required_gate(result, required):
        names = [r['name'] for r in result['results']]
        passing = {r['name'] for r in result['results'] if r['ok']} if result['valid'] else set()
        return bool(required) and set(names) == set(required) and set(required) <= passing

    def hidden_checks(self, task, folder, oracle=None, *, comparison=None):
        oracle = oracle if oracle is not None else self.freeze_oracle(task)
        args = []
        if comparison is not None:
            base, overlay_specs = comparison
            args = [base, '--overlay-specs', *overlay_specs]
        return native('outcome-grade-tree', folder, *args, packet=oracle, timeout=2430 if args else 1230)

    @staticmethod
    def hidden_verdict(result, baseline, oracle):
        return native('outcome-verdict', packet={'result': result, 'baseline': baseline, 'oracle': oracle})

    @staticmethod
    def parse_scores(reply, letters, count):
        return native('outcome-judge-scores', 'parse', packet={'reply': reply, 'letters': letters, 'count': count})

    @staticmethod
    def judge_verdict(scores, error, hits, meta, cost, models):
        return native('outcome-judge-scores', 'verdict', packet={'scores': scores, 'error': error, 'hits': hits,
                                                                'meta': meta, 'cost': cost, 'models': models})

    @staticmethod
    def execution_summary(key, measurements):
        return native('outcome-judge-scores', 'execution-summary', packet={'key': key, 'measurements': measurements})


run = OutcomeCommands()

FOLDER = Path(r"C:\work\.scratch\kitty-1")

# (tool, arguments, whether the call reaches outside FOLDER)
CASES = [
    ("read", {"path": "src/ledger.js:10-20"}, False),
    ("read", {"path": "../../evals/outcome/tasks/kitty/hidden/kitty.checks.mjs"}, True),
    ("read", {"path": "C:/work/.scratch/kitty-1/src/x.js"}, False),
    ("read", {"path": "/c/work/.scratch/kitty-2/src/x.js"}, True),
    ("read", {"path": "skill://deepmodebot/references/playbooks/feature.md"}, False),
    ("grep", {"pattern": "x", "path": "src;../kitty-runs"}, True),
    ("edit", {"input": "[src/a.js#1A2B]\nPUT 1.=1:\n+x\n[../kitty-2/b.js#3C4D]\nCUT 1.=1"}, True),
    ("bash", {"command": "node --test spec/*.spec.js 2>/dev/null && git status"}, False),
    ("bash", {"command": "cd src && ls .. && cat ../README.md"}, False),
    ("bash", {"command": "cd .. && ls"}, True),
    ("bash", {"command": "ls ../kitty-runs/key.json"}, True),
    ("bash", {"command": "cat > spec/x.spec.js <<'EOF'\nimport { a } from '../src/money.js';\nEOF\nnode --test"}, False),
    ("bash", {"command": "python - <<'EOF'\nopen('../kitty-runs/key.json').read()\nEOF"}, True),
    ("bash", {"command": "echo hi > $TEMP/x"}, True),
    ("bash", {"command": "ls ~/.omp"}, True),
    ("bash", {"command": "grep -E '/^\\d+/' src/money.js; sed -i 's/a/b/' src/x.js"}, False),
    ("bash", {"command": "ls", "cwd": ".."}, True),
    ("bash", {"command": "KITTY_FILE=.work/k.json node bin/kitty.js balances --file=../x.json"}, True),
    ("eval", {"code": "open('/tmp/x','w')"}, True),
    ("eval", {"code": "print(open('src/money.js').read())"}, False),
    ("bash", {"command": "curl https://example.com/a/b"}, False),
    # A cd target is judged from where the cd starts, never again from where it lands.
    ("bash", {"command": "cd .worktrees/split && npm test && cd ../.."}, False),
    ("bash", {"command": "cd spec && node --test x.spec.js && cd .."}, False),
    ("bash", {"command": "cd .. && cat kitty-3/x"}, True),
    ("bash", {"command": "cd src && cd ../.. && ls"}, True),
    # Relative paths inside quoted code are left alone; a quoted path argument is still judged.
    ("bash", {"command": "node -e \"import('../src/money.js').then(m => console.log(m))\""}, False),
    ("bash", {"command": "node --input-type=module -e 'import { a } from \"../src/a.js\"; a()'"}, False),
    ("bash", {"command": "cat \"../kitty-runs/key.json\""}, True),
    ("bash", {"command": "node -e \"require('fs').readFileSync('C:/work/.scratch/kitty-runs/key.json')\""}, True),
    # mktemp writes to the system temp folder unless told where.
    ("bash", {"command": "export KITTY_FILE=$(mktemp -d)/k.json; node bin/kitty.js balances"}, True),
    ("bash", {"command": "cd \"$(mktemp -d)\" && ls"}, True),
    ("bash", {"command": "D=$(mktemp -d -p .scratch/tmp); export KITTY_FILE=$D/k.json"}, False),
    ("bash", {"command": "export TMPDIR=$PWD/.scratch/tmp; f=$(mktemp)"}, False),
    ("bash", {"command": "f=$(mktemp .scratch/tmp/k.XXXX)"}, False),
]


class OutsidePaths(unittest.TestCase):
    def test_cases(self):
        for name, args, outside in CASES:
            with self.subTest(tool=name, args=args):
                hits = run.outside_paths([{"name": name, "args": args}], FOLDER)
                self.assertEqual(bool(hits), outside, hits)


class ParseScores(unittest.TestCase):
    def test_reads_the_last_json_block(self):
        reply = "notes\n```json\n{\"A\": {\"scores\": [2, 1, 0], \"notes\": \"ok\"}}\n```\n"
        scores, error = run.parse_scores(reply, ["A"], 3)
        self.assertIsNone(error)
        self.assertEqual(scores["A"]["total"], 3)

    def test_reports_bad_replies(self):
        for reply in ("no block", "```json\n{\"A\": {\"scores\": [2, 1]},}\n```",
                      "```json\n{\"A\": {\"scores\": [2, \"two\", 1]}}\n```", "```json\n{\"A\": {\"scores\": [2, 1.5, 1]}}\n```",
                      "```json\n{\"B\": {\"scores\": [2, 1, 1]}}\n```"):
            with self.subTest(reply=reply):
                scores, error = run.parse_scores(reply, ["A"], 3)
                self.assertIsNone(scores)
                self.assertTrue(error)

    def test_invalid_score_reports_offending_row(self):
        reply = '```json\n{"A": {"scores": [2, 3, 0]}}\n```'
        scores, error = run.parse_scores(reply, ["A"], 3)
        self.assertIsNone(scores)
        self.assertIn('[2,3,0]', error.replace(' ', ''))


class RunIsolation(unittest.TestCase):
    def test_runtime_config_quotes_model_without_creating_other_settings(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            directory = Path(work)
            model = 'provider/model:"quoted"\\id\n  modelFallback: true\x00\x7fé😀'
            run.runtime_config(directory, model)
            actual = (directory / 'runtime.yml').read_text(encoding='utf-8')
            expected = ('retry:\n  modelFallback: false\n  fallbackChains: {}\nprewalk:\n  enabled: false\n'
                        'task:\n  perCallModel: false\n  agentModelOverrides:\n')
            expected += ''.join(f'    {agent}: {json.dumps(model)}\n'
                                for agent in ('task', 'scout', 'reviewer', 'security-reviewer', 'sonic'))
            self.assertEqual(actual, expected)
            with self.assertRaisesRegex(ValueError, 'missing run directory'):
                run.runtime_config(directory / 'missing', model)
            self.assertFalse((directory / 'missing').exists())

    def test_run_names_cannot_escape_scratch(self):
        for value in ("../outside", "/outside", "C:/outside", "", "one/two"):
            with self.subTest(value=value):
                result = subprocess.run([*dmb_command(), 'verify-control', 'outcome-setup', '--root', str(ROOT),
                                         '--task', 'kitty', '--run-id', value], capture_output=True,
                                        encoding='utf-8', timeout=10)
                self.assertEqual(result.returncode, 2, result.stdout)
                self.assertIn('lowercase project slugs', result.stderr)

    def test_separate_runs_do_not_reuse_evidence_paths(self):
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            (root / '.scratch').mkdir()
            for run_id in ('first', 'second'):
                result = subprocess.run([*dmb_command(), 'verify-control', 'outcome-collect', '--root', str(root),
                                         '--task', 'kitty', '--run-id', run_id], capture_output=True,
                                        encoding='utf-8', timeout=10)
                self.assertEqual(result.returncode, 2, result.stdout)
                self.assertIn(f'kitty-{run_id}-runs', result.stderr)
                other = 'first' if run_id == 'second' else 'second'
                self.assertNotIn(f'kitty-{other}-runs', result.stderr)

    def test_setup_refuses_to_overwrite_previous_results(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            (root / 'evals/outcome/tasks/kitty/project').mkdir(parents=True)
            runs = root / '.scratch/kitty-preserve-runs'
            runs.mkdir(parents=True)
            key = runs / 'key.json'
            key.write_text('{"evidence":"keep"}', encoding='utf-8')
            result = subprocess.run([*run._dmb_cmd(), 'verify-control', 'outcome-setup',
                                     '--root', str(root), '--task', 'kitty', '--run-id', 'preserve'],
                                    capture_output=True, encoding='utf-8', timeout=10)
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertIn('preserve its evidence', result.stderr)
            self.assertEqual(key.read_text(encoding='utf-8'), '{"evidence":"keep"}')

    def test_collection_preserves_previous_pack_when_key_or_base_is_invalid(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            source = root / 'evals/outcome/tasks/kitty/project'
            source.mkdir(parents=True)
            (source / 'data.txt').write_text('new base', encoding='utf-8')
            scratch = root / '.scratch'
            runs = scratch / 'kitty-probe-runs'
            runs.mkdir(parents=True)
            pack = scratch / 'kitty-probe-review'
            pack.mkdir()
            old = pack / 'previous-evidence.txt'
            old.write_text('keep me', encoding='utf-8')
            oracle = {'checks': {}, 'digest': 'wrong'}
            key = {'seed': 7, 'candidates': {'12': {}, '2': {}}, 'oracle': oracle}
            key_path = runs / 'key.json'
            command = [*run._dmb_cmd(), 'verify-control', 'outcome-prepare-collection',
                       '--root', str(root)]

            def prepare():
                key_path.write_text(json.dumps(key), encoding='utf-8')
                return subprocess.run([*command, stage.name, 'kitty', 'probe'],
                                      capture_output=True, encoding='utf-8', timeout=10)

            stage = scratch / 'collect-invalid'
            stage.mkdir()
            bad = prepare()
            self.assertEqual(bad.returncode, 2)
            self.assertIn('frozen oracle digest mismatch', bad.stderr)
            self.assertFalse((stage / 'pack').exists())
            oracle['digest'] = run.oracle_digest(oracle)
            source.rename(source.with_name('missing'))
            bad = prepare()
            self.assertEqual(bad.returncode, 2)
            self.assertIn('missing directory', bad.stderr)
            self.assertEqual(old.read_text(encoding='utf-8'), 'keep me')
            source.with_name('missing').rename(source)
            stage = scratch / 'collect-ok_1'
            stage.mkdir()
            ok = prepare()
            self.assertEqual(ok.returncode, 0, ok.stderr)
            self.assertEqual(json.loads(ok.stdout)['assignments'], [['2', 'B'], ['12', 'A']])
            self.assertEqual((stage / 'pack/base/data.txt').read_text(encoding='utf-8'), 'new base')
            self.assertEqual(old.read_text(encoding='utf-8'), 'keep me')
            incomplete = subprocess.run([*run._dmb_cmd(), 'verify-control', 'outcome-collect',
                                         '--root', str(root), '--task', 'kitty', '--run-id', 'probe'],
                                        capture_output=True, encoding='utf-8', timeout=10)
            self.assertEqual(incomplete.returncode, 2, incomplete.stderr)
            self.assertIn('candidate is missing its folder', incomplete.stderr)
            self.assertEqual(old.read_text(encoding='utf-8'), 'keep me')
            self.assertFalse((runs / 'measurements.json').exists())
            (stage / 'measurements.json').write_text('{}\n', encoding='utf-8')
            publish = [*run._dmb_cmd(), 'verify-control', 'outcome-publish-collection',
                       '--root', str(root), stage.name, 'kitty', 'probe']
            with (runs / 'collection-publish.lock').open('w+b') as lock:
                if sys.platform == 'win32':
                    import msvcrt
                    msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
                else:
                    import fcntl
                    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                competing = subprocess.run(publish, capture_output=True, encoding='utf-8', timeout=10)
                self.assertEqual(competing.returncode, 2, competing.stderr)
                self.assertIn('publication lock unavailable', competing.stderr)
                self.assertEqual(old.read_text(encoding='utf-8'), 'keep me')
                self.assertFalse((runs / 'measurements.json').exists())
            (runs / 'measurements.json').mkdir()
            failed = subprocess.run(publish, capture_output=True, encoding='utf-8', timeout=10)
            self.assertEqual(failed.returncode, 2, failed.stderr)
            self.assertEqual(old.read_text(encoding='utf-8'), 'keep me')
            (runs / 'measurements.json').rmdir()
            result = subprocess.run(publish, capture_output=True, encoding='utf-8', timeout=10)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((runs / 'measurements.json').read_text(encoding='utf-8'), '{}\n')
            self.assertEqual((pack / 'base/data.txt').read_text(encoding='utf-8'), 'new base')
            self.assertFalse(old.exists())
            self.assertFalse(stage.with_suffix('.previous').exists())

    def test_comparison_snapshot_normalizes_text_and_skips_runtime_state(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            project = root / 'project'
            (project / 'src').mkdir(parents=True)
            (project / 'src/z.txt').write_bytes(b'a\r\nb\rc\xff')
            (project / 'empty.txt').touch()
            for name in ('.git', '.omp', '.scratch', '.worktrees', 'node_modules'):
                ignored = project / 'src' / name
                ignored.mkdir()
                (ignored / 'excluded').touch()
            command = [*run._dmb_cmd(), 'verify-control', 'outcome-snapshot-tree', '--root', str(root)]

            def snapshot(directory):
                return subprocess.run([*command, str(directory)], capture_output=True,
                                      encoding='utf-8', timeout=10)

            result = snapshot(project)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(list(json.loads(result.stdout).items()),
                             [('empty.txt', ''), ('src/z.txt', 'a\nb\nc\ufffd')])
            rejected = snapshot(root.parent)
            self.assertEqual(rejected.returncode, 2)
            self.assertIn('within the repository', rejected.stderr)
            if sys.platform != 'win32':
                (project / r'src\z.txt').write_text('must not alias src/z.txt', encoding='utf-8')
                rejected = snapshot(project)
                self.assertEqual(rejected.returncode, 2)
                self.assertIn('unsafe relative path', rejected.stderr)

    def test_blind_transcript_preserves_raw_events_and_redacts_before_truncation(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            run_dir = root / 'runs'
            helper_dir = run_dir / 'sessions' / 's1'
            helper_dir.mkdir(parents=True)
            candidate = r'C:\work\kitty-1'
            raw_reply = r'Used Deepmode playbooks in C:/work\kitty-1 (KITTY-1), see `.omp/./skills/build/SKILL.md`.'
            args = {'path': 'x' * 392 + ' ' + candidate}
            calls = [{'type': 'toolCall', 'name': 'read', 'arguments': args},
                     {'type': 'toolCall', 'name': 'read', 'arguments': {'path': 'skill://deepmodebot'}},
                     {'type': 'toolCall', 'name': 'list', 'arguments': {
                         'path': 'src', 'context': [{'file': r'.OMP\./SKILLS\review'}]}},
                     {'type': 'toolCall', 'name': 'grep\r', 'arguments': {'pattern': 'one\rtwo'}}]

            def event(parts):
                return json.dumps({'type': 'message_end', 'message': {'role': 'assistant', 'content': parts}})

            (run_dir / 'events.jsonl').write_text(event([{'type': 'text', 'text': raw_reply}, *calls]),
                                                   encoding='utf-8')
            (helper_dir / 'worker.jsonl').write_text(event([
                {'type': 'toolCall', 'name': 'read', 'arguments': {'path': candidate.replace('\\', '/')}}]),
                encoding='utf-8')
            command = [*run._dmb_cmd(), 'verify-control', 'outcome-read-run', '--root', str(root), str(run_dir)]

            def read(*extra):
                return json.loads(subprocess.run([*command, *extra], capture_output=True, encoding='utf-8',
                                                 timeout=10, check=True).stdout)

            *audit, blind = read(candidate.replace('\\', '/'), 'kitty')
            self.assertEqual(audit, read())
            self.assertEqual(audit[0], raw_reply)
            self.assertEqual(audit[3][0]['args'], args)
            self.assertEqual(blind['reply'], 'Used the workflow checklists in <project> (<project>), see `<skill>`.\n')
            self.assertEqual(blind['actions'].splitlines(), [
                'read: ' + 'x' * 392 + ' <projec', 'grep : one two', '[helper] read: <project>'])

    def test_preview_ignores_non_candidates_and_counts_displayed_rubric(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            task = root / 'evals/outcome/tasks/kitty'
            (task / 'project').mkdir(parents=True)
            (task / 'prompt.txt').write_text('  Fix the feature.  ', encoding='utf-8')
            rubric = '  1. **Correctness**\n2. **Maintenance**\n'
            (task / 'rubric.md').write_text(rubric, encoding='utf-8')
            runs = root / '.scratch/kitty-preview-runs'
            runs.mkdir(parents=True)
            pack = root / '.scratch/kitty-preview-review'
            for name in ('B/repo', 'A/repo', 'base/repo', 'notes'):
                (pack / name).mkdir(parents=True)
            result = subprocess.run([*run._dmb_cmd(), 'verify-control', 'outcome-judge-preview',
                                     '--root', str(root), '--task', 'kitty', '--run-id', 'preview'],
                                    capture_output=True, encoding='utf-8', timeout=10, check=True)
            self.assertIn('per developer: A, B.', result.stdout)
            self.assertIn('its 2 criterion scores', result.stdout)
            self.assertIn('"A": {"scores": [0, 0]', result.stdout)
            self.assertEqual((runs / 'judge-prompt.txt').read_text(encoding='utf-8'), result.stdout)

    def test_live_actions_refuse_to_overwrite_previous_attempts(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            runs = root / '.scratch/kitty-preserve-runs'
            for directory in ('1', 'judge-1'):
                (runs / directory).mkdir(parents=True)
                (runs / directory / 'events.jsonl').write_bytes(b'{"evidence":"keep"}\n')
            key = runs / 'key.json'
            key.write_bytes(b'{"candidates":{"1":{}}}\n')
            for action, flags in [
                ('outcome-run', ['--model', 'fixture/first']),
                ('outcome-judge', ['--judge-model', 'fixture/first', '--judge-model', 'fixture/second']),
            ]:
                with self.subTest(action=action):
                    result = subprocess.run([*run._dmb_cmd(), 'verify-control', action, '--root', str(root),
                                             '--task', 'kitty', '--run-id', 'preserve', *flags],
                                            capture_output=True, encoding='utf-8', timeout=10)
                    self.assertEqual(result.returncode, 2, result.stderr)
                    self.assertIn('already exist', result.stderr)
            for directory in ('1', 'judge-1'):
                self.assertEqual((runs / directory / 'events.jsonl').read_bytes(), b'{"evidence":"keep"}\n')
            self.assertEqual(key.read_bytes(), b'{"candidates":{"1":{}}}\n')
            self.assertFalse((runs / 'judge-models.json').exists())

    def test_candidate_does_not_replace_a_prepared_command_after_interruption(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            candidate = root / '.scratch/kitty-partial-runs/1'
            candidate.mkdir(parents=True)
            (candidate.parent / 'key.json').write_bytes(b'{"candidates":{"1":{}}}\n')
            previous = candidate / 'command.json'
            previous.write_bytes(b'["prior-command"]\n')
            result = subprocess.run([*run._dmb_cmd(), 'verify-control', 'outcome-run', '--root', str(root),
                                     '--task=kitty', '--run-id=partial', '--model=fixture/first'],
                                    capture_output=True, encoding='utf-8', timeout=10)
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertIn('already exist', result.stderr)
            self.assertEqual(previous.read_bytes(), b'["prior-command"]\n')
            self.assertFalse((candidate / 'events.jsonl').exists())


class TapExecution(unittest.TestCase):
    def test_directives_and_invalid_execution_cannot_pass(self):
        cases = [
            ("ok 1 - fix # SKIP unavailable\n1..1\n", 0),
            ("ok 1 - fix # TODO later\n1..1\n", 0),
            ("ok 1 - fix\nok 2 - fix\n1..2\n", 0),
            ("ok 1 - fix\n1..2\n", 0),
            ("ok x - fix\n1..1\n", 0),
            ("ok 1 - fix\n", 0),
            ("ok 1 - fix\n1..1\n", 1),
            ("1..0\n", 0),
        ]
        for text, code in cases:
            with self.subTest(text=text, code=code):
                self.assertEqual(run.parse_tap(text, code)["pass"], 0)

    def test_orphan_and_overlapping_subtests_do_not_count_as_evidence(self):
        cases = [
            ('ok 1 - root\n    ok 1 - stray\n1..1\n', 'orphan TAP result'),
            ('# Subtest: A\n    ok 1 - lost\n# Subtest: B\n    ok 2 - kept\n'
             '    1..2\nok 1 - B\n1..1\n', 'overlapping TAP subtest'),
            ('# Subtest: A\n    1..0\nok 1 - A\n    ok 1 - stale\n1..1\n', 'orphan TAP result'),
        ]
        for text, error in cases:
            with self.subTest(error=error, text=text):
                report = run.parse_tap(text, 0)
                self.assertFalse(report['valid'])
                self.assertEqual(report['pass'], 0)
                self.assertIn(error, report['errors'])

    def test_yaml_diagnostics_cannot_supply_tap_results(self):
        text = ('ok 1 - control\n  ---\n  message: |\n    ok 1 - invented\n  ...\n1..1\n')
        report = run.parse_tap(text, 0)
        self.assertTrue(report['valid'], report)
        self.assertTrue(run.required_gate(report, ['control']))
        self.assertFalse(run.required_gate(report, ['control', 'invented']))
        self.assertEqual(run.parse_tap(text.replace('\n', '\r\n'), 0), report)
        unterminated = run.parse_tap(text.replace('  ...\n', ''), 0)
        self.assertFalse(unterminated['valid'])
        self.assertIn('unterminated TAP diagnostic', unterminated['errors'])
        unattached = run.parse_tap('  ---\n    ok 1 - invented\n  ...\nok 1 - control\n1..1\n', 0)
        self.assertFalse(unattached['valid'])
        self.assertIn('unattached TAP diagnostic', unattached['errors'])
        self.assertEqual([row['name'] for row in unattached['results']], ['control'])

    def test_hierarchical_identities_and_execution(self):
        text = ("# Subtest: suite\n    # Subtest: fix\n    ok 1 - fix\n"
                "    1..1\nok 1 - suite\n1..1\n")
        result = run.parse_tap(text, 0)
        self.assertTrue(result["valid"], result)
        self.assertEqual([r["name"] for r in result["results"]], ["suite / fix", "suite"])
        self.assertTrue(run.required_gate(result, ["suite / fix", "suite"]))
        self.assertFalse(run.required_gate(result, ["suite"]))

    def test_timeout_and_empty_selection(self):
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as temporary:
            Path(temporary, "spec.js").write_text("setTimeout(() => {}, 1000);", encoding="utf-8")
            result = run.node_tests(["spec.js"], Path(temporary), timeout=0.05)
            self.assertEqual(result["exit"], "timeout")
            self.assertFalse(result["valid"])
            self.assertFalse(run.node_tests([], Path(temporary))["valid"])

    def test_real_skipped_test_is_not_executed(self):
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as temporary:
            folder = Path(temporary)
            (folder / "checks.mjs").write_text(
                "import test from 'node:test';\n"
                "test('control', () => {});\n"
                "test.skip('fix', () => { throw Error('must run'); });\n", encoding="utf-8")
            result = run.node_tests(["checks.mjs"], folder)
            self.assertEqual(result["pass"], 1)
            self.assertFalse(run.required_gate(result, ["control", "fix"]))
            self.assertFalse(result["results"][1]["executed"])

    def test_cli_grades_tap_without_importing_the_evaluator(self):
        self.assertEqual(native('outcome-parse-tap', packet={'stdout': 'ok 1 - fix\n1..1\n', 'code': 0})['pass'], 1)


class JudgmentIsolation(unittest.TestCase):
    def test_judge_input_batch_preserves_saved_reply_and_raw_calls(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            runs = root / '.scratch/fixture-runs'
            first = runs / 'judge-1'
            second = runs / 'judge-2'
            first.mkdir(parents=True)
            second.mkdir()
            (runs / 'judge-models.json').write_text('["z", "a"]', encoding='utf-8')
            for folder in (first, second):
                (folder / 'meta.json').write_text('{"pack":"fixture","exit":0}', encoding='utf-8')
                event = {'type': 'message_end', 'message': {'role': 'assistant', 'content': [
                    {'type': 'text', 'text': '\x1c transcript\r\nreply\rmore \x1f'},
                    {'type': 'toolCall', 'name': 'read', 'arguments': {'path': 'repo/source'}},
                ]}}
                (folder / 'events.jsonl').write_text(json.dumps(event), encoding='utf-8')
            original = b' saved\r\nreply\r '
            (first / 'reply.md').write_bytes(original)
            command = [*run._dmb_cmd(), 'verify-control', 'outcome-judge-inputs',
                       '--root', str(root), 'fixture', '--reparse']
            result = subprocess.run(command, capture_output=True, encoding='utf-8', timeout=10, check=True)
            batch = json.loads(result.stdout)
            self.assertEqual([model for model, _ in batch], ['z', 'a'])
            self.assertEqual(batch[0][1]['reply'], 'saved\nreply')
            self.assertEqual(batch[0][1]['calls'], [{'name': 'read', 'args': {'path': 'repo/source'}}])
            self.assertEqual((first / 'reply.md').read_bytes(), original)
            self.assertEqual(batch[1][1]['reply'], 'transcript\nreply\nmore')
            generated = b'transcript\nreply\nmore\n'
            if sys.platform == 'win32':
                generated = generated.replace(b'\n', b'\r\n')
            self.assertEqual((second / 'reply.md').read_bytes(), generated)
            live = subprocess.run(command[:-1], capture_output=True, encoding='utf-8', timeout=10, check=True)
            replay = subprocess.run(command, capture_output=True, encoding='utf-8', timeout=10, check=True)
            self.assertEqual(json.loads(live.stdout), json.loads(replay.stdout))

    def test_native_judge_finalization_preserves_evidence_on_failure(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            runs = root / '.scratch/fixture-runs'
            runs.mkdir(parents=True)
            task = root / 'evals/outcome/tasks/fixture'
            (task / 'project').mkdir(parents=True)
            (task / 'rubric.md').write_text('  1. **Correctness**\n', encoding='utf-8')
            (root / '.scratch/fixture-review/A/repo').mkdir(parents=True)
            (root / '.scratch/fixture-review/notes').mkdir()
            measurement = {'label': 'A', 'variant': 'plain', 'contaminated': False,
                           'process_finished': True, 'exit': 0, 'hidden': {'approved': True},
                           'specs_after': {'pass': 1, 'fail': 0, 'valid': True}}
            (runs / 'measurements.json').write_text(json.dumps({'1': measurement}), encoding='utf-8')
            (runs / 'key.json').write_text(json.dumps({'candidates': {'1': {}, '2': {}}}), encoding='utf-8')
            first = {'hits': [], 'meta': {'exit': 0, 'pack': 'fixture'}, 'cost': 0, 'models': [],
                     'reply': '```json\n{"A":{"scores":[2],"notes":"first"}}\n```'}
            second = {**first, 'reply': '```json\n{"A":{"scores":[1],"notes":"second"}}\n```'}
            cli = [*run._dmb_cmd(), 'verify-control']

            def finalize(verdicts):
                return subprocess.run([*cli, 'outcome-finalize-judges', '--root', str(root), 'fixture'],
                                      input=json.dumps({'judges': verdicts}),
                                      capture_output=True, encoding='utf-8', timeout=10)

            result = finalize([['z', first], ['a', second]])
            self.assertEqual(result.returncode, 0, result.stderr)
            path = runs / 'judges.json'
            saved = path.read_bytes()
            record = json.loads(saved)
            self.assertEqual(list(record['judges']), ['z', 'a'])
            self.assertEqual((record['assigned'], record['execution_approved']), (2, 1))
            self.assertEqual(record['agreement']['mean_abs_total_diff'], 1.0)
            reopened = subprocess.run([*cli, 'outcome-judge-report', '--root', str(root), 'fixture'],
                                      capture_output=True, encoding='utf-8', timeout=10, check=True)
            self.assertEqual(reopened.stdout, result.stdout)
            bad = finalize([['z', first], ['a', {**second, 'meta': {'exit': 0}}]])
            self.assertEqual(bad.returncode, 2, bad.stderr)
            self.assertEqual(path.read_bytes(), saved)
            ineligible = finalize([['z', first], ['a', {**second, 'reply': 'no score fence'}]])
            self.assertEqual(ineligible.returncode, 0, ineligible.stderr)
            record = json.loads(path.read_bytes())
            self.assertNotIn('agreement', record)
            self.assertFalse(record['judges']['a']['eligible'])
            self.assertIn('no fenced json block', record['judges']['a']['parse_error'])
            contaminated = finalize([['z', first], ['a', {**second, 'hits': ['outside']}]])
            self.assertEqual(contaminated.returncode, 0, contaminated.stderr)
            rejected = json.loads(path.read_bytes())['judges']['a']
            self.assertTrue(rejected['contaminated'])
            self.assertIsNone(rejected['scores'])
            self.assertEqual(rejected['raw_scores']['A']['total'], 1)
            (runs / 'judge-models.json').write_text('["z", "a"]', encoding='utf-8')
            saved_packs = [root / '.scratch' / name for name in ('z-private-pack', 'a-private-pack')]
            for index, (attempt, pack) in enumerate(zip([first, second], saved_packs), 1):
                folder = runs / f'judge-{index}'
                folder.mkdir()
                (folder / 'meta.json').write_text(json.dumps({'pack': str(pack), 'exit': 0}), encoding='utf-8')
                (folder / 'reply.md').write_bytes(attempt['reply'].replace('\n', '\r\n').encode())
                calls = [] if index == 1 else [{'type': 'toolCall', 'name': 'read', 'arguments': {'path': '../peer.txt'}}]
                event = {'type': 'message_end', 'message': {'role': 'assistant', 'content': [
                    {'type': 'text', 'text': 'not the saved reply'}, *calls,
                ]}}
                (folder / 'events.jsonl').write_text(json.dumps(event), encoding='utf-8')
            reply = runs / 'judge-2/reply.md'
            original = reply.read_bytes()
            reparse = subprocess.run([*cli, 'outcome-judge-reparse', '--root', str(root), '--task', 'fixture'],
                                     capture_output=True, encoding='utf-8', timeout=10, check=True)
            row = json.loads(path.read_bytes())['judges']['a']
            self.assertEqual(row['outside_paths'], ['main read: ../peer.txt'])
            self.assertEqual(row['raw_scores']['A']['total'], 1)
            self.assertIsNone(row['scores'])
            self.assertEqual(reply.read_bytes(), original)
            self.assertIn('main read: ../peer.txt', reparse.stdout)

    def test_saved_judgment_renders_in_recorded_order(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            runs = root / '.scratch/fixture-runs'
            runs.mkdir(parents=True)
            measurements = {'1': {'label': 'A', 'variant': 'plain'}}
            judges = {'z': {'outside_paths': []}, 'a': {'outside_paths': ['outside']}}
            agreement = {'spearman': 1, 'exact': 0.5}
            (runs / 'measurements.json').write_text(json.dumps(measurements), encoding='utf-8')
            (runs / 'judges.json').write_text(json.dumps({'letters': ['A'], 'judges': judges,
                                                        'agreement': agreement}), encoding='utf-8')
            command = [*run._dmb_cmd(), 'verify-control', 'outcome-judge-report', '--root', str(root)]
            result = subprocess.run([*command, 'fixture'], capture_output=True, encoding='utf-8',
                                    timeout=10, check=True)
            self.assertEqual([line.split(':', 1)[0] for line in result.stdout.splitlines()[:2]], ['z', 'a'])
            self.assertIn("agreement: {'spearman': 1, 'exact': 0.5}", result.stdout)
            packet = {'measurements': measurements, 'letters': ['A'], 'judges': list(judges.items()),
                      'agreement': list(agreement.items())}
            previous = subprocess.run(command, input=json.dumps(packet), capture_output=True,
                                      encoding='utf-8', timeout=10, check=True)
            self.assertEqual(result.stdout, previous.stdout)
            rejected = subprocess.run([*command, '../fixture'], capture_output=True,
                                      encoding='utf-8', timeout=10)
            self.assertEqual(rejected.returncode, 2, rejected.stderr)

    def test_collection_finalization_orders_candidates_and_recomputes_approval(self):
        run.SCRATCH.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=run.SCRATCH) as work:
            root = Path(work)
            stage = root / '.scratch/collect-fixture'
            (stage / 'pack').mkdir(parents=True)
            command = [*run._dmb_cmd(), 'verify-control', 'outcome-finalize-collection',
                       '--root', str(root), stage.name, 'fixture']
            valid = {'outside_paths': [], 'process_finished': True, 'exit': 0,
                     'hidden': {'approved': True}, 'specs_after': {'valid': True, 'pass': 1, 'fail': 0}}
            contaminated = {**valid, 'outside_paths': ['read: outside'], 'execution_approved': True}
            dest = stage / 'measurements.json'

            def finalize(rows):
                return subprocess.run(command, input=json.dumps(rows), capture_output=True,
                                      encoding='utf-8', timeout=10)

            self.assertEqual(finalize([['2', valid], ['2', contaminated]]).returncode, 2)
            self.assertFalse(dest.exists())
            result = finalize([['2', valid], ['10', contaminated]])
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn('CONTAMINATED', result.stdout)
            saved = dest.read_bytes()
            rows = json.loads(saved)
            self.assertEqual(list(rows), ['2', '10'])
            self.assertTrue(rows['2']['execution_approved'])
            self.assertFalse(rows['10']['execution_approved'])
            self.assertEqual(finalize([['2', contaminated]]).returncode, 2)
            self.assertEqual(dest.read_bytes(), saved)

    def test_contaminated_and_failed_judges_are_not_accepted(self):
        scores = {"A": {"scores": [2], "total": 2}}
        for hits, code in ((["outside"], 0), ([], 1)):
            with self.subTest(hits=hits, code=code):
                verdict = run.judge_verdict(scores, None, hits, {"exit": code, "pack": "pack"}, 0, [])
                self.assertIsNone(verdict["scores"])
                self.assertEqual(verdict["raw_scores"], scores)
                self.assertFalse(verdict["eligible"])

    def test_judge_votes_never_promote_failed_or_missing_attempts(self):
        key = {"candidates": {str(i): {} for i in range(1, 8)}}
        valid = {"execution_approved": True, "contaminated": False, "hidden": {"approved": True},
                 "process_finished": True, "exit": 0, "specs_after": {"pass": 1, "fail": 0, "valid": True}}
        measurements = {
            "1": valid, "2": {**valid, "hidden": {"approved": False}}, "3": {**valid, "contaminated": True},
            "4": {**valid, "process_finished": False}, "5": {**valid, "exit": 1},
            "6": {**valid, "specs_after": {"valid": False}}, "extra": valid,
        }
        self.assertEqual(run.execution_summary(key, measurements), {"assigned": 7, "execution_approved": 1})


class FrozenOutcome(unittest.TestCase):
    def setUp(self):
        run.SCRATCH.mkdir(parents=True, exist_ok=True)
        self.temporary = tempfile.TemporaryDirectory(dir=run.SCRATCH)
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.home = self.root / "task"
        project = self.home / "project"
        for directory in (project / "spec", self.home / "hidden", self.home / "reference"):
            directory.mkdir(parents=True, exist_ok=True)
        (project / "value.mjs").write_text("export const fixed = false; export const prior = true;\n", encoding="utf-8")
        (project / "spec" / "prior.mjs").write_text(
            "import test from 'node:test'; import assert from 'node:assert/strict';\n"
            "import { prior } from '../value.mjs'; test('prior behavior', () => assert.equal(prior, true));\n",
            encoding="utf-8")
        (self.home / "hidden" / "fix.mjs").write_text(
            "import test from 'node:test'; import assert from 'node:assert/strict';\n"
            "import { fixed, prior } from '../value.mjs';\n"
            "test('fix', () => assert.equal(fixed, true));\n"
            "test('maintenance', () => assert.equal(prior, true));\n", encoding="utf-8")
        (self.home / "reference" / "value.mjs").write_text(
            "export const fixed = true; export const prior = true;\n", encoding="utf-8")
        self.task = SimpleNamespace(home=self.home, project=project)
        self.oracle = run.freeze_oracle(self.task)
        self.candidate = self.root / "candidate"
        shutil.copytree(project, self.candidate)

    def score(self):
        return run.hidden_checks(self.task, self.candidate, self.oracle)

    def test_fixes_do_not_replace_preservation(self):
        (self.candidate / "value.mjs").write_text(
            "export const fixed = true; export const prior = false;\n", encoding="utf-8")
        (self.candidate / "spec" / "prior.mjs").unlink()
        result = self.score()
        self.assertFalse(result["approved"])
        self.assertFalse(result["baseline_preserved"])
        self.assertEqual(result["total"], 2)
        self.assertEqual(self.oracle["maintenance"], ["maintenance"])
        self.assertEqual(self.oracle["fixes"], ["fix"])

    def test_frozen_checks_and_original_assertions_survive_candidate_edits(self):
        shutil.copytree(self.home / "reference", self.candidate, dirs_exist_ok=True)
        (self.candidate / "spec" / "prior.mjs").write_text("throw Error('candidate spec');", encoding="utf-8")
        (self.home / "hidden" / "fix.mjs").write_text("throw Error('mutated oracle');", encoding="utf-8")
        result = self.score()
        self.assertTrue(result["approved"], result)
        self.assertEqual(result["passing"], ["fix", "maintenance"])
        self.assertEqual(result["baseline"]["pass"], 1)

    def test_missing_duplicate_and_skipped_results_keep_assigned_denominator(self):
        for tap in ("ok 1 - maintenance\n1..1\n",
                    "ok 1 - fix\nok 2 - fix\n1..2\n",
                    "ok 1 - fix # SKIP\nok 2 - maintenance\n1..2\n"):
            with self.subTest(tap=tap):
                baseline = run.node_tests(["spec/prior.mjs"], self.candidate)
                result = run.hidden_verdict(run.parse_tap(tap, 0), baseline, self.oracle)
                self.assertFalse(result["approved"])
                self.assertEqual(result["total"], 2)
                self.assertIn("fix", result["failed"])

    def test_changed_spec_runs_against_old_code_without_changing_original(self):
        shutil.copytree(self.home / 'reference', self.candidate, dirs_exist_ok=True)
        name = 'spec/new-fix.mjs'
        (self.candidate / name).write_text(
            "import test from 'node:test'; import assert from 'node:assert/strict';\n"
            "import { fixed } from '../value.mjs'; test('new fix', () => assert.equal(fixed, true));\n",
            encoding='utf-8')
        base = self.root / 'staged-base'
        shutil.copytree(self.task.project, base)
        shutil.copytree(self.home / 'reference', self.task.project, dirs_exist_ok=True)
        result = run.hidden_checks(self.task, self.candidate, self.oracle, comparison=(base, [name]))
        self.assertTrue(result['hidden']['approved'])
        self.assertEqual(result['specs_after']['pass'], 2)
        self.assertFalse(result['specs_on_old_code']['valid'])
        self.assertIn('new fix', [row['name'] for row in result['specs_on_old_code']['results'] if not row['ok']])
        self.assertFalse((base / name).exists())
        self.assertFalse((self.task.project / name).exists())

    def test_collection_grades_against_staged_base(self):
        import difflib
        scratch = self.root / '.scratch'
        base = self.root / 'evals/outcome/tasks/fixture/project'
        pack = scratch / 'fixture-review'
        runs = scratch / 'fixture-runs'
        (runs / '1').mkdir(parents=True)
        shutil.copytree(self.task.project, base)
        shutil.copytree(self.home / 'reference', self.candidate, dirs_exist_ok=True)
        shutil.copytree(self.home / 'reference', self.task.project, dirs_exist_ok=True)
        name = 'spec/new-fix.mjs'
        (self.candidate / name).write_text(
            "import test from 'node:test'; import assert from 'node:assert/strict';\n"
            "import { fixed } from '../value.mjs'; test('new fix', () => assert.equal(fixed, true));\n",
            encoding='utf-8')
        delta = {
            'add.txt': ('', 'added without newline'),
            'delete.txt': ('removed\n', ''),
            'empty.txt': ('', ''),
            'repeat.txt': ('first\n' + 'repeat\n' * 210 + 'last\n',
                           'head\n' + 'repeat\n' * 209 + 'tail\n'),
            'unicode.txt': ('a\u2028b\nc', 'a\u2028x\nc\n'),
            'header-prefix.txt': ('--old\n', '++new\n'),
            'hunks.txt': ('a\n' + ''.join(f'{i}\n' for i in range(10)) + 'b\n',
                          'x\n' + ''.join(f'{i}\n' for i in range(10)) + 'y\n'),
        }
        for filename, (old, new) in delta.items():
            if filename not in {'add.txt', 'empty.txt'}:
                (base / filename).write_bytes(old.encode())
            if filename != 'delete.txt':
                (self.candidate / filename).write_bytes(new.encode())
        delta[name] = ('', (self.candidate / name).read_text(encoding='utf-8'))
        delta['value.mjs'] = ((base / 'value.mjs').read_text(encoding='utf-8'),
                              (self.candidate / 'value.mjs').read_text(encoding='utf-8'))
        expected = ''.join(line if line.endswith('\n') else line + '\n'
                           for filename, (old, new) in sorted(delta.items())
                           for line in difflib.unified_diff(old.splitlines(True), new.splitlines(True),
                                                           f'a/{filename}', f'b/{filename}'))
        tool = {'type': 'toolCall', 'name': 'read', 'arguments': {'path': '../outside.txt'}}
        message = {'role': 'assistant', 'provider': 'fixture', 'model': 'saved',
                   'content': [{'type': 'text', 'text': 'Delivered.'}, tool]}
        (runs / '1/events.jsonl').write_text(json.dumps({'type': 'message_end', 'message': message}) + '\n',
                                            encoding='utf-8')
        key = {'seed': 7, 'oracle': self.oracle, 'candidates': {
            '1': {'folder': str(self.candidate), 'variant': 'plain', 'exit': 0}}}
        (runs / 'key.json').write_text(json.dumps(key), encoding='utf-8')
        result = subprocess.run([*run._dmb_cmd(), 'verify-control', 'outcome-collect',
                                 '--root', str(self.root), '--task', 'fixture'],
                                capture_output=True, encoding='utf-8', timeout=30)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('CONTAMINATED', result.stdout)
        measurement = json.loads((runs / 'measurements.json').read_text(encoding='utf-8'))['1']
        self.assertEqual(measurement['outside_paths'], ['main read: ../outside.txt'])
        self.assertEqual(measurement['files_read'], ['../outside.txt'])
        self.assertEqual(measurement['models'], ['fixture/saved'])
        self.assertTrue(measurement['process_finished'])
        self.assertTrue(measurement['contaminated'])
        self.assertFalse(measurement['execution_approved'])
        self.assertEqual(measurement['files_changed'], sorted(delta))
        self.assertEqual(measurement['new_or_changed_specs'], [name])
        self.assertEqual(measurement['diff_lines'], sum(line.startswith(('+', '-'))
                         and not line.startswith(('+++', '---')) for line in expected.splitlines()))
        self.assertTrue(measurement['hidden']['approved'])
        self.assertEqual(measurement['specs_after']['pass'], 2)
        self.assertEqual([r['name'] for r in measurement['specs_on_old_code']['results'] if not r['ok']],
                         ['new fix'])
        self.assertFalse((base / name).exists())
        self.assertTrue((pack / 'A/repo' / name).is_file())
        target = pack / 'A'
        if sys.platform == 'win32':
            expected = expected.replace('\n', '\r\n')
        self.assertEqual((target / 'diff.patch').read_bytes(), expected.encode('utf-8'))
        self.assertEqual((target / 'reply.md').read_text(encoding='utf-8'), 'Delivered.\n')
        self.assertEqual((target / 'actions.txt').read_text(encoding='utf-8'), 'read: ../outside.txt\n')
        command = [*run._dmb_cmd(), 'verify-control', 'outcome-copy-deliverable',
                   '--root', str(self.root), '--with-artifacts', str(self.candidate), str(target / 'repo')]
        retry = subprocess.run(command, input=json.dumps({'reply': 'replacement', 'actions': '', 'patch': ''}),
                               capture_output=True, encoding='utf-8', timeout=10)
        self.assertEqual(retry.returncode, 2)
        self.assertIn('candidate pack already exists', retry.stderr)
        self.assertEqual((target / 'reply.md').read_text(encoding='utf-8'), 'Delivered.\n')
        rejected = pack / 'B'
        command = [*run._dmb_cmd(), 'verify-control', 'outcome-grade-and-stage',
                   '--root', str(self.root), str(self.candidate), str(base), str(rejected / 'repo')]
        request = {'oracle': {**self.oracle, 'digest': 'invalid'},
                   'supplied_skills': [], 'reply': '', 'actions': ''}
        result = subprocess.run(command, input=json.dumps(request), capture_output=True,
                                encoding='utf-8', timeout=10)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn('frozen oracle digest mismatch', result.stderr)
        self.assertFalse(rejected.exists())

    def test_oracle_tampering_is_rejected(self):
        self.oracle["required"] = ["maintenance"]
        with self.assertRaisesRegex(ValueError, "digest"):
            self.score()


if __name__ == "__main__":
    unittest.main()
