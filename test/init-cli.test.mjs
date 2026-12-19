import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";
import { testEnv } from "./dmb-bin.mjs";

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

  const before = spawnSync(process.execPath, [cliBin, "init", "--check", demo], { encoding: "utf8", env: testEnv() });
  assert.equal(before.status, 1);

  const runInit = spawnSync(process.execPath, [cliBin, "init", demo], { encoding: "utf8", env: testEnv() });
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

  const afterCheck = spawnSync(process.execPath, [cliBin, "init", "--check", demo], { encoding: "utf8", env: testEnv() });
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
  const scanBad = spawnSync(process.execPath, [cliBin, "gate", "reward", "--root", demo, "--json"], { encoding: "utf8", env: testEnv() });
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
    { encoding: "utf8", env: testEnv() }
  );
  assert.equal(lockRun.status, 0, lockRun.stdout + lockRun.stderr);

  const blockedVerdict = spawnSync(process.execPath, [cliBin, "gate", "reward", "verdict", "--root", demo, "--slug", "corsair", "--strict"], { encoding: "utf8", env: testEnv() });
  assert.equal(blockedVerdict.status, 1);
  const rejectSelfJudge = spawnSync(
    process.execPath,
    [
      cliBin,
      "gate",
      "reward",
      "record-judge",
      "--root",
      demo,
      "--slug",
      "corsair",
      "--verdict",
      "PASS",
      "--evidence",
      "refs/concept.png",
      "--judge",
      "dgx-spark",
    ],
    { encoding: "utf8", env: testEnv() },
  );
  assert.notEqual(rejectSelfJudge.status, 0);
  assert.match(
    rejectSelfJudge.stderr + rejectSelfJudge.stdout,
    /self-reported `record-judge` is banned.*run-judge/i,
  );
});

test("deepmodebot gate perf blocks high findings unless advisory", () => {
  const demo = join(tmp, "perf-demo");
  mkdirSync(demo);
  writeFileSync(join(demo, "handler.py"), "import time\n\nasync def handle():\n    time.sleep(1)\n");
  const args = [cliBin, "gate", "perf", "--root", demo, "--json"];
  const blocked = spawnSync(process.execPath, args, { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(blocked.status, 1, blocked.stdout + blocked.stderr);
  assert.match(blocked.stdout, /PERF-ASYNC-00[12]/);
  const advisory = spawnSync(process.execPath, [...args, "--advisory"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(advisory.status, 0, advisory.stdout + advisory.stderr);
  assert.match(advisory.stdout, /PERF-ASYNC-00[12]/);
});

test("deepmodebot gate sec blocks subprocess-shell-fstring unless advisory", () => {
  const demo = join(tmp, "sec-demo");
  mkdirSync(demo);
  writeFileSync(join(demo, "handler.py"), "import subprocess\n\ndef run(label):\n    subprocess.run(f'echo {label}', shell=True, timeout=10)\n");
  const args = [cliBin, "gate", "sec", "--root", demo, "--json"];
  const blocked = spawnSync(process.execPath, args, { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(blocked.status, 1, blocked.stdout + blocked.stderr);
  assert.match(blocked.stdout, /subprocess-shell-fstring/);
  const advisory = spawnSync(process.execPath, [...args, "--advisory"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(advisory.status, 0, advisory.stdout + advisory.stderr);
  assert.match(advisory.stdout, /subprocess-shell-fstring/);
});

test("deepmodebot gate guardrails lists 100 rules and emits guardrail directives on non-code violations", () => {
  const listRun = spawnSync(process.execPath, [cliBin, "gate", "guardrails", "list", "--json"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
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
  const scanBad = spawnSync(process.execPath, [cliBin, "gate", "guardrails", "scan", "--root", demo, "--prompt"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(scanBad.status, 1, scanBad.stdout + scanBad.stderr);
  assert.match(scanBad.stdout, /<guardrail-directives>/);
  assert.match(scanBad.stdout, /AI001/);
  assert.match(scanBad.stdout, /AI081/);

  const slopPrompt = spawnSync(process.execPath, [cliBin, "gate", "slop", "--root", demo, "--prompt"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(slopPrompt.status, 1, slopPrompt.stdout + slopPrompt.stderr);
  assert.match(slopPrompt.stdout, /<guardrail-directives>/);
  assert.match(slopPrompt.stdout, /AI001/);

  const nativeMerge = spawnSync(process.execPath, [cliBin, "gate", "slop", "--root", demo, "--json"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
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
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(initRun.status, 0, initRun.stdout + initRun.stderr);

  const badUpd = spawnSync(
    process.execPath,
    [cliBin, "gate", "spec", "update", "--root", demo, "--slug", "cli-s", "--id", "S1", "--score", "100", "--gap", "fake 100", "--next", "stop now"],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(badUpd.status, 2);

  const failVerdict = spawnSync(process.execPath, [cliBin, "gate", "spec", "--root", demo, "--json"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(failVerdict.status, 1);

  writeFileSync(join(demo, "val.txt"), "2\n");
  const verRun = spawnSync(process.execPath, [cliBin, "gate", "spec", "verify", "--root", demo, "--slug", "cli-s", "--id", "S1", "--json"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(verRun.status, 0, verRun.stdout + verRun.stderr);

  const okVerdict = spawnSync(process.execPath, [cliBin, "gate", "spec", "--root", demo, "--json"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(okVerdict.status, 0, okVerdict.stdout + okVerdict.stderr);
  assert.equal(JSON.parse(okVerdict.stdout).verdict, "SPEC_RUBRIC_100_PASSED");
});

test("deepmodebot gate quality and codequality alias run standalone polyglot metrics and diff", () => {
  const demo = join(tmp, "quality-demo");
  mkdirSync(demo, { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  execFileSync("git", ["config", "user.email", "test@example.com"], { cwd: demo });
  execFileSync("git", ["config", "user.name", "Test"], { cwd: demo });
  writeFileSync(join(demo, "app.ts"), "export function score(x: number): number { return x > 0 ? x : 0; }\n");
  execFileSync("git", ["add", "."], { cwd: demo });
  execFileSync("git", ["commit", "-q", "-m", "init"], { cwd: demo });

  const scan = spawnSync(process.execPath, [cliBin, "gate", "quality", "--root", demo, "--json"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(scan.status, 0, scan.stdout + scan.stderr);
  const scanData = JSON.parse(scan.stdout);
  assert.equal(scanData.overview.functions, 1);
  assert.equal(scanData.functions[0].name, "score");

  writeFileSync(
    join(demo, "app.ts"),
    "export function score(x: number, a: boolean, b: boolean, c: boolean): number {\n" +
    "  if (x > 0) { if (a) { if (b) { if (c) { return 1; } else { return 2; } } } }\n" +
    "  return 0;\n" +
    "}\n",
  );
  const failVerdict = spawnSync(process.execPath, [cliBin, "gate", "quality", "verdict", "--root", demo, "--require-receipt", "--json"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(failVerdict.status, 1, failVerdict.stdout + failVerdict.stderr);
  const diff = spawnSync(process.execPath, [cliBin, "gate", "codequality", "diff", "--root", demo, "--base", "HEAD", "--json"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(diff.status, 0, diff.stdout + diff.stderr);
  const diffData = JSON.parse(diff.stdout);
  assert.equal(diffData.significant_worse.length, 1);
  assert.equal(diffData.significant_worse[0].name, "score");
  const ackRun = spawnSync(
    process.execPath,
    [cliBin, "gate", "quality", "ack", "--root", demo, "--fn", "app.ts::score", "--reason", "Inline protocol dispatch keeps state transitions flat and zero-copy"],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(ackRun.status, 0, ackRun.stdout + ackRun.stderr);
  const okVerdict = spawnSync(process.execPath, [cliBin, "gate", "quality", "verdict", "--root", demo, "--require-receipt", "--json"], { encoding: "utf8", env: testEnv(), timeout: 30_000 });
  assert.equal(okVerdict.status, 0, okVerdict.stdout + okVerdict.stderr);
  assert.equal(JSON.parse(okVerdict.stdout).verdict, "CODE_QUALITY_PASSED");
});
