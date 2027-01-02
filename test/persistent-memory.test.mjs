import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { test } from 'node:test';
import { dmbBin } from './dmb-bin.mjs';

function fixture(t) {
  const scratch = resolve('.scratch');
  mkdirSync(scratch, { recursive: true });
  const dir = mkdtempSync(join(scratch, 'persistent-test-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const repo = spawnSync('git', ['init', '-q', dir], { encoding: 'utf8', timeout: 12000 });
  assert.ifError(repo.error);
  assert.equal(repo.status, 0, repo.stderr);
  const call = (action, flags = {}, code = 0) => {
    const args = Object.entries(flags).flatMap(([key, value]) => [`--${key}`, String(value)]);
    const result = spawnSync(dmbBin(), ['persistent', action, '--root', dir, ...args], { encoding: 'utf8', timeout: 12000 });
    assert.ifError(result.error);
    assert.equal(result.status, code, `${action} ${args.join(' ')}: ${result.stderr}`);
    return code === 0 ? JSON.parse(result.stdout) : result.stderr;
  };
  return { dir, call };
}

test('persistent library is opt-in and search exposes only current permitted publications', (t) => {
  const { call, dir } = fixture(t);
  const owner = { actor: 'owner' };
  const space = { space: 'notes' };
  const target = { ...space, key: 'git-diagnostics' };
  const alice = { actor: 'alice' };
  const bob = { actor: 'bob' };
  const file = join(dir, 'note.txt');
  assert.deepEqual(call('status'), { enabled: false });
  assert.match(call('space', { ...owner, ...space, mode: 'approval' }, 1), /disabled/);
  assert.equal(existsSync(join(dir, '.scratch')), false);
  call('init', owner);
  assert.deepEqual(call('status'), { enabled: true });
  assert.match(call('init', alice, 1), /owner/);
  call('space', { ...owner, ...space, mode: 'approval' });
  call('grant', { ...owner, ...space, member: 'alice', access: 'contribute' });
  call('grant', { ...owner, ...space, member: 'bob', access: 'read' });
  assert.match(call('search', { actor: 'other', ...space, query: 'rebase' }, 1), /denied/);
  writeFileSync(file, 'Inspect rebase diagnostics.\n');
  assert.match(call('put', { ...bob, ...target, file }, 1), /denied/);
  const first = call('put', { ...alice, ...target, file });
  assert.equal(first.published, false);
  assert.deepEqual(call('search', { ...bob, ...space, query: 'rebase' }), []);
  assert.match(call('history', { ...alice, ...target }, 1), /owner/);
  assert.match(call('approve', { ...alice, ...target, revision: first.id }, 1), /owner/);
  assert.match(call('approve', { ...owner, ...target, key: 'wrong', revision: first.id }, 1), /unknown revision/);
  assert.equal(call('approve', { ...owner, ...target, revision: first.id }).id, first.id);
  assert.deepEqual(call('search', { ...bob, ...space, query: 'rebase' }), [{
    id: first.id, key: target.key, author: 'alice', content: 'Inspect rebase diagnostics.\n', current: true,
  }]);
  writeFileSync(file, 'Investigate worktree performance.');
  const second = call('put', { ...alice, ...target, file });
  assert.equal(call('search', { ...bob, ...space, query: 'git-dia' })[0].id, first.id);
  call('approve', { ...owner, ...target, revision: second.id });
  assert.match(call('approve', { ...owner, ...target, revision: first.id }, 1), /older revision/);
  assert.deepEqual(call('search', { ...bob, ...space, query: 'rebase' }), []);
  assert.equal(call('search', { ...bob, ...space, query: 'worktree' })[0].id, second.id);
  assert.deepEqual(call('history', { ...owner, ...target }).map(({ id, current }) => [id, current]), [[first.id, false], [second.id, true]]);
  assert.deepEqual(call('history', { ...owner, ...target, after: first.id }).map(({ id }) => id), [second.id]);
  call('grant', { ...owner, ...space, member: 'bob', access: 'none' });
  assert.match(call('search', { ...bob, ...space, query: 'worktree' }, 1), /denied/);
  for (const mode of ['curated', 'automatic']) {
    call('space', { ...owner, space: mode, mode });
    call('grant', { ...owner, space: mode, member: 'alice', access: 'contribute' });
    const args = { ...target, space: mode, file };
    if (mode === 'curated') assert.match(call('put', { ...alice, ...args }, 1), /owner/);
    assert.equal(call('put', { ...(mode === 'curated' ? owner : alice), ...args }).published, true);
  }
});

test('context cuts are monotonic, retain the open turn, and separate replay estimates from observed usage', (t) => {
  const { call, dir } = fixture(t);
  const file = join(dir, 'source.jsonl');
  const opts = { actor: 'owner', session: 's1', file };
  const write = (rows) => writeFileSync(file, `${rows.map((row) => JSON.stringify(row)).join('\n')}\n`);
  const rows = [
    { role: 'system', content: 'Exact system instructions' },
    { role: 'user', content: 'Keep the original requirement' },
    { role: 'assistant', content: 'closed turn report '.repeat(500) },
    { role: 'toolResult', content: 'closed tool result '.repeat(500) },
    { role: 'user', content: 'Second user request' },
    { role: 'assistant', content: 'Open turn report '.repeat(300), usage: { input: 13, cache_read: 19, cache_write: 3 } },
  ];
  call('init', { actor: 'owner' });
  write(rows);
  assert.match(call('cut', { ...opts, through: 5, reason: 'manual' }, 1), /current user turn/);
  const started = Date.now();
  const cut = call('cut', { ...opts, through: 4, reason: 'manual' });
  assert.equal(cut.at_sequence, rows.length);
  assert.ok(cut.at_ms >= started && cut.at_ms <= Date.now());
  assert.match(call('cut', { ...opts, through: 3, reason: 'batch' }, 1), /advance/);
  const first = call('project', opts);
  assert.deepEqual(first.messages.map(({ content }) => content).slice(0, 2), rows.slice(0, 2).map(({ content }) => content));
  assert.match(first.messages[2].content, /s1 at line 3/);
  assert.match(first.messages[3].content, /s1 at line 4/);
  assert.equal(first.messages[5].content, rows[5].content);
  rows.push({ role: 'user', content: 'Third request' });
  write(rows);
  call('cut', { ...opts, through: 6, reason: 'batch' });
  rows.push({ role: 'assistant', content: 'Final answer', usage: { input: 5, cache_read: 23, cache_write: 7 } });
  write(rows);
  const original = readFileSync(file);
  const final = call('project', opts);
  assert.deepEqual(final.messages.slice(0, 4), first.messages.slice(0, 4));
  assert.match(final.messages[5].content, /s1 at line 6/);
  assert.equal(final.messages[7].content, 'Final answer');
  const replay = call('replay', opts);
  assert.equal(replay.recorded_cuts, 2);
  assert.equal(replay.requests, 3);
  assert.equal(replay.observed_requests, 2);
  assert.deepEqual(replay.observed, { reads: 42, writes: 10, uncached_input: 18, peak_context: 35 });
  assert.ok(replay.projected.peak_context < replay.baseline.peak_context);
  assert.deepEqual(readFileSync(file), original);
  write([{ ...rows[0], content: 'different prefix' }, ...rows.slice(1)]);
  assert.match(call('replay', opts, 1), /prefix changed/);
  assert.match(call('project', opts, 1), /prefix changed/);
});

test('persistent storage refuses redirected scratch, database and sidecar paths', (t) => {
  const { call, dir } = fixture(t);
  const scratch = join(dir, '.scratch');
  const elsewhere = join(dir, 'elsewhere');
  mkdirSync(elsewhere);
  symlinkSync(elsewhere, scratch, process.platform === 'win32' ? 'junction' : 'dir');
  assert.match(call('init', { actor: 'owner' }, 1), /symlinked/);
  assert.equal(existsSync(join(elsewhere, 'persistent.db')), false);
  rmSync(scratch);
  mkdirSync(scratch);
  const db = join(scratch, 'persistent.db');
  const outside = join(elsewhere, 'sentinel');
  writeFileSync(outside, 'untouched');
  for (const suffix of ['', '-journal', '-wal', '-shm']) {
    const link = db + suffix;
    try {
      symlinkSync(outside, link, 'file');
    } catch (error) {
      if (process.platform === 'win32' && error.code === 'EPERM') {
        t.diagnostic('File symlinks require Windows Developer Mode or elevated privileges');
        break;
      }
      throw error;
    }
    assert.match(call('init', { actor: 'owner' }, 1), /symlinked/);
    assert.equal(readFileSync(outside, 'utf8'), 'untouched');
    rmSync(link);
  }
  call('init', { actor: 'owner' });
});
