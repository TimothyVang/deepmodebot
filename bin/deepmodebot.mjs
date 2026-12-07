#!/usr/bin/env node
// Thin npm-bin launcher for `npx deepmodebot`: delegates 100% of CLI execution to the native Rust `dmb` binary.
import { spawnSync } from "node:child_process";
import { readFileSync, realpathSync, statSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const pkgRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const ext = process.platform === "win32" ? ".exe" : "";

function isExistingFile(p) {
  if (!p) return false;
  try {
    return statSync(p).isFile();
  } catch {
    return false;
  }
}

function readExpectedVersions() {
  const versions = new Set();
  try {
    const pkg = JSON.parse(readFileSync(join(pkgRoot, "package.json"), "utf8"));
    if (typeof pkg.version === "string" && pkg.version.trim()) {
      versions.add(pkg.version.trim());
    }
  } catch {}
  try {
    const cargoToml = readFileSync(join(pkgRoot, "native", "Cargo.toml"), "utf8");
    const m = cargoToml.match(/\[workspace\.package\][\s\S]*?^version\s*=\s*"([^"]+)"/m);
    if (m && m[1]) versions.add(m[1].trim());
  } catch {}
  return versions;
}

function isGlobalBinaryFresh(cand, expectedVersions) {
  try {
    const candMtime = statSync(cand).mtimeMs;
    for (const rel of ["package.json", join("native", "Cargo.toml")]) {
      const p = join(pkgRoot, rel);
      if (isExistingFile(p) && statSync(p).mtimeMs > candMtime + 1000) {
        return false;
      }
    }
  } catch {
    return false;
  }
  if (expectedVersions.size === 0) return true;
  const probeEnv = { ...process.env };
  delete probeEnv.DMB_DEEPMODE_ROOT;
  const probe = spawnSync(cand, ["--version"], {
    cwd: tmpdir(),
    env: probeEnv,
    encoding: "utf8",
    timeout: 5000,
    windowsHide: true,
  });
  if (probe.status !== 0) return false;
  const reported = (probe.stdout || "").trim();
  return expectedVersions.has(reported);
}

function findRustBinary() {
  const envBin = process.env.DMB_BIN;
  if (isExistingFile(envBin)) return envBin;

  const localCandidates = [];
  if (process.env.CARGO_TARGET_DIR) {
    localCandidates.push(
      join(process.env.CARGO_TARGET_DIR, "release", `dmb${ext}`),
      join(process.env.CARGO_TARGET_DIR, "debug", `dmb${ext}`),
    );
  }
  localCandidates.push(
    join(pkgRoot, "native", "target", "release", `dmb${ext}`),
    join(pkgRoot, "native", "target", "debug", `dmb${ext}`),
  );
  for (const cand of localCandidates) {
    if (isExistingFile(cand)) return cand;
  }

  const globalCand = join(
    process.env.DEEPMODEBOT_HOME || join(homedir(), ".deepmodebot"),
    "bin",
    `dmb${ext}`,
  );
  const expectedVersions = readExpectedVersions();
  if (isExistingFile(globalCand) && isGlobalBinaryFresh(globalCand, expectedVersions)) {
    return globalCand;
  }

  const manifest = join(pkgRoot, "native", "Cargo.toml");
  if (isExistingFile(manifest)) {
    const build = spawnSync(
      "cargo",
      ["build", "--release", "--locked", "--manifest-path", manifest],
      { stdio: ["ignore", 2, 2], windowsHide: true },
    );
    const builtTarget = process.env.CARGO_TARGET_DIR
      ? join(process.env.CARGO_TARGET_DIR, "release", `dmb${ext}`)
      : join(pkgRoot, "native", "target", "release", `dmb${ext}`);
    if (build.status === 0 && isExistingFile(builtTarget)) return builtTarget;
  }
  if (isExistingFile(globalCand)) return globalCand;
  return `dmb${ext}`;
}

function resolveForwardArgs(prefix = null) {
  const userArgs = process.argv.slice(2);
  if (prefix) return [prefix, ...userArgs];
  const argv1 = process.argv[1] || "";
  const stem = basename(argv1).replace(/\.(m?js|cmd|ps1|exe)$/i, "").toLowerCase();
  if (stem === "dmb-gate") return ["gate", ...userArgs];
  if (stem === "dmb-net") return ["net", ...userArgs];
  if (stem === "dmb-studio") return ["studio", ...userArgs];
  return userArgs;
}

function buildChildEnv(invokedAs) {
  const argv1 = process.argv[1] || "";
  const stem = basename(argv1).replace(/\.(m?js|cmd|ps1|exe)$/i, "").toLowerCase();
  const effective = invokedAs || (stem === "deepmode" ? "deepmode" : null);
  const env = { ...process.env, DMB_DEEPMODE_ROOT: process.env.DMB_DEEPMODE_ROOT || pkgRoot };
  if (effective) env.DMB_INVOKED_AS = effective;
  return env;
}

export function runCli(prefix = null, invokedAs = null) {
  const bin = findRustBinary();
  const res = spawnSync(bin, resolveForwardArgs(prefix), {
    stdio: "inherit",
    env: buildChildEnv(invokedAs),
    windowsHide: false,
  });
  if (res.error) {
    console.error(
      `deepmodebot: native Rust binary \`${bin}\` failed to start (${res.error.message}). Run \`cargo build --release --locked --manifest-path native/Cargo.toml\`.`,
    );
    process.exit(1);
  }
  process.exit(res.status ?? 1);
}

function isDirectEntry(metaUrl) {
  const entry = process.argv[1];
  if (!entry) return false;
  const norm = (p) => {
    let r = resolve(p);
    try {
      r = realpathSync(r);
    } catch {}
    return process.platform === "win32" ? r.toLowerCase() : r;
  };
  return norm(entry) === norm(fileURLToPath(metaUrl));
}

if (isDirectEntry(import.meta.url)) {
  runCli();
}
