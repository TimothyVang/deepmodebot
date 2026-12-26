import assert from "node:assert/strict";
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { dmbBin } from "./dmb-bin.mjs";

const dmb = dmbBin();

function project(t) {
  const cwd = mkdtempSync(join(tmpdir(), "delivery-"));
  t.after(() => rmSync(cwd, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }));
  mkdirSync(join(cwd, ".deepmodebot"));
  const git = (...args) => execFileSync("git", args, { cwd });
  git("init", "-q", "-b", "main");
  writeFileSync(join(cwd, ".gitignore"), ".scratch/\n.worktrees/\n");
  git("add", ".gitignore");
  git("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "start");
  return cwd;
}

test("direct gate steps never give Cargo more than the gate holds", (t) => {
  const cwd = project(t);
  const env = { ...process.env, DEEPMODEBOT_HOME: join(cwd, ".scratch", "home"), CLI: dmb };
  delete env.DMB_LOAD_JOB;
  writeFileSync(join(cwd, ".deepmodebot", "ci.yml"), "name: share\njobs:\n  build:\n    steps:\n      - run: node observe.mjs\n");
  writeFileSync(join(cwd, "observe.mjs"), `
    import { execFileSync } from "node:child_process";
    import { writeFileSync } from "node:fs";
    const jobs = JSON.parse(execFileSync(process.env.CLI, ["load", "show", "--json"])).jobs;
    const held = jobs.find(job => job.id === process.env.DMB_LOAD_JOB && job.running);
    writeFileSync("seen.json", JSON.stringify([held.cores, Number(process.env.CARGO_BUILD_JOBS)]));
  `);
  for (const [argv0, args] of [["dmb", ["gate", "ci", "run"]], ["dmb-gate", ["ci", "run"]]]) {
    for (const requested of [undefined, "99999", "1"]) {
      if (requested) env.CARGO_BUILD_JOBS = requested;
      else delete env.CARGO_BUILD_JOBS;
      execFileSync(dmb, args, { cwd, env, argv0 });
      const [cores, jobs] = JSON.parse(readFileSync(join(cwd, "seen.json")));
      assert.ok(jobs >= 1 && jobs <= cores, `${argv0}: ${jobs} compilers for ${cores} cores`);
      if (requested) assert.equal(jobs, Math.min(cores, Number(requested)));
    }
  }
});

test("concurrent direct gate jobs share the held Cargo budget", (t) => {
  const cwd = project(t);
  const env = { ...process.env, DEEPMODEBOT_HOME: join(cwd, ".scratch", "home"), CLI: dmb, CARGO_BUILD_JOBS: "99999" };
  delete env.DMB_LOAD_JOB;
  writeFileSync(join(cwd, ".deepmodebot", "ci.yml"), `jobs:
  primer:
    steps:
      - run: node observe.mjs primer
  left:
    needs: primer
    steps:
      - run: node observe.mjs left right
  right:
    needs: primer
    steps:
      - run: node observe.mjs right left
  last:
    needs: [left, right]
    steps:
      - run: node observe.mjs last
`);
  writeFileSync(join(cwd, "observe.mjs"), `
    import { execFileSync } from "node:child_process";
    import { appendFileSync, existsSync, writeFileSync } from "node:fs";
    import { setTimeout as delay } from "node:timers/promises";
    const [name, peer] = process.argv.slice(2);
    const { jobs } = JSON.parse(execFileSync(process.env.CLI, ["load", "show", "--json"]));
    const { cores } = jobs.find(job => job.id === process.env.DMB_LOAD_JOB && job.running);
    const count = Number(process.env.CARGO_BUILD_JOBS);
    const record = delta => appendFileSync("events", JSON.stringify({ name, cores, delta }) + "\\n");
    record(count);
    writeFileSync(name + ".ready", "");
    if (peer && cores > 1) {
      const deadline = Date.now() + 10000;
      while (!existsSync(peer + ".ready")) {
        if (Date.now() >= deadline) throw new Error("independent jobs did not overlap");
        await delay(10);
      }
    }
    record(-count);
  `);
  execFileSync(dmb, ["gate", "ci", "run", "--parallelism", "2", "--job-memory-mb", "1"], { cwd, env });
  let active = 0;
  for (const line of readFileSync(join(cwd, "events"), "utf8").trim().split("\n")) {
    const { name, cores, delta } = JSON.parse(line);
    assert.ok(Number.isInteger(delta) && delta !== 0);
    active += delta;
    assert.ok(active >= 0 && active <= cores, `${name}: ${active} concurrent compilers for ${cores} cores`);
    if (name === "last") assert.equal(Math.abs(delta), cores);
  }
  assert.equal(active, 0);
});

if (process.platform !== "win32") test("a killed worker cannot leave an agent or its descendant in the next worker's tree", async (t) => {
  const cwd = project(t);
  execFileSync(dmb, ["board", "add", "one", "--title", "Write one"], { cwd });
  const ready = join(cwd, "ready");
  const script = join(cwd, "agent.mjs");
  writeFileSync(script, `
    import { spawn } from "node:child_process";
    import { writeFileSync } from "node:fs";
    if (process.argv[2]) writeFileSync(process.argv[2], JSON.stringify([process.ppid, process.pid]));
    else spawn(process.execPath, [process.argv[1], process.env.READY], { stdio: "ignore" });
    setTimeout(() => process.exit(1), 30000);
  `);
  const work = spawn(dmb, ["work", "--workers", "1", "--agent", `node "${script}"`], { cwd, env: { ...process.env, READY: ready } });
  const exited = once(work, "exit");
  t.after(() => work.kill("SIGKILL"));
  const deadline = Date.now() + 15000;
  while (!existsSync(ready) && Date.now() < deadline && work.exitCode === null) await delay(20);
  const pids = JSON.parse(readFileSync(ready));
  const alive = (pid) => {
    try { return process.kill(pid, 0); } catch (error) { if (error.code !== "ESRCH") throw error; return false; }
  };
  t.after(() => { for (const pid of pids) if (alive(pid)) process.kill(pid, "SIGKILL"); });
  assert.ok(pids.every(alive));
  work.kill("SIGKILL");
  await exited;
  const end = Date.now() + 5000;
  while (pids.some(alive) && Date.now() < end) await delay(20);
  assert.deepEqual(pids.filter(alive), []);
  const result = spawnSync(dmb, ["work", "--workers", "1", "--tries", "1", "--agent", "echo resumed"], { cwd, timeout: 10000, encoding: "utf8" });
  assert.equal(result.status, 1, result.stderr);
  assert.match(result.stdout, /resumed/);
});
