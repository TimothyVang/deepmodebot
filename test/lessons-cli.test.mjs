import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { delimiter, join, parse, resolve } from "node:path";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";
import { dmbBin, testEnv } from "./dmb-bin.mjs";

const scratchRoot = join(resolve(fileURLToPath(import.meta.url), "../.."), ".scratch", "tmp");
mkdirSync(scratchRoot, { recursive: true });
const tmp = mkdtempSync(join(scratchRoot, "lessons-cli-test-"));
after(() => rmSync(tmp, { recursive: true, force: true }));

const store = join(tmp, "lessons.jsonl");
const lesson = (id, domain, title) => ({ id, domain, tactic: "", title, technique: "", command_hint: "", verification: "", tags: [] });
writeFileSync(store, [lesson("a", "web", "Blind SSRF"), lesson("b", "cloud", "SSRF to metadata")].map((l) => JSON.stringify(l)).join("\n"));

const run = (args, env = {}) =>
  spawnSync(dmbBin(), ["lessons", ...args], { encoding: "utf8", env: { ...testEnv(), DMB_LESSONS_PATH: store, ...env } });

test("dmb lessons counts and searches the store it is pointed at", () => {
  const stats = run(["stats"]);
  assert.equal(stats.status, 0, stats.stderr);
  assert.deepEqual(JSON.parse(stats.stdout), { domains: { cloud: 1, web: 1 }, total: 2 });

  const found = JSON.parse(run(["search", "ssrf", "--domain", "cloud"]).stdout);
  assert.deepEqual(found.lessons.map((l) => l.id), ["b"]);

  const missing = run(["stats"], { DMB_LESSONS_PATH: join(tmp, "missing.jsonl") });
  assert.equal(missing.status, 1);
  assert.match(missing.stderr, /DMB_LESSONS_PATH/);
});

test("a fitting lesson reaches each tool once, and broken or disabled learning changes nothing", () => {
  const home = join(tmp, "home");
  const learn = join(home, "learn");
  mkdirSync(learn, { recursive: true });
  const cwd = parse(tmp).root;
  const env = { HOME: home, USERPROFILE: home, DEEPMODEBOT_HOME: home, OMP_GUARD_DATA_DIR: join(tmp, "guard"), CODEX_HOME: join(tmp, "codex"), DMB_LEARN_CHILD: "" };
  const card = { id: 7, text: "Do all of it.", triggers: ["finish"], scope: "everywhere", written: false };
  const set = (on, cards) => {
    writeFileSync(join(learn, "config.json"), JSON.stringify({ on, daily_calls: 0, rules: join(home, "AGENTS.md") }));
    writeFileSync(join(learn, "cards.json"), cards);
  };
  const hook = (tool, sid) => {
    const plain = { session_id: sid, cwd, prompt: "please finish it", hook_event_name: "UserPromptSubmit" };
    const input = tool === "omp" ? { event: { prompt: plain.prompt }, ctx: { sessionId: sid, cwd } } : plain;
    const args = tool === "omp" ? ["hook", "omp", "before-agent-start"] : ["hook", tool, "activate", join(tmp, "marks")];
    const out = spawnSync(dmbBin(), args, { encoding: "utf8", input: JSON.stringify(input), env: { ...testEnv(), ...env } });
    assert.equal(out.status, 0, out.stderr);
    return out.stdout;
  };
  for (const tool of ["omp", "claude", "codex"]) {
    set(true, JSON.stringify({ lessons: [card] }));
    assert.match(hook(tool, `${tool}-on`), /\[7\] Do all of it\./);
    assert.doesNotMatch(hook(tool, `${tool}-on`), /\[7\]/);
    set(true, "{broken");
    assert.doesNotMatch(hook(tool, `${tool}-broken`), /\[7\]/);
    set(false, JSON.stringify({ lessons: [card] }));
    assert.doesNotMatch(hook(tool, `${tool}-off`), /\[7\]/);
  }
});

test("dmb lessons rpc-probe registers its tool with omp and returns the session state", () => {
  const seen = join(tmp, "frames.json");
  const state = {
    sessionId: "s1", isStreaming: false, isCompacting: false, steeringMode: "all", followUpMode: "all", interruptMode: "immediate",
    autoCompactionEnabled: true, messageCount: 0, queuedMessageCount: 0, isSettled: true, queuedMessages: { steering: [], followUp: [] },
    todoPhases: [], systemPrompt: [], dumpTools: [],
  };
  writeFileSync(
    join(tmp, "omp.mjs"),
    `import { writeFileSync } from "node:fs";
import { createInterface } from "node:readline";
const send = (frame) => process.stdout.write(JSON.stringify(frame) + "\\n");
const frames = [];
send({ type: "ready" });
createInterface({ input: process.stdin })
  .on("line", (line) => {
    const frame = JSON.parse(line);
    frames.push(frame);
    const data = frame.type === "set_host_tools" ? { toolNames: frame.tools.map((tool) => tool.name) } : ${JSON.stringify(state)};
    send({ type: "response", id: frame.id, command: frame.type, success: true, data });
    writeFileSync(${JSON.stringify(seen)}, JSON.stringify({ args: process.argv.slice(2), frames }));
  })
  .on("close", () => process.exit(0));
`,
  );
  if (process.platform === "win32") {
    writeFileSync(join(tmp, "omp.cmd"), `@"${process.execPath}" "%~dp0omp.mjs" %*\r\n`);
  } else {
    writeFileSync(join(tmp, "omp"), `#!/bin/sh\nexec "${process.execPath}" "${tmp}/omp.mjs" "$@"\n`, { mode: 0o755 });
  }
  const pathKey = Object.keys(process.env).find((key) => key.toUpperCase() === "PATH");
  const probe = run(["rpc-probe"], { [pathKey]: tmp + delimiter + process.env[pathKey] });
  assert.equal(probe.status, 0, probe.stdout + probe.stderr);
  assert.equal(JSON.parse(probe.stdout).sessionId, "s1");
  const { args, frames } = JSON.parse(readFileSync(seen, "utf8"));
  assert.ok(args.join(" ").includes("--mode rpc"), args.join(" "));
  assert.deepEqual(frames.map((frame) => frame.type), ["set_host_tools", "get_state"]);
  assert.equal(frames[0].tools[0].name, "red_team_lessons_search");
});
