// node native/blood/verify.test.mjs .scratch/dmb-blood.exe [dmb]
// Rust creates each board and independently reads back proof receipts.
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {existsSync,readFileSync,symlinkSync,writeFileSync} from "node:fs";
import {join} from "node:path";
import test from "node:test";
import {bin,blood,parseShared,referenceOnly,rows,rust,workspace} from "./live.test.mjs";

if(process.platform!=="win32") symlinkSync("/bin/sh",join(bin,"sh"));
const sha = value=>createHash("sha256").update(value).digest("hex");

function compare(name,specs,exercise) {
  test("spec verify "+name,()=>{
    function invoke(exe,label) {
      const {repo,env} = workspace("verify-"+name.split(" ")[0]+"-"+label);
      const slug = "proof";
      const dir = join(repo,".scratch","spec-rubric");
      const db = join(dir,slug+".db");
      const records = [];
      function cli(program,args,code=0) {
        const result = spawnSync(program,args,{
          cwd:repo,env,encoding:"utf8",input:"",timeout:30000,windowsHide:true,
        });
        if(result.error) throw result.error;
        assert.equal(result.status,code,[program,...args,result.stdout,result.stderr].join(" "));
        return {status:result.status,stdout:result.stdout,stderr:result.stderr};
      }
      cli(rust,["spec","init","--root",repo,"--slug",slug,"--title","Local proof fixture",...specs]);
      const state = ()=>JSON.parse(cli(rust,["spec","status","--slug",slug,"--json"]).stdout);
      function verify(id,code,args=[]) {
        const previous = rows(db,"specs","id");
        const events = rows(db,"events","id");
        const result = cli(exe,["spec","verify","--root",repo,"--slug",slug,"--id",id,"--json",...args],code);
        records.push(result);
        const stored = rows(db,"specs","id");
        const after = rows(db,"events","id");
        if(code===2) {
          assert.deepEqual(stored,previous);
          assert.deepEqual(after,events);
          return result.stderr;
        }
        const report = parseShared(result.stdout);
        result.stdout = report;
        assert.equal(report.ok,code===0);
        assert.equal(report.verify.passed,report.ok);
        assert.equal(report.verify.id,id);
        assert.deepEqual(report.board,state());
        assert.equal(report.board.lock_ok,true);
        assert.deepEqual(report.board.tampered_ids,[]);
        assert.equal(readFileSync(join(dir,slug+".md"),"utf8")+"\n",cli(rust,["spec","status","--slug",slug]).stdout);
        const row = stored.find(item=>item.id===id);
        assert.equal(row.rounds,previous.find(item=>item.id===id).rounds+1);
        assert.equal(after.length,events.length+1);
        assert.deepEqual(after.slice(0,-1),events);
        const event = after.at(-1);
        assert.equal(event.spec_id,id);
        assert.equal(event.score,row.score);
        assert.equal(event.created_at,row.updated_at);
        assert.equal(event.action,report.ok?"verify-pass":"verify-fail");
        if(report.ok) {
          assert.equal(row.verified_tree_sha,report.board.current_tree_sha);
          assert.equal(row.score,100);
          assert.equal(row.status,"verified");
          assert.equal(row.receipt_sha256,sha(["dmb-spec-v1",slug,id,row.proof_kind,row.proof_cmd,
            row.proof_receipt,row.verified_tree_sha].join("|")));
          const receipt = JSON.parse(row.proof_receipt);
          assert.equal(receipt.kind,row.proof_kind);
          const digest = receipt.artifact_sha256 ?? receipt.output_sha256;
          assert.equal(event.detail,digest.slice(0,16));
          if(receipt.artifact) assert.equal(digest,sha(readFileSync(join(repo,receipt.artifact))));
          row.proof_receipt = receipt;
          // Already checked against the exact serialized receipt, timestamp and tree.
          row.receipt_sha256 = "<validated receipt digest>";
        } else {
          assert.equal(row.status,"open");
          assert.equal(row.proof_receipt,"");
          assert.equal(row.receipt_sha256,"");
          assert.equal(row.verified_tree_sha,"");
          assert.equal(event.detail,row.gap_to_100);
        }
        records.push({row,event});
        return {row,report};
      }
      exercise({repo,verify,state});
      return JSON.parse(JSON.stringify(records,(key,value)=>{
        if(["current_tree_sha","verified_tree_sha"].includes(key) && value!=="") {
          assert.match(value,/^[a-f0-9]{64}$/);
          return "<tree>";
        }
        if(["verified_at","updated_at","created_at"].includes(key)) {
          assert.ok(Number.isFinite(value) && value>0);
          return "<time>";
        }
        return value;
      }));
    }
    const reference = invoke(rust,"rust");
    if(!referenceOnly) assert.deepEqual(invoke(blood,"blood"),reference);
  });
}

compare("commands pass, stale and demote on failure",[
  "--spec","S1|Find fixture text|cmd:git grep fixture README.md",
  "--spec","S2|Recognize real test evidence|test:git ls-files README.md",
  "--spec","S3|Detect output file changes|cmd:git archive -o report.tar HEAD README.md",
],({repo,verify,state})=>{
  assert.match(verify("missing",2),/unknown spec id/);
  const passed = verify("S1",0);
  assert.match(passed.row.proof_receipt.output_tail,/Local fixture/);
  assert.equal(passed.report.board.verified_fresh,1);
  writeFileSync(join(repo,"README.md"),"Different text\n");
  assert.deepEqual(state().stale_ids,["S1"]);
  const failed = verify("S1",1);
  assert.equal(failed.row.score,50);
  assert.match(failed.row.gap_to_100,/proof command failed/);
  assert.match(verify("S2",1).row.gap_to_100,/test proof has missing/);
  assert.match(verify("S3",1).row.gap_to_100,/tree changed during proof execution/);
  assert.ok(existsSync(join(repo,"report.tar")));
});

compare("subchecks require independent successful commands",[
  "--spec","S1|Read tracked file|cmd:git grep -q fixture README.md",
  "--subcheck","S1|tracked|Tracked by Git|cmd:git ls-files --error-unmatch README.md",
  "--subcheck","S1|content|Expected content|cmd:git grep -q Local README.md",
  "--spec","S2|Reject duplicate|cmd:git ls-files README.md",
  "--subcheck","S2|same|Duplicate command|cmd:git ls-files README.md",
  "--spec","S3|Reject absent proof|cmd:git ls-files README.md",
  "--subcheck","S3|missing|No proof",
],({repo,verify})=>{
  const {row} = verify("S1",0);
  assert.deepEqual(row.proof_receipt.subchecks.map(item=>item.id),["tracked","content"]);
  assert.deepEqual(row.subchecks_json.map(item=>item.passed),[true,true]);
  assert.match(verify("S2",1).row.gap_to_100,/duplicate proof for subcheck same/);
  assert.match(verify("S3",1).row.gap_to_100,/missing or invalid independent subcheck/);
  writeFileSync(join(repo,"README.md"),"Updated fixture\n");
  const failed = verify("S1",1);
  assert.match(failed.row.gap_to_100,/subcheck content failed/);
  assert.deepEqual(failed.row.subchecks_json.map(item=>item.passed),[true,false]);
});

compare("artifacts and critic decisions require evidence",[
  "--spec","S1|Review local report|artifact:README.md",
  "--spec","S2|Review selected document|critic:review-document",
],({verify})=>{
  const approval = ["--critic-verdict","approve","--critic-notes","The synthetic README contains the required local fixture text."];
  assert.match(verify("S1",2),/requires --critic-verdict approve/);
  assert.match(verify("S1",2,["--critic-verdict","approve","--critic-notes","short"]),/requires --critic-notes/);
  assert.match(verify("S1",2,["--artifact","README.md",...approval]),/refusing --artifact override/);
  assert.equal(verify("S1",0,approval).row.proof_receipt.artifact,"README.md");
  assert.match(verify("S2",2,approval),/does not exist or is empty/);
  const critic = verify("S2",0,["--artifact","README.md",...approval]);
  assert.equal(critic.row.proof_receipt.critic_verdict,"approve");
  assert.equal(critic.report.board.passed,true);
});
