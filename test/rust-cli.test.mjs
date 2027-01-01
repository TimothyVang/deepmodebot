import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { delimiter, join, resolve } from "node:path";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";
import { dmbBin, envWithoutDmbBin, testEnv } from "./dmb-bin.mjs";

const repoRoot = resolve(fileURLToPath(import.meta.url), "../..");
const cliBin = join(repoRoot, "bin", "deepmodebot.mjs");
const scratchRoot = join(repoRoot, ".scratch", "tmp");
mkdirSync(scratchRoot, { recursive: true });
const tmp = mkdtempSync(join(scratchRoot, "blood-cli-test-"));
after(() => rmSync(tmp, { recursive: true, force: true, maxRetries: 5 }));

test("Blood dmb CLI serves version, help, net, studio, and hooks with zero Python/Go", () => {
  const ver = spawnSync(process.execPath, [cliBin, "version"], { encoding: "utf8", env: testEnv() });
  assert.equal(ver.status, 0, ver.stdout + ver.stderr);
  assert.match(ver.stdout.trim(), /^\d+\.\d+\.\d+$/);

  const netHelp = spawnSync(process.execPath, [cliBin, "net", "--help"], { encoding: "utf8", env: testEnv() });
  assert.equal(netHelp.status, 0, netHelp.stdout + netHelp.stderr);
  assert.match(netHelp.stdout, /trending/);

  const studioHelp = spawnSync(process.execPath, [cliBin, "studio", "--help"], { encoding: "utf8", env: testEnv() });
  assert.equal(studioHelp.status, 0, studioHelp.stdout + studioHelp.stderr);
  assert.match(studioHelp.stdout, /dmb-studio|Deepmode Studio/i);
});

test("bin/deepmodebot.mjs resolves its own binary when DMB_BIN is unset", () => {
  const fakeTarget = join(tmp, "fresh-blood-target");
  const ext = process.platform === "win32" ? ".exe" : "";
  const releaseBin = join(fakeTarget, "release", `dmb${ext}`);
  mkdirSync(join(fakeTarget, "release"), { recursive: true });
  copyFileSync(dmbBin(), releaseBin);
  const future = new Date(Date.now() + 60_000);
  utimesSync(releaseBin, future, future);
  const env = { ...envWithoutDmbBin(), DMB_BLOOD_TARGET_DIR: fakeTarget };
  const ver = spawnSync(process.execPath, [cliBin, "version"], { encoding: "utf8", env });
  assert.equal(ver.status, 0, ver.stdout + ver.stderr);
  assert.match(ver.stdout.trim(), /^\d+\.\d+\.\d+$/);
});

test("Blood publishes a runnable cache from the current executable without a compiler", () => {
  const target = join(tmp, "cache with spaces");
  const release = join(target, "release");
  const binary = join(release, process.platform === "win32" ? "dmb.exe" : "dmb");
  const env = { ...envWithoutDmbBin(), PATH: release };
  const run = exe => execFileSync(exe, ["prebuilt", "cache", target], { env, encoding: "utf8" }).trim();
  assert.equal(resolve(run(dmbBin())), binary);
  assert.equal(execFileSync(binary, ["--runtime"], { env, encoding: "utf8" }).trim(), "deepmodebot-runtime:blood");
  const published = resolve(run(binary));
  assert.equal(published, process.platform === "win32" ? join(release, "next", "dmb.exe") : binary);
  assert.ok(readFileSync(published).equals(readFileSync(dmbBin())));
  const blocked = join(tmp, "invalid-cache");
  mkdirSync(join(blocked, "release"), { recursive: true });
  const unrelated = join(blocked, "release", process.platform === "win32" ? "dmb.exe" : "dmb");
  writeFileSync(unrelated, "unrelated file");
  const result = spawnSync(dmbBin(), ["prebuilt", "cache", blocked], { env, encoding: "utf8" });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /missing Blood runtime marker/);
  assert.equal(readFileSync(unrelated, "utf8"), "unrelated file");
});

test("Windows launcher reuses the alternate Blood build after a locked update", {
  skip: process.platform !== "win32",
}, () => {
  const target = join(tmp, "alternate-blood-target");
  const dir = join(target, "release");
  mkdirSync(dir, { recursive: true });
  const primary = join(dir, "dmb.exe");
  copyFileSync(dmbBin(), primary);
  execFileSync(primary, ["prebuilt", "cache", target], { env: testEnv() });
  const stale = new Date(Date.now() - 86400000);
  utimesSync(primary, stale, stale);
  const env = { ...envWithoutDmbBin(), DMB_BLOOD_TARGET_DIR: target, PATH: dir };
  const result = spawnSync(process.execPath, [cliBin, "--runtime"], { encoding: "utf8", env });
  assert.equal(result.status, 0, result.stdout + result.stderr);
  assert.equal(result.stdout.trim(), "deepmodebot-runtime:blood");
  const gate = runOwnGate(target, { ...envWithoutDmbBin(), DMB_BLOOD_TARGET_DIR: target });
  assert.equal(gate.status, 0, gate.stdout + gate.stderr);
});

test("Blood dmb hook agy enforces rust-only-no-python policy on write_file", () => {
  const demo = join(tmp, "rust-only-demo");
  mkdirSync(join(demo, ".deepmodebot"), { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  writeFileSync(
    join(demo, ".deepmodebot", "policy.xml"),
    '<deepmode-policy version="2.0"><runtime language="rust" no-python="true"/></deepmode-policy>\n',
  );
  const payload = JSON.stringify({
    event: "PreToolUse",
    toolCall: {
      name: "write_file",
      args: { Path: join(demo, "scripts", "bad.py") },
    },
    cwd: demo,
  });
  const res = spawnSync(process.execPath, [cliBin, "hook", "agy", "enforce"], {
    input: payload,
    encoding: "utf8", env: testEnv(),
  });
  assert.equal(res.status, 0, res.stderr);
  const out = JSON.parse(res.stdout.trim());
  assert.equal(out.decision, "deny");
  assert.match(out.reason, /rust-only-no-python|no-python/i);
});

for (const harness of ["agy", "claude", "codex"]) {
  test(`dmb autoroute route gives ${harness} a prompt longer than a Windows command line`, () => {
    const dir = join(tmp, `route-${harness}`);
    const seen = join(dir, "seen.json");
    mkdirSync(dir, { recursive: true });
    writeFileSync(
      join(dir, "harness.mjs"),
      `import { readFileSync, writeFileSync } from "node:fs";
const args = process.argv.slice(2);
const answer = JSON.stringify({ decoded_intent: "answer from ${harness}" });
let prompt = readFileSync(0, "utf8");
if (${JSON.stringify(harness)} === "agy") {
  if (args.join(" ").split("stream-json").length !== 3) throw new Error("agy reads stdin events only with both stream-json formats");
  const event = JSON.parse(prompt);
  if (event.event !== "user") throw new Error("not a user event");
  prompt = event.message.content;
  console.log(JSON.stringify({ event: "init", init: {} }));
  console.log(JSON.stringify({ event: "result", result: { status: "SUCCESS", response: answer } }));
} else {
  console.log(answer);
}
writeFileSync(${JSON.stringify(seen)}, JSON.stringify({ args, prompt }));
`,
    );
    if (process.platform === "win32") {
      writeFileSync(join(dir, `${harness}.cmd`), `@"${process.execPath}" "%~dp0harness.mjs" %*\r\n`);
    } else {
      writeFileSync(join(dir, harness), `#!/bin/sh\nexec "${process.execPath}" "${dir}/harness.mjs" "$@"\n`, { mode: 0o755 });
    }
    const env = { ...testEnv(), LOCALAPPDATA: dir };
    const pathKey = Object.keys(env).find((key) => key.toUpperCase() === "PATH");
    env[pathKey] = dir + delimiter + env[pathKey];
    const ask = `rename the settings page ${"and keep its links ".repeat(2000)}marker-at-the-end`;
    const res = spawnSync(process.execPath, [cliBin, "autoroute", "route", "--stdin", "--harness", harness, "--json"], {
      input: ask,
      encoding: "utf8",
      env,
    });
    assert.equal(existsSync(seen), true, res.stdout + res.stderr);
    const { args, prompt } = JSON.parse(readFileSync(seen, "utf8"));
    assert.ok(prompt.length > 32_767, `prompt was ${prompt.length} characters`);
    assert.match(prompt, /rename the settings page/);
    assert.doesNotMatch(args.join(" "), /rename the settings page/);
    assert.equal(JSON.parse(res.stdout).rounds[0].decision.decoded_intent, `answer from ${harness}`);
  });
}

test("Blood dmb mcp omp responds to JSON-RPC initialize and tools/list", () => {
  const reqs = [
    JSON.stringify({ jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: "2025-11-25", capabilities: {}, clientInfo: { name: "test", version: "1" } } }),
    JSON.stringify({ jsonrpc: "2.0", id: 2, method: "tools/list", params: {} }),
  ].join("\n") + "\n";
  const res = spawnSync(process.execPath, [cliBin, "mcp", "omp"], {
    input: reqs,
    encoding: "utf8", env: testEnv(),
    timeout: 10_000,
  });
  assert.equal(res.status, 0, res.stderr);
  const lines = res.stdout.trim().split(/\r?\n/).map((l) => JSON.parse(l));
  assert.equal(lines.length, 2);
  assert.equal(lines[0].result.serverInfo.name, "deepmodebot-omp");
  assert.deepEqual(lines[1].result.tools.map((t) => t.name), ["omp_run", "omp_task", "omp_resolve"]);
});

test("Blood dmb 5-verb Deepwork facade (start, note, checkpoint, resume, prove) and spec-rubric alias", () => {
  const demo = join(tmp, "deepwork-facade-demo");
  mkdirSync(demo, { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  execFileSync("git", ["config", "user.email", "test@example.com"], { cwd: demo });
  execFileSync("git", ["config", "user.name", "Test"], { cwd: demo });
  writeFileSync(join(demo, "app.ts"), "export function answer(): number { return 1; }\n");
  execFileSync("git", ["add", "."], { cwd: demo });
  execFileSync("git", ["commit", "-q", "-m", "init"], { cwd: demo });

  const proofCmd = `node -e "const fs=require('fs');if(!fs.readFileSync('app.ts','utf8').includes('return 42'))process.exit(1)"`;

  // 1. dmb start --spec initializes board, recalls memory, and returns single valid JSON
  const startRes = spawnSync(
    process.execPath,
    [
      cliBin,
      "start",
      "--root",
      demo,
      "--slug",
      "dw-test",
      "--title",
      "Return 42",
      "--session",
      "sess-1",
      "--spec",
      `S1|Answer returns 42|cmd:${proofCmd}`,
      "--json",
    ],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(startRes.status, 0, startRes.stdout + startRes.stderr);
  const startData = JSON.parse(startRes.stdout);
  assert.equal(startData.ok, true);
  assert.equal(startData.mode, "init");
  assert.equal(startData.board.slug, "dw-test");

  // 2. dmb note logs typed entries (--hypothesis, --probe, --refuted, --pivot)
  for (const [flagName, kind, text] of [
    ["--hypothesis", "hypothesis", "Returning 1 fails the spec proof"],
    ["--probe", "probe", "Checked app.ts line 1 returns 1"],
    ["--refuted", "refuted", "Not a build cache issue"],
    ["--pivot", "pivot", "Update answer() directly to return 42"],
  ]) {
    const noteRes = spawnSync(
      process.execPath,
      [cliBin, "note", "--root", demo, "--slug", "dw-test", "--spec-id", "S1", flagName, text, "--json"],
      { encoding: "utf8", env: testEnv(), timeout: 30_000 },
    );
    assert.equal(noteRes.status, 0, noteRes.stdout + noteRes.stderr);
    const noteData = JSON.parse(noteRes.stdout);
    assert.equal(noteData.slug, "dw-test");
    assert.equal(noteData.journal_kind, kind);
  }

  // 3. dmb checkpoint --pause pauses board, and dmb checkpoint without --pause prints status
  const pauseRes = spawnSync(
    process.execPath,
    [cliBin, "checkpoint", "--root", demo, "--slug", "dw-test", "--pause", "--reason", "handoff break", "--json"],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(pauseRes.status, 0, pauseRes.stdout + pauseRes.stderr);
  assert.equal(JSON.parse(pauseRes.stdout).paused, true);

  const statusChk = spawnSync(
    process.execPath,
    [cliBin, "checkpoint", "--root", demo, "--slug", "dw-test", "--json"],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(statusChk.status, 0, statusChk.stdout + statusChk.stderr);
  const chkData = JSON.parse(statusChk.stdout);
  assert.equal(chkData.ok, true);
  assert.equal(chkData.paused, true);

  // 4. dmb resume re-attaches new session ID, unpauses, and emits <=10-line resume banner
  const resumeRes = spawnSync(
    process.execPath,
    [cliBin, "resume", "--root", demo, "--slug", "dw-test", "--session", "sess-2"],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(resumeRes.status, 0, resumeRes.stdout + resumeRes.stderr);
  const bannerLines = resumeRes.stdout.trim().split(/\r?\n/);
  assert.ok(bannerLines.length >= 2 && bannerLines.length <= 10, `banner lines=${bannerLines.length}`);
  assert.match(resumeRes.stdout, /Resumed Spec-to-100 board `dw-test`/);

  // 5. dmb spec-rubric alias works directly
  const aliasRes = spawnSync(
    process.execPath,
    [cliBin, "spec-rubric", "status", "--root", demo, "--slug", "dw-test", "--json"],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(aliasRes.status, 0, aliasRes.stdout + aliasRes.stderr);
  assert.equal(JSON.parse(aliasRes.stdout).slug, "dw-test");

  // 6. dmb prove verifies spec AND refreshes code-quality diff receipt
  writeFileSync(join(demo, "app.ts"), "export function answer(): number { return 42; }\n");
  const proveIdRes = spawnSync(
    process.execPath,
    [cliBin, "prove", "--root", demo, "--slug", "dw-test", "--id", "S1", "--json"],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(proveIdRes.status, 0, proveIdRes.stdout + proveIdRes.stderr);
  const proveIdData = JSON.parse(proveIdRes.stdout);
  assert.equal(proveIdData.ok, true);
  assert.equal(proveIdData.code_quality.receipt_recorded, true);

  const proveAllRes = spawnSync(
    process.execPath,
    [cliBin, "prove", "--root", demo, "--slug", "dw-test", "--json"],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(proveAllRes.status, 0, proveAllRes.stdout + proveAllRes.stderr);
  assert.equal(JSON.parse(proveAllRes.stdout).ok, true);
});

test("Blood dmb research forwards to gap research ledger (init-research, record-claim, record-gap, verify-research)", () => {
  const demo = join(tmp, "research-demo");
  mkdirSync(demo, { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: demo });
  writeFileSync(join(demo, "README.md"), "# Research Demo\n");

  const initRes = spawnSync(
    process.execPath,
    [
      cliBin,
      "research",
      "init-research",
      "--root",
      demo,
      "--slug",
      "r-check",
      "--question",
      "Does dmb research forward to dmb_gate::gap?",
      "--sources",
      "README.md",
      "--json",
    ],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(initRes.status, 0, initRes.stdout + initRes.stderr);

  const claimRes = spawnSync(
    process.execPath,
    [
      cliBin,
      "research",
      "record-claim",
      "--root",
      demo,
      "--slug",
      "r-check",
      "--id",
      "C1",
      "--claim",
      "CLI research command dispatches directly to gap research ledger",
      "--evidence-tier",
      "code-verified",
      "--primary-receipt",
      "README.md:1",
      "--disconfirmation-probe",
      "Inspected source code dispatch and ran runtime repro confirming unknown subcommand exits 2",
      "--disconfirmation-result",
      "survived",
      "--json",
    ],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(claimRes.status, 0, claimRes.stdout + claimRes.stderr);

  const gapRes = spawnSync(
    process.execPath,
    [
      cliBin,
      "research",
      "record-gap",
      "--root",
      demo,
      "--slug",
      "r-check",
      "--id",
      "G1",
      "--capability",
      "Direct top-level research verb",
      "--source-ref",
      "README.md:1",
      "--repo-state",
      "parity",
      "--repo-evidence",
      "README.md:1",
      "--priority",
      "P2",
      "--leverage",
      "Zero-friction CLI routing",
      "--json",
    ],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(gapRes.status, 0, gapRes.stdout + gapRes.stderr);

  const verifyRes = spawnSync(
    process.execPath,
    [
      cliBin,
      "research",
      "verify-research",
      "--root",
      demo,
      "--slug",
      "r-check",
      "--strict",
      "--json",
    ],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(verifyRes.status, 0, verifyRes.stdout + verifyRes.stderr);
  const vdata = JSON.parse(verifyRes.stdout);
  assert.equal(vdata.ok, true);
});

test("Blood dmb check --json emits strictly valid JSON without agents banner pollution", () => {
  const demo = join(tmp, "check-json-demo");
  mkdirSync(join(demo, ".omp"), { recursive: true });
  writeFileSync(join(demo, "AGENTS.md"), "# Agents\n<!-- deepmodebot:begin -->\nok\n<!-- deepmodebot:end -->\n");
  writeFileSync(join(demo, "CLAUDE.md"), "@AGENTS.md\n");
  writeFileSync(join(demo, ".omp", "RULES.md"), "<!-- deepmodebot:begin -->\nok\n<!-- deepmodebot:end -->\n");
  const res = spawnSync(
    process.execPath,
    [cliBin, "check", "--root", demo, "--json"],
    { encoding: "utf8", env: testEnv(), timeout: 30_000 },
  );
  assert.equal(res.status, 0, res.stdout + res.stderr);
  const parsed = JSON.parse(res.stdout);
  assert.equal(parsed.ok, true);
  assert.equal(res.stdout.includes("dmb-gate agents [OK]"), false);
});

test("deepmode front-door CLI handles prompt shorthand, --route, --dry-run, typo guard, status, threads, and cancel", () => {
  const deepmodeBin = join(repoRoot, "bin", "deepmode.mjs");
  const isoHome = join(tmp, "deepmode-cli-home");
  mkdirSync(isoHome, { recursive: true });
  const isoDb = join(isoHome, "threads.db");
  writeFileSync(join(isoHome, "runtime.json"), JSON.stringify({ db_path: isoDb }));
  const { DMB_STUDIO_DB: _ambientDb, ...ambientEnv } = testEnv();
  const isoEnv = { ...ambientEnv, DEEPMODEBOT_HOME: isoHome };

  const help = spawnSync(process.execPath, [deepmodeBin, "--help"], {
    encoding: "utf8",
    env: isoEnv,
    timeout: 30_000,
  });
  assert.equal(help.status, 0, help.stdout + help.stderr);
  assert.match(help.stdout, /Quick Start:/);
  assert.match(help.stdout, /Lifecycle Commands:/);

  const routed = spawnSync(
    process.execPath,
    [
      deepmodeBin,
      "--dry-run",
      "--route",
      "--json",
      "--repo",
      repoRoot,
      "Build a Remotion motion graphics video and audit OAuth secrets",
    ],
    { encoding: "utf8", env: isoEnv, timeout: 30_000 },
  );
  assert.equal(routed.status, 0, routed.stdout + routed.stderr);
  const plan = JSON.parse(routed.stdout);
  assert.equal(plan.dry_run, true);
  assert.equal(plan.thread_mode, "create");
  assert.equal(plan.route.skills.includes("skill://motion-graphics"), true);
  assert.equal(plan.route.skills.includes("skill://secrets-and-auth"), true);

  const promptFirst = spawnSync(
    process.execPath,
    [deepmodeBin, "fix the flaky auth test", "--dry-run", "--json", "--repo", repoRoot],
    { encoding: "utf8", env: isoEnv, timeout: 30_000 },
  );
  assert.equal(promptFirst.status, 0, promptFirst.stdout + promptFirst.stderr);
  assert.equal(JSON.parse(promptFirst.stdout).dry_run, true);

  const typo = spawnSync(process.execPath, [deepmodeBin, "stauts"], {
    encoding: "utf8",
    env: isoEnv,
    timeout: 30_000,
  });
  assert.equal(typo.status, 2, typo.stdout + typo.stderr);
  assert.match(typo.stderr, /deepmode run "stauts"/);

  const statusRes = spawnSync(process.execPath, [deepmodeBin, "status", "--json"], {
    encoding: "utf8",
    env: isoEnv,
    timeout: 30_000,
  });
  assert.equal(statusRes.status, 0, statusRes.stdout + statusRes.stderr);
  const statusJson = JSON.parse(statusRes.stdout);
  assert.equal(Array.isArray(statusJson.harnesses), true);
  assert.equal(Array.isArray(statusJson.threads), true);

  const threadsRes = spawnSync(process.execPath, [deepmodeBin, "threads", "--json"], {
    encoding: "utf8",
    env: isoEnv,
    timeout: 30_000,
  });
  assert.equal(threadsRes.status, 0, threadsRes.stdout + threadsRes.stderr);
  assert.deepEqual(JSON.parse(threadsRes.stdout), []);
  assert.equal(existsSync(isoDb), true, "studio must read runtime.json from DEEPMODEBOT_HOME");

  const badFlag = spawnSync(process.execPath, [deepmodeBin, "run", "--bogus", "hi"], {
    encoding: "utf8",
    env: isoEnv,
    timeout: 30_000,
  });
  assert.equal(badFlag.status, 2);

  const cancelHelp = spawnSync(process.execPath, [deepmodeBin, "cancel", "--help"], {
    encoding: "utf8",
    env: isoEnv,
    timeout: 30_000,
  });
  assert.equal(cancelHelp.status, 0, cancelHelp.stdout + cancelHelp.stderr);
  const cancelMissing = spawnSync(process.execPath, [deepmodeBin, "cancel"], {
    encoding: "utf8",
    env: isoEnv,
    timeout: 30_000,
  });
  assert.equal(cancelMissing.status, 2);
});

test("dmb gate ci runs its dmb steps with the program that runs the gate, not an installed one", () => {
  const gate = runOwnGate(tmp, testEnv());
  assert.equal(gate.status, 0, gate.stdout + gate.stderr);
});

function runOwnGate(root, env) {
  const demo = join(root, "gate-steps");
  const installed = join(root, "installed");
  mkdirSync(join(demo, ".deepmodebot"), { recursive: true });
  mkdirSync(installed, { recursive: true });
  writeFileSync(join(demo, ".deepmodebot", "ci.yml"), "name: demo\njobs:\n  own:\n    steps:\n      - run: dmb version\n");
  if (process.platform === "win32") writeFileSync(join(installed, "dmb.cmd"), "@exit /b 7\r\n");
  else writeFileSync(join(installed, "dmb"), "#!/bin/sh\nexit 7\n", { mode: 0o755 });
  const pathKey = Object.keys(env).find((key) => key.toUpperCase() === "PATH") ?? "PATH";
  env[pathKey] = `${installed}${delimiter}${env[pathKey]}`;
  return spawnSync(process.execPath, [cliBin, "gate", "ci", "run", "--root", demo], { encoding: "utf8", env, timeout: 60_000 });
}
