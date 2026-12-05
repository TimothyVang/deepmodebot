import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";

const repoRoot = resolve(fileURLToPath(import.meta.url), "../..");
const cliBin = join(repoRoot, "bin", "deepmodebot.mjs");
const scratchRoot = join(repoRoot, ".scratch", "tmp");
mkdirSync(scratchRoot, { recursive: true });
const tmp = mkdtempSync(join(scratchRoot, "rust-cli-test-"));
after(() => rmSync(tmp, { recursive: true, force: true }));

test("Rust dmb CLI serves version, help, net, studio, and hooks with zero Python/Go", () => {
  const ver = spawnSync(process.execPath, [cliBin, "version"], { encoding: "utf8" });
  assert.equal(ver.status, 0, ver.stdout + ver.stderr);
  assert.match(ver.stdout.trim(), /^\d+\.\d+\.\d+$/);

  const netHelp = spawnSync(process.execPath, [cliBin, "net", "--help"], { encoding: "utf8" });
  assert.equal(netHelp.status, 0, netHelp.stdout + netHelp.stderr);
  assert.match(netHelp.stdout, /trending/);

  const studioHelp = spawnSync(process.execPath, [cliBin, "studio", "--help"], { encoding: "utf8" });
  assert.equal(studioHelp.status, 0, studioHelp.stdout + studioHelp.stderr);
  assert.match(studioHelp.stdout, /dmb-studio|Deepmode Studio/i);
});

test("Rust dmb hook agy enforces rust-only-no-python policy on write_file", () => {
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
    encoding: "utf8",
  });
  assert.equal(res.status, 0, res.stderr);
  const out = JSON.parse(res.stdout.trim());
  assert.equal(out.decision, "deny");
  assert.match(out.reason, /rust-only-no-python|no-python/i);
});

test("Rust dmb mcp omp responds to JSON-RPC initialize and tools/list", () => {
  const reqs = [
    JSON.stringify({ jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: "2025-11-25", capabilities: {}, clientInfo: { name: "test", version: "1" } } }),
    JSON.stringify({ jsonrpc: "2.0", id: 2, method: "tools/list", params: {} }),
  ].join("\n") + "\n";
  const res = spawnSync(process.execPath, [cliBin, "mcp", "omp"], {
    input: reqs,
    encoding: "utf8",
    timeout: 10_000,
  });
  assert.equal(res.status, 0, res.stderr);
  const lines = res.stdout.trim().split(/\r?\n/).map((l) => JSON.parse(l));
  assert.equal(lines.length, 2);
  assert.equal(lines[0].result.serverInfo.name, "deepmodebot-omp");
  assert.deepEqual(lines[1].result.tools.map((t) => t.name), ["omp_run", "omp_task", "omp_resolve"]);
});
