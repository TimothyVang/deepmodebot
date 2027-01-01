// node native/blood/review.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/review.test.mjs --reference-only path/to/reference/dmb.exe
import assert from "node:assert/strict";
import {assertSpawned} from "./fixture.mjs";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,referenceOnly,rust,workspace,moveFolder} from "./live.test.mjs";

const hash=data=>createHash("sha256").update(data).digest("hex");
const digest=value=>hash(JSON.stringify(value,(_,v)=>v&&typeof v==="object"&&!Array.isArray(v)
  ?Object.fromEntries(Object.keys(v).sort().map(key=>[key,v[key]])):v));
const stdin=["--stdin"];
const corpusPath="evals/review/cases-v2.json";
const worksheet=".scratch/review-runs/worksheet.json";
const finding={id:"sum",file:"sum.js",line:1,severity:"P1",claim:"Subtracts the second term",evidence:"sum(2,1) returns 1"};

function compare(label,exercise) {
  test("verify-control review "+label,()=>{
    function scenario(exe) {
      const {repo,git,env}=workspace("review-"+label);
      const records=[];
      const read=name=>JSON.parse(readFileSync(join(repo,name)));
      function write(name,data) {
        const path=join(repo,name);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof data==="string"?data:JSON.stringify(data));
      }
      function cli(command,args=[],status=0,packet=null) {
        const argv=["verify-control","review-"+command,"--root",".",...args];
        const result=spawnSync(exe,argv,{cwd:repo,env,encoding:"utf8",windowsHide:true,timeout:30000,
          input:packet===null?"":JSON.stringify(packet)});
        assertSpawned(result);
        const {stdout,stderr}=result;
        assert.equal(result.status,status,[...argv,stdout,stderr].join(" "));
        const output=stdout.trim().startsWith("{")?JSON.parse(stdout):stdout;
        records.push({command,status,output,stderr});
        if (status!==2&&args.includes("--out")) {
          const saved=read(args[args.indexOf("--out")+1]);
          if (command==="adjudicate") records.push(structuredClone(saved));
          else assert.deepEqual(saved,output);
        }
        return output;
      }
      env.GIT_AUTHOR_DATE=env.GIT_COMMITTER_DATE="2024-05-01T10:00:00Z";
      exercise({write,read,cli,git});
      return {home:env.HOME,records};
    }
    const expected=scenario(rust);
    if (!referenceOnly) {
      moveFolder(expected.home,expected.home+"-reference");
      assert.deepEqual(scenario(blood),expected);
    }
  });
}

function corpusFixture() {
  const cases=[];
  for (let i=1;i<=4;i++) {
    const project=i<=2?"notes":"totals";
    const split=i<=2?"calibration":"holdout";
    const commit=String(i).repeat(40);
    const parent=String(i+4).repeat(40);
    for (const bug of [true,false]) {
      const kind=bug?"bug":"clean";
      const context={repository:project,base:bug?commit:parent,head:bug?parent:commit};
      const diff="@@ -1 +1 @@\n-return a "+(bug?"+":"-")+" b\n+return a "+(bug?"-":"+")+" b\n";
      cases.push({id:kind+i,project,split,kind,pair:"sum-"+i,context,commit,diff,
        source_url:"https://example.invalid/"+project+"/"+commit,expected_bugs:bug?["sum-"+i]:[],
        input_direction:bug?"reverse-repair":"forward-repair"});
    }
  }
  return {schema:1,cases};
}

compare("prepare",({write,cli})=>{
  const corpus=corpusFixture();
  write(corpusPath,corpus);
  const report=cli("prepare");
  assert.ok(report.includes(digest(corpus)));
  const args=["--corpus","-"];
  assert.equal(cli("prepare",args,0,corpus),report);
  cli("prepare",args,2,{schema:2,cases:[]});
  for (const change of [{id:"CON"},{id:"CLEAN1"},{expected_bugs:["sum-2"]},
    {split:"holdout"},{commit:"short"},{pair:"unmatched"},{context:null}]) {
    const invalid=structuredClone(corpus);
    Object.assign(invalid.cases[0],change);
    cli("prepare",args,2,invalid);
  }
  cli("prepare",["--bad"],2);
});

// Synthetic consumer records only. The review commands read the receipts as data.
function receipt(case_id,item,base,head,status,run_sha256) {
  const test_id="integer addition";
  const finding_sha256=digest(item);
  const plan={schema:1,case_id,base,head,finding_sha256,commands:[{type:"consumer_verifier",test_id}]};
  const verifier={schema:1,script:"sum.test.js",script_sha256:hash("sum(2,1) === 3"),test_id,base,head,finding_sha256};
  const actionable=status==="reproduced";
  const record={...plan,plan_sha256:digest(plan),verifier,verifier_approval_sha256:digest(verifier),
    status,actionable,run_sha256,base_outcomes:[[actionable],[actionable]],head_outcomes:[[!actionable],[!actionable]]};
  return {...record,receipt_sha256:digest(record)};
}

compare("scoring",({write,read,cli})=>{
  const corpus=corpusFixture();
  write(corpusPath,corpus);
  const run={corpus_path:corpusPath,corpus_sha256:digest(corpus),model_requested:"local",model_observed:["fixture"],
    cli:"synthetic",mode:"diff",settings:{language:"français",temperature:0.25},
    context_bindings:Object.fromEntries(corpus.cases.map(c=>[c.id,c.context])),
    results:corpus.cases.map(({id},i)=>({case_id:id,model_observed:"fixture",
      status:i>=6?"failed":"valid",error:i>=6?"fixture timeout":null,
      findings:i===0?[finding,{...finding,id:"duplicate"}]:[1,2].includes(i)?[finding]:[]}))};
  const raw=JSON.stringify(run,null,2)+"\n";
  write("run.json",raw);
  const args=["run.json","--out",worksheet];
  cli("adjudicate",["run.json","--out","outside.json"],2);
  cli("adjudicate",args);
  cli("adjudicate",args,2);
  const files=["run.json",worksheet];
  cli("score",files,2);
  const adjudication=read(worksheet);
  assert.equal(adjudication.run_sha256,hash(raw));
  for (const row of adjudication.cases) for (const decision of row.findings) {
    assert.equal(decision.finding_sha256,digest(decision.finding));
    const label=row.expected_bugs[0];
    Object.assign(decision,{adjudication:label?"true_positive":"false_positive",maps_to:label??null,
      rationale:label?"Subtraction changes the sum.":"Addition already produces the expected sum."});
  }
  write(worksheet,adjudication);
  const packet={run,adjudication,corpus,run_digest:hash(raw)};
  const metrics=cli("score",files);
  assert.deepEqual(cli("score",stdin,0,packet),metrics);
  assert.equal(metrics.true_positives,2);
  assert.equal(metrics.false_positives,2);
  assert.equal(metrics.bug_recall,0.5);
  assert.equal(metrics.failed_clean_cases,1);
  for (const change of [{run_digest:hash("other")},{corpus:{...corpus,schema:2}},
    {adjudication:{...adjudication,cases:adjudication.cases.slice(1)}}]) {
    cli("score",stdin,2,{...packet,...change});
  }
  const tampered=structuredClone(packet);
  tampered.adjudication.cases[0].findings[0].finding.line=4;
  cli("score",stdin,2,tampered);
  const {base,head}=run.context_bindings.bug1;
  const reproduction=receipt("bug1",finding,base,head,"reproduced",hash(raw));
  write("receipt.json",reproduction);
  const reliability=cli("reliability",[...files,"--reproduction","receipt.json","--out",".scratch/metrics.json"]);
  assert.equal(reliability.reproduction_coverage,0.5);
  assert.deepEqual(cli("reliability",stdin,0,{...packet,reproductions:[reproduction]}),reliability);
  assert.equal(cli("reliability",files).reproduction_coverage,0);
  for (const reproductions of [[reproduction,reproduction],[{...reproduction,status:"fixed"}],
    [receipt("bug1",finding,head,base,"reproduced",hash(raw))]]) {
    cli("reliability",stdin,2,{...packet,reproductions});
  }
  write("run.json",raw+"\n");
  cli("score",files,2);
});

compare("binding",({git,write,cli})=>{
  function commit(message,amend=false) {
    git("add","sum.js","README.md","label.txt");
    git("commit",...(amend?["--amend","--reset-author"]:[]),"-qm",message);
    return git("rev-parse","HEAD");
  }
  write("sum.js","export const sum = (a,b) => a + b;\n");
  write("label.txt","Sum\n");
  const base=commit("Add numbers",true);
  write("sum.js","export const sum = (a,b) => a - b;\n");
  const head=commit("Adjust sum");
  write("label.txt","Total\n");
  const next=commit("Rename label");
  write("dependencies.json",{formatter:"1.0"});
  write("files.json",{"sum.js":["README.md"],"label.txt":[]});
  const args=(a,b)=>["--repo",".","--base",a,"--head",b,"--context","README.md",
    "--dependencies","dependencies.json","--file-dependencies","files.json"];
  const first=".scratch/first.json", second=".scratch/second.json";
  const previous=cli("bind-change",[...args(base,head),"--out",first]);
  const binding=cli("bind-change",[...args(head,next),"--out",second]);
  write("sum.js","export const sum = (a,b) => a + b;\n");
  const repair=commit("Restore addition");
  const repaired=cli("bind-change",[...args(head,repair),"--out",".scratch/repaired.json"]);
  assert.deepEqual(previous.changed_paths,["sum.js"]);
  assert.deepEqual(binding.changed_paths,["label.txt"]);
  cli("bind-change",args(base,"HEAD"),2);
  cli("bind-change",[...args(base,head),"--context","README.md"],2);
  cli("bind-change",[...args(base,head),"--context","absent.md"],2);
  write("files.json",{"sum.js":["missing.txt"]});
  cli("bind-change",args(base,head),2);
  const findings=[{...finding,approval:true,votes:5},{file:"label.txt",severity:"P2"}];
  write("findings.json",findings);
  const delta=cli("incremental",["--previous",first,"--binding",second,"--findings","findings.json",
    "--out",".scratch/delta.json"]);
  assert.deepEqual(delta,cli("incremental",stdin,0,{previous,binding,findings}));
  assert.equal(delta.mode,"delta");
  assert.deepEqual(delta.carry_forward,[{finding,source_head:head,target_head:next,approval:false}]);
  assert.equal(cli("incremental",stdin,0,{previous,binding:previous}).mode,"reuse");
  assert.equal(cli("incremental",stdin,0,{previous,binding:{...binding,dependencies:{formatter:"2.0"}}}).mode,"full");
  cli("incremental",stdin,2,{previous,binding,findings:[{file:2}]});
  cli("incremental",["--binding",second],2);

  const start={previous:{binding:previous},binding:previous,findings:[],scope:["sum.js"],resolutions:[]};
  assert.equal(cli("rereview",stdin,0,start).status,"converged");
  assert.equal(cli("rereview",stdin,1,{...start,scope:["label.txt"]}).status,"scope_creep");
  const pending=cli("rereview",stdin,1,{...start,findings:[finding,finding]});
  assert.equal(pending.status,"continue");
  assert.deepEqual(pending.open_blockers,[finding]);
  const packet={...start,previous:pending,binding,scope:["label.txt"],max_rounds:1};
  assert.equal(cli("rereview",stdin,1,packet).status,"exhausted");
  cli("rereview",stdin,2,{...packet,max_rounds:0});
  const fixed=receipt("bug1",finding,head,repair,"fixed",hash("synthetic"));
  write("fixed.json",fixed);
  write("prior.json",pending);
  write("empty.json",[]);
  const round=cli("rereview",["--previous","prior.json","--binding",".scratch/repaired.json","--findings","empty.json",
    "--scope","label.txt","--scope","sum.js","--resolution","fixed.json","--max-rounds","3","--out",".scratch/round.json"],1);
  assert.deepEqual(round.open_blockers,[]);
  assert.equal(cli("rereview",stdin,0,{...start,previous:round,binding:repaired,scope:["sum.js","label.txt"]}).status,"converged");
  cli("rereview",stdin,2,{...packet,resolutions:[{...fixed,status:"blocked"}]});
});
