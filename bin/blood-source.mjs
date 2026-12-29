import { spawnSync } from "node:child_process";
import { lstatSync, readdirSync, statSync } from "node:fs";
import { join, resolve } from "node:path";

export const BLOOD_VERSION = "0.0.24";

export function binaryOverride() {
  if (!process.env.DMB_BIN) return null;
  const path = resolve(process.env.DMB_BIN);
  if (!statSync(path, { throwIfNoEntry: false })?.isFile()) throw new Error("DMB_BIN does not name a file");
  return path;
}

function probe(command, flag) {
  const result = spawnSync(command, [flag], { encoding: "utf8", windowsHide: true, timeout: 5000 });
  return result.status === 0 ? result.stdout.trim() : "";
}

export function sourceBinary(root) {
  const source = join(root, "native", "blood");
  if (!statSync(join(source, "package.blood"), { throwIfNoEntry: false })?.isFile()) {
    throw new Error("Blood source is unavailable for this platform");
  }
  const base = resolve(process.env.DMB_BLOOD_TARGET_DIR || join(root, "native", "target", "blood"));
  const target = join(base, "release");
  const windows = process.platform === "win32";
  const primary = join(target, windows ? "dmb.exe" : "dmb");
  const alternate = windows ? join(target, "dmb-next.exe") : null;
  // Runtime data is loaded from the package. Only Blood sources are compiled.
  let modified = statSync(source).mtimeMs;
  for (const entry of readdirSync(source, { withFileTypes: true })) {
    if (entry.isFile() && entry.name.endsWith(".blood")) {
      modified = Math.max(modified, statSync(join(source, entry.name)).mtimeMs);
    }
  }
  const candidates = windows ? [primary, alternate] : [primary];
  for (const path of candidates) {
    const cached = lstatSync(path, { throwIfNoEntry: false });
    if (cached?.isFile() && cached.mtimeMs >= modified && probe(path, "--runtime") === "deepmodebot-runtime:blood") return path;
  }

  if (probe("blood", "--version").split(/\s+/, 2).join(" ") !== `blood ${BLOOD_VERSION}`) {
    throw new Error(`Blood ${BLOOD_VERSION} is required on PATH to build from source, or set DMB_BIN`);
  }
  const env = { ...process.env };
  delete env.DMB_INVOKED_AS;
  const build = spawnSync("blood", ["run", "dmb.main", "--", "prebuilt", "cache", base], {
    cwd: source, env, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"], windowsHide: true,
  });
  const binary = build.stdout?.trim();
  if (build.status !== 0 || !candidates.includes(binary) || probe(binary, "--runtime") !== "deepmodebot-runtime:blood") {
    throw new Error("Blood source build failed or produced an invalid dmb executable");
  }
  return binary;
}
