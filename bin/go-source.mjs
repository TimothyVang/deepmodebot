import { spawnSync } from "node:child_process";
import { lstatSync, readdirSync, statSync } from "node:fs";
import { join, resolve } from "node:path";

export const RUNTIME_MARKER = "deepmodebot-runtime:go";

export function binaryOverride() {
  if (!process.env.DMB_BIN) return null;
  const path = resolve(process.env.DMB_BIN);
  if (!statSync(path, { throwIfNoEntry: false })?.isFile()) throw new Error("DMB_BIN does not name a file");
  return path;
}

function runtime(binary) {
  const result = spawnSync(binary, ["--runtime"], { encoding: "utf8", windowsHide: true, timeout: 5000 });
  return result.status === 0 ? result.stdout.trim() : "";
}

// A folder's own time covers deleted and renamed files.
function newest(path) {
  const info = statSync(path);
  let modified = info.mtimeMs;
  if (!info.isDirectory()) return modified;
  for (const entry of readdirSync(path, { withFileTypes: true })) {
    if (entry.isDirectory() || entry.isFile() && entry.name.endsWith(".go") && !entry.name.endsWith("_test.go")) {
      modified = Math.max(modified, newest(join(path, entry.name)));
    }
  }
  return modified;
}

export function sourceBinary(root) {
  if (!statSync(join(root, "go.mod"), { throwIfNoEntry: false })?.isFile()) {
    throw new Error("Go source is unavailable for this platform");
  }
  const base = resolve(process.env.DMB_GO_TARGET_DIR || join(root, "native", "target", "go"));
  const target = join(base, "release");
  const windows = process.platform === "win32";
  const primary = join(target, windows ? "dmb.exe" : "dmb");
  const next = join(target, "next");
  // Runtime data is loaded from the package. Only Go sources are compiled.
  const modified = Math.max(...["go.mod", "go.sum", "cmd", "internal"].map(name => newest(join(root, name))));
  const candidates = windows ? [primary, join(next, "dmb.exe")] : [primary];
  for (const path of candidates) {
    if (path !== primary && !lstatSync(next, { throwIfNoEntry: false })?.isDirectory()) continue;
    const cached = lstatSync(path, { throwIfNoEntry: false });
    if (cached?.isFile() && cached.mtimeMs >= modified && runtime(path) === RUNTIME_MARKER) return path;
  }

  const env = { ...process.env, CGO_ENABLED: "0" };
  delete env.DMB_INVOKED_AS;
  const build = spawnSync("go", ["run", "-trimpath", "./cmd/dmb", "prebuilt", "cache", base], {
    cwd: root, env, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"], windowsHide: true,
  });
  if (build.error?.code === "ENOENT") throw new Error("Go is required on PATH to build from source, or set DMB_BIN");
  const binary = build.stdout?.trim();
  if (build.status !== 0 || !candidates.includes(binary) || runtime(binary) !== RUNTIME_MARKER) {
    throw new Error("Go source build failed or produced an invalid dmb executable");
  }
  return binary;
}
