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
const prompt = fs.readFileSync(0, "utf8");
fs.appendFileSync(".scratch/worker-pids", process.pid + "\\n");
fs.appendFileSync(".scratch/launches", process.argv.slice(2).join(" ") + "\\n");
const n = fs.readFileSync(".scratch/launches", "utf8").trim().split("\\n").length;
const step = JSON.parse(fs.readFileSync(".scratch/plan.json", "utf8"))[n - 1] ?? {};
fs.writeFileSync(".scratch/prompt-" + n, prompt);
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
  delete env.DMB_PUBLIC_RESEARCH_QUERY;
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

function supervised(name, plan, fields = {}, extra = []) {
  const p = project(name, plan, { requirements: "implement", manifest: "scope.json", ...fields });
  writeFileSync(join(p.root, "scope.json"), JSON.stringify({
    product: "joined workflow",
    slices: [{ id: "first", title: "implementation", check: "test -f first.txt" }],
    inventory: [{ id: "implement", status: "included", slice: "first" }, ...extra],
  }));
  return p;
}

async function waitForLoop(predicate, message) {
  for (let i = 0; i < 300; i++) {
    if (predicate()) return;
    await sleep(100);
  }
  assert.fail(message);
}

test("supervision retries premature success, changes tactics and requires the joined check", () => {
  const p = supervised("joined", [
    { cost: 1, say: '{"usage":{"input_tokens":10,"output_tokens":5},"peak_rss_bytes":1234}' },
    { cost: 1, write: "first.txt" },
    { cost: 1, write: "done.txt" },
  ]);
  const r = p.loop("supervise", "goal.md", "--harness", "claude");
  assert.equal(r.status, 0, r.stderr);
  assert.equal(p.launches().length, 3);
  const { trials } = JSON.parse(p.loop("replay", "goal.md").stdout);
  assert.equal(trials[0].tokens, 15);
  assert.equal(trials[0].peak_rss_bytes, 1234);
  assert.notEqual(trials[0].strategy, trials[1].strategy);
  assert.deepEqual(trials.map(t => t.completed), [false, false, true]);
  assert.deepEqual(trials.map(t => t.research.outcome), ["unresolved", "slice_verified", "goal_verified"]);
  assert.deepEqual(trials[0].research.requirements, ["implement"]);
  assert.match(trials[1].research.prior[0], /unresolved/);
  assert.deepEqual(trials[1].after, ["first"]);
  assert.deepEqual(trials[0].unmet, ["implement"]);
  assert.deepEqual(trials[1].unmet, []);
  assert.match(readFileSync(join(p.root, ".scratch/prompt-2"), "utf8"), /Trace the failure backwards/);
  assert.equal(trials[2].stage, "check");
});

test("supervision rejects missing coverage, mutable scope and reused sessions", () => {
  for (const [name, fields] of Object.entries({
    missing: { requirements: "implement, omitted" },
    reused: { harness_args: "--resume=previous" },
    repeated: { check: "test -f first.txt" },
    selfValidation: { strategy_validation: "goal.md" },
  })) {
    const p = supervised(name, [], fields);
    assert.notEqual(p.loop("supervise", "goal.md", "--dry-run").status, 0);
    assert.ok(!existsSync(p.state));
  }
  const p = supervised("tampered-goal", [{ cost: 1, write: "goal.md" }]);
  assert.equal(p.loop("supervise", "goal.md").status, 4);
  assert.equal(p.launches().length, 1);
});

test("supervision researches stalled work, clears checked blockers and reopens regressions", () => {
  const p = supervised("investigate", [
    { cost: 1 }, { cost: 1 }, { cost: 1 }, { cost: 1, write: "first.txt" }, { cost: 1, write: "done.txt" },
  ], { requirements: "implement, build" }, [
    { id: "build", status: "blocked", evidence: "artifact absent", unblock: "restore build", resolve_by_slice: "first" },
  ]);
  const goal = join(p.root, "goal.md");
  writeFileSync(goal, readFileSync(goal, "utf8").replace("stall_after: 9\n", ""));
  writeFileSync(join(p.root, "manual.md"), "Guide\nimplementation private-text-never-copy\n");
  assert.equal(spawnSync("git", ["-C", p.root, "add", "manual.md"]).status, 0);
  const r = p.loop("supervise", "goal.md");
  assert.equal(r.status, 0, r.stderr);
  const { trials } = JSON.parse(p.loop("replay", "goal.md").stdout);
  assert.deepEqual(trials[2].unmet, ["implement", "build"]);
  assert.deepEqual(trials[3].unmet, []);
  const probe = trials[3].research;
  assert.equal(probe.search, "local_only");
  assert.equal(probe.action, "independent_probe");
  assert.equal(probe.prior.length, 3);
  assert.deepEqual(probe.requirements, ["implement", "build"]);
  assert.equal(probe.outcome, "slice_verified");
  assert.equal(probe.reading.attempted, 0);
  assert.deepEqual(probe.local, ["manual.md:2"]);
  const prompt = readFileSync(join(p.root, ".scratch/prompt-4"), "utf8");
  assert.match(prompt, /manual\.md:2/);
  assert.doesNotMatch(prompt, /private-text-never-copy/);
  assert.deepEqual(p.status().scope.resolved_inventory, ["build"]);
  assert.equal(p.summary().stage, "passed");
  rmSync(join(p.root, "first.txt"));
  const check = p.loop("check", "goal.md", "--json");
  assert.notEqual(check.status, 0);
  const { manifest } = JSON.parse(check.stdout);
  assert.deepEqual(manifest.blocked_inventory, ["build"]);
  assert.deepEqual(manifest.resolved_inventory, []);
});

test("supervision rejects invalid resolution links and respects explicit stall limits", () => {
  const p = supervised("bad-link", [], { requirements: "implement, build" }, [
    { id: "build", status: "blocked", evidence: "absent", unblock: "restore", resolve_by_slice: "unknown" },
  ]);
  assert.match(p.loop("supervise", "goal.md", "--dry-run").stderr, /resolve_by_slice/);
  const limited = supervised("explicit-stall", [{ cost: 1 }], { stall_after: 1 });
  assert.equal(limited.loop("supervise", "goal.md").status, 3);
  assert.equal(limited.launches().length, 1);
});

test("supervision works past blocked inventory but never declares it delivered", () => {
  const p = supervised("blocked", [{ cost: 1, write: "first.txt" }], { requirements: "implement, approval" },
    [{ id: "approval", status: "blocked", evidence: "awaiting owner", unblock: "get approval" }]);
  const r = p.loop("supervise", "goal.md");
  assert.equal(r.status, 6, r.stderr);
  assert.equal(p.launches().length, 1);
  assert.equal(p.summary().exit_reason, "inventory_gate");
  assert.deepEqual(JSON.parse(p.loop("replay", "goal.md").stdout).trials[0].unmet, ["approval"]);
});

test("supervised goals never raise a configured cap", () => {
  const p = supervised("supervised-cap", [{ cost: 1 }], { max_iterations: 1 });
  const r = p.loop("supervise", "goal.md", "--max-iterations", "5");
  assert.equal(r.status, 2, r.stderr);
  assert.equal(p.launches().length, 1);
  assert.match(p.status().resume_command, /loop supervise/);
});

test("watchdog owns one supervisor, recovers its interrupted run and honors cancellation", async () => {
  const p = supervised("watchdog", [{ hangMs: 30000 }, { hangMs: 2500, cost: 1 }], { max_cost_usd: "" });
  const r = p.loop("supervise", "goal.md", "--background", "--fresh");
  assert.equal(r.status, 0, r.stderr);
  const launches = join(p.root, ".scratch", "launches");
  await waitForLoop(() => existsSync(launches), "worker not started");
  const original = JSON.parse(readFileSync(p.state, "utf8"));
  assert.notEqual(p.loop("supervise", "goal.md", "--background").status, 0);
  assert.equal(p.launches().length, 1);
  process.kill(original.pid, "SIGKILL");
  await waitForLoop(() => p.launches().length === 2, "supervisor did not recover");
  const recovered = JSON.parse(readFileSync(p.state, "utf8"));
  assert.equal(recovered.run_id, original.run_id);
  assert.notEqual(recovered.pid, original.pid);
  assert.equal(recovered.iteration, 2);
  const oldWorker = Number(readFileSync(join(p.root, ".scratch/worker-pids"), "utf8").split("\n")[0]);
  assert.throws(() => process.kill(oldWorker, 0), { code: "ESRCH" });
  assert.equal(p.loop("cancel", "goal.md").status, 0);
  await waitForLoop(() => !existsSync(p.state), "cancel did not stop supervision");
  assert.equal(p.summary().exit_reason, "cancelled");
  assert.equal(p.launches().length, 2);
});

test("interrupted supervision never reuses an unknown dollar balance", async () => {
  const p = supervised("budget-crash", [{ hangMs: 30000 }]);
  assert.equal(p.loop("supervise", "goal.md", "--background").status, 0);
  await waitForLoop(() => existsSync(join(p.root, ".scratch/launches")), "worker not started");
  process.kill(JSON.parse(readFileSync(p.state, "utf8")).pid, "SIGKILL");
  await waitForLoop(() => !existsSync(p.state), "unknown balance did not pause the run");
  assert.equal(p.summary().exit_reason, "unknown_cost");
  assert.equal(p.launches().length, 1);
});

test("supervised strategy promotion requires independent validation, then rolls back", () => {
  const say = '{"usage":{"input_tokens":10,"output_tokens":5},"peak_rss_bytes":1234}';
  const pair = [{ cost: 1, hangMs: 750, say }, { write: "done.txt", cost: 1, say }];
  const p = supervised("evolve", [
    pair[0], { cost: 1, write: "heldout.txt", say }, ...pair, ...pair, { cost: 1 },
  ], { strategy_validation: "validation.md" });
  writeFileSync(join(p.root, "validation.md"), "---\ngoal: separate acceptance\nrequirements: verify\nmanifest: validation.json\nprotect: guard.txt\ncheck: test -f heldout.txt\nmax_iterations: 2\n---\nVerify the heldout workflow.\n");
  writeFileSync(join(p.root, "validation.json"), JSON.stringify({
    product: "heldout", slices: [{ id: "prereq", title: "prerequisite", check: "test -f guard.txt" }],
    inventory: [{ id: "verify", status: "included", slice: "prereq" }],
  }));
  writeFileSync(join(p.root, "first.txt"), "ready");
  const validate = p.loop("supervise", "validation.md");
  assert.equal(validate.status, 0, validate.stderr);
  const replay = () => JSON.parse(p.loop("replay", "goal.md").stdout);
  for (let i = 0; i < 2; i++) {
    const result = p.loop("supervise", "goal.md");
    assert.equal(result.status, 0, result.stderr);
    assert.equal(replay().incumbent, i);
    rmSync(join(p.root, "done.txt"));
  }
  assert.equal(replay().trials.at(-1).validation_wins, 1);
  assert.equal(p.loop("supervise", "goal.md", "--max-iterations", "1").status, 2);
  assert.equal(replay().incumbent, 0);
  assert.equal(replay().trials.at(-1).decision, "rollback");
  writeFileSync(join(p.root, "validation.md"), readFileSync(join(p.root, "validation.md"), "utf8") + "Changed scope.");
  assert.equal(p.loop("supervise", "goal.md", "--dry-run").status, 4);
});

async function killDuringLaunch(p, n, action, ...flags) {
  const child = p.start(action, "goal.md", "--harness", "claude", ...flags);
  const exited = new Promise((resolve) => child.once("exit", resolve));
  const launches = join(p.root, ".scratch", "launches");
  await waitForLoop(() => existsSync(launches) && p.launches().length === n, "agent never reached the launch to interrupt");
  return { kill: async () => { child.kill("SIGKILL"); await exited; } };
}

test("a killed loop continues with its iterations, spend, and budget intact", async () => {
  const p = project("killed", [{ cost: 4 }, { hangMs: 60_000 }, { write: "done.txt" }]);
  const run = await killDuringLaunch(p, 2, "run");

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

test("a time window expires across interruption without launching another worker", async () => {
  const p = project("interrupted-window", [{ hangMs: 60_000 }, { write: "done.txt" }]);
  const run = await killDuringLaunch(p, 1, "run", "--hours", "0.003");
  const { deadline_ms } = p.status().run_state;
  await run.kill();
  await sleep(Math.max(0, deadline_ms - Date.now()) + 10);
  const resumed = p.loop("resume");
  assert.equal(resumed.status, 2, resumed.stdout + resumed.stderr);
  assert.equal(p.summary().exit_reason, "time_window");
  assert.equal(p.summary().deadline_ms, deadline_ms);
  assert.equal(p.launches().length, 1);
  assert.equal(p.loop("run", "goal.md", "--harness", "claude", "--fresh").status, 0);
  assert.equal(p.summary().deadline_ms, undefined);
});

test("a supervised time window keeps its deadline across a killed supervisor", async () => {
  const p = supervised("supervised-window", [{ hangMs: 60_000 }, { write: "done.txt" }], { max_cost_usd: "" });
  const run = await killDuringLaunch(p, 1, "supervise", "--hours", "0.003");
  const original = JSON.parse(readFileSync(p.state, "utf8"));
  await run.kill();
  assert.ok(original.deadline_ms > 0);
  await sleep(Math.max(0, original.deadline_ms - Date.now()) + 10);
  const resumed = p.loop("resume");
  assert.equal(resumed.status, 2, resumed.stdout + resumed.stderr);
  assert.match(resumed.stdout, /loop supervise/);
  const summary = p.summary();
  assert.equal(summary.run_id, original.run_id);
  assert.equal(summary.deadline_ms, original.deadline_ms);
  assert.equal(summary.exit_reason, "time_window");
  assert.equal(p.launches().length, 1);
  assert.equal(existsSync(join(p.root, "done.txt")), false);
});

test("a time window clips cooldown and preserves a completed attempt", () => {
  const p = project("cooldown-window", [{ cost: 1 }, { write: "done.txt" }], { cooldown_seconds: 120 });
  const r = p.loop("run", "goal.md", "--harness", "claude", "--hours", "0.003");
  assert.equal(r.status, 2, r.stderr);
  assert.equal(p.summary().exit_reason, "time_window");
  assert.equal(p.summary().iterations_run, 1);
  assert.equal(p.launches().length, 1);
});

test("a time window repeats improvement cycles unless a cycle target was set", () => {
  for (const [name, args, reason, launches] of [
    ["default-cycle", [], "improve_complete", 3],
    ["timed-cycle", ["--hours", "1"], "iteration_cap", 4],
    ["fixed-cycle", ["--hours", "1", "--cycles", "1"], "improve_complete", 3],
  ]) {
    const p = project(name, [], { check: "test -f guard.txt", max_iterations: 4 });
    const r = p.loop("improve", "goal.md", "--harness", "claude", ...args);
    assert.equal(r.status, reason === "improve_complete" ? 0 : 2, r.stderr);
    assert.equal(p.summary().exit_reason, reason);
    assert.equal(p.launches().length, launches);
  }
});

test("a time window expires during rate-limit backoff without admitting a retry", () => {
  const p = project("rate-window", [
    { cost: 1, exit: 1, say: "HTTP 429 Retry-After: 60" },
    { write: "done.txt" },
  ]);
  const started = performance.now();
  const r = p.loop("run", "goal.md", "--harness", "claude", "--hours", "0.003");
  assert.equal(r.status, 2, r.stdout + r.stderr);
  assert.ok(performance.now() - started < 45_000, "the retry delay must not outlive the time window");
  assert.equal(p.summary().exit_reason, "time_window");
  assert.equal(p.launches().length, 1);
  assert.equal(existsSync(join(p.root, "done.txt")), false);
});

test("a time window rejects invalid input and non-running actions", () => {
  const p = project("invalid-window", []);
  for (const value of ["0", "-1", "NaN", "1e999", "1e20"]) {
    assert.match(p.loop("run", "goal.md", "--hours", value).stderr, /--hours must specify/);
  }
  assert.match(p.loop("run", "goal.md", "--hours").stderr, /missing value/);
  assert.match(p.loop("status", "goal.md", "--hours", "1").stderr, /--hours requires/);
  assert.equal(existsSync(p.state), false);
});

test("a loop that keeps being killed cannot exceed max_iterations", async () => {
  const p = project("capped", [{ hangMs: 60_000 }, { hangMs: 60_000 }], { max_iterations: 2 });
  for (const n of [1, 2]) await (await killDuringLaunch(p, n, "run")).kill();
  assert.equal(p.loop("resume").status, 2);
  assert.equal(p.launches().length, 2);
  assert.equal(p.summary().exit_reason, "iteration_cap");
});

test("resuming refuses protected files that changed during the interruption until --fresh", async () => {
  const p = project("tampered", [{ hangMs: 60_000 }, { write: "done.txt" }]);
  await (await killDuringLaunch(p, 1, "run")).kill();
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

test("live repeat breaker and harvest distinguish stable failures from alternating and unavailable checks", () => {
  const check = "node check.cjs";
  function fixture(name, outputs, options = {}) {
    const p = project(name, outputs.map(() => ({ write: "step.txt", cost: 1 })), {
      check, max_iterations: outputs.length, ...options,
    });
    writeFileSync(join(p.root, "check.cjs"), `
const fs = require("node:fs");
const i = fs.existsSync("step.txt") ? Number(fs.readFileSync("step.txt", "utf8")) : 0;
const [message, code, delay] = ${JSON.stringify([["start", 1], ...outputs])}[i];
console.log(message);
if (delay) setTimeout(() => {}, delay);
process.exitCode = code;
`);
    return p;
  }
  function run(p) {
    const r = p.loop("run", "goal.md", "--harness", "claude", "--fresh");
    assert.ok([2, 3].includes(r.status), r.stdout + r.stderr);
    return p.summary();
  }
  function harvest(p) {
    const r = spawnSync(dmbBin(), ["gate", "harvest", "--root", p.root, "--json"], { encoding: "utf8" });
    assert.equal(r.status, 0, r.stderr);
    assert.doesNotMatch(r.stdout, /invariant|sk-test0123456789abcdef/);
    return JSON.parse(r.stdout);
  }
  const stable = [1, 2, 3, 4].map(i => [`invariant failed after ${10 + i}ms sk-test0123456789abcdef`, 1]);
  const escalates = fixture("repeat-breaker", stable, {
    escalate_after: 2, escalate_harness_args: "--model alternate-model", repeat_failure_limit: 3,
  });
  const first = run(escalates);
  assert.equal(first.exit_reason, "repeated_failure");
  assert.equal(first.failure_streak, 3);
  assert.deepEqual(escalates.launches().map(argv => argv.includes("alternate-model")), [false, false, true]);
  rmSync(join(escalates.root, "step.txt"));
  rmSync(join(escalates.root, ".scratch", "launches"));
  const second = run(escalates);
  assert.notEqual(second.run_id, first.run_id);
  assert.equal(second.failure_signature, first.failure_signature);
  const [cluster, ...other] = harvest(escalates);
  assert.deepEqual(other, []);
  assert.equal(cluster.signature, first.failure_signature);
  assert.equal(cluster.longest_streak, 3);
  assert.deepEqual(cluster.runs, [first, second].map(run => `goal/${run.run_id}`).sort());

  const plain = fixture("repeat-off", stable);
  assert.equal(run(plain).exit_reason, "iteration_cap");
  assert.equal(plain.launches().length, 4);
  assert.ok(plain.launches().every(argv => !argv.includes("alternate-model")));

  for (const [name, outputs] of [
    ["alternate", [["red", 1], ["blue", 1], ["red", 1]]],
    ["unavailable", [["red", 1], ["unavailable", 78], ["listen EPERM: 127.0.0.1", 1]]],
    ["timeout", [["red", 1], ["red", 1, 60_000], ["red", 1]]],
  ]) {
    const options = name === "alternate" ? { escalate_after: 2, escalate_harness_args: "--model alternate-model" } : {};
    const p = fixture(name, outputs, { repeat_failure_limit: 2, check_minutes: 0.05, ...options });
    const result = run(p);
    assert.equal(result.exit_reason, "iteration_cap");
    assert.equal(p.launches().length, outputs.length);
    assert.equal(result.failure_streak, name === "unavailable" ? undefined : 1);
    if (name === "alternate") assert.deepEqual(p.launches().map(argv => argv.includes("alternate-model")), [false, false, true]);
    assert.deepEqual(harvest(p), []);
  }
});

test("invalid retry and wait settings are rejected", () => {
  for (const bad of [{ harness_retries: -1 }, { quota_wait_minutes: "soon" }, { harness_retry_backoff_seconds: 1e9 }, { repeat_failure_limit: 0 }]) {
    const p = project(`bad-${Object.keys(bad)[0]}`, [], bad);
    const r = p.loop("run", "goal.md", "--harness", "claude");
    assert.equal(r.status, 1);
    assert.match(r.stderr, new RegExp(Object.keys(bad)[0]));
  }
});
