import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { targets, verifyPrebuilt } from "../bin/prebuilt.mjs";

const root = resolve(fileURLToPath(import.meta.url), "../..");
const temp = join(root, ".scratch", "tmp");

test("installed launcher uses verified prebuilt and rejects corruption while honoring DMB_BIN", () => {
  const target = `${process.platform}-${process.arch}`;
  if (!Object.hasOwn(targets, target)) return;
  mkdirSync(temp, { recursive: true });
  const dir = mkdtempSync(join(temp, "launcher-"));
  try {
    mkdirSync(join(dir, "bin"), { recursive: true });
    for (const name of ["deepmodebot.mjs", "prebuilt.mjs"]) copyFileSync(join(root, "bin", name), join(dir, "bin", name));
    const binary = join(dir, "prebuilt", target, targets[target]);
    mkdirSync(join(dir, "prebuilt", target), { recursive: true });
    copyFileSync(process.execPath, binary);
    const hash = createHash("sha256").update(readFileSync(binary)).digest("hex");
    writeFileSync(join(dir, "package.json"), JSON.stringify({ version: process.version }));
    const manifest = join(dir, "prebuilt", "manifest.json");
    writeFileSync(manifest, JSON.stringify({ version: process.version, sha256: { [target]: hash } }));
    const env = { ...process.env };
    delete env.DMB_BIN;
    const run = () => spawnSync(process.execPath, [join(dir, "bin", "deepmodebot.mjs"), "--version"], { env, encoding: "utf8" });
    assert.equal(run().stdout.trim(), process.version);
    writeFileSync(manifest, JSON.stringify({ version: process.version, sha256: { [target]: "0".repeat(64) } }));
    const bad = run();
    assert.notEqual(bad.status, 0);
    assert.match(bad.stderr, /integrity/);
    env.DMB_BIN = process.execPath;
    assert.equal(run().stdout.trim(), process.version);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("prebuilt integrity and package version are required for supported targets", () => {
  mkdirSync(temp, { recursive: true });
  const dir = mkdtempSync(join(temp, "prebuilt-"));
  try {
    const target = "win32-x64";
    const binary = join(dir, "prebuilt", target, targets[target]);
    mkdirSync(join(dir, "prebuilt", target), { recursive: true });
    copyFileSync(process.execPath, binary);
    const hash = createHash("sha256").update(readFileSync(binary)).digest("hex");
    writeFileSync(join(dir, "package.json"), JSON.stringify({ version: "1.2.3" }));
    const manifest = join(dir, "prebuilt", "manifest.json");
    writeFileSync(manifest, JSON.stringify({ version: "1.2.3", sha256: { [target]: hash } }));
    assert.equal(verifyPrebuilt(dir, target), binary);
    assert.equal(verifyPrebuilt(dir, "linux-arm64"), null);
    writeFileSync(manifest, JSON.stringify({ version: "1.2.4", sha256: { [target]: hash } }));
    assert.throws(() => verifyPrebuilt(dir, target), /version mismatch/);
    writeFileSync(manifest, JSON.stringify({ version: "1.2.3", sha256: { [target]: "0".repeat(64) } }));
    assert.throws(() => verifyPrebuilt(dir, target), /integrity/);
    rmSync(binary);
    assert.throws(() => verifyPrebuilt(dir, target));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
