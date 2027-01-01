// node native/blood/review_live.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/review_live.test.mjs --reference-only path/to/reference/dmb.exe
import {installFixture} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {copyFileSync,mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {delimiter,dirname,join} from "node:path";
import {DatabaseSync} from "node:sqlite";
import test from "node:test";
import {bin,blood,referenceOnly,rust,workspace,moveFolder} from "./live.test.mjs";

const suffix=process.platform==="win32"?".exe":"";
const tools=join(bin,"offline-review");
mkdirSync(tools);
const fixture=join(tools,"omp"+suffix);
installFixture(fixture);
const hash=data=>createHash("sha256").update(data).digest("hex");
const fixtureHash=hash(readFileSync(fixture));
const programs=[rust,...(referenceOnly?[]:[blood])].map((program,index)=>{
  const exe=join(tools,"dmb-review-"+index+suffix);
  copyFileSync(program,exe);
  return exe;
});
const corpus="evals/review/cases-v2.json";
const contexts=".scratch/contexts";
const runs=".scratch/review-runs";
const model=["--model","mock/primary"];
const selection=["--only","bug1","--only","clean1"];
const enriched=["--mode","enriched","--context-repos-dir",contexts];

function prepare(repo,git,env) {
  const cases=[];
  const write=(file,text)=>writeFileSync(join(repo,file),text);
  env.GIT_AUTHOR_DATE=env.GIT_COMMITTER_DATE="2024-05-01T10:00:00Z";
  const project=contexts+"/calculator";
  mkdirSync(join(repo,project),{recursive:true});
  const pinned=(...args)=>git("-C",project,...args);
  pinned("init","-q");
  pinned("config","user.name","Review fixture");
  pinned("config","user.email","review@example.invalid");
  pinned("config","core.autocrlf","false");
  function commit(op) {
    write(project+"/sum.js","export const sum = (a,b) => a "+op+" b;\n// committed context only\n");
    pinned("add","sum.js");
    pinned("commit","-qm","Compute "+op);
    return pinned("rev-parse","HEAD");
  }
  const parent=commit("-");
  const commitId=commit("+");
  write(project+"/sum.js","// uncommitted change\n");
  for (let i=1;i<=4;i++) for (const bug of [true,false]) {
    const kind=bug?"bug":"clean";
    const context={repository:i<=2?"calculator":"totals",base:bug?commitId:parent,head:bug?parent:commitId};
    cases.push({id:kind+i,project:context.repository,split:i<=2?"calibration":"holdout",kind,
      pair:"pair-"+i,context,commit:commitId,source_url:"https://example.invalid/"+i,
      input_direction:bug?"reverse-repair":"forward-repair",expected_bugs:bug?["private-label-"+i]:[],
      diff:pinned("diff","--unified=0",context.base,context.head,"--","sum.js")+"\n"});
  }
  mkdirSync(dirname(join(repo,corpus)),{recursive:true});
  write(corpus,JSON.stringify({schema:1,cases}));
}

function compare(label,exercise) {
  test("verify-control review-run "+label,()=>{
    function scenario(exe) {
      const {repo,git,env}=workspace("review-run-"+label);
      const agent=join(env.HOME,"synthetic-review");
      mkdirSync(agent);
      // workspace supplies only fixtures and Git. The compiled OMP is also next to dmb.
      Object.assign(env,{PATH:tools+delimiter+env.PATH,OMP_AGENT_DIR:agent,PI_CODING_AGENT_DIR:agent});
      const probe=spawnSync(fixture,["--fixture-probe"],{cwd:repo,env,encoding:"utf8",windowsHide:true});
      assert.equal(probe.stdout.trim(),"offline-review-v1");
      prepare(repo,git,env);
      function metadata() {
        const db=new DatabaseSync(join(agent,"agent.db"));
        try {
          db.exec("CREATE TABLE auth_credentials(id,provider,credential_type,disabled_cause);"+
            "INSERT INTO auth_credentials VALUES ('fixture','mock','oauth',NULL)");
        } finally { db.close(); }
      }
      const records=[];
      const read=file=>readFileSync(file,"utf8").replaceAll("\r\n","\n");
      function run(args,status=0) {
        assert.equal(hash(readFileSync(fixture)),fixtureHash);
        const argv=["verify-control","review-run","--root",".",...args];
        const result=spawnSync(exe,argv,{cwd:repo,env,input:"",encoding:"utf8",timeout:30000,windowsHide:true});
        if (result.error) throw result.error;
        const {stdout,stderr}=result;
        assert.equal(result.status,status,[...argv,stdout,stderr].join(" "));
        if (status===2||args.includes("--help")) {
          records.push({status,stdout,stderr});
          return;
        }
        const report=JSON.parse(read(stdout.trim()));
        const dir=report.artifact_directory;
        assert.equal(dirname(dir),join(repo,runs));
        assert.equal(stdout.trim(),args.includes("--out")?join(repo,args[args.indexOf("--out")+1]):join(dir,"run.json"));
        assert.ok(Number.isFinite(Date.parse(report.created_at)));
        delete report.created_at;
        assert.equal(report.cli.sha256,fixtureHash);
        assert.equal(report.cli.executable,fixture);
        const overlay=readFileSync(join(dir,"no-discovery.yml"));
        assert.equal(report.cli.no_discovery_overlay_sha256,hash(overlay));
        records.push(overlay.toString());
        for (const row of report.results) {
          if (!row.command) {
            assert.equal(row.status,"failed");
            continue;
          }
          assert.ok(Number.isFinite(row.elapsed_seconds)&&row.elapsed_seconds>=0);
          delete row.elapsed_seconds;
          const folder=join(dir,row.case_id);
          const prompt=readFileSync(join(folder,"prompt.txt"));
          assert.equal(hash(prompt),row.prompt_sha256);
          assert.doesNotMatch(prompt.toString(),/private-label-|uncommitted change/);
          assert.equal(prompt.includes("committed context only"),report.mode==="enriched");
          assert.equal(read(join(folder,"stdout.txt")),row.raw_stdout);
          assert.equal(read(join(folder,"stderr.txt")),row.raw_stderr);
          assert.equal(row.command[row.command.indexOf("--config")+1],join(dir,"no-discovery.yml"));
          records.push(prompt.toString());
        }
        // Run directories contain fresh timestamps and UUIDs, including in --config.
        const normalized=JSON.stringify({status,stdout,stderr,report})
          .replaceAll(JSON.stringify(dir).slice(1,-1),"<run-directory>");
        records.push(JSON.parse(normalized));
        return report;
      }
      exercise({run,metadata});
      return {home:env.HOME,records};
    }
    const expected=scenario(programs[0]);
    if (!referenceOnly) {
      moveFolder(expected.home,expected.home+"-reference");
      assert.deepEqual(scenario(programs[1]),expected);
    }
  });
}

compare("preflight",({run})=>{
  run(["--help"]);
  run(["--model","mock"],2);
  for (const args of [["--mode","other"],["--split","other"],["--only","bug4"],["--max-cost","0"],
    ["--timeout","0"],["--mode","enriched"],["--out","report.json"],model,["--unknown","x"],[]]) {
    run([...model,...args],2);
  }
});

compare("success",({run,metadata})=>{
  metadata();
  const args=[...model,...selection,"--mode","diff-only","--max-cost","0.5","--timeout","10",
    "--out",runs+"/summary.json"];
  const diff=run(args);
  run(args,2);
  const full=run([...model,...selection,...enriched]);
  for (const report of [diff,full]) {
    assert.deepEqual(report.results.map(r=>r.case_id),["bug1","clean1"]);
    assert.deepEqual(report.results.map(r=>r.findings.length),[1,0]);
    assert.deepEqual(report.results[0].usage_tokens,{input:9,output:5});
    assert.deepEqual(report.model_observed,["mock/primary"]);
  }
  assert.equal(diff.context_sources.bug1,null);
  assert.deepEqual(full.context_coverage.bug1.files,["sum.js"]);
  assert.notEqual(diff.results[0].prompt_sha256,full.results[0].prompt_sha256);
  const holdout=["--split","holdout","--only","clean3"];
  run([...model,...holdout]);
  const missing=run([...model,...holdout,...enriched],1);
  assert.match(missing.results[0].error,/pinned context unavailable/);
});

compare("failed",({run,metadata})=>{
  metadata();
  for (const mode of ["invalid","tools","broken","partial","drift","failed"]) {
    const report=run(["--model","mock/"+mode,"--only","bug1"],1);
    const [row]=report.results;
    assert.equal(row.status,"failed");
    assert.ok(row.error);
    assert.deepEqual(row.findings,[]);
  }
});
