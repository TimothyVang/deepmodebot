import { expect, test } from 'bun:test';
import { stopDecision } from '../plugins/deepmodebot/skills/deepmodebot/assets/contain/omp-contain.ts';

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
