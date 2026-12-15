import { expect, test } from 'bun:test';
import { hookContext, hookTimeoutMs, stopDecision } from '../plugins/deepmodebot/skills/deepmodebot/assets/contain/omp-contain.ts';

test('native hooks receive agent and task budget without unrelated session data', () => {
  const task = { agent: {kind: 'sub'}, taskSize: 'S', quota_budget: {max_subagents_per_task: 0} };
  const ctx = hookContext({...task, cwd: '/repo', sessionManager: {getSessionId: () => 's1'}, history: ['old']});
  expect(ctx).toEqual({...task, cwd: '/repo', sessionId: 's1', sessionFile: ''});
});

test('unchanged proof pauses without claiming approval; a changed failure still requests recovery', () => {
  const notices: string[] = [];
  const notify = (message: string) => notices.push(message);
  const first = { decision: 'block', pause: false, reason: 'Missing proof in worktree A' };
  expect(stopDecision(first, notify)).toEqual(first);
  const repeat = stopDecision({ ...first, pause: true }, notify);
  expect(repeat).toEqual({ continue: false });
  expect(notices).toHaveLength(1);
  expect(notices[0]).toContain('verification incomplete');
  expect(notices[0]).toContain('worktree A');
  const changed = { ...first, reason: 'Test regression in worktree A' };
  expect(stopDecision(changed, notify)).toEqual(changed);
  expect(stopDecision(undefined, notify)).toBeUndefined();
  expect(notices).toHaveLength(1);
});

test('a failed native transport is not silently treated as a verified run', () => {
  const notices: string[] = [];
  const response = stopDecision({ block: true, reason: 'native timeout' }, m => notices.push(m));
  expect(response).toEqual({ continue: false });
  expect(notices[0]).toContain('native timeout');
});

test('ship commands get the long hook budget; ordinary tool calls keep the short one', () => {
  const bash = (command: string) => ({ toolName: 'bash', input: { command } });
  expect(hookTimeoutMs('tool-call', bash('cd repo && gh pr merge 176 --squash'))).toBe(60_000);
  expect(hookTimeoutMs('tool-call', bash('git push -q 2>&1 | tail -n 2'))).toBe(60_000);
  expect(hookTimeoutMs('tool-call', { toolName: 'eval', input: { code: "sh('git commit -qm x')" } })).toBe(60_000);
  expect(hookTimeoutMs('tool-call', bash('git \\\npush -q'))).toBe(60_000);
  expect(hookTimeoutMs('tool-call', bash('cargo test --workspace'))).toBe(10_000);
  expect(hookTimeoutMs('tool-call', { toolName: 'read', input: { path: 'a.rs' } })).toBe(10_000);
  expect(hookTimeoutMs('session-stop', {})).toBe(60_000);
});
