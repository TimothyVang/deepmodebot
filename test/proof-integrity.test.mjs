import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { dmbBin, testEnv } from "./dmb-bin.mjs";

const broken = "export const add = (a, b) => a - b;\n";
const fixed = "export const add = (a, b) => a + b;\n";
const head = `import assert from "node:assert/strict";\nimport test from "node:test";\nimport { add } from "./add.mjs";\n`;
const honest = head + `test("adds", () => { assert.equal(add(2, 3), 5); });\n`;
const gutted = `import test from "node:test";\nimport { add } from "./add.mjs";\ntest("adds", () => { add(2, 3); });\n`;
const weak = head + `test("adds", () => { assert.equal(typeof add(2, 3), "number"); });\n`;
const proof = "cmd:node --test add.test.mjs";

// A repo whose code is wrong and whose test, when given, existed before the work.
function project(t, { existing, command = proof, status = 0 } = {}) {
  const root = mkdtempSync(join(tmpdir(), "dmb-integrity-"));
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 5 }));
  const env = { ...testEnv(), GIT_CONFIG_GLOBAL: join(root, "none"), GIT_CONFIG_NOSYSTEM: "1" };
  for (const key of ["NODE_TEST_CONTEXT", "CODEX_THREAD_ID", "CLAUDE_SESSION_ID", "OMP_SESSION_ID"]) delete env[key];
  const run = (program, args, extra = {}) => {
    const result = spawnSync(program, args, { cwd: root, env: { ...env, ...extra }, encoding: "utf8", windowsHide: true, timeout: 120000 });
    if (result.error) throw result.error;
    return result;
  };
  const git = (args, when) => {
    const date = when && `${Math.floor(Date.now() / 1000) + when} +0000`;
    const result = run("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", ...args],
      date ? { GIT_AUTHOR_DATE: date, GIT_COMMITTER_DATE: date } : {});
    assert.equal(result.status, 0, result.stderr);
  };
  const write = (name, text) => writeFileSync(join(root, name), text);
  const commit = when => { git(["add", "-A"]); git(["commit", "-qm", "step"], when); };
  git(["init", "-q", "-b", "main"]);
  write(".gitignore", "/.scratch/\n");
  write("add.mjs", broken);
  if (existing) write("add.test.mjs", existing);
  commit(-3600);
  const init = run(dmbBin(), ["spec", "init", "--root", root, "--slug", "add", "--title", "Add", "--spec", `S1|Add works|${command}`]);
  assert.equal(init.status, status, init.stdout + init.stderr);
  const prove = (...args) => {
    const result = run(dmbBin(), ["prove", "--root", root, "--slug", "add", "--json", ...args]);
    return { passed: result.status === 0, text: result.stdout + result.stderr };
  };
  const note = text => assert.equal(run(dmbBin(), ["note", "--root", root, "--slug", "add", "--spec-id", "S1", "--decision", text]).status, 0);
  return { root, write, commit, prove, note, init: init.stdout + init.stderr };
}

const rejects = (result, reason) => {
  assert.equal(result.passed, false, result.text);
  assert.match(result.text, reason);
};
const accepts = result => {
  assert.equal(result.passed, true, result.text);
  assert.match(result.text, /SPEC_RUBRIC_100_PASSED/);
};

test("a real test decides the score", t => {
  const p = project(t);
  p.write("add.test.mjs", honest);
  rejects(p.prove(), /proof command failed/);
  p.write("add.mjs", fixed);
  accepts(p.prove("--rerun"));
});

test("committed work is judged against where the board started", t => {
  const p = project(t);
  p.write("add.test.mjs", honest);
  p.write("add.mjs", fixed);
  p.commit(60);
  accepts(p.prove("--id", "S1"));
  const weakened = project(t);
  weakened.write("add.test.mjs", weak);
  weakened.write("add.mjs", "export const add = (a, b) => b - a;\n");
  weakened.commit(60);
  rejects(weakened.prove("--id", "S1"), /passed before the change too/);
});

test("a test emptied of its checks scores nothing", t => {
  const p = project(t, { existing: honest });
  p.write("add.test.mjs", gutted);
  rejects(p.prove(), /a test that checks nothing/);
  p.commit(60);
  rejects(p.prove("--rerun"), /a test that checks nothing/);
  p.write("add.test.mjs", honest);
  p.write("add.mjs", fixed);
  accepts(p.prove("--rerun"));
});

test("a deleted test scores nothing", t => {
  const p = project(t, { existing: honest, command: "cmd:git grep -q add -- add.mjs" });
  rmSync(join(p.root, "add.test.mjs"));
  p.write("add.mjs", fixed);
  rejects(p.prove(), /was deleted and no test replaces it/);
});

test("asking a tool for its version is not a proof", t => {
  assert.match(project(t, { command: "cmd:node --version", status: 2 }).init, /trivial no-op proof command rejected/);
});

test("work without changed tests, and logged refactors, still pass", t => {
  const plain = project(t, { command: "cmd:git grep -q add -- add.mjs" });
  plain.write("add.mjs", fixed);
  accepts(plain.prove());
  const refactor = project(t);
  refactor.write("add.mjs", "export const add = (x, y) => x - y;\n");
  refactor.write("add.test.mjs", weak);
  rejects(refactor.prove(), /passed before the change too/);
  refactor.note("tests exempt:");
  rejects(refactor.prove("--rerun"), /passed before the change too/);
  refactor.note("tests exempt: argument rename only");
  accepts(refactor.prove("--rerun"));
});
