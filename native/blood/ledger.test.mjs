// node native/blood/ledger.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/ledger.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash,generateKeyPairSync,sign,verify} from "node:crypto";
import {mkdirSync,readFileSync,renameSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import {DatabaseSync} from "node:sqlite";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

// Ephemeral test-only identities shared by the two isolated scenarios.
function identity() {
  const {privateKey,publicKey}=generateKeyPairSync("ed25519");
  const {x,d}=privateKey.export({format:"jwk"});
  return {privateKey,publicKey,hex:Buffer.from(x,"base64url").toString("hex"),
    seed:Buffer.from(d,"base64url").toString("hex")};
}
const producer=identity();
const supervisor=identity();
const hash=data=>createHash("sha256").update(data).digest("hex");
function canonical(value) {
  return Buffer.from(JSON.stringify(value,(_,v)=>v && typeof v==="object" && !Array.isArray(v)
    ? Object.fromEntries(Object.keys(v).sort().map(k=>[k,v[k]])) : v));
}
const slug="sample-ledger";
const passed="REWARD_GUARD_PASSED";
const blocked="REWARD_GUARD_BLOCKED";
const gate="pub const MIN: f64 = 0.85;\n";
const reference="Reference image fixture\n";
const artifact="Candidate artifact fixture\n";
const render="Rendered image fixture\n";
const refs={"ref.png":hash(reference)};
const renders={"render.png":hash(render)};
const contract=["--goal","Compare the sample output","--gates","gate.rs","--references","ref.png",
  "--thresholds","min_iou=0.80","--required-producers","fixture-node","--trusted-pubkeys",
  "fixture-node="+producer.hex,"supervisor="+supervisor.hex,"--artifacts","out.png"];
const provenance=["--artifact","out.png","--receipt","receipt.json"];
const judge=["--artifact","out.png","--renders","render.png","--transcript","judge.ndjson","--model","fixture/reviewer"];
const job={host:"fixture-node",producer:"fixture-node",slug,input_refs_sha256:refs,job_id:"job-1001",
  endpoint:"/generate",comfy_prompt_ids:["p1"],studio_runner:"fixture-runner",
  model_checkpoints:["fixture.safetensors"],raw_spark_outputs:[{path:"out.png",sha256:hash(artifact)}]};
function receipt(data) {
  return JSON.stringify({...data,receipt_ed25519_sig:sign(null,canonical(data),producer.privateKey).toString("hex")});
}
function transcript(overrides={}) {
  const result={schema_version:1,artifact_sha256:hash(artifact),vision_available:true,verdict:"approve",
    open_p0_p1:0,is_primitive_or_shortcut:false,reference_observations:[{ref:"ref.png",obs:"Reference fixture"}],
    render_observations:[{render:"render.png",obs:"Candidate fixture"}],
    goal_match_notes:"Test fixture for a matching candidate artifact.",
    shortcut_audit:"Test fixture for a sealed independent review.",...overrides};
  return JSON.stringify({type:"message_end",message:{role:"assistant",provider:"fixture",model:"reviewer",
    stopReason:"stop",credentialId:"test-only",content:[{type:"text",text:JSON.stringify(result)}]}})+"\n";
}

function compare(label,exercise) {
  test("reward ledger "+label,()=>{
    function scenario(exe) {
      const {repo,env,git}=workspace("ledger-"+label);
      const records=[];
      function write(path,body) {
        const target=join(repo,path);
        mkdirSync(dirname(target),{recursive:true});
        writeFileSync(target,body);
      }
      function run(action,args=[],status=0,{plain=false,program=exe,signed=false,noSlug=false}={}) {
        const argv=["gate","reward",action,"--root",repo,...(noSlug?[]:["--slug",slug]),...args];
        if (!plain) argv.push("--json");
        const proc=spawnSync(program,argv,{cwd:repo,input:"",encoding:"utf8",windowsHide:true,timeout:90000,
          env:signed ? {...env,REWARD_GUARD_SIGNING_SEED:supervisor.seed} : env});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[program,...argv,stdout,stderr].join(" "));
        const output=plain || !stdout.trim() ? stdout : JSON.parse(stdout);
        records.push({status,output,stderr});
        return output;
      }
      function snapshot(lock) {
        const db=new DatabaseSync(lock.db,{readOnly:true});
        try {
          const rows={};
          for (const name of ["contracts","provenance_receipts","judge_verdicts"]) {
            rows[name]=db.prepare("SELECT * FROM "+name+" ORDER BY rowid").all().map(row=>
              Object.fromEntries(Object.entries(row).map(([key,value])=>[key,key.endsWith("_json")?JSON.parse(value):value])));
          }
          records.push(rows,JSON.parse(readFileSync(lock.lock_file,"utf8")),readFileSync(lock.report_md,"utf8"));
          return rows;
        } finally {
          db.close();
        }
      }
      write(".gitignore","/.scratch/\n");
      write("gate.rs",gate);
      write("ref.png",reference);
      write("render.png",render);
      write("out.png",artifact);
      exercise({run,repo,env,write,records,git,snapshot});
      return {home:env.HOME,records:JSON.parse(JSON.stringify(records,(key,value)=>{
        if (["locked_at","created_at"].includes(key)) {
          assert.ok(Number.isFinite(value) && value>0);
          return "<time>";
        }
        if (key==="transcript_path") {
          assert.match(value,/^state:judge-\d+\/events\.ndjson$/);
          return "state:judge-<time>/events.ndjson";
        }
        return value;
      }))};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    renameSync(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("artifacts",({run,write,snapshot,repo})=>{
  const lock=run("lock-contract",contract);
  assert.equal(lock.db,join(repo,".scratch","reward-guard",slug,"reward-guard.db"));
  assert.deepEqual(lock.gates,{"gate.rs":hash(gate)});
  assert.deepEqual(lock.references,refs);
  assert.deepEqual(lock.thresholds,{min_iou:0.8});
  assert.equal(snapshot(lock).contracts.length,1);
  run("lock-contract",contract,1);
  assert.equal(run("verdict").verdict,blocked);
  run("verdict",["--strict"],1,{plain:true});
  const record=[...provenance,"--inputs","ref.png","--notes","Fixture receipt"];
  write("receipt.json",receipt(job));
  run("record-provenance",provenance,1);
  const provenanceResult=run("record-provenance",record);
  assert.equal(provenanceResult.signature_scheme,"ed25519");
  assert.equal(provenanceResult.artifact_sha256,hash(artifact));
  run("record-provenance",record,0,{plain:true});
  const rows=snapshot(lock);
  assert.equal(rows.provenance_receipts.length,1);
  assert.equal(rows.provenance_receipts[0].receipt_sha256,hash(receipt(job)));
  assert.deepEqual(rows.provenance_receipts[0].inputs_json,refs);
  const pending=run("verdict",["--strict"],1,{program:rust});
  assert.deepEqual(pending.failed_gates,["independent-judge-approved"]);

  write("judge.ndjson",transcript({verdict:"reject"}));
  assert.equal(run("run-judge",judge,1,{signed:true}).verdict,blocked);
  write("judge.ndjson",transcript());
  assert.equal(run("run-judge",judge,1).verdict,blocked);
  const approval=run("run-judge",judge,0,{signed:true});
  assert.equal(approval.verdict,passed);
  assert.deepEqual(approval.failed_gates,[]);
  assert.deepEqual(run("verdict",["--strict"],0,{program:rust}),approval);
  assert.deepEqual(run("verdict",["--strict"]),approval);
  const saved=snapshot(lock);
  assert.equal(saved.judge_verdicts.length,1);
  const row=saved.judge_verdicts[0];
  assert.equal(row.verdict_signer,"supervisor");
  const payload={slug,artifact_sha256:hash(artifact),transcript_sha256:hash(transcript()),
    renders_sha256:renders,refs_sha256:refs,verdict:"approve"};
  assert.ok(verify(null,canonical(payload),supervisor.publicKey,Buffer.from(row.verdict_sig,"hex")));
  assert.match(row.transcript_path,/^state:judge-\d+\/events\.ndjson$/);
  const stored=join(dirname(lock.db),row.transcript_path.slice("state:".length));
  assert.equal(readFileSync(stored,"utf8"),transcript());
  for (const [file,body,failure] of [["gate.rs",gate,"contract-locked-and-intact"],
    ["ref.png",reference,"contract-locked-and-intact"],["receipt.json",receipt(job),"provenance-verified"],
    ["render.png",render,"independent-judge-approved"],["out.png",artifact,"provenance-verified"]]) {
    write(file,body+"\n");
    assert.ok(run("verdict",["--strict"],1).failed_gates.includes(failure),file);
    write(file,body);
  }
  writeFileSync(stored,transcript({verdict:"reject"}));
  assert.deepEqual(run("verdict",["--strict"],1).failed_gates,["independent-judge-approved"]);
});

compare("rejections",({run,write,snapshot})=>{
  run("record-judge",[],2);
  run("verdict",[],2,{noSlug:true});
  run("verdict",["--slug","Bad_Slug"],1,{noSlug:true});
  assert.deepEqual(run("verdict").failed_gates,["contract-not-locked"]);
  run("record-provenance",[],1);
  run("run-judge",[],1);
  run("run-judge",judge,1);
  for (const args of [["--thresholds","min_iou=0.01"],["--thresholds","bad"],
    ["--trusted-pubkeys","fixture-node=not-a-key"],["--required-producers","mock"],
    ["--gates","missing.rs"],["--references","../outside.png"]]) run("lock-contract",args,1);
  const lock=run("lock-contract",contract);
  const record=[...provenance,"--inputs","ref.png"];
  for (const body of [JSON.stringify(job),receipt({...job,slug:"different"}),
    receipt({...job,input_refs_sha256:{"ref.png":hash("other")}}),
    JSON.stringify({...JSON.parse(receipt(job)),job_id:"changed-job"}),
    receipt({...job,raw_spark_outputs:[{path:"out.png",sha256:hash("other")}]})]) {
    write("receipt.json",body);
    run("record-provenance",record,1);
  }
  for (const body of ["",transcript()+transcript(),'{"type":"tool_execution_start"}\n'+transcript(),
    transcript({artifact_sha256:hash("other")}),transcript({vision_available:false}),
    transcript({reference_observations:[]}),transcript({render_observations:[]})]) {
    write("judge.ndjson",body);
    run("run-judge",judge,1);
  }
  const rows=snapshot(lock);
  assert.equal(rows.provenance_receipts.length,0);
  assert.equal(rows.judge_verdicts.length,0);
});

compare("code",({run,write,git,env,snapshot})=>{
  env.GIT_AUTHOR_DATE=env.GIT_COMMITTER_DATE="2025-02-01T10:00:00Z";
  git("config","core.autocrlf","false");
  git("add",".");
  git("commit","--amend","--reset-author","-qm","Fixture baseline");
  const state=join(env.HOME,"ledger-state");
  const args=["--state-dir",state,"--goal","Check the changed code","--verify-cmd","git diff --check",
    "--trusted-pubkeys","supervisor="+supervisor.hex];
  const lock=run("lock-contract",args,0,{program:rust});
  env.DEEPMODEBOT_REWARD_STATE_DIR=state;
  write("feature.rs","pub fn count() -> u32 { 2 }\n");
  const digest=createHash("sha256").update(git("rev-parse","HEAD")).update("\0diff\0")
    .update("\0file:feature.rs\0").update(Buffer.from(hash("pub fn count() -> u32 { 2 }\n"),"hex")).digest("hex");
  write(".scratch/code.ndjson",transcript({artifact_sha256:digest,
    reference_observations:[{ref:"contract:goal",obs:"Review of fixture goal"}]}));
  const review=["--renders","render.png","--transcript",".scratch/code.ndjson","--signer-name","supervisor"];
  const referenceVerdict=run("run-judge",review,0,{signed:true,program:rust});
  assert.deepEqual(run("verdict",["--strict"]),referenceVerdict);
  run("lock-contract",[...args,"--force"],0,{plain:true});
  const result=run("run-judge",review,0,{signed:true});
  assert.equal(result.verdict,passed);
  assert.deepEqual(result.artifacts_checked,["__code_diff__"]);
  assert.deepEqual(run("verdict",["--strict"],0,{program:rust}),result);
  assert.equal(snapshot(lock).judge_verdicts[0].artifact_sha256,digest);
  write("feature.rs","pub fn count() -> u32 { 3 }\n");
  assert.equal(run("verdict",["--strict"],1).verdict,blocked);
});
