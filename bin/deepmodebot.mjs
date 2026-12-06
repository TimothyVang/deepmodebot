#!/usr/bin/env node
// Thin npm-bin launcher for `npx deepmodebot`: delegates 100% of CLI execution to the native Rust `dmb` binary.
import { spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const pkgRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const ext = process.platform === "win32" ? ".exe" : "";

function findRustBinary() {
  const candidates = [
    join(pkgRoot, "native", "target", "release", `dmb${ext}`),
    join(pkgRoot, "native", "target", "debug", `dmb${ext}`),
    join(process.env.DEEPMODEBOT_HOME || join(homedir(), ".deepmodebot"), "bin", `dmb${ext}`),
  ];
  for (const cand of candidates) {
    if (existsSync(cand)) return cand;
  }
  const manifest = join(pkgRoot, "native", "Cargo.toml");
  if (existsSync(manifest)) {
    const build = spawnSync("cargo", ["build", "--release", "--manifest-path", manifest], {
      stdio: "inherit",
      windowsHide: true,
    });
    if (build.status === 0 && existsSync(candidates[0])) return candidates[0];
  }
  return `dmb${ext}`;
}

const bin = findRustBinary();
const res = spawnSync(bin, process.argv.slice(2), {
  stdio: "inherit",
  env: { ...process.env, DMB_DEEPMODE_ROOT: pkgRoot },
  windowsHide: false,
});
if (res.error) {
  console.error(`deepmodebot: native Rust binary \`${bin}\` failed to start (${res.error.message}). Run \`cargo build --release --manifest-path native/Cargo.toml\`.`);
  process.exit(1);
}
process.exit(res.status ?? 1);
