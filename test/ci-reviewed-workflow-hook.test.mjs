import assert from 'node:assert/strict';
import { existsSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { receiptPath, reviewedWorkflow } from './ci-reviewed-workflow-fixture.mjs';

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
