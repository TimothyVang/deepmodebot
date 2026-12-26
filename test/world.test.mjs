import assert from "node:assert/strict";
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { join, resolve } from "node:path";
import { after, before, test } from "node:test";
import { fileURLToPath } from "node:url";
import { dmbBin } from "./dmb-bin.mjs";

const scratch = join(resolve(fileURLToPath(import.meta.url), "../.."), ".scratch", "tmp");
mkdirSync(scratch, { recursive: true });
const app = mkdtempSync(join(scratch, "world-test-"));
const dmb = dmbBin();

const SERVER = `
import { createServer } from "node:http";
import { watchFile } from "node:fs";
let world = "none", visits = 0;
const server = createServer((request, response) => {
  const url = new URL(request.url, "http://x");
  if (url.pathname === "/pause") {
    server.close();
    response.setHeader("Connection", "close");
    watchFile(".scratch/quit", { interval: 100 }, () => process.exit(1));
    setTimeout(() => process.exit(1), 30_000);
  }
  if (url.pathname === "/reset") { if (url.searchParams.get("world") === "broken") { response.statusCode = 500; } world = url.searchParams.get("world"); visits = 0; }
  if (url.pathname === "/visit") visits++;
  response.end(JSON.stringify({ pid: process.pid, world, visits, version: "ONE" }));
}).listen(Number(process.argv[2]), "127.0.0.1");
`;
const RESET = "const r = await fetch(`http://127.0.0.1:${process.argv[2]}/reset?world=${process.argv[3]}`); process.exit(r.ok ? 0 : 1);\n";
const VISITOR = `
const visit = async () => (await fetch(process.env.DMB_WORLD_URL + "/visit")).json();
const first = await visit();
await new Promise((done) => setTimeout(done, 300));
const second = await visit();
console.log(JSON.stringify({ first: first.visits, second: second.visits, world: second.world, pid: second.pid, version: second.version, slot: process.env.DMB_WORLD_SLOT }));
`;

function freePorts(count) {
  return new Promise((done, fail) => {
    const base = 20_000 + Math.floor(Math.random() * 30_000);
    const servers = [];
    const next = (n) => {
      if (n === count) return Promise.all(servers.map((server) => new Promise((closed) => server.close(closed)))).then(() => done(base));
      const server = createServer().once("error", () => freePorts(count).then(done, fail)).listen(base + n, "127.0.0.1", () => { servers.push(server); next(n + 1); });
    };
    next(0);
  });
}

const settings = (port, change = {}, root = app) => writeFileSync(join(root, ".deepmodebot", "world.json"), JSON.stringify({
  slots: 2, port, start: "node server.mjs {port}", ready: "http://127.0.0.1:{port}/", ready_seconds: 30, reset: "node reset.mjs {port} {world}", ...change,
}));

const world = (...args) => new Promise((done) => {
  const child = spawn(dmb, ["world", ...args], { cwd: app });
  let out = "", err = "";
  child.stdout.on("data", (chunk) => { out += chunk; });
  child.stderr.on("data", (chunk) => { err += chunk; });
  child.on("close", (code) => done({ code, out, err }));
});
const visit = async (name) => {
  const result = await world("run", "--world", name, "--", "node", "visitor.mjs");
  assert.equal(result.code, 0, result.err);
  return JSON.parse(result.out);
};

let port;
before(async () => {
  port = await freePorts(2);
  mkdirSync(join(app, ".deepmodebot"), { recursive: true });
  writeFileSync(join(app, "server.mjs"), SERVER);
  writeFileSync(join(app, "reset.mjs"), RESET);
  writeFileSync(join(app, "visitor.mjs"), VISITOR);
  writeFileSync(join(app, ".gitignore"), ".scratch/\n");
  settings(port);
  for (const args of [["init", "-q"], ["add", "-A"], ["-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "app"]]) execFileSync("git", args, { cwd: app });
});
after(async () => {
  spawnSync(dmb, ["world", "stop"], { cwd: app });
  rmSync(app, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
});

test("six tests at once share two running copies without meeting each other", async () => {
  const names = ["w0", "w1", "w2", "w3", "w4", "w5"];
  const seen = await Promise.all(names.map(visit));
  for (const [at, one] of seen.entries()) assert.deepEqual([one.first, one.second, one.world], [1, 2, names[at]], "each test has a fresh world of its own");
  assert.equal(new Set(seen.map((one) => one.pid)).size, 2, "the copies stay up between tests");
  assert.equal((await visit("later")).pid, seen.find((one) => one.slot === "0").pid);
});

test("a changed source starts the copy anew, so no test meets old code", async () => {
  const old = await visit("before");
  writeFileSync(join(app, "server.mjs"), SERVER.replace("ONE", "TWO"));
  const fresh = await visit("after");
  assert.equal(fresh.version, "TWO");
  assert.notEqual(fresh.pid, old.pid);
});

test("a non-Git world reuses unchanged sources and restarts after a nested file changes", async (t) => {
  const cwd = mkdtempSync(join(scratch, "world-no-git-"));
  const options = { cwd, env: { ...process.env, GIT_CEILING_DIRECTORIES: scratch } };
  t.after(() => {
    spawnSync(dmb, ["world", "stop"], options);
    rmSync(cwd, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  });
  mkdirSync(join(cwd, ".deepmodebot"));
  mkdirSync(join(cwd, "src"));
  settings(await freePorts(1), { slots: 1, start: "node src/server.mjs {port}" }, cwd);
  const server = join(cwd, "src", "server.mjs");
  writeFileSync(server, SERVER);
  writeFileSync(join(cwd, "reset.mjs"), RESET);
  writeFileSync(join(cwd, "visitor.mjs"), VISITOR);
  const run = () => JSON.parse(execFileSync(dmb, ["world", "run", "--", "node", "visitor.mjs"], options));
  const old = run();
  assert.equal(old.version, "ONE");
  assert.equal(run().pid, old.pid);
  writeFileSync(server, SERVER.replace("ONE", "TWO"));
  const fresh = run();
  assert.equal(fresh.version, "TWO");
  assert.notEqual(fresh.pid, old.pid);
});

test("a killed test gives its copy back, and the exit code of a test comes through", async () => {
  settings(port, { slots: 1 });
  writeFileSync(join(app, "hang.mjs"), `
    import { spawn } from "node:child_process";
    if (process.argv[2]) console.log(JSON.stringify([process.ppid, process.pid]));
    else spawn(process.execPath, [process.argv[1], "child"], { stdio: "inherit" });
    setTimeout(() => process.exit(1), 60_000);
  `);
  const hanging = spawn(dmb, ["world", "run", "--", "node", "hang.mjs"], { cwd: app });
  const pids = JSON.parse(await new Promise((started) => hanging.stdout.once("data", started)));
  assert.match((await world("show")).out, /lent to a test/);
  const waiting = visit("next");
  hanging.kill("SIGKILL");
  assert.equal((await waiting).first, 1);
  for (const pid of pids) assert.throws(() => process.kill(pid, 0), { code: "ESRCH" });
  writeFileSync(join(app, "fails.mjs"), "process.exit(9);\n");
  assert.equal((await world("run", "--", "node", "fails.mjs")).code, 9);
});

test("a reset or an app that does not work is an error with its reason, never a test on a dirty world", async () => {
  const broken = await world("run", "--world", "broken", "--", "node", "visitor.mjs");
  assert.deepEqual([broken.code, broken.out], [2, ""]);
  assert.match(broken.err, /reset to broken failed/);
  const shell = await world("run", "--world", "a & echo b", "--", "node", "visitor.mjs");
  assert.match(shell.err, /world name/);
  settings(port, { start: "node missing.mjs {port}" });
  const dead = await world("run", "--", "node", "visitor.mjs");
  assert.equal(dead.code, 2);
  assert.match(dead.err, /ended at once[\s\S]*missing\.mjs/);
});

test("a reused PID and a ready port do not authorize reset or stop", async () => {
  await world("stop");
  settings(port, { slots: 1 });
  const record = join(app, ".scratch", "world", "slot0.json");
  await visit("old");
  const stale = JSON.parse(readFileSync(record));
  assert.equal((await world("stop")).code, 0);
  const replacement = await visit("replacement");
  const current = readFileSync(record);
  try {
    stale.pid = JSON.parse(current).pid;
    for (const saved of [stale, { pid: stale.pid, from: stale.from }]) {
      writeFileSync(record, JSON.stringify(saved));
      assert.match((await world("stop")).out, /^0 ended/);
      const running = await (await fetch(`http://127.0.0.1:${port}/`)).json();
      assert.equal(running.pid, replacement.pid);
      assert.equal(running.world, "replacement");
    }
    writeFileSync(record, JSON.stringify(stale));
    const result = await world("run", "--world", "wrong", "--", "node", "visitor.mjs");
    assert.equal(result.code, 2);
    assert.match(result.err, /in use by another program/);
  } finally {
    writeFileSync(record, current);
    await world("stop");
  }
});

test("stop ends a live copy even after it closes its listener", async (t) => {
  settings(port, { slots: 1 });
  const quit = join(app, ".scratch", "quit");
  t.after(() => writeFileSync(quit, "quit"));
  const copy = await visit("offline");
  writeFileSync(quit, "");
  const url = `http://127.0.0.1:${port}`;
  const paused = await (await fetch(`${url}/pause`)).json();
  assert.equal(paused.pid, copy.pid);
  await assert.rejects(fetch(url));
  process.kill(copy.pid, 0);
  const result = await world("stop");
  assert.equal(result.code, 0, result.err);
  assert.match(result.out, /^1 ended/);
  assert.throws(() => process.kill(copy.pid, 0), { code: "ESRCH" });
  assert.equal(existsSync(join(app, ".scratch", "world", "slot0.json")), false);
});

test("stop ends every copy", async () => {
  settings(port);
  await visit("last");
  assert.match((await world("stop")).out, /^[12] ended, 0 still lent/);
  await assert.rejects(fetch(`http://127.0.0.1:${port}/`));
});
