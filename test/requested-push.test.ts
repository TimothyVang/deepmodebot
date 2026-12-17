import { expect, test } from 'bun:test';
import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import contain from '../plugins/deepmodebot/skills/deepmodebot/assets/contain/omp-contain.ts';
import guard from '../plugins/deepmodebot/skills/deepmodebot/assets/git-guardrails/git-guard.ts';

test('only a current request can publish verified HEAD to the requested local origin branch', async () => {
  const exe = process.platform === 'win32' ? 'dmb.exe' : 'dmb';
  const candidate = resolve(process.env.CARGO_TARGET_DIR || 'native/target', 'debug', exe);
  const base = resolve('.scratch/tmp');
  mkdirSync(base, {recursive: true});
  const dir = mkdtempSync(join(base, 'push-'));
  const repo = join(dir, 'repo');
  const remote = join(dir, 'origin.git');
  const ship = join(repo, '.scratch/ship');
  const overrides = {HOME: dir, USERPROFILE: dir, OMP_GUARD_DATA_DIR: join(dir, 'state'), GIT_CONFIG_NOSYSTEM: '1'};
  const old = Object.entries(overrides).map(([k]) => [k, process.env[k]] as const);
  try {
    Object.assign(process.env, overrides);
    const bin = join(dir, '.deepmodebot/bin');
    mkdirSync(bin, {recursive: true});
    copyFileSync(candidate, join(bin, exe));
    mkdirSync(repo);
    const git = (...args: string[]) => execFileSync('git', ['-C', repo, ...args], {encoding: 'utf8'}).trim();
    git('init', '-q', '--bare', '-b', 'master', remote);
    git('init', '-q', '-b', 'master');
    git('remote', 'add', 'origin', remote);
    writeFileSync(join(repo, 'item.txt'), 'ready\n');
    git('add', 'item.txt');
    git('-c', 'user.name=Tester', '-c', 'user.email=test@example.com', 'commit', '-qm', 'ready');
    const head = git('rev-parse', 'HEAD');
    git('worktree', 'add', '-q', '--detach', ship, head);
    writeFileSync(join(repo, 'item.txt'), 'unrelated work\n');
    const ctx = {cwd: repo, sessionManager: {getSessionId: () => 'local-publish'}};
    const hooks = new Map<string, Function[]>();
    const api = {on(event: string, fn: Function) { hooks.set(event, [...(hooks.get(event) ?? []), fn]); }};
    contain(api);
    guard(api);
    const fire = async (name: string, event: object) => {
      const results = [];
      for (const handler of hooks.get(name)!) results.push(await handler(event, ctx));
      return results;
    };
    const blocked = async (command: string) => (await fire('tool_call', {toolName: 'bash', input: {command}}))
      .filter(r => r?.block).map(r => r.reason);
    const args = ['-C', '.scratch/ship', 'push', 'origin', `${head}:refs/heads/master`];
    const cmd = `git ${args.join(' ')}`;
    await fire('before_agent_start', {prompt: 'push everything'});
    expect((await blocked(cmd)).join(' ')).toContain('Spec-to-100');
    const run = (...argv: string[]) => execFileSync(candidate, [...argv, '--root', ship, '--slug', 'item'], {cwd: repo});
    execFileSync(candidate, ['spec', 'init', '--root', repo, '--slug', 'parent', '--session', 'local-publish',
      '--title', 'Separate unfinished work', '--spec', 'S1|Parent ready|cmd:git grep -q parent-ready -- item.txt'], {cwd: repo});
    run('start', '--session', 'local-publish', '--title', 'Publish item', '--spec', 'S1|Item ready|cmd:git grep -q ready -- item.txt');
    const stop = async () => (await fire('session_stop', {}))[0];
    expect(await stop()).toMatchObject({decision: 'block', pause: false});
    expect((await blocked(cmd)).join(' ')).toContain('Spec-to-100');
    await fire('before_agent_start', {prompt: '', reason: 'revive'});
    run('prove', '--id', 'S1');
    for (const bad of [cmd.replace('master', 'main'), cmd.replace('push', 'push --force'), `${cmd} && git status`,
      cmd.replace('origin', '--all origin'), cmd.replace(head, `+${head}`), cmd.replace(head, '')]) {
      expect((await blocked(bad)).length).toBeGreaterThan(0);
    }
    expect(await blocked(cmd)).toEqual([]);
    git(...args);
    expect(git('ls-remote', 'origin', 'refs/heads/master').split(/\s/)[0]).toBe(head);
    expect(readFileSync(join(repo, 'item.txt'), 'utf8')).toBe('unrelated work\n');
    console.log(`local origin/master = verified HEAD ${head}; dirty parent preserved`);
    expect(await stop()).toEqual({continue: false});
    expect((await blocked(cmd)).join(' ')).toContain('git guard');
    await fire('before_agent_start', {prompt: 'push everything'});
    expect(await blocked(cmd)).toEqual([]);
    const installed = join(bin, exe);
    writeFileSync(installed, 'not an executable');
    try {
      expect(await stop()).toEqual({continue: false});
    } finally {
      copyFileSync(candidate, installed);
    }
    expect((await blocked(cmd)).join(' ')).toContain('git guard');
    await fire('before_agent_start', {prompt: 'push everything'});
    expect(await blocked(cmd)).toEqual([]);
    await fire('before_agent_start', {prompt: 'do not push'});
    const order: string[] = [];
    const nativeVerdict = hooks.get('tool_call')![1]({toolName: 'bash', input: {command: cmd}}, ctx).then((verdict: object) => {
      order.push('verdict');
      return verdict;
    });
    queueMicrotask(() => order.push('input'));
    expect(await nativeVerdict).toMatchObject({block: true});
    expect(order).toEqual(['input', 'verdict']);
  } finally {
    for (const [k, v] of old) if (v === undefined) delete process.env[k]; else process.env[k] = v;
    rmSync(dir, {recursive: true, force: true});
  }
}, 60000);
