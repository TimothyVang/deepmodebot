// node native/blood/reverify.test.mjs .scratch/dmb-blood.exe [dmb]
// Only Rust creates the fixtures. Both candidates run the same local Git proofs.
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {existsSync,readFileSync,symlinkSync,writeFileSync} from "node:fs";
import {join} from "node:path";
import test from "node:test";
import {bin,blood,parseShared,referenceOnly,rows,rust,workspace} from "./live.test.mjs";

if(process.platform!=="win32") symlinkSync("/bin/sh",join(bin,"sh"));
const stale = "--stale-only", pending = "--include-pending";

function compare(name,proofs,exercise) {
  test("spec reverify-all "+name,()=>{
    function invoke(exe,label) {
      const {repo,env} = workspace("reverify-"+name.split(" ")[0]+"-"+label);
      const records = [];
      const db = join(repo,".scratch","spec-rubric","bulk.db");
      function cli(program,command,args=[],status=0) {
        const flags = ["spec",command,"--root",repo,"--slug","bulk",...args];
        const result = spawnSync(program,flags,{
          cwd:repo,env,encoding:"utf8",input:"",windowsHide:true,timeout:30000,
        });
        if(result.error) throw result.error;
        assert.equal(result.status,status,[program,...flags,result.stdout,result.stderr].join(" "));
        return {status,stdout:result.stdout,stderr:result.stderr};
      }
      const setup = (...args)=>cli(rust,...args);
      setup("init",["--title","Bulk proof fixture",...proofs.flatMap((proof,i)=>
        ["--spec","S"+(i+1)+"|Check fixture "+(i+1)+"|"+proof])]);
      function run(args,expected,ids=[]) {
        const before = rows(db,"events","id");
        const prior = rows(db,"specs","id");
        const result = cli(exe,"reverify-all",[...args,"--json"],expected);
        records.push(result);
        const events = rows(db,"events","id");
        const specs = rows(db,"specs","id");
        if(expected===2) {
          assert.deepEqual(events,before);
          assert.deepEqual(specs,prior);
          return result.stderr;
        }
        const report = parseShared(result.stdout);
        result.stdout = report;
        assert.equal(report.ok,expected===0);
        assert.equal(report.execution.stale_only,args.includes(stale));
        assert.equal(report.execution.jobs,args.includes("--jobs")?Number(args[args.indexOf("--jobs")+1]):1);
        assert.deepEqual(report.reverified.map(item=>item.id),ids);
        assert.deepEqual(report.board,JSON.parse(setup("status",["--json"]).stdout));
        assert.deepEqual(report.board.tampered_ids,[]);
        assert.deepEqual(events.slice(0,before.length),before);
        const added = events.slice(before.length);
        assert.deepEqual(added.map(e=>e.spec_id),ids);
        for(const [i,row] of specs.entries()) {
          if(!ids.includes(row.id)) {
            assert.deepEqual(row,prior[i]);
            continue;
          }
          const event = added.find(e=>e.spec_id===row.id);
          assert.equal(event.score,row.score);
          assert.equal(row.rounds,prior[i].rounds+1);
          if(row.status==="verified") {
            assert.equal(event.action,"verify-pass");
            assert.equal(row.verified_tree_sha,report.board.current_tree_sha);
            const receipt = JSON.parse(row.proof_receipt);
            assert.equal(receipt.kind,row.proof_kind);
            assert.equal(event.detail,(receipt.output_sha256 ?? receipt.artifact_sha256).slice(0,16));
            records.push(receipt);
          } else {
            assert.equal(event.action,"verify-fail");
            assert.equal(row.proof_receipt,"");
            assert.equal(row.gap_to_100,event.detail);
          }
        }
        records.push(added);
        return report;
      }
      exercise({repo,setup,run,db});
      return JSON.parse(JSON.stringify(records,(key,value)=>{
        if(["elapsed_ms","wait_ms"].includes(key)) {
          assert.ok(Number.isInteger(value) && value>=0);
          return "<duration>";
        }
        if(["verified_at","created_at"].includes(key)) {
          assert.ok(Number.isFinite(value) && value>0);
          return "<time>";
        }
        if(["current_tree_sha","verified_tree_sha"].includes(key) && value!=="") {
          assert.match(value,/^[a-f0-9]{64}$/);
          return "<tree>";
        }
        return value;
      }));
    }
    const reference = invoke(rust,"rust");
    if(!referenceOnly) assert.deepEqual(invoke(blood,"blood"),reference);
  });
}

const counted = "cmd:git ls-files README.md >> .scratch/executions.txt";
compare("deduplicates shared evidence and skips fresh or pending rows",[
  counted,counted,"cmd:git grep -q ready README.md",
],({repo,setup,run,db})=>{
  const path = join(repo,".scratch","executions.txt");
  const count = ()=>existsSync(path)?readFileSync(path,"utf8").trim().split(/\r?\n/).length:0;
  assert.equal(run([],1).execution.unique_commands,0);
  assert.equal(run([stale],1).execution.requested_commands,0);
  assert.equal(count(),0);
  const first = run([stale,pending],1,["S1","S2","S3"]);
  assert.equal(first.execution.requested_commands,3);
  assert.equal(first.execution.unique_commands,2);
  assert.equal(count(),1);
  const [a,b] = rows(db,"specs","id");
  assert.notEqual(a.receipt_sha256,b.receipt_sha256);
  assert.equal(run([stale],1,["S3"]).execution.unique_commands,1);
  assert.equal(count(),1);
  writeFileSync(join(repo,"README.md"),"Local fixture ready\n");
  const recovered = run([stale],0,["S1","S2","S3"]);
  assert.equal(recovered.board.verified_fresh,3);
  assert.equal(count(),2);
  run([stale],0);
  assert.equal(count(),2);
  const full = run([],0,["S1","S2","S3"]);
  assert.equal(full.execution.unique_commands,2);
  assert.equal(count(),3);
  setup("pause",["--reason","Review results"]);
  assert.match(run([stale],2),/board paused/);
  assert.match(run([pending],2),/board paused/);
  assert.equal(count(),3);
});

compare("artifacts reuse approval only until content changes",[
  "artifact:README.md",
],({repo,setup,run})=>{
  run([pending],1);
  setup("verify",["--id","S1","--critic-verdict","approve","--critic-notes",
    "README contains the expected disposable local fixture text."]);
  assert.equal(run([],0,["S1"]).execution.unique_commands,0);
  writeFileSync(join(repo,"README.md"),"Revised local fixture\n");
  const changed = run([stale],1,["S1"]);
  assert.match(changed.reverified[0].output_tail,/artifact changed; fresh critic approval required/);
  assert.equal(changed.board.specs[0].score,50);
  run([stale,pending],1);
});

const commands = ["git grep -q ready README.md","git ls-files README.md","git grep fixture README.md"];
const policy = commands.map(command=>({command,effect:"read-only"}));
compare("plans validate dependencies and skip a consumer after failure",commands.map(c=>"cmd:"+c),({repo,run})=>{
  const args = [pending,"--jobs","2","--execution-plan",".scratch/plan.json"];
  function plan(entries) {
    writeFileSync(join(repo,".scratch","plan.json"),JSON.stringify(entries));
  }
  for(const [declarations,error] of [
    [[{command:"git status"}],/unknown command/],
    [[policy[0],policy[0]],/duplicate execution plan command/],
    [[{...policy[0],depends_on:["git status"]}],/unknown proof dependency/],
    [[{...policy[0],resources:[" "]}],/empty execution resource/],
    [[{...policy[0],depends_on:[commands[1]]},{...policy[1],depends_on:[commands[0]]}],/cyclic proof dependencies/],
  ]) {
    plan(declarations);
    assert.match(run(args,2),error);
  }
  assert.match(run(["--jobs","33"],2),/--jobs must be/);
  assert.match(run(["--timeout","0"],2),/--timeout must be/);
  plan([policy[0],{...policy[1],resources:["index"]},{...policy[2],depends_on:[commands[0]]}]);
  assert.match(run([...args,stale],2),/omit --stale-only/);
  const failed = run(args,1,["S1","S2","S3"]);
  assert.deepEqual(failed.reverified.map(r=>r.passed),[false,true,false]);
  assert.match(failed.reverified[2].output_tail,/exit 125.*proof prerequisite failed; command not executed/);
  writeFileSync(join(repo,"README.md"),"Local fixture ready\n");
  const passed = run(args,0,["S1","S2","S3"]);
  assert.equal(passed.board.verified_fresh,3);
  assert.equal(passed.execution.unique_commands,3);
});
