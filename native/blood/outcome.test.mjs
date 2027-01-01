// node native/blood/outcome.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/outcome.test.mjs --reference-only path/to/reference/dmb.exe
import {assertSpawned} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,referenceOnly,rust,workspace} from "./live.test.mjs";

const textCommands=new Set(["outcome-judge-preview","outcome-judge-reparse","outcome-judge-report",
  "outcome-judge-score-attempts","outcome-finalize-judges"]);

function compare(label,exercise) {
  test("verify-control "+label,()=>{
    function scenario(binary) {
      const {repo,env}=workspace(label+(binary===rust?"-rust":"-blood"));
      const records=[];
      function write(file,value) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof value==="string"?value:JSON.stringify(value));
      }
      function artifact(file) {
        const raw=readFileSync(join(repo,file),"utf8");
        const value=file.endsWith(".json")?JSON.parse(raw):raw;
        records.push({file,value});
        return value;
      }
      function run(packet=null,args=[],status=0,command=label) {
        const argv=["verify-control",command,"--root",".",...args];
        const proc=spawnSync(binary,argv,{cwd:repo,env,input:JSON.stringify(packet),encoding:"utf8",
          timeout:15000,windowsHide:true});
        assertSpawned(proc);
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[binary,...argv,stdout,stderr].join(" "));
        const output=status||textCommands.has(command)?stdout:JSON.parse(stdout);
        records.push({command,args,status,output,stderr});
        return output;
      }
      exercise({run,write,artifact});
      return records;
    }
    const expected=scenario(rust);
    if (!referenceOnly) assert.deepEqual(scenario(blood),expected);
  });
}

compare("outcome-audit",({run})=>{
  // These are transcript data. No tool calls or commands are executed.
  const folder="/work/review";
  const calls=[{name:"read",args:{paths:["src/a.js","/work/review/doc","../other","../other"]}},
    {name:"read",helper:"docs",args:{path:"./notes.md; /work/other/page.md"}},
    {name:"bash",args:{command:"cat docs/readme.md"}},
    {name:"bash",args:{cwd:"/work/other",command:"cat docs/readme.md"}}];
  assert.deepEqual(run({folder,calls:[]}),[]);
  const hits=run({folder,calls});
  assert.equal(hits.filter(h=>h==="main read: ../other").length,1);
  assert.ok(hits.some(h=>h.startsWith("docs read:")));
  run({folder:"C:/Work/Review",calls:[{name:"read",args:{paths:["c:/work/review/a","C:/Work/Notes/b"]}}]});
  run({folder:"",calls},[],2);
  run({folder,calls},["extra"],2);
});

compare("outcome-blind",({run})=>{
  const candidates=["10","2","3","1","7","5"];
  for (const seed of [0,6,-43,4294967296]) {
    const pairs=run({seed,candidates});
    assert.deepEqual(pairs.map(pair=>pair[0]),["1","2","3","5","7","10"]);
    assert.equal(new Set(pairs.map(pair=>pair[1])).size,candidates.length);
  }
  run({candidates:[],seed:0});
  run({candidates:["bad"],seed:0},[],2);
  run({candidates,seed:0},["extra"],2);
});

const message=(text,model="main",usage={totalTokens:5,cost:{total:0.125}},parts=[])=>({
  type:"message_end",message:{role:"assistant",provider:"local",model,usage,
    content:[...parts,{type:"text",text}]},
});
const lines=(...events)=>events.map(event=>JSON.stringify(event)+"\n").join("");
const trace=".scratch/demo";
function transcript(write) {
  write(trace+"/events.jsonl",lines({type:"retry_start"},{type:"permission_denied"},
    {type:"message",message:{role:"user",content:[]}},
    message("initial","main",{input:8,output:2,cacheRead:1,cacheWrite:2,cost:{total:"0.25"}},
      [{type:"toolCall",name:"read",arguments:{path:"/demo/project/src/index.js"}}]),
    message(" Deep Mode playbooks for notes-2 and skill://demo \nDMB_CONFIDENCE=0.75\n")));
  write(trace+"/sessions/one/helper.jsonl",lines({type:"auto_retry_start"},
    message("helper response","helper",{totalTokens:10,cost:{total:0.125}},
      [{type:"tool_use",name:"read",input:{path:"docs/readme.md"}}])));
}

compare("impact-trace",({run,write})=>{
  transcript(write);
  const [,cost,models,calls,usage,confidence]=run(null,[trace]);
  assert.equal(cost,0.5);
  assert.deepEqual(models,["local/helper","local/main"]);
  assert.equal(calls[1].helper,"helper");
  assert.deepEqual(usage,{retries:2,tool_denials:1,tokens:28});
  assert.equal(confidence,0.75);
  for (const reply of ["DMB_CONFIDENCE=1.00","DMB_CONFIDENCE=0.25\nMore","DMB_CONFIDENCE=1\nDMB_CONFIDENCE=0"]) {
    write(trace+"/events.jsonl",lines(message(reply)));
    run(null,[trace]);
  }
  write(trace+"/events.jsonl","invalid\n"+lines(message("ok")));
  assert.equal(run(null,[trace])[4].tokens,null);
  write(trace+"/events.jsonl",lines(message("ok","main",{cost:{total:"unknown"}})));
  run(null,[trace],2);
  run(null,[],2);
});

compare("outcome-read-run",({run,write})=>{
  transcript(write);
  run(null,[trace]);
  const masked=run(null,[trace,"/demo/project","notes"])[4];
  assert.match(masked.reply,/the workflow checklists for <project> and <skill>/);
  assert.match(masked.actions,/\[helper\] read: docs/);
  run(null,[trace,"/demo/project","Invalid"],2);
});

const letters=["A","B","C"];
const models=["local/zen","local/ash"];
const fence=data=>"```json\n"+JSON.stringify(data)+"\n```";
const replies=[
  fence({A:{scores:[2,2],notes:"Good"},B:{scores:[1,2]},C:{scores:[1,0]}}),
  fence({A:{scores:[1,2]},B:{scores:[2,1]},C:{scores:[2,0]}}),
];
const approved={label:"A",variant:"baseline",wall_seconds:5,cost:0.25,tool_calls:1,process_finished:true,
  exit:0,contaminated:false,hidden:{passed:2,total:2,approved:true},specs_after:{valid:true,fail:0,pass:2}};
const measurements={one:approved,two:{...approved,label:"B",variant:"alt",contaminated:true},
  three:{...approved,label:"C",variant:"other",exit:1,wall_seconds:null}};
const key={candidates:{one:{},two:{},three:{}}};
const meta={pack:"/demo/review",exit:0};

compare("outcome-judge-scores",({run})=>{
  const parse=reply=>run({reply,letters,count:2},["parse"]);
  const [first]=parse(fence({})+"\n"+replies[0]);
  const [second]=parse(replies[1]);
  assert.equal(first.A.total,4);
  for (const reply of ["No scores",fence({}),fence({A:{scores:[3,0]}})]) assert.equal(parse(reply)[0],null);
  run({first,second,letters},["agreement"]);
  run({first,second:first,letters:["A"]},["agreement"]);
  run({first,second,letters:[]},["agreement"],2);
  run({first,second:{A:{scores:[2],total:2}},letters:["A"]},["agreement"],2);
  for (const m of Object.values(measurements)) run(m,["execution-passed"]);
  assert.deepEqual(run({key,measurements},["execution-summary"]),{assigned:3,execution_approved:1});
  run({},["execution-summary"],2);
  const packet={meta,hits:[],cost:0.25,scores:first,models};
  assert.equal(run(packet,["verdict"]).eligible,true);
  assert.equal(run({...packet,hits:["outside notes"]},["verdict"]).scores,null);
  run({...packet,meta:{...meta,exit:1}},["verdict"]);
  run(null,[],2);
});

const prefix="notes-demo";
const runs=".scratch/"+prefix+"-runs/";
const options=["--task","notes","--run-id","demo"];
function judges(write) {
  const task="evals/outcome/tasks/notes/";
  write(task+"project/README.md","Base\n");
  write(task+"prompt.txt","  Add note titles.\r\n");
  write(task+"rubric.md","1. **Title** is visible.\r\n2. **Storage** is durable.\r\n");
  for (const letter of ["base",...letters]) write(".scratch/"+prefix+"-review/"+letter+"/repo/README.md",letter);
  write(runs+"key.json",key);
  write(runs+"measurements.json",measurements);
  write(runs+"judge-models.json",models);
  for (const [i,model] of models.entries()) {
    const dir=runs+"judge-"+(i+1)+"/";
    write(dir+"meta.json",meta);
    write(dir+"events.jsonl",lines(message(replies[i],model.split("/")[1])));
  }
}

compare("outcome-judge-inputs",({run,write,artifact})=>{
  judges(write);
  const observed=run(null,[prefix]);
  assert.equal(observed[1][1].reply,replies[1]);
  artifact(runs+"judge-1/reply.md");
  write(runs+"judge-1/reply.md","  revised\r\nreply\r\n");
  assert.equal(run(null,[prefix,"--reparse"])[0][1].reply,"revised\nreply");
  write(runs+"judge-models.json",["same","same"]);
  run(null,[prefix],2);
  run(null,["INVALID"],2);
});

compare("outcome-judge-preview",({run,write,artifact})=>{
  judges(write);
  run(null,["--help"]);
  const prompt=run(null,[...options,"--dry-run"]);
  assert.ok(prompt.includes("Add note titles.")&&prompt.includes("A, B, C"));
  assert.equal(artifact(runs+"judge-prompt.txt").replaceAll("\r\n","\n"),prompt.replaceAll("\r\n","\n"));
  run(null,["--task","Invalid"],2);
  run(null,["--max-cost","abc"],2);
});

compare("outcome-judge-score-attempts",({run,write,artifact})=>{
  judges(write);
  const report=run(null,["notes","demo"]);
  const saved=artifact(runs+"judges.json");
  assert.equal(saved.execution_approved,1);
  assert.ok(saved.agreement);
  assert.equal(run(null,[prefix],0,"outcome-judge-report"),report);
  const direct={letters,measurements,judges:Object.entries(saved.judges),agreement:Object.entries(saved.agreement)};
  // JSON.stringify sends integer 1 instead of the persisted floating-point 1.0.
  assert.equal(run(direct,[],0,"outcome-judge-report"),report.replace("'within_one_cells': 1.0","'within_one_cells': 1"));
  run({...direct,measurements:{}},[],2,"outcome-judge-report");
  write(runs+"judge-1/reply.md","No scores\n");
  const revised=run(null,[...options,"--reparse"],0,"outcome-judge-reparse");
  assert.match(revised,/parse error:/);
  assert.equal(artifact(runs+"judges.json").judges[models[0]].eligible,false);
  run(null,[],2);
});

compare("outcome-finalize-judges",({run,write,artifact})=>{
  judges(write);
  const attempts=models.map((model,i)=>[model,{reply:replies[i],meta,models:[model],cost:0.125,
    hits:i?["main read: ../other"]:[]}]);
  run({judges:attempts},["notes","demo"]);
  const saved=artifact(runs+"judges.json");
  assert.equal(saved.judges[models[1]].contaminated,true);
  assert.equal(saved.agreement,undefined);
  run({judges:[attempts[0],attempts[0]]},["notes","demo"],2);
});
