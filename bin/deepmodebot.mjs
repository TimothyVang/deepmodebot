#!/usr/bin/env node
import { spawnSync } from "node:child_process";
import { chmodSync, readdirSync, readFileSync, realpathSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { targets, verifyPrebuilt } from "./prebuilt.mjs";

const pkgRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const ext = process.platform === "win32" ? ".exe" : "";

function isExistingFile(path) {
  try { return !!path && statSync(path).isFile(); } catch { return false; }
}

function existsSyncSafe(path) {
  try { return !!path && statSync(path).isDirectory(); } catch { return false; }
}

const skippedNativeDirs = new Set(["target", ".git", "node_modules"]);
function newestSourceMtime(dir) {
  let newest = 0;
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (!skippedNativeDirs.has(entry.name)) newest = Math.max(newest, newestSourceMtime(join(dir, entry.name)));
    } else if (entry.isFile()) {
      newest = Math.max(newest, statSync(join(dir, entry.name)).mtimeMs);
    }
  }
  return newest;
}

function newestRepoInputMtime(nativeDir) {
  const pluginsDir = join(pkgRoot, "plugins");
  const pkgJson = join(pkgRoot, "package.json");
  return Math.max(
    newestSourceMtime(nativeDir),
    existsSyncSafe(pluginsDir) ? newestSourceMtime(pluginsDir) : 0,
    isExistingFile(pkgJson) ? statSync(pkgJson).mtimeMs : 0,
  );
}

function resolveDevBinary() {
  const nativeDir = join(pkgRoot, "native");
  const manifest = join(nativeDir, "Cargo.toml");
  if (!isExistingFile(manifest)) throw new Error("native source is unavailable for this platform");
  const built = join(process.env.CARGO_TARGET_DIR || join(nativeDir, "target"), "release", `dmb${ext}`);
  if (isExistingFile(built) && statSync(built).mtimeMs >= newestRepoInputMtime(nativeDir)) return built;
  const build = spawnSync("cargo", ["build", "--release", "--locked", "--manifest-path", manifest, "--bin", "dmb"],
    { stdio: ["ignore", 2, 2], windowsHide: true });
  if (build.status !== 0 || !isExistingFile(built)) throw new Error("native source build failed");
  return built;
}

function findRustBinary() {
  if (process.env.DMB_BIN) {
    if (!isExistingFile(process.env.DMB_BIN)) throw new Error("DMB_BIN does not name a file");
    return process.env.DMB_BIN;
  }
  const target = `${process.platform}-${process.arch}`;
  let dev = false;
  try { statSync(join(pkgRoot, ".git")); dev = true; } catch {}
  if (Object.hasOwn(targets, target) && !dev) {
    const binary = verifyPrebuilt(pkgRoot, target);
    if (process.platform !== "win32" && !(statSync(binary).mode & 0o100)) chmodSync(binary, statSync(binary).mode | 0o111);
    const version = JSON.parse(readFileSync(join(pkgRoot, "package.json"), "utf8")).version;
    const probe = spawnSync(binary, ["--version"], { cwd: tmpdir(), encoding: "utf8", timeout: 5000, windowsHide: true });
    if (probe.status !== 0 || probe.stdout.trim() !== version) throw new Error("prebuilt binary version mismatch");
    return binary;
  }
  return resolveDevBinary();
}

function resolveForwardArgs(prefix = null) {
  const userArgs = process.argv.slice(2);
  if (prefix) return [prefix, ...userArgs];
  const stem = basename(process.argv[1] || "").replace(/\.(m?js|cmd|ps1|exe)$/i, "").toLowerCase();
  if (stem === "dmb-gate") return ["gate", ...userArgs];
  if (stem === "dmb-net") return ["net", ...userArgs];
  if (stem === "dmb-studio") return ["studio", ...userArgs];
  return userArgs;
}

function buildChildEnv(invokedAs) {
  const stem = basename(process.argv[1] || "").replace(/\.(m?js|cmd|ps1|exe)$/i, "").toLowerCase();
  const effective = invokedAs || (stem === "deepmode" ? "deepmode" : null);
  const env = { ...process.env, DMB_DEEPMODE_ROOT: process.env.DMB_DEEPMODE_ROOT || pkgRoot };
  if (effective) env.DMB_INVOKED_AS = effective;
  return env;
}

export function runCli(prefix = null, invokedAs = null) {
  let bin;
  try { bin = findRustBinary(); } catch (error) {
    console.error(`deepmodebot: ${error.message}`);
    process.exit(1);
  }
  const res = spawnSync(bin, resolveForwardArgs(prefix), {
    stdio: "inherit", env: buildChildEnv(invokedAs), windowsHide: false,
  });
  if (res.error) console.error(`deepmodebot: native Rust binary \`${bin}\` failed to start (${res.error.message}).`);
  process.exit(res.status ?? 1);
}

function isDirectEntry(metaUrl) {
  const entry = process.argv[1];
  if (!entry) return false;
  const norm = (p) => {
    let r = resolve(p);
    try { r = realpathSync(r); } catch {}
    return process.platform === "win32" ? r.toLowerCase() : r;
  };
  return norm(entry) === norm(fileURLToPath(metaUrl));
}

if (isDirectEntry(import.meta.url)) runCli();
