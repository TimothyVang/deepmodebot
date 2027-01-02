import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { key, receiptPath, reviewedWorkflow, workflowPath } from './ci-reviewed-workflow-fixture.mjs';

test('full workflow approval applies only to the reviewed clean head and its receipt', t => {
  const { root, dmb, run, git, write, ci, requireExit, jobs, reviewed, pin, fields, approved } = reviewedWorkflow(t);
  for (const [index, value] of [[0, fields[1]], [1, fields[0]], [2, fields[3]]]) {
    const stale = fields.with(index, value).join(':');
    assert.match(requireExit(ci({ [key]: stale }, '--full'), 1), /does not match the current base, HEAD, patch and file bytes/);
  }
  assert.match(requireExit(ci(approved, '--cached'), 1), /requires --full/);
  assert.match(requireExit(ci(approved, '--full', '--build-worktree', '.'), 1), /cannot be used with --build-worktree/);

  write(workflowPath, reviewed.replaceAll('\n', '\r\n'));
  git('add', '--', workflowPath);
  assert.equal(git('status', '--porcelain').length, 0);
  assert.match(requireExit(ci(approved, '--full'), 1), /does not match the current base, HEAD, patch and file bytes/);
  write(workflowPath, reviewed + '\n');
  git('add', '--', workflowPath);
  const staged = run(dmb, ['gate', 'slop', '--staged', '--no-linters', '--json'], approved);
  assert.match(requireExit(staged, 1), /config-tamper/);
  assert.match(requireExit(ci(approved, '--full'), 1), /requires a clean exact HEAD/);
  write(workflowPath, reviewed);
  git('add', '--', workflowPath);

  assert.deepEqual(jobs(ci(approved, '--full')), { guard: 'passed', required: 'passed' });
  assert.equal(existsSync(join(root, receiptPath)), true);
  assert.equal(existsSync(join(root, '.scratch/dmb-ci-cache.kv')), false);
  const reused = ci(approved, '--full');
  requireExit(reused, 0);
  assert.equal(JSON.parse(reused.stdout).reused, true);
  assert.equal(readFileSync(join(root, '.scratch/launches'), 'utf8'), 'required;');
  for (const flag of ['--full', '--cached']) {
    const unapproved = ci({}, flag);
    const json = JSON.parse(unapproved.stdout);
    requireExit(unapproved, 1);
    assert.equal(json.jobs.find(job => job.id === 'guard').status, 'failed');
    assert.equal(json.jobs.find(job => job.id === 'required').status, 'skipped');
    assert.match(readFileSync(join(root, '.scratch/logs/ci-guard.log'), 'utf8'), /config-tamper/);
  }
  assert.equal(existsSync(join(root, receiptPath)), false);
  write('.scratch/fail', 'fail\n');
  const failed = ci(approved, '--full');
  assert.match(requireExit(failed, 1), /mandatory control failed/);
  assert.equal(JSON.parse(failed.stdout).jobs.find(job => job.id === 'required').status, 'failed');
  assert.equal(existsSync(join(root, receiptPath)), false);

  git('rm', '-q', '--', 'tsconfig.json');
  git('commit', '-qm', 'delete unrelated protected config');
  assert.match(requireExit(ci({ [key]: pin().join(':') }, '--full'), 1), /does not cover protected config tsconfig.json/);
  const nonGuard = reviewed.replace('dmb gate slop --root . --no-linters --json', 'node --version');
  write(workflowPath, nonGuard);
  git('add', '--', workflowPath);
  git('commit', '-qm', 'remove the mandatory guard');
  assert.match(requireExit(ci({ [key]: pin(nonGuard).join(':') }, '--full'), 1), /requires a mandatory direct anti-slop step/);
});
