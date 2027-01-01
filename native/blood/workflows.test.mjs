// node native/blood/workflows.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/workflows.test.mjs --reference-only path/to/reference/dmb.exe
import {installFixture} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {copyFileSync,mkdirSync,readFileSync,readdirSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {bin,blood,referenceOnly,rust,workspace,moveFolder} from "./live.test.mjs";

const suffix=process.platform==="win32"?".exe":"";
const tools=join(bin,"workflows");
mkdirSync(tools);
const gh=join(tools,"gh"+suffix);
installFixture(gh);
const programs=[rust,...(referenceOnly?[]:[blood])].map((program,index)=>{
  const exe=join(tools,"dmb-workflow-"+index+suffix);
  copyFileSync(program,exe);
  return exe;
});
const base="evals/workflows/";
// Use the checked-in upstream identities while keeping commits and trees synthetic.
const sources=new URL("../../evals/workflows/sources/",import.meta.url);
const pinned=readdirSync(sources).filter(file=>file.endsWith(".json")).map(file=>{
  const {repository,prefix}=JSON.parse(readFileSync(new URL(file,sources),"utf8"));
  return {name:file.slice(0,-5),repository,prefix};
});
const plugin=pinned.find(source=>source.prefix);
const skills=pinned.find(source=>!source.prefix);
assert.equal(plugin.prefix,plugin.name+"/");
const addedId=plugin.name+":agents/new.md";
const runDir=".scratch/workflows/demo/";
const hash=bytes=>createHash("sha256").update(bytes).digest("hex");
const oid=c=>c.repeat(40);
const file=(path,c)=>({path,sha:oid(c),size:20});
const mapping={disposition:"mapped",state:"mapped",routes:["README.md"],scenarios:["notes"]};

function seed(write) {
  write("brand/brand.json",{slug:"notes",mainSkillName:"write"});
  write("plugins/notes/skills/write/SKILL.md","Write notes\n");
  write(base+"scenarios.json",{scenarios:[
    {id:"notes",runner:"local",seed:"notes",prompts:["Draft notes.","Finish notes."],
      immutable:["keep.txt"],checks:[{id:"content"}],artifacts:["docs/**/*.md"]},
    {id:"linked",runner:"outcome",manifest:"README.md",instructions:"Use linked task"}]});
  write(base+"seeds/notes.json",{"keep.txt":"untouched\n","draft.txt":"initial\n"});
  const entries=[];
  for (const [upstream,repository,prefix,files] of [
    [plugin.name,plugin.repository,plugin.prefix,[file("agents/test.md","c"),file("agents/old.md","d")]],
    [skills.name,skills.repository,skills.prefix,[file("skills/read/SKILL.md","e")]]]) {
    const commit=oid("a");
    write(base+"sources/"+upstream+".json",{repository,commit,prefix,files,observed_date:"2026-01-01",
      tree_sha:oid("b"),source_url:"https://example.invalid/snapshot",truncated:false});
    for (const {path} of files) entries.push({id:upstream+":"+path,upstream,path,commit,
      source_url:"https://github.com/"+repository+"/blob/"+commit+"/"+prefix+path,
      ...mapping,distribution:"shipped",limits:"Fixture",evidence:[]});
  }
  write(base+"matrix.json",{entries});
  write(base+"refresh-mappings.json",{[addedId]:mapping});
  return entries;
}

function compare(label,exercise) {
  test("verify-control workflows "+label,()=>{
    function scenario(exe) {
      const {repo,git,env}=workspace("workflows-"+label);
      const records=[];
      const bytes=name=>readFileSync(join(repo,name));
      const json=name=>JSON.parse(bytes(name));
      function write(name,data) {
        const path=join(repo,name);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof data==="string"?data:JSON.stringify(data));
      }
      const entries=seed(write);
      env.GIT_AUTHOR_DATE=env.GIT_COMMITTER_DATE="2024-05-01T10:00:00Z";
      git("add","-A");
      git("commit","--amend","--reset-author","-qm","Fixture");
      if (label==="refresh") {
        Object.assign(env,{PATH:tools,DMB_WORKFLOWS_FIXTURE:"1"});
        const probe=spawnSync(gh,["--fixture-probe"],{cwd:repo,env,encoding:"utf8",windowsHide:true});
        assert.equal(probe.stdout.trim(),"offline-workflows-v1");
      }
      // Verify evidence against actual file bytes before normalizing captures' clocks
      // and the UUID used for the collector's private probe directory.
      function evidence(item) {
        assert.equal(item.sha256,hash(bytes(item.path)),item.path);
        if (item.path.endsWith("/capture.json")) delete item.sha256;
        if (/\/collected-checks-[0-9a-f]{32}\/checks.json$/.test(item.path)) {
          const checks=json(item.path);
          evidence(checks.capture);
          records.push(checks);
          item.path=runDir+"collected-checks-<uuid>/checks.json";
          delete item.sha256;
        }
      }
      function run(command,args=[],expected=0) {
        const argv=["verify-control","workflows-"+command,"--root",".",...args];
        const {status,stdout,stderr,error}=spawnSync(exe,argv,{cwd:repo,env,encoding:"utf8",
          windowsHide:true,timeout:30000,input:""});
        if (error) throw error;
        assert.equal(status,expected,[...argv,stdout,stderr].join(" "));
        const result=stdout.trim().startsWith("{")?JSON.parse(stdout):stdout;
        records.push({command,result,stderr,status});
        if (status===2) return result;
        if (command==="capture") {
          assert.deepEqual(result,json(runDir+"phase-"+result.phase+"/capture.json"));
          assert.ok(Number.isFinite(Date.parse(result.started_at)));
          assert.ok(Number.isFinite(result.wall_seconds)&&result.wall_seconds>=0);
          delete result.started_at;
          delete result.wall_seconds;
          for (const item of [result.prompt,result.stdout,result.stderr]) evidence(item);
        }
        if (command==="probe") {
          assert.deepEqual(result,json(runDir+"manual/checks.json"));
          evidence(result.capture);
        }
        if (command==="collect") {
          assert.deepEqual(result,json(runDir+"result.json"));
          evidence(result.run_metadata);
          result.evidence.forEach(evidence);
        }
        return result;
      }
      exercise({run,entries,write,bytes,json,records});
      return {home:env.HOME,records};
    }
    const expected=scenario(programs[0]);
    if (!referenceOnly) {
      moveFolder(expected.home,expected.home+"-reference");
      assert.deepEqual(scenario(programs[1]),expected);
    }
  });
}

const id=["--id","demo"];
const prepare=["notes",...id,"--ref","HEAD"];
const probe=[...id,"--output-name","manual"];
const capture=(phase,script,model="mock")=>[...id,"--model","mock","--phase",String(phase),
  "--timeout","15","--",process.execPath,"-e",script,model];
const script="const fs=require('node:fs');const input=fs.readFileSync(0,'utf8').trim();"+
  "fs.mkdirSync('docs',{recursive:true});fs.appendFileSync('docs/note.md',input.split('\\n').pop()+'\\n');"+
  "console.log('Notes updated');console.error('local fixture');";

compare("inventory",({run,entries,write})=>{
  run("validate");
  assert.equal(run("report").inventory.total,3);
  run("prepare",["unknown",...id],2);
  run("prepare",["linked",...id],2);
  run("prepare",["notes","--id","BAD"],2);
  for (const changes of [{commit:oid("f")},{source_url:"wrong"},{routes:["absent.md"]},
    {disposition:"missing"},{scenarios:["unknown"]},{state:"executed"}]) {
    write(base+"matrix.json",{entries:[{...entries[0],...changes},...entries.slice(1)]});
    run("validate",[],2);
  }
  write(base+"matrix.json",{entries:[...entries,entries[0]]});
  run("validate",[],2);
});

compare("journey",({run,entries,write,bytes,json,records})=>{
  run("prepare",prepare);
  for (const name of ["run.json","assessment-template.json","request-1.txt","request-2.txt",
    "project/.omp/skills/write/SKILL.md","project/keep.txt","project/draft.txt"]) {
    records.push(name.endsWith(".json")?json(runDir+name):bytes(runDir+name).toString());
  }
  run("prepare",prepare,2);
  assert.equal(run("report").local_journeys.outcomes.pending,1);
  run("capture",capture(3,script),2);
  run("capture",capture(1,script,"other"),2);
  const first=run("capture",capture(1,script));
  assert.equal(first.status,"completed");
  run("capture",capture(1,script),2);
  const second=run("capture",capture(2,script));
  assert.deepEqual(second.input_snapshot,first.snapshot);
  const note=runDir+"phase-2/artifacts/docs/note.md";
  assert.equal(bytes(note).toString(),"Draft notes.\nFinish notes.\n");
  assert.equal(run("probe",probe).all_artifact_checks_pass,true);
  write("assessment.json",{reviewer:"fixture",checks:[{id:"content",passed:true,
    rationale:"Both notes appear in order.",evidence:[note]}]});
  assert.equal(run("collect",[...id,"--assessment","assessment.json"]).status,"passed");
  run("collect",id,2);
  assert.equal(run("report").local_journeys.outcomes.passed,1);
  const path=runDir+"result.json";
  Object.assign(entries[0],{state:"executed",evidence:[{path,sha256:hash(bytes(path))}]});
  write(base+"matrix.json",{entries});
  run("validate");
  write(note,"changed after collection\n");
  run("validate",[],2);
  Object.assign(entries[0],{state:"mapped",evidence:[]});
  write(base+"matrix.json",{entries});
  assert.equal(run("report").local_journeys.outcomes.invalid,1);
});

compare("failed",({run,write})=>{
  run("prepare",prepare);
  const failed=run("capture",capture(1,"console.error('incomplete');process.exit(4)"),1);
  assert.equal(failed.exit_code,4);
  run("capture",capture(2,script),2);
  run("collect",id,1);
  run("report");
  write(runDir+"project/.omp/skills/write/SKILL.md","Changed\n");
  run("capture",capture(1,script),2);
});

compare("protected",({run})=>{
  run("prepare",prepare);
  run("capture",capture(1,script));
  run("capture",capture(2,script+"fs.writeFileSync('keep.txt','changed');"));
  assert.equal(run("probe",probe,1).checks["protected:keep.txt"],false);
  assert.ok(run("collect",id,1).errors.includes("independent assessment not supplied"));
});

compare("refresh",({run,write,json,records,entries})=>{
  const tree=files=>({truncated:false,tree:files.map(f=>({type:"blob",...f}))});
  const cursor="repos/"+plugin.repository+"/";
  const matt="repos/"+skills.repository+"/";
  const pages=[
    [cursor+"commits/main",{sha:oid("1"),commit:{tree:{sha:oid("2")}}}],
    [cursor+"git/trees/"+oid("2"),{truncated:false,tree:[{path:plugin.name,type:"tree",sha:oid("3")}]}],
    [cursor+"git/trees/"+oid("3")+"?recursive=1",tree([file("agents/test.md","4"),
      file("agents/new.md","5"),file("README.md","6")])],
    [matt+"commits/main",{sha:oid("a")}],
    [matt+"git/trees/"+oid("a")+"?recursive=1",tree([file("skills/read/SKILL.md","e")])],
  ];
  const responses=()=>write("responses.tsv",pages.map(([url,page])=>url+"\t"+JSON.stringify(page)+"\n").join(""));
  responses();
  run("check-live",["--unknown"],2);
  run("check-live");
  const localDate=()=>{
    const now=new Date();
    const pad=n=>String(n).padStart(2,"0");
    return [now.getFullYear(),pad(now.getMonth()+1),pad(now.getDate())].join("-");
  };
  const beforeCheck=localDate();
  const drift=run("check-live",["--strict","--json","--out","report/drift.json"],1);
  assert.ok([beforeCheck,localDate()].includes(drift.checked_date),drift.checked_date);
  assert.deepEqual(json("report/drift.json"),drift);
  assert.equal(drift.sources[skills.name].inventory_drift,false);
  assert.deepEqual(drift.sources[plugin.name].added_workflows,["agents/new.md"]);
  assert.deepEqual(drift.sources[plugin.name].removed_workflows,["agents/old.md"]);
  assert.deepEqual(drift.sources[plugin.name].modified_workflows,["agents/test.md"]);
  const preview=["--out","preview"];
  const beforeRefresh=localDate();
  run("refresh",preview);
  assert.deepEqual(json(base+"matrix.json"),{entries});
  run("refresh",preview,2);
  run("refresh");
  for (const path of ["matrix.json","sources/"+skills.name+".json","sources/"+plugin.name+".json"]) {
    const snapshot=json("preview/"+path);
    if (path.startsWith("sources/")) assert.ok([beforeRefresh,localDate()].includes(snapshot.observed_date),snapshot.observed_date);
    records.push(snapshot);
    assert.deepEqual(json(base+path),snapshot);
  }
  run("validate");
  assert.equal(run("check-live",["--strict","--json"]).has_drift,false);
  write(base+"refresh-mappings.json",{[addedId]:{id:"wrong"}});
  run("refresh",["--out","bad"],2);
  pages[2][1].truncated=true;
  responses();
  run("check-live",["--json"],2);
});
