import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { join, resolve } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { readConfig } from "../../plugins/deepmodebot/skills/statechart/scripts/frontends/config.ts";
import { readChecks, readSany, readSpec, initialOnlyProperties } from "../../plugins/deepmodebot/skills/statechart/scripts/frontends/spec.ts";
import { readMessages } from "../../plugins/deepmodebot/skills/statechart/scripts/frontends/messages.ts";
import { readVerdict } from "../../plugins/deepmodebot/skills/statechart/scripts/frontends/verdict.ts";
import { readTrace } from "../../plugins/deepmodebot/skills/statechart/scripts/frontends/trace.ts";
import { readMarks } from "../../plugins/deepmodebot/skills/statechart/scripts/frontends/marks.ts";
import { parseDot } from "../../plugins/deepmodebot/skills/statechart/scripts/frontends/dot.ts";
import { plainText } from "../../plugins/deepmodebot/skills/statechart/scripts/backends/plain-text.ts";
import { boundRun, chartRun, configText } from "../../plugins/deepmodebot/skills/statechart/scripts/backends/cfg.ts";

const corpus = fileURLToPath(new URL("../../plugins/deepmodebot/skills/statechart/scripts/test/corpus/", import.meta.url));
const binary = resolve(process.argv[2]);
test("Blood preflights the callback driver before invoking Java or loading user modules", () => {
  const dir = join(corpus, "Login");
  const spec = join(dir, "Login.tla");
  const cfg = join(dir, "Login.cfg");
  const run = (...args) => spawnSync(binary, ["statechart", "driver-args", ...args], {
    encoding: "utf8", timeout: 15000, env: { ...process.env, JAVA: "missing-java" },
  });
  const result = run("--view=labels=a.mjs", "--out", dir, "--out=new chart", "--", spec);
  assert.equal(result.status, 0, result.stderr);
  const plan = JSON.parse(result.stdout);
  assert.equal(plan.file, spec);
  assert.equal(plan.config, cfg);
  assert.equal(plan.view, "labels=a.mjs");
  assert.equal(plan.out, "new chart");
  assert.equal(plan.dest, resolve("new chart"));
  for (const [args, expected] of [
    [[spec, "--bogus"], /Unknown option '--bogus'[\s\S]*Usage:/],
    [[spec, "other.tla"], /Give one SPEC\.tla\.[\s\S]*Usage:/],
    [[spec, "--config=missing.cfg"], /Cannot find the TLC config missing\.cfg/],
    [[spec, "--out", cfg], /ENOTDIR: not a directory/],
    [[spec, "--out", dir], /is not empty/],
  ]) {
    const failure = run(...args);
    assert.equal(failure.status, 2);
    assert.match(failure.stderr, expected);
    assert.equal(failure.stdout, "");
  }
});

if (process.platform !== "win32") test("standard statechart launch reaches Blood without a script runtime", () => {
  const launcher = resolve(corpus, "../../statechart");
  const spec = join(corpus, "Login", "Login.tla");
  const config = join(corpus, "Login", "missing config.cfg");
  const result = spawnSync("/bin/sh", [launcher, spec, "--config", config], {
    encoding: "utf8", timeout: 30000, env: { ...process.env, PATH: "", DMB_BIN: binary },
  });
  assert.ifError(result.error);
  assert.equal(result.status, 2, result.stderr);
  assert.equal(result.stdout, "");
  assert.equal(result.stderr.trim(), "Cannot find the TLC config " + config + ". Pass --config FILE.");
  const view = join(corpus, "Login", "missing view.json");
  const custom = spawnSync("/bin/sh", [launcher, spec, "--view", view, "--config", config], {
    encoding: "utf8", timeout: 30000, env: { ...process.env, PATH: "", DMB_BIN: binary },
  });
  assert.ifError(custom.error);
  assert.equal(custom.status, 2, custom.stderr);
  assert.equal(custom.stdout, "");
  assert.equal(custom.stderr.trim(), "Cannot read statechart view " + view + ".");
  for (const args of [
    ["--view=" + view, "--config=" + config, "--", spec],
    ["--out", "dir=a", "--view", view, spec],
    [spec, "--config=" + config, "--view=" + view],
  ]) {
    const extended = spawnSync("/bin/sh", [launcher, ...args], {
      encoding: "utf8", timeout: 30000, env: { ...process.env, PATH: "", DMB_BIN: binary },
    });
    assert.ifError(extended.error);
    assert.equal(extended.status, 2, extended.stderr);
    assert.equal(extended.stdout, "");
    assert.equal(extended.stderr.trim(), "Cannot read statechart view " + view + ".");
  }
});

function run(op, input, ...args) {
  const p = spawnSync(binary, ["statechart", op, ...args], {
    input: typeof input === "string" ? input : JSON.stringify(input),
    encoding: "utf8", timeout: 30000, maxBuffer: 16 * 1024 * 1024, windowsHide: true,
  });
  assert.ifError(p.error);
  assert.equal(p.status, 0, op + " " + p.stderr);
  return JSON.parse(p.stdout);
}
const json = value => JSON.parse(JSON.stringify(value));

for (const name of readdirSync(corpus)) {
  test("statechart " + name, () => {
    const dir = join(corpus, name);
    const read = file => readFileSync(join(dir, file), "utf8");
    const file = name + ".cfg";
    const text = read(file);
    const config = readConfig({file, text});
    assert.deepEqual(run("config", text, file), config);
    const checks = readChecks({configFile:file, config});
    assert.deepEqual(run("checks", text, file), checks);
    const xml = read("sany.out");
    const sany = readSany(xml);
    const spec = readSpec({module:name, sany, checks});
    assert.deepEqual(run("prepare", {module:name, xml, checks}),
      {spec, bound:boundRun(name), initialOnly:[...initialOnlyProperties(sany,spec)]});
    const extra = ["INVARIANT ChartMark", "CONSTRAINT ChartBudget"];
    assert.equal(run("cfg", {sections:spec.written, extra}), configText(spec.written,extra));
    assert.equal(run("module", spec, "tag"), chartRun(spec,"tag"));
    if (existsSync(join(dir, "graph.dot"))) {
      const raw = read("graph.dot");
      const graph = parseDot(raw);
      assert.deepEqual(run("dot", raw), {states:Object.fromEntries(graph.states),stateOrder:[...graph.states.keys()],steps:graph.steps});
    }
    for (const log of readdirSync(dir).filter(f => /^(verdict-\d+|ChartRun)\.out$/.test(f))) {
      const raw = read(log);
      const messages = [...readMessages(raw)];
      assert.deepEqual(run("verdict",raw), json(readVerdict(messages)), log);
      assert.equal(run("plain",raw), [...plainText(messages)].join(""), log);
      assert.deepEqual(run("trace",raw), json(readTrace(messages)), log);
      const tag = raw.match(/"(chart-[0-9a-f]{32})"/)?.[1];
      if (tag) assert.deepEqual(run("marks",raw,tag), [...readMarks(messages,tag)], log);
    }
  });
}
