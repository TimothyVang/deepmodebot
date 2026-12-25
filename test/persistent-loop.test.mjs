import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { delimiter, join, resolve } from "node:path";
import { after, test } from "node:test";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { dmbBin } from "./dmb-bin.mjs";

const scratchRoot = resolve(fileURLToPath(import.meta.url), "../../.scratch/tmp");
mkdirSync(scratchRoot, { recursive: true });
const tmp = mkdtempSync(join(scratchRoot, "loop-test-"));
after(() => rmSync(tmp, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }));

// The stand-in agent performs the nth step of `plan.json` on its nth launch.
const AGENT = `
const fs = require("node:fs");
fs.readFileSync(0);
fs.appendFileSync(".scratch/launches", process.argv.slice(2).join(" ") + "\\n");
const n = fs.readFileSync(".scratch/launches", "utf8").trim().split("\\n").length;
const step = JSON.parse(fs.readFileSync(".scratch/plan.json", "utf8"))[n - 1] ?? {};
if (step.write) fs.writeFileSync(step.write, String(n));
if (step.cost) console.log(JSON.stringify({ total_cost_usd: step.cost }));
if (step.say) console.log(step.say);
if (step.orphanMs) require("node:child_process").spawn(process.execPath, ["-e", "setTimeout(() => {}, " + step.orphanMs + ")"], { stdio: "inherit", detached: true, windowsHide: true }).unref();
if (step.hangMs) setTimeout(() => {}, step.hangMs); else process.exitCode = step.exit ?? 0;
`;

function project(name, plan, fields = {}) {
  const root = join(tmp, name);
  const bin = join(root, ".scratch", "bin");
  mkdirSync(bin, { recursive: true });
  writeFileSync(join(bin, "agent.cjs"), AGENT);
  writeFileSync(join(bin, "claude.cmd"), `@"${process.execPath}" "%~dp0agent.cjs" %*\r\n`);
  writeFileSync(join(bin, "claude"), `#!/bin/sh\nexec "${process.execPath}" "${join(bin, "agent.cjs")}" "$@"\n`);
  chmodSync(join(bin, "claude"), 0o755);
  writeFileSync(join(root, ".scratch", "plan.json"), JSON.stringify(plan));
  writeFileSync(join(root, ".gitignore"), ".scratch/\n");
  writeFileSync(join(root, "guard.txt"), "locked\n");
  const all = { goal: "make done.txt", check: "test -f done.txt", protect: "guard.txt", max_iterations: 5, max_cost_usd: 10, stall_after: 9, harness_retry_backoff_seconds: 0, ...fields };
  writeFileSync(join(root, "goal.md"), `---\n${Object.entries(all).map(([k, v]) => `${k}: ${v}`).join("\n")}\n---\nplan\n`);
  const git = (...args) => assert.equal(spawnSync("git", ["-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", ...args]).status, 0);
  git("init", "-q", "-b", "main");
  git("add", ".");
  git("commit", "-qm", "init");
  const pathKey = Object.keys(process.env).find((k) => k.toUpperCase() === "PATH");
  const env = { ...process.env, [pathKey]: bin + delimiter + process.env[pathKey] };
  const state = join(root, ".scratch", "loop", "goal", "run-state.json");
  return {
    root,
    state,
    start: (...args) => spawn(dmbBin(), ["loop", ...args], { cwd: root, env, stdio: "ignore" }),
    loop: (...args) => spawnSync(dmbBin(), ["loop", ...args], { cwd: root, env, encoding: "utf8", timeout: 90_000 }),
    launches: () => readFileSync(join(root, ".scratch", "launches"), "utf8").trim().split("\n"),
    status: () => JSON.parse(spawnSync(dmbBin(), ["loop", "status", "goal.md", "--json"], { cwd: root, env, encoding: "utf8" }).stdout),
    summary: () => JSON.parse(readFileSync(join(root, ".scratch", "loop", "goal", "latest-summary.json"), "utf8")),
  };
}

async function killDuringLaunch(p, n) {
  const child = p.start("run", "goal.md", "--harness", "claude");
  const exited = new Promise((resolve) => child.once("exit", resolve));
  const launches = join(p.root, ".scratch", "launches");
  for (let i = 0; i < 300 && !(existsSync(launches) && p.launches().length === n); i++) await sleep(100);
  assert.equal(p.launches().length, n, "agent never reached the launch to interrupt");
  return { kill: async () => { child.kill("SIGKILL"); await exited; } };
}

test("a killed loop continues with its iterations, spend, and budget intact", async () => {
  const p = project("killed", [{ cost: 4 }, { hangMs: 60_000 }, { write: "done.txt" }]);
  const run = await killDuringLaunch(p, 2);

  const live = p.status();
  assert.equal(live.guidance.state, "running");
  const second = p.loop("run", "goal.md", "--harness", "claude");
  assert.equal(second.status, 1, second.stderr);
  assert.match(second.stderr, /already running/);
  assert.equal(p.launches().length, 2, "the refused run must not launch an agent");

  await run.kill();
  const dead = p.status();
  assert.equal(dead.guidance.state, "interrupted");
  assert.equal(dead.run_state.iteration, 2);

  const resumed = p.loop("resume");
  assert.equal(resumed.status, 0, resumed.stdout + resumed.stderr);
  const launches = p.launches();
  assert.equal(launches.length, 3);
  assert.match(launches[2], /--max-budget-usd 6(\.0+)?(\s|$)/, "the $4 spent before the crash still counts against $10");
  assert.equal(p.summary().iterations_run, 3);
  assert.equal(p.summary().spent_usd, 4);
  assert.equal(existsSync(p.state), false, "a finished run leaves nothing to resume");
  assert.match(p.loop("resume").stdout, /no interrupted loops/);
});

test("a loop that keeps being killed cannot exceed max_iterations", async () => {
  const p = project("capped", [{ hangMs: 60_000 }, { hangMs: 60_000 }], { max_iterations: 2 });
  for (const n of [1, 2]) await (await killDuringLaunch(p, n)).kill();
  assert.equal(p.loop("resume").status, 2);
  assert.equal(p.launches().length, 2);
  assert.equal(p.summary().exit_reason, "iteration_cap");
});

test("resuming refuses protected files that changed during the interruption until --fresh", async () => {
  const p = project("tampered", [{ hangMs: 60_000 }, { write: "done.txt" }]);
  await (await killDuringLaunch(p, 1)).kill();
  writeFileSync(join(p.root, "guard.txt"), "loosened\n");
  const refused = p.loop("resume");
  assert.equal(refused.status, 4, refused.stderr);
  assert.match(refused.stderr, /protected files/);
  assert.equal(p.launches().length, 1);
  assert.equal(p.loop("run", "goal.md", "--harness", "claude", "--fresh").status, 0);
  assert.equal(p.summary().iterations_run, 1);
});

test("one crash and one timeout do not end the run, but repeated failures do", () => {
  const p = project("flaky", [{ exit: 7 }, { hangMs: 60_000 }, { write: "done.txt" }], { iteration_minutes: 0.05 });
  const ok = p.loop("run", "goal.md", "--harness", "claude");
  assert.equal(ok.status, 0, ok.stdout + ok.stderr);
  assert.equal(p.launches().length, 3);

  const broken = project("broken", [{ exit: 7 }, { exit: 7 }, { exit: 7 }, { exit: 7 }]);
  assert.equal(broken.loop("run", "goal.md", "--harness", "claude").status, 5);
  assert.equal(broken.launches().length, 3, "first failure plus harness_retries: 2");
  assert.equal(broken.summary().exit_reason, "harness_failure");
});

test("a usage limit is waited out only when the goal allows it", () => {
  const limited = { exit: 1, say: "You have hit your usage limit" };
  const waits = project("quota-wait", [limited, { write: "done.txt" }], { quota_wait_minutes: 0.02 });
  assert.equal(waits.loop("run", "goal.md", "--harness", "claude").status, 0);
  assert.equal(waits.summary().iterations_run, 1, "waiting does not use up an iteration");

  const stops = project("quota-stop", [limited, { write: "done.txt" }]);
  assert.equal(stops.loop("run", "goal.md", "--harness", "claude").status, 5);
  assert.equal(stops.summary().exit_reason, "quota_exhausted");
});

test("a server the agent leaves running does not hang the loop", () => {
  const p = project("orphan", [{ write: "done.txt", orphanMs: 45_000 }]);
  const started = Date.now();
  assert.equal(p.loop("run", "goal.md", "--harness", "claude").status, 0);
  assert.ok(Date.now() - started < 30_000, `took ${Date.now() - started}ms`);
});

test("a check that hangs mid-run is feedback, and at the start is an error", () => {
  const check = '"test ! -f slow.txt || sleep 60; test -f done.txt"';
  const p = project("slow-check", [{ write: "slow.txt" }, {}], { check, check_minutes: 0.05, max_iterations: 2 });
  assert.equal(p.loop("run", "goal.md", "--harness", "claude").status, 2);
  assert.equal(p.launches().length, 2, "the agent gets a turn to fix the hang");

  const q = project("slow-start", [{ write: "done.txt" }], { check: '"sleep 60"', check_minutes: 0.05 });
  assert.equal(q.loop("run", "goal.md", "--harness", "claude").status, 5);
  assert.equal(q.summary().exit_reason, "check_timeout");
});

test("invalid retry and wait settings are rejected", () => {
  for (const bad of [{ harness_retries: -1 }, { quota_wait_minutes: "soon" }, { harness_retry_backoff_seconds: 1e9 }]) {
    const p = project(`bad-${Object.keys(bad)[0]}`, [], bad);
    const r = p.loop("run", "goal.md", "--harness", "claude");
    assert.equal(r.status, 1);
    assert.match(r.stderr, new RegExp(Object.keys(bad)[0]));
  }
});
