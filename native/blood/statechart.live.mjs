import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync } from "node:fs";
import { join, resolve } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";

const scripts = fileURLToPath(new URL("../../plugins/deepmodebot/skills/statechart/scripts/", import.meta.url));
const corpus = join(scripts, "test", "corpus");
const scratch = resolve(scripts, "../../../../../.scratch/statechart");
mkdirSync(scratch, { recursive: true });
const tmp = mkdtempSync(join(scratch, "live-"));
const read = file => readFileSync(file, "utf8").replaceAll("\r\n", "\n");
const env = { ...process.env, DMB_BIN: resolve(process.argv[2]), TMP: tmp, TEMP: tmp, TMPDIR: tmp };
assert.ok(env.TLA2TOOLS, "Set TLA2TOOLS to the pinned tla2tools.jar");
env.TLA2TOOLS = resolve(env.TLA2TOOLS);
console.log(tmp);
await test("Blood statechart with live TLC", { concurrency: 3 }, async t => {
  await Promise.all(readdirSync(corpus).map(name => t.test(name, async () => {
    const dir = join(corpus, name);
    const out = join(tmp, name);
    const view = join(dir, "view.mjs");
    const nativeView = join(dir, "view.json");
    assert.equal(existsSync(nativeView), existsSync(view), name);
    const args = [join(scripts, "statechart.ts"), join(dir, name + ".tla"),
      ...(existsSync(view) ? ["--view", view] : []), "--out", out];
    const first = join(dir, "verdict-1.exit");
    const status = existsSync(first) ? Number(read(first)) : 0;
    const result = await promisify(execFile)(process.execPath, args, {
      env, windowsHide: true, timeout: 180000,
    }).catch(error => error);
    assert.equal(result.stderr, "");
    assert.equal(result.code ?? 0, status === 0 ? 0 : [11, 12, 13].includes(status) ? 1 : 2);
    for (const file of ["report.md", "chart.mmd"])
      assert.equal(read(join(out, file)), read(join(dir, file)));
    if (existsSync(nativeView)) {
      const folder = join(tmp, name + "-blood");
      const native = await promisify(execFile)(env.DMB_BIN, [
        "statechart", join(dir, name + ".tla"), "--view", nativeView, "--out", folder,
      ], { env, windowsHide: true, timeout: 180000 }).catch(error => error);
      assert.equal(native.stderr, "");
      assert.equal(native.code ?? 0, result.code ?? 0);
      for (const file of ["report.md", "chart.mmd"])
        assert.equal(read(join(folder, file)), read(join(dir, file)));
    }
  })));
});
