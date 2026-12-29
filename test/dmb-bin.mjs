import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { binaryOverride, sourceBinary } from "../bin/blood-source.mjs";

const repoRoot = resolve(fileURLToPath(import.meta.url), "../..");
let builtBinary;

export function dmbBin() {
  return binaryOverride() ?? (builtBinary ??= sourceBinary(repoRoot));
}

export function testEnv() {
  return { ...process.env, DMB_PACKAGE_ROOT: repoRoot, DMB_BIN: dmbBin() };
}

export function envWithoutDmbBin() {
  const { DMB_BIN: _unused, ...rest } = process.env;
  return rest;
}
