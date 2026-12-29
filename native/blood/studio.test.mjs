import assert from "node:assert/strict";
import { createServer } from "node:http";
import { promisify } from "node:util";
import { execFile, spawnSync } from "node:child_process";
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { DatabaseSync } from "node:sqlite";
import test, { after } from "node:test";
import { fileURLToPath } from "node:url";

const candidate = resolve(process.argv[2]);
const reference = process.argv[3] ? resolve(process.argv[3]) : "dmb";
const scratch = fileURLToPath(new URL("../../.scratch/", import.meta.url));
mkdirSync(scratch, {recursive: true});
const home = mkdtempSync(join(scratch, "blood-studio-"));
after(() => rmSync(home, {recursive: true, force: true, maxRetries: 10, retryDelay: 200}));
const dbPath = join(home, "studio.db");
const repo = join(home, "workspace");
mkdirSync(repo);
writeFileSync(join(home, "runtime.json"), JSON.stringify({
  db_path: dbPath, allowed_harnesses: ["omp", "codex", "claude"], max_iterations: 11,
  harness_priority: ["codex", "omp"], omp_agent_dir: join(home, "agent"),
}));
writeFileSync(join(repo, ".deepmodebot.json"), JSON.stringify({studio: {
  harness_priority: ["omp", "codex"], default_sandbox: "local", max_iterations: 100,
}}));

function run(exe, stem, args, input = "") {
  const env = {...process.env, DEEPMODEBOT_HOME: home, DMB_INVOKED_AS: stem, DMB_STUDIO_DB: dbPath};
  const {status, stdout, stderr, error} = spawnSync(exe, args, {env, encoding: "utf8", input, timeout: 30000});
  if (error) throw error;
  assert.notEqual(status, null);
  return {status, stdout, stderr};
}

const setup = run(reference, "dmb", ["threads", "list", "--json"]);
assert.equal(setup.status, 0, setup.stderr);
assert.deepEqual(JSON.parse(setup.stdout), []);
const db = new DatabaseSync(dbPath);
const insert = db.prepare("INSERT INTO threads(thread_id,repo_root,created_at,updated_at) VALUES (?,?,?,?)");
for (const [id, dir, day] of [["abc1234000",repo,1],["abc1234111",repo,2],["other11111",home,3]]) {
  const stamp = "2026-12-0" + day + "T04:00:00Z";
  insert.run(id, dir, stamp, stamp);
}
db.exec(`
  UPDATE threads SET native_session_id='session', metadata_json='{"counter":2}' WHERE thread_id='abc1234111';
  INSERT INTO checkpoints(checkpoint_id,thread_id,turn_index,created_at) VALUES ('cp-a','abc1234111',1,'2026-12-04'),('cp-b','abc1234111',2,'2026-12-05');
  INSERT INTO runs(id,trace_id,thread_id,name,start_time,total_tokens) VALUES ('run-123456','trace','abc1234111','task','2026-12-04',251);
  INSERT INTO gate_verdicts(id,run_id,thread_id,gate_name,ok,created_at) VALUES ('g1','run-123456','abc1234111','tests',1,'2026-12-04');
`);
db.prepare("UPDATE threads SET values_json=? WHERE thread_id='abc1234111'").run(JSON.stringify({
  messages: ["first","second","third","  fourth  ","\u{1f4dd}".repeat(203)].map(content => ({role:"user",content})),
}));
db.close();

const project = join(home, "intel");
mkdirSync(project);
function git(...args) {
  const r = spawnSync("git",args,{cwd: project, encoding:"utf8"});
  assert.equal(r.status,0,r.stderr);
}
git("init","-q");
writeFileSync(join(project,"CODEOWNERS"), "*.rs @engine\n");
writeFileSync(join(project,"lib.rs"), "mod engine;\n");
writeFileSync(join(project,"engine.rs"), "pub fn compute() {}\n");
writeFileSync(join(project,"invariants.md"), "See [engine](engine.rs) for <constraints>.\n");
git("add",".");
git("-c","user.name=Fixture","-c","user.email=test@example.invalid","-c","commit.gpgSign=false","commit","-qm","Initial");
writeFileSync(join(project,"engine.rs"), "pub fn compute() -> i32 { 7 }\n");
writeFileSync(join(project,".env"), "PRIVATE=untracked\n");
// Keep merge-base discovery inside the fixture, even from a nested directory.
const nested = join(project, "nested");
mkdirSync(nested);
writeFileSync(join(nested, "notes.md"), "Local work\n");

for (const [name, stem, args, code = 0, input] of [
  ["compact menu", "dmb", ["autoroute","menu","--compact","--prompt","Build a Remotion video"]],
  ["compact stdin", "dmb", ["autoroute","menu","--root",project,"--compact","--stdin","--json"], 0, "Review   OAuth secrets\n"],
  ["compact empty", "dmb", ["autoroute","menu","--compact"], 2],
  ["compact missing value", "dmb", ["autoroute","menu","--compact","--prompt"], 2],
  ["intel dependencies", "dmb", ["map","intel","change compute",project,"--json"]],
  ["intel shallow", "dmb", ["workspace-map","intel","engine.rs",project,"--depth=0"]],
  ["intel tiny budget", "dmb", ["map","intel","audit auth",project,"--max-bytes","1","--json"]],
  ["intel invalid depth", "dmb", ["map","intel","compute",project,"--depth=17"], 1],
  ["route editing", "deepmode", ["--route","--dry-run","--repo",project,"--harness","codex","update compute in engine.rs"]],
  ["route editing JSON", "dmb", ["run","--route","--dry-run","--repo",project,"--harness","codex","--json","implement auth migration in engine.rs"]],
  ["attach latest", "deepmode", ["attach","--latest","--repo",repo]],
  ["attach fallback", "dmb", ["attach","--json"]],
  ["attach show", "dmb", ["attach","abc12341"]],
  ["attach idle follow", "deepmode", ["attach","-f","abc12341","--interval-ms=10"]],
  ["attach JSON follow", "dmb", ["attach","--follow","abc12341","--json"]],
  ["attach invalid interval", "dmb", ["attach","--interval-ms","bad"], 2],
  ["attach missing", "dmb", ["attach","not-found"], 1],
  ["route reference skills", "deepmode", ["--route","--dry-run","--json","--harness","codex","explain the Remotion motion graphics video and OAuth secrets"]],
  ["route explicit effort", "deepmode", ["--route","--dry-run","--json","--harness","omp","--extra-arg=--thinking=low","what is a statechart?"]],
  ["route signals", "dmb", ["run","--route","--dry-run","--harness","omp","describe the code quality checks and runtime forensics"]],
  ["cancel missing ID", "dmb", ["cancel"], 2],
  ["cancel invalid address", "dmb", ["cancel", "abc", "--addr", "bad"], 2],
  ["cancel unknown prefix", "deepmode", ["cancel", "not-found"], 1],
  ["cancel idle", "deepmode", ["cancel", "abc12340", "--json"]],
  ["quota question", "dmb", ["quota","plan","--root",repo,"--task","what is in this project?","--json"]],
  ["quota limits", "dmb", ["quota","plan","--root",repo,"--size","S","--diff-lines","31","--lean","--json"]],
  ["quota malformed limit", "dmb", ["quota","plan","--diff-lines","bad"], 2],
  ["quota nested", "dmb", ["quota","plan","--root",nested,"--outer-harness","swarm","--merge-gate"]],
  ["status text", "dmb", ["status", "--addr", "127.0.0.1:0"]],
  ["status JSON", "deepmode", ["status", "--addr=127.0.0.1:0", "--json"]],
  ["status thread", "deepmode", ["status", "--thread", "abc12341", "--json"]],
  ["status missing", "deepmode", ["status", "missing"], 1],
  ["status limit", "dmb", ["status", "--limit=0"], 2],
  ["autostart status", "dmb", ["autostart", "status", "--addr", "127.0.0.1:0", "--json"]],
  ["studio env", "dmb", ["env", "--addr=localhost:8091"]],
  ["studio version", "dmb-studio", ["--version"]],
  ["budget prompt shorthand", "deepmode", ["fix the flaky auth test", "--dry-run", "--json", "--repo", repo]],
  ["budget question", "deepmode", ["--dry-run", "--json", "what is this project?"]],
  ["budget edits", "dmb", ["run", "--dry-run", "--json", "fix it"]],
  ["thread list", "dmb", ["threads"]],
  ["thread list JSON", "deepmode", ["threads", "list", "--json"]],
  ["thread limit before filter", "dmb", ["threads", "--limit=1", "--repo", repo, "--json"]],
  ["thread repo", "dmb", ["threads", "--root", repo]],
  ["thread invalid limit", "dmb", ["threads", "--limit", "201"], 2],
  ["thread detail", "deepmode", ["threads", "show", "abc12341"]],
  ["thread detail JSON", "dmb", ["threads", "show", "abc12341", "--json"]],
  ["empty thread detail", "dmb", ["threads", "show", "other", "--json"]],
  ["ambiguous thread", "dmb", ["threads", "show", "abc"], 1],
  ["help", "deepmode", []],
  ["typo guard", "deepmode", ["stauts"], 2],
  ["unknown flag", "deepmode", ["--bad", "test"], 2],
  ["explicit run help", "dmb", ["run", "--help"]],
  ["harness JSON", "dmb", ["harnesses", "--json"]],
  ["harness text", "dmb-studio", ["harnesses"]],
  ["net alias", "dmb-net", ["route", "--query", "libraries"]],
  ["invalid harness", "deepmode", ["--dry-run", "--harness", "missing", "check"], 2],
  ["incompatible selectors", "deepmode", ["--dry-run", "--continue", "--thread", "abc", "check"], 2],
  ["prompt shorthand", "deepmode", ["check this", "--no-route", "--dry-run", "--json"]],
  ["stdin", "deepmode", ["--no-route", "--dry-run", "--json", "--prompt-file", "-"], 0, "Unicode \u{1f4dd}\n"],
  ["single word", "deepmode", ["--no-route", "--dry-run", "--", "help"]],
  ["disabled harness", "dmb", ["run", "--dry-run", "--no-route", "--json", "--harness", "agy", "check"]],
  ["config precedence", "dmb", ["run", "--no-route", "--repo", repo, "--dry-run", "--json", "check"]],
  ["studio alias", "dmb-studio", ["run", "--dry-run", "--json", "check"]],
  ["continue latest", "deepmode", ["--continue", "--no-route", "--repo", repo, "--dry-run", "--json", "go"]],
  ["exact thread", "dmb", ["run", "--thread", "abc1234000", "--no-route", "--dry-run", "go"]],
  ["unique prefix", "dmb", ["run", "--thread", "oth", "--no-route", "--dry-run", "--json", "go"]],
  ["ambiguous prefix", "dmb", ["run", "--thread", "abc", "--no-route", "--dry-run", "go"], 1],
  ["missing thread", "dmb", ["run", "--thread", "xyz", "--no-route", "--dry-run", "go"], 1],
]) {
  test(name, () => {
    const expected = run(reference, stem, args, input);
    expected.stdout = expected.stdout.replaceAll("Direct Provider Agent (Rust Tool Loop", "Direct Provider Agent (Blood Tool Loop");
    assert.equal(expected.status, code, expected.stderr);
    assert.deepEqual(run(candidate, stem, args, input), expected);
  });
}
test("delete resolves one durable thread and preserves the others", () => {
  const args = ["threads", "delete", "other", "--json"];
  const actual = run(candidate, "deepmode", args);
  const inspect = new DatabaseSync(dbPath);
  assert.deepEqual(inspect.prepare("SELECT thread_id FROM threads ORDER BY thread_id").all().map(row => row.thread_id), ["abc1234000","abc1234111"]);
  inspect.prepare("INSERT INTO threads(thread_id,created_at,updated_at) VALUES (?,?,?)").run("other11111", "2026-12-03", "2026-12-03");
  inspect.close();
  const expected = run(reference, "deepmode", args);
  assert.equal(expected.status, 0);
  assert.deepEqual(actual, expected);
});
test("status distinguishes a responding Studio from an HTTP error", async () => {
  let code = 200;
  const server = createServer((req, res) => {
    assert.equal(req.method, "GET");
    assert.equal(req.url, "/ok");
    res.writeHead(code).end("ok");
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  try {
    const addr = "127.0.0.1:" + server.address().port;
    for (code of [200,503]) {
      const {stdout} = await promisify(execFile)(candidate, ["autostart","status","--json","--addr",addr], {
        env: {...process.env, DEEPMODEBOT_HOME:home}, timeout:10000,
      });
      assert.equal(JSON.parse(stdout).running, code === 200);
    }
  } finally {
    server.close();
  }
});
test("cancellation reaches Studio and only recovers stale root runs on explicit request", async () => {
  const inspect = new DatabaseSync(dbPath);
  inspect.exec(`
    UPDATE threads SET status='busy' WHERE thread_id='abc1234111';
    INSERT INTO runs(id,trace_id,thread_id,name,start_time,parent_run_id) VALUES ('child','trace','abc1234111','child','2026-12-05','run-123456');
  `);
  let response = 204;
  const server = createServer((req,res) => {
    assert.equal(req.method, "POST");
    assert.equal(req.url, "/threads/abc1234111/runs/run-123456/cancel");
    assert.equal(req.headers.authorization, undefined);
    res.writeHead(response).end();
  });
  await new Promise(resolve => server.listen(0,"127.0.0.1",resolve));
  try {
    const args = ["cancel","abc12341","--addr","127.0.0.1:" + server.address().port,"--json","--force-local"];
    const env = {...process.env, DEEPMODEBOT_HOME:home, DMB_STUDIO_DB:dbPath, DMB_STUDIO_TOKEN:""};
    const cancel = async exe => JSON.parse((await promisify(execFile)(exe,args,{env,timeout:10000})).stdout);
    const remote = await cancel(candidate);
    assert.equal(remote.remote_cancelled,true);
    assert.equal(remote.local_updated,false);
    assert.deepEqual(remote,await cancel(reference));
    response = 503;
    const local = await cancel(candidate);
    assert.equal(local.local_updated,true);
    assert.equal(local.status,"idle");
    assert.equal(inspect.prepare("SELECT status FROM runs WHERE id='child'").get().status,"running");
    assert.equal(inspect.prepare("SELECT status FROM runs WHERE id='run-123456'").get().status,"error");
    assert.equal(inspect.prepare("SELECT status FROM threads WHERE thread_id='abc1234111'").get().status,"idle");
  } finally {
    server.close();
    inspect.close();
  }
});
test("attach follows a busy thread until an independent writer marks it idle", async () => {
  const inspect = new DatabaseSync(dbPath);
  inspect.exec("UPDATE threads SET status='busy' WHERE thread_id='abc1234000'");
  try {
    const child = promisify(execFile)(candidate, ["attach","abc12340","-f","--interval-ms=100"], {
      env: {...process.env,DEEPMODEBOT_HOME:home,DMB_STUDIO_DB:dbPath}, timeout:15000,
    });
    let observed = "";
    child.child.stderr.on("data", chunk => {
      observed += chunk;
      if (observed.includes("status=busy")) {
        inspect.exec("UPDATE threads SET status='idle' WHERE thread_id='abc1234000'");
      }
    });
    const {stdout,stderr} = await child;
    assert.match(stderr,/status=busy[\s\S]*status=idle/);
    assert.match(stdout,/Thread abc1234000  status=idle/);
  } finally {
    inspect.close();
  }
});
