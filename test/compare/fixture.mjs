import {execFileSync} from "node:child_process";
import {copyFileSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readlinkSync, rmSync, symlinkSync, unlinkSync} from "node:fs";
import {join} from "node:path";
import {fileURLToPath} from "node:url";

// Killed runs cannot clean up, so each suite removes its own folders once they are a day old.
export function testFolder(scratch, prefix) {
  mkdirSync(scratch, {recursive:true});
  const expired = Date.now() - 24 * 60 * 60 * 1000;
  for (const entry of readdirSync(scratch, {withFileTypes:true})) {
    if (!entry.isDirectory() || !entry.name.startsWith(prefix)) continue;
    if (!/^[A-Za-z0-9]{6}$/.test(entry.name.slice(prefix.length))) continue;
    const path = join(scratch, entry.name);
    try {
      if (lstatSync(path).mtimeMs < expired) rmSync(path, {recursive:true, force:true});
    } catch (error) {
      console.warn(`Could not remove abandoned test folder ${path}: ${error.code}`);
    }
  }
  return mkdtempSync(join(scratch, prefix));
}

// CI shares one build. Individual suites build once in an isolated directory.
let image = process.env.DMB_TEST_FIXTURE_BIN;
export function installFixture(target) {
  if (!image) {
    const scratch = fileURLToPath(new URL("../../.scratch/", import.meta.url));
    const dir = testFolder(scratch, "fixture-build-");
    process.on("exit", () => rmSync(dir, {recursive:true, force:true}));
    const output = join(dir, process.platform === "win32" ? "fixture.exe" : "fixture");
    execFileSync("go", ["build", "-o", output, "./test/fixtures"], {
      cwd:new URL("../../", import.meta.url),
      env:{...process.env, TMP:dir, TEMP:dir, TMPDIR:dir},
      stdio:"inherit", windowsHide:true,
    });
    image = output;
  }
  copyFileSync(image, target);
}

// A command may exit without reading stdin. Its exit status and output are still complete then.
export function assertSpawned({error, status}) {
  if (error && !(error.code === "EPIPE" && status !== null)) throw error;
}

// The isolated PATH needs these host tools only for the life of this suite.
export function linkFixtureTool(source, target) {
  symlinkSync(source, target);
  process.on("exit", () => {
    try {
      if (readlinkSync(target) === source) unlinkSync(target);
    } catch (error) {
      if (error.code !== "ENOENT" && error.code !== "EINVAL") throw error;
    }
  });
}
