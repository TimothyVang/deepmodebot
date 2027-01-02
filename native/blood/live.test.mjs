// node native/blood/live.test.mjs .scratch/dmb-blood.exe [dmb]
// --reference-only validates the fixture against Rust while the port builds.
import {installFixture,linkFixtureTool,testFolder} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {copyFileSync, existsSync, mkdirSync, readFileSync, realpathSync, renameSync, rmSync, statSync, writeFileSync} from "node:fs";
import {delimiter, dirname, join, resolve} from "node:path";
import {DatabaseSync} from "node:sqlite";
import {fileURLToPath} from "node:url";
import test, {after} from "node:test";

const windows = process.platform === "win32";
const suffix = windows ? ".exe" : "";
const scratch = fileURLToPath(new URL("../../.scratch/", import.meta.url));
const referenceOnly = process.argv[2] === "--reference-only";
assert.ok(process.argv[2], "supply a Blood executable or --reference-only");

function executable(name) {
  const paths = dirname(name) === "." ? process.env.PATH.split(delimiter).filter(Boolean) : [""];
  for (const dir of paths) {
    const path = resolve(dir, name);
    for (const file of windows ? [path, path+".exe"] : [path]) {
      if (statSync(file, {throwIfNoEntry:false})?.isFile()) return realpathSync(file);
    }
  }
  throw new Error("Executable not found: " + name);
}

// Windows refuses to rename a folder while a scanner or an exiting process still holds a file in it.
export function moveFolder(from, to) {
  for (let tries = 0; ; tries++) {
    try {
      return renameSync(from, to);
    } catch (error) {
      if (!windows || tries === 25 || !["EPERM","EBUSY","EACCES"].includes(error.code)) throw error;
      Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 200);
    }
  }
}

const rust = executable(process.argv[3] ?? "dmb");
const candidate = referenceOnly ? null : executable(resolve(process.argv[2]));
const gitBin = executable("git");
const root = testFolder(scratch, "blood-live-");
after(() => rmSync(root, {recursive:true, force:true, maxRetries:10, retryDelay:200}));
const blood = join(root, "dmb-blood" + suffix);
if (candidate) copyFileSync(candidate,blood);
const bin = join(root, "bin");
mkdirSync(bin);
const fake = join(bin, "claude" + suffix);

function run(exe, args, cwd, env, expected = 0) {
  const result = spawnSync(exe, args, {cwd, env, input:"", encoding:"utf8", timeout:30000, windowsHide:true});
  if (result.error) throw result.error;
  const {status, stdout, stderr} = result;
  assert.equal(status, expected, [exe, ...args, stdout, stderr].join(" "));
  return {stdout:stdout.replaceAll("\r\n","\n"), stderr:stderr.replaceAll("\r\n","\n")};
}

// Only the compiler sees the build environment. The test executables inherit
// no provider environment, login configuration or development PATH.
const tmp = {TMP:root, TEMP:root, TMPDIR:root};
installFixture(fake);
assert.ok(statSync(fake).isFile());
const image = readFileSync(fake);
assert.ok(image.length);
const search = [bin];
if (windows) {
  // Git for Windows needs its installation layout to find its runtime.
  for (const name of ["claude","codex","agy","omp"]) {
    for (const extension of ["",".exe",".com",".bat",".cmd"]) {
      assert.ok(!existsSync(join(dirname(gitBin), name + extension)), "Git directory contains a live harness");
    }
  }
  search.push(dirname(gitBin));
} else {
  linkFixtureTool(gitBin, join(bin, "git"));
}

function workspace(label) {
  const home = join(root,label);
  const repo = join(home,"repo");
  const db = join(home,"studio.sqlite");
  mkdirSync(repo,{recursive:true});
  const env = {
    ...tmp, PATH:search.join(delimiter), HOME:home, USERPROFILE:home,
    DEEPMODEBOT_HOME:home, DMB_STUDIO_DB:db,
    GIT_CONFIG_NOSYSTEM:"1", GIT_CONFIG_GLOBAL:join(home,"gitconfig"),
    GIT_CEILING_DIRECTORIES:home, GIT_TERMINAL_PROMPT:"0", LANG:"C",
  };
  if (windows) Object.assign(env, {
    SystemRoot:process.env.SystemRoot, WINDIR:process.env.WINDIR, PATHEXT:".EXE",
    APPDATA:home, LOCALAPPDATA:home,
  });
  writeFileSync(join(home,"runtime.json"), JSON.stringify({
    db_path:db, worktrees_dir:join(home,"worktrees"), default_sandbox:"local", allowed_harnesses:["claude"],
    harness_priority:["claude"], max_iterations:1, enable_blinded_judge:false,
  }));
  const git = (...args) => run(gitBin, args, repo, env).stdout.trim();
  git("init","-q");
  assert.equal(realpathSync(git("rev-parse","--show-toplevel")),realpathSync(repo));
  git("config","user.name","Studio Fixture");
  git("config","user.email","fixture@example.invalid");
  writeFileSync(join(repo,"README.md"),"Local fixture\n");
  git("add","README.md");
  git("commit","-qm","Initial fixture");
  const initial = git("rev-parse","HEAD");
  assert.equal(run(fake, ["--fixture-probe"], repo, env).stdout.trim(), "deepmode-live-fixture-v1");
  return {repo,db,env,git,initial};
}

function rows(path, table, order) {
  const db = new DatabaseSync(path,{readOnly:true});
  try {
    return db.prepare("SELECT * FROM "+table+" ORDER BY "+order).all().map(row => {
      const record = {...row};
      for (const key of Object.keys(record)) {
        if (key.endsWith("_json")) record[key] = JSON.parse(record[key]);
      }
      return record;
    });
  } finally { db.close(); }
}

function exercise(exe,label) {
  const {repo,db,env,git,initial} = workspace(label);
  const cli = (args,code) => {
    assert.deepEqual(readFileSync(fake),image,"fixture was replaced");
    return run(exe,args,repo,env,code);
  };
  // Rust treats any later HEAD move, including its own empty checkpoint, as
  // a change in a local sandbox. Exercise that tier separately below.
  const common = ["run","--no-route","--sandbox","none","--repo",repo,"--harness","claude","--max-attempts","1"];
  const first = cli([...common,"--json","--model","fixture-model","--extra-arg","two words","Inspect README.md"]);
  const one = JSON.parse(first.stdout);
  const cp1 = rows(db,"checkpoints","turn_index");
  const thread1 = rows(db,"threads","thread_id");
  const second = cli([...common,"--continue","--stream","Read it again"]);
  const cp2 = rows(db,"checkpoints","turn_index");
  const attach = JSON.parse(cli(["attach",one.thread_id.slice(0,8),"--repo",repo,"--json"]).stdout);
  const failed = cli([...common,"--json","--thread",one.thread_id.slice(0,8),"Report a fixture failure"],1);
  const error = JSON.parse(failed.stdout);
  const threads = rows(db,"threads","thread_id");
  const runs = rows(db,"runs","rowid");
  const cps = rows(db,"checkpoints","turn_index");

  // Check real relationships before replacing generated IDs for comparison.
  assert.equal(first.stderr,"");
  assert.deepEqual(one,{
    answer:"Read complete.\nFirst answer.",error:"",gate_verdicts:[],harness:"claude",
    model:"fixture-model",ok:true,provider:"",route:null,run_id:one.run_id,
    status:"success",thread_id:one.thread_id,total_tokens:22,worktree_path:repo,
  });
  assert.equal(thread1.length,1);
  assert.equal(cp1.length,1);
  assert.equal(cp2.length,2);
  assert.deepEqual(cp2[0],cp1[0]);
  assert.deepEqual(cps,cp2,"a failed harness must not checkpoint");
  assert.equal(threads.length,1);
  const [thread] = threads;
  assert.equal(thread.thread_id,one.thread_id);
  assert.equal(thread.status,"idle");
  assert.equal(thread.native_session_id,"fixture-session");
  assert.deepEqual(thread.metadata_json,{source:"deepmode-cli"});
  const messages = [
    {role:"user",type:"human",content:"Inspect README.md"},
    {role:"assistant",type:"ai",content:one.answer},
    {role:"user",type:"human",content:"Read it again"},
    {role:"assistant",type:"ai",content:"Read complete.\nSecond answer."},
  ];
  assert.deepEqual(thread1[0].values_json,{messages:messages.slice(0,2)});
  assert.deepEqual(thread.values_json,{messages});
  assert.deepEqual(attach.thread.values,thread.values_json);
  assert.equal(attach.checkpoint_count,2);
  assert.equal(attach.latest_checkpoint.checkpoint_id,cps[1].checkpoint_id);
  assert.equal(attach.thread.thread_id,one.thread_id);
  assert.equal(failed.stderr,"");
  assert.deepEqual(error,{
    ok:false,status:"error",error:"harness exited 7 (error)",route:null,
    thread_id:one.thread_id,run_id:error.run_id,
  });
  const roots = runs.filter(row=>row.run_type==="chain");
  assert.equal(roots.length,3);
  assert.equal(runs.length,8);
  assert.deepEqual(roots.map(r=>r.status),["success","success","error"]);
  assert.deepEqual(roots.map(r=>r.id),[one.run_id,cps[1].metadata_json.run_id,error.run_id]);
  assert.deepEqual(attach.runs.map(r=>r.id),[roots[1].id,roots[0].id]);
  const shortRun = roots[1].id.slice(0,8);
  const shortThread = thread.thread_id.slice(0,8);
  assert.equal(second.stdout,messages[3].content+"\n");
  assert.equal(second.stderr,[
    "[deepmode] run="+shortRun+" thread="+shortThread+" harness=claude model=fixture-model",
    "[tool] Read README.md",
    "[gate] action=allow (0/0 ok)",
    "[done] status=success run="+shortRun+" thread="+shortThread,
    "",
  ].join("\n"));

  const ids = new Map([[repo,"repo"]]);
  function register(id,name) {
    assert.match(id,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/);
    assert.ok(!ids.has(id),"duplicate ID "+id);
    ids.set(id,name);
  }
  register(thread.thread_id,"thread");
  for (const [index,rootRun] of roots.entries()) {
    register(rootRun.id,"run"+index);
    assert.equal(rootRun.thread_id,thread.thread_id);
    assert.equal(rootRun.trace_id,rootRun.id);
    const children = runs.filter(r=>r.trace_id===rootRun.id && r.id!==rootRun.id);
    const turn = children.find(r=>r.run_type==="llm");
    register(turn.id,"turn"+index);
    assert.equal(turn.parent_run_id,rootRun.id);
    assert.equal(turn.status,rootRun.status);
    assert.equal(turn.thread_id,thread.thread_id);
    if (index===2) {
      assert.equal(children.length,1);
      assert.equal(rootRun.error,error.error);
      assert.equal(turn.error,error.error);
      assert.deepEqual(turn.outputs_json,{attempt:1,text:"fixture refused the request"});
      continue;
    }
    const tool = children.find(r=>r.run_type==="tool");
    register(tool.id,"tool"+index);
    assert.equal(tool.parent_run_id,turn.id);
    assert.deepEqual(tool.inputs_json,{command:"",file_path:"README.md",tool:"Read"});
    assert.equal(rootRun.inputs_json.prompt,messages[index*2].content);
    assert.equal(rootRun.outputs_json.answer,messages[index*2+1].content);
    for (const row of [rootRun,turn]) {
      assert.deepEqual([row.prompt_tokens,row.completion_tokens,row.total_tokens],[17,5,22]);
    }
    const checkpoint = cps[index];
    register(checkpoint.checkpoint_id,"checkpoint"+index);
    assert.equal(checkpoint.thread_id,thread.thread_id);
    assert.equal(checkpoint.turn_index,index+1);
    assert.equal(checkpoint.parent_checkpoint_id,index===0?"":cps[0].checkpoint_id);
    assert.deepEqual(checkpoint.metadata_json,{run_id:rootRun.id});
    assert.deepEqual(checkpoint.values_json,{messages:messages.slice(0,(index+1)*2)});
    const commit = git("rev-parse",index===0?"HEAD^":"HEAD");
    assert.equal(checkpoint.git_commit,commit);
    assert.equal(git("show","-s","--format=%s",commit),"deepmode-studio checkpoint "+rootRun.id.slice(0,8));
    ids.set(commit,"commit"+index);
  }
  assert.equal(git("rev-parse","HEAD^^"),initial);
  assert.equal(git("diff","--name-only",initial,"HEAD"),"");
  assert.equal(git("status","--porcelain"),"");
  assert.deepEqual(rows(db,"gate_verdicts","rowid"),[]);

  // A failed turn should leave the previous session usable through attach.
  const resumed = JSON.parse(cli(["attach",shortThread,"--repo",repo,"--harness","claude",
    "--json","--prompt","Read it again"]).stdout);
  assert.equal(resumed.ok,true);
  assert.equal(resumed.answer,messages[3].content);
  assert.equal(resumed.thread_id,thread.thread_id);
  assert.equal(resumed.total_tokens,22);
  const after = rows(db,"checkpoints","turn_index");
  assert.equal(after.length,3);
  assert.equal(after[2].parent_checkpoint_id,cps[1].checkpoint_id);
  assert.equal(after[2].metadata_json.run_id,resumed.run_id);
  assert.equal(after[2].git_commit,git("rev-parse","HEAD"));
  assert.deepEqual(after[2].values_json.messages,[...messages,...messages.slice(2)]);

  // Compare every stable payload field, including nested attach metadata.
  // Times, workspace paths and IDs vary per invocation.
  return JSON.parse(JSON.stringify({one,error,attach,threads,cps,runs},(key,value)=>{
    if (["created_at","updated_at","start_time","end_time"].includes(key)) {
      assert.ok(Number.isFinite(Date.parse(value)),value);
      return "timestamp";
    }
    if (key==="latency_ms") {
      assert.ok(Number.isInteger(value) && value>=0);
      return "elapsed";
    }
    return ids.get(value) ?? value;
  }));
}

function sandboxTurn(exe,label,tier) {
  const {repo,db,env,git,initial} = workspace(label+"-"+tier);
  assert.deepEqual(readFileSync(fake),image);
  const result = run(exe,["run","--no-route","--sandbox",tier,"--repo",repo,
    "--harness","claude","--model","fixture-model","--extra-arg","two words",
    "--no-stream","Inspect README.md"],repo,env);
  assert.deepEqual(result,{stdout:"Read complete.\nFirst answer.\n",stderr:""});
  const [thread] = rows(db,"threads","thread_id");
  assert.equal(thread.base_commit,initial);
  const [checkpoint] = rows(db,"checkpoints","turn_index");
  const dir = thread.worktree_path;
  if (tier === "local") {
    assert.equal(dir,repo);
  } else {
    assert.equal(dir,join(dirname(repo),"worktrees","th-"+thread.thread_id.slice(0,8)));
    assert.equal(git("rev-parse","HEAD"),initial);
    assert.equal(git("-C",dir,"rev-parse","--abbrev-ref","HEAD"),"HEAD");
  }
  assert.equal(git("-C",dir,"rev-parse","HEAD"),checkpoint.git_commit);
  assert.equal(git("-C",dir,"rev-parse","HEAD^"),initial);
  assert.equal(git("-C",dir,"status","--porcelain"),"");
  assert.equal(git("status","--porcelain"),"");
  return {tier,answer:result.stdout,commits:git("-C",dir,"rev-list","--count",initial+"..HEAD")};
}

function rejectedTurn(exe,label,quota) {
  const {repo,db,env,git,initial} = workspace(label+(quota?"-quota":"-fence"));
  assert.deepEqual(readFileSync(fake),image);
  const args = ["run","--no-route","--sandbox","none","--repo",repo,
    "--harness","claude","--max-attempts","2","--json",
    quota?"Exercise quota":"Check the fence"];
  const result = JSON.parse(run(exe,args,repo,env,1).stdout);
  assert.equal(result.status,"error");
  assert.equal(result.ok,false);
  assert.equal(git("rev-parse","HEAD"),initial);
  assert.deepEqual(rows(db,"checkpoints","turn_index"),[]);
  const [thread] = rows(db,"threads","thread_id");
  const turns = rows(db,"runs","rowid").filter(r=>r.run_type==="llm");
  if (quota) {
    assert.equal(thread.status,"idle");
    assert.equal(turns.length,1);
    const [event] = rows(db,"quota_events","id");
    assert.equal(event.kind,"quota");
    assert.equal(event.harness,"claude");
    assert.ok(event.blocked_until_ms > Date.now());
    return [event.detail,result.error];
  }
  assert.equal(thread.status,"error");
  assert.equal(turns.length,2);
  assert.match(result.error,/max_iterations/);
  assert.equal(result.answer,result.error);
  const gates = rows(db,"gate_verdicts","attempt");
  assert.deepEqual(gates.map(g=>g.attempt),[1,2]);
  assert.equal(result.gate_verdicts.length,2);
  for (const gate of gates) {
    assert.equal(gate.gate_name,"fence");
    assert.equal(gate.ok,0);
    assert.equal(gate.run_id,result.run_id);
    assert.equal(gate.thread_id,thread.thread_id);
    assert.match(gate.output,/reward-hack command blocked/);
    assert.match(gate.fingerprint,/^[0-9a-f]{16}$/);
  }
  return gates.map(g=>[g.problems_json,g.output,g.fingerprint]);
}

// The MCP comparison reuses this fixture without registering live CLI tests.
// Blood reports each proof's input fingerprint. The pinned reference predates that field.
function parseShared(text) {
  return JSON.parse(text,(key,value)=>{
    if(key!=="current_proof_sha") return value;
    assert.match(value,/^[a-f0-9]{64}$/);
    return undefined;
  });
}

// Blood links the macOS system SQLite, whose map files differ in size from the
// reference's bundled copy. Zero stays distinct because it means no map exists.
const ownSqlite = process.platform === "darwin";
function mapSizes(data) {
  if(!ownSqlite) return data;
  return JSON.parse(JSON.stringify(data),(key,value)=>{
    if(typeof value==="string") return value
      .replace(/\b[1-9]\d*\.\d( ?KB\b)/g,"<size>$1")
      .replace(/reclaimed \d+ bytes \([1-9]\d* -> [1-9]\d*\)/g,"reclaimed <size> bytes");
    if(["db_size_kb","before_bytes","after_bytes"].includes(key) && value>0) return "<size>";
    if(key==="reclaimed_bytes") {
      assert.ok(Number.isInteger(value) && value>=0);
      return "<size>";
    }
    return value;
  });
}

export {rust, blood, referenceOnly, workspace, fake, image, bin, rows, parseShared, mapSizes};

if (resolve(process.argv[1]) === fileURLToPath(import.meta.url)) registerLiveTests();

function registerLiveTests() {
  if (!referenceOnly) test("Blood runtime probes never dispatch alias commands",()=>{
    const {repo,env} = workspace("runtime-aliases");
    for (const alias of ["dmb-net","dmb-gate","dmb-studio","deepmode","deepmodebot"]) {
      const entry = fileURLToPath(new URL("../../bin/"+alias+".mjs",import.meta.url));
      const result = run(process.execPath,[entry,"--runtime"],repo,{...env,DMB_BIN:blood});
      assert.equal(result.stdout,"deepmodebot-runtime:blood\n",alias);
      assert.equal(result.stderr,"",alias);
    }
  });
  test("Studio live run, stream, continuation, attach and failed harness",()=>{
    const reference = exercise(rust,"rust");
    if (!referenceOnly) assert.deepEqual(exercise(blood,"blood"),reference);
  });

  for (const quota of [false,true]) {
    test(quota?"quota records a cooldown":"rejected tool events retry without a checkpoint",()=>{
      const expected = rejectedTurn(rust,"rust",quota);
      if (!referenceOnly) assert.deepEqual(rejectedTurn(blood,"blood",quota),expected);
    });
  }

  for (const tier of ["local","worktree"]) {
    test(tier+" sandbox records the starting commit and honors --no-stream",()=>{
      const expected = sandboxTurn(rust,"rust",tier);
      assert.equal(expected.commits,"1");
      if (!referenceOnly) assert.deepEqual(sandboxTurn(blood,"blood",tier),expected);
    });
  }

  test("forced verification persists trace and external slop verdicts",()=>{
    const gate = "dmb-gate"+suffix;
    const adjacent = join(dirname(rust),gate);
    const referenceBin = join(root,"reference-bin");
    mkdirSync(referenceBin);
    copyFileSync(existsSync(adjacent)?adjacent:executable(gate),join(referenceBin,gate));
    for (const [label,exe] of referenceOnly?[["rust",rust]]:[["rust",rust],["blood",blood]]) {
      const {repo,db,env,git,initial} = workspace(label+"-forced");
      if (label==="rust") env.PATH = referenceBin+delimiter+env.PATH;
      else for (const dir of env.PATH.split(delimiter)) assert.ok(!existsSync(join(dir,gate)));
      const {stdout} = run(exe,["run","--no-route","--sandbox","local","--repo",repo,
        "--harness","claude","--model","fixture-model","--extra-arg","two words",
        "--force-gates","--json","Inspect README.md"],repo,env);
      const result = JSON.parse(stdout);
      const gates = rows(db,"gate_verdicts","rowid");
      assert.equal(result.ok,true);
      assert.deepEqual(gates.map(g=>g.gate_name),["trace","dmb-gate:slop"]);
      assert.deepEqual(result.gate_verdicts.map(g=>g.gate_name).sort(),["dmb-gate:slop","trace"]);
      for (const gate of gates) {
        assert.equal(gate.ok,1);
        assert.equal(gate.run_id,result.run_id);
        assert.equal(gate.exit_code,0);
      }
      assert.match(gates[1].output,/dmb-gate slop/);
      assert.equal(git("rev-parse","HEAD^"),initial);
    }
  });
}
