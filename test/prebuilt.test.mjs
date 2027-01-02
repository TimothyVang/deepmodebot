import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { targets, verifyPrebuilt } from "../bin/prebuilt.mjs";
import { sourceBinary } from "../bin/go-source.mjs";
import { dmbBin } from "./dmb-bin.mjs";

const root = resolve(fileURLToPath(import.meta.url), "../..");
const temp = join(root, ".scratch", "tmp");

test("the package ships Go sources and runtime data", () => {
  const { files } = JSON.parse(readFileSync(join(root, "package.json"), "utf8"));
  assert.deepEqual(files.filter(path => /^native(?:\/|$)/.test(path)), ["native/data"]);
  for (const path of ["go.mod", "go.sum", "cmd", "internal", "!**/*_test.go"]) assert.ok(files.includes(path), path);
  for (const name of [
    "arena.html", "brand.json", "catalog.json", "doc-sources.json", "font8x8_basic.hex",
    "gen_ui_template.html", "guardrails-catalog.json", "index.html",
    "repo-candidates.json", "repo-references.json", "rule-paths.json",
  ]) {
    const data = readFileSync(join(root, "native", "data", name), "utf8");
    assert.ok(data.trim().length > 0, name);
    if (name.endsWith(".json")) JSON.parse(data);
  }
});

test("stage-local rejects a matching version from a foreign executable", () => {
  mkdirSync(temp, { recursive: true });
  const dir = mkdtempSync(join(temp, "stage-runtime-"));
  try {
    writeFileSync(join(dir, "package.json"), JSON.stringify({ version: process.version }));
    const result = spawnSync(dmbBin(), ["prebuilt", "stage-local", process.execPath], { cwd: dir, encoding: "utf8" });
    assert.equal(result.status, 1);
    assert.match(result.stderr, /missing Go runtime marker/);
    assert.throws(() => readFileSync(join(dir, "prebuilt", "manifest.json")), { code: "ENOENT" });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("installed launcher uses verified prebuilt and rejects corruption while honoring DMB_BIN", () => {
  const target = `${process.platform}-${process.arch}`;
  if (!Object.hasOwn(targets, target)) return;
  mkdirSync(temp, { recursive: true });
  const dir = mkdtempSync(join(temp, "launcher-"));
  try {
    mkdirSync(join(dir, "bin"), { recursive: true });
    for (const name of ["deepmodebot.mjs", "prebuilt.mjs", "go-source.mjs"]) copyFileSync(join(root, "bin", name), join(dir, "bin", name));
    const binary = join(dir, "prebuilt", target, targets[target]);
    mkdirSync(join(dir, "prebuilt", target), { recursive: true });
    copyFileSync(process.execPath, binary);
    const hash = createHash("sha256").update(readFileSync(binary)).digest("hex");
    writeFileSync(join(dir, "package.json"), JSON.stringify({ version: process.version }));
    const manifest = join(dir, "prebuilt", "manifest.json");
    writeFileSync(manifest, JSON.stringify({ version: process.version, runtime: "go", sha256: { [target]: hash } }));
    const env = { ...process.env };
    delete env.DMB_BIN;
    const run = () => spawnSync(process.execPath, [join(dir, "bin", "deepmodebot.mjs"), "--version"], { env, encoding: "utf8" });
    const impostor = run();
    assert.notEqual(impostor.status, 0);
    assert.match(impostor.stderr, /runtime mismatch/);
    const selected = dmbBin();
    const probe = spawnSync(selected, ["--runtime"], { encoding: "utf8" });
    const built = probe.stdout?.trim() === "deepmodebot-runtime:go" ? selected : sourceBinary(root);
    const { version } = JSON.parse(readFileSync(join(root, "package.json"), "utf8"));
    copyFileSync(join(root, "package.json"), join(dir, "package.json"));
    const staged = spawnSync(built, ["prebuilt", "stage-local", built], { cwd: dir, encoding: "utf8" });
    assert.equal(staged.status, 0, staged.stderr);
    assert.equal(run().stdout.trim(), version);
    writeFileSync(join(dir, "package.json"), JSON.stringify({ version: "1.2.3" }));
    const metadata = JSON.parse(readFileSync(manifest, "utf8"));
    writeFileSync(manifest, JSON.stringify({ ...metadata, version: "1.2.3" }));
    assert.match(run().stderr, /binary version mismatch/);
    writeFileSync(join(dir, "package.json"), JSON.stringify({ version: process.version }));
    writeFileSync(manifest, JSON.stringify({ version: process.version, runtime: "go", sha256: { [target]: "0".repeat(64) } }));
    const bad = run();
    assert.notEqual(bad.status, 0);
    assert.match(bad.stderr, /integrity/);
    env.DMB_BIN = process.execPath;
    assert.equal(run().stdout.trim(), process.version);
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5 });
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
    writeFileSync(manifest, JSON.stringify({ version: "1.2.3", runtime: "go", sha256: { [target]: hash } }));
    assert.equal(verifyPrebuilt(dir, target), binary);
    assert.equal(verifyPrebuilt(dir, "linux-arm64"), null);
    for (const runtime of [undefined, "rust", "blood"]) {
      writeFileSync(manifest, JSON.stringify({ version: "1.2.3", runtime, sha256: { [target]: hash } }));
      assert.throws(() => verifyPrebuilt(dir, target), /runtime mismatch/);
    }
    writeFileSync(manifest, JSON.stringify({ version: "1.2.4", runtime: "go", sha256: { [target]: hash } }));
    assert.throws(() => verifyPrebuilt(dir, target), /version mismatch/);
    writeFileSync(manifest, JSON.stringify({ version: "1.2.3", runtime: "go", sha256: { [target]: "0".repeat(64) } }));
    assert.throws(() => verifyPrebuilt(dir, target), /integrity/);
    rmSync(binary);
    assert.throws(() => verifyPrebuilt(dir, target));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("release staging preserves all target names and fails on missing, stale or changed artifacts", () => {
  mkdirSync(temp, { recursive: true });
  const dir = mkdtempSync(join(temp, "release-stage-"));
  try {
    const run = (...args) => spawnSync(dmbBin(), ["prebuilt", ...args], { cwd: dir, encoding: "utf8" });
    copyFileSync(join(root, "package.json"), join(dir, "package.json"));
    const manifest = join(dir, "prebuilt", "manifest.json");
    assert.notEqual(run("stage", "artifacts").status, 0);
    for (const [target, name] of Object.entries(targets)) {
      mkdirSync(join(dir, "artifacts", target), { recursive: true });
      writeFileSync(join(dir, "artifacts", target, name), target + "\0deepmodebot-runtime:go");
    }
    const mac = join(dir, "artifacts", "darwin-arm64", "dmb");
    writeFileSync(mac, "stale");
    assert.match(run("stage", "artifacts").stderr, /missing Go runtime marker/);
    assert.throws(() => readFileSync(manifest), { code: "ENOENT" });
    writeFileSync(mac, "mac\0deepmodebot-runtime:go");
    const result = run("stage", "artifacts");
    assert.equal(result.status, 0, result.stderr);
    assert.equal(run("verify").status, 0);
    assert.deepEqual(Object.keys(JSON.parse(readFileSync(manifest)).sha256).sort(), Object.keys(targets).sort());
    for (const [target, name] of Object.entries(targets)) {
      const dest = verifyPrebuilt(dir, target);
      assert.deepEqual(readFileSync(dest), readFileSync(join(dir, "artifacts", target, name)));
      writeFileSync(dest, "corrupt");
      assert.match(run("verify").stderr, /integrity/);
      copyFileSync(join(dir, "artifacts", target, name), dest);
    }
    writeFileSync(join(dir, "package.json"), JSON.stringify({ version: "0.0.1" }));
    assert.match(run("verify").stderr, /version mismatch/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
