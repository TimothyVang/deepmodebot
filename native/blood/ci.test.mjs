// node native/blood/ci.test.mjs .scratch/dmb-blood.exe [dmb]
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {copyFileSync,existsSync,mkdirSync,readFileSync,symlinkSync,unlinkSync,writeFileSync} from "node:fs";
import {delimiter,dirname,join} from "node:path";
import test from "node:test";
import {rust,blood,referenceOnly,workspace,moveFolder} from "./live.test.mjs";

const workflow = ".deepmodebot/ci.yml";
const receipt = ".scratch/dmb-ci-full.json";
const cache = ".scratch/dmb-ci-cache.kv";
const windows = process.platform==="win32";
const serial = ["--parallelism","1"];
function opaqueFailure(command, ordinal=0) {
  return {check:createHash("sha256").update(JSON.stringify([String(ordinal),"",command])).digest("hex"),cases:[]};
}
const dag = [
  "name: local",
  "jobs:",
  "  prep:",
  "    inputs:","      - a.txt",
  "    steps:","      - run: echo prep",
  "  unit:",
  "    needs: [prep] # local dependency",
  "    inputs:","      - b.txt",
  "    steps:","      - run: echo unit",
  "  docs:",
  "    inputs:","      - c.txt",
  "    steps:","      - run: echo docs",
  "  finish:",
  "    needs: unit",
  "    inputs:","      - d.txt",
  "    steps:","      - run: echo finish",
].join("\n")+"\n";

function compare(label,exercise) {
  test("CI "+label,()=>{
    const name = "ci-"+label.split(" ")[0];
    function scenario(exe) {
      const {repo,env,git} = workspace(name);
      const records = [];
      const tools = join(env.HOME,"tools");
      mkdirSync(tools);
      // Only the local shell, Git and explicitly provisioned test runner are needed.
      if(!windows) symlinkSync("/bin/sh",join(tools,"sh"));
      const shellDir = windows ? join(env.SystemRoot,"System32") : tools;
      env.PATH = [tools,env.PATH,shellDir].join(delimiter);
      git("config","core.autocrlf","false");
      function write(file,body) {
        const path = join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,body);
      }
      const exists = file=>existsSync(join(repo,file));
      const read = file=>readFileSync(join(repo,file),"utf8");
      write(".gitignore","/.scratch/\n");
      mkdirSync(join(repo,".scratch"));
      for(const file of ["a.txt","b.txt","c.txt","d.txt"]) write(file,file+"\n");
      function ci(args,status=0,json=true,checkout=repo,failures={}) {
        const argv = ["gate","ci",...args,"--root",checkout,...(json?["--json"]:[])];
        const proc = spawnSync(exe,argv,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if(proc.error) throw proc.error;
        const {stdout,stderr} = proc;
        assert.equal(proc.status,status,[exe,...argv,stdout,stderr].join(" "));
        const output = json && stdout ? JSON.parse(stdout) : stdout;
        if(status===0) assert.equal(stderr,"");
        let legacy = output;
        if(output.jobs) {
          assert.equal(output.ok,status===0);
          const evidence = {};
          const jobs = output.jobs.map(job=>{
            if(!Object.hasOwn(job,"failure")) return job;
            const {failure,...rest} = job;
            assert.equal(job.status,"failed");
            evidence[job.id] = failure;
            return rest;
          });
          assert.deepEqual(evidence,exe===blood ? failures : {},argv.join(" "));
          legacy = {...output,jobs};
        }
        records.push({status,output:legacy,stderr});
        return output || stderr;
      }
      const failingCi = (args,failures)=>ci(args,1,true,repo,failures);
      function jobs(flags=[]) {
        const data = ci(["run",...serial,...flags]);
        return Object.fromEntries(data.jobs.map(j=>[j.id,j.status]));
      }
      exercise({repo,env,git,tools,write,exists,read,ci,failingCi,jobs,records});
      const normalized = JSON.parse(JSON.stringify(records,(key,value)=>{
        if(key==="seconds") {
          assert.ok(Number.isFinite(value) && value>=0);
          return "<time>";
        }
        if(typeof value==="string") return value.replace(/\(\d+\.\d{2}s\)/g,"(<time>s)")
          .replace(/(duration_ms[: ]+)\d+(?:\.\d+)?/g,"$1<time>");
        return value;
      }));
      return {home:env.HOME,records:normalized};
    }
    const expected = scenario(rust);
    if(referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    // The pinned reference predates this option.
    const added = "  --allow-workflow-change  Approve .deepmodebot/ci.yml for direct local dmb gate slop\n                          steps in this run only; not for --full or --build-worktree\n";
    for(const record of expected.records) for(const key of ["output","stderr"]) {
      if(typeof record[key]==="string") record[key] = record[key].replace("  --parallelism N ",added+"  --parallelism N ");
    }
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("planning, filters and actual prerequisite execution",({ci,jobs,write,read,exists})=>{
  const yaml = dag.replace("echo prep","echo prep>> .scratch/order.txt")
    .replace("echo unit","echo unit>> .scratch/order.txt")
    .replace("echo finish","echo finish>> .scratch/order.txt")
    .replace("echo docs","echo docs> .scratch/docs.txt");
  write(workflow,yaml);
  assert.deepEqual(ci(["validate"]),{ok:true});
  assert.equal(ci(["validate"],0,false).trim(),"ok");
  assert.deepEqual(ci(["plan"]).waves,[["docs","prep"],["unit"],["finish"]]);
  assert.deepEqual(ci(["plan","--jobs","unit,docs"]).waves,[["docs","prep"],["unit"]]);
  assert.match(ci(["plan","--jobs","finish"],0,false),/wave 3: finish/);
  assert.equal(exists(".scratch/order.txt"),false);
  assert.deepEqual(jobs(["--jobs","finish"]),{prep:"passed",unit:"passed",finish:"passed"});
  assert.deepEqual(read(".scratch/order.txt").trim().split(/\r?\n/),["prep","unit","finish"]);
  assert.equal(exists(".scratch/docs.txt"),false);
  assert.match(ci(["--jobs","docs"],0,false),/docs: passed/);
  assert.equal(read(".scratch/docs.txt").trim(),"docs");
});

compare("failure propagation, soft failure and memory limits",({write,failingCi,exists,read,jobs})=>{
  const bad = "echo error: fixture failure && exit 9";
  write(workflow,[
    "jobs:",
    "  bad:","    steps:",`      - run: ${bad}`,
    "  blocked:","    needs: bad","    steps:","      - run: echo blocked> .scratch/blocked",
    "  independent:","    steps:","      - run: echo independent> .scratch/independent",
  ].join("\n")+"\n");
  const reserved = failingCi(["run",...serial,"--memory-mb","1","--job-memory-mb","2"],{bad:null,blocked:null,independent:null});
  assert.deepEqual(Object.fromEntries(reserved.jobs.map(j=>[j.id,j.status])),{bad:"failed",blocked:"failed",independent:"failed"});
  assert.equal(exists(".scratch/independent"),false);
  const report = failingCi(["run",...serial],{bad:opaqueFailure(bad)});
  assert.deepEqual(Object.fromEntries(report.jobs.map(j=>[j.id,j.status])),{bad:"failed",blocked:"skipped",independent:"passed"});
  assert.match(report.jobs.find(j=>j.id==="bad").tail,/fixture failure/);
  assert.match(read(".scratch/logs/ci-bad.log"),/fixture failure/);
  assert.equal(exists(".scratch/blocked"),false);
  assert.equal(exists(".scratch/independent"),true);
  write(workflow,"jobs:\n  soft:\n    allow-soft-fail: true\n    steps:\n      - run: exit 7\n        continue-on-error: true\n      - run: echo after> .scratch/after\n");
  assert.deepEqual(jobs(),{soft:"passed"});
  assert.equal(read(".scratch/after").trim(),"after");
});

compare("test count with local Node test runner",({tools,write,failingCi,jobs})=>{
  if(windows) copyFileSync(process.execPath,join(tools,"node.exe"));
  else symlinkSync(process.execPath,join(tools,"node"));
  const command = "node --test --test-reporter=tap suite.test.mjs";
  const step = `      - run: ${command}\n`;
  const job = "jobs:\n  unit:\n    steps:\n"+step;
  write("suite.test.mjs",'import test from "node:test";\ntest.skip("empty",()=>{});\n');
  write(workflow,job);
  assert.match(failingCi(["run"],{unit:opaqueFailure(command)}).jobs[0].tail,/did not report any executed tests: node/);
  write(workflow,job+"        allow_zero_tests: true\n");
  assert.deepEqual(jobs(),{unit:"passed"});
  write(workflow,job+"        allow-zero-tests: true\n"+step);
  const repeated = failingCi(["run",...serial],{unit:opaqueFailure(command,1)});
  assert.deepEqual(Object.fromEntries(repeated.jobs.map(j=>[j.id,j.status])),{unit:"failed"});
  write(workflow,job);
  write("suite.test.mjs",'import test from "node:test";\nimport assert from "node:assert/strict";\ntest("sum",()=>assert.equal(1+1,2));\n');
  assert.deepEqual(jobs(),{unit:"passed"});
});

compare("cache reuse and selective invalidation",({repo,write,jobs,read,env})=>{
  write(workflow,dag);
  const passed = {prep:"passed",docs:"passed",unit:"passed",finish:"passed"};
  const cached = {prep:"cached",docs:"cached",unit:"cached",finish:"cached"};
  const run = (...args)=>jobs(["--cached",...args]);
  assert.deepEqual(run(),passed);
  const initial = read(cache);
  assert.equal(initial.trim().split("\n").length,4);
  assert.deepEqual(run(),cached);
  assert.deepEqual(run("--jobs","finish"),{prep:"cached",unit:"cached",finish:"cached"});
  write("a.txt","updated prerequisite\n");
  assert.deepEqual(run(),{...passed,docs:"cached"});
  assert.notEqual(read(cache),initial);
  write("config.txt","undeclared\n");
  assert.deepEqual(run(),passed);
  assert.deepEqual(run(),cached);
  env.FIXTURE_CONFIG = "different";
  assert.deepEqual(run(),passed);
  unlinkSync(join(repo,"b.txt"));
  assert.deepEqual(run(),{...cached,unit:"passed",finish:"passed"});
  assert.deepEqual(run(),{...cached,unit:"passed",finish:"passed"});
});

compare("shared cache between registered worktrees",({tools,repo,write,git,ci,exists})=>{
  if(windows) copyFileSync(process.execPath,join(tools,"node.exe"));
  else symlinkSync(process.execPath,join(tools,"node"));
  write(workflow,"jobs:\n  suite:\n    inputs:\n      - a.txt\n    steps:\n      - run: node --test suite.test.mjs\n");
  write("suite.test.mjs",[
    'import {writeFileSync,readFileSync} from "node:fs";',
    'import assert from "node:assert/strict";',
    'import test from "node:test";',
    'test("read input",()=>{writeFileSync(".scratch/ran","yes");assert.ok(readFileSync("a.txt").length>0);});',
  ].join("\n"));
  git("add","-A");
  git("commit","-qm","Shared test inputs");
  const peer = join(repo,".scratch","peer");
  git("worktree","add","-q","--detach",peer,"HEAD");
  mkdirSync(join(peer,".scratch"));
  const cached = ["run","--cached"];
  assert.equal(ci(cached).jobs[0].status,"passed");
  assert.equal(exists(".scratch/ran"),true);
  assert.equal(ci(cached,0,true,peer).jobs[0].status,"cached");
  assert.equal(existsSync(join(peer,".scratch","ran")),false);
  assert.equal(exists(receipt),false);
  writeFileSync(join(peer,"a.txt"),"new contents\n");
  assert.equal(ci(cached,0,true,peer).jobs[0].status,"passed");
  assert.equal(existsSync(join(peer,".scratch","ran")),true);
});

compare("full receipt, rerun, commit and input changes",({repo,git,ci,failingCi,write,read,exists,records})=>{
  const yaml = "name: full-check\njobs:\n  verify:\n    steps:\n      - run: echo ran>> .scratch/runs.txt\n";
  write(workflow,yaml);
  write(cache,"sentinel=unchanged\n");
  const full = (...args)=>ci(["run","--full",...args]);
  const count = ()=>read(".scratch/runs.txt").trim().split(/\r?\n/).length;
  function snapshot() {
    const data = JSON.parse(read(receipt));
    // The CLI executable is itself an input, so each binary has a distinct fingerprint.
    assert.match(data.fingerprint,/^[a-f0-9]{64}$/);
    records.push({...data,fingerprint:"<binary-specific>"});
    assert.equal(data.root,repo);
    assert.equal(data.success,true);
    return data.fingerprint;
  }
  assert.equal(full().ok,true);
  const initial = snapshot();
  git("add","-A");
  git("commit","-qm","Commit checked inputs");
  assert.deepEqual(full(),{ok:true,reused:true});
  assert.match(ci(["run","--full"],0,false),/reusing its receipt/);
  assert.equal(count(),1);
  assert.equal(full("--rerun").jobs[0].status,"passed");
  assert.equal(snapshot(),initial);
  write("a.txt","updated input\n");
  assert.equal(full().jobs[0].status,"passed");
  assert.notEqual(snapshot(),initial);
  assert.equal(count(),3);
  write(receipt,"{");
  assert.equal(full().jobs[0].status,"passed");
  assert.equal(count(),4);
  assert.equal(read(cache),"sentinel=unchanged\n");
  write(workflow,yaml.replace("echo ran>> .scratch/runs.txt","exit 8"));
  assert.equal(failingCi(["run","--full","--rerun"],{verify:opaqueFailure("exit 8")}).ok,false);
  assert.equal(exists(receipt),false);
  write(workflow,yaml.replace("echo ran>> .scratch/runs.txt","echo changed> a.txt"));
  assert.equal(ci(["run","--full"],1).ok,false);
  assert.equal(exists(receipt),false);
});

compare("errors, invalid options and malformed workflows",({ci,write})=>{
  assert.match(ci(["--help"],0,false),/Usage:/);
  assert.match(ci(["validate"],1),/missing/);
  for(const args of [["--unknown"],["run","plan"],["--jobs","a,,b"],["--cached","--cached"],
    ["--full","--cached"],["--full","--jobs","a"],["plan","--full"],["--rerun"],
    ["--parallelism","0"],["--memory-mb","-1"],["--job-memory-mb","bad"],["--jobs"]]) {
    assert.match(ci(args,2,false),/dmb-gate ci:/);
  }
  for(const yaml of [
    "name: empty\n",
    "jobs:\n  missing:\n    steps:\n      - name: no command\n",
    "jobs:\n  orphan:\n    needs: unknown\n    steps:\n      - run: echo orphan\n",
    "jobs:\n  cycle:\n    needs: cycle\n    steps:\n      - run: echo cycle\n",
    "jobs:\n  soft:\n    steps:\n      - run: exit 4\n        continue-on-error: true\n",
  ]) {
    write(workflow,yaml);
    assert.match(ci(["validate"],1),/dmb-gate ci:/);
  }
  write(workflow,dag);
  assert.match(ci(["plan","--jobs","missing"],2),/unknown --jobs entry/);
});
