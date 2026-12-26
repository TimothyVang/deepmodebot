import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { dmbBin } from "./dmb-bin.mjs";

const dmb = dmbBin();

const AGENT = `
import { execFileSync } from "node:child_process";
import { appendFileSync, existsSync, readFileSync, writeFileSync } from "node:fs";
const brief = readFileSync(0, "utf8");
const id = brief.match(/^Job ([^:]+):/m)[1];
appendFileSync(process.argv[2], "start " + id + "\\n");
const deadline = Date.now() + 30000;
while (!readFileSync(process.argv[2], "utf8").includes("\\nstart ") && Date.now() < deadline) {
  await new Promise((done) => setTimeout(done, 25));
}
const again = existsSync(id + ".txt");
writeFileSync(id + ".txt", brief);
appendFileSync(process.argv[2], "end " + id + "\\n");
if (id === "messy" && !again) { console.log("I forgot to commit"); process.exit(0); }
if (id === "hopeless") { execFileSync("git", ["clean", "-fdq"]); console.log("This cannot be done"); process.exit(0); }
execFileSync("git", ["add", "-A"]);
execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", id]);
`;

test("workers do all jobs side by side, repeat a failed one and set a hopeless one aside", async () => {
  const root = mkdtempSync(join(tmpdir(), "dmb-work-"));
  try {
    const git = (...args) => execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", ...args], { cwd: root, stdio: "pipe" });
    const board = (...args) => execFileSync(dmb, ["board", ...args], { cwd: root, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
    git("init", "-q", "-b", "main");
    writeFileSync(join(root, ".gitignore"), ".scratch/\n.worktrees/\n");
    git("add", "-A");
    git("commit", "-qm", "start");
    const script = join(root, ".scratch-agent.mjs"), log = join(root, ".scratch-log");
    writeFileSync(script, AGENT);
    for (const id of ["one", "two", "messy", "hopeless"]) board("add", id, "--title", `Write ${id}`, "--files", `${id}.txt`, "--details", `More about ${id}.`);
    board("add", "last", "--title", "Write last", "--needs", "one,two");

    const work = spawn(dmb, ["work", "--workers", "3", "--tries", "2", "--agent", `node "${script}" "${log}"`], { cwd: root });
    let out = "";
    for (const stream of [work.stdout, work.stderr]) stream.on("data", (chunk) => { out += chunk; });
    const closed = new Promise((done) => work.on("close", done));
    const landing = setInterval(() => {
      for (const job of JSON.parse(board("show", "--json")).jobs) if (job.state === "built") board("landed", job.id);
    }, 1000);
    const code = await closed.finally(() => clearInterval(landing));

    const jobs = Object.fromEntries(JSON.parse(board("show", "--json")).jobs.map((job) => [job.id, job]));
    assert.deepEqual(Object.entries(jobs).filter(([, job]) => job.state !== "landed").map(([id, job]) => [id, job.state]), [["hopeless", "parked"]], out);
    assert.equal(code, 1, "one job is left over");
    assert.match(jobs.hopeless.note, /failed 2 times.*This cannot be done/s);
    assert.match(out, /messy: not done by worker-\d, will be tried again: .*uncommitted.*I forgot to commit/);
    assert.match(readFileSync(join(jobs.messy.worktree, "messy.txt"), "utf8"), /More about messy\.[\s\S]*An earlier try did not land[\s\S]*uncommitted/);
    const events = readFileSync(log, "utf8").trim().split("\n");
    assert.match(events[1], /^start /, `the first agent finished before another started: ${events}`);
    let now = 0, most = 0;
    for (const event of events) most = Math.max(most, now += event.startsWith("start") ? 1 : -1);
    assert.ok(most >= 2 && most <= 3, `${most} at once: ${events}`);
    assert.ok(events.indexOf("start last") > events.indexOf("end one") && events.indexOf("start last") > events.indexOf("end two"));
    assert.ok(existsSync(join(root, ".scratch", "work")), "every try is logged");
  } finally {
    rmSync(root, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  }
});
