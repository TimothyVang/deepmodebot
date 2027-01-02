import test from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { resolve, join } from 'node:path';
import { dmbBin } from './dmb-bin.mjs';

const dmb = dmbBin();
const scratch = resolve('.scratch/tmp');
mkdirSync(scratch, { recursive: true });
function fixture(t, ...extras) {
  const dir = mkdtempSync(join(scratch, 'ship-'));
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 4 }));
  const parent = join(dir, 'p'), remote = join(dir, 'r');
  const env = { ...process.env, HOME: dir, USERPROFILE: dir, TMP: dir, TEMP: dir, TMPDIR: dir,
    GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: join(dir, 'config'), OMP_GUARD_DATA_DIR: join(dir, 'guard') };
  delete env.DEEPMODEBOT_AUTO_SHIP;
  const run = (cwd, cmd, args, ok = true, input) => {
    const result = spawnSync(cmd, args, { cwd, env, input, encoding: 'utf8', timeout: 30000 });
    assert.ifError(result.error);
    if (args.includes('--json')) assert.ok(result.stdout, result.stderr);
    assert.equal(result.status === 0, ok, `${args.join(' ')}: ${result.stderr} ${result.stdout.slice(0, 950)}`);
    return result.stdout.trim();
  };
  const git = (cwd, ...args) => run(cwd, 'git', args);
  git(dir, 'init', '-b', 'main', parent);
  git(dir, 'init', '--bare', '-b', 'main', remote);
  git(parent, 'config', 'user.name', 'Fixture');
  git(parent, 'config', 'user.email', 'fixture@example.org');
  git(parent, 'remote', 'add', 'origin', remote);
  writeFileSync(join(parent, '.gitignore'), '.scratch/\n.worktrees/\n');
  writeFileSync(join(parent, 'item.txt'), 'old\n');
  git(parent, 'add', '.');
  git(parent, 'commit', '-m', 'base');
  git(parent, 'push', 'origin', 'main');
  const base = git(parent, 'rev-parse', 'HEAD');
  writeFileSync(join(parent, 'other'), 'private draft');
  git(parent, 'add', 'other');
  const session = ['--session', 'ship-test'];
  const start = JSON.parse(run(parent, dmb, ['start', '--root', parent, ...session, '--slug', 'ship', '--spec',
    'S1|Item ready|cmd:git grep -q ready -- item.txt', '--owned-file', 'item.txt', '--json', ...extras]));
  const root = start.root;
  const branch = git(root, 'branch', '--show-current');
  const edit = (content = 'ready\n', path = 'item.txt') => writeFileSync(join(root, path), content);
  const prove = (ok, ...args) => JSON.parse(run(root, dmb, ['prove', '--root', root, ...session, '--json', ...args], ok));
  const stop = () => run(root, dmb, ['hook', 'omp', 'session-stop'], true, JSON.stringify({event: {}, ctx: {cwd: root, sessionId: 'ship-test', agent: {kind: 'main'}}}));
  const refs = () => git(parent, 'ls-remote', '--refs', 'origin', 'refs/heads/deepmode/*');
  return {root, branch, parent, remote, base, git, edit, prove, stop, refs};
}

test('default proof publishes only isolated owned edits and confirms the feature SHA', t => {
  const f = fixture(t, '--spec', 'S2|Content present|cmd:git grep -q ready -- item.txt');
  assert.notEqual(f.root, f.parent);
  assert.match(f.branch, /^deepmode\/ship-/);
  assert.equal(f.prove(false).ok, false);
  f.edit();
  assert.match(f.prove(true, '--id', 'S1').delivery, /pending/);
  assert.equal(f.refs(), '');
  const result = f.prove(true);
  const head = f.git(f.root, 'rev-parse', 'HEAD');
  assert.ok(result.delivery.endsWith(head));
  assert.equal(f.refs(), `${head}\trefs/heads/${f.branch}`);
  assert.equal(f.git(f.remote, 'show', `${head}:item.txt`), 'ready');
  assert.equal(f.git(f.remote, 'diff', '--name-only', f.base, head), 'item.txt');
  assert.equal(f.git(f.parent, 'diff', '--cached', '--name-only'), 'other');
  assert.equal(f.git(f.remote, 'rev-parse', 'main'), f.base);
  assert.equal(f.prove(true).delivery, result.delivery);
  assert.doesNotMatch(f.stop(), /Auto-Ship has not verified/);
  f.git(f.remote, 'update-ref', `refs/heads/${f.branch}`, f.base);
  assert.match(f.stop(), /Auto-Ship has not verified/);
  assert.match(f.prove(false).delivery_error, /elsewhere/);
  assert.equal(f.git(f.remote, 'rev-parse', f.branch), f.base);
});

test('refuses credentials, unrelated staged files and changed destinations', t => {
  const f = fixture(t);
  const sensitive = 'not-a-real-key-for-this-test';
  f.edit(`ready\napi_key="${sensitive}"\n`);
  const result = f.prove(false);
  assert.match(result.delivery_error, /secret scan/);
  assert.ok(!JSON.stringify(result).includes(sensitive));
  f.edit();
  f.edit('unrelated', 'other');
  f.git(f.root, 'add', 'other');
  assert.match(f.prove(false).delivery_error, /unrelated/);
  f.git(f.root, 'remote', 'set-url', '--push', 'origin', f.parent);
  assert.match(f.prove(false).delivery_error, /origin/);
  assert.equal(f.git(f.root, 'rev-parse', 'HEAD'), f.base);
  assert.equal(f.refs(), '');
});

test('a rejected push blocks stop; retry delivers the original verified commit', t => {
  const f = fixture(t);
  const hook = join(f.remote, 'hooks', 'pre-receive');
  writeFileSync(hook, '#!/bin/sh\nexit 1\n', {mode: 0o755});
  f.edit();
  const result = f.prove(false);
  assert.equal(result.ok, false);
  assert.equal(result.spec_exit, 0);
  assert.match(result.delivery_error, /push rejected/);
  const head = f.git(f.root, 'rev-parse', 'HEAD');
  assert.notEqual(head, f.base);
  assert.equal(f.refs(), '');
  assert.match(f.stop(), /Auto-Ship has not verified/);
  rmSync(hook);
  assert.ok(f.prove(true).delivery.endsWith(head));
  assert.equal(f.refs(), `${head}\trefs/heads/${f.branch}`);
});

test('explicit local hold keeps changes uncommitted', t => {
  const f = fixture(t, '--local-only');
  assert.equal(f.root, f.parent);
  f.edit();
  assert.equal(f.prove(true).delivery, null);
  assert.equal(f.git(f.root, 'rev-parse', 'HEAD'), f.base);
  assert.equal(f.refs(), '');
});
