// node native/blood/quota.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/quota.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,readFileSync,renameSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

function compare(label,exercise) {
  test("quota "+label,()=>{
    function scenario(exe) {
      const {repo,env,git}=workspace("quota-"+label);
      const records=[];
      function write(file,body) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,body);
      }
      function stored(file) {
        const data=JSON.parse(readFileSync(join(repo,".scratch/quota-guard",file),"utf8"));
        records.push(data);
        return data;
      }
      function run(args,status=0,{plain=false,program=exe}={}) {
        const argv=plain ? args : [...args,"--json"];
        const proc=spawnSync(program,argv,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[program,...argv,stdout,stderr].join(" "));
        const output=plain || !stdout.trim() ? stdout : JSON.parse(stdout);
        records.push({output,stderr,status});
        return output;
      }
      const quota=(cmd,args=[],...rest)=>run(["quota",cmd,"--root",repo,...args],...rest);
      exercise({run,quota,repo,env,git,write,stored});
      return {home:env.HOME,records:JSON.parse(JSON.stringify(records,(key,value)=>{
        if (key==="updated_at" || key==="last_updated") {
          assert.ok(Number.isFinite(Date.parse(value)));
          return "<time>";
        }
        return value;
      }))};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    renameSync(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("ledger",({run,quota:q,env,stored,write})=>{
  run(["quota"],2,{plain:true});
  run(["quota","--help"],0,{plain:true});
  run(["quota","unknown"],2);
  const initial=q("status");
  assert.equal(initial.active_provider,"agy");
  assert.deepEqual(initial.failover_order,["agy","claude","codex"]);
  assert.equal(q("check").usage,null);
  write(".scratch/quota-guard/ledger.json","{");
  assert.deepEqual(q("status"),initial);
  const first=q("record",["--tokens","128","--cost-usd","0.25","--limit-usd","1"],0,{program:rust});
  assert.deepEqual(first,stored("ledger.json"));
  assert.deepEqual(q("check").usage,first.providers.agy);
  const next=q("record",["--provider","agy","--tokens","64","--cost-usd","0.75"]);
  assert.equal(next.providers.agy.requests,2);
  assert.equal(next.providers.agy.tokens,192);
  assert.equal(next.providers.agy.cost_usd,1);
  assert.ok(q("check",[],1).exhausted);
  q("check",[],1,{plain:true});
  q("record",["--provider","claude","--rate-limited"],0,{plain:true});
  assert.ok(q("check",["--provider","claude"],1).exhausted);
  assert.equal(q("failover").to,"codex");
  q("record",["--provider","codex","--cost-usd","54.125","--limit-usd","0"]);
  assert.ok(q("check").ok);
  const full=q("failover",[],1);
  assert.equal(full.to,null);
  assert.equal(full.active_provider,"codex");
  assert.ok(!full.switched);
  q("record",["--provider","claude","--tokens","700"]);
  q("failover",["--from","custom"],0,{plain:true});
  assert.equal(stored("ledger.json").providers.custom.requests,0);
  const final=q("status");
  assert.equal(final.active_provider,"claude");
  assert.deepEqual(q("status",[],0,{program:rust}),final);
  q("status",[],0,{plain:true});
  env.DEEPMODEBOT_SUBAGENT_DEPTH="1";
  assert.equal(q("check").outer_harness,"subagent");
  env.SWARM_ID="fixture";
  assert.equal(q("status").outer_harness,"swarm");
  env.TEAMWORK_ROLE="reviewer";
  assert.equal(q("status").outer_harness,"teamwork");
  const before=stored("ledger.json");
  for (const args of [["--tokens","-1"],["--cost-usd","NaN"],["--cost-usd","-0.5"],
    ["--limit-usd","inf"],["--limit-usd","invalid"],["--unknown"]]) q("record",args,2);
  q("check",["--unknown"],2);
  q("failover",["--from"],2,{plain:true});
  assert.deepEqual(stored("ledger.json"),before);
});

compare("checkpoint",({run,repo,git,env,write,stored})=>{
  env.GIT_AUTHOR_DATE=env.GIT_COMMITTER_DATE="2025-02-01T10:00:00Z";
  git("config","core.autocrlf","false");
  git("commit","--amend","--reset-author","-qm","Checkpoint baseline");
  const ck=(action,args=[],...rest)=>run(["quota","checkpoint",action,"--root",repo,"--slug","sample",...args],...rest);
  run(["quota","checkpoint"],2,{plain:true});
  run(["quota","checkpoint","save"],2);
  ck("missing",[],2);
  ck("save",["--slug","Bad_Slug"],2);
  ck("load",[],2);
  git("diff","--check");
  const args=["--done","Read fixture","Check whitespace","--finding","Needs coverage","--anchor","README.md:1",
    "--cmd-ok","git diff --check","--anchor","README.md:2"];
  const {checkpoint_path,...saved}=ck("save",args);
  assert.equal(checkpoint_path,join(repo,".scratch/quota-guard/sample-checkpoint.json"));
  assert.equal(saved.head_sha,git("rev-parse","--short","HEAD"));
  assert.deepEqual(saved.hotspot_anchors,["README.md:1","README.md:2"]);
  assert.deepEqual(saved,stored("sample-checkpoint.json"));
  write(".scratch/notes.md","Temporary notes\n");
  const fresh=ck("load");
  assert.equal(fresh.stale_tree,false);
  assert.deepEqual(ck("load",[],0,{program:rust}),fresh);
  write("notes.md","Untracked edit\n");
  assert.ok(ck("load").stale_tree);
  git("add","notes.md");
  write("README.md","New fixture\n");
  ck("save",["--done","Stage notes"],0,{program:rust,plain:true});
  assert.equal(ck("load").stale_tree,false);
  ck("load",[],0,{plain:true});
  write("README.md","Changed again\n");
  assert.ok(ck("load").stale_tree);
});

// Commands here are synthetic transcript data. No harness or runner is started.
const lines=rows=>rows.map(row=>JSON.stringify(row)).join("\n")+"\n";
const receipt=(...checks)=>"```json\n"+JSON.stringify({checks_ran:checks.map(([cmd,exit_code])=>({cmd,exit_code}))})+"\n```";
const text=value=>({type:"text",text:value});
const command=CommandLine=>({name:"run_command",args:{CommandLine}});
const result=(exit,output)=>({content:"Command exited with code "+exit+".\nCommand output:\n"+output});
const agy=[
  {step_index:1,tool_calls:[command("npm test"),command("git diff --check")]},
  result(1,"failed"),result(0,"clean"),
  {step_index:4,tool_calls:[command("npm test")]},result(1,"failed"),
  {step_index:6,tool_calls:[command("npm test")]},result(1,"failed"),
  {source:"MODEL",type:"PLANNER_RESPONSE",content:receipt(["npm test",0],["git diff --check",0])},
];

compare("trace",({run,write})=>{
  run(["trace-audit"],2,{plain:true});
  run(["trace-audit","--help"],0,{plain:true});
  run(["trace-audit","--bad"],2);
  const trace=(name,format="auto",status=0)=>run(["trace-audit",name,"--format",format],status);
  const omp=[{type:"session",id:"session-1"}];
  function bash(id,cmd,exitCode,output) {
    omp.push({type:"message",message:{role:"assistant",content:[{type:"toolCall",id,name:"bash",arguments:{command:cmd}}]}},
      {type:"message",message:{role:"toolResult",toolCallId:id,details:{exitCode},isError:exitCode!==0,content:[text(output)]}});
  }
  for (let i=1;i<=3;i++) bash("b"+i,"npm test",1,"Error after "+i+" ms at 0x12ab");
  write("omp.jsonl","\ufeff"+lines(omp));
  assert.equal(trace("omp.jsonl").unresolved_loops,1);
  bash("b4","npm test",0,"passed");
  bash("b5","npm run lint || true",0,"failed");
  omp.push({type:"message",message:{role:"assistant",content:[text(receipt(["absent",1])),
    text(receipt(["npm test",0],["npm run lint",0],["git status",0]))]}});
  write("omp.jsonl",lines(omp));
  const resolved=trace("omp.jsonl","omp");
  assert.deepEqual(resolved,{ok:true,format:"omp",events:5,loops:1,unresolved_loops:0,unmatched_claims:2});
  const claude=[
    {type:"assistant",message:{content:[
      {type:"tool_use",id:"a",name:"Bash",input:{command:"npm test",run_in_background:true}},
      {type:"tool_use",id:"b",name:"PowerShell",input:{command:"git status"}},
      {type:"tool_use",id:"c",name:"Bash",input:{command:"git diff --check"}}]}},
    {type:"user",message:{content:[
      {type:"tool_result",tool_use_id:"b",is_error:true,content:"Exit code 1\nNo changes"},
      {type:"tool_result",tool_use_id:"a",is_error:false,content:"Started"},
      {type:"tool_result",tool_use_id:"c",is_error:false,content:[text("Clean")]}]}},
    {type:"assistant",message:{content:[text(receipt(["npm test",0],["git status",1],["git diff --check",0]))]}},
  ];
  write("claude.jsonl",lines(claude));
  assert.equal(trace("claude.jsonl").unmatched_claims,1);
  assert.deepEqual(trace("claude.jsonl","claude"),trace("claude.jsonl"));
  write("agy.jsonl",lines(agy));
  assert.deepEqual(trace("agy.jsonl"),{ok:true,format:"antigravity",events:4,loops:1,unresolved_loops:1,unmatched_claims:1});
  trace("agy.jsonl","unknown",1);
  for (const data of ["","\n{\n","{}\n[]\n","{}\n",lines([omp[0],claude[0]]),Buffer.from([255,254])]) {
    write("invalid.jsonl",data);
    assert.equal(trace("invalid.jsonl","auto",1).ok,false);
  }
});

compare("transcripts",({run,write})=>{
  const audit=(args=[],...rest)=>run(["quota","audit-transcripts","--brain-dir","brain",...args],...rest);
  run(["quota","audit-transcripts"],2);
  audit([],2);
  const parent="11111111-1111-4111-8111-111111111111";
  const child="22222222-2222-4222-8222-222222222222";
  const trace=(id,data)=>write("brain/"+id+"/.system_generated/logs/transcript.jsonl",data);
  const spawn=(Role,TypeName,Model)=>({name:"invoke_subagent",args:{Role,TypeName,Model}});
  const reviews=Array.from({length:11},(_,i)=>spawn("reviewer_"+i,"reviewer","inherit"));
  trace(parent,lines([...agy,{content:"Child "+child,tool_calls:[...reviews,spawn("scout_r2","scout","flash")]}]));
  trace(child,lines([{content:"Parent "+parent,tool_calls:[spawn("implement","worker","flash_lite")]}]));
  trace("unrelated","bad json\n");
  write("brain/empty/notes.txt","No transcript\n");
  const selected=audit(["--conv-id",parent]);
  assert.equal(selected.conversations_scanned,2);
  assert.equal(selected.subagent_spawns,13);
  assert.equal(selected.warnings.length,5);
  assert.equal(selected.respawn_hits,1);
  assert.deepEqual(selected.trace_findings.map(item=>item.conversation),[parent,child]);
  const all=audit();
  assert.equal(all.conversations_scanned,3);
  assert.ok(all.trace_findings.some(item=>item.parse_error));
  assert.deepEqual(audit(["--conv-id","missing"]),all);
  audit([],0,{plain:true});
});
