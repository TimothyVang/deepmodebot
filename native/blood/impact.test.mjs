// node native/blood/impact.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/impact.test.mjs --reference-only path/to/reference/dmb.exe
import {assertSpawned} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawn,spawnSync} from "node:child_process";
import {request} from "node:http";
import {createHash} from "node:crypto";
import {mkdirSync,readFileSync,readdirSync,renameSync,rmdirSync,symlinkSync,unlinkSync,writeFileSync} from "node:fs";
import {delimiter,dirname,join} from "node:path";
import {DatabaseSync} from "node:sqlite";
import test from "node:test";
import {blood,image,referenceOnly,rust,workspace} from "./live.test.mjs";

const digest=text=>createHash("sha256").update(text).digest("hex");
if(!referenceOnly) test("consumer contracts isolate uncommitted inputs and distinguish invalid observations from kills",()=>{
  const {repo,env}=workspace("contracts-runner");
  const subject=workspace("contracts-subject").repo;
  const file=join(subject,"subject.mjs");
  const spec={command:[process.execPath,"subject.mjs"],examples:[{input:0,output:false}],
    assumptions:[{input:3,output:true}],properties:[{kind:"integer_range",min:1,max:3,invalid:["2"]}]};
  const write=body=>writeFileSync(file,"import {readFileSync} from 'node:fs'; const x=JSON.parse(readFileSync(0,'utf8'));\n"+body+"\n");
  let n=0;
  function run(status,options=["--trust-programs"],contract=spec) {
    const id="contracts-"+(++n);
    writeFileSync(join(repo,"spec.json"),JSON.stringify(contract));
    const before=readFileSync(file);
    const result=spawnSync(blood,["verify-control","run","--root",".","--id",id,"impact","--","contracts",
      "--root",subject,"--base","HEAD","--spec","spec.json","--max-mutants","8",...options],
      {cwd:repo,env,input:"",encoding:"utf8",timeout:60000,windowsHide:true});
    if(result.error) throw result.error;
    const read=name=>readFileSync(join(repo,".scratch/evidence",id,name+".txt"),"utf8");
    assert.equal(result.status,status,result.stderr+read("stderr")+read("stdout"));
    assert.deepEqual(readFileSync(file),before);
    return status===2?read("stderr"):JSON.parse(read("stdout"));
  }
  const range="Number.isInteger(x) && x >= 1 && x <= 3";
  write("console.log("+range+");");
  assert.match(run(2,[]),/trust-programs/);
  assert.equal(run(2,["--trust-programs","--unknown"]).trim(),"impact contracts: ValueError");
  assert.match(run(2,[],{...spec,properties:[{kind:"integer_range",min:0,max:1000,invalid:[]}]}),/budget/);
  const green=run(0);
  assert.ok(green.ok&&green.gate.killed>=2);
  assert.equal(green.invalid_observation,null);
  write("console.log(x === 42 ? 'oops' : ("+range+"));");
  const invalid=run(1);
  assert.ok(invalid.gate.killed>0);
  assert.match(invalid.invalid_observation,/invalid JSON/);
  write("console.log(("+range+") && (true || x === 42));");
  const red=run(1);
  assert.ok(red.gate.survived.length+red.gate.survived_boundary.length>0);
  write("console.log(x > 0 ? 'oops' : 'false');");
  assert.match(run(1).invalid_observation,/invalid JSON/);
  write("console.log(x + 1);");
  const unstable=run(1,["--trust-programs"],{...spec,examples:[],assumptions:[],properties:[{kind:"idempotent",inputs:[1]}]});
  assert.ok(unstable.gate.violations.some(v=>v.includes("baseline-red")));
  write("console.log(false);");
  assert.equal(run(1).gate.killed,0);
  const probe=(contract,status)=>{
    writeFileSync(join(subject,"contract.json"),JSON.stringify(contract));
    const result=spawnSync(blood,["verify-control","impact-contract-probe","--root",".","--trust-programs",
      "contract.json","invalid-marker"],{cwd:subject,env,encoding:"utf8",windowsHide:true,timeout:30000});
    assert.ifError(result.error);
    assert.equal(result.status,status,result.stderr);
    return result.stderr;
  };
  const bounds={...spec,examples:[{input:2,output:true}],assumptions:[{input:"bad",output:false}],
    properties:[{kind:"integer_range",min:1,max:3,invalid:[null,"3",true]}]};
  write("console.log("+range+");");
  probe(bounds,0);
  write("console.log(Number.isInteger(x) && x > 1 && x <= 3);");
  assert.match(probe(bounds,1),/unexpected observation/);
  write("console.log('not json');");
  assert.match(probe(bounds,1),/invalid JSON observation/);
  const idempotent={...spec,examples:[],assumptions:[],properties:[{kind:"idempotent",inputs:[0,3]}]};
  write("console.log(Math.min(x,1));");
  probe(idempotent,0);
  write("console.log(x + 1);");
  assert.match(probe(idempotent,1),/idempotence violated/);
});

const canonical=value=>JSON.stringify(value,(_,v)=>v&&typeof v==="object"&&!Array.isArray(v)
  ?Object.fromEntries(Object.keys(v).sort().map(key=>[key,v[key]])):v);

function compare(command,exercise) {
  test("verify-control "+command,()=>{
    function scenario(binary) {
      const {repo,env}=workspace(command+(binary===rust?"-rust":"-blood"));
      const records=[];
      function write(file,value) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof value==="string"?value:JSON.stringify(value));
      }
      function read(file) {
        return JSON.parse(readFileSync(join(repo,file),"utf8"));
      }
      function run(packet,status=0,args=[]) {
        const argv=["verify-control",command,"--root",".",...args];
        const proc=spawnSync(binary,argv,{cwd:repo,env,input:JSON.stringify(packet),encoding:"utf8",
          timeout:15000,windowsHide:true});
        assertSpawned(proc);
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[binary,...argv,stdout,stderr].join(" "));
        const output=stdout.trim()&&!stdout.startsWith("Usage:")?JSON.parse(stdout):stdout;
        records.push({args,status,output,stderr});
        return output;
      }
      exercise({repo,run,write,read,records});
      return records;
    }
    const expected=scenario(rust);
    if (!referenceOnly) assert.deepEqual(scenario(blood),expected);
  });
}

compare("impact-schedule",({run,write,read,records})=>{
  const limits={count:3,wall_seconds:120,max_attempts:4,min_free_mib:1,interval:10,delay:2,budget:0.5};
  const id="batch-1";
  const action=(name,status=0)=>run(null,status,[name,"--id",id]);
  run(null,0,["--help"]);
  run(limits,0,["validate-limits"]);
  for (const invalid of [{interval:59},{budget:-1},{count:101},{max_attempts:0},{delay:1.5}]) {
    run({...limits,...invalid},2,["validate-limits"]);
  }
  run({limits,id:"aux",seed:1},2,["plan-jobs"]);
  run({limits,id,seed:"x"},2,["plan-jobs"]);
  const start=Math.floor(Date.now()/1000);
  const result=run({limits,id,seed:-1},0,["plan-jobs"]);
  const epoch=result.deadline-limits.wall_seconds;
  assert.ok(epoch>=start&&epoch<=Math.floor(Date.now()/1000));
  // Compare the entire plan relative to its observed creation time.
  result.deadline-=epoch;
  for (const job of result.jobs) job.due-=epoch;
  assert.deepEqual(result.jobs.map(j=>[j.due,j.seed]),[[2,-1],[12,0],[22,1]]);
  const folder=".scratch/impact/schedules/"+id+"/";
  const plan={id,deadline:4102444800,jobs:result.jobs,request:{mode:"controls"}};
  const claim={id,approval:"fixture",snapshot:digest(JSON.stringify(plan))};
  write(folder+"plan.json",plan);
  assert.equal(action("status").state,"prepared");
  run({...claim,snapshot:"different"},2,["claim"]);
  run(claim,0,["claim"]);
  const marker=read(folder+"claimed.json");
  assert.ok(marker.started>=start);
  delete marker.started;
  records.push(marker);
  run(claim,2,["claim"]);
  write(folder+id+"-job-1.started.json",{});
  write(folder+id+"-job-1.result.json",{});
  assert.deepEqual(action("status"),{id,state:"claimed",scheduled:3,started:1,results:1});
  assert.equal(action("cancel").state,"cancel_requested");
  assert.ok(read(folder+"cancel").requested>=start);
  run(claim,2,["claim"]);
  write(folder+"stopped.json",{});
  action("cancel",2);
  write(folder+"completed.json",{});
  assert.equal(action("status").state,"completed");
  action("cancel",2);
  write(folder+"plan.json",{...plan,jobs:[{id:"mismatch"}]});
  action("status",2);
});

compare("impact-failures",({repo,run})=>{
  const summary=(status=0)=>run(null,status,["--store","events.db","summary"]);
  const task=(id,status=0)=>run(null,status,["--store=events.db","task","--task="+id]);
  run(null,0,["--help"]);
  run(null,2,["summary"]);
  assert.equal(summary().events,0);
  task("missing",2);
  const db=new DatabaseSync(join(repo,"events.db"));
  try {
    summary(2);
    db.exec(`
      PRAGMA user_version=1;
      CREATE TABLE events(id TEXT,fingerprint TEXT,project TEXT,producer TEXT);
      CREATE TABLE tasks(id TEXT,red TEXT,green TEXT);
      CREATE TABLE escapes(task TEXT);
      CREATE TABLE counterexamples(fingerprint TEXT,task TEXT);
      INSERT INTO events VALUES ('a','one','docs','local'),('b','one','site',''),('c','two','docs','');
      INSERT INTO tasks VALUES ('a','red','green'),('b','red',NULL),('c',NULL,NULL);
      INSERT INTO escapes VALUES ('a'),('a'),('b');
      INSERT INTO counterexamples VALUES ('one','b'),('one','a');
    `);
  } finally { db.close(); }
  assert.deepEqual(summary(),{escaped_defects:2,recurring:1,cross_project:1,counterexamples:2,
    events:3,confirmed:2,regressions:1});
  assert.deepEqual(task("a").counterexamples,["a","b"]);
  assert.equal(task("b").status,"confirmed");
  assert.equal(task("c").status,"triage");
  task("absent",2);
});

compare("impact-shadow",({run})=>{
  const delivered={lane:"docs",model:"local/demo",ref:"v1",profile:"standard",arm:"a",confidence:0.5};
  const gate={run_id:"demo",attempt:2,ok:true,exit_code:0};
  const result={run_id:"demo",provider:"local",model:"demo",ok:true,status:"success",
    gate_verdicts:[gate,{...gate,attempt:1,ok:false},{...gate,run_id:"other",ok:false}]};
  const packet={delivered,proposal:{...delivered,confidence:0.75},result,exit_code:0};
  assert.equal(run(packet).production_status,"passed");
  assert.equal(run({...packet,exit_code:1}).production_status,null);
  assert.equal(run({...packet,result:{...result,gate_verdicts:[gate,{...gate,ok:false}]}}).production_status,"failed");
  assert.equal(run({...packet,proposal:{...delivered,arm:"b"}}).same_decision,false);
  run({...packet,proposal:{...delivered,lane:"code"}},2);
  run({...packet,proposal:{...delivered,confidence:1.2}},2);
  run(packet,2,["unexpected"]);
});

compare("impact-calibration",({run})=>{
  const rows=[{confidence:0,status:"failed"},{confidence:1,status:"passed"},{confidence:0.9375,status:"failed"},
    {confidence:0.5,status:"passed"},{confidence:null},{confidence:0.7,status:"blocked"},{}];
  const result=run(rows);
  assert.equal(result.covered,4);
  assert.equal(result.assigned,7);
  assert.equal(result.bins.at(-1).count,2);
  run({cohorts:[[],rows,rows.slice(0,2)]});
  run({cohorts:[[],[{confidence:-1,status:"failed"}]]},2);
  run([{confidence:1}],2);
  run([false],2);
});

const names=["editor preserves existing behavior","editor meets requested behavior"];
const oracle=names.map(n=>"test('"+n+"', () => {});").join("\n");
const tap=(pass=true)=>({code:pass?0:1,stdout:"TAP version 13\nok 1 - "+names[0]+"\n"+
  (pass?"":"not ")+"ok 2 - "+names[1]+"\n1..2\n"});
compare("outcome-parse-tap",({run})=>{
  assert.equal(run(tap()).pass,2);
  run(tap(false));
  for (const stdout of ["ok 1 - first # SKIP setup\nnot ok 2 - second # TODO soon\n1..2\n",
    "# Subtest: group\n    ok 1 - item\n    1..1\nok 1 - group\n1..1\n",
    "ok 1 - sample\n  ---\n  duration_ms: 3\n  ...\n1..1\n",
    "ok 1 - item\nok 2 - item\n1..2\n","ok 2 - item\n1..1\n","Bail out!\n",""]) run({stdout,code:0});
});

compare("impact-grade",({run,write})=>{
  const grade={action:"grade",oracle,tap:tap()};
  const receipt=run(grade);
  assert.equal(receipt.status,"passed");
  assert.equal(receipt.tap_sha256,digest(JSON.stringify(grade.tap.stdout)));
  assert.equal(run({...grade,tap:tap(false)}).status,"failed");
  run({...grade,oracle:""});
  const control={action:"control",oracle,original:tap(false),reference:tap()};
  run(control);
  run({...control,original:tap()},2);
  run({...control,reference:tap(false)},2);
  const dir=".scratch/impact/demo/a001";
  const start={attempt:"a001",task:"editor"};
  const packet={action:"read_attempts",folders:[dir],oracles:{editor:oracle}};
  write(dir+"/started.json",start);
  assert.equal(run(packet)[0][0].status,"abandoned");
  write(dir+"/verification.tap",grade.tap.stdout);
  write(dir+"/result.json",{...start,...receipt});
  assert.equal(run(packet)[0][0].status,"passed");
  write(dir+"/verification.tap",tap(false).stdout);
  run(packet,2);
  run({...packet,folders:["not-scratch"]},2);
});

compare("impact-arm-summary",({run,write,read,records:outputs})=>{
  const effort={active_seconds:5,review_seconds:3,rework_seconds:2,correction_turns:1,interventions:0};
  const row={task:"editor",trial:1,attempt:"a001",status:"passed",wall_seconds:20,tokens:120,
    cost:0.25,verification_seconds:3,tool_calls:4,retries:1,tool_denials:2};
  const single={rows:[row],notes:{a001:effort}};
  assert.equal(run(single).effort.complete,true);
  const untimed=run({rows:[{task:"editor",attempt:"a001",trial:1,status:"missing"}],notes:{}});
  assert.ok(Object.is(untimed.worker_seconds,-0));
  run({batch:[single,{rows:[row,{task:"editor",attempt:"a002",trial:2,status:"blocked"}],notes:{}}]});
  run({rows:[],notes:{}},2);
  run({...single,notes:{a001:{active_seconds:1}}},2);
  assert.deepEqual(run({token_groups:[[],[{tokens:2},{tokens:3}],[{}]]}),[null,5,null]);
  run({token_groups:[[{tokens:-1}]]},2);
  const assignment_tasks=["write","edit","read"];
  for (const seed of [0,-17,4294967301]) {
    const jobs=run({assignment_tasks,seed});
    assert.equal(jobs.length,18);
    for (let i=0;i<jobs.length;i+=2) {
      assert.equal(jobs[i].task,jobs[i+1].task);
      assert.equal(jobs[i].trial,jobs[i+1].trial);
      assert.notEqual(jobs[i].arm,jobs[i+1].arm);
    }
  }
  run({assignment_tasks,seed:0.5},2);
  const manifest_cases={write:'{"a":1}',edit:'{"b":2}',read:'{"c":3}'};
  const plan={...run({manifest_cases,seed:17}),settings:{mode:"controls",confidence_protocol:true}};
  const expected_plan_json=canonical(plan);
  const pinned=digest(expected_plan_json);
  run({manifest_cases,expected_plan_json,pinned});
  run({manifest_cases,expected_plan_json,pinned:"changed"},2);
  const records=plan.assignments.map((job,i)=>{
    const ok=job.arm==="candidate"?job.task!=="write":job.task==="write"&&job.trial===1;
    return {...job,manifest:pinned,wall_seconds:10,started:i*10,ended:i*10+10,confidence:0.5,
      status:ok?"passed":"failed",exit:ok?0:1,contaminated:false,oracle_passed:ok};
  });
  run({plan,records});
  run({plan,records:[records[0],records[0]]},2);
  const report=run({plan,records,notes:{}});
  assert.ok(report.complete&&report.paired);
  assert.equal(run({plan,records:records.slice(1),notes:{}}).complete,false);
  const dir=".scratch/impact/cases";
  write(dir+"/digest.json",JSON.stringify(pinned));
  write(dir+"/a001/started.json",{...plan.assignments[0],manifest:pinned});
  const packet={run_id:"cases",attempt:"a001",expected_plan_json,effort_note:effort};
  run(packet);
  outputs.push(read(dir+"/a001/effort.json"));
});

function holdoutFixture(label,perLane) {
  const {repo,env}=workspace(label);
  const dir=join(repo,".scratch/private");
  mkdirSync(dir,{recursive:true});
  const history=join(dir,"history.db"),pool=join(dir,"pool.json");
  const tasks=["bugfix","feature","review","ui","workflow"].flatMap(lane=>
    Array.from({length:perLane},(_,i)=>{
      const id=lane+"-"+i,token=digest(id);
      return {id,lane,prompt:token+" implement behavior",oracle:"test "+token,
        files:{"solution.mjs":"bad "+token,"extra.js":"Ａß cafe\u0301 한글 ㍿ Ꭰ א\u05b4ב"},reference:{"solution.mjs":"good "+token}};
    }));
  writeFileSync(pool,JSON.stringify(tasks));
  async function reserve(id,code=0,source=pool,db=history,extra=[]) {
    const argv=["verify-control","run","--root",".","--id",id,"impact","--","holdout","--pool",source,
      "--history",db,"--seed","17",...extra];
    const proc=spawn(blood,argv,{cwd:repo,env,windowsHide:true,stdio:"ignore",timeout:60000});
    const status=await new Promise((resolve,reject)=>{proc.once("error",reject);proc.once("close",resolve)});
    const evidence=join(repo,".scratch/evidence",id);
    const error=readFileSync(join(evidence,"stderr.txt"),"utf8");
    assert.equal(status,code,error);
    if(code) return error;
    const path=readFileSync(join(evidence,"stdout.txt"),"utf8").trim();
    assert.equal(dirname(path),history+".reservations");
    const selected=JSON.parse(readFileSync(path,"utf8"));
    assert.equal(selected.length,30);
    for(const lane of new Set(tasks.map(row=>row.lane))) assert.equal(selected.filter(row=>row.lane===lane).length,6);
    return selected;
  }
  return {reserve,repo,dir,pool,history,tasks};
}

if (!referenceOnly) test("holdout leases serialize, retain canonical history and refuse rollback",async()=>{
  const {reserve,history,dir,pool}=holdoutFixture("leases",18);
  const [first,second]=await Promise.all([reserve("a"),reserve("b")]);
  assert.equal(new Set([...first,...second].map(task=>task.id)).size,60);
  const db=new DatabaseSync(history);
  try {
    const rows=db.prepare("SELECT * FROM leases ORDER BY rowid").all();
    assert.equal(rows.length,60);
    const row=rows[0];
    assert.equal(row.files,digest('{"extra.js": "ass café 한글 株式会社 Ꭰ א ב", "solution.mjs": "bad '+digest(row.id)+'"}'));
    const lines=readFileSync(join(dir,".pool.json.lease-history"),"ascii").trim().split("\n").map(s=>JSON.parse(s));
    assert.deepEqual(lines.map(item=>item[1]),[0,30,60]);
    assert.equal(lines[2][2],digest(JSON.stringify(rows.map(r=>Object.values(r)))));
    db.exec("DELETE FROM leases WHERE rowid>30");
  } finally { db.close() }
  assert.match(await reserve("rollback",2),/rolled back or altered/);
  assert.match(await reserve("replaced",2,pool,join(dir,"new.db")),/different lease history/);
});

if (!referenceOnly) test("holdout rejects near matches and keeps failed batches available",async()=>{
  const {reserve,pool,history,dir,tasks,repo}=holdoutFixture("private",6);
  const exclude=join(dir,"excluded.json");
  writeFileSync(exclude,JSON.stringify([{...tasks[0],id:"prior",prompt:tasks[0].prompt+" please",
    oracle:"new oracle",files:{a:"other"},reference:{a:"another"}}]));
  assert.match(await reserve("near",2,pool,history,["--exclude",exclude]),/insufficient fresh/);
  assert.match(await reserve("repo",2,pool,join(repo,"tracked.db")),/outside the repository/);
  writeFileSync(pool,JSON.stringify(tasks.slice(0,-1)));
  assert.match(await reserve("short",2),/insufficient fresh/);
  writeFileSync(pool,JSON.stringify(tasks));
  await reserve("all");
  assert.match(await reserve("empty",2),/insufficient fresh/);
});

if (!referenceOnly) test("directory holdouts bind their constituent files to one database",async()=>{
  const {reserve,dir,pool,history}=holdoutFixture("directory",12);
  const folder=join(dir,"incoming");
  mkdirSync(folder);
  const source=join(folder,"tasks.json");
  writeFileSync(source,readFileSync(pool));
  await reserve("directory",0,folder,history);
  assert.match(await reserve("direct",2,source,join(dir,"other.db")),/different lease history/);
  await reserve("next",0,source,history);
});

if (!referenceOnly) test("lost holdout outputs, replaced databases and same-identity backups cannot reissue cases",async()=>{
  const {reserve,pool,history,dir}=holdoutFixture("lost-batches",18);
  const first=await reserve("first");
  const outputs=history+".reservations";
  const files=readdirSync(outputs);
  assert.equal(files.length,1);
  unlinkSync(join(outputs,files[0]));
  const backup=join(dir,"previous.db");
  const db=new DatabaseSync(history);
  try { db.prepare("VACUUM INTO ?").run(backup); } finally { db.close(); }
  const second=await reserve("second"),third=await reserve("third");
  assert.equal(new Set([...first,...second,...third].map(row=>row.id)).size,90);
  assert.match(await reserve("exhausted",2),/insufficient fresh/);
  renameSync(backup,history);
  assert.match(await reserve("restored",2),/rolled back/);
  unlinkSync(history);
  assert.match(await reserve("fresh",2,pool,history),/different lease history/);
});

if (!referenceOnly) test("holdout filters public controls, normalized names and IDs before allocating",async()=>{
  const {reserve,pool,history,dir,tasks,repo}=holdoutFixture("excluded-batches",7);
  const [control]=JSON.parse(readFileSync(new URL("../../evals/impact/corpus.json",import.meta.url),"utf8"));
  const exclude=join(dir,"development.json");
  const previous={...tasks[0],id:"previous",prompt:tasks[0].prompt.toUpperCase()+"!!!",
    oracle:"unrelated oracle",files:{a:"different"},reference:{a:"other"}};
  const tracked=join(repo,"tracked.json");
  writeFileSync(tracked,JSON.stringify(tasks));
  assert.match(await reserve("tracked",2,tracked),/outside the repository/);
  writeFileSync(exclude,JSON.stringify([{...previous,prompt:tasks[0].prompt+" please"},
    {...previous,id:tasks[1].id,prompt:"unrelated",oracle:"another oracle",files:{a:"a"},reference:{a:"b"}}]));
  assert.match(await reserve("collision",2,pool,history,["--exclude",exclude]),/insufficient fresh/);
  writeFileSync(exclude,JSON.stringify([previous]));
  writeFileSync(pool,JSON.stringify([...tasks,control]));
  const selected=await reserve("filtered",0,pool,history,["--exclude",exclude]);
  assert.ok(!selected.some(row=>row.id===tasks[0].id||row.id===control.id));
});

if (!referenceOnly) test("impact skills inspect follows dependencies in the pinned Git tree without Python",()=>{
  const {repo,env,git}=workspace("impact-retirement");
  function write(file,text) {
    const path=join(repo,file);
    mkdirSync(dirname(path),{recursive:true});
    writeFileSync(path,text);
  }
  write("brand/brand.json",JSON.stringify({slug:"notes",commandName:"write"}));
  write("plugins/notes/commands/write.md","Use skill://edit.");
  write("plugins/notes/skills/edit/SKILL.md","See ../check/SKILL.md");
  write("plugins/notes/skills/check/SKILL.md","See skill://edit");
  write("plugins/notes/skills/extra/SKILL.md","Standalone");
  git("add","brand","plugins");
  git("commit","-qm","Pinned skills");
  write("plugins/notes/commands/write.md","Use skill://extra.");
  for (const skill of ["check","extra","absent"]) {
    const result=spawnSync(blood,["verify-control","run","--root",".","--id",skill,"impact","--",
      "skills","inspect","--ref=HEAD","--skill",skill],{cwd:repo,env,encoding:"utf8",windowsHide:true});
    const dir=join(repo,".scratch/evidence",skill);
    assert.equal(result.status,0,result.stderr+readFileSync(join(dir,"stderr.txt"),"utf8"));
    const row=JSON.parse(readFileSync(join(dir,"stdout.txt"),"utf8"));
    assert.equal(row.ref,git("rev-parse","HEAD"));
    assert.deepEqual(row.dependencies,{"<command>":["edit"],edit:["check"],check:["edit"],extra:[]});
    const reason=skill==="check"?"skill is required: <command> -> edit -> check":"unknown skill: absent";
    assert.deepEqual(row.retirement,skill==="extra"?{allowed:true}:{allowed:false,reason});
  }
});

if (!referenceOnly) test("impact compression reproduces the pinned archive with split and Unicode paths",()=>{
  const {repo,env,git}=workspace("pax");
  git("config","core.autocrlf","false");
  const long="a".repeat(90)+".md";
  const files={
    "brand/brand.json":JSON.stringify({slug:"notes",commandName:"write"}),
    "plugins/notes/commands/write.md":"run $ARGUMENTS now\r\n",
    "plugins/notes/skills/core/SKILL.md":"required\r\n",
    "plugins/notes/skills/edit/SKILL.md":"| a | b |\r\ntwo\r\n",
    ["plugins/notes/skills/edit/references/"+long]:"| Hello | world |\r\n",
    "plugins/notes/skills/edit/references/café.md":"\ufeff| é | notes |\r\n",
  };
  for(const [name,content] of Object.entries(files)){
    const path=join(repo,name);
    mkdirSync(dirname(path),{recursive:true});
    writeFileSync(path,content);
  }
  git("add","brand","plugins");
  git("commit","-qm","Pinned compression inputs");
  const result=spawnSync(blood,["verify-control","run","--root",".","--id","preview","impact","--",
    "skills","preview","--ref","HEAD","--skill","edit"],{cwd:repo,env,encoding:"utf8",windowsHide:true});
  const dir=join(repo,".scratch/evidence/preview");
  assert.equal(result.status,0,result.stderr+readFileSync(join(dir,"stderr.txt"),"utf8"));
  const row=JSON.parse(readFileSync(join(dir,"stdout.txt"),"utf8"));
  assert.equal(row.bytes_saved,4);
  assert.deepEqual(row.files.map(f=>f.path),["edit/SKILL.md","edit/references/"+long]);
  // Original evals/impact/skills.py PAX_FORMAT output for these exact bytes.
  assert.equal(row.archive_sha256,"51dba7a40d4549d18c67d677896ef86c087aa394d53ea0b70de626962ab0e656");
});

if (!referenceOnly) test("failure intake, independent red and green replay, export and recurrence",()=>{
  const {repo,env,git,initial}=workspace("impact-failures-lifecycle");
  const file=name=>join(repo,name);
  const write=(name,value)=>writeFileSync(file(name),canonical(value));
  let seq=0;
  function run(code,action,...args) {
    const id="incident-"+(++seq);
    const result=spawnSync(blood,["verify-control","run","--root",".","--id",id,"impact","--",
      "failures","--store","events.db",action,...args],{cwd:repo,env,encoding:"utf8",windowsHide:true,timeout:20000});
    if(result.error) throw result.error;
    const read=name=>readFileSync(file(".scratch/evidence/"+id+"/"+name+".txt"),"utf8");
    assert.equal(result.status,code,result.stderr+read("stderr"));
    const value=JSON.parse(read(code===2?"stderr":"stdout"));
    if(code===2) assert.equal(value.operation,action);
    return value;
  }
  const event={source:"failed_build",source_id:"run-1",component:"Builder",message:"Missing file 29 at 2.0",
    artifact:{ok:false,nested:{"a/b":[null,4]}}};
  write("event.json",event);
  const intake=["ingest","--event","event.json","--project","."];
  assert.equal(run(2,...intake).error,"PermissionError");
  const row=run(0,...intake,"--authorize");
  assert.equal(row.status,"triage");
  assert.equal(row.fingerprint,digest(canonical(["builder","missing file # at #"])));
  assert.deepEqual(run(0,...intake,"--authorize"),row);
  write("event.json",{...event,message:"changed"});
  assert.equal(run(2,...intake,"--authorize").error,"ValueError");
  const opts=["--task",row.task,"--authorize"];
  const oracle=[{pointer:"/ok",op:"equals",expected:true},{pointer:"/nested/a~1b/0",op:"equals",expected:null},
    {pointer:"/nested/a~1b/1",op:"absent"}];
  write("oracle.json",oracle);
  write("already.json",[{pointer:"/ok",op:"equals",expected:false}]);
  assert.equal(run(2,"confirm",...opts,"--oracle","already.json").error,"ValueError");
  assert.equal(run(2,"replay",...opts).error,"ValueError");
  assert.equal(run(0,"summary").counterexamples,0);
  const confirmed=run(0,"confirm",...opts,"--oracle","oracle.json");
  assert.deepEqual(confirmed.red.failed,["test_000","test_002"]);
  assert.equal(confirmed.red.artifact_sha,digest(canonical(event.artifact)));
  assert.equal(run(2,"confirm",...opts,"--oracle","oracle.json").error,"ValueError");
  assert.equal(run(1,"replay",...opts).passed,false);
  write("current.json",{ok:true,nested:{"a/b":[null]}});
  const replay=run(0,"replay",...opts,"--artifact","current.json");
  assert.equal(replay.passed,true);
  assert.deepEqual(replay.red,confirmed.red);
  assert.equal(run(0,"task","--task",row.task).status,"green");
  assert.equal(run(1,"replay",...opts).passed,false);
  assert.equal(run(0,"summary").regressions,0);
  assert.equal(run(0,"replay",...opts,"--artifact","current.json").passed,true);
  const branch=git("symbolic-ref","HEAD");
  assert.equal(run(2,"link-escape",...opts,"--project",".","--commit","0".repeat(40),"--merged-ref",branch).error,"ValueError");
  assert.equal(run(0,"link-escape",...opts,"--project",".","--commit",initial,"--merged-ref",branch).merged_head,initial);
  const exported=run(0,"export",...opts,"--output","bundle");
  assert.equal(digest(readFileSync(file("bundle/main.blood"))),exported.verifier_sha);
  assert.match(exported.usage,/^blood run -- /);
  assert.equal(digest(readFileSync(file("bundle/package.blood"))),"0b26d69db024718bcb5048dc23f7c5ca42e74ecbe8d25b2dd165a4a437217623");
  for (const [artifact,code,failed] of [["baseline.json",1,["test_000","test_002"]],["../current.json",0,[]]]) {
    const result=spawnSync("blood",["run","--",artifact],{cwd:file("bundle"),encoding:"utf8",windowsHide:true,timeout:90000});
    assert.ifError(result.error);
    assert.equal(result.status,code,result.stderr);
    assert.deepEqual(JSON.parse(result.stdout),{tests:oracle.length,failed,errors:[]});
  }
  assert.equal(readFileSync(file("bundle/oracle.json"),"utf8"),canonical(oracle));
  assert.equal(readFileSync(file("bundle/baseline.json"),"utf8"),canonical(event.artifact));
  assert.equal(run(2,"export",...opts,"--output","bundle").error,"FileExistsError");
  assert.equal(run(2,"replay",...opts,"--artifact","missing.json").error,"FileNotFoundError");
  assert.equal(run(0,"task","--task",row.task).status,"confirmed");
  write("receipt.json",{status:"failed",verifier_exit:1,attempt:"a001",proof_cmd:"never stored"});
  const other=run(0,"ingest-artifact","--project",".","--artifact","receipt.json","--authorize");
  const db=new DatabaseSync(file("events.db"));
  try {
    assert.deepEqual(JSON.parse(db.prepare("SELECT artifact FROM events WHERE id=?").get(other.task).artifact),
      {status:"failed",verifier_exit:1});
  } finally { db.close(); }
  assert.equal(run(0,"summary").escaped_defects,1);
  const changed=new DatabaseSync(file("events.db"));
  try {
    changed.prepare("UPDATE tasks SET oracle=? WHERE id=?").run(canonical([{pointer:"/ok",op:"equals",expected:false}]),row.task);
  } finally { changed.close(); }
  assert.equal(run(2,"export",...opts,"--output","forged").error,"ValueError");
  assert.equal(run(2,"replay",...opts,"--artifact","current.json").error,"ValueError");
  write("event.json",{...event,source_id:"live-1"});
  const live=run(0,...intake,"--authorize");
  const harness=file("producer.mjs");
  const code="import {readFileSync} from 'node:fs'; const raw=readFileSync('observed.json','utf8'); if(raw==='delay')setTimeout(()=>{},30000);else console.log(raw==='vary'?JSON.stringify({ok:false,pid:process.pid}):raw);";
  writeFileSync(harness,code);
  write("argv.json",[process.execPath,harness]);
  const register=["register-runner","--task",live.task,"--argv","argv.json","--project",".","--harness",harness];
  assert.equal(run(2,...register).error,"PermissionError");
  const registration=run(0,...register,"--authorize");
  const auth=["--task",live.task,"--authorize"];
  const confirm=["confirm",...auth,"--oracle","oracle.json","--live"];
  const check=["replay",...auth,"--live"];
  writeFileSync(file("observed.json"),"vary");
  assert.equal(run(2,...confirm).error,"ValueError");
  assert.equal(run(0,"task","--task",live.task).status,"triage");
  write("observed.json",event.artifact);
  assert.equal(run(2,...confirm,"--artifact","event.json").error,"ValueError");
  const observed=run(0,...confirm);
  assert.equal(observed.coverage,"live-artifact-contract");
  assert.equal(observed.red.producer_sha,registration.producer_sha);
  assert.equal(run(2,...register,"--authorize").error,"ValueError");
  assert.equal(run(1,...check).passed,false);
  write("observed.json",{ok:true,nested:{"a/b":[null]}});
  assert.equal(run(0,...check).passed,true);
  assert.equal(run(2,"replay",...auth,"--artifact","current.json").error,"ValueError");
  assert.equal(run(0,"task","--task",live.task).status,"confirmed");
  assert.equal(run(0,...check).passed,true);
  writeFileSync(harness,code+"\n// drift");
  assert.equal(run(2,...check).error,"ValueError");
  assert.equal(run(0,"task","--task",live.task).status,"confirmed");
  writeFileSync(harness,code);
  writeFileSync(file("observed.json"),"not json");
  assert.equal(run(2,...check).error,"ValueError");
  writeFileSync(file("observed.json"),"delay");
  assert.equal(run(2,...check).error,"ValueError");
  write("observed.json","x".repeat(1050000));
  assert.equal(run(2,...check).error,"ValueError");
});

function transferEvidence(repo) {
  const source=join(repo,"source");
  mkdirSync(source);
  const project=digest(process.platform==="win32"?source.toLowerCase():source);
  const task="stored-regression";
  const artifact=count=>canonical({engineering:{lane:"backend",resources_outstanding:count},private:"local-only"});
  const oracle=canonical([{pointer:"/engineering/lane",op:"equals",expected:"backend"},
    {pointer:"/engineering/resources_outstanding",op:"equals",expected:0}]);
  const baseline=artifact(2),candidate=artifact(0);
  const verifier_sha="45213bd4db11780a6453138b9a112155bc128e0bebce38f31df77745575b3dc2";
  const receipt=(data,failed)=>canonical({tests:2,failed,artifact_sha:digest(data),oracle_sha:digest(oracle),
    verifier_sha,producer_sha:null,project,task});
  const db=new DatabaseSync(join(repo,"failures.db"));
  try {
    db.exec(`PRAGMA user_version=1;
      CREATE TABLE events(id TEXT,project TEXT,fingerprint TEXT,artifact TEXT);
      CREATE TABLE tasks(id TEXT,oracle TEXT,verifier_sha TEXT,baseline TEXT,producer TEXT,red TEXT,green TEXT);
      CREATE TABLE counterexamples(task TEXT,fingerprint TEXT,artifact_sha TEXT,oracle_sha TEXT);`);
    db.prepare("INSERT INTO events VALUES (?,?,?,?)").run(task,project,"event",baseline);
    db.prepare("INSERT INTO tasks VALUES (?,?,?,?,?,?,?)").run(task,oracle,verifier_sha,baseline,null,
      receipt(baseline,["test_001"]),receipt(candidate,[]));
    db.prepare("INSERT INTO counterexamples VALUES (?,?,?,?)").run(task,"event",digest(baseline),digest(oracle));
  } finally { db.close(); }
  writeFileSync(join(repo,"candidate.json"),candidate);
  return task;
}

if (!referenceOnly) test("impact transfer replays private evidence and authenticates recipient guidance",()=>{
  const {repo,env}=workspace("impact-transfer");
  const task=transferEvidence(repo);
  let seq=0;
  function run(code,store,action,...args) {
    const id="transfer-"+(++seq);
    const result=spawnSync(blood,["verify-control","run","--root",".","--id",id,"impact","--",
      "transfer","--store",store,action,...args],{cwd:repo,env,encoding:"utf8",windowsHide:true,timeout:15000});
    if(result.error) throw result.error;
    const read=name=>readFileSync(join(repo,".scratch/evidence",id,name+".txt"),"utf8");
    assert.equal(result.status,code,result.stderr+read("stderr"));
    const value=JSON.parse(read(code?"stderr":"stdout"));
    if(code) assert.equal(value.operation,action);
    return value;
  }
  const base=["--failure-store","failures.db","--candidate","candidate.json"];
  const intake=["issuer.db","intake","--project","source",...base,"--task",task,"--lane=backend","--lesson","resource-lifecycle"];
  const recommend=["receiver.db","recommend","--lane","backend"];
  assert.deepEqual(run(0,...recommend),[]);
  assert.equal(run(2,...intake).error,"PermissionError");
  const bundle=run(0,...intake,"--authorize");
  assert.equal(bundle.assertions,2);
  assert.equal(bundle.expires-bundle.issued,604800);
  assert.doesNotMatch(JSON.stringify(bundle),/local-only|stored-regression/);
  assert.equal(run(2,...intake,"--authorize").error,"ValueError");
  writeFileSync(join(repo,"bundle.json"),canonical(bundle));
  const publish=["issuer.db","export",...base,"--project","source","--authorize","--bundle","bundle.json","--output","public.json"];
  assert.deepEqual(run(0,...publish),bundle);
  assert.equal(run(2,...publish).error,"FileExistsError");
  assert.equal(readFileSync(join(repo,"public.json"),"utf8"),canonical(bundle)+"\n");
  const accept=["receiver.db","import",...base,"--project",".","--source-project","source","--source-store","issuer.db",
    "--bundle","public.json","--authorize"];
  assert.equal(run(2,...accept).error,"PermissionError");
  accept.push("--authorize-source");
  for(const invalid of [{lane:"general"},{signature:"0".repeat(64)},{extra:"private"},{threshold:true}]) {
    writeFileSync(join(repo,"changed.json"),canonical({...bundle,...invalid}));
    assert.equal(run(2,...accept,"--bundle=changed.json").error,"ValueError");
  }
  writeFileSync(join(repo,"changed.json"),canonical(bundle).replace('{"assertions":2','{"assertions":2,"assertions":2'));
  assert.equal(run(2,...accept,"--bundle=changed.json").error,"ValueError");
  assert.equal(run(2,...accept,"--candidate=changed.json").error,"ValueError");
  assert.equal(run(2,...accept,"--project=source").error,"ValueError");
  const sourceDb=new DatabaseSync(join(repo,"failures.db"));
  try {
    const {green}=sourceDb.prepare("SELECT green FROM tasks").get();
    sourceDb.exec("UPDATE tasks SET green=NULL");
    assert.equal(run(2,...accept).error,"ValueError");
    sourceDb.prepare("UPDATE tasks SET green=?").run(green);
  } finally { sourceDb.close(); }
  assert.deepEqual(run(0,...accept),{confirmed:1,green:1,lane:"backend",lesson:"resource-lifecycle"});
  assert.equal(run(2,...accept).error,"ValueError");
  assert.deepEqual(run(0,...recommend),["resource-lifecycle: Bound resource use and test cleanup on failure paths."]);
  assert.deepEqual(run(0,...recommend,"--lane=frontend"),[]);
  assert.deepEqual(run(0,...recommend,"--project=source"),[]);
  const db=new DatabaseSync(join(repo,"receiver.db"));
  try { db.exec("UPDATE accepted SET seal='invalid'"); } finally { db.close(); }
  assert.deepEqual(run(0,...recommend),[]);
});

if (!referenceOnly) test("private campaign ranking, paired promotion and read-only shadow replay",()=>{
  const {repo,env,git}=workspace("impact-strategy");
  const bin=join(env.HOME,"bin");
  mkdirSync(bin,{recursive:true});
  writeFileSync(join(bin,process.platform==="win32"?"omp.exe":"omp"),image,{mode:0o755});
  env.PATH=bin+delimiter+env.PATH;
  for(const [name,content] of Object.entries({
    "brand/brand.json":JSON.stringify({slug:"notes",commandName:"write"}),
    "plugins/notes/commands/write.md":"run $ARGUMENTS now",
    "plugins/notes/skills/edit/SKILL.md":"Review changes",
  })) {
    const path=join(repo,name);
    mkdirSync(dirname(path),{recursive:true});
    writeFileSync(path,content);
  }
  git("add","brand","plugins");
  git("commit","-qm","Pinned selection");
  const commit=git("rev-parse","HEAD");
  const archive=spawnSync("git",["archive","--mtime=2000-01-01T00:00:00Z",commit+":plugins/notes/skills"],{cwd:repo,env});
  assert.equal(archive.status,0,String(archive.stderr));
  function write(file,value) {
    const path=join(repo,".scratch/impact",file);
    mkdirSync(dirname(path),{recursive:true});
    writeFileSync(path,typeof value==="string"?value:JSON.stringify(value));
  }
  function invoke(id,code,...args) {
    const result=spawnSync(blood,["verify-control","run","--root",".","--id",id,"impact","--",...args],
      {cwd:repo,env,encoding:"utf8",windowsHide:true,timeout:30000});
    if(result.error) throw result.error;
    const read=file=>readFileSync(join(repo,".scratch/evidence",id,file+".txt"),"utf8");
    assert.equal(result.status,code,result.stderr+read("stderr"));
    if(code) return read("stderr");
    return args.includes("--help")?read("stdout"):JSON.parse(read("stdout"));
  }
  for(const verb of ["rank","shadow","dispatch"]) {
    assert.match(invoke("usage-"+verb,0,"strategy",verb,"--help"),new RegExp("impact strategy "+verb+" "));
  }
  assert.match(invoke("conflict",2,"campaign","--plan-only","--allow-model-runs","--pool=a","--history=b"),/exactly one/);
  const lanes=["bugfix","feature","review","ui","workflow"];
  const tasks=Array.from({length:30},(_,i)=>({id:"private-"+i,lane:lanes[i%5],prompt:"Private request "+i,
    files:{"index.js":"old"},reference:{"index.js":"new"},oracle:oracle+"\n// "+i}));
  const manifest_cases=Object.fromEntries(tasks.map(item=>[item.id,canonical(item)]));
  const manifest=spawnSync(blood,["verify-control","impact-arm-summary","--root","."],
    {cwd:repo,env,encoding:"utf8",input:JSON.stringify({manifest_cases,seed:7})});
  assert.equal(manifest.status,0,manifest.stderr);
  const run="demo-c1-m0",model="local/main",refs={baseline:"before",candidate:commit};
  const profile={mode:"agent",public_controls:false,refs,omp:"fixture-version",max_cost:0.25,max_time:"1m",candidate_sha256:digest(archive.stdout)};
  const plan={...JSON.parse(manifest.stdout),settings:{...profile,model}};
  const pin=digest(canonical(plan));
  write(run+"/plan.json",plan);
  write(run+"/digest.json",JSON.stringify(pin));
  write(run+"/tasks.json",tasks);
  const rank=["strategy","rank","--run",run,"--arm","baseline"];
  const [empty]=invoke("pending",0,...rank);
  assert.equal(empty.assigned,90);
  assert.equal(empty.routable,false);
  const controls={},pre=run+"/preflight/check-1/";
  for(const {id} of tasks) {
    for(const label of ["original","reference"]) {
      const {code,stdout}=tap(label==="reference");
      write(pre+id+"/"+label+"/result.json",{verifier_exit:code});
      write(pre+id+"/"+label+"/verification.tap",stdout);
    }
    controls[id]={status:"passed",maintenance:[names[0]],repair:[names[1]],
      original:{[names[0]]:true,[names[1]]:false},reference:{[names[0]]:true,[names[1]]:true}};
  }
  write(pre+"summary.json",{manifest:pin,tasks:controls});
  for(const job of plan.assignments) {
    const dir=run+"/"+job.attempt+"/";
    const pass=job.arm==="candidate"||Number(job.task.split("-")[1])>=5;
    const {code,stdout}=tap(pass);
    const start={...job,manifest:pin};
    write(dir+"started.json",start);
    write(dir+"verification.tap",stdout);
    write(dir+"events.jsonl",JSON.stringify({type:"message_end",message:{role:"assistant",provider:"local",
      model:"main",usage:{totalTokens:10},content:[{type:"text",text:"answer"}]}})+"\n");
    write(dir+"result.json",{...start,status:pass?"passed":"failed",oracle_passed:pass,verifier_exit:code,
      observed:[...names].sort(),tap_sha256:digest(JSON.stringify(stdout)),exit:0,models:[model],
      contaminated:false,wall_seconds:5,tokens:10});
  }
  const [ranked]=invoke("ranked",0,...rank,"--lane=feature");
  assert.equal(ranked.assigned,18);
  assert.equal(ranked.pass_rate,5/6);
  assert.equal(ranked.routable,true);
  assert.match(invoke("repeat",2,...rank,"--run",run),/distinct identities/);
  const schedule={models:[model],cycles:1,runs:[[run]],plan_only:false,family_size:1,seed:7,settings:plan.settings,attempts:180};
  const campaign="campaigns/demo/";
  const decision={selected:"candidate",models:{[model]:{eligible:true,metric:"pass_rate_gain",effect:1/6,
    one_sided_sign_p:0.03125,alpha:0.05,quality_by_lane:Object.fromEntries(lanes.map(k=>[k,1/6])),worst_task_delta:0}}};
  const state={runs:[run],plans:[pin],alpha:0.05,schedule:digest(canonical(schedule)),decision};
  write(campaign+"cycle-1.json",JSON.stringify(state).replace('"worst_task_delta":0','"worst_task_delta":0.0'));
  const dispatch="dispatch/first/";
  const selection={model,arm:"baseline",lane:"feature",confidence:0.75,ref:"before",profile:digest(canonical(profile)),dry_run:false};
  write(dispatch+"selection.json",selection);
  write(dispatch+"delivery.json","{}");
  write(dispatch+"outcome.json",{selection:digest(canonical(selection)),output:digest("{}"),exit:0});
  const replay=["strategy","shadow","--dispatch","first","--campaign","demo","--allow-model",model];
  write(campaign+"schedule.json",{...schedule,plan_only:true});
  assert.match(invoke("noauthorization",2,...replay),/plan-only/);
  write(campaign+"schedule.json",schedule);
  const report=invoke("replayed",0,...replay);
  assert.deepEqual(report.shadow,{model,lane:"feature",arm:"candidate",ref:commit,assigned:18,cycles:1,
    runs:[run],campaigns:["demo"],profile:selection.profile,confidence:1});
  assert.equal(report.shadow_executed,false);
  assert.equal(report.historical_probability_delta,0.25);
  const route=["strategy","dispatch","--campaign","demo","--lane","feature","--allow-model",model,"--id","check","--repo",".","--prompt","check repo","--dry-run"];
  assert.match(invoke("mixedmode",2,...route,"--allow-model-runs"),/choose/);
  assert.match(invoke("reused",2,...route,"--history-campaign=demo"),/duplicate campaign/);
  mkdirSync(join(repo,"source"));
  const issue=n=>({engineering:{lane:"backend",resources_outstanding:n}});
  writeFileSync(join(repo,"event.json"),canonical({source:"crash",source_id:"a",error_code:"OPEN",artifact:issue(1)}));
  writeFileSync(join(repo,"oracle.json"),canonical([{pointer:"/engineering/lane",op:"equals",expected:"backend"},
    {pointer:"/engineering/resources_outstanding",op:"equals",expected:0}]));
  writeFileSync(join(repo,"candidate.json"),canonical(issue(0)));
  const incident=["failures","--store","failures.db"];
  const {task}=invoke("capture",0,...incident,"ingest","--project","source","--event","event.json","--authorize");
  invoke("confirm",0,...incident,"confirm","--oracle","oracle.json","--task",task,"--authorize");
  invoke("green",0,...incident,"replay","--artifact","candidate.json","--task",task,"--authorize");
  const transfer=["transfer","--store","issuer.db","intake","--project","source","--task",task,
    "--lane","backend","--lesson","resource-lifecycle"];
  const approved=["--authorize","--candidate","candidate.json","--failure-store","failures.db"];
  const bundle=invoke("issue",0,...transfer,...approved);
  writeFileSync(join(repo,"approved.json"),canonical(bundle));
  invoke("accept",0,"transfer","--store","local.db","import",...approved,"--project",".","--authorize-source",
    "--source-project","source","--source-store","issuer.db","--bundle","approved.json");
  invoke("route",0,...route,"--lessons","local.db","--lesson-lane","backend");
  const folder=join(repo,".scratch/impact/dispatch/check");
  const saved=JSON.parse(readFileSync(join(folder,"selection.json"),"utf8"));
  assert.equal(saved.dry_run,true);
  assert.equal(saved.lesson_count,1);
  assert.equal(saved.ref,commit);
  assert.equal(readFileSync(join(folder,"skills/edit/SKILL.md"),"utf8"),"Review changes");
  assert.match(invoke("dry",2,...replay,"--dispatch=check"),/dry run/);
  write(run+"/a001/events.jsonl",JSON.stringify({type:"message_end",message:{role:"assistant",provider:"local",
    model:"main",usage:{totalTokens:11},content:[{type:"text",text:"answer"}]}})+"\n");
  assert.match(invoke("tampered",2,...replay),/drifted execution/);
  write(dispatch+"delivery.json","{}\n");
  assert.match(invoke("altered",2,...replay),/production evidence changed/);
});

if (!referenceOnly) test("impact report and effort run without the Python checkout",()=>{
  const {repo,env}=workspace("impact-native-operators");
  const dir=join(repo,".scratch/impact/frozen");
  mkdirSync(dir,{recursive:true});
  const write=(name,value)=>writeFileSync(join(dir,name),JSON.stringify(value));
  const tasks=JSON.parse(readFileSync(new URL("../../evals/impact/corpus.json",import.meta.url),"utf8"));
  const manifest_cases=Object.fromEntries(tasks.map(item=>[item.id,canonical(item)]));
  const manifest=spawnSync(blood,["verify-control","impact-arm-summary","--root","."],
    {cwd:repo,env,encoding:"utf8",input:JSON.stringify({manifest_cases,seed:7})});
  assert.equal(manifest.status,0,manifest.stderr);
  const plan={...JSON.parse(manifest.stdout),settings:{mode:"controls"}};
  const pin=digest(canonical(plan));
  write("plan.json",plan);
  write("digest.json",pin);
  write("tasks.json",tasks);
  function invoke(id,code,...args) {
    const result=spawnSync(blood,["verify-control","run","--root",".","--id",id,"impact","--",...args],
      {cwd:repo,env,encoding:"utf8",input:"",windowsHide:true});
    const evidence=join(repo,".scratch/evidence",id);
    const read=name=>readFileSync(join(evidence,name),"utf8");
    assert.equal(result.status,code,result.stderr+read("stderr.txt"));
    assert.equal(JSON.parse(read("command.json"))[0],"dmb");
    return read(code===2?"stderr.txt":"stdout.txt");
  }
  const empty=JSON.parse(invoke("empty",1,"report","--id=frozen"));
  assert.equal(empty.complete,false);
  assert.ok(Object.is(empty.arms.baseline.worker_seconds,-0));
  mkdirSync(join(dir,"a001"));
  assert.match(invoke("orphan",2,"report","--id=frozen"),/missing started.json/);
  write("a001/started.json",{...plan.assignments[0],manifest:pin});
  const args=["effort","--id","frozen","--attempt","a001","--active-seconds","1.25","--review-seconds","0",
    "--rework-seconds","2","--correction-turns","1","--interventions","0"];
  assert.match(invoke("missing",2,...args.slice(0,-2)),/interventions/);
  assert.equal(JSON.parse(invoke("note",0,...args)).active_seconds,1.25);
  const note=JSON.parse(readFileSync(join(dir,"a001/effort.json"),"utf8"));
  assert.equal(note.manifest,pin);
  assert.equal(note.correction_turns,1);
  assert.match(invoke("again",2,...args),/effort/);
  write("tasks.json",tasks.map((item,i)=>i===0?{...item,prompt:tasks[1].prompt.toUpperCase()}:item));
  assert.match(invoke("duplicate",2,"report","--id","frozen"),/duplicate/);
  write("tasks.json",tasks);
  write("digest.json","changed");
  assert.match(invoke("changed",2,"report","--id","frozen"),/changed corpus/);
  assert.match(invoke("before",2,"preflight","--id","frozen"),/changed corpus/);
  assert.match(invoke("runbad",2,"run","--id","frozen"),/changed corpus/);
  assert.match(invoke("limit",2,"run","--id","frozen","--limit","181"),/limit/);
  write("digest.json",pin);
  assert.match(invoke("overlap",2,"plan","--controls","--id","copy","--exclude",".scratch/impact/frozen/tasks.json"),/overlap/);
  assert.match(invoke("mixed",2,"plan","--controls","--id","copy","--model","unused"),/controls/);
  const agentArgs=["plan","--id","comparison","--model","test/editor","--baseline","A","--candidate","B"];
  assert.match(invoke("uncapped",2,...agentArgs),/--max-cost and --max-time/);
  assert.match(invoke("badtime",2,...agentArgs,"--max-cost=1","--max-time=0s"),/positive caps/);
  assert.match(invoke("public",2,...agentArgs,"--max-cost=1","--max-time=5m","--corpus",".scratch/impact/frozen/tasks.json"),/overlap/);
  assert.match(invoke("path",2,"plan","--controls","--id","../copy"),/invalid impact run ID/);
  invoke("blocked",2,"run","--id","frozen","--limit","2");
  const summary=JSON.parse(readFileSync(join(repo,".scratch/evidence/blocked/stdout.txt"),"utf8"));
  assert.deepEqual(summary,{mode:"controls",attempted:[["a002","blocked"]]});
  assert.deepEqual(JSON.parse(readFileSync(join(dir,"a002/result.json"),"utf8")).status,"blocked");
  assert.equal(JSON.parse(readFileSync(join(dir,"a001/effort.json"),"utf8")).manifest,pin);
  const agent={...plan,settings:{mode:"agent",model:"example"}};
  write("plan.json",agent);
  write("digest.json",digest(canonical(agent)));
  assert.match(invoke("consent",2,"run","--id","frozen"),/live runs require --allow-model-runs/);
  const refused={...plan,settings:{mode:"agent",image:"unverified-tag"}};
  const trial=join(repo,".scratch/impact/refused");
  mkdirSync(trial);
  for(const [name,value] of Object.entries({plan:refused,digest:digest(canonical(refused)),tasks}))
    writeFileSync(join(trial,name+".json"),JSON.stringify(value));
  assert.match(invoke("preflight-denied",2,"run","--id","refused","--allow-model-runs","--limit","1"),/preflight failed/);
  assert.equal(readdirSync(trial).some(name=>/^a[0-9]/.test(name)),false);
  const evidence=join(trial,"preflight");
  const check=JSON.parse(readFileSync(join(evidence,readdirSync(evidence)[0],"summary.json"),"utf8"));
  assert.deepEqual(Object.keys(check.tasks).sort(),tasks.map(task=>task.id).sort());
  assert.ok(Object.values(check.tasks).every(row=>row.status==="failed"));
});

if (!referenceOnly) test("impact dashboard serves only live public aggregates without Python",{timeout:30000},async t=>{
  const {repo,env}=workspace("impact-dashboard");
  const dir=join(repo,".scratch/impact/demo");
  mkdirSync(dir,{recursive:true});
  const write=(name,data)=>writeFileSync(join(dir,name),JSON.stringify(data));
  const tasks=JSON.parse(readFileSync(new URL("../../evals/impact/corpus.json",import.meta.url),"utf8"));
  tasks[0].prompt="PRIVATE_PROMPT_SENTINEL";
  const manifest_cases=Object.fromEntries(tasks.map(item=>[item.id,canonical(item)]));
  const result=spawnSync(blood,["verify-control","impact-arm-summary","--root","."],
    {cwd:repo,env,encoding:"utf8",input:JSON.stringify({manifest_cases,seed:7})});
  assert.equal(result.status,0,result.stderr);
  const plan={...JSON.parse(result.stdout),settings:{mode:"controls",private:"PRIVATE_SETTING"}};
  const pin=digest(canonical(plan));
  write("tasks.json",tasks);
  write("plan.json",plan);
  write("digest.json",pin);
  for(const source_id of ["one","two"]) {
    writeFileSync(join(repo,"event.json"),JSON.stringify({source:"verification",source_id,
      message:"PRIVATE_FAILURE_SENTINEL",component:"operator",artifact:{secret:"PRIVATE_ARTIFACT_SENTINEL"}}));
    const ingest=spawnSync(blood,["verify-control","run","--root",".","--id","event-"+source_id,"impact","--",
      "failures","--store","failures.db","ingest","--event","event.json","--project",".","--authorize"],
      {cwd:repo,env,encoding:"utf8",windowsHide:true,timeout:10000});
    assert.ifError(ingest.error);
    assert.equal(ingest.status,0,ingest.stderr);
  }
  const child=spawn(blood,["verify-control","run","--root",".","--id","view","impact","--","dashboard",
    "--port","0","--id","demo","absent","--id","demo","--store","failures.db"],{cwd:repo,env,windowsHide:true});
  t.after(()=>child.kill());
  const port=await new Promise((resolve,reject)=>{
    let log="";
    child.once("error",reject);
    child.once("exit",code=>reject(new Error("Dashboard exited "+code+" "+log)));
    child.stderr.on("data",s=>log+=s);
    child.stdout.on("data",s=>{
      log+=s;
      const match=log.match(/http:\/\/127\.0\.0\.1:(\d+)\//);
      if(match)resolve(Number(match[1]));
    });
  });
  const get=(path,headers={},method="GET")=>new Promise((resolve,reject)=>{
    const req=request({host:"127.0.0.1",port,path,headers,method,agent:false,timeout:5000},res=>{
      let body="";
      res.setEncoding("utf8");
      res.on("data",s=>body+=s);
      res.on("end",()=>resolve({code:res.statusCode,headers:res.headers,body}));
    });
    req.on("timeout",()=>req.destroy(new Error("dashboard timeout")));
    req.on("error",reject);
    req.end();
  });
  const snapshot=async()=>{
    const r=await get("/api/state");
    assert.equal(r.code,200);
    assert.equal(r.headers["cache-control"],"no-store");
    assert.ok(!r.body.includes("PRIVATE_")&&!r.body.includes(JSON.stringify(repo).slice(1,-1)));
    return JSON.parse(r.body);
  };
  const state=await snapshot();
  assert.deepEqual(state.runs.map(r=>r.status),["partial","unavailable"]);
  assert.equal(state.runs[0].report.arms.baseline.statuses.missing,90);
  assert.deepEqual(state.failures,{status:"available",escaped_defects:0,recurring:1,counterexamples:0});
  for(const path of ["/","/dashboard.css","/dashboard.js"]){
    const r=await get(path);
    assert.equal(r.code,200);
    assert.match(r.headers["content-security-policy"],/default-src 'self'/);
    assert.equal(r.body,readFileSync(new URL("../../evals/impact/dashboard"+(path==="/"?"/index.html":path),import.meta.url),"utf8"));
  }
  assert.equal((await get("/api/state",{Host:"other.invalid"})).code,403);
  assert.equal((await get("/api/state",{Origin:"https://other.invalid"})).code,403);
  assert.equal((await get("/../run.py")).code,404);
  assert.equal((await get("/api/state",{},"POST")).code,405);
  const invalidRun=async()=>{
    const run=(await snapshot()).runs[0];
    assert.equal(run.status,"invalid");
    assert.ok(!("report" in run));
  };
  for (const name of process.platform==="win32"?["a999","A999"]:["a999"]) {
    mkdirSync(join(dir,name));
    write(name+"/started.json",{attempt:name,manifest:pin});
    await invalidRun();
    unlinkSync(join(dir,name,"started.json"));
    rmdirSync(join(dir,name));
  }
  const moved=join(dirname(dir),"referent");
  if(process.platform==="win32"){
    renameSync(dir,moved);
    renameSync(moved,join(dirname(dir),"DEMO"));
    assert.equal((await snapshot()).runs[0].status,"partial");
  }
  renameSync(dir,moved);
  symlinkSync(moved,dir,process.platform==="win32"?"junction":"dir");
  try { await invalidRun(); } finally { unlinkSync(dir); renameSync(moved,dir); }
  const job=plan.assignments[0];
  mkdirSync(join(dir,job.attempt));
  write(job.attempt+"/started.json",{...job,manifest:pin,started:10});
  assert.equal((await snapshot()).runs[0].report.arms[job.arm].statuses.abandoned,1);
  write(job.attempt+"/result.json",{...job,manifest:pin,started:10,ended:13,status:"error",
    wall_seconds:3,retries:2,tool_calls:4,cost:.25,verification_seconds:.5,tokens:10});
  const arm=(await snapshot()).runs[0].report.arms[job.arm];
  assert.equal(arm.statuses.error,1);
  assert.equal(arm.retries,2);
  assert.equal(arm.observed_cost,.25);
  assert.equal(arm.observed_verification_seconds,.5);
  assert.equal(arm.observed_tokens,10);
  assert.equal(arm.pass_rate,0);
  for(const key of ["cost_estimate","verification_seconds","tokens"]) assert.equal(arm[key],null);
  writeFileSync(join(repo,"failures.db"),"not sqlite");
  assert.equal((await snapshot()).failures.status,"unavailable");
  write("digest.json","changed");
  const invalid=(await snapshot()).runs[0];
  assert.equal(invalid.status,"invalid");
  assert.ok(!("report" in invalid));
});
