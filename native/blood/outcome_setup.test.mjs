// node native/blood/outcome_setup.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/outcome_setup.test.mjs --reference-only path/to/reference/dmb.exe
import {assertSpawned} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {existsSync,mkdirSync,readFileSync,readdirSync,writeFileSync} from "node:fs";
import {delimiter,dirname,join} from "node:path";
import test from "node:test";
import {blood,referenceOnly,rust,workspace,moveFolder} from "./live.test.mjs";

const task="evals/outcome/tasks/notes/";
const plugin="plugins/notes/";
const solved="export const title = 'New note';\n";
const imports="import test from 'node:test';\nimport assert from 'node:assert/strict';\n";
const repair=imports+"import {title} from '../title.mjs';\ntest('new title',()=>assert.equal(title,'New note'));\n";
const options=["--task","notes","--run-id","demo"];
const runs=".scratch/notes-demo-runs/";
const review=".scratch/notes-demo-review/";

function seed({git,write}) {
  write("brand/brand.json",{slug:"notes",commandName:"write"});
  write(plugin+"skills/edit/SKILL.md","# Edit notes\n");
  write(plugin+"skills/edit/reference.txt","Original reference\n");
  write(plugin+"skills/read/SKILL.md","# Read notes\n");
  write(plugin+"commands/write.md","---\ndescription: Demo\n---\nFirst: $ARGUMENTS\n");
  write(task+"prompt.txt","  Update the note title.\r\n");
  write(task+"project/package.json",{name:"notes",version:"1.0.0"});
  write(task+"project/title.mjs","export const title = 'Note';\n");
  write(task+"project/test/base.mjs",imports+"import {title} from '../title.mjs';\ntest('text',()=>assert.equal(typeof title,'string'));\n");
  write(task+"reference/title.mjs",solved);
  write(task+"hidden/check.mjs",repair+"test('has title',()=>assert.ok(title.length));\n");
  git("add","-A");
  git("commit","--amend","--reset-author","-qm","Fixture");
  git("tag","previous");
  write(plugin+"commands/write.md","---\ndescription: Demo\n---\n  Now: $ARGUMENTS  \n");
  write(plugin+"skills/edit/reference.txt","Current reference\n");
  git("commit","-qam","Current snapshot");
  write(plugin+"skills/edit/reference.txt","Uncommitted text\n");
  mkdirSync(join(git("rev-parse","--show-toplevel"),".scratch"),{recursive:true});
}

function compare(label,exercise,{scoring=false}={}) {
  test("verify-control "+label,()=>{
    function scenario(binary) {
      const {repo,env,git}=workspace(label);
      // Keep the commits and paths in key.json identical across implementations.
      env.GIT_AUTHOR_DATE=env.GIT_COMMITTER_DATE="2024-05-01T10:00:00Z";
      env.PATH+=delimiter+dirname(process.execPath);
      const records=[];
      function write(file,value) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof value==="string"?value:JSON.stringify(value));
      }
      function artifact(file) {
        const raw=readFileSync(join(repo,file),"utf8");
        const data=file.endsWith(".json")?JSON.parse(raw):raw;
        records.push({file,data});
        return structuredClone(data);
      }
      function run(command,args=[],packet=null,status=0) {
        const argv=["verify-control",command,"--root",".",...args];
        const proc=spawnSync(binary,argv,{cwd:repo,env,input:JSON.stringify(packet),encoding:"utf8",
          timeout:90000,windowsHide:true,maxBuffer:8*1024*1024});
        assertSpawned(proc);
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[binary,...argv,stdout,stderr].join(" "));
        const output=stdout.trim().startsWith("{")?JSON.parse(stdout):stdout;
        records.push({command,args,status,output,stderr});
        return output;
      }
      seed({git,write});
      exercise({run,write,artifact,git,repo});
      return {home:env.HOME,records};
    }
    if (scoring && !referenceOnly) {
      scenario(blood);
      return;
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood),expected);
  });
}

compare("impact-skill-snapshot",({run,git,write})=>{
  for (const ref of ["HEAD","previous"]) {
    const result=run("impact-skill-snapshot",[ref]);
    assert.equal(result.ref,git("rev-parse",ref));
    assert.equal(result.body,(ref==="HEAD"?"Now":"First")+": $ARGUMENTS");
    assert.ok(Buffer.from(result.archive,"base64").includes(Buffer.from("edit/SKILL.md")));
  }
  run("impact-skill-snapshot",[],null,2);
  write("brand/brand.json",{slug:"INVALID",commandName:"write"});
  git("commit","-qm","Invalid slug","brand/brand.json");
  run("impact-skill-snapshot",["HEAD"],null,2);
});

compare("outcome-runtime-config",({run,artifact,write})=>{
  write(".scratch/runtime/prompt.txt","Demo\n");
  for (const model of ["local/demo",'local/é "notes" 🚀\nnext']) {
    run("outcome-runtime-config",[".scratch/runtime"],model);
    const config=artifact(".scratch/runtime/runtime.yml");
    assert.match(config,/modelFallback: false/);
    assert.match(config,/security-reviewer:/);
  }
  run("outcome-runtime-config",[],"model",2);
  run("outcome-runtime-config",[".scratch/missing"],"model",2);
});

compare("outcome-setup",({run,artifact,git,repo})=>{
  run("outcome-setup",["--help"]);
  for (const args of [["--task"],["--task","Bad"],["--task","absent"],["--per-variant","0"],
    ["--seed","x"],["--task","notes","--task","notes"]]) run("outcome-setup",args,null,2);
  const args=[...options,"--compare-ref","previous","--seed","-43","--per-variant","1"];
  run("outcome-setup",args);
  const key=artifact(runs+"key.json");
  assert.deepEqual(key.refs,{deepmodebot:git("rev-parse","HEAD"),previous:git("rev-parse","previous")});
  assert.deepEqual(key.oracle.fixes,["new title"]);
  assert.deepEqual(key.oracle.maintenance,["has title"]);
  assert.deepEqual(Object.values(key.candidates).map(row=>row.variant).sort(),["deepmodebot","plain","previous"]);
  for (const [num,row] of Object.entries(key.candidates)) {
    const dir=".scratch/notes-demo-"+num;
    assert.equal(row.base,git("-C",dir,"rev-parse","HEAD"));
    artifact(dir+"/.git/info/exclude");
    const prompt=artifact(runs+num+"/prompt.txt").trim();
    const prefix={plain:"",deepmodebot:"Now: ",previous:"First: "}[row.variant];
    assert.equal(prompt,prefix+"Update the note title.");
    if (row.variant==="plain") {
      assert.ok(!existsSync(join(repo,dir,".omp")));
    } else {
      assert.deepEqual(row.skills,["edit","read"]);
      artifact(dir+"/.omp/skills/edit/SKILL.md");
      const text=artifact(dir+"/.omp/skills/edit/reference.txt");
      assert.equal(text.trim(),row.variant==="previous"?"Original reference":"Current reference");
    }
  }
  run("outcome-setup",args,null,2);
  assert.deepEqual(artifact(runs+"key.json"),key);
});

compare("outcome-prepare-collection",({run,artifact,write,repo})=>{
  run("outcome-setup",[...options,"--per-variant","1"]);
  const stage="collect-local_1";
  const args=[stage,"notes","demo"];
  mkdirSync(join(repo,".scratch",stage));
  run("outcome-prepare-collection",["wrong","notes"],null,2);
  run("outcome-finalize-collection",args,[],2);
  const packet=run("outcome-prepare-collection",args);
  assert.deepEqual(packet.key,artifact(runs+"key.json"));
  artifact(".scratch/"+stage+"/pack/base/title.mjs");
  run("outcome-publish-collection",args,null,2);
  const rows=packet.assignments.map(([num,label],i)=>[num,{label,variant:packet.key.candidates[num].variant,
    cost:0.25,tool_calls:1,wall_seconds:10,process_finished:true,exit:0,diff_lines:2,
    hidden:{passed:2,total:2,approved:true},specs_after:{valid:true,fail:0,pass:1},
    specs_on_old_code:{valid:true,fail:1,pass:1},outside_paths:i?["main read: ../notes"]:[]}]);
  run("outcome-finalize-collection",args,[rows[0],rows[0]],2);
  run("outcome-finalize-collection",args,rows);
  const measurements=artifact(".scratch/"+stage+"/measurements.json");
  assert.equal(measurements[1].execution_approved,true);
  assert.equal(measurements[2].contaminated,true);
  write(review+"previous.txt","old pack\n");
  run("outcome-publish-collection",args);
  assert.deepEqual(artifact(runs+"measurements.json"),measurements);
  artifact(review+"base/title.mjs");
  assert.ok(!existsSync(join(repo,review,"previous.txt")));
  assert.ok(!existsSync(join(repo,".scratch",stage+".previous")));
  run("outcome-publish-collection",args,null,2);
});

compare("outcome-collect",({run,write,artifact,repo})=>{
  run("outcome-collect",["--help"]);
  run("outcome-collect",["--unknown","arg"],null,2);
  run("outcome-setup",[...options,"--per-variant","1"]);
  const key=artifact(runs+"key.json");
  for (const [n,info] of Object.entries(key.candidates)) {
    Object.assign(info,{exit:0,wall_seconds:8,model:"local/fixture"});
    write(runs+n+"/events.jsonl",JSON.stringify({type:"message_end",message:{role:"assistant",
      provider:"local",model:"fixture",usage:{cost:{total:0.125}},
      content:[{type:"toolCall",name:"read",arguments:{path:"title.mjs"}},
        {type:"text",text:"Reviewed "+info.folder+" with Deep Mode."}]}})+"\n");
  }
  write(runs+"key.json",key);
  write(".scratch/notes-demo-1/title.mjs",solved);
  write(".scratch/notes-demo-1/test/repair.mjs",repair);
  run("outcome-collect",options);
  const rows=artifact(runs+"measurements.json");
  assert.equal(rows[1].execution_approved,true);
  assert.equal(rows[1].specs_on_old_code.exit,1);
  assert.equal(rows[1].specs_on_old_code.pass,referenceOnly?0:1);
  assert.equal(rows[1].specs_on_old_code.fail,referenceOnly?2:1);
  assert.deepEqual(rows[1].specs_on_old_code.results.map(r=>[r.name,r.ok]),[["text",true],["new title",false]]);
  assert.equal(rows[1].specs_after.pass,2);
  assert.equal(rows[2].execution_approved,false);
  assert.equal(rows[2].hidden.passed,referenceOnly?0:1);
  for (const row of Object.values(rows)) {
    const dir=review+row.label+"/";
    assert.match(artifact(dir+"reply.md"),/<project> with the workflow/);
    artifact(dir+"actions.txt");
    artifact(dir+"diff.patch");
    artifact(dir+"repo/title.mjs");
    assert.ok(!existsSync(join(repo,dir,"repo/.omp/skills/edit")));
  }
  key.oracle.digest="changed";
  write(runs+"key.json",key);
  run("outcome-collect",options,null,2);
  assert.deepEqual(artifact(runs+"measurements.json"),rows);
  assert.ok(!readdirSync(join(repo,".scratch")).some(name=>name.startsWith("collect-")));
},{scoring:true});
