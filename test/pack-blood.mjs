import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join, relative, resolve } from "node:path";
import { packageRoot, targets, verifyPrebuilt } from "../bin/prebuilt.mjs";
import { dmbBin, envWithoutDmbBin } from "./dmb-bin.mjs";

const npm = process.env.npm_execpath;
assert.ok(npm, "Run with npm run test:package");
const args = process.argv.slice(2);
const keep = args.at(-1) === "--keep";
if (keep) args.pop();
const [input] = args;
const staged = input === "--staged";
assert.ok(args.length <= 1 && (staged || !input?.startsWith("-")),
  "Usage: npm run test:package -- [--staged | executable] [--keep]");
const scratch = join(packageRoot, ".scratch");
mkdirSync(scratch, { recursive: true });
const temp = mkdtempSync(join(scratch, "npm-blood-"));
const env = envWithoutDmbBin();
env.npm_config_offline = "true";
env.npm_config_update_notifier = "false";
delete env.DMB_PACKAGE_ROOT;
delete env.DMB_DEEPMODE_ROOT;
delete env.DMB_INVOKED_AS;
const node = (cwd, ...args) => execFileSync(process.execPath, args, {
  cwd, env, encoding: "utf8", windowsHide: true, timeout: 120000, maxBuffer: 16 * 1024 * 1024,
}).trim();

try {
  const binary = input && !staged ? resolve(input) : dmbBin();
  const output = join(temp, "archive");
  const command = ["prebuilt", "pack", output];
  if (staged) command.push("--staged");
  const pack = JSON.parse(execFileSync(binary, command, {
    cwd: packageRoot, env, encoding: "utf8", windowsHide: true, timeout: 300000, maxBuffer: 16 * 1024 * 1024,
  }));
  assert.deepEqual(readdirSync(output), [pack.filename]);
  const forbidden = /(?:\.py[ciwz]?|\.ipynb|\.rs|(?:^|\/)(?:cargo\.(toml|lock)|rust-toolchain(\.toml)?|pyproject\.toml|requirements[^/]*\.txt|Pipfile(?:\.lock)?|uv\.lock|poetry\.lock))$/i;
  assert.deepEqual(pack.files.map(file => file.path).filter(path => forbidden.test(path)), [], "Rust or Python file in release");
  for (const file of ["main.blood", "package.blood"]) {
    assert.ok(pack.files.some(item => item.path === "native/data/regression/" + file), "missing regression " + file);
  }
  const prefix = join(temp, "consumer");
  mkdirSync(prefix);
  const archive = join(output, pack.filename);
  node(prefix, npm, "install", "--prefix", prefix, "--offline", "--no-audit", "--no-fund",
    "--ignore-scripts", "--no-save", archive);
  const installed = join(prefix, "node_modules", "deepmodebot");
  const metadata = JSON.parse(readFileSync(join(installed, "package.json"), "utf8"));
  assert.deepEqual(Object.keys(metadata.bin).sort(), ["deepmode", "deepmodebot", "dmb", "dmb-gate", "dmb-net", "dmb-studio"]);
  const target = `${process.platform}-${process.arch}`;
  for (const platform of staged ? Object.keys(targets) : [target]) {
    assert.ok(verifyPrebuilt(installed, platform));
  }
  for (const dir of ["blood", "data"]) {
    const original = join(packageRoot, "native", dir);
    for (const entry of readdirSync(original, { recursive: dir === "data", withFileTypes: true })) {
      if (entry.isDirectory()) continue;
      const file = relative(original, join(entry.parentPath, entry.name));
      if (dir === "blood" && !file.endsWith(".blood")) continue;
      assert.ok(readFileSync(join(installed, "native", dir, file)).equals(readFileSync(join(original, file))), file);
    }
  }
  for (const path of ["native/Cargo.toml", "native/Cargo.lock", "native/crates", "native/dmb-gate", "native/target", ".git"]) {
    assert.ok(!existsSync(join(installed, path)), path);
  }
  function invoke(name, args, input) {
    const shim = join("node_modules", ".bin", name);
    const options = { cwd: prefix, env, input, encoding: "utf8", windowsHide: true, timeout: 30000 };
    return (process.platform === "win32"
      ? execFileSync("cmd.exe", ["/d", "/c", shim + ".cmd", ...args], options)
      : execFileSync(join(prefix, shim), args, options)).trim();
  }
  const run = (name, ...args) => invoke(name, args);
  for (const name of Object.keys(metadata.bin)) assert.equal(run(name, "--runtime"), "deepmodebot-runtime:blood", name);
  // Use the extracted executable, without npm, a compiler, or a harness on PATH.
  const home = join(temp, "native home");
  const nativeEnv = { ...env, DEEPMODEBOT_HOME: home };
  for (const key of Object.keys(nativeEnv)) if (key.toLowerCase() === "path") delete nativeEnv[key];
  nativeEnv.PATH = join(home, "bin");
  const options = { cwd: prefix, env: nativeEnv, encoding: "utf8", windowsHide: true, timeout: 60000 };
  const executable = verifyPrebuilt(installed, target);
  const manifest = join(installed, "prebuilt", "manifest.json");
  const original = readFileSync(manifest);
  const invalid = JSON.parse(original);
  invalid.sha256[target] = "0".repeat(64);
  writeFileSync(manifest, JSON.stringify(invalid));
  const refused = spawnSync(executable, ["build-native", "--prebuilt"], options);
  assert.equal(refused.status, 1, refused.stderr);
  assert.match(refused.stderr, /integrity check failed/);
  assert.ok(!existsSync(join(home, "bin")));
  assert.ok(!existsSync(join(home, "state.json")));
  writeFileSync(manifest, original);
  execFileSync(executable, ["build-native", "--prebuilt"], options);
  const native = (name, ...args) => execFileSync(join(home, "bin", name + (process.platform === "win32" ? ".exe" : "")), args, options).trim();
  for (const name of Object.keys(metadata.bin)) {
    assert.equal(native(name, "--runtime"), "deepmodebot-runtime:blood");
    assert.equal(native(name, "--help"), run(name, "--help"), name);
  }
  assert.equal(native("dmb-studio", "--version"), "dmb-studio " + metadata.version);
  assert.equal(JSON.parse(native("dmb-gate", "guardrails", "list", "--json")).rules.length, 100);
  const adapter = readFileSync(join(installed, "native/blood/relay_adapter.blood"), "utf8").trim();
  assert.equal(native("dmb", "relay", "--adapter-source"), adapter);
  assert.equal(run("dmb", "relay", "--adapter-source"), adapter);
  assert.ok(!existsSync(join(installed, "plugins/deepmodebot/skills/app-automation-relay/assets/relay_server.ts")));
  const state = JSON.parse(readFileSync(join(home, "state.json"), "utf8"));
  assert.equal(state.executableSha256, JSON.parse(original).sha256[target]);
  assert.equal(state.version, metadata.version);
  assert.deepEqual(state.clients, []);
  assert.equal(run("dmb", "--version"), metadata.version);
  assert.equal(JSON.parse(run("dmb-gate", "guardrails", "list", "--json")).rules.length, 100);
  const skill = join(installed, "plugins/deepmodebot/skills/statechart/scripts");
  assert.ok(existsSync(join(skill, "blood.ts")));
  const cfg = readFileSync(join(skill, "test/corpus/Counter/Counter.cfg"));
  const parsed = JSON.parse(invoke("dmb", ["statechart", "config"], cfg));
  assert.deepEqual(parsed.properties, ["Low", "StaysSmall"]);
  assert.equal(parsed.checkDeadlock, false);
  const [major, minor] = process.versions.node.split(".").map(Number);
  if (major >= 24 || (major === 23 && minor >= 6) || (major === 22 && minor >= 18)) {
    const options = { cwd: prefix, env, encoding: "utf8", windowsHide: true, timeout: 60000 };
    const entry = join(skill, "statechart.mjs");
    const args = ["--disable-warning=ExperimentalWarning", entry];
    const missing = spawnSync(process.execPath, [...args, "Missing.tla"], options);
    assert.equal(missing.status, 2, missing.stderr);
    assert.match(missing.stderr, /Cannot find the TLC config Missing\.cfg/);
    if (env.TLA2TOOLS) {
      const model = join(skill, "test/corpus/LoginParallel");
      for (const view of ["view.mjs", "view.json"]) {
        const out = join(prefix, "chart-" + view);
        const live = spawnSync(process.execPath, [...args, join(model, "LoginParallel.tla"),
          "--view=" + join(model, view), "--out", out], options);
        const status = Number(readFileSync(join(model, "verdict-1.exit"), "utf8"));
        assert.equal(live.status, status === 0 ? 0 : 1, live.stderr);
        for (const file of ["chart.mmd", "report.md"]) {
          const read = dir => readFileSync(join(dir, file), "utf8").replaceAll("\r\n", "\n");
          assert.equal(read(out), read(model));
        }
      }
    }
  }
  console.log(`Verified ${pack.filename} on ${target} with six CLI aliases, the rule catalog and statechart parser`);
  if (keep) {
    const output = join(scratch, "deepmodebot-release.tgz");
    renameSync(archive, output);
    console.log(`Saved verified archive to ${output}`);
  }
} finally {
  rmSync(temp, { recursive: true, force: true, maxRetries: 5 });
}
