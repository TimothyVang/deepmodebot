import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { copyFileSync, existsSync, mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

export const targets = { "win32-x64": "dmb.exe", "linux-x64": "dmb", "darwin-arm64": "dmb" };
export const packageRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const digest = (path) => createHash("sha256").update(readFileSync(path)).digest("hex");

export function verifyPrebuilt(root, target = `${process.platform}-${process.arch}`) {
  if (!Object.hasOwn(targets, target)) return null;
  const version = JSON.parse(readFileSync(join(root, "package.json"), "utf8")).version;
  const manifest = JSON.parse(readFileSync(join(root, "prebuilt", "manifest.json"), "utf8"));
  if (manifest.version !== version) throw new Error("prebuilt manifest version mismatch");
  const path = join(root, "prebuilt", target, targets[target]);
  const hash = manifest.sha256?.[target];
  if (typeof hash !== "string" || !/^[a-f0-9]{64}$/.test(hash) || !statSync(path).isFile() || digest(path) !== hash) {
    throw new Error(`prebuilt integrity check failed for ${target}`);
  }
  return path;
}

function stage(root, sources, local = false) {
  const version = JSON.parse(readFileSync(join(root, "package.json"), "utf8")).version;
  const sha256 = {};
  for (const [target, name] of Object.entries(targets)) {
    if (local && target !== `${process.platform}-${process.arch}`) continue;
    const source = local ? sources : join(sources, target, name);
    if (!existsSync(source) || !statSync(source).isFile()) throw new Error(`missing ${source}`);
    if (local) {
      const versionProbe = spawnSync(source, ["--version"], { encoding: "utf8", windowsHide: true, timeout: 5000 });
      if (versionProbe.status !== 0 || versionProbe.stdout.trim() !== version) throw new Error("local binary version mismatch");
    }
    const dir = join(root, "prebuilt", target);
    mkdirSync(dir, { recursive: true });
    const dest = join(dir, name);
    if (resolve(source) !== resolve(dest)) copyFileSync(source, dest);
    sha256[target] = digest(dest);
  }
  if (!Object.keys(sha256).length) throw new Error("unsupported local platform");
  writeFileSync(join(root, "prebuilt", "manifest.json"), `${JSON.stringify({ version, sha256 }, null, 2)}\n`);
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const [command, arg, ...extra] = process.argv.slice(2);
    if (extra.length || (["stage", "stage-local"].includes(command) && !arg) || (command === "verify" && arg) || !["stage", "stage-local", "verify"].includes(command)) throw new Error("usage: node bin/prebuilt.mjs stage <artifact-directory> | stage-local <executable> | verify");
    if (command === "stage-local") stage(packageRoot, resolve(arg), true);
    else if (command === "stage") stage(packageRoot, resolve(arg));
    else for (const target of Object.keys(targets)) verifyPrebuilt(packageRoot, target);
  } catch (error) {
    console.error(`deepmodebot: ${error.message}`);
    process.exitCode = 1;
  }
}
