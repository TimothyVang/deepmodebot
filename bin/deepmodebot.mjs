#!/usr/bin/env node
import { spawnSync } from "node:child_process";
import { chmodSync, readFileSync, realpathSync, statSync } from "node:fs";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { binaryOverride, sourceBinary } from "./blood-source.mjs";
import { targets, probePrebuilt, verifyPrebuilt } from "./prebuilt.mjs";

const pkgRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");

function findBinary() {
  const override = binaryOverride();
  if (override) return override;
  const target = `${process.platform}-${process.arch}`;
  let dev = false;
  try { statSync(join(pkgRoot, ".git")); dev = true; } catch {}
  if (Object.hasOwn(targets, target) && !dev) {
    const binary = verifyPrebuilt(pkgRoot, target);
    if (process.platform !== "win32" && !(statSync(binary).mode & 0o100)) chmodSync(binary, statSync(binary).mode | 0o111);
    const version = JSON.parse(readFileSync(join(pkgRoot, "package.json"), "utf8")).version;
    probePrebuilt(binary, version);
    return binary;
  }
  return sourceBinary(pkgRoot);
}

function buildChildEnv(entry) {
  const stem = basename(process.argv[1] || "").replace(/\.(m?js|cmd|ps1|exe)$/i, "").toLowerCase();
  const effective = entry ? basename(fileURLToPath(entry), ".mjs") : (["deepmode", "dmb-studio", "dmb-gate", "dmb-net"].includes(stem) ? stem : null);
  const env = { ...process.env, DMB_PACKAGE_ROOT: pkgRoot, DMB_DEEPMODE_ROOT: process.env.DMB_DEEPMODE_ROOT || pkgRoot };
  if (effective) env.DMB_INVOKED_AS = effective;
  return env;
}

export function runCli(entry = null) {
  let bin;
  try { bin = findBinary(); } catch (error) {
    console.error(`deepmodebot: ${error.message}`);
    process.exit(1);
  }
  const res = spawnSync(bin, process.argv.slice(2), {
    stdio: "inherit", env: buildChildEnv(entry), windowsHide: false,
  });
  if (res.error) console.error(`deepmodebot: native binary \`${bin}\` failed to start (${res.error.message}).`);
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
