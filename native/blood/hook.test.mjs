// node native/blood/hook.test.mjs .scratch/dmb-blood.exe [dmb]
// Rust prepares the disposable boards. Both binaries inspect the same state.
import assert from "node:assert/strict";
import {assertSpawned} from "./fixture.mjs";
import {spawn,spawnSync} from "node:child_process";
import {existsSync,mkdirSync,readFileSync,writeFileSync,symlinkSync} from "node:fs";
import {join} from "node:path";
import test from "node:test";
import {setTimeout as delay} from "node:timers/promises";
import {bin,blood,mapSizes,referenceOnly,rust,workspace,moveFolder} from "./live.test.mjs";

if(process.platform!=="win32") symlinkSync("/bin/sh",join(bin,"sh"));

function fixture(label) {
  const {repo,env} = workspace("hook-"+label);
  const options = {cwd:repo,env,windowsHide:true,timeout:30000};
  function run(exe,args,expected=0) {
    const result = spawnSync(exe,args,{...options,input:"",encoding:"utf8"});
    if(result.error) throw result.error;
    const {stdout,stderr,status} = result;
    assert.equal(status,expected,[exe,...args,stdout,stderr].join(" "));
    return {status,stderr,stdout:expected===0 ? JSON.parse(stdout) : stdout};
  }
  function check(event,args=[],block=false) {
    const command = ["spec","hook-check","--root",repo,...(event?["--event",event]:[]),...args];
    const expected = run(rust,command,event?0:2);
    if(!referenceOnly) {
      const hint="Run: dmb spec init --root . --slug ";
      if(event==="pre-write" && expected.stdout.reason?.includes(hint)) {
        expected.stdout.reason=expected.stdout.reason.replace(hint,"Run: dmb start --root . --slug ")+
          " --owned-file <path>. Repeat --owned-file for each task path. Edit and run dmb prove in the returned worktree.";
      }
      assert.deepEqual(run(blood,command,event?0:2),expected);
    }
    if(!event) return expected.stderr;
    assert.equal(expected.stdout.block,block,JSON.stringify(expected.stdout));
    assert.equal(Boolean(expected.stdout.reason),block);
    return expected.stdout;
  }
  function setup(command,...args) {
    return run(rust,["spec",command,"--root",repo,"--slug","hook-board",...args,"--json"]).stdout;
  }
  function init(proof="git grep -q fixture README.md") {
    setup("init","--session","fixture-session","--title","Local hooks","--spec","S1|Check README|cmd:"+proof);
  }
  return {repo,options,check,setup,init};
}

const dirty = ["--require-board","--dirty","--command","git commit"];
const write = ["--target","README.md","--require-board"];

test("spec hook-check enforces required boards and protects spec data",()=>{
  const {repo,check} = fixture("missing");
  assert.match(check(null),/--event is required/);
  assert.match(check("unexpected",[],true).reason,/unknown hook event/);
  check("pre-write",["--target","README.md"]);
  const required = check("pre-write",[...write,"--session","my:long-session-name"],true);
  assert.match(required.reason,/--session mylong-session-name/);
  for(const path of [".scratch","./.scratch/log.txt",join(repo,".scratch","log.txt")]) {
    check("pre-write",["--target",path,"--require-board"]);
  }
  for(const path of [".scratch/spec-rubric",".scratch/spec-rubric/example.db",
    join(repo,".scratch","spec-rubric","sessions","one.json")]) {
    assert.match(check("pre-write",["--target",path],true).reason,/anti-tamper/);
  }
  for(const event of ["pre-ship","stop"]) {
    check(event,["--dirty"]);
    check(event,["--require-board"]);
    check(event,[...dirty,"--session","unbound"],true);
  }
});

test("spec hook-check resolves strict sessions and distinguishes paused, blocked and verified boards",()=>{
  const {repo,check,init,setup} = fixture("states");
  init();
  const other = ["--session","other"];
  const strict = [...other,"--strict-session"];
  assert.equal(check("pre-write",[...write,...other]).slug,"hook-board");
  assert.equal(check("pre-write",[...write,...strict],true).slug,undefined);
  assert.equal(check("pre-write",[...write,"--session=fixture-session","--strict-session"]).slug,"hook-board");
  assert.equal(check("pre-write",[...write,...strict,"--slug","hook-board"]).slug,"hook-board");
  for(const event of ["pre-ship","stop"]) {
    assert.equal(check(event,[...dirty,...strict],true).slug,undefined);
    const open = check(event,[...dirty,...other],true);
    assert.equal(open.slug,"hook-board");
    assert.equal(open.verified_fresh,0);
    assert.equal(open.total,1);
  }
  setup("pause","--reason","Review pending");
  for(const event of ["pre-ship","stop"]) assert.match(check(event,dirty).status,/paused .*Review pending/);
  setup("resume");
  setup("block","--id","S1","--evidence","Pending local review","--unblock","Inspect README");
  check("pre-ship",dirty,true);
  assert.equal(check("stop",dirty).status,"specs 0/1 @100%");
  setup("verify","--id","S1");
  for(const event of ["pre-ship","stop"]) {
    const verified = check(event,dirty);
    assert.equal(verified.status,"specs 1/1 @100%");
    assert.equal(verified.verified_fresh,1);
  }
  writeFileSync(join(repo,"README.md"),"Changed after verification\n");
  for(const event of ["pre-ship","stop"]) assert.match(check(event,dirty,true).reason,/stale-only/);
});

const verifiers = referenceOnly ? [["Rust",rust]] : [["Rust",rust],["Blood",blood]];
for(const [label,verifier] of verifiers) test("spec hook-check observes a live "+label+" verification lock and its release",async()=>{
  const {repo,options,check,init} = fixture("lock-"+label);
  init('"'+process.execPath+'" .scratch/check.cjs');
  const scratch = join(repo,".scratch");
  // Wait inside a real proof so the verifier owns the platform lock during checks.
  writeFileSync(join(scratch,"check.cjs"),`
    const fs = require("node:fs");
    const assert = require("node:assert/strict");
    assert.match(fs.readFileSync("README.md","utf8"),/Local fixture/);
    fs.writeFileSync(".scratch/ready","");
    const deadline = Date.now()+15000;
    const timer = setInterval(()=>{
      if(fs.existsSync(".scratch/release")) clearInterval(timer);
      else if(Date.now()>deadline) process.exit(1);
    },25);
  `);
  const child = spawn(verifier,["spec","verify","--root",repo,"--slug","hook-board","--id","S1","--json"],
    {...options,stdio:["ignore","pipe","pipe"]});
  let log = "";
  for(const pipe of [child.stdout,child.stderr]) pipe.on("data",chunk=>{ log += chunk; });
  const stopped = new Promise((resolve,reject)=>{
    child.once("error",reject);
    child.once("close",resolve);
  });
  try {
    const ready = join(scratch,"ready");
    const deadline = Date.now()+10000;
    while(!existsSync(ready) && child.exitCode===null && Date.now()<deadline) await delay(30);
    assert.ok(existsSync(ready),log);
    assert.equal(check("pre-write",write,true).status,"verifying");
    check("pre-write",["--target",".scratch/notes.txt"]);
    assert.match(check("pre-write",["--target",".scratch/spec-rubric/hook-board.db"],true).reason,/anti-tamper/);
  } finally {
    writeFileSync(join(scratch,"release"),"");
    assert.equal(await stopped,0,log);
  }
  assert.equal(check("pre-write",write).slug,"hook-board");
  assert.equal(check("stop",dirty).verified_fresh,1);
});

// Each event starts a new process. Retain every state transition as well as
// stdout and stderr so later calls can't hide a missing or partial write.
function lifecycle(label,exercise,bloodOnly=false) {
  test("hook lifecycle "+label,{skip:bloodOnly&&referenceOnly},()=>{
    function scenario(binary) {
      const {repo,env}=workspace("lifecycle-"+label);
      const home=env.HOME;
      const id="hook-fixture";
      const data=join(home,"data");
      const outside=join(home,"outside","notes.txt");
      const privateFile=join(home,".deepmodebot-holdout","repo","files","suite.txt");
      mkdirSync(join(home,"outside"));
      mkdirSync(join(home,".deepmodebot-holdout","repo","files"),{recursive:true});
      writeFileSync(privateFile,"Synthetic private check\n");
      Object.assign(env,{
        DEEPMODEBOT_SPEC_RUBRIC:"off",DEEPMODEBOT_CODE_QUALITY:"off",
        DEEPMODEBOT_NOTIFY_SINK:join(home,"notify.jsonl"),DEEPMODEBOT_HOLDOUT_HOME:join(home,".deepmodebot-holdout"),
        CLAUDE_CONFIG_DIR:join(home,"claude"),CODEX_HOME:join(home,"codex"),PLUGIN_DATA:data,OMP_GUARD_DATA_DIR:data,
      });
      const records=[];
      function state(omp=false) {
        const path=omp?join(data,"sessions",id+".json"):join(data,"active-sessions",id);
        return existsSync(path)?JSON.parse(readFileSync(path,"utf8")):null;
      }
      function run(args,event,status=0) {
        const input=typeof event==="string"?event:JSON.stringify(event);
        const proc=spawnSync(binary,["hook",...args],{cwd:repo,env,input,encoding:"utf8",timeout:30000,windowsHide:true});
        assertSpawned(proc);
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[binary,...args,input,stdout,stderr].join(" "));
        const output=stdout.trim()?JSON.parse(stdout):null;
        records.push({args,input,output,stderr,status,state:state(args[0]==="omp")});
        return output;
      }
      exercise({id,repo,env,data,outside,privateFile,run,state});
      assert.ok(!existsSync(outside));
      assert.equal(readFileSync(privateFile,"utf8"),"Synthetic private check\n");
      return {home,records};
    }
    if(bloodOnly) { scenario(blood); return; }
    const expected=scenario(rust);
    if(referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    // The pinned reference predates the result hooks listed in the usage text.
    for(const record of expected.records) record.stderr=record.stderr
      .replace("|tool-call|session-stop>","|tool-call|tool-result|session-stop>").replace("| enforce | stop]","| enforce | post | stop]");
    assert.deepEqual(mapSizes(scenario(blood)),mapSizes(expected));
  });
}

function decision(output,deny) {
  const denied=output?.hookSpecificOutput?.permissionDecision==="deny"||output?.decision==="deny"||output?.block===true;
  assert.equal(denied,deny,JSON.stringify(output));
}

lifecycle("agy",({id,repo,env,outside,privateFile,run,state})=>{
  const session={conversationId:id,cwd:repo};
  const pre=(name,args,deny,extra={},mode=[])=>decision(run(["agy",...mode],{
    ...session,hookEventName:"PreToolUse",toolCall:{name,args},...extra,
  }),deny);
  const read={AbsolutePath:privateFile};
  const write={TargetFile:outside,CodeContent:"notes"};
  pre("view_file",read,false);
  pre("write_to_file",write,false);
  pre("view_file",read,true,{},["enforce"]);
  run(["antigravity"],{...session,hookEventName:"PreInvocation",lastUserInput:"/deep update notes"});
  assert.equal(state().active,true);
  pre("view_file",read,true);
  pre("write_to_file",write,true);
  pre("write_to_file",write,false,{conversationId:"separate"});
  env.AGY_PARENT_CONVERSATION_ID=id;
  pre("write_to_file",write,true,{conversationId:"child"});
  delete env.AGY_PARENT_CONVERSATION_ID;
  pre("write_to_file",{TargetFile:join(repo,"notes.txt"),CodeContent:"local"},false);
  assert.equal(state().editedRepo,true);
  run(["agy"],{...session,hookEventName:"Stop",terminationReason:"CANCELLED"});
  run(["antigravity"],{...session,hookEventName:"Stop",terminationReason:"NO_TOOL_CALL"});
});

lifecycle("claude",({id,repo,data,env,outside,privateFile,run,state})=>{
  const session={session_id:id,cwd:repo};
  const tool=(tool_name,file_path,deny,extra={})=>decision(run(["claude-code","if-active",data],{
    ...session,tool_name,tool_input:{file_path,content:"local"},...extra,
  }),deny);
  run(["claude","session-notice"],session);
  tool("Read",privateFile,false);
  env.DEEPMODEBOT_WORKER_ID="notes";
  tool("Read",privateFile,true);
  delete env.DEEPMODEBOT_WORKER_ID;
  run(["claude","activate",data],{...session,prompt:"please explain /deep later"});
  tool("Write",outside,false);
  run(["claude-code","activate",data],{...session,prompt:"  /deepmodebot:deep update notes"});
  assert.equal(state().active,true);
  tool("Write",outside,true);
  tool("Read",privateFile,true);
  tool("Write",outside,false,{session_id:"separate"});
  tool("Write",join(env.CLAUDE_CONFIG_DIR,"plans","notes.md"),false);
  tool("Write",join(repo,"notes.txt"),false);
  assert.equal(state().edited_repo,true);
  run(["claude","stop",data],session);
});

lifecycle("codex",({id,repo,data,outside,privateFile,run,state})=>{
  const session={session_id:id,cwd:repo};
  const auto=(hook_event_name,extra={})=>run(["codex","--data-dir",data],{...session,hook_event_name,...extra});
  const patch=(body,deny)=>decision(auto("PreToolUse",{tool_name:"apply_patch",
    tool_input:{command:"*** Begin Patch\n"+body+"\n*** End Patch\n"}}),deny);
  auto("SessionStart");
  patch("*** Add File: ../outside/notes.txt\n+x",false);
  auto("UserPromptSubmit",{prompt:"$deepmodebot:deepmodebot update notes"});
  assert.equal(state().active,true);
  patch("*** Add File: ../outside/notes.txt\n+x",true);
  patch("*** Update File: README.md\n*** Move to: ../outside/notes.txt",true);
  patch("*** Add File: .scratch/spec-rubric/boards/notes.json\n+{}",true);
  decision(run(["codex","if-active",data],{...session,tool_name:"Read",tool_input:{file_path:privateFile}}),true);
  decision(run(["codex","enforce",data],{...session,tool_name:"Write",tool_input:{file_path:outside}}),true);
  patch("*** Add File: notes.txt\n+local",false);
  assert.equal(state().edited_repo,true);
  auto("Stop");
});

lifecycle("omp",({id,repo,outside,privateFile,run,state})=>{
  const ctx={sessionId:id,cwd:repo,agent:{kind:"main"}};
  const event=(kind,event)=>run(["omp",kind],{ctx,event});
  const tool=(toolName,input,deny)=>decision(event("tool_call",{toolName,input}),deny);
  event("session_start",{});
  event("before-agent-start",{prompt:"How do notes work?"});
  tool("bash",{command:"git status --short"},false);
  decision(event("before_subagent_spawn",{agent:"explore"}),true);
  event("before_agent_start",{prompt:"Implement local notes"});
  event("before-subagent-spawn",{agent:"reviewer",patterns:["fixture"]});
  tool("read",{path:privateFile},true);
  tool("write",{path:outside,content:"notes"},true);
  tool("write",{path:"notes.txt",content:"notes"},false);
  assert.equal(state(true).hasEditedRepo,true);
  event("session-stop",{});
});

lifecycle("stop",({repo,id,data,run,env,state})=>{
  const session={session_id:id,cwd:repo};
  run(["codex","activate",data],{...session,prompt:"$deepmodebot edit README"});
  decision(run(["codex","if-active",data],{...session,tool_name:"Write",
    tool_input:{file_path:"README.md",content:"Changed locally"}}),false);
  assert.equal(state().edited_repo,true);
  writeFileSync(join(repo,"README.md"),"Changed locally\n");
  env.DEEPMODEBOT_SPEC_RUBRIC="always";
  const start=run(["codex","activate",data],{...session,prompt:"$deepmodebot update notes"});
  const directive=start.hookSpecificOutput.additionalContext;
  assert.match(directive,/dmb start .*--owned-file <path>/);
  assert.match(directive,/Use --local-only for holds or restricted hosts\./);
  assert.match(directive,/Final proof commits and pushes a new feature branch; require verified remote SHA\./);
  assert.equal(state().spec_enforced,true);
  const stops=()=>[
    run(["codex","stop",data],session),
    run(["claude","stop",data],session),
    run(["agy","stop",data],session),
    run(["omp","session-stop"],{ctx:{sessionId:id,cwd:repo,agent:{kind:"main"}},event:{}}),
  ];
  for(const out of [...stops(),...stops()]) {
    assert.ok(!["block","continue"].includes(out?.decision),JSON.stringify(out));
    assert.notEqual(out?.continue,false);
    assert.notEqual(out?.pause,true);
  }
},true);

// The pinned reference halts repeated stops. Blood keeps an unfinished goal going.
test("an owned unfinished goal keeps every harness going, however often it repeats",{skip:referenceOnly},()=>{
  const {repo,options,init,setup}=fixture("goal-loop");
  init();
  const data=join(options.env.HOME,"data");
  const session={session_id:"fixture-session",conversationId:"fixture-session",cwd:repo,workspacePaths:[repo]};
  const calls=[
    [["codex","stop",data],session,"block"],
    [["claude","stop",data],session,"block"],
    [["omp","session-stop"],{ctx:{sessionId:"fixture-session",cwd:repo,agent:{kind:"main"}},event:{}},"block"],
  ];
  const ask=([args,input])=>{
    const result=spawnSync(blood,["hook",...args],{
      ...options,input:JSON.stringify(input),encoding:"utf8",
    });
    assert.equal(result.status,0,result.stderr);
    return JSON.parse(result.stdout||"{}");
  };
  for(const call of calls) for(let turn=0;turn<3;turn+=1) {
    const out=ask(call);
    assert.equal(out.decision,call[2],JSON.stringify(out));
    assert.notEqual(out.continue,false);
    assert.notEqual(out.pause,true);
  }
  setup("pause","--reason","Waiting for the user");
  for(const call of calls) assert.notEqual(ask(call).decision,"block");
});

for(const [label,binary] of verifiers) test("Codex stop refreshes a stale locked proof with "+label,()=>{
  const {repo,options,init,setup,check}=fixture("refresh-"+label);
  init();
  setup("verify","--id","S1");
  writeFileSync(join(repo,"README.md"),"Local fixture changed after verification\n");
  assert.match(check("stop",dirty,true).reason,/stale-only/);
  const data=join(options.env.HOME,"data");
  const result=spawnSync(binary,["hook","codex","stop",data],{
    ...options,env:{...options.env,DEEPMODEBOT_SPEC_RUBRIC:"always",DEEPMODEBOT_CODE_QUALITY:"off"},
    input:JSON.stringify({session_id:"fixture-session",cwd:repo}),encoding:"utf8",
  });
  assert.equal(result.status,0,result.stderr);
  assert.notEqual(JSON.parse(result.stdout||"{}").decision,"block",result.stdout);
  assert.equal(check("stop",dirty).verified_fresh,1);
});

lifecycle("dispatch",({run})=>{
  run(["unknown"],{},1);
  run(["omp"],{},1);
  run(["codex","--data-dir"],{},1);
  for (const args of [["claude"],["antigravity"],["codex"],["omp","tool-call"]]) run(args,"{");
  run(["omp","other"],{});
});
