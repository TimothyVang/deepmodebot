import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFileSync, statSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { tmpdir } from "node:os";
import { fileURLToPath } from "node:url";

export const targets = { "win32-x64": "dmb.exe", "linux-x64": "dmb", "darwin-arm64": "dmb" };
export const packageRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const digest = (path) => createHash("sha256").update(readFileSync(path)).digest("hex");

export function verifyPrebuilt(root, target = `${process.platform}-${process.arch}`) {
  if (!Object.hasOwn(targets, target)) return null;
  const version = JSON.parse(readFileSync(join(root, "package.json"), "utf8")).version;
  const manifest = JSON.parse(readFileSync(join(root, "prebuilt", "manifest.json"), "utf8"));
  if (manifest.version !== version) throw new Error("prebuilt manifest version mismatch");
  if (manifest.runtime !== "blood") throw new Error("prebuilt runtime mismatch");
  const path = join(root, "prebuilt", target, targets[target]);
  const hash = manifest.sha256?.[target];
  if (typeof hash !== "string" || !/^[a-f0-9]{64}$/.test(hash) || !statSync(path).isFile() || digest(path) !== hash) {
    throw new Error(`prebuilt integrity check failed for ${target}`);
  }
  return path;
}

const marker = "deepmodebot-runtime:blood";

export function probePrebuilt(binary, version) {
  for (const [flag, expected] of [["runtime", marker], ["version", version]]) {
    const probe = spawnSync(binary, [`--${flag}`], {
      cwd: tmpdir(), encoding: "utf8", windowsHide: true, timeout: 5000,
    });
    if (probe.status !== 0 || probe.stdout.trim() !== expected) {
      throw new Error(`prebuilt binary ${flag} mismatch`);
    }
  }
}
