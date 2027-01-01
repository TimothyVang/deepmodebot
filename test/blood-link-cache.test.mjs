import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import test from 'node:test';

const root = resolve(import.meta.dirname, '..');
const scratch = join(root, '.scratch');
const sqlite = join(scratch, 'blood-test-sdk-10.0.19041.5', 'c', 'um', 'x64', 'winsqlite3.lib');

for (const [pkg, namespace] of [['native/blood', 'dmb'], ['test/cli', 'parity']]) {
  test(`${pkg}: native verdicts track archive content`, { skip: process.platform !== 'win32' || process.arch !== 'x64' }, t => {
    if (!existsSync(sqlite)) return t.skip('Run blood.cmd setup-test-sdk first');
    const cwd = mkdtempSync(join(scratch, 'test-link-'));
    t.after(() => rmSync(cwd, { recursive: true, force: true }));
    copyFileSync(join(root, pkg, 'package.blood'), join(cwd, 'package.blood'));
    writeFileSync(join(cwd, 'probe.blood'), `namespace ${namespace}\ntest "sum" { assert 2i32 + 2 == 4 }\n`);
    const lib = join(cwd, 'winsqlite3.lib');
    const bytes = readFileSync(sqlite);
    writeFileSync(lib, bytes);
    function run(expected) {
      const result = spawnSync('cmd.exe', ['/d', '/c', '..\\..\\blood.cmd test'], {
        cwd, env: { ...process.env, LIB: '' }, encoding: 'utf8',
      });
      const output = result.stdout + result.stderr;
      assert.ifError(result.error);
      assert.equal(result.status, 0, output);
      assert.doesNotMatch(output, /verdict cache disabled/i);
      assert.match(output, expected);
    }
    const fresh = /picked=1 executed=1 passed=1 failed=0/;
    const cached = /picked=1 executed=0 passed=1 failed=0 .*cached=1\b/;
    run(fresh);
    run(cached);
    // Change only the first ar member's timestamp, keeping a valid linkable archive.
    assert.equal(bytes.toString('ascii', 0, 8), '!<arch>\n');
    bytes[24] = bytes[24] === 49 ? 50 : 49;
    writeFileSync(lib, bytes);
    run(fresh);
    run(cached);
  });
}
