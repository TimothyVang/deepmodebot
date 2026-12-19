import { spawnSync } from "node:child_process";
import { existsSync, readdirSync, statSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const nativeDir = join(repoRoot, "native");
const ext = process.platform === "win32" ? ".exe" : "";
const skippedDirs = new Set(["target", ".git", "node_modules"]);

let builtBinary = null;

function newestSourceMtime(dir) {
  let newest = 0;
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (!skippedDirs.has(entry.name)) newest = Math.max(newest, newestSourceMtime(join(dir, entry.name)));
    } else if (entry.isFile()) {
      newest = Math.max(newest, statSync(join(dir, entry.name)).mtimeMs);
    }
  }
  return newest;
}

function newestRepoInputMtime() {
  const pluginsDir = join(repoRoot, "plugins");
  const pkgJson = join(repoRoot, "package.json");
  return Math.max(
    newestSourceMtime(nativeDir),
    existsSync(pluginsDir) ? newestSourceMtime(pluginsDir) : 0,
    existsSync(pkgJson) ? statSync(pkgJson).mtimeMs : 0,
  );
}

function debugBinary() {
  const targetDir = process.env.CARGO_TARGET_DIR ? resolve(process.env.CARGO_TARGET_DIR) : join(nativeDir, "target");
  const binary = join(targetDir, "debug", `dmb${ext}`);
  if (existsSync(binary) && statSync(binary).mtimeMs >= newestRepoInputMtime()) return binary;
  const build = spawnSync("cargo", ["build", "--locked", "--manifest-path", join(nativeDir, "Cargo.toml"), "--bin", "dmb"], {
    stdio: ["ignore", 2, 2],
    windowsHide: true,
  });
  if (build.status !== 0 || !existsSync(binary)) throw new Error("debug dmb build failed");
  return binary;
}

export function dmbBin() {
  if (process.env.DMB_BIN) return process.env.DMB_BIN;
  builtBinary ??= debugBinary();
  return builtBinary;
}

export function testEnv() {
  return { ...process.env, DMB_BIN: dmbBin() };
}

export function envWithoutDmbBin() {
  const { DMB_BIN: _unused, ...rest } = process.env;
  return rest;
}
