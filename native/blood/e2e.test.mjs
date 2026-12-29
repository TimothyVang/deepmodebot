// node native/blood/e2e.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/e2e.test.mjs --reference-only path/to/reference/dmb.exe
import {installFixture} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {mkdirSync,readFileSync,readdirSync,renameSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import {DatabaseSync} from "node:sqlite";
import test from "node:test";
import {blood,rust,referenceOnly,workspace,bin} from "./live.test.mjs";

const windows=process.platform==="win32";
const browser=join(bin,"agent-browser"+(windows?".exe":""));
installFixture(browser);
assert.equal(spawnSync(browser,["--fixture-probe"],{encoding:"utf8",windowsHide:true}).stdout.trim(),"offline-e2e-browser-v1");

const origin="https://127.0.0.1:3000";
const url=origin+"/";
const step={id:"open-home",action:{type:"open",url},expected:{url}};
const scenario={schema_version:1,intent:"Open <home> & read the title",allowed_origins:[origin],steps:[step]};
const png=Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=","base64");
const sha=bytes=>createHash("sha256").update(bytes).digest("hex");
const json=path=>JSON.parse(readFileSync(path,"utf8"));
function canonical(value) {
  return JSON.stringify(value,(_,item)=>item&&typeof item==="object"&&!Array.isArray(item)
    ?Object.fromEntries(Object.keys(item).sort().map(key=>[key,item[key]])):item);
}
function write(path,data) {
  mkdirSync(dirname(path),{recursive:true});
  writeFileSync(path,typeof data==="string"||Buffer.isBuffer(data)?data:JSON.stringify(data));
  return path;
}

// Synthetic one-step evidence in the format used by Rust's orchestrate_tests.rs.
// This never substitutes for the recorder's own unavailable-capture manifest.
function sample(repo) {
  const bundle=join(repo,"sample");
  function artifact(path,data) {
    return {path,sha256:sha(readFileSync(write(join(bundle,path),data)))};
  }
  const manifest={
    schema_version:1,state:"passed",intent:scenario.intent,scenario:artifact("scenario.json",scenario),
    limitations:["Synthetic single-frame test data"],recorded_target_id:"tab-1",
    capture_tool:{sha256:sha("fixture"),browser_version:"Fixture 1.0"},
    video:artifact("video.webm",Buffer.from([26,69,223,163,1])),
    sampling:{method:"uniform",coverage:"complete",interval_ms:1000,duration_ms:1000,max_frames:60},
    frames:[{at_ms:0,image:artifact("frames/frame-000.png",png)}],
    steps:[{...step,status:"passed",started_ms:0,ended_ms:420,
      screenshot:artifact("steps/home/screenshot.png",png),snapshot:artifact("steps/home/snapshot.txt","Home title"),
      observations:{target_id:"tab-1",url,errors:[],assertions:[{expected:{kind:"url",equals:url},actual:url,passed:true}]}}],
  };
  const payload=canonical(manifest);
  const digest=sha(payload);
  write(join(bundle,"manifest.json"),payload+"\n");
  write(join(bundle,"manifest.sha256"),digest+"\n");
  return {bundle,digest};
}

function compare(label,exercise) {
  test("e2e "+label,()=>{
    function execute(exe) {
      const {env,repo}=workspace("e2e-"+label);
      const records=[];
      const dynamic=new Map();
      const path=file=>join(repo,file);
      function run(args,status=0,binary=exe) {
        const argv=["e2e",...args];
        const proc=spawnSync(binary,argv,{cwd:repo,env,encoding:"utf8",input:"",timeout:30000,windowsHide:true});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[binary,...argv,stdout,stderr].join(" "));
        const output=stdout.trim().startsWith("{")?JSON.parse(stdout):stdout;
        records.push({argv,output,stderr,status});
        return output;
      }
      function snapshot(directory) {
        for (const entry of readdirSync(directory,{recursive:true,withFileTypes:true}).filter(e=>e.isFile())) {
          const file=join(entry.parentPath,entry.name);
          records.push({file,data:file.endsWith(".json")?json(file):readFileSync(file).toString("base64")});
        }
      }
      exercise({repo,env,path,run,records,dynamic,snapshot});
      let raw=JSON.stringify(records);
      for (const [value,label] of dynamic) raw=raw.replaceAll(value,label);
      return {home:env.HOME,records:JSON.parse(raw)};
    }
    const expected=execute(rust);
    if (referenceOnly) return;
    renameSync(expected.home,expected.home+"-reference");
    assert.deepEqual(execute(blood),expected);
  });
}

compare("scenario",({path,run})=>{
  const input=path("scenario.json");
  const validate=(body,code=0)=>run(["evidence","validate-scenario",write(input,body)],code);
  assert.equal(validate(scenario).ok,true);
  validate({...scenario,steps:[step,{id:"fill",action:{type:"fill",selector:"#name",text:"Ada"},
    expected:{text:[{selector:"h1",contains:"Home"}],state:[{selector:"#submit",property:"enabled",equals:true}]}}]});
  for (const invalid of [
    '{"intent":"A","intent":"B"}','{"a":[{"x":0,\n "x":[2,3], "y":false}]}',
    '{"x":false,"\\u0078":"escaped\\\"quote"}',{}, {...scenario,extra:true},{...scenario,steps:[]},{...scenario,steps:[step,step]},
    {...scenario,allowed_origins:["https://localhost:1234"]},
    {...scenario,steps:[{...step,expected:{}}]},
    {...scenario,steps:[{...step,expected:{text:[{selector:"h1",contains:" "}]}}]},
    {...scenario,steps:[{...step,action:{type:"click",selector:"button"}}]},
  ]) validate(invalid,1);
});

compare("capture",({env,path,run,records,dynamic})=>{
  const input=write(path("scenario.json"),scenario);
  env.AGENT_BROWSER_FIXTURE_UNUSED="must be filtered";
  const flags=["--browser",browser,"--seconds","30","--command-seconds","5","--max-frames","4"];
  function capture(name,mode,source=input,previous=null) {
    env.E2E_FIXTURE_MODE=mode;
    const out=path(name);
    run([previous?"replay":"record",source,"--output",out,...flags],1);
    const manifest=json(join(out,"manifest.json"));
    const digest=sha(canonical(manifest));
    assert.equal(readFileSync(join(out,"manifest.sha256"),"utf8"),digest+"\n");
    assert.ok(records.at(-1).stderr.includes(digest));
    assert.match(manifest.session,/^deepmode-e2e-[a-f0-9]{32}$/);
    assert.equal(manifest.replay_of,previous);
    assert.equal(manifest.state,"unavailable");
    assert.match(manifest.failure_reason,mode==="old"?/0\.43\.0/:mode==="limited"?/lacks required capability/:/preflight passed/);
    const logs=json(join(out,"commands.json"));
    assert.deepEqual(logs.map(l=>l.argv),mode==="old"?[[browser,"--version"]]:[[browser,"--version"],[browser,"--help"]]);
    for (const log of logs) {
      assert.ok(Number.isInteger(log.elapsed_ms)&&log.elapsed_ms>=0);
      assert.equal(log.exit_code,0);
      delete log.elapsed_ms;
    }
    for (const artifact of manifest.artifacts) {
      const data=readFileSync(join(out,artifact.path));
      assert.equal(sha(data),artifact.sha256);
      if (artifact.path==="commands.json") artifact.sha256="<timed-command-log>";
    }
    dynamic.set(digest,"<"+name+"-seal>");
    dynamic.set(manifest.session,"<"+name+"-session>");
    records.push({manifest,logs});
    const verify=["evidence","verify",out];
    assert.equal(run(verify).bundle_sha256,digest);
    run([...verify,"--require-success"],1);
    return digest;
  }
  const first=capture("capture","ready");
  const second=capture("replay","ready",path("capture"),first);
  assert.notEqual(first,second);
  capture("limited","limited");
  capture("old","old");
  run(["replay",path("capture"),"--output",path("capture/again"),...flags],1);
  run(["record",input,"--output",path("capture"),...flags],1);
  run(["record",input,"--output",path("bad"),"--browser",browser,"--seconds","1"],1);
});

compare("design",({repo,path,run,snapshot})=>{
  const {bundle,digest}=sample(repo);
  const verify=["evidence","verify",bundle,"--require-success"];
  assert.deepEqual(run(verify),{ok:true,state:"passed",bundle_sha256:digest});
  const out=path("export");
  const args=["design","--bundle",bundle,"--out",out,"--json"];
  assert.equal(run(args).source_bundle_sha256,digest);
  assert.equal(json(join(out,"design.json")).source_bundle_sha256,digest);
  for (const file of ["workflow.mmd","workflow.svg","index.html"]) assert.ok(readFileSync(join(out,file)).length);
  snapshot(out);
  run(args,2);
  run(["design","--bundle",bundle,"--out",join(bundle,"nested")],2);
  write(join(bundle,"steps/home/snapshot.txt"),"changed");
  run(verify,1);
  write(join(bundle,"manifest.sha256"),sha("changed")+"\n");
  run(verify,1);
});

compare("review",({repo,path,run,snapshot})=>{
  const {bundle,digest}=sample(repo);
  const votes=path("votes");
  const lenses=["intent-and-workflow","layout-and-legibility","state-and-continuity"];
  function vote(lens,choice,hash=digest) {
    write(join(votes,lens+".json"),{
      schema_version:1,bundle_sha256:hash,lens,vision_available:true,vote:choice,
      steps:[{id:step.id,verdict:choice,findings:["Home title visible"],evidence_refs:["step:open-home","frame:0"]}],
      images:[{ref:"step:open-home",finding:"Home screenshot"},{ref:"frame:0",finding:"Initial frame"}],
      limitations:["Synthetic PNG test data only"],
    });
  }
  function review(state) {
    const out=path(state);
    const summary=run(["review",bundle,"--output",out,"--votes-dir",votes,"--json"],state==="approved"?0:2);
    assert.equal(summary.state,state);
    const report=json(summary.report);
    assert.equal(report.accepted,state==="approved");
    assert.equal(report.reviews.length,3);
    snapshot(out);
    return report;
  }
  for (const lens of lenses) vote(lens,lens===lenses[1]?"revise":"approve");
  assert.equal(review("approved").minority_report[0].lens,lenses[1]);
  vote(lenses[0],"revise");
  assert.equal(review("revise").minority_report[0].lens,lenses[2]);
  vote(lenses[2],"approve",sha("unrelated"));
  assert.equal(review("incomplete_panel").reviews[2].state,"invalid");
});

compare("rehearsal",({repo,path,run,records})=>{
  const video=".scratch/rehearsal/title.mp4";
  const ref="refs/title.png";
  write(path(video),Buffer.alloc(4096,1));
  write(path(ref),png);
  const args=["--root",repo,"--slug","notes","--json"];
  const cmd=(sub,...rest)=>["rehearsal",sub,...args,...rest];
  const verdict=cmd("verdict","--strict");
  assert.deepEqual(run(verdict,1).failed_gates,["workflow-not-initialized"]);
  const init=cmd("init","--app","Notes","--kind","cli","--intent","Show title formatting",
    "--beats","start,finish","--references",ref,"--max-rounds","2");
  const info=run(init);
  assert.equal(info.approved_by_user,false);
  run(verdict,1);
  run(cmd("approve","--note","ok"),2);
  run(cmd("approve","--note","Local synthetic fixture approval"));
  const fields=["--video",video,"--duration-sec","12.5","--beats-covered"];
  const first=run(cmd("record-run",...fields,"start"),1);
  assert.deepEqual(first.missing_beats,["finish"]);
  const good=cmd("record-round",...fields,"start,finish","--watched-full-video","--auto-gate-ok",
    "--video-notes","Synthetic test for the full workflow gate.","--critic-verdict","approve",
    "--critic-notes","Fixture approval","--compared-references",ref);
  assert.equal(run(good).verdict,"REHEARSAL_PASSED");
  const latest=run(verdict);
  assert.equal(latest.total_runs,2);
  assert.deepEqual(run(verdict,0,rust),latest);
  records.push(readFileSync(info.rehearsal_md,"utf8"));
  const db=new DatabaseSync(info.db,{readOnly:true});
  try {
    const rows=db.prepare("SELECT version,video_path,video_sha256,video_bytes,video_duration_sec,passed FROM rehearsals ORDER BY version").all();
    assert.deepEqual(rows.map(r=>r.passed),[0,1]);
    records.push(rows);
  } finally { db.close(); }
  run(good,2);
  write(path(video),Buffer.alloc(4096,2));
  assert.equal(run(verdict,1).video_verified,false);
  write(path(ref),"changed");
  assert.ok(run(verdict,1).failed_gates.includes("reference-comparison-verified"));
  run(init);
  assert.equal(run(verdict,1).total_runs,0);
});

compare("errors",({run})=>{
  run(["--help"]);
  for (const args of [[],["bad"],["record"],["replay"],["design"],["review"],["evidence"],
    ["evidence","verify"],["evidence","validate-scenario"],["record","--seconds","bad"],
    ["rehearsal"],["rehearsal","record-run"],["rehearsal","verdict"],["rehearsal","unknown"]]) run(args,2);
});
