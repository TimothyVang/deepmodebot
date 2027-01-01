// node native/blood/replay.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/replay.test.mjs --reference-only path/to/reference/dmb.exe
import {assertSpawned} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {existsSync,mkdirSync,readFileSync,readdirSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,referenceOnly,rust,workspace,moveFolder} from "./live.test.mjs";

const hash=data=>createHash("sha256").update(data).digest("hex");
const image="sha256:"+"abcdef01".repeat(8);
const stdout="TAP version 13\nok 1 - text\nok 2 - title\n1..2\n# duration_ms 13.5\n";
const candidate=".scratch/tmp/replay-project/candidate";
const oracleDir=".scratch/tmp/replay-oracle/candidate";
const oracle={baseline_required:["baseline"],checks:{"check.mjs":"// expected\n"},fixes:["title"],
  maintenance:["text"],required:["text","title"],specs:{"test.mjs":"// baseline\n"}};
// Frozen oracles use spaces after separators, unlike compact inventory hashes.
function frozenJson(value) {
  if (Array.isArray(value)) return "["+value.map(frozenJson).join(", ")+"]";
  if (typeof value==="object") return "{"+Object.keys(value).sort()
    .map(k=>JSON.stringify(k)+": "+frozenJson(value[k])).join(", ")+"}";
  return JSON.stringify(value);
}
oracle.digest=hash(frozenJson(oracle));

function compare(label,exercise) {
  test("verify-control outcome-replay-"+label,()=>{
    function scenario(binary) {
      const {repo,env}=workspace("replay-"+label);
      // All valid container requests use --describe. Other requests stop at input validation.
      env.PATH=join(repo,"empty-bin");
      mkdirSync(env.PATH);
      assert.ok(!existsSync(join(dirname(binary),process.platform==="win32"?"docker.exe":"docker")));
      const records=[];
      function write(file,value) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof value==="string"||Buffer.isBuffer(value)?value:JSON.stringify(value));
      }
      function run(args=[],packet=null,status=0,action=label,executable=binary) {
        const argv=["verify-control","outcome-replay"+(action?"-"+action:""),"--root",".",...args];
        const proc=spawnSync(executable,argv,{cwd:repo,env,input:JSON.stringify(packet),encoding:"utf8",
          timeout:30000,windowsHide:true});
        assertSpawned(proc);
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[executable,...argv,stdout,stderr].join(" "));
        const output=status||action==="output-digest"?stdout:JSON.parse(stdout);
        if (!status&&action==="container") {
          assert.equal(output.binary_sha256,hash(readFileSync(executable)));
          delete output.binary_sha256;
        }
        records.push({action,args,status,output,stderr});
        return output;
      }
      exercise({run,write,repo,records});
      return {home:env.HOME,records};
    }
    const expected=scenario(rust);
    if (!referenceOnly) {
      moveFolder(expected.home,expected.home+"-reference");
      assert.deepEqual(scenario(blood),expected);
    }
  });
}

compare("output-digest",({run})=>{
  const digest=run([],stdout);
  assert.match(digest,/^[a-f0-9]{64}\n$/);
  assert.equal(run([],stdout.replace("13.5","100")),digest);
  assert.notEqual(run([],stdout.replace("text","other")),digest);
  assert.equal(run([],"  duration_ms: 0.35\nnext"),run([],"  duration_ms: 92\nnext"));
  run([],"résumé 🚀\r\n");
  run(["extra"],stdout,2);
});

compare("receipt",({run,write,repo,records})=>{
  const file="receipt.json";
  const record={schema:1,stdout,attempt:"demo",verdict:{approved:true},binding:{image,timeout:20},note:"café"};
  run(["write",file],{...record,schema:2},2);
  run(["write",file],{...record,seal:"duplicate"},2);
  run(["write",file],{schema:1},2);
  assert.equal(run(["write",file],record),null);
  const saved=JSON.parse(readFileSync(join(repo,file),"utf8"));
  assert.match(saved.seal,/^[a-f0-9]{64}$/);
  records.push(saved);
  const expected={...record,output:run([],stdout,0,"output-digest").trim()};
  assert.deepEqual(run(["read",file]),expected);
  assert.deepEqual(run(["read",file],null,0,"receipt",rust),expected);
  run([file],null,2,"");
  write(file,{...saved,attempt:"modified"});
  run(["read",file],null,2);
  run([file],null,2,"");
  run(["other",file],null,2);
});

compare("inventory",({run,write,repo})=>{
  const data=Buffer.from([0,255,1,13,10]);
  write("project/data/raw.bin",data);
  write("project/title.txt","Notes\r\n");
  for (const folder of [".git",".omp",".scratch","data/.worktrees","node_modules"]) {
    write("project/"+folder+"/extra","local");
  }
  const [filtered,full]=run(["project","candidate","project","oracle"]);
  const expected={"data/raw.bin":hash(data),"title.txt":hash("Notes\r\n")};
  assert.deepEqual(filtered,expected);
  assert.equal(Object.keys(full).length,7);
  run(["project"],null,2);
  run(["project","invalid"],null,2);
  const stage=(args,status=0)=>run(args,null,status,"stage");
  for (const dir of [candidate,oracleDir]) mkdirSync(dirname(join(repo,dir)),{recursive:true});
  stage(["project","bad","candidate"],2);
  stage(["project",candidate,"candidate","mismatch"],2);
  assert.ok(!existsSync(join(repo,candidate)));
  assert.deepEqual(stage(["project",candidate,"candidate",hash(JSON.stringify(expected))]),filtered);
  assert.deepEqual(stage(["project",oracleDir,"oracle"]),full);
  assert.deepEqual(run([candidate,"oracle",oracleDir,"oracle"]),[filtered,full]);
  assert.deepEqual(readFileSync(join(repo,candidate,"data/raw.bin")),data);
  stage([candidate,candidate,"candidate"],2);
});

compare("grade",({run})=>{
  const result={stdout,code:0};
  const original={stdout:stdout.replace("ok 2","not ok 2"),code:1};
  const base={stdout:"ok 1 - baseline\n1..1\n",code:0};
  assert.deepEqual(run([],{result}).passing,["text","title"]);
  assert.deepEqual(run([],{result:original}).failed,["title"]);
  run([],{result:{stdout:"ok 1 - skipped # SKIP later\n1..1\n",code:0}});
  assert.equal(run([],{result,baseline:[base,oracle]}).approved,true);
  assert.equal(run([],{result:original,baseline:[base,oracle]}).approved,false);
  assert.equal(run([],{result,baseline:[result,oracle]}).baseline_preserved,false);
  run([],{result,baseline:[base,{...oracle,digest:"changed"}]},2);
  run(["unexpected"],{},2);
});

compare("binding",({run,write})=>{
  // A successful binding would inspect a Docker image. Keep every case before that boundary.
  const args=["task","project","results/measurements.json","one",image,"60"];
  write("results/measurements.json",{one:{hidden:{approved:true}},two:{hidden:{}}});
  write("task/hidden/notes.txt","notes\n");
  write("project/index.mjs","// project\n");
  run([],null,2);
  for (const [i,v] of [[3,"unknown"],[4,"latest"],[5,"invalid"],[5,"601"],[5,"0"]]) {
    run(args.with(i,v),null,2);
  }
  run(args,null,2);
  run(args.with(3,"two"),null,2);
  write("results/key.json",{oracle:{...oracle,digest:"changed"}});
  run(args,null,2);
  write("results/key.json",{oracle});
  run(args,null,2);
  write("task/hidden/check.mjs","// changed\n");
  run(args,null,2);
  // No project subdirectory, so even a matching frozen oracle cannot reach image lookup.
  write("results/key.json",{});
  run(args.with(3,"two"),null,2);
});

compare("container",({run,write})=>{
  const request={project:candidate,oracle:oracleDir,image,timeout:20,tests:[".acceptance/check.mjs","spec.mjs"]};
  const description=run(["--describe"],request);
  assert.deepEqual(description.start,["start","--attach","<id>"]);
  assert.deepEqual(description.create.slice(-2),request.tests);
  assert.ok(description.create.includes("--network=none")&&description.create.includes("--pull=never"));
  for (const invalid of [{image:"latest"},{timeout:601},{tests:[]}]) {
    run(["--describe"],{...request,...invalid},2);
  }
  run(["unknown"],request,2);
  write(candidate+"/title.txt","Title");
  write(oracleDir+"/notes.txt","Notes");
  // The requested test files do not exist. These calls only validate staged inputs.
  run([],request,2);
  run([],{...request,project:"not-staged"},2);
  run([],{...request,specs:{".git/spec.mjs":"unused"}},2);
  write(candidate+"/node_modules/demo.txt","local");
  run([],request,2);
});

compare("attempt",({run,write,repo})=>{
  const request={candidate:"project",oracle:"hidden",image,timeout:10};
  write("project/title.txt","Title");
  write("hidden/notes.txt","No executable checks");
  run([],{...request,timeout:0},2);
  run([],{...request,candidate_digest:"changed"},2);
  run([],{...request,oracle_digest:"changed"},2);
  run([],request,2);
  run(["project","hidden",image,"20"],null,2,"isolated");
  run(["project","hidden",image,"invalid"],null,2,"isolated");
  run([],null,2,"seal");
  assert.deepEqual(readdirSync(join(repo,".scratch/tmp")),[]);
});
