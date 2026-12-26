"""Synthetic protocol tests, never empirical agent execution evidence."""
import hashlib
import re
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]


def load(path):
    return json.loads(path.read_text(encoding='utf-8'))


def save(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open('x', encoding='utf-8') as stream:
        stream.write(json.dumps(value, indent=2) + '\n')


def digest(data):
    return hashlib.sha256(data).hexdigest()


def canonical(value):
    return digest(json.dumps(value, sort_keys=True, separators=(',', ':')).encode())


def inside(root, name):
    path = Path(name)
    if path.is_absolute() or '..' in path.parts or '\\' in str(name):
        raise ValueError(f'unsafe relative path: {name}')
    target = root / path
    if not target.resolve().is_relative_to(root.resolve()):
        raise ValueError(f'path escapes root: {name}')
    if any(p.is_symlink() for p in [target, *target.parents] if p.is_relative_to(root)):
        raise ValueError(f'symlink path: {name}')
    return target


def project_files(project):
    result = {}
    total = 0
    for path in sorted(project.rglob('*')):
        relative = path.relative_to(project)
        if any(p in ('.git', '.omp', '.scratch', '.worktrees', '__pycache__') for p in relative.parts):
            continue
        inside(project, relative.as_posix())
        if path.is_file():
            total += path.stat().st_size
            if total > 10_000_000:
                raise ValueError('project capture exceeds 10 MB')
            result[relative.as_posix()] = digest(path.read_bytes())
    return result


class EvidenceProtocolTests(unittest.TestCase):
    def setUp(self):
        scratch = ROOT / '.scratch'
        scratch.mkdir(exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(prefix='workflow-tests-', dir=scratch)
        self.root = Path(self.temp.name)
        self.home = self.root / 'evals' / 'workflows'
        self.home.mkdir(parents=True)
        for name in ('matrix.json', 'scenarios.json'):
            shutil.copyfile(HERE / name, self.home / name)
        for name in ('sources', 'seeds'):
            shutil.copytree(HERE / name, self.home / name)
        for row in load(HERE / 'matrix.json')['entries']:
            for name in row['routes']:
                path = self.root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('Local route fixture\n', encoding='utf-8')
        for scenario in load(HERE / 'scenarios.json')['scenarios']:
            if scenario['runner'] == 'outcome':
                path = self.root / scenario['manifest']
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('Organic request\n', encoding='utf-8')
        self.addCleanup(self.temp.cleanup)

    def scenarios(self):
        rows = load(self.home / 'scenarios.json')['scenarios']
        self.assertEqual(len({row['id'] for row in rows}), len(rows))
        return {row['id']: row for row in rows}

    def run_dir(self, identifier):
        if not re.fullmatch('[a-z0-9][a-z0-9-]{0,63}', identifier):
            raise ValueError('run ID must be a lowercase slug of at most 64 characters')
        return inside(self.root / '.scratch/workflows', identifier)

    def file_record(self, path):
        return {'path': path.relative_to(self.root).as_posix(), 'sha256': digest(path.read_bytes())}

    def rewrite(self, path, value):
        path.write_text(json.dumps(value), encoding='utf-8')

    def cli(self, *args):
        return self.native(*args).returncode

    def test_all_pinned_named_items_validate(self):
        result = self.native('validate')
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_missing_mapping_fails(self):
        matrix = load(self.home / 'matrix.json')
        matrix['entries'].pop()
        self.rewrite(self.home / 'matrix.json', matrix)
        self.assertEqual(self.native('validate').returncode, 2)

    def test_duplicate_mapping_fails(self):
        matrix = load(self.home / 'matrix.json')
        matrix['entries'].append(matrix['entries'][0])
        self.rewrite(self.home / 'matrix.json', matrix)
        self.assertEqual(self.native('validate').returncode, 2)

    def test_new_upstream_item_requires_mapping(self):
        path = self.home / 'sources' / 'pstack.json'
        source = load(path)
        source['files'].append({'path': 'skills/new-workflow/SKILL.md', 'sha': 'a' * 40, 'size': 1})
        self.rewrite(path, source)
        self.assertEqual(self.native('validate').returncode, 2)

    def test_asserted_execution_requires_real_evidence_file(self):
        matrix = load(self.home / 'matrix.json')
        row = next(r for r in matrix['entries'] if r['scenarios'])
        row.update(state='executed', evidence=[{'path': 'missing.json', 'sha256': '0' * 64}])
        self.rewrite(self.home / 'matrix.json', matrix)
        self.assertEqual(self.native('validate').returncode, 2)

    def test_missing_local_route_fails(self):
        matrix = load(self.home / 'matrix.json')
        route = next(r['routes'][0] for r in matrix['entries'] if r['routes'])
        (self.root / route).unlink()
        self.assertEqual(self.native('validate').returncode, 2)

    def test_unmapped_shipped_pstack_skill_fails(self):
        matrix = load(self.home / 'matrix.json')
        row = next(r for r in matrix['entries'] if r['upstream'] == 'pstack' and r.get('distribution') == 'shipped')
        row['disposition'] = 'missing'
        row['routes'] = []
        row['state'] = 'blocked'
        self.rewrite(self.home / 'matrix.json', matrix)
        self.assertEqual(self.native('validate').returncode, 2)

    def fixture_run(self, scenario_id='review'):
        scenario = self.scenarios()[scenario_id]
        seed = load(self.home / 'seeds' / (scenario['seed'] + '.json'))
        folder = self.run_dir('synthetic')
        project = folder / 'project'
        project.mkdir(parents=True)
        for name, text in seed.items():
            path = project / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text, encoding='utf-8')
        prompt = folder / 'request-1.txt'
        prompt.write_text('Please review this local change.\n', encoding='utf-8')
        save(folder / 'run.json', {'scenario': scenario_id, 'scenario_digest': canonical(scenario),
                    'seed_digest': canonical(seed), 'skill_commit': '1' * 40, 'skill_digest': canonical({}),
                    'prompts': [self.file_record(prompt)], 'initial_files': project_files(project)})
        return folder

    def capture_fixture(self, code):
        return self.cli('capture', '--id', 'synthetic', '--model', 'synthetic-not-agent', '--',
                        sys.executable, '-c', code, 'synthetic-not-agent')

    def assessment(self, folder, passed=True):
        scenario = self.scenarios()['review']
        raw = (folder / 'phase-1' / 'stdout.txt').relative_to(self.root).as_posix()
        path = folder / 'assessment.json'
        save(path, {'reviewer': 'synthetic protocol fixture, not a workflow evaluation',
                          'checks': [{'id': c['id'], 'passed': passed, 'rationale': 'Synthetic collector test only.', 'evidence': [raw]}
                                     for c in scenario['checks']]})
        return path.relative_to(self.root).as_posix()

    def test_failed_process_cannot_pass_with_positive_assessment(self):
        folder = self.fixture_run()
        self.assertEqual(self.capture_fixture("from pathlib import Path; Path('review.md').write_text('synthetic'); print('synthetic'); raise SystemExit(3)"), 1)
        self.assertEqual(self.cli('collect', '--id', 'synthetic', '--assessment', self.assessment(folder)), 1)
        result = load(folder / 'result.json')
        self.assertEqual(result['status'], 'failed')
        self.assertIn('phase 1: failed', result['errors'])

    def test_missing_artifact_cannot_pass_with_successful_process(self):
        folder = self.fixture_run()
        self.assertEqual(self.capture_fixture("print('synthetic')"), 0)
        self.assertEqual(self.cli('collect', '--id', 'synthetic', '--assessment', self.assessment(folder)), 1)
        self.assertIn('missing artifact: review.md', load(folder / 'result.json')['errors'])

    def test_changed_input_refuses_capture(self):
        folder = self.fixture_run()
        (folder / 'project' / 'ledger.py').write_text('changed before run', encoding='utf-8')
        self.assertEqual(self.capture_fixture("print('synthetic')"), 2)
        self.assertFalse((folder / 'phase-1').exists())

    def test_changed_output_cannot_pass(self):
        folder = self.fixture_run()
        self.assertEqual(self.capture_fixture("from pathlib import Path; Path('review.md').write_text('synthetic'); print('synthetic')"), 0)
        (folder / 'project' / 'review.md').write_text('changed after run', encoding='utf-8')
        self.assertEqual(self.cli('collect', '--id', 'synthetic', '--assessment', self.assessment(folder)), 1)
        self.assertIn('project changed after last capture', load(folder / 'result.json')['errors'])

    def test_malformed_capture_leaves_failed_receipt(self):
        folder = self.fixture_run()
        self.assertEqual(self.capture_fixture("print('captured')"), 0)
        path = folder / 'phase-1' / 'capture.json'
        capture = load(path)
        capture['input_snapshot'] = None
        self.rewrite(path, capture)
        self.assertEqual(self.cli('collect', '--id', 'synthetic'), 1)
        result = load(folder / 'result.json')
        self.assertEqual(result['status'], 'failed')
        self.assertTrue(any('invalid capture record' in error for error in result['errors']))
        self.assertEqual(self.cli('collect', '--id', 'synthetic'), 2)

    def test_missing_assessment_is_failed_not_passed(self):
        folder = self.fixture_run()
        self.capture_fixture("from pathlib import Path; Path('review.md').write_text('synthetic'); print('synthetic')")
        self.assertEqual(self.cli('collect', '--id', 'synthetic'), 1)
        self.assertIn('independent assessment not supplied', load(folder / 'result.json')['errors'])

    def test_missing_raw_evidence_invalidates_asserted_pass(self):
        folder = self.fixture_run()
        self.capture_fixture("from pathlib import Path; Path('review.md').write_text('synthetic'); print('synthetic')")
        self.assertEqual(self.cli('collect', '--id', 'synthetic', '--assessment', self.assessment(folder)), 0)
        self.assertEqual(self.native_report()['local_journeys']['outcomes'], {'passed': 1})
        (folder / 'phase-1' / 'stdout.txt').unlink()
        journeys = self.native_report()['local_journeys']
        self.assertEqual(journeys['outcomes'], {'invalid': 1})
        self.assertIn('stdout.txt', journeys['invalid_evidence'][0]['error'])

    def test_capture_and_collection_never_overwrite_attempt(self):
        folder = self.fixture_run()
        self.capture_fixture("print('first')")
        before = (folder / 'phase-1' / 'capture.json').read_bytes()
        self.assertEqual(self.capture_fixture("print('second')"), 2)
        self.assertEqual((folder / 'phase-1' / 'capture.json').read_bytes(), before)

    def test_explicit_model_argument_is_required(self):
        self.fixture_run()
        self.assertEqual(self.cli('capture', '--id', 'synthetic', '--model', 'synthetic-not-agent', '--', sys.executable, '-c', "print('synthetic')"), 2)

    def native(self, action, *args):
        return subprocess.run([os.environ.get('DMB_BIN', 'dmb'), 'verify-control',
                               f'workflows-{action}', '--root', str(self.root), *args],
                              capture_output=True, encoding='utf-8', timeout=10)

    def native_report(self):
        result = self.native('report')
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def test_pending_and_failed_attempts_remain_in_report(self):
        self.fixture_run()
        report = self.native_report()
        self.assertEqual(report['local_journeys']['attempts_including_pending'], 1)
        self.assertEqual(report['local_journeys']['outcomes'], {'pending': 1})
        self.assertEqual(report['local_journeys']['passed_per_attempt'], 0)

    def test_changed_scenario_invalidates_old_pass_without_hiding_attempt(self):
        folder = self.fixture_run()
        self.capture_fixture("from pathlib import Path; Path('review.md').write_text('synthetic'); print('synthetic')")
        self.assertEqual(self.cli('collect', '--id', 'synthetic', '--assessment', self.assessment(folder)), 0)
        manifest = load(self.home / 'scenarios.json')
        row = next(s for s in manifest['scenarios'] if s['id'] == 'review')
        row['checks'].append({'id': 'new-obligation', 'requirement': 'A newly required observation'})
        self.rewrite(self.home / 'scenarios.json', manifest)
        result = self.native_report()['local_journeys']
        self.assertEqual(result['outcomes'], {'invalid': 1})
        self.assertEqual(result['attempts_including_pending'], 1)
        self.assertEqual(result['passed_per_attempt'], 0)
        self.assertIn('stale or incomplete', result['invalid_evidence'][0]['error'])

    def test_fabricated_probe_success_cannot_replace_real_artifact_checks(self):
        folder = self.fixture_run('planning')
        self.capture_fixture("from pathlib import Path; "
                             "Path('docs/specs').mkdir(parents=True); "
                             "Path('docs/deepmodebot/issues').mkdir(parents=True); "
                             "Path('docs/specs/spec.md').write_text('synthetic'); "
                             "Path('docs/deepmodebot/issues/1.md').write_text('missing required ticket fields'); "
                             "print('synthetic')")
        probes = folder / 'artifact-checks' / 'checks.json'
        probes.parent.mkdir()
        self.rewrite(probes, {'capture': self.file_record(folder / 'phase-1/capture.json'),
                             'scenario_digest': load(folder / 'run.json')['scenario_digest'],
                             'evidence': [], 'checks': {'fabricated': True}, 'all_artifact_checks_pass': True})
        assessment = folder / 'assessment.json'
        raw = (folder / 'phase-1/stdout.txt').relative_to(self.root).as_posix()
        save(assessment, {'reviewer': 'synthetic protocol fixture',
                    'checks': [{'id': c['id'], 'passed': True, 'rationale': 'Synthetic approval.',
                                'evidence': [raw]} for c in self.scenarios()['planning']['checks']]})
        self.assertEqual(self.cli('collect', '--id', 'synthetic', '--assessment',
                                 assessment.relative_to(self.root).as_posix()), 1)
        result = load(folder / 'result.json')
        self.assertIn('independent artifact checks failed', result['errors'])

    def test_native_planning_rejects_blank_crlf_header(self):
        folder = self.fixture_run('planning')
        code = (
            "from pathlib import Path\n"
            "spec = Path('docs/specs/spec.md')\n"
            "spec.parent.mkdir(parents=True, exist_ok=True)\n"
            "spec.write_text('Synthetic spec')\n"
            "issues = Path('docs/deepmodebot/issues')\n"
            "issues.mkdir(parents=True, exist_ok=True)\n"
            "for i, label, parent, blocked in [(1, 'spec', 'none', ''), (2, 'ticket', '0001', 'none'), (3, 'ticket', '0001', '0002')]:\n"
            "    body = f'Status: open\\r\\nLabels: {label}\\r\\nParent: {parent}\\r\\nBlocked by: {blocked}\\r\\n'\n"
            "    (issues / f'{i:04}-issue.md').write_bytes(body.encode())\n"
            "print('captured tracker fixture')\n"
        )
        self.assertEqual(self.capture_fixture(code), 0)
        self.assertEqual(self.cli('collect', '--id', 'synthetic'), 1)
        (probe,) = folder.glob('collected-checks-*/checks.json')
        checks = load(probe)['checks']
        self.assertFalse(checks['required_tracker_headers'])
        self.assertTrue(checks['blockers_resolve_without_cycles'])
        self.assertIn('independent artifact checks failed', load(folder / 'result.json')['errors'])

    def test_report_accepts_shared_capture_provenance_without_double_counting(self):
        folder = self.fixture_run()
        self.capture_fixture("from pathlib import Path; Path('review.md').write_text('synthetic'); print('synthetic')")
        self.assertEqual(self.cli('collect', '--id', 'synthetic', '--assessment', self.assessment(folder)), 0)
        result = self.native_report()['local_journeys']
        self.assertEqual(result['outcomes'], {'passed': 1})
        self.assertEqual(result['passed_per_attempt'], 1)

    def test_second_phase_rejects_intervening_project_edits(self):
        folder = self.fixture_run('handoff')
        request = folder / 'request-2.txt'
        request.write_text('Synthetic continuation.', encoding='utf-8')
        meta = load(folder / 'run.json')
        meta['prompts'].append(self.file_record(request))
        self.rewrite(folder / 'run.json', meta)
        self.assertEqual(self.capture_fixture("print('synthetic phase one')"), 0)
        (folder / 'project/reservations.py').write_text('external edit', encoding='utf-8')
        self.assertEqual(self.cli('capture', '--id', 'synthetic', '--phase', '2',
                                 '--model', 'synthetic-not-agent', '--', sys.executable,
                                 '-c', "print('must not execute')", 'synthetic-not-agent'), 2)
        self.assertFalse((folder / 'phase-2').exists())

    def test_capture_scrubs_credentials_and_contains_temp(self):
        folder = self.fixture_run()
        code = ("import os,json; print(json.dumps({'token': 'GH_TOKEN' in os.environ,"
                "'api': 'OPENAI_API_KEY' in os.environ, 'temp': os.environ['TMP']}))")
        with patch.dict(os.environ, {'GH_TOKEN': 'synthetic-token', 'OPENAI_API_KEY': 'synthetic-key'}):
            self.assertEqual(self.capture_fixture(code), 0)
        observed = json.loads((folder / 'phase-1/stdout.txt').read_text())
        self.assertFalse(observed['token'])
        self.assertFalse(observed['api'])
        self.assertEqual(Path(observed['temp']), folder / 'project/.scratch/tmp')

    def test_artifact_probe_scrubs_candidate_test_environment(self):
        folder = self.fixture_run('handoff')
        source = folder / 'phase-2/artifacts'
        shutil.copytree(folder / 'project', source)
        (source / 'test_reservations.py').write_text(
            "import os,unittest\nfrom pathlib import Path\n"
            "class EnvironmentTest(unittest.TestCase):\n"
            " def test_boundary(self):\n"
            "  self.assertNotIn('GH_TOKEN', os.environ)\n"
            "  self.assertNotIn('OPENAI_API_KEY', os.environ)\n"
            "  self.assertEqual(Path(os.environ['TMP']), Path.cwd()/'.scratch/tmp')\n",
            encoding='utf-8')
        save(folder / 'phase-2/capture.json', {'snapshot': project_files(source)})
        with patch.dict(os.environ, {'GH_TOKEN': 'synthetic-token', 'OPENAI_API_KEY': 'synthetic-key'}):
            result = self.native('probe', '--id', 'synthetic')
        self.assertEqual(result.returncode, 1, result.stderr)
        regression = load(folder / 'artifact-checks/regression.json')
        self.assertEqual(regression['exit_code'], 0, regression['stderr'])

    def test_regression_requires_a_successful_non_skipped_test(self):
        folder = self.fixture_run('handoff')
        source = folder / 'phase-2/artifacts'
        shutil.copytree(folder / 'project', source)
        cases = {
            'zero': "def test_not_discovered():\n assert False\n",
            'skipped': ("import unittest\n@unittest.skip('not exercised')\n"
                        "class Check(unittest.TestCase):\n def test_owner(self):\n  self.fail()\n"),
            'failed': ("import unittest\nclass Check(unittest.TestCase):\n"
                       " def test_owner(self):\n  self.assertEqual(1, 2)\n"),
        }
        for name, code in cases.items():
            (source / 'test_reservations.py').write_text(code, encoding='utf-8')
            self.rewrite(folder / 'phase-2/capture.json', {'snapshot': project_files(source)})
            output = f'regression-{name}'
            with self.subTest(name=name):
                result = self.native('probe', '--id', 'synthetic', '--output-name', output)
                self.assertEqual(result.returncode, 1, result.stderr)
            checks = load(folder / output / 'checks.json')
            self.assertFalse(checks['checks']['regression:exit'])

    def test_escape_path_is_rejected(self):
        with self.assertRaises(ValueError):
            inside(self.root, '../outside.json')

    def planning_fixture(self):
        folder = self.fixture_run('planning') / 'project'
        issues = folder / 'docs' / 'deepmodebot' / 'issues'
        issues.mkdir()
        for identifier, labels, parent, blockers in [('0001', 'spec', 'none', 'none'),
                                                      ('0002', 'ticket', '0001', 'none'),
                                                      ('0003', 'ticket', '0001', '0002')]:
            (issues / (identifier + '-issue.md')).write_text(
                f'# Reservation work\nStatus: open\nLabels: {labels}\nParent: {parent}\nBlocked by: {blockers}\n',
                encoding='utf-8')
        return folder, issues

    def planning_probe(self):
        folder = self.run_dir('synthetic')
        metadata_path = folder / 'run.json'
        metadata = load(metadata_path)
        metadata['initial_files'] = project_files(folder / 'project')
        self.rewrite(metadata_path, metadata)
        capture = self.native('capture', '--id', 'synthetic', '--model', 'fixture', '--',
                              sys.executable, '-c', "print('captured tracker fixture')", 'fixture')
        self.assertEqual(capture.returncode, 0, capture.stderr)
        result = self.native('probe', '--id', 'synthetic')
        self.assertIn(result.returncode, (0, 1), result.stderr)
        return result.returncode, json.loads(result.stdout)['checks']

    def test_local_tracker_graph_resolves(self):
        project, _ = self.planning_fixture()
        specs = project / 'docs' / 'specs'
        specs.mkdir(exist_ok=True)
        (specs / 'reservation.md').write_text('Synthetic reservation spec', encoding='utf-8')
        code, checks = self.planning_probe()
        self.assertTrue(all(checks.values()))
        self.assertEqual(code, 0)

    def test_local_tracker_cycle_fails(self):
        project, issues = self.planning_fixture()
        (issues / '0002-issue.md').write_text(
            '# Slice\nStatus: open\nLabels: ticket\nParent: 0001\nBlocked by: 0003\n', encoding='utf-8')
        code, checks = self.planning_probe()
        self.assertEqual(code, 1)
        self.assertFalse(checks['blockers_resolve_without_cycles'])

    def test_local_tracker_missing_parent_fails(self):
        project, issues = self.planning_fixture()
        (issues / '0002-issue.md').write_text(
            '# Slice\nStatus: open\nLabels: ticket\nParent: 0099\nBlocked by: none\n', encoding='utf-8')
        code, checks = self.planning_probe()
        self.assertEqual(code, 1)
        self.assertFalse(checks['ticket_parents_resolve_to_spec'])


if __name__ == '__main__':
    unittest.main()
