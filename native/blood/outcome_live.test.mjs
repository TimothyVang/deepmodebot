// node native/blood/outcome_live.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/outcome_live.test.mjs --reference-only path/to/reference/dmb.exe
import {assertSpawned,installFixture} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {copyFileSync,existsSync,mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import {DatabaseSync} from "node:sqlite";
import test from "node:test";
import {bin,blood,referenceOnly,rust,workspace,moveFolder} from "./live.test.mjs";

const windows=process.platform==="win32";
const suffix=windows?".exe":"";
const tools=join(bin,"offline-outcome");
mkdirSync(tools);
const fixture=join(tools,"omp"+suffix);
installFixture(fixture);
const hash=data=>createHash("sha256").update(data).digest("hex");
const fixtureHash=hash(readFileSync(fixture));
const programs=[rust,...(referenceOnly?[]:[blood])].map((program,index)=>{
  const exe=join(tools,"dmb-outcome-"+index+suffix);
  copyFileSync(program,exe);
  return exe;
});
const options=["--task","notes","--run-id","demo"];
const runs=".scratch/notes-demo-runs/";
const model="mock/primary";
const launch={model,max_cost:0.25,max_time:"5s",skills:["edit"],prompt:"Check title"};
const consent="--allow-model-runs";

function compare(command,exercise) {
  test("verify-control "+command,()=>{
    function scenario(binary) {
      const {repo,env}=workspace(command);
      const agent=join(env.HOME,"synthetic-omp");
      mkdirSync(agent);
      Object.assign(env,{PATH:tools,OMP_AGENT_DIR:agent,PI_CODING_AGENT_DIR:agent,DMB_OUTCOME_FIXTURE:"1"});
      const probe=spawnSync(fixture,["--fixture-probe"],{cwd:repo,env,encoding:"utf8",windowsHide:true});
      assert.equal(probe.stdout.trim(),"offline-outcome-v1");
      const records=[];
      function metadata() {
        const db=new DatabaseSync(join(agent,"agent.db"));
        try {
          // Only provider, type and synthetic IDs exist. There is no credential material.
          db.exec(`
            CREATE TABLE auth_credentials(id,provider TEXT,credential_type TEXT,disabled_cause TEXT);
            INSERT INTO auth_credentials VALUES ('demo','mock','oauth',NULL),(42,'mock','oauth',NULL),
              ('unused','mock','other','disabled');
          `);
        } finally { db.close(); }
      }
      function write(file,value) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof value==="string"?value:JSON.stringify(value));
      }
      function artifact(file) {
        const raw=readFileSync(join(repo,file),"utf8");
        const data=file.endsWith(".json")?JSON.parse(raw):raw;
        records.push({file,data});
        return data;
      }
      function run(args,packet=null,status=0) {
        assert.equal(hash(readFileSync(fixture)),fixtureHash);
        const argv=["verify-control",command,"--root",".",...args];
        const proc=spawnSync(binary,argv,{cwd:repo,env,input:JSON.stringify(packet),encoding:"utf8",
          timeout:30000,windowsHide:true});
        assertSpawned(proc);
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[binary,...argv,stdout,stderr].join(" "));
        // Concurrent exits can arrive in either order. Keep all names and exit codes.
        const normalized=stdout.replace(/(?:^finished \d+ exit -?\d+ after \d+s\n)+/gm,
          block=>block.replace(/after \d+s/g,"after <time>").trimEnd().split("\n").sort().join("\n")+"\n");
        const output=!status&&command.startsWith("impact-")?JSON.parse(stdout):normalized;
        records.push({args,status,output,stderr});
        return output;
      }
      exercise({run,write,artifact,metadata,repo,env});
      return {home:env.HOME,records};
    }
    const expected=scenario(programs[0]);
    if (!referenceOnly) {
      moveFolder(expected.home,expected.home+"-reference");
      assert.deepEqual(scenario(programs[1]),expected);
    }
  });
}

function elapsed(row) {
  assert.ok(Number.isSafeInteger(row.wall_seconds)&&row.wall_seconds>=0);
  delete row.wall_seconds;
}

compare("outcome-run",({run,write,artifact,metadata,repo})=>{
  const candidates={};
  for (const n of [1,2]) {
    const folder=".scratch/notes-demo-"+n;
    write(folder+"/README.md","Notes\n");
    write(runs+n+"/prompt.txt",n===1?" Edit demo\r\n":"Plain demo\n");
    candidates[n]={folder:join(repo,folder),skills:n===1?["edit","read"]:[]};
  }
  write(runs+"key.json",{candidates});
  const args=[...options,"--model="+model,"--max-cost","0.25","--max-time=5s"];
  run(["--help"]);
  run(options,null,2);
  run([...options,"--model","no-provider"],null,2);
  run([...args,"--max-cost","0"],null,2);
  run(args,null,2);
  metadata();
  run([...options,"--model","other/demo"],null,2);
  assert.ok(!existsSync(join(repo,runs,"1/command.json")));
  assert.match(run(args),/finished 1 exit 0/);
  const key=artifact(runs+"key.json");
  assert.deepEqual(key.runtime.oauth_credential_ids,["42","demo"]);
  assert.equal(key.runtime.omp,"omp-test 1.0");
  for (const n of [1,2]) {
    const row=key.candidates[n];
    assert.equal(row.exit,0);
    elapsed(row);
    const dir=runs+n+"/";
    assert.equal(artifact(dir+"command.json")[0],fixture);
    artifact(dir+"runtime.yml");
    artifact(dir+"events.jsonl");
    artifact(dir+"stderr.txt");
  }
  run(args,null,2);
});

compare("outcome-judge",({run,write,artifact,metadata,repo})=>{
  const task="evals/outcome/tasks/notes/";
  write(task+"project/README.md","Notes\n");
  write(task+"prompt.txt","Please judge notes.\n");
  write(task+"rubric.md","1. **Title** is visible.\n");
  for (const label of ["base","A","B"]) write(".scratch/notes-demo-review/"+label+"/repo/README.md",label);
  write(runs+"key.json",{candidates:{1:{},2:{}}});
  write(runs+"measurements.json",{1:{label:"A",variant:"plain"},2:{label:"B",variant:"candidate"}});
  run(["--help"]);
  run([...options,"--judge-model",model,"--judge-model",model],null,2);
  const preview=run([...options,"--dry-run"]);
  assert.ok(preview.includes("Please judge notes."));
  artifact(runs+"judge-prompt.txt");
  assert.ok(!existsSync(join(repo,runs,"judge-models.json")));
  metadata();
  const args=[...options,"--judge-model",model,"--judge-model","mock/second"];
  assert.match(run(args),/scores parsed/);
  const models=artifact(runs+"judge-models.json");
  const saved=artifact(runs+"judges.json");
  const packs=new Set();
  for (const [index,name] of models.entries()) {
    const dir=runs+"judge-"+(index+1)+"/";
    const meta=artifact(dir+"meta.json");
    elapsed(meta);
    assert.equal(meta.exit,0);
    assert.equal(meta.pack,saved.judges[name].pack);
    assert.ok(saved.judges[name].eligible);
    assert.equal(dirname(dirname(meta.pack)),join(repo,".scratch"));
    assert.equal(readFileSync(join(meta.pack,"A/repo/README.md"),"utf8"),"A");
    packs.add(meta.pack);
    meta.pack=saved.judges[name].pack="<private-pack-"+index+">";
    for (const file of ["runtime.yml","events.jsonl","reply.md","stderr.txt"]) artifact(dir+file);
  }
  assert.equal(packs.size,2);
  run(args,null,2);
  run([...options,"--reparse"]);
});

compare("impact-attempt",({run,write,artifact,metadata,repo})=>{
  const dir=".scratch/impact/test";
  const args=[dir,consent];
  write(dir+"/project/.omp/skills/edit/SKILL.md","Edit notes\n");
  run([dir],launch,2);
  run([dir,"--dry-run"],launch,2);
  for (const invalid of [{max_cost:-1},{max_time:"5"},{max_time:"00s"},{skills:[]},
    {skills:["missing"]},{skills:["edit","edit"]}]) run(args,{...launch,...invalid},2);
  run(args,launch,2);
  metadata();
  const result=run(args,launch);
  assert.equal(result.exit,0);
  assert.equal(result.confidence,0.75);
  assert.equal(result.tokens,24);
  assert.equal(result.contaminated,false);
  const command=artifact(dir+"/command.json");
  assert.ok(command.includes("--skill="+join(repo,dir,"project/.omp/skills/edit")));
  for (const file of ["runtime.yml","events.jsonl","stderr.txt"]) artifact(dir+"/"+file);
  run(args,launch,2);
  for (const [prompt,status] of [["Report drift","model_drift"],["Return error","error"]]) {
    const folder=dir+"-"+status;
    write(folder+"/project/.omp/skills/edit/SKILL.md","Edit notes\n");
    assert.equal(run([folder,consent],{...launch,prompt}).status,status);
  }
});

compare("impact-delivery",({run,write,artifact,repo,env})=>{
  const id="preview";
  const dir=".scratch/impact/dispatch/"+id+"/";
  const selection={accounting_cap:launch.max_cost,dry_run:true,model};
  const selection_digest=hash(JSON.stringify(selection));
  const packet={...launch,repo,selection_digest,dry_run:true};
  write(dir+"selection.json",selection);
  write(dir+"skills/edit/SKILL.md","Edit notes\n");
  writeFileSync(join(env.HOME,"runtime.json"),JSON.stringify({allowed_harnesses:["omp"],
    harness_priority:["omp"],db_path:env.DMB_STUDIO_DB,worktrees_dir:join(env.HOME,"worktrees")}));
  run(["Invalid"],packet,2);
  run([id,consent],packet,2);
  run([id],{...packet,dry_run:false},2);
  run([id],{...packet,selection_digest:"changed"},2);
  run([id],{...packet,skills:[]},2);
  assert.ok(!existsSync(join(repo,dir,"delivery.json")));
  assert.equal(run([id],packet),0);
  const delivery=artifact(dir+"delivery.json");
  assert.equal(delivery.dry_run,true);
  assert.equal(delivery.requested_harness,"omp");
  assert.equal(delivery.selected_harness,"omp");
  assert.deepEqual(delivery.installed_harnesses,["omp"]);
  assert.equal(delivery.max_attempts,1);
  assert.deepEqual(delivery.effective_extra_args,["--no-skills","--skill="+join(repo,dir,"skills/edit"),
    "--config="+join(repo,dir,"runtime.yml"),"--max-time=5s","--max-cost=0.25"]);
  assert.equal(delivery.force_gates,true);
  assert.equal(delivery.model,model);
  artifact(dir+"runtime.yml");
  const outcome=artifact(dir+"outcome.json");
  assert.equal(outcome.output,hash(readFileSync(join(repo,dir,"delivery.json"))));
  assert.equal(outcome.selection,selection_digest);
  delete outcome.output;
  run([id],packet,2);
});
