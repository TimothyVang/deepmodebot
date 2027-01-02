import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { availableParallelism, tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { receiptPath, reviewedWorkflow } from './ci-reviewed-workflow-fixture.mjs';
import { dmbBin, testEnv } from './dmb-bin.mjs';

test('the pinned merge hook reuses reviewed full CI only with the same approval', t => {
  const { root, dmb, run, git, ci, requireExit, jobs, fields, approved } = reviewedWorkflow(t);
  const repo = 'example/reviewed-workflow';
  git('remote', 'add', 'origin', `https://github.com/${repo}.git`);
  const mergeEvent = JSON.stringify({
    session_id: 'reviewed-workflow', cwd: root,
    tool_name: 'Bash', tool_input: { command: `gh pr merge 42 -R ${repo} --merge --match-head-commit ${fields[1]}` },
  });
  const mergeGuard = approval => requireExit(run(dmb, ['hook', 'claude', 'enforce', join(root, '.scratch', 'hooks')],
    { ...approval, DEEPMODEBOT_SPEC_RUBRIC: 'off', DEEPMODEBOT_CODE_QUALITY: 'off' }, mergeEvent), 0);
  assert.match(mergeGuard(approved), /pre-merge requires successful unchanged full CI/);
  assert.deepEqual(jobs(ci(approved, '--full')), { guard: 'passed', required: 'passed' });
  assert.doesNotMatch(mergeGuard(approved), /"permissionDecision"\s*:\s*"deny"/);
  assert.match(mergeGuard({}), /pre-merge requires successful unchanged full CI/);
  assert.equal(existsSync(join(root, receiptPath)), false);
  assert.deepEqual(jobs(ci(approved, '--full')), { guard: 'passed', required: 'passed' });
  assert.doesNotMatch(mergeGuard(approved), /"permissionDecision"\s*:\s*"deny"/);
});

function project(t, workflow) {
  const cwd = mkdtempSync(join(tmpdir(), 'ci-reuse-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true, maxRetries: 8 }));
  const env = { ...testEnv(), DEEPMODEBOT_HOME: join(cwd, '.scratch', 'home') };
  delete env.NODE_TEST_CONTEXT;
  delete env.DMB_LOAD_JOB;
  for (const dir of ['.deepmodebot', '.scratch']) mkdirSync(join(cwd, dir));
  const write = (file, data = '') => writeFileSync(join(cwd, file), data);
  const read = file => readFileSync(join(cwd, file), 'utf8');
  write('.deepmodebot/ci.yml', `name: reuse\njobs:\n${workflow}`);
  function run(label, expected, ...args) {
    const result = spawnSync(dmbBin(), ['gate', 'ci', 'run', '--json', '--parallelism', '2', '--job-memory-mb', '1', ...args],
      { cwd, env, encoding: 'utf8', windowsHide: true, timeout: 30000 });
    assert.equal(result.status, expected, `${label}: ${result.error ?? ''} ${result.stderr} ${result.stdout}`);
    const report = JSON.parse(result.stdout);
    t.diagnostic(`${label}: ${report.seconds}s; ${report.jobs.map(j => `${j.id}=${j.status}`).join(' ')}`);
    return Object.fromEntries(report.jobs.map(j => [j.id, j]));
  }
  return { cwd, write, read, run, env };
}

test('stale-only refresh uses all declared proof inputs and keeps unknown commands whole-tree', t => {
  const { cwd, write, read, env } = project(t, ['left', 'right', 'guide'].map(id => `  ${id}:
    ${id === 'guide' ? '' : 'proof-command: node verify.mjs'}
    inputs:
      - "${id}.txt"
    steps:
      - run: node guide.mjs`).join('\n'));
  for (const file of ['left', 'right', 'guide']) write(`${file}.txt`);
  write('guide.mjs', "import { readFileSync } from 'node:fs';\nreadFileSync('guide.txt');");
  write('verify.mjs', `import { appendFileSync, readFileSync } from 'node:fs';
appendFileSync('.scratch/runs', 'x');
if (readFileSync('left.txt','utf8') === 'drift') appendFileSync('right.txt', 'changed');
if (readFileSync('left.txt','utf8') === 'docs') appendFileSync('guide.txt', 'changed');`);
  const spec = (action, ...args) => JSON.parse(execFileSync(dmbBin(),
    ['spec', action, '--root', '.', '--slug', 'scope', '--json', ...args], { cwd, env, encoding: 'utf8' }));
  spec('init', '--title', 'Scope', '--spec', 'A|Check both|cmd:node verify.mjs', '--spec', 'B|Other|cmd:node guide.mjs');
  const verified = spec('verify', '--id', 'A').board;
  assert.equal(verified.specs[0].verified_tree_sha, verified.current_tree_sha);
  assert.notEqual(verified.specs[0].current_proof_sha, verified.current_tree_sha);
  spec('verify', '--id', 'B');
  write('guide.txt', 'edit');
  assert.deepEqual(spec('status').stale_ids, ['B']);
  assert.equal(spec('reverify-all', '--stale-only').execution.unique_commands, 1);
  assert.equal(read('.scratch/runs'), 'x');
  assert.equal(spec('reverify-all', '--stale-only').execution.unique_commands, 0);
  write('right.txt', 'edit');
  assert.deepEqual(spec('status').stale_ids, ['A', 'B']);
  write('right.txt');
  write('extra.txt');
  assert.deepEqual(spec('status').stale_ids, ['A', 'B']);
  rmSync(join(cwd, 'extra.txt'));
  write('left.txt', 'docs');
  assert.equal(spec('verify', '--id', 'A').verify.passed, true);
  write('left.txt', 'drift');
  const drift = spawnSync(dmbBin(), ['spec', 'verify', '--root', '.', '--slug', 'scope', '--id', 'A', '--json'],
    { cwd, env, encoding: 'utf8' });
  assert.equal(drift.status, 1, drift.stderr);
  assert.match(JSON.parse(drift.stdout).verify.output_tail, /tree changed/);
});

test('stop leaves one slow proof running, reuses its result and preserves a real exit 124', async t => {
  const { cwd, write, read, env } = project(t, '  check:\n    steps:\n      - run: node -v\n');
  env.DEEPMODEBOT_SPEC_RUBRIC = 'always';
  env.DEEPMODEBOT_CODE_QUALITY = 'off';
  env.OMP_GUARD_DATA_DIR = join(cwd, '.scratch', 'guard');
  const session = 'fixture-session';
  const opts = { cwd, env, encoding: 'utf8', windowsHide: true, timeout: 30000 };
  execFileSync('git', ['init', '-q'], opts);
  write('.gitignore', '.scratch/\n');
  const spec = (action, ...args) => JSON.parse(execFileSync(dmbBin(),
    ['spec', action, '--root', '.', '--slug', 'slow', '--json', ...args], opts));
  function stop(sid = session, omp = false) {
    const args = omp ? ['omp', 'session-stop'] : ['codex', 'stop', join(cwd, '.scratch', 'data')];
    const event = omp ? { ctx: { sessionId: sid, cwd, agent: { kind: 'main' } }, event: {} } : { session_id: sid, cwd };
    const output = execFileSync(dmbBin(), ['hook', ...args], { ...opts, input: JSON.stringify(event) });
    return JSON.parse(output || '{}');
  }
  write('mode', 'pass');
  write('verify.mjs', `
    import { appendFileSync, existsSync, readFileSync } from 'node:fs';
    import { setTimeout as delay } from 'node:timers/promises';
    const mode = readFileSync('mode', 'utf8');
    appendFileSync('.scratch/runs', mode + ';');
    if (mode !== 'pass') {
      const release = '.scratch/release-' + mode;
      const end = Date.now() + 15000;
      while (!existsSync(release) && Date.now() < end) await delay(20);
      if (!existsSync(release)) throw Error('stop did not return control');
    }
    if (mode === 'fail') process.exit(124);`);
  spec('init', '--session', session, '--title', 'Slow', '--spec', 'S1|Long proof|cmd:node verify.mjs');
  spec('verify', '--id', 'S1');
  write('mode', 'hold');
  assert.notEqual(stop('other').decision, 'block');
  assert.equal(read('.scratch/runs'), 'pass;');
  try {
    const first = stop(session, true);
    assert.equal(first.decision, 'block');
    assert.match(first.reason, /still running/);
    assert.match(stop().reason, /still running/);
    assert.deepEqual(spec('status').stale_ids, ['S1']);
    assert.equal(read('.scratch/runs'), 'pass;hold;');
  } finally {
    write('.scratch/release-hold');
  }
  const after = spec('reverify-all', '--stale-only');
  assert.equal(after.execution.unique_commands, 0);
  assert.equal(after.board.verified_fresh, 1);
  assert.notEqual(stop().decision, 'block');
  write('mode', 'fail');
  try {
    const failing = stop();
    assert.equal(failing.decision, 'block');
    assert.match(failing.reason, /still running/);
  } finally {
    write('.scratch/release-fail');
  }
  const deadline = performance.now() + 15000;
  let status = spec('status');
  while (status.stale_ids.includes('S1') && performance.now() < deadline) {
    await delay(50);
    status = spec('status');
  }
  assert.deepEqual(status.open_ids, ['S1']);
  assert.match(status.specs[0].gap_to_100, /\bexit 124\b/);
  let codex = stop();
  while (/still running/.test(codex.reason) && performance.now() < deadline) {
    await delay(50);
    codex = stop();
  }
  const omp = stop(session, true);
  for (const verdict of [codex, omp]) {
    assert.equal(verdict.decision, 'block');
    assert.match(verdict.reason, /\bexit 124\b/);
  }
  assert.equal(read('.scratch/runs'), 'pass;hold;fail;');
});

test('cached CI overlaps independent work and retries only failed, changed or dependent jobs', t => {
  const { write, read, run } = project(t, ['left', 'right', 'child'].map(id => `  ${id}:
${id === 'child' ? '    needs: [left]\n' : ''}    inputs:
      - "${id}.txt"
      - "job.mjs"
    steps:
      - run: node job.mjs ${id}
`).join(''));
  for (const id of ['left', 'right', 'child']) write(`${id}.txt`, id);
  write('job.mjs', `
    import { appendFileSync, existsSync, readFileSync, writeFileSync } from 'node:fs';
    import { setTimeout as delay } from 'node:timers/promises';
    const id = process.argv[2];
    const mode = readFileSync(id + '.txt', 'utf8');
    const file = '.scratch/' + id;
    appendFileSync(file, 'x');
    if (id !== 'child' && existsSync('.scratch/parallel')) {
      const other = id === 'left' ? 'right' : 'left';
      const end = Date.now() + 5000;
      while (!existsSync('.scratch/' + other) && Date.now() < end) await delay(10);
      if (!existsSync('.scratch/' + other)) throw Error('independent jobs did not overlap');
    }
    if (mode === 'fail') throw Error('failure in ' + id);
    if (mode === 'drift') writeFileSync(id + '.txt', 'edited while running');
  `);
  if (availableParallelism() >= 8) write('.scratch/parallel');
  const check = (label, expected, left, right, child) => {
    const jobs = run(label, expected, '--cached');
    assert.deepEqual([jobs.left.status, jobs.right.status, jobs.child.status], [left, right, child]);
    return jobs;
  };
  check('cold', 0, 'passed', 'passed', 'passed');
  check('unchanged', 0, 'cached', 'cached', 'cached');
  write('left.txt', 'fail');
  check('failure', 1, 'failed', 'cached', 'skipped');
  write('left.txt', 'fixed');
  check('retry', 0, 'passed', 'cached', 'passed');
  write('right.txt', 'drift');
  const drift = check('mid-run edit', 1, 'cached', 'failed', 'cached');
  assert.match(drift.right.tail, /inputs changed/);
  check('drift retry', 0, 'cached', 'passed', 'cached');
  assert.deepEqual(['left', 'right', 'child'].map(id => read(`.scratch/${id}`)), ['xxx', 'xxx', 'xx']);
});

test('equivalent test gates share one result, not a failure or a full-run receipt', t => {
  const { cwd, write, read, run, env } = project(t, ['first', 'second'].map(id => `  ${id}:
    inputs:
      - "suite.test.mjs"
    steps:
      - run: node --test suite.test.mjs
`).join('') + `  docs:
    inputs:
      - "guide.txt"
    steps:
      - run: node session.mjs
`);
  write('guide.txt', 'start');
  write('session.mjs', `if (process.env.PI_TOOL_CALL_ID || process.env.SHLVL) throw Error('session identity reached a job');\n`);
  Object.assign(env, { PI_TOOL_CALL_ID: 'call-1', SHLVL: '1' });
  const suite = `import { appendFileSync } from 'node:fs';\nimport { test } from 'node:test';\ntest('case', () => { appendFileSync('.scratch/calls', 'x'); });\n`;
  write('suite.test.mjs', suite);
  const git = (...args) => execFileSync('git', args, { cwd, windowsHide: true });
  git('init', '-q');
  git('add', '.deepmodebot/ci.yml', 'guide.txt', 'suite.test.mjs');
  git('-c', 'user.name=CI', '-c', 'user.email=ci@example.invalid', '-c', 'commit.gpgsign=false', 'commit', '-qm', 'fixture');
  const first = run('twin tests', 0, '--cached');
  assert.match(first.second.tail, /same test as first/);
  assert.equal(read('.scratch/calls'), 'x');
  write('guide.txt', 'new guide');
  const edit = run('docs only', 0, '--cached');
  assert.deepEqual([edit.first.status, edit.second.status, edit.docs.status], ['cached', 'cached', 'passed']);
  assert.equal(read('.scratch/calls'), 'x');
  write('suite.test.mjs', suite + `test('bad', () => { throw Error('bad'); });\n`);
  const failed = run('twin failure', 1, '--cached');
  assert.deepEqual([failed.first.status, failed.second.status], ['failed', 'failed']);
  assert.equal(read('.scratch/calls'), 'xx');
  write('suite.test.mjs', suite + `test('fixed', () => {});\n`);
  run('scoped retry', 0, '--cached', '--jobs', 'second');
  assert.equal(run('other gate', 0, '--cached', '--jobs', 'first').first.status, 'cached');
  assert.equal(read('.scratch/calls'), 'xxx');
  run('full', 0, '--full');
  assert.equal(read('.scratch/calls'), 'xxxxx');
  write('suite.test.mjs', suite + `test('again', () => {});\n`);
  run('full after an edit', 0, '--full');
  assert.equal(read('.scratch/calls'), 'xxxxxxx');
  const seeded = run('cached after full', 0, '--cached');
  assert.deepEqual([seeded.first.status, seeded.second.status, seeded.docs.status], ['cached', 'cached', 'cached']);
  assert.equal(read('.scratch/calls'), 'xxxxxxx');
  Object.assign(env, { PI_TOOL_CALL_ID: 'call-2', SHLVL: '4' });
  const elsewhere = run('another session', 0, '--cached');
  assert.deepEqual([elsewhere.first.status, elsewhere.second.status, elsewhere.docs.status], ['cached', 'cached', 'cached']);
  env.SUITE_MODE = 'strict';
  const changed = run('real setting changed', 0, '--cached');
  assert.deepEqual([changed.first.status, changed.second.status, changed.docs.status], ['passed', 'passed', 'passed']);
  assert.equal(read('.scratch/calls'), 'xxxxxxxx');
});
