// node native/blood/prove.test.mjs .scratch/dmb-blood.exe [dmb]
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {copyFileSync,existsSync,readFileSync,symlinkSync,writeFileSync} from "node:fs";
import {join} from "node:path";
import test from "node:test";
import {bin,blood,parseShared,referenceOnly,rows,rust,workspace,moveFolder} from "./live.test.mjs";

if(process.platform!=="win32") symlinkSync("/bin/sh",join(bin,"sh"));
const baseline = "def score(n):\n    return n\n";
const staged = "def score(n):\n    if n < 0: return 0\n    return n\n";
const working = "def score(n):\n    if n < 0: return 0\n    if n > 5: return 5\n    return n\n";
const session = "fixture-proof";

function normalize(key,value) {
  if(["verified_at","updated_at","created_at","paused_at"].includes(key) && value!==0) {
    assert.ok(Number.isFinite(value) && value>0);
    return "<time>";
  }
  if(key==="observed_utc") {
    assert.ok(Number.isFinite(Date.parse(value)));
    return "<date>";
  }
  if(["wait_ms","elapsed_ms"].includes(key)) {
    assert.ok(Number.isInteger(value) && value>=0);
    return "<duration>";
  }
  return value;
}

function compare(label,exercise) {
  test("deepwork "+label,()=>{
    const {repo,env,git} = workspace("proof-"+label);
    const scratch = join(repo,".scratch");
    const db = join(scratch,"spec-rubric","score.db");
    const receipt = join(scratch,"code-quality","receipt.json");
    const write = text=>writeFileSync(join(repo,"score.py"),text);
    writeFileSync(join(repo,".gitignore"),"/.scratch/\n");
    write(baseline);
    git("add",".");
    git("commit","-qm","Track score");
    function scenario(exe) {
      const records = [];
      function run(program,args,status=0,extra={}) {
        const result = spawnSync(program,args,{cwd:repo,env:{...env,...extra},timeout:30000,input:"",encoding:"utf8",windowsHide:true});
        if(result.error) throw result.error;
        assert.equal(result.status,status,[program,...args,result.stdout,result.stderr].join(" "));
        assert.equal(result.stderr,"");
        return result.stdout.replaceAll("\r\n","\n");
      }
      const setup = (...args)=>run(rust,["spec",...args,"--root",repo,"--slug","score"]);
      function init(proof="git grep -q score -- score.py") {
        setup("init","--title","Check score","--session",session,
          "--spec","S1|Find the score function|cmd:"+proof,
          "--spec","S2|Track score code|cmd:git ls-files --error-unmatch score.py");
      }
      function cli(sub,args=[],{plain=false,status=0,extra={}}={}) {
        const before = existsSync(receipt)?readFileSync(receipt,"utf8"):null;
        const output = run(exe,[sub,"--root",repo,...args,...(plain?[]:["--json"])],status,extra);
        const after = existsSync(receipt)?readFileSync(receipt,"utf8"):null;
        if(sub==="checkpoint") assert.equal(after,before);
        if(plain) { records.push(output); return output; }
        const data = parseShared(output);
        assert.equal(data.ok,status===0);
        const cq = data.code_quality;
        assert.equal(cq.receipt_error,null);
        if(cq.receipt_recorded) {
          assert.equal(sub,"prove");
          assert.deepEqual(cq.receipt,JSON.parse(after));
          assert.equal(cq.receipt.staged,args.includes("--staged"));
        } else assert.equal(cq.receipt,null);
        if(sub==="prove") {
          assert.equal(data.spec_exit,status);
          if(exe===rust) {
            assert.ok(!Object.hasOwn(data,"delivery") && !Object.hasOwn(data,"delivery_error"));
            data.delivery=null;
            data.delivery_error=null;
          } else {
            assert.equal(data.delivery,null);
            assert.equal(data.delivery_error,null);
          }
          if(data.spec_error?.startsWith("{")) {
            assert.deepEqual(parseShared(data.spec_error),data.spec);
            data.spec_error = parseShared(data.spec_error);
          }
        }
        if(existsSync(db)) {
          const board = parseShared(setup("status","--json"));
          assert.equal(board.lock_ok,true);
          assert.deepEqual(board.tampered_ids,[]);
          if(sub==="checkpoint" || data.spec?.board) assert.deepEqual(sub==="checkpoint"?data.board:data.spec.board,board);
          records.push(rows(db,"events","id"));
        }
        records.push(data);
        return data;
      }
      exercise({init,cli,setup,write,git});
      return JSON.parse(JSON.stringify(records,normalize));
    }
    const expected = scenario(rust);
    if(referenceOnly) return;
    if(existsSync(scratch)) moveFolder(scratch,join(env.HOME,"rust-scratch"));
    write(baseline);
    git("add","score.py");
    // Rust's JSON capture requires the installed executable name.
    const candidate = join(env.HOME,process.platform==="win32"?"dmb.exe":"dmb");
    copyFileSync(blood,candidate);
    assert.deepEqual(scenario(candidate),expected);
  });
}

compare("checkpoint",({init,cli,setup,write,git})=>{
  assert.match(cli("checkpoint",["--help"],{plain:true}),/Usage: dmb checkpoint/);
  const idle = cli("checkpoint");
  assert.equal(idle.board,null);
  assert.equal(idle.paused,false);
  init();
  write(staged);
  git("add","score.py");
  write(working);
  const snapshot = cli("checkpoint",["--session",session,"--staged","--base","HEAD"]);
  assert.equal(snapshot.slug,"score");
  assert.equal(snapshot.code_quality.files_compared,1);
  assert.equal(snapshot.code_quality.receipt_recorded,false);
  assert.match(cli("checkpoint",["--slug","score"],{plain:true}),/Code quality:/);
  setup("pause","--reason","Review score");
  assert.equal(cli("checkpoint",["--slug","score"]).paused,true);
  assert.match(cli("checkpoint",[],{plain:true}),/Board state: PAUSED/);
});

compare("prove",({init,cli,write,git})=>{
  assert.match(cli("prove",["--help"],{plain:true}),/Usage: dmb prove/);
  init();
  const single = cli("prove",["--id=S1","--slug","score","--timeout","10"]);
  assert.equal(single.spec.verify.id,"S1");
  assert.equal(single.code_quality.receipt_recorded,false);
  const remaining = cli("prove",["--session",session]);
  assert.deepEqual(remaining.spec.reverified.map(r=>r.id),["S2"]);
  assert.equal(remaining.spec.execution.stale_only,true);
  assert.deepEqual(cli("prove",[],{extra:{CODEX_THREAD_ID:session}}).spec.reverified,[]);
  const full = cli("prove",["--rerun","--slug","score"]);
  assert.equal(full.spec.execution.stale_only,false);
  assert.deepEqual(full.spec.reverified.map(r=>r.id),["S1","S2"]);
  write(staged);
  git("add","score.py");
  write(working);
  const index = cli("prove",["--slug","score","--id","S1","--staged","--base","HEAD"]);
  assert.equal(index.code_quality.receipt_recorded,true);
  const tree = cli("prove",["--slug","score"]);
  assert.notEqual(tree.code_quality.receipt.code_tree_sha,index.code_quality.receipt.code_tree_sha);
  assert.equal(cli("checkpoint").code_quality.receipt_recorded,false);
  assert.match(cli("prove",["--slug","score","--id","S1"],{plain:true}),/Code quality \(receipt refreshed\)/);
});

compare("failure",({init,cli,write})=>{
  init("git grep -q missing_value -- score.py");
  write(staged);
  const failed = cli("prove",["--slug","score","--id","S1"],{status:1});
  assert.equal(failed.spec.verify.passed,false);
  assert.equal(failed.code_quality.receipt_recorded,true);
  const missing = cli("prove",["--slug","score","--id","absent"],{status:2});
  assert.equal(missing.spec,null);
  assert.match(missing.spec_error,/unknown spec id/);
});
