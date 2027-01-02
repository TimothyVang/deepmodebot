import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { test } from 'node:test';
import { dmbBin } from './dmb-bin.mjs';

const scratch = resolve('.scratch');
function fixture(t) {
  mkdirSync(scratch, { recursive: true });
  const dir = mkdtempSync(join(scratch, 'signature-test-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}
function run(exe, args, { cwd, input, env = process.env, code = 0 } = {}) {
  const res = spawnSync(exe, args, { cwd, input, env, encoding: 'utf8', timeout: 20000 });
  assert.ifError(res.error);
  assert.equal(res.status, code, `${exe} ${args.join(' ')}: ${res.stderr}`);
  return code === 0 ? res.stdout : res.stderr;
}
const prompt = (args, opts) => run(dmbBin(), ['prompt', ...args], opts);
const unxml = (text) => text.replace(/&(?:#13|amp|lt|gt|quot|apos);/g, (entity) => ({
  '&#13;': '\r', '&amp;': '&', '&lt;': '<', '&gt;': '>', '&quot;': '"', '&apos;': "'",
})[entity]);

test('all adapters retain original prompt bytes and rot identifies the lost requirement', (t) => {
  const draft = join(fixture(t), 'draft.txt');
  const input = '  Add a SQLite migration for Café <a&b>.\r\n\r\n- Keep the stable cursor.\r\n- Verify the rollback.\r\n  ';
  const translate = (format) => prompt(['translate', '--stdin', '--format', format], { input });
  const sig = JSON.parse(translate('json'));
  assert.equal(sig.input.value, input);
  assert.ok(sig.grounding.some(({ domain, signal }) => domain === 'data' && signal === 'SQLite'));
  assert.ok(sig.outputs.some(({ requirement }) => requirement.includes('Keep the stable cursor')));
  const verify = sig.outputs.find(({ requirement }) => requirement === 'Verify the rollback');
  assert.ok(verify);
  const xml = translate('xml');
  assert.match(xml, /Café &lt;a&amp;b&gt;\.&#13;\n/);
  assert.equal(unxml(xml.match(/<input[^>]*>([\s\S]*?)<\/input>/)[1]), input);
  assert.match(xml, /<output type="Verification">Verify the rollback<\/output>/);
  const [system, user] = JSON.parse(translate('chat'));
  assert.equal(system.role, 'system');
  assert.match(system.content, /Grounding is advisory/);
  assert.deepEqual(user, { role: 'user', content: input });
  assert.deepEqual(JSON.parse(translate('harness')), { prompt: input, signature: sig });
  writeFileSync(draft, '  ADD A SQLITE MIGRATION for Café <a&b>.\nKEEP   THE STABLE CURSOR. ');
  const rot = JSON.parse(prompt(['rot', '--stdin', '--against', draft], { input }));
  assert.equal(rot.method, 'verbatim_normalized');
  assert.ok(rot.retained > 0);
  assert.deepEqual(rot.missing, [verify]);
  assert.match(prompt(['translate', '--stdin', '--prompt', 'other'], { input, code: 2 }), /exactly one/);
  assert.match(prompt(['translate', '--stdin', '--format', 'xml'], { input: 'a\u0001b', code: 2 }), /XML 1\.0/);
  assert.match(prompt(['translate', '--stdin'], { input: 'a'.repeat(131073), code: 2 }), /128 KiB/);
});

for (const split of [false, true]) {
  test(`checkpoint preserves staged and unstaged bytes with a ${split ? 'split' : 'full'} index`, (t) => {
    const dir = fixture(t);
    const git = (...args) => run('git', args, { cwd: dir }).trimEnd();
    const file = join(dir, 'file.txt');
    git('init', '-q');
    git('config', 'core.autocrlf', 'false');
    git('config', 'core.splitIndex', `${split}`);
    writeFileSync(file, 'base');
    git('add', 'file.txt');
    git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-qm', 'base');
    if (split) git('update-index', '--split-index');
    writeFileSync(file, 'staged bytes');
    git('add', 'file.txt');
    writeFileSync(file, 'working bytes');
    writeFileSync(join(dir, 'untracked.txt'), 'untracked bytes');
    mkdirSync(join(dir, '.scratch'));
    writeFileSync(join(dir, '.scratch', 'private.txt'), 'private bytes');
    const branch = git('symbolic-ref', 'HEAD');
    const head = git('rev-parse', 'HEAD');
    const index = join(dir, '.git', 'index');
    const before = readFileSync(index);
    const output = JSON.parse(prompt(['checkpoint', '--root', dir], { env: {
      ...process.env, GIT_DIR: join(dir, 'missing'), GIT_INDEX_FILE: join(dir, 'wrong-index'),
    } }));
    assert.equal(git('rev-parse', output.refname), output.commit);
    assert.equal(output.head, head);
    assert.equal(git('rev-list', '--parents', '-n1', output.commit), `${output.commit} ${head} ${output.index_commit}`);
    assert.equal(git('show', `${output.index_commit}:file.txt`), 'staged bytes');
    assert.equal(git('show', `${output.commit}:file.txt`), 'working bytes');
    assert.equal(git('show', `${output.commit}:untracked.txt`), 'untracked bytes');
    assert.deepEqual(git('ls-tree', '-r', '--name-only', output.commit).split(/\r?\n/), ['file.txt', 'untracked.txt']);
    assert.equal(git('rev-parse', 'HEAD'), head);
    assert.equal(git('symbolic-ref', 'HEAD'), branch);
    assert.deepEqual(readFileSync(index), before);
    assert.deepEqual(readdirSync(join(dir, '.scratch')).sort(), ['.gitignore', 'private.txt']);
  });
}
