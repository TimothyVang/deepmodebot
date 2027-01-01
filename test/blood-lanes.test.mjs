import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { delimiter, join, resolve } from 'node:path';
import test from 'node:test';

const root = resolve(import.meta.dirname, '..');
const scratch = join(root, '.scratch');

test('blood.cmd runs both test lanes and reports a failure in either', { skip: process.platform !== 'win32' }, t => {
  const env = { ...process.env, PATH: [process.env.PATH, join(scratch, 'bin'), join(scratch, 'llvm20', 'bin')].join(delimiter) };
  delete env.BLOOD_JOBS;
  if (spawnSync('blood.exe', ['--version'], { env }).error) return t.skip('Install Blood first');
  mkdirSync(scratch, { recursive: true });
  const base = mkdtempSync(join(scratch, 'test-lanes-'));
  t.after(() => rmSync(base, { recursive: true, force: true }));
  const cwd = join(base, 'native', 'blood');
  mkdirSync(cwd, { recursive: true });
  copyFileSync(join(root, 'blood.cmd'), join(base, 'blood.cmd'));
  writeFileSync(join(cwd, 'package.blood'), 'Package { name: "lanes", version: "0.0.1" }\n');
  writeFileSync(join(base, 'workspace.blood'), 'Workspace { members: ["native/blood"] }\n');
  function run(ordinary, queue, args = '', extra = {}, dir = cwd) {
    writeFileSync(join(cwd, 'probe.blood'), `namespace lanes
test "ordinary" { assert 2i32 + 2 == ${ordinary} }
@tag("merge-queue")
test "queue" { assert 2i32 + 2 == ${queue} }
`);
    const launcher = dir === base ? '.\\blood.cmd' : '..\\..\\blood.cmd';
    const result = spawnSync('cmd.exe', ['/d', '/c', `${launcher} test${args}`], { cwd: dir, env: { ...env, ...extra }, encoding: 'utf8' });
    assert.ifError(result.error);
    const output = result.stdout + result.stderr;
    return { status: result.status, output, picked: [...output.matchAll(/picked=(\d+)/g)].map(match => match[1]) };
  }
  const good = run(4, 4);
  assert.equal(good.status, 0, good.output);
  assert.deepEqual(good.picked, ['1', '1'], good.output);
  for (const [ordinary, queue] of [[5, 4], [4, 5]]) {
    const bad = run(ordinary, queue);
    assert.notEqual(bad.status, 0, bad.output);
    assert.deepEqual(bad.picked, ['1', '1'], bad.output);
  }
  const top = run(4, 4, '', {}, base);
  assert.equal(top.status, 0, top.output);
  assert.deepEqual(top.picked, ['1', '1'], top.output);
  assert.deepEqual(run(4, 4, ' -k queue').picked, ['1']);
  assert.deepEqual(run(4, 4, '', { BLOOD_JOBS: '2' }).picked, ['2']);
});
