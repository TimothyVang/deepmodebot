import {execFileSync} from "node:child_process";
import {copyFileSync, mkdirSync, mkdtempSync, readlinkSync, rmSync, symlinkSync, unlinkSync} from "node:fs";
import {join} from "node:path";
import {fileURLToPath} from "node:url";

// CI shares one build. Individual suites build once in an isolated directory.
let image = process.env.DMB_TEST_FIXTURE_BIN;
export function installFixture(target) {
  if (!image) {
    const scratch = fileURLToPath(new URL("../../.scratch/", import.meta.url));
    mkdirSync(scratch, {recursive:true});
    const dir = mkdtempSync(join(scratch, "fixture-build-"));
    process.on("exit", () => rmSync(dir, {recursive:true, force:true}));
    const output = join(dir, process.platform === "win32" ? "fixture.exe" : "fixture");
    execFileSync("blood", ["build", "-o", output], {
      cwd:new URL("../../test/fixtures/", import.meta.url),
      env:{...process.env, TMP:dir, TEMP:dir, TMPDIR:dir},
      stdio:"inherit", windowsHide:true,
    });
    image = output;
  }
  copyFileSync(image, target);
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
