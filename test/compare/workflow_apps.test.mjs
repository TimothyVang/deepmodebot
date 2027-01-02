// Set DMB_TEST_TK=1 to exercise real withdrawn Tk widgets and replay contracts.
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {createHash} from "node:crypto";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {blood,referenceOnly,workspace} from "./live.test.mjs";

function fixture(label,live=false) {
  const {repo,env}=workspace(label);
  const path=file=>join(repo,file);
  mkdirSync(path(".scratch"),{recursive:true});
  if(live) env.PATH=process.env.PATH;
  let seq=0;
  function run(status,...args) {
    const id="apps-"+(++seq);
    const proc=spawnSync(blood,["verify-control","run","--id",id,"impact","--","fuzz",...args],
      {cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:45000,maxBuffer:8388608});
    if(proc.error) throw proc.error;
    const read=file=>readFileSync(path(".scratch/evidence/"+id+"/"+file),"utf8");
    const error=read("stderr.txt");
    assert.equal(proc.status,status,proc.stderr+error+read("stdout.txt").slice(-300));
    assert.equal(JSON.parse(read("command.json"))[0],"dmb");
    return status===2?error:read("stdout.txt");
  }
  return {run,path,repo,env};
}

const opts=["--target","desktop","--allow-disposable-targets"];
test("the packaged browser fixture matches the reference application",()=>{
  assert.deepEqual(readFileSync(new URL("../../native/data/workflow.html",import.meta.url)),
    readFileSync(new URL("../../evals/impact/fuzzing/workflow.html",import.meta.url)));
});
if(!referenceOnly) test("workflow validation runs without an interpreter or checkout",()=>{
  const {run,path}=fixture("apps-validation");
  assert.match(run(0,"--help"),/--allow-disposable-targets/);
  assert.match(run(0,"--subject-format"),/sha256/);
  assert.match(run(2,"--target","desktop"),/opt-in/);
  assert.match(run(2,...opts,"--steps","10001"),/10000/);
  assert.match(run(2,...opts,"--timeout","0"),/positive/);
  const add={op:"add",text:"sample"};
  const replay=actions=>writeFileSync(path("plan.json"),JSON.stringify({schema:1,seed:9,actions}));
  replay([add,{op:"undo"},{op:"toggle",index:0}]);
  assert.match(run(2,...opts,"--replay","plan.json"),/outside/);
  replay([{...add,extra:true}]);
  assert.match(run(2,...opts,"--replay","plan.json"),/fields/);
  replay([add]);
  assert.match(run(2,"--target","browser","--allow-disposable-targets","--replay","plan.json"),/missing Playwright driver/);
  const entry=path(".scratch/subject.html");
  const source='<button id="x">Safe</button>';
  writeFileSync(entry,source);
  const spec={schema:1,id:"safe-subject",target:"browser",entry,sha256:createHash("sha256").update(source).digest("hex"),
    operations:[{name:"press",action:"click",locator:"#x"}],invariants:[{locator:"#x",property:"text",equals:"Safe"}]};
  function invalid(subject,action={op:"press"}) {
    writeFileSync(path("plan.json"),JSON.stringify({schema:2,seed:1,subject,actions:[action]}));
    return run(2,"--target","browser","--allow-disposable-targets","--replay","plan.json");
  }
  assert.match(invalid(spec,{op:"navigate"}),/allowlist/);
  assert.match(invalid(spec,{op:"press",value:"outside-contract"}),/unexpected replay fields/);
  assert.match(invalid({...spec,entry:path("README.md")}),/inside repository .scratch/);
  assert.match(invalid({...spec,invariants:[]}),/assertion count/);
  assert.match(invalid({...spec,operations:[{...spec.operations[0],action:"evaluate"}]}),/application-native/);
});

if(!referenceOnly && process.env.DMB_TEST_TK==="1") test("Blood drives actual Tk widgets without the evaluation checkout",()=>{
  const {run,path,env}=fixture("apps-tk");
  if(process.platform!=="win32") {
    env.PATH=process.env.PATH;
    for(const key of ["DISPLAY","XAUTHORITY","WAYLAND_DISPLAY"]) if(process.env[key]) env[key]=process.env[key];
  }
  const text='  café 🧪 [literal] $value { } | " \\  ';
  const actions=[{op:"add",text},{op:"toggle",index:0},{op:"delete",index:0},{op:"undo"},
    {op:"clear"},{op:"undo"},{op:"undo"},{op:"undo"},{op:"undo"}];
  writeFileSync(path("plan.json"),JSON.stringify({schema:1,seed:0,actions}));
  const report=JSON.parse(run(0,...opts,"--replay","plan.json"));
  const states=report.events.filter(row=>row.event==="observed").map(row=>row.observed);
  assert.deepEqual(states[0].tasks,[[text.trim(),false]]);
  assert.deepEqual(states[3].tasks,[[text.trim(),true]]);
  assert.deepEqual(states[5].tasks,states[3].tasks);
  assert.deepEqual(states.at(-1),{tasks:[],count:0,undo:false,input:""});
});

const stable=({elapsed_seconds,...report})=>report;
function canonical(value) {
  if(Array.isArray(value)) return value.map(canonical);
  if(!value || typeof value!=="object") return value;
  return Object.fromEntries(Object.keys(value).sort().map(key=>[key,canonical(value[key])]));
}

function desktopFixture(label) {
  const f=fixture("apps-desktop-"+label,true);
  for(const key of ["DISPLAY","XAUTHORITY","WAYLAND_DISPLAY"]) if(process.env[key]) f.env[key]=process.env[key];
  return f;
}

if(!referenceOnly && process.env.DMB_TEST_TK==="1") test("withdrawn Tk follows complete seeded event traces and replays them",()=>{
  const {run,path}=desktopFixture("seed");
  // Each digest covers the initial observation, all 120 dispatch/observation pairs, and completion.
  for(const [seed,digest] of [
    ["17","0452a76230b28a302060bbd73b21ec809c5f20cf01d17028344ac8c85e9d95d6"],
    ["-4294967311","b9be8a135bd65aec753027ea28fe442305970dbfb1e6cdb06ccb365e5dc4176e"]
  ]) {
    const report=JSON.parse(run(0,...opts,"--seed",seed,"--steps","120","--output","result.json"));
    assert.deepEqual(report,JSON.parse(readFileSync(path("result.json"),"utf8")));
    assert.equal(report.seed,Number(seed));
    assert.equal(report.events.length,242);
    assert.equal(createHash("sha256").update(JSON.stringify(canonical(report.events))).digest("hex"),digest);
    assert.deepEqual(report.plan,report.replay);
    assert.deepEqual(report.plan.actions,report.events.filter(e=>e.event==="dispatch").map(e=>e.action));
    assert.deepEqual(stable(JSON.parse(run(0,...opts,"--replay","result.json"))),stable(report));
  }
  const timeout=JSON.parse(run(1,...opts,"--timeout","0.001"));
  assert.equal(timeout.status,"timeout");
  assert.notEqual(timeout.exit_code,0);
  assert.equal(timeout.plan.actions.length,100);
  assert.equal(timeout.plan.seed,17);
  assert.deepEqual(timeout.replay.actions,[]);
  writeFileSync(path("timeout.json"),JSON.stringify(timeout));
  assert.deepEqual(JSON.parse(run(0,...opts,"--replay","timeout.json")).plan,timeout.replay);
});

if(!referenceOnly && process.env.DMB_TEST_TK==="1") test("trusted Tk subjects stop at the first failed check and bind replay to exact source",()=>{
  const {run,path}=desktopFixture("entry");
  const entry=path(".scratch/counter.tcl");
  const source="proc create_app {} {entry .name; return .}\n";
  writeFileSync(entry,source);
  const value='café 🧪 [literal] $name { } | "\\';
  const action={op:"type",value};
  const spec={schema:1,id:"entry",target:"desktop",entry,sha256:createHash("sha256").update(source).digest("hex"),
    operations:[{name:"type",action:"fill",locator:".name",values:[value]}],
    invariants:[{locator:".name",property:"value",equals:""}]};
  writeFileSync(path("subject.json"),JSON.stringify(spec));
  const args=["--subject","subject.json","--steps","5"];
  assert.match(run(2,...opts,...args),/trust-desktop/);
  args.push("--trust-desktop-entrypoint");
  const failed=JSON.parse(run(1,...opts,...args,"--output","failed.json"));
  const initial=()=>[{event:"subject-observed",assertions:spec.invariants,observed:[""]},{event:"initial",observed:[""]}];
  const dispatch=index=>({event:"dispatch",index,action});
  assert.deepEqual(failed.replay.actions,[action]);
  assert.equal(failed.subject_identity.entry_sha256,spec.sha256);
  assert.deepEqual(failed.events,[...initial(),dispatch(0),
    {event:"subject-observed",assertions:spec.invariants,observed:[value]},
    {event:"failed",error:"subject invariant violated"}]);
  spec.invariants=[{locator:".name",property:"value",one_of:["",value]}];
  spec.operations[0].after=[{locator:".name",property:"value",equals:value}];
  writeFileSync(path("subject.json"),JSON.stringify(spec));
  const passed=JSON.parse(run(0,...opts,...args));
  const expected=initial();
  for(let index=0;index<5;index++) expected.push(dispatch(index),
    {event:"subject-observed",assertions:[...spec.invariants,...spec.operations[0].after],observed:[value,value]},
    {event:"observed",index,observed:[value,value]});
  assert.deepEqual(passed.events,[...expected,{event:"passed"}]);
  writeFileSync(entry,source+"\n");
  assert.match(run(2,...opts,"--replay","failed.json","--trust-desktop-entrypoint"),/identity changed/);
});

if(!referenceOnly && process.env.DMB_TEST_TK==="1") test("Tk subjects judge checked, count, text, enabled and guarded native operations",()=>{
  const {run,path}=desktopFixture("widgets");
  const entry=path(".scratch/widgets.tcl");
  const source=`proc create_app {} {
    checkbutton .check -variable flag -onvalue yes -offvalue no
    listbox .items
    .items insert end first second
    label .result -text none
    button .read -command {.result configure -text [.items get [.items curselection]]}
    button .off -state disabled
    button .bad -command {error "callback error"}
    return .
  }`;
  writeFileSync(entry,source);
  const subject={schema:1,id:"widgets",target:"desktop",entry,sha256:createHash("sha256").update(source).digest("hex"),
    operations:[
      {name:"tick",action:"invoke",locator:".check",after:[{locator:".check",property:"checked",equals:true}]},
      {name:"select",action:"select",locator:".items",values:["01","2"]},
      {name:"read",action:"invoke",locator:".read",after:[{locator:".result",property:"text",equals:"second"}]},
      {name:"disabled",action:"invoke",locator:".off"},
      {name:"raise",action:"invoke",locator:".bad"},
      {name:"wrong",action:"fill",locator:".items",values:["value"]}
    ],
    invariants:[{locator:".items",property:"count",min:2,max:2},{locator:".off",property:"enabled",equals:false}]};
  function execute(status,actions) {
    writeFileSync(path("widgets.json"),JSON.stringify({schema:2,subject,seed:1,actions}));
    return JSON.parse(run(status,...opts,"--replay","widgets.json","--trust-desktop-entrypoint"));
  }
  const good=execute(0,[{op:"tick"},{op:"select",value:"01"},{op:"read"}]);
  assert.deepEqual(good.events.filter(e=>e.event==="observed").map(e=>e.observed),
    [[2,false,true],[2,false],[2,false,"second"]]);
  for(const [action,diagnostic] of [
    [{op:"select",value:"2"},/outside visible rows/],[{op:"disabled"},/disabled widget/],
    [{op:"raise"},/callback failed: callback error/],[{op:"wrong",value:"value"},/native operation/]
  ]) {
    const bad=execute(1,[action,{op:"tick"}]);
    assert.deepEqual(bad.replay.actions,[action]);
    assert.match(bad.events.at(-1).error,diagnostic);
  }
});

function browserFixture(label) {
  const f=fixture(label,true);
  const {env}=f;
  // Chrome resolves Windows shell folders before accepting its fresh profile.
  for(const key of ["LOCALAPPDATA","APPDATA","USERPROFILE","ProgramFiles","ProgramFiles(x86)"]) {
    if(process.env[key]) env[key]=process.env[key];
  }
  env.DMB_PLAYWRIGHT_DRIVER=process.env.DMB_PLAYWRIGHT_DRIVER??fileURLToPath(new URL("../../.scratch/playwright-driver",import.meta.url));
  env.DMB_PACKAGE_ROOT=fileURLToPath(new URL("../../",import.meta.url));
  return f;
}

for(const target of ["desktop","browser"]) {
  const desktop=target==="desktop";
  if(referenceOnly || process.env[desktop?"DMB_TEST_TK":"DMB_TEST_PLAYWRIGHT"]!=="1") continue;
  const args=["--target",target,"--allow-disposable-targets"];
  test(target+" renders the same workflow after whitespace, literal markup, toggles and undo",()=>{
    const {run,path}=desktop?desktopFixture("edge"):browserFixture("apps-browser-edge");
    const text="café 🧪",markup="<img src=x onerror=alert(1)>";
    const actions=[{op:"undo"},{op:"add",text:"  "},{op:"add",text:"  "+text+"  "},{op:"add",text:markup},
      {op:"toggle",index:0},{op:"delete",index:1},{op:"undo"},{op:"clear"},{op:"undo"}];
    writeFileSync(path("edge.json"),JSON.stringify({schema:1,seed:91,actions}));
    const report=JSON.parse(run(0,...args,"--replay","edge.json"));
    assert.deepEqual(report.events.at(-2).observed,{tasks:[[text,true],[markup,false]],count:2,undo:true,input:""});
    const seeded=JSON.parse(run(0,...args,"--seed","17","--steps","60"));
    assert.equal(seeded.status,"passed");
    assert.equal(seeded.events.length,122);
  });

  test(target+" counter replays the third increment that breaks its invariant",()=>{
    const {run,path}=desktop?desktopFixture("counter"):browserFixture("apps-browser-counter");
    const entry=path(desktop?".scratch/counter.tcl":".scratch/counter.html");
    const source=desktop?`proc create_app {} {
      label .count -text 0
      button .increment -text Increment -command {.count configure -text [expr {[.count cget -text] + 1}]}
      return .
    }`:`<output id="count">0</output><button id="increment">Increment</button>
      <script>document.querySelector("#increment").onclick=()=>{document.querySelector("#count").textContent++}</script>`;
    writeFileSync(entry,source);
    const locator=desktop?".count":"#count";
    const subject={schema:1,id:"operator-counter",target,entry,sha256:createHash("sha256").update(source).digest("hex"),
      operations:[{name:"increment",action:desktop?"invoke":"click",locator:desktop?".increment":"#increment",
        after:[{locator,property:"text",min:1}]}],invariants:[{locator,property:"text",min:0,max:2}]};
    writeFileSync(path("counter.json"),JSON.stringify(subject));
    const trusted=desktop?[...args,"--trust-desktop-entrypoint"]:args;
    const generate=["--subject","counter.json","--seed","71"];
    const passed=JSON.parse(run(0,...trusted,...generate,"--steps","2"));
    const failed=JSON.parse(run(1,...trusted,...generate,"--steps","5","--output","failure.json"));
    assert.equal(passed.status,"passed");
    assert.equal(failed.status,"failed");
    assert.deepEqual(failed.plan.actions,Array(5).fill({op:"increment"}));
    assert.deepEqual(passed.plan.actions,failed.plan.actions.slice(0,2));
    assert.deepEqual(failed.replay.actions,Array(3).fill({op:"increment"}));
    assert.equal(failed.subject_identity.entry_sha256,subject.sha256);
    assert.match(failed.events.at(-1).error,/subject invariant violated/);
    assert.deepEqual(failed.events.at(-2).observed,["3","3"]);
    const replayed=JSON.parse(run(1,...trusted,"--replay","failure.json"));
    assert.deepEqual(replayed.replay,failed.replay);
    assert.deepEqual(replayed.events,failed.events);
    writeFileSync(entry,source+"\n");
    assert.match(run(2,...trusted,"--replay","failure.json"),/identity changed/);
  });
}

if(!referenceOnly && process.env.DMB_TEST_PLAYWRIGHT==="1") test("headless disposable browser applies the generated plan offline",()=>{
  const {run}=browserFixture("apps-browser");
  const args=["--target","browser","--allow-disposable-targets"];
  const report=JSON.parse(run(0,...args,"--seed","17","--steps","12","--output","browser.json"));
  assert.equal(report.status,"passed");
  assert.equal(report.events.filter(x=>x.event==="observed").length,12);
  assert.deepEqual(report.events.at(-2).observed.tasks,[]);
  const replay=JSON.parse(run(0,...args,"--replay","browser.json"));
  assert.deepEqual(replay.events,report.events);
});

if(!referenceOnly && process.env.DMB_TEST_PLAYWRIGHT==="1") test("Blood drives Playwright and checks pinned HTML observations",()=>{
  const {run,path}=browserFixture("apps-driver");
  const args=["--target","browser","--allow-disposable-targets"];
  const report=JSON.parse(run(0,...args,"--steps","12","--output","report.json"));
  assert.equal(report.events.length,26);
  assert.deepEqual(report.events.at(-2).observed.tasks,[]);
  const entry=path(".scratch/app.html");
  const html='<input id="name"><button id="go" onclick="document.querySelector(\'#count\').textContent=1">Start</button><output id="count">0</output>';
  writeFileSync(entry,html);
  const spec={schema:1,id:"demo",target:"browser",entry,sha256:createHash("sha256").update(html).digest("hex"),
    operations:[{name:"start",locator:"#go",action:"click",after:[{locator:"#count",property:"text",equals:"1"}]}],
    invariants:[{locator:"button",property:"count",equals:1},{locator:"#go",property:"enabled",equals:true}]};
  writeFileSync(path("subject.json"),JSON.stringify(spec));
  const custom=JSON.parse(run(0,...args,"--steps","1","--subject","subject.json"));
  assert.deepEqual(custom.events.at(-2).observed,[1,true,"1"]);
  spec.operations[0].after[0].equals="0";
  writeFileSync(path("subject.json"),JSON.stringify(spec));
  const failed=JSON.parse(run(1,...args,"--steps","3","--subject","subject.json"));
  assert.equal(failed.replay.actions.length,1);
  assert.equal(failed.events.at(-1).event,"failed");
  const form='<input id="name"><input type="checkbox" id="box"><select id="pick"><option>A</option><option>B</option></select>';
  writeFileSync(entry,form);
  spec.sha256=createHash("sha256").update(form).digest("hex");
  spec.operations=[
    {name:"input",action:"fill",locator:"#name",values:["café"],after:[{locator:"#name",property:"value",equals:"café"}]},
    {name:"on",action:"check",locator:"#box",after:[{locator:"#box",property:"checked",equals:true}]},
    {name:"off",action:"uncheck",locator:"#box",after:[{locator:"#box",property:"checked",equals:false}]},
    {name:"pick",action:"select",locator:"#pick",values:["B"],after:[{locator:"#pick",property:"value",equals:"B"}]}
  ];
  spec.invariants=[{locator:"input",property:"count",equals:2}];
  const actions=[{op:"input",value:"café"},{op:"on"},{op:"off"},{op:"pick",value:"B"}];
  writeFileSync(path("form.json"),JSON.stringify({schema:2,subject:spec,seed:1,actions}));
  const result=JSON.parse(run(0,...args,"--replay","form.json"));
  assert.deepEqual(result.events.filter(e=>e.event==="observed").map(e=>e.observed[1]),["café",true,false,"B"]);
});
