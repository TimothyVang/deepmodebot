// TLA2TOOLS=/path/to/tla2tools.jar node test/compare/statechart.native.mjs /path/to/dmb
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";

assert.ok(process.argv[2], "Supply the Blood dmb executable");
assert.ok(process.env.TLA2TOOLS, "Set TLA2TOOLS to the pinned tla2tools.jar");
const exe = resolve(process.argv[2]);
const jar = resolve(process.env.TLA2TOOLS);
assert.ok(statSync(jar).isFile(), jar);
const repo = fileURLToPath(new URL("../../", import.meta.url));
const corpus = join(repo, "plugins/deepmodebot/skills/statechart/scripts/test/corpus");
const scratch = join(repo, ".scratch/statechart");
mkdirSync(scratch, { recursive: true });
const tmp = mkdtempSync(join(scratch, "native check-"));
after(() => rmSync(tmp, { recursive: true, force: true, maxRetries: 5 }));
const env = { ...process.env, TLA2TOOLS: jar, TMP: tmp, TEMP: tmp, TMPDIR: tmp };

// Copy only the model and config. No recorded TLC output or graph is available
// in the working directory, and local module imports must still resolve.
function model(name) {
  const src = join(corpus, name);
  const dest = join(tmp, name);
  mkdirSync(dest);
  for (const file of readdirSync(src)) {
    if (/\.(tla|cfg)$/.test(file)) copyFileSync(join(src, file), join(dest, file));
  }
  return join(name, name + ".tla");
}

function invoke(args, status) {
  const result = spawnSync(exe, ["statechart", "check", ...args], {
    cwd: tmp, env, encoding: "utf8", timeout: 180000, windowsHide: true, maxBuffer: 16 * 1024 * 1024,
  });
  assert.ifError(result.error);
  assert.equal(result.status, status, result.stderr || result.stdout.slice(0, 1000));
  if (status === 2) {
    assert.equal(result.stdout.trim(), "");
    return result.stderr;
  }
  assert.equal(result.stderr, "");
  const value = JSON.parse(result.stdout);
  assert.equal(value.exit, status);
  assert.ok(Array.isArray(value.outputs) && value.outputs.length > 0);
  for (const log of value.outputs) assert.match(log, /@!@!@STARTMSG \d+:\d+ @!@!@/);
  const { states, stateOrder, steps } = value.graph;
  assert.deepEqual([...stateOrder].sort(), Object.keys(states).sort());
  for (const step of steps) {
    assert.ok(Object.hasOwn(states, step.from));
    assert.ok(Object.hasOwn(states, step.to));
  }
  for (const { rule, outcome } of [...value.rules, ...value.properties]) {
    if (outcome !== "broken") continue;
    const key = JSON.stringify([rule.kind, rule.name]);
    const run = value.runs[key];
    assert.ok(Number.isInteger(run) && run >= 0 && run < value.outputs.length, key);
  }
  return value;
}

test("default config preserves initial-only properties and the reachable graph", () => {
  const result = invoke([model("Counter")], 0);
  assert.equal(result.spec.module, "Counter");
  assert.deepEqual(result.spec.variables, ["x"]);
  assert.deepEqual(result.states, { distinct: 4, initial: 1, complete: true, cut: false });
  assert.deepEqual(result.rules, []);
  assert.deepEqual(result.properties.map(p => [p.rule.name, p.outcome, p.initialOnly]),
    [["Low", "holds", true], ["StaysSmall", "holds", false]]);
  const { states, steps } = result.graph;
  assert.equal(Object.keys(states).length, 4);
  assert.deepEqual(steps.map(s => [states[s.from].vars.x, s.action, states[s.to].vars.x]).sort(),
    [[0, "Inc", 1], [1, "Inc", 2], [2, "Inc", 3]]);
  assert.match(result.outputs[0], /No error has been found/);
});

test("explicit config overrides the default and reports the deadlock", () => {
  writeFileSync(join(tmp, "deadlock.cfg"), "SPECIFICATION Spec\nCHECK_DEADLOCK TRUE\n");
  const result = invoke([model("CounterStop"), "--config", "deadlock.cfg"], 1);
  assert.deepEqual(result.rules.map(r => [r.rule.kind, r.outcome]), [["deadlock", "broken"]]);
  const last = Object.values(result.graph.states).find(s => s.ends?.length);
  assert.deepEqual(last.ends, [result.rules[0].rule]);
});

test("separate invariant failures retain the right TLC runs and constrained states", () => {
  const result = invoke([model("CounterRules")], 1);
  assert.equal(result.states.distinct, 2);
  assert.equal(result.outputs.length, 4);
  assert.deepEqual(result.rules.map(r => [r.rule.name, r.outcome]), [
    ["NotTwo", "broken"], ["NotThree", "broken"], ["AtMostTwo", "broken"], ["NoDeadlock", "holds"],
  ]);
  const past = Object.values(result.graph.states).filter(s => s.past);
  assert.deepEqual(past.map(s => s.vars.x).sort(), [2, 3]);
  for (const { rule } of result.rules.slice(0, 3)) {
    const index = result.runs[JSON.stringify([rule.kind, rule.name])];
    assert.ok(result.outputs[index].includes("Invariant " + rule.name + " is violated."));
    assert.equal(past.filter(s => s.ends.some(r => r.name === rule.name)).length, 1);
  }
});

test("a temporal counterexample follows the graph back to the loop entry", () => {
  const result = invoke([model("CounterLoop")], 1);
  const [{ rule, outcome, bug }] = result.properties;
  assert.equal(rule.name, "ReachesThree");
  assert.equal(outcome, "broken");
  assert.equal(bug.stutters, false);
  assert.equal(bug.loop, 1);
  assert.deepEqual(bug.path.map(p => p.action), ["Up", "Up", "Back"]);
  const ids = [bug.start, ...bug.path.map(p => p.state)];
  assert.equal(ids.at(-1), ids[bug.loop]);
  assert.deepEqual(ids.map(id => result.graph.states[id].vars.x), [0, 1, 2, 1]);
});

test("above the chart budget only the counterexample path is drawn", () => {
  writeFileSync(join(tmp, "Wide.tla"), [
    "---- MODULE Wide ----", "EXTENDS Naturals", "VARIABLE x", "Init == x \\in 0..500",
    "Next == x' = 501", "Spec == Init /\\ [][Next]_x", "Bound == x <= 500", "====", "",
  ].join("\n"));
  writeFileSync(join(tmp, "Wide.cfg"), "SPECIFICATION Spec\nINVARIANT Bound\nCHECK_DEADLOCK FALSE\n");
  const result = invoke(["Wide.tla"], 1);
  assert.ok(result.states.distinct > 500);
  assert.equal(result.paths.length, 1);
  assert.equal(result.paths[0].rule.name, "Bound");
  assert.equal(result.graph.stateOrder.length, 2);
  assert.equal(result.graph.states[result.paths[0].path[0].state].vars.x, 501);
});

test("missing input and malformed config are diagnostics, not model violations", () => {
  writeFileSync(join(tmp, "missing.cfg"), "SPECIFICATION Spec\n");
  assert.match(invoke(["missing.tla"], 2), /missing\.tla/i);
  const spec = model("CounterAction");
  assert.match(invoke([spec, "--config", "absent.cfg"], 2), /absent\.cfg/);
  writeFileSync(join(tmp, "broken.cfg"), "INIT Init\nINIT Init\n");
  assert.match(invoke([spec, "--config", "broken.cfg"], 2), /line 2.*INIT appeared twice/);
});

test("SANY parse errors and TLC execution failures keep their diagnostics", () => {
  writeFileSync(join(tmp, "Invalid.tla"), "---- MODULE Invalid ----\nSpec == (\n====\n");
  writeFileSync(join(tmp, "Invalid.cfg"), "SPECIFICATION Spec\n");
  assert.match(invoke(["Invalid.tla"], 2), /SANY could not read.*Invalid\.tla/i);
  writeFileSync(join(tmp, "Unbound.tla"), [
    "---- MODULE Unbound ----", "CONSTANT N", "VARIABLE x", "Init == x = N",
    "Next == x' = x", "Spec == Init /\\ [][Next]_x", "====", "",
  ].join("\n"));
  writeFileSync(join(tmp, "Unbound.cfg"), "SPECIFICATION Spec\n");
  assert.match(invoke(["Unbound.tla"], 2), /TLC could not check.*Unbound\.tla[\s\S]*constant.*N/i);
});

test("report returns the chart, report and plain logs without the JavaScript driver", () => {
  const name = "DieHard";
  const spec = model(name);
  const result = spawnSync(exe, ["statechart", "report", spec], { cwd: tmp, env, encoding: "utf8",
    timeout: 180000, windowsHide: true });
  assert.ifError(result.error);
  assert.equal(result.status, 1, result.stderr);
  assert.equal(result.stderr, "");
  const { files, exit } = JSON.parse(result.stdout);
  assert.equal(exit, 1);
  assert.deepEqual(Object.keys(files).sort(), ["chart.mmd", "report.md", "tlc.out"]);
  for (const file of ["chart.mmd", "report.md"]) {
    assert.equal(files[file] + "\n", readFileSync(join(corpus, name, file), "utf8").replaceAll("\r\n", "\n"));
  }
  assert.match(files["tlc.out"], /NotSolved/);
  assert.doesNotMatch(files["tlc.out"], /@!@!@/);
  assert.deepEqual(readdirSync(tmp).filter(f => f.startsWith("statechart-")), []);
});

test("a bare specification writes beside the model and preserves an existing report", () => {
  const spec = model("CounterDeadlock");
  const target = join(tmp, "CounterDeadlock", "CounterDeadlock-chart");
  const run = () => spawnSync(exe, ["statechart", spec], {
    cwd: tmp, env, encoding: "utf8", timeout: 180000, windowsHide: true,
  });
  const first = run();
  assert.ifError(first.error);
  assert.equal(first.status, 1, first.stderr);
  assert.equal(first.stderr, "");
  const read = file => readFileSync(file, "utf8").replaceAll("\r\n", "\n");
  for (const file of ["report.md", "chart.mmd"])
    assert.equal(read(join(target, file)), read(join(corpus, "CounterDeadlock", file)));
  assert.equal(first.stdout.replaceAll("\r\n", "\n"),
    read(join(target, "report.md")) + "\nWrote " + spec.slice(0, -4) + "-chart\n");
  assert.ok(read(join(target, "tlc.out")).includes("NotThree"));
  const again = run();
  assert.equal(again.status, 2);
  assert.match(again.stderr, /not empty/);
  assert.equal(read(join(target, "report.md")), read(join(corpus, "CounterDeadlock", "report.md")));
});

test("report --out publishes a whole directory and refuses to overwrite it", () => {
  const spec = model("CounterTie");
  const target = join(tmp, "nested output", "chart");
  const run = () => spawnSync(exe, ["statechart", "report", spec, "--out", target], {
    cwd: tmp, env, encoding: "utf8", timeout: 180000, windowsHide: true,
  });
  const first = run();
  assert.ifError(first.error);
  assert.equal(first.status, 1, first.stderr);
  assert.equal(first.stderr, "");
  const read = file => readFileSync(file, "utf8").replaceAll("\r\n", "\n");
  for (const file of ["chart.mmd", "report.md"])
    assert.equal(read(join(target, file)), read(join(corpus, "CounterTie", file)));
  assert.ok(first.stdout.startsWith(read(join(target, "report.md"))));
  assert.doesNotMatch(read(join(target, "tlc.out")), /@!@!@/);
  writeFileSync(join(target, "report.md"), "existing");
  const second = run();
  assert.equal(second.status, 2);
  assert.match(second.stderr, /not empty/);
  assert.equal(read(join(target, "report.md")), "existing");
  assert.deepEqual(readdirSync(join(tmp, "nested output")), ["chart"]);
});

test("native publication preserves all plain logs and refuses a second write", () => {
  const name = "MediaPlayerProps";
  const spec = model(name);
  const result = invoke(["--config=" + join(name, name + ".cfg"), "--", spec], 1);
  const out = join(tmp, "callback=output");
  const publish = payload => spawnSync(exe, ["statechart", "publish", out], {
    cwd: tmp, env, encoding: "utf8", input: JSON.stringify(payload), windowsHide: true, timeout: 30000,
  });
  const invalid = publish({ result: { ...result, outputs: [] }, defaultView: true });
  assert.equal(invalid.status, 2);
  assert.match(invalid.stderr, /Missing first TLC run/);
  assert.ok(!readdirSync(tmp).includes("callback=output"));
  const first = publish({ result, defaultView: true });
  assert.equal(first.status, 0, first.stderr);
  assert.equal(JSON.parse(first.stdout), 1);
  const logs = readdirSync(out).filter(file => file.endsWith(".out"));
  assert.ok(logs.length > 1);
  for (const file of logs) {
    const key = Object.keys(result.runs).find(key => "tlc-" + JSON.parse(key)[1] + ".out" === file);
    const raw = result.outputs[file === "tlc.out" ? 0 : result.runs[key]];
    const plain = spawnSync(exe, ["statechart", "plain"], { cwd:tmp, env, encoding:"utf8", input:raw, windowsHide:true });
    assert.equal(plain.status, 0, plain.stderr);
    assert.equal(readFileSync(join(out, file), "utf8"), JSON.parse(plain.stdout) + "\n");
  }
  const second = publish({ result, defaultView: true });
  assert.equal(second.status, 2);
  assert.match(second.stderr, /not empty/);
});
