import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { test } from "node:test";
import { dmbBin } from "./dmb-bin.mjs";

const dmb = dmbBin();

const OMP = `
import { execFileSync } from "node:child_process";
import { appendFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
const after = (flag) => process.argv[process.argv.indexOf(flag) + 1];
const id = readFileSync(0, "utf8").match(/^Job ([^:]+):/m)[1];
const model = after("--model");
appendFileSync(process.env.SEEN, JSON.stringify({ id, model, lean: process.argv.includes("--no-skills"), settings: readFileSync(after("--config"), "utf8"), prompt: after("--system-prompt") }) + "\\n");
if (model === "test/limit") {
  await new Promise((done) => setTimeout(done, 6000));
  writeFileSync("half", "unfinished");
  console.log("Error: usage_limit_reached");
  process.exit(1);
}
if (model === "test/empty") { console.log("usage limit reached"); process.exit(1); }
const inner = join(after("--session-dir"), "inner");
mkdirSync(inner);
const step = (cacheRead) => JSON.stringify({ type: "message", message: { role: "assistant", usage: { input: 1000, output: 1000, cacheRead, cacheWrite: 0 } } }) + "\\n";
writeFileSync(join(inner, "a.jsonl"), "{}\\n" + step(8000) + step(id === "greedy" && model === "test/cheap" ? 900000 : 18000));
if (id === "greedy" && model === "test/cheap") await new Promise((done) => setTimeout(done, 60000));
writeFileSync(id, "work");
execFileSync("git", ["add", "-A"]);
execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", id]);
`;

test("a cheap model starts, a dearer one takes over, and a try cannot use more tokens than allowed", async () => {
  const root = mkdtempSync(join(tmpdir(), "dmb models-"));
  try {
    const git = (...args) => execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", ...args], { cwd: root, stdio: "pipe" });
    const board = (...args) => execFileSync(dmb, ["board", ...args], { cwd: root, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
    const bin = join(root, ".scratch", "bin"), seen = join(root, ".scratch", "seen");
    mkdirSync(bin, { recursive: true });
    writeFileSync(join(bin, "omp.mjs"), OMP);
    writeFileSync(join(bin, "omp.cmd"), `@node "%~dp0omp.mjs" %*\r\n`);
    writeFileSync(join(bin, "omp"), `#!/bin/sh\nexec node "$(dirname "$0")/omp.mjs" "$@"\n`);
    chmodSync(join(bin, "omp"), 0o755);
    git("init", "-q", "-b", "main");
    writeFileSync(join(root, ".gitignore"), ".scratch/\n.worktrees/\n");
    git("add", "-A");
    git("commit", "-qm", "start");
    for (const id of ["greedy", "plain"]) board("add", id, "--title", id, "--files", id);

    const env = { ...process.env, SEEN: seen };
    const path = Object.keys(env).find((name) => name.toUpperCase() === "PATH");
    env[path] = bin + delimiter + env[path];
    const work = spawn(dmb, ["work", "--workers", "1", "--tokens", "500", "--model", "test/empty", "--model", "test/cheap", "--model", "test/dear"], { cwd: root, env });
    let out = "";
    for (const stream of [work.stdout, work.stderr]) stream.on("data", (chunk) => { out += chunk; });
    const landing = setInterval(() => {
      for (const job of JSON.parse(board("show", "--json")).jobs) if (job.state === "built") board("landed", job.id);
    }, 500);
    const code = await new Promise((done) => work.on("close", done)).finally(() => clearInterval(landing));

    assert.equal(code, 0, out);
    const starts = readFileSync(seen, "utf8").trim().split("\n").map((line) => JSON.parse(line));
    const models = (id) => starts.filter((start) => start.id === id).map((start) => start.model);
    assert.deepEqual(models("plain"), ["test/cheap"], "a model at its limit rests\n" + out);
    assert.deepEqual(models("greedy"), ["test/empty", "test/cheap", "test/dear"], "the failed try is not repeated with the same model\n" + out);
    assert.ok(starts.every((start) => start.lean && /thresholdTokens: \d+/.test(start.settings) && start.prompt.startsWith("You are") && start.prompt.endsWith("short.")), JSON.stringify(starts[0]));
    assert.match(out, /greedy: not done by worker-1, .*it used 912 thousand tokens, and 500 are allowed/);
    assert.match(out, /plain: test\/cheap used 30 thousand tokens in 2 steps/);
  } finally {
    rmSync(root, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  }
});

test("a model that worked for a while and then hit its usage limit costs the job no try, and the next model goes on", async () => {
  const root = mkdtempSync(join(tmpdir(), "dmb limit-"));
  try {
    const git = (...args) => execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", ...args], { cwd: root, stdio: "pipe" });
    const board = (...args) => execFileSync(dmb, ["board", ...args], { cwd: root, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
    const bin = join(root, ".scratch", "bin"), seen = join(root, ".scratch", "seen");
    mkdirSync(bin, { recursive: true });
    writeFileSync(join(bin, "omp.mjs"), OMP);
    writeFileSync(join(bin, "omp.cmd"), `@node "%~dp0omp.mjs" %*\r\n`);
    writeFileSync(join(bin, "omp"), `#!/bin/sh\nexec node "$(dirname "$0")/omp.mjs" "$@"\n`);
    chmodSync(join(bin, "omp"), 0o755);
    git("init", "-q", "-b", "main");
    writeFileSync(join(root, ".gitignore"), ".scratch/\n.worktrees/\n");
    git("add", "-A");
    git("commit", "-qm", "start");
    board("add", "slow", "--title", "slow", "--files", "slow");

    // The work lasts longer than this, so only the usage limit at the end of the log makes the try free.
    const env = { ...process.env, SEEN: seen, DMB_WORK_TOO_SHORT_SECS: "2" };
    const path = Object.keys(env).find((name) => name.toUpperCase() === "PATH");
    env[path] = bin + delimiter + env[path];
    const work = spawn(dmb, ["work", "--workers", "1", "--tries", "1", "--model", "test/limit", "--model", "test/dear"], { cwd: root, env });
    let out = "";
    for (const stream of [work.stdout, work.stderr]) stream.on("data", (chunk) => { out += chunk; });
    const landing = setInterval(() => {
      for (const job of JSON.parse(board("show", "--json")).jobs) if (job.state === "built") board("landed", job.id);
    }, 500);
    const code = await new Promise((done) => work.on("close", done)).finally(() => clearInterval(landing));

    assert.equal(code, 0, out);
    const starts = readFileSync(seen, "utf8").trim().split("\n").map((line) => JSON.parse(line));
    assert.deepEqual(starts.map((start) => start.model), ["test/limit", "test/dear"], out);
    const job = JSON.parse(board("show", "--json")).jobs.find((one) => one.id === "slow");
    assert.equal(job.state, "landed", out);
    assert.equal(job.failed, 0, out);
    const tree = execFileSync("git", ["ls-tree", "-r", "--name-only", "HEAD"], { cwd: job.worktree, encoding: "utf8" });
    assert.match(tree, /^half$/m, "the next model went on from the uncommitted file");
  } finally {
    rmSync(root, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  }
});
