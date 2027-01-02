// node native/blood/replay_fixture.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/replay_fixture.test.mjs --reference-only path/to/reference/dmb.exe
import {assertSpawned,installFixture} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawn,spawnSync} from "node:child_process";
import {setTimeout as delay} from "node:timers/promises";
import {createHash} from "node:crypto";
import {copyFileSync,existsSync,mkdirSync,readFileSync,readdirSync,writeFileSync} from "node:fs";
import {dirname,join,resolve} from "node:path";
import test from "node:test";
import {bin,blood,referenceOnly,rust,workspace,moveFolder} from "./live.test.mjs";

const windows=process.platform==="win32";
const suffix=windows?".exe":"";
const tools=join(bin,"offline-replay");
mkdirSync(tools);
const docker=join(tools,"docker"+suffix);
installFixture(docker);
const hash=data=>createHash("sha256").update(data).digest("hex");
const fixtureHash=hash(readFileSync(docker));
const canonical=value=>JSON.stringify(value,(_,v)=>v&&typeof v==="object"&&!Array.isArray(v)
  ?Object.fromEntries(Object.keys(v).sort().map(key=>[key,v[key]])):v);
// Windows also searches the application's directory. Put each CLI beside the fixture.
const programs=[rust,...(referenceOnly?[]:[blood])].map((program,index)=>{
  const exe=join(tools,"dmb-"+index+suffix);
  copyFileSync(program,exe);
  return {exe,binaryHash:hash(readFileSync(exe))};
});
const image="sha256:"+"abcdef01".repeat(8);
const stdout="TAP version 13\nok 1 - text\nok 2 - title\n1..2\n";
const verdict={passed:2,total:2,passing:["text","title"],failed:[],exit:0};
const tests=[".acceptance/check.mjs"];
const request={candidate:"project",oracle:"task/hidden",image,timeout:20};
const inputs=["task","project","runs/measurements.json","one",image,"20"];
const inspect=["image","inspect","--format","{{json .}}","--",image];
const oracle={baseline_required:["baseline"],checks:{"check.mjs":"// expected\n"},fixes:["title"],
  maintenance:["text"],required:["text","title"],specs:{"test.mjs":"// baseline\n"}};
oracle.digest=hash(JSON.stringify(oracle).replaceAll(":",": ").replaceAll(",",", "));

function checkCalls(calls,mode,expected,repo) {
  assert.deepEqual(calls.map(args=>args[0]),expected.split(" ").filter(Boolean));
  let id,name;
  for (const args of calls) {
    switch (args[0]) {
      case "image":
        assert.deepEqual(args,inspect);
        break;
      case "create": {
        assert.equal(args[1],"--name");
        name=args[2];
        assert.match(name,/^dmb-replay-[a-z0-9-]+$/);
        for (const flag of ["--network=none","--pull=never","--read-only","--cap-drop=ALL",
          "--security-opt=no-new-privileges","--user=65534:65534","--memory=512m","--cpus=1"]) {
          assert.ok(args.includes(flag),flag);
        }
        const mounts=args.filter((_,i)=>args[i-1]==="--mount");
        assert.equal(mounts.length,2);
        for (const [i,mount] of mounts.entries()) {
          const [,path,target]=mount.match(/^type=bind,source=(.+),target=(.+),readonly$/);
          assert.equal(target,i?"/work/.acceptance":"/base");
          assert.equal(resolve(path,"../.."),join(repo,".scratch","tmp"));
          if (!i) assert.equal(args[args.indexOf("--label")+1],"dmb.replay.project="+hash(JSON.stringify(path)));
        }
        const baseline=args.at(-1)==="test.mjs";
        assert.deepEqual(args.slice(-5),[image,"-c",'cp -R /base/. /work/ || exit 125; exec node --test --test-reporter=tap -- "$@"',
          "replay",baseline?"test.mjs":tests[0]]);
        id=(baseline?"b":"a").repeat(64);
        break;
      }
      case "start": assert.deepEqual(args,["start","--attach",id]); break;
      case "container": assert.deepEqual(args,["container","inspect","--format","{{json .State}}",id]); break;
      case "rm": assert.deepEqual(args,["rm","--force",mode==="bad-id"?name:id]); break;
      default: assert.fail("Unexpected Docker arguments: "+args.join(" "));
    }
  }
}

const cycle="create start container rm";
if (!referenceOnly) test("scheduler pins a control family and rejects over-budget or mutable plans",()=>{
  const {env,repo}=workspace("offline-schedule");
  env.PATH=tools;
  env.DMB_REPLAY_FIXTURE="normal";
  const file=join(repo,"request.json");
  const planFile=join(repo,".scratch/impact/schedules/batch/plan.json");
  function prepare(id,data,status) {
    writeFileSync(file,JSON.stringify(data));
    const result=spawnSync(programs[1].exe,["verify-control","run","--root",".","--id",id,
      "impact","--","scheduler","prepare","--id=batch","--count","2","--interval=3",
      "--request","request.json","--budget=0","--wall-seconds=60","--max-attempts","4"],
      {cwd:repo,env,encoding:"utf8",timeout:15000,windowsHide:true});
    const dir=join(repo,".scratch/evidence",id);
    assert.equal(result.status,status,result.stderr+readFileSync(join(dir,"stderr.txt"),"utf8"));
    return readFileSync(join(dir,status?"stderr.txt":"stdout.txt"),"utf8");
  }
  const config={mode:"controls",seed:-1};
  assert.match(prepare("over",{...config,limit:3},2),/authorized limits/);
  assert.match(prepare("mixed",{...config,model:["a/b"]},2),/unsupported/);
  assert.match(prepare("badseed",{...config,seed:true},2),/seed/);
  assert.match(prepare("cost",{model:["a/b"],max_cost:0.01},2),/authorized limits/);
  assert.ok(!existsSync(planFile)&&!existsSync(join(repo,"docker.log")));
  const receipt=JSON.parse(prepare("valid",config,0));
  const raw=readFileSync(planFile,"utf8");
  const plan=JSON.parse(raw);
  assert.deepEqual(plan.request,{...config,limit:2,image,family_size:2});
  assert.deepEqual(plan.jobs.map(j=>[j.id,j.seed,j.due-plan.deadline]),[["batch-job-1",-1,-60],["batch-job-2",0,-57]]);
  assert.deepEqual(receipt,{id:"batch",reserved_attempts:4,reserved_cost:"0",deadline:plan.deadline,
    approve:hash(canonical(plan).replace('"budget":0,','"budget":0.0,'))});
  assert.match(raw,/"budget":\s*0\.0\b/);
  prepare("duplicate",{...config,limit:1},2);
  assert.equal(readFileSync(planFile,"utf8"),raw);
  const folder=dirname(planFile);
  mkdirSync(join(repo,"evals/impact"),{recursive:true});
  copyFileSync(new URL("../../evals/impact/corpus.json",import.meta.url),join(repo,"evals/impact/corpus.json"));
  function launch(id,approval,status) {
    const result=spawnSync(programs[1].exe,["verify-control","run","--root",".","--id",id,
      "impact","--","scheduler","run","--id=batch","--approve",approval],
      {cwd:repo,env,encoding:"utf8",timeout:20000,windowsHide:true});
    const dir=join(repo,".scratch/evidence",id);
    assert.equal(result.status,status,String(result.error??result.stderr)+readFileSync(join(dir,"stderr.txt"),"utf8"));
    return readFileSync(join(dir,status?"stderr.txt":"stdout.txt"),"utf8");
  }
  assert.match(launch("wrong","a".repeat(64),2),/approval/);
  assert.ok(!existsSync(join(folder,"claimed.json")));
  const {completed}=JSON.parse(launch("execute",receipt.approve,0));
  assert.deepEqual(completed.map(j=>j.id),plan.jobs.map(j=>j.id));
  for (const row of completed) {
    const result=JSON.parse(readFileSync(join(folder,row.id+".result.json"),"utf8"));
    assert.equal(result.attempted.length,2);
    assert.equal(row.result_sha256,hash(canonical(result)));
  }
  assert.deepEqual(JSON.parse(readFileSync(join(folder,"completed.json"),"utf8")),completed);
  launch("repeat",receipt.approve,2);
});

if (!referenceOnly) test("scheduler stops on cancellation, insufficient storage, expiry and worker failure",async()=>{
  const {env,repo}=workspace("schedule-stop");
  env.PATH=tools;
  env.DMB_REPLAY_FIXTURE="normal";
  const now=Math.floor(Date.now()/1000);
  async function run(id,overrides,expected) {
    const folder=join(repo,".scratch/impact/schedules",id);
    mkdirSync(folder,{recursive:true});
    const jobs=[1,2].map(seed=>({id:id+"-job-"+seed,seed,due:now+(id==="cancelled"?45:0)}));
    const plan={id,jobs,deadline:now+90,min_free_mib:1,request:{mode:"controls",image,limit:1,family_size:2},...overrides};
    writeFileSync(join(folder,"plan.json"),canonical(plan));
    const child=spawn(programs[1].exe,["verify-control","run","--root",".","--id",id,"impact","--",
      "scheduler","run","--id",id,"--approve",hash(canonical(plan))],
      {cwd:repo,env,windowsHide:true,timeout:15000,stdio:"ignore"});
    const status=new Promise((resolve,reject)=>{child.once("exit",resolve);child.once("error",reject)});
    const claimed=join(folder,"claimed.json");
    if(id==="cancelled") {
      for(let i=0;i<100&&!existsSync(claimed);i++) await delay(50);
      assert.ok(existsSync(claimed));
      writeFileSync(join(folder,"cancel"),"{}");
    }
    assert.equal(await status,2);
    assert.match(readFileSync(join(repo,".scratch/evidence",id,"stderr.txt"),"utf8"),expected);
    assert.ok(!existsSync(join(folder,id+"-job-2.started.json")));
    if(id==="cancelled"||id==="failed") {
      assert.deepEqual(JSON.parse(readFileSync(join(folder,"stopped.json"),"utf8")).completed,[]);
    } else assert.ok(!existsSync(claimed));
  }
  await run("expired",{deadline:now-1},/deadline/);
  await run("full",{min_free_mib:1000000000000},/storage/);
  await run("model",{request:{mode:"campaign"}},/allow-model-runs/);
  await run("cancelled",{},/cancelled/);
  mkdirSync(join(repo,".scratch/impact/failed-job-1"),{recursive:true});
  await run("failed",{},/experiment failed/);
});

function compare(label,exercise) {
  test("replay fixture "+label,()=>{
    function scenario({exe,binaryHash}) {
      const {env,repo}=workspace("offline-replay-"+label);
      env.PATH=tools;
      env.DMB_REPLAY_FIXTURE="normal";
      const records=[];
      function write(file,data) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof data==="string"?data:JSON.stringify(data));
      }
      write("task/project/title.txt","Note\n");
      write("task/hidden/check.mjs",oracle.checks["check.mjs"]);
      write("project/title.txt","New note\n");
      write("project/.omp/ignored","local metadata");
      write("runs/measurements.json",{one:{hidden:verdict}});
      const probe=spawnSync(docker,["--fixture-probe"],{cwd:repo,env,encoding:"utf8",windowsHide:true});
      assert.equal(probe.stdout.trim(),"offline-replay-v1");
      let commandHash;
      function run(action,args,packet,expected,status=0,mode="normal") {
        const command="outcome-replay"+(action?"-"+action:"");
        env.DMB_REPLAY_FIXTURE=mode;
        assert.equal(hash(readFileSync(docker)),fixtureHash);
        write("docker.log","");
        const proc=spawnSync(exe,["verify-control",command,"--root",".",...args],
          {cwd:repo,env,input:JSON.stringify(packet),encoding:"utf8",timeout:30000,windowsHide:true});
        assertSpawned(proc);
        assert.equal(proc.status,status,[command,proc.stdout,proc.stderr].join(" "));
        const calls=readFileSync(join(repo,"docker.log"),"utf8").split("\n").filter(Boolean).map(line=>line.split("\t"));
        checkCalls(calls,mode,expected,repo);
        const stage=join(repo,".scratch/tmp");
        if (existsSync(stage)) assert.deepEqual(readdirSync(stage),[]);
        const output=status?proc.stdout:JSON.parse(proc.stdout);
        if (action==="container") {
          assert.equal(output.binary_sha256,binaryHash);
          commandHash=hash(canonical(output));
          delete output.binary_sha256;
        }
        records.push({command,output,stderr:proc.stderr});
        return output;
      }
      function checkBinding(binding) {
        assert.equal(binding.verifier,binaryHash);
        assert.equal(binding.command,commandHash);
        assert.equal(binding.measurement,hash(readFileSync(join(repo,"runs/measurements.json"))));
        assert.equal(binding.candidate,hash(canonical({"title.txt":hash("New note\n")})));
        delete binding.verifier;
        delete binding.command;
      }
      exercise({repo,run,write,records,checkBinding});
      return {home:env.HOME,records};
    }
    const expected=scenario(programs[0]);
    if (referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(programs[1]),expected);
  });
}

compare("binding",({run,write,checkBinding})=>{
  run("container",["--describe"],{project:"project",oracle:"task/hidden",image,timeout:20,tests},"");
  const first=run("binding",inputs,null,"image");
  checkBinding(first[0]);
  assert.equal(first[1],null);
  write("runs/key.json",{oracle});
  const frozen=run("binding",inputs,null,"image");
  checkBinding(frozen[0]);
  assert.deepEqual(frozen[1],oracle);
  assert.equal(frozen[0].baseline_command,hash('["test.mjs"]'));
});

compare("attempt",({run})=>{
  const isolated=run("isolated",["project","task/hidden",image,"20"],null,"image "+cycle);
  assert.deepEqual(isolated,{exit:0,stdout});
  assert.deepEqual(run("attempt",[],request,"image "+cycle),[verdict,stdout]);
  const [result,combined]=run("attempt",[],{...request,frozen:oracle},"image "+cycle+" "+cycle);
  assert.equal(result.approved,true);
  assert.match(combined,/# replay baseline output/);
  const failed=run("attempt",[],request,"image "+cycle,0,"failed");
  assert.deepEqual(failed[0].failed,["title"]);
});

compare("cleanup",({run})=>{
  run("attempt",[],request,"image create rm",2,"bad-id");
  run("attempt",[],request,"image create start rm",2,"runtime-error");
  run("attempt",[],request,"image "+cycle,2,"oom");
  run("attempt",[],request,"image "+cycle,2,"cleanup-error");
});

compare("seal",({run,repo,records,checkBinding,write})=>{
  run("container",["--describe"],{project:"project",oracle:"task/hidden",image,timeout:20,tests},"");
  const file="receipt.json";
  assert.deepEqual(run("seal",[...inputs,file],null,"image image image "+cycle+" image"),verdict);
  const saved=JSON.parse(readFileSync(join(repo,file),"utf8"));
  const {seal,...record}=saved;
  assert.equal(seal,hash(canonical(record)));
  checkBinding(record.binding);
  records.push(record);
  assert.deepEqual(run("",[file],null,"image image "+cycle+" image"),verdict);
  write("project/title.txt","Changed\n");
  run("",[file],null,"image",2);
});
