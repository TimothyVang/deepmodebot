// node native/blood/test_gates.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/test_gates.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {copyFileSync,existsSync,mkdirSync,readFileSync,renameSync,symlinkSync,writeFileSync} from "node:fs";
import {delimiter,dirname,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

const file = "src/math.cjs";
const spec = "eligible.test.cjs";
const old = "module.exports = function eligible(value) { return value > 4; };\n";
const fixed = old.replace("> 4",">= 4");
const suite = 'const test=require("node:test");\nconst assert=require("node:assert/strict");\n' +
  'const eligible=require("./src/math.cjs");\ntest("boundary",()=>assert.equal(eligible(4),true));\n';
const weak = suite.replace("eligible(4)","eligible(5)");

function normalize(key,value) {
  if (key === "created_at") {
    assert.ok(Number.isFinite(Date.parse(value)));
    return "<time>";
  }
  if (typeof value !== "string") return value;
  return value.replace(/(duration_ms[: ]+)\d+(?:\.\d+)?/g,"$1<time>")
    .replace(/arena-\d+-\d+/g,"arena-<run>");
}

function compare(gate,exercise) {
  test("test gate "+gate,()=>{
    function scenario(exe) {
      const {repo,env,git}=workspace("test-gate-"+gate);
      const records=[];
      const bin=env.PATH.split(delimiter)[0];
      if (process.platform === "win32") {
        if (!existsSync(join(bin,"node.exe"))) copyFileSync(process.execPath,join(bin,"node.exe"));
      } else if (!existsSync(join(bin,"node"))) symlinkSync(process.execPath,join(bin,"node"));
      env.GIT_AUTHOR_DATE=env.GIT_COMMITTER_DATE="2025-02-01T10:00:00Z";
      git("config","core.autocrlf","false");
      function write(path,body) {
        const target=join(repo,path);
        mkdirSync(dirname(target),{recursive:true});
        writeFileSync(target,body);
      }
      const read=path=>readFileSync(join(repo,path),"utf8");
      write(".gitignore","/.scratch/\n");
      write(file,old);
      git("add",".");
      git("commit","--amend","--reset-author","-qm","Initial fixture");
      const head=git("rev-parse","HEAD");
      function run(args,status=0,input="",plain=false) {
        const argv=["gate",gate,...args,"--root",repo,...(plain?[]:["--json"])];
        const result=spawnSync(exe,argv,{cwd:repo,env,input,encoding:"utf8",timeout:60000,windowsHide:true});
        if (result.error) throw result.error;
        const {stdout,stderr}=result;
        assert.equal(result.status,status,[exe,...argv,stdout,stderr].join(" "));
        const output=plain || (status===2 && !stdout.trim()) ? stdout : JSON.parse(stdout);
        records.push({output,status,stderr});
        if (typeof output==="object") assert.equal(output.ok,status===0);
        return output;
      }
      exercise({run,write,read,git,head});
      assert.equal(git("worktree","list","--porcelain").split("\n").filter(l=>l.startsWith("worktree ")).length,1);
      return {home:env.HOME,records:JSON.parse(JSON.stringify(records,normalize))};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    renameSync(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("f2p",({run,write,read})=>{
  const verify=["verify","--base","HEAD"];
  const worker=["--worker","w1"];
  run(["verify"],2);
  run(["freeze"],2);
  run(verify);
  run([...verify,"--timeout","0"],1);
  write(file,fixed);
  assert.match(run(verify,1).violations[0],/no-new-tests/);
  write(spec,suite);
  const frozen=run(["freeze",...worker]);
  assert.deepEqual(frozen.frozen_tests,[spec]);
  assert.deepEqual(JSON.parse(read(".scratch/f2p/w1.json")),{[spec]:createHash("sha256").update(suite).digest("hex")});
  run(["freeze",...worker],1);
  const result=run([...verify,...worker]);
  assert.deepEqual(result.new_tests,[spec]);
  assert.equal(result.base_result.runs[0].failed,1);
  assert.equal(result.head_result.runs[0].passed,1);
  write(spec,weak);
  assert.match(run([...verify,...worker],1).violations.join("\n"),/frozen-test-edited/);
  assert.match(run(verify,1).violations.join("\n"),/base-not-clean-failure/);
});

compare("arena",({run,write,git,head})=>{
  run(["run"],2);
  git("tag","broken",head);
  write(file,fixed);
  git("add",file);
  git("commit","-qm","Correct threshold");
  git("tag","also-fixed","HEAD");
  write(spec,suite);
  const args=["run","--base",head,"--test",spec,"--candidates"];
  run([...args,"HEAD"],1);
  run([...args,"HEAD","HEAD"],1);
  run([...args,"BASE","HEAD"],1);
  run([...args,"unknown","HEAD"],1);
  const result=run([...args,"broken","HEAD"]);
  assert.equal(result.base.status,"fail");
  assert.deepEqual(result.matrix,{broken:"fail",HEAD:"pass"});
  assert.deepEqual(result.ranking,["HEAD","broken"]);
  assert.deepEqual(result.failing,["broken"]);
  run([...args,"HEAD","also-fixed"],1);
  write("other/"+file,old);
  assert.deepEqual(run([...args,"other","HEAD"]).matrix,{other:"fail",HEAD:"pass"});
});

compare("mutate",({run,write,read,head})=>{
  const args=["run","--base","HEAD","--max-mutants","1","--seed","7","--min-score","100"];
  run(["run"],2);
  run(["run","--base","HEAD","--min-score","0"],2);
  run([...args,"--timeout","0"],1);
  write(file,fixed);
  write(spec,suite);
  const strong=run(args);
  assert.equal(strong.base,head);
  assert.equal(strong.score,1);
  assert.equal(strong.killed,1);
  assert.equal(strong.mutants[0].status,"killed");
  assert.equal(read(file),fixed);
  write(spec,weak);
  const survived=run(args,1);
  assert.equal(survived.score,0);
  assert.equal(survived.mutants[0].status,"survived");
  assert.equal(read(file),fixed);
  run([...args,"--test-cmd",'node -e "process.exit(1)"'],1);
});

compare("worker",({run,write,read,git,head})=>{
  const worker=["--worker","w1"];
  const init=["init-slice",...worker,"--owned","src/**,Cargo.toml"];
  run(["init-slice",...worker],1);
  const {ok,path,...manifest}=run(init);
  assert.equal(manifest.base_head,head);
  assert.deepEqual(JSON.parse(read(".scratch/slices/w1.json")),manifest);
  run(init,1);
  run([...init,"--force"]);
  const check=["check-write",...worker,"--path"];
  run([...check,file]);
  run([...check,".scratch/note.txt"],0,"",true);
  for (const target of ["README.md","../escape.rs",".scratch/slices/w1.json"]) run([...check,target],2);
  write(file,fixed);
  git("diff","--check");
  const cmd="git diff --check";
  const receipt={status:"DONE",files_touched:[file],checks_ran:[{cmd,exit_code:0}]};
  const input=JSON.stringify(receipt);
  const trace=".scratch/trace.jsonl";
  write(trace,[
    {type:"session",id:"1"},
    {type:"message",message:{role:"assistant",content:[{type:"toolCall",id:"c1",name:"bash",arguments:{command:cmd}}]}},
    {type:"message",message:{role:"toolResult",toolCallId:"c1",isError:false,details:{exitCode:0},content:"ok"}},
  ].map(row=>JSON.stringify(row)).join("\n"));
  const verify=["verify-receipt",...worker,"--strict","--transcript",trace];
  const stdin=[...verify,"--receipt-stdin"];
  const verified=run(stdin,0,input);
  assert.deepEqual(verified.actual_files,[file]);
  assert.deepEqual(verified.violations,[]);
  assert.deepEqual(verified.warnings,[]);
  write(".scratch/receipt.json",input);
  run([...verify,"--receipt-file",".scratch/receipt.json"]);
  write(".scratch/report.md","Worker report\n```json\n"+input+"\n```\n");
  run([...verify,"--from-text",".scratch/report.md"]);
  run(stdin,1,"malformed");
  run(stdin,1,JSON.stringify({...receipt,files_touched:[]}));
  run(stdin,1,JSON.stringify({...receipt,checks_ran:[{cmd:"git status",exit_code:0}]}));
});
