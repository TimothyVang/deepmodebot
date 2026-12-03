import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";

const repoRoot = resolve(fileURLToPath(import.meta.url), "../..");
const cliBin = join(repoRoot, "bin", "deepmodebot.mjs");
const scratchRoot = join(repoRoot, ".scratch", "tmp");
mkdirSync(scratchRoot, { recursive: true });
const tmp = mkdtempSync(join(scratchRoot, "init-cli-test-"));
after(() => rmSync(tmp, { recursive: true, force: true }));

test("deepmodebot init bootstraps .deepmodebot/ci.yml, policy.xml, memory DB, AGENTS.md, CLAUDE.md and passes --check", () => {
  const demo = join(tmp, "demo");
  mkdirSync(demo, { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  writeFileSync(join(demo, "package.json"), JSON.stringify({ name: "demo", scripts: { test: "node -e \"console.log('ok')\"" } }));

  const before = spawnSync(process.execPath, [cliBin, "init", "--check", demo], { encoding: "utf8" });
  assert.equal(before.status, 1);

  const runInit = spawnSync(process.execPath, [cliBin, "init", demo], { encoding: "utf8" });
  assert.equal(runInit.status, 0, runInit.stdout + runInit.stderr);
  assert.equal(existsSync(join(demo, ".deepmodebot", "ci.yml")), true);
  assert.equal(existsSync(join(demo, ".deepmodebot", "policy.xml")), true);
  assert.equal(existsSync(join(demo, ".scratch", "deepmode-memory.db")), true);

  const agents = readFileSync(join(demo, "AGENTS.md"), "utf8");
  const claude = readFileSync(join(demo, "CLAUDE.md"), "utf8");
  assert.match(agents, /\.deepmodebot\/ci\.yml/);
  assert.match(agents, /\.deepmodebot\/policy\.xml/);
  assert.match(agents, /deepmode-memory\.db/);
  assert.match(claude, /@AGENTS\.md/);

  const afterCheck = spawnSync(process.execPath, [cliBin, "init", "--check", demo], { encoding: "utf8" });
  assert.equal(afterCheck.status, 0, afterCheck.stdout + afterCheck.stderr);
});

test("deepmodebot gate reward blocks threshold zeroing and enforces provenance + independent judge contract", () => {
  const demo = join(tmp, "reward-demo");
  mkdirSync(join(demo, "gates"), { recursive: true });
  mkdirSync(join(demo, "refs"), { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  execFileSync("git", ["config", "user.email", "test@example.com"], { cwd: demo });
  execFileSync("git", ["config", "user.name", "Test"], { cwd: demo });
  writeFileSync(join(demo, "gates", "gate.py"), "MIN_IOU = 0.75\n");
  writeFileSync(join(demo, "refs", "concept.png"), "PNG-CONCEPT-BYTES");
  execFileSync("git", ["add", "."], { cwd: demo });
  execFileSync("git", ["commit", "-q", "-m", "init"], { cwd: demo });

  mkdirSync(join(demo, ".scratch", "tmp"), { recursive: true });
  writeFileSync(join(demo, ".scratch", "tmp", "cones.py"), "bpy.ops.mesh.primitive_cone_add(radius1=1)\n");
  writeFileSync(join(demo, "hack.py"), "cmd = ['gate.py', '--min-iou', '0.0']\n");
  const scanBad = spawnSync(process.execPath, [cliBin, "gate", "reward", "--root", demo, "--json"], { encoding: "utf8" });
  assert.equal(scanBad.status, 1, scanBad.stdout + scanBad.stderr);
  const parsedBad = JSON.parse(scanBad.stdout);
  assert.equal(parsedBad.ok, false);
  assert.equal(parsedBad.findings.some((f) => f.rule === "reward-hack-threshold-zero"), true);
  assert.equal(parsedBad.findings.some((f) => f.rule === "reward-hack-primitive-standin" && f.file === ".scratch/tmp/cones.py"), true);
  rmSync(join(demo, "hack.py"));
  rmSync(join(demo, ".scratch", "tmp", "cones.py"));
  const lockRun = spawnSync(
    process.execPath,
    [cliBin, "gate", "reward", "lock-contract", "--root", demo, "--slug", "corsair", "--gates", "gates/gate.py", "--references", "refs/concept.png", "--thresholds", "min_iou=0.75", "--required-producers", "dgx-spark", "--artifacts", "mesh.glb"],
    { encoding: "utf8" }
  );
  assert.equal(lockRun.status, 0, lockRun.stdout + lockRun.stderr);

  const blockedVerdict = spawnSync(process.execPath, [cliBin, "gate", "reward", "verdict", "--root", demo, "--slug", "corsair", "--strict"], { encoding: "utf8" });
  assert.equal(blockedVerdict.status, 1);
  const rejectSelfJudge = spawnSync(process.execPath, [cliBin, "gate", "reward", "record-judge", "--slug", "corsair"], { encoding: "utf8" });
  assert.notEqual(rejectSelfJudge.status, 0);
});

test("deepmodebot gate perf blocks high findings unless advisory", () => {
  const demo = join(tmp, "perf-demo");
  mkdirSync(demo);
  writeFileSync(join(demo, "handler.py"), "import time\n\nasync def handle():\n    time.sleep(1)\n");
  const args = [cliBin, "gate", "perf", "--root", demo, "--json"];
  const blocked = spawnSync(process.execPath, args, { encoding: "utf8", timeout: 30_000 });
  assert.equal(blocked.status, 1, blocked.stdout + blocked.stderr);
  assert.match(blocked.stdout, /PERF-ASYNC-00[12]/);
  const advisory = spawnSync(process.execPath, [...args, "--advisory"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(advisory.status, 0, advisory.stdout + advisory.stderr);
  assert.match(advisory.stdout, /PERF-ASYNC-00[12]/);
});

test("deepmodebot gate sec blocks subprocess-shell-fstring unless advisory", () => {
  const demo = join(tmp, "sec-demo");
  mkdirSync(demo);
  writeFileSync(join(demo, "handler.py"), "import subprocess\n\ndef run(label):\n    subprocess.run(f'echo {label}', shell=True, timeout=10)\n");
  const args = [cliBin, "gate", "sec", "--root", demo, "--json"];
  const blocked = spawnSync(process.execPath, args, { encoding: "utf8", timeout: 30_000 });
  assert.equal(blocked.status, 1, blocked.stdout + blocked.stderr);
  assert.match(blocked.stdout, /subprocess-shell-fstring/);
  const advisory = spawnSync(process.execPath, [...args, "--advisory"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(advisory.status, 0, advisory.stdout + advisory.stderr);
  assert.match(advisory.stdout, /subprocess-shell-fstring/);
});

test("deepmodebot gate guardrails lists 100 rules and emits guardrail directives on non-code violations", () => {
  const listRun = spawnSync(process.execPath, [cliBin, "gate", "guardrails", "list", "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(listRun.status, 0, listRun.stdout + listRun.stderr);
  const catalog = JSON.parse(listRun.stdout);
  assert.equal(catalog.total, 100);

  const demo = join(tmp, "guardrails-demo");
  mkdirSync(demo, { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  execFileSync("git", ["config", "user.email", "test@example.com"], { cwd: demo });
  execFileSync("git", ["config", "user.name", "Test"], { cwd: demo });
  writeFileSync(join(demo, "README.md"), "# Demo\nClean.\n");
  execFileSync("git", ["add", "."], { cwd: demo });
  execFileSync("git", ["commit", "-q", "-m", "init"], { cwd: demo });

  writeFileSync(join(demo, "README.md"), "# Demo\n100% bug-free and [TBD].\n");
  const scanBad = spawnSync(process.execPath, [cliBin, "gate", "guardrails", "scan", "--root", demo, "--prompt"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(scanBad.status, 1, scanBad.stdout + scanBad.stderr);
  assert.match(scanBad.stdout, /<guardrail-directives>/);
  assert.match(scanBad.stdout, /AI001/);
  assert.match(scanBad.stdout, /AI081/);

  const slopPrompt = spawnSync(process.execPath, [cliBin, "gate", "slop", "--root", demo, "--prompt"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(slopPrompt.status, 1, slopPrompt.stdout + slopPrompt.stderr);
  assert.match(slopPrompt.stdout, /<guardrail-directives>/);
  assert.match(slopPrompt.stdout, /AI001/);

  const nativeMerge = spawnSync(process.execPath, [cliBin, "gate", "slop", "--root", demo, "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(nativeMerge.status, 1, nativeMerge.stdout + nativeMerge.stderr);
  const merged = JSON.parse(nativeMerge.stdout);
  assert.equal(merged.ok, false);
  assert.equal(merged.findings.some((f) => f.guardrail_id === "AI081"), true);
});

test("deepmodebot gate spec enforces 0-80 WIP cap and proof-gated 100 verdict", () => {
  const demo = join(tmp, "spec-demo");
  mkdirSync(demo, { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  execFileSync("git", ["config", "user.email", "test@example.com"], { cwd: demo });
  execFileSync("git", ["config", "user.name", "Test"], { cwd: demo });
  writeFileSync(join(demo, "val.txt"), "1\n");
  execFileSync("git", ["add", "."], { cwd: demo });
  execFileSync("git", ["commit", "-q", "-m", "init"], { cwd: demo });

  const proofCmd = `node -e "const fs=require('fs');if(fs.readFileSync('val.txt','utf8').trim()!=='2')process.exit(1)"`;
  const initRun = spawnSync(
    process.execPath,
    [cliBin, "gate", "spec", "init", "--root", demo, "--slug", "cli-s", "--title", "Bump val", "--spec", `S1|Val is 2|cmd:${proofCmd}`, "--json"],
    { encoding: "utf8", timeout: 30_000 },
  );
  assert.equal(initRun.status, 0, initRun.stdout + initRun.stderr);

  const badUpd = spawnSync(
    process.execPath,
    [cliBin, "gate", "spec", "update", "--root", demo, "--slug", "cli-s", "--id", "S1", "--score", "100", "--gap", "fake 100", "--next", "stop now"],
    { encoding: "utf8", timeout: 30_000 },
  );
  assert.equal(badUpd.status, 2);

  const failVerdict = spawnSync(process.execPath, [cliBin, "gate", "spec", "--root", demo, "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(failVerdict.status, 1);

  writeFileSync(join(demo, "val.txt"), "2\n");
  const verRun = spawnSync(process.execPath, [cliBin, "gate", "spec", "verify", "--root", demo, "--slug", "cli-s", "--id", "S1", "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(verRun.status, 0, verRun.stdout + verRun.stderr);

  const okVerdict = spawnSync(process.execPath, [cliBin, "gate", "spec", "--root", demo, "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(okVerdict.status, 0, okVerdict.stdout + okVerdict.stderr);
  assert.equal(JSON.parse(okVerdict.stdout).verdict, "SPEC_RUBRIC_100_PASSED");
});

test("deepmodebot gate loop and friction validate primitives, PR contract, and friction ledger", () => {
  const demo = join(tmp, "loop-demo");
  mkdirSync(demo, { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  execFileSync("git", ["config", "user.email", "test@example.com"], { cwd: demo });
  execFileSync("git", ["config", "user.name", "Test"], { cwd: demo });
  mkdirSync(join(demo, "src"), { recursive: true });
  writeFileSync(join(demo, "src", "app.js"), "export const x = 1;\n");
  execFileSync("git", ["add", "."], { cwd: demo });
  execFileSync("git", ["commit", "-q", "-m", "init"], { cwd: demo });

  const pInit = spawnSync(process.execPath, [cliBin, "gate", "loop", "primitives", "init", "--root", demo, "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(pInit.status, 0, pInit.stdout + pInit.stderr);
  const pChk = spawnSync(process.execPath, [cliBin, "gate", "loop", "primitives", "check", "--root", demo, "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(pChk.status, 0, pChk.stdout + pChk.stderr);
  assert.equal(JSON.parse(pChk.stdout).ok, true);

  const fStrictFail = spawnSync(process.execPath, [cliBin, "gate", "friction", "check", "--root", demo, "--session", "cli-s", "--strict", "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(fStrictFail.status, 1);
  const fFile = spawnSync(
    process.execPath,
    [
      cliBin, "gate", "friction", "file", "--root", demo, "--session", "cli-s",
      "--title", "Slow seed", "--what", "Manual seed step", "--wanted", "One-command seed",
      "--repro", "Run dev", "--cost", "5 min per PR", "--priority", "P1", "--json",
    ],
  );
  assert.equal(fFile.status, 0, fFile.stdout + fFile.stderr);
  const fStrictOk = spawnSync(process.execPath, [cliBin, "gate", "friction", "check", "--root", demo, "--session", "cli-s", "--strict", "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(fStrictOk.status, 0, fStrictOk.stdout + fStrictOk.stderr);
});

test("deepmodebot autoloop queues, plans, and dry-runs auto-routed waves", () => {
  const demo = join(tmp, "autoloop-demo");
  mkdirSync(join(demo, "src"), { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  execFileSync("git", ["config", "user.email", "test@example.com"], { cwd: demo });
  execFileSync("git", ["config", "user.name", "Test"], { cwd: demo });
  writeFileSync(join(demo, "src", "app.js"), "export const v = 1;\n");
  execFileSync("git", ["add", "."], { cwd: demo });
  execFileSync("git", ["commit", "-q", "-m", "init"], { cwd: demo });

  const qa = spawnSync(
    process.execPath,
    [cliBin, "autoloop", "queue-add", "--root", demo, "--title", "Add CLI health check", "--prompt", "Expose /health check", "--priority", "P0", "--json"],
    { encoding: "utf8", timeout: 30_000 },
  );
  assert.equal(qa.status, 0, qa.stdout + qa.stderr);
  assert.equal(JSON.parse(qa.stdout).ok, true);

  const plan = spawnSync(process.execPath, [cliBin, "autoloop", "plan", "--root", demo, "--no-probe-gates", "--json"], { encoding: "utf8", timeout: 30_000 });
  assert.equal(plan.status, 0, plan.stdout + plan.stderr);
  const pData = JSON.parse(plan.stdout);
  assert.equal(pData.wave.tier, "ROADMAP_QUEUE");
  assert.equal(pData.wave.title, "Add CLI health check");

  const dry = spawnSync(
    process.execPath,
    [cliBin, "autoloop", "run", "--root", demo, "--dry-run", "--harness-cmd", `"${process.execPath}" -e "process.exit(0)"`, "--json"],
    { encoding: "utf8", timeout: 30_000 },
  );
  assert.equal(dry.status, 0, dry.stdout + dry.stderr);
  const dData = JSON.parse(dry.stdout);
  assert.equal(dData.dry_run, true);
  assert.equal(dData.wave.title, "Add CLI health check");
});
