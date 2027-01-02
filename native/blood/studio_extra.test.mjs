// node native/blood/studio_extra.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// --reference-only runs the synthetic server scenarios against Rust alone.
import assert from "node:assert/strict";
import {createHmac} from "node:crypto";
import {once} from "node:events";
import {appendFileSync,existsSync,mkdirSync,writeFileSync} from "node:fs";
import {createServer} from "node:http";
import {join} from "node:path";
import {DatabaseSync} from "node:sqlite";
import test from "node:test";
import {setTimeout as delay} from "node:timers/promises";
import {blood,referenceOnly,rust,workspace} from "./live.test.mjs";
import {serve,query,token} from "./http.test.mjs";

function compare(name,exercise) {
  test("Studio HTTP "+name,async t=>{
    async function run(exe,label) {
      const context=workspace("extra-"+name.split(" ")[0]+"-"+label);
      const {env,repo,initial}=context;
      const ids=new Map([[repo,"<repo>"],[initial,"<head>"]]);
      const records=[];
      function remember(id,marker) {
        assert.ok(typeof id==="string"&&id.length);
        if(ids.has(id)) assert.equal(ids.get(id),marker);
        ids.set(id,marker);
      }
      const start=async callback=>serve(exe,context,true,async origin=>{
        async function call(path,method="GET",body,status=200,headers={},save=true) {
          const res=await query(origin,path,method,body,{Authorization:"Bearer "+token,...headers});
          const text=res.raw.toString();
          assert.equal(res.status,status,method+" "+path+" "+text.slice(0,500));
          const type=res.headers["content-type"];
          let value;
          if(type==="text/event-stream") {
            assert.equal(res.headers["cache-control"],"no-cache");
            value=text.trim().split(/\r?\n\r?\n/).map(line=>{
              assert.ok(line.startsWith("data: "));
              return line==="data: [DONE]"?"[DONE]":JSON.parse(line.slice(6));
            });
          } else {
            assert.match(type,/^application\/json/);
            value=JSON.parse(text);
          }
          if(save) records.push({status,type,value});
          return value;
        }
        return callback(call);
      });
      await exercise({env,repo,initial,start,remember,records,t});
      return JSON.parse(JSON.stringify(records,(k,v)=>{
        if(["start_time","end_time","created_at","finished_at","updated_at"].includes(k)) {
          assert.ok(Number.isFinite(Date.parse(v)),k+"="+v);
          return "<time>";
        }
        if(["duration_ms","latency_ms","created"].includes(k)) {
          assert.ok(Number.isInteger(v)&&v>=0);
          return "<"+k+">";
        }
        return ids.get(v)??v;
      }));
    }
    const expected=await run(rust,"rust");
    if(!referenceOnly) assert.deepEqual(await run(blood,"blood"),expected);
  });
}

compare("OTLP spans and persisted parents",async({start})=>{
  await start(async call=>{
    const path="/v1/traces";
    await call(path,"POST",Buffer.from("{"),400);
    assert.equal((await call(path,"POST",{})).ingested,0);
    const root={traceId:"fixture-trace",spanId:"fixture-root",name:"local operation",
      attributes:[{key:"region",value:{stringValue:"test"}},{key:"count",value:{intValue:"7"}},{key:"empty"}]};
    const child={spanId:"fixture-child",traceId:root.traceId,parentSpanId:root.spanId};
    const body={resourceSpans:[{scopeSpans:[{spans:[root]},{spans:[child]}]},
      {scopeSpans:[{spans:[{spanId:"other"}]}]}]};
    assert.deepEqual(await call(path,"POST",body),{ingested:3,partialSuccess:{}});
    const parent=(await call("/runs/fixture-root")).run;
    assert.deepEqual(parent.extra,{region:{stringValue:"test"},count:{intValue:"7"},empty:null});
    assert.deepEqual(parent.tags,["otel"]);
    const record=(await call("/runs/fixture-child")).run;
    assert.equal(record.parent_run_id,root.spanId);
    assert.equal(record.name,"otel.span");
    assert.equal((await call("/runs/other")).run.trace_id,"other");
  });
});

compare("webhook validation challenge and storage",async({start,env,remember})=>{
  const path="/webhooks/fixture";
  await start(call=>call(path,"POST",{},503));
  env.DMB_WEBHOOK_SECRET="fixture-webhook-key";
  await start(async call=>{
    const sign=(body,delivery)=>({
      "X-Hub-Signature-256":"sha256="+createHmac("sha256",env.DMB_WEBHOOK_SECRET).update(JSON.stringify(body)).digest("hex"),
      "X-Delivery-Id":delivery,
    });
    const challenge={challenge:"hello"};
    await call(path,"POST",challenge,401);
    assert.deepEqual(await call(path,"POST",challenge,200,sign(challenge,"first")),challenge);
    const body={text:"fixture notification",sequence:1};
    const signed=sign(body,"second");
    assert.deepEqual(await call(path,"POST",body,202,signed),{accepted:true,source:"fixture",thread_id:""});
    await call(path,"POST",body,409,signed);
    const {runs}=await call("/runs?session_name=webhooks");
    assert.equal(runs.length,1);
    remember(runs[0].id,"<delivery>");
    assert.deepEqual(runs[0].inputs,body);
    assert.deepEqual(runs[0].tags,["webhook","fixture"]);
  });
});

compare("gateway chat streaming and responses",async({start,env,remember,records,t})=>{
  const requests=[];
  const server=createServer(async(req,res)=>{
    let text="";
    for await(const chunk of req) text+=chunk;
    const body=JSON.parse(text);
    requests.push({method:req.method,path:req.url,auth:req.headers.authorization,marker:req.headers["x-local-test"],body});
    if(body.model==="unavailable") { res.writeHead(503); res.end("fixture unavailable"); return; }
    res.setHeader("Content-Type","application/json");
    res.end(JSON.stringify({choices:[{message:{content:"A local answer."}}],usage:{prompt_tokens:7,completion_tokens:4,total_tokens:11}}));
  });
  server.listen(0,"127.0.0.1");
  await once(server,"listening");
  t.after(()=>server.close());
  const dir=join(env.HOME,".omp","agent");
  mkdirSync(dir,{recursive:true});
  writeFileSync(join(dir,"models.yml"),[
    "providers:","  fixture:","    baseUrl: http://127.0.0.1:"+server.address().port+"/v1",
    "    api: openai-completions","    apiKey: local-dummy-key","    headers:","      X-Local-Test: fixture",
    "    models:","      - id: notes","        name: Notes","",
  ].join("\n"));
  await start(async call=>{
    const chat="/v1/chat/completions",responses="/v1/responses";
    for(const path of [chat,responses]) {
      await call(path,"GET",undefined,405);
      await call(path,"POST",Buffer.from("{"),400);
    }
    const model="fixture/notes",messages=[{role:"user",content:"Read the notes."}];
    const result=await call(chat,"POST",{model,messages,max_tokens:24,temperature:0.2});
    assert.equal(result.choices[0].message.content,"A local answer.");
    assert.equal(result.usage.total_tokens,11);
    remember(result.id,"<chat>");
    const frames=await call(chat,"POST",{model,messages,stream:true});
    assert.equal(frames.length,3);
    assert.equal(frames[0].id,frames[1].id);
    remember(frames[0].id,"<stream>");
    assert.equal(frames[2],"[DONE]");
    const {runs}=await call("/runs?session_name=provider-gateway");
    assert.equal(runs.length,2);
    for(const row of runs) {
      remember(row.id,row.inputs.stream?"<stream-run>":"<chat-run>");
      assert.equal(row.outputs.text,"A local answer.");
    }
    for(const [i,input] of ["String input",[{content:"First"},{role:"assistant",content:"Second"}]].entries()) {
      const response=await call(responses,"POST",{model,input});
      remember(response.id,"<response-"+i+">");
      assert.equal(response.output_text,"A local answer.");
    }
    await call(chat,"POST",{model:"fixture/unavailable",messages},502);
    assert.equal(requests.length,5);
    for(const req of requests) {
      assert.equal(req.method,"POST");
      assert.equal(req.path,"/v1/chat/completions");
      assert.equal(req.auth,"Bearer local-dummy-key");
      assert.equal(req.marker,"fixture");
    }
    records.push(requests);
  });
});

compare("arena routes and independent acceptance",async({start,env,repo,initial,remember,records})=>{
  const root="/api/studio/arena",alias="/api/arena";
  const spec={prompt:"Inspect MCP README",repo_root:repo,candidates:[{harness:"claude",model:"fixture-model"}]};
  await start(async call=>{
    assert.deepEqual(await call(root),{matches:[]});
    await call(alias,"DELETE",undefined,405);
    await call(root+"/missing","GET",undefined,404);
    await call(alias+"/missing/merge","POST",{},409);
    for(const req of [{},{prompt:"Example"},{...spec,candidates:Array(9).fill({})},spec])
      await call(root+"/run","POST",req,400);
  });
  const verifier=join(env.HOME,"verify.cjs");
  writeFileSync(verifier,"require('node:assert/strict').equal(require('node:fs').readFileSync('README.md','utf8').trim(),'Local fixture');\n");
  env.DMB_ARENA_ACCEPTANCE_JSON=JSON.stringify([process.execPath,verifier]);
  let id;
  await start(async call=>{
    const pending=await call(alias+"/run","POST",spec,202);
    id=pending.id;
    remember(id,"<match>");
    assert.equal(pending.status,"running");
    let match;
    const deadline=Date.now()+60000;
    do {
      await delay(150);
      match=await call(root+"/"+id,"GET",undefined,200,{},false);
    } while(match.status==="running"&&Date.now()<deadline);
    records.push(match);
    const [candidate]=match.candidates;
    assert.equal(candidate.base_commit,initial);
    remember(candidate.thread_id,"<thread>");
    remember(candidate.run_id,"<run>");
    remember(candidate.worktree,"<worktree>");
    assert.equal(candidate.answer,"Read complete.\nFirst answer.");
    // A read-only answer has no patch to accept or merge.
    assert.equal(match.status,"error");
    assert.equal(candidate.acceptance_passed,false);
    assert.equal(match.winner_index,-1);
    assert.deepEqual((await call(alias)).matches,[match]);
    const conflict=await call(root+"/"+id+"/merge","POST",{candidate_index:0},409);
    conflict.error=conflict.error.replaceAll(id,"<match>");
  });
  await start(async call=>{
    assert.equal((await call(alias+"/"+id)).status,"error");
  });
});

test("Studio Arena card isolates the latest attempt without deleting history",{skip:referenceOnly},async()=>{
  const context=workspace("arena-attempt-history");
  const {db,env,repo}=context;
  appendFileSync(join(repo,".git","info","exclude"),"\n/.arena-waiting\n/.arena-release\n");
  const verifier=join(env.HOME,"verify.cjs");
  writeFileSync(verifier,"process.exitCode=1;\n");
  env.DMB_ARENA_ACCEPTANCE_JSON=JSON.stringify([process.execPath,verifier]);
  await serve(blood,context,true,async origin=>{
    const call=async(path,method="GET",body,status=200)=>{
      const {status:actual,raw}=await query(origin,path,method,body,{Authorization:"Bearer "+token});
      assert.equal(actual,status,raw.toString());
      return JSON.parse(raw);
    };
    const pending=await call("/api/arena/run","POST",{
      prompt:"Inspect Arena attempt history",repo_root:repo,candidates:[{harness:"claude",model:"fixture-model"}],
    },202);
    const path="/api/studio/arena/"+pending.id;
    let candidate;
    const deadline=Date.now()+15000;
    while(Date.now()<deadline) {
      const match=await call(path);
      [candidate]=match.candidates;
      assert.equal(match.status,"running",JSON.stringify(candidate));
      if(candidate.worktree&&existsSync(join(candidate.worktree,".arena-waiting"))) break;
      await delay(50);
    }
    const {worktree,thread_id:thread}=candidate;
    assert.ok(worktree&&existsSync(join(worktree,".arena-waiting")),"fixture did not reach the blocked turn");
    const sql=new DatabaseSync(db);
    let run;
    try {
      const roots=sql.prepare("SELECT id FROM runs WHERE thread_id=? AND run_type='chain'").all(thread);
      assert.equal(roots.length,1);
      run=roots[0].id;
      const insert=sql.prepare("INSERT INTO gate_verdicts(id,run_id,thread_id,attempt,gate_name,ok,created_at) VALUES (?,?,?,?,?,?,?)");
      insert.run("old",run,thread,1,"stale failure",0,"9999");
      insert.run("pass",run,thread,2,"current pass",1,"0001");
      insert.run("fail",run,thread,2,"current failure",0,"0002");
      insert.run("foreign-thread",run,"other-thread",9,"foreign thread",1,"9999");
      insert.run("foreign-run","other-run",thread,9,"foreign run",1,"9999");
    } finally {
      sql.close();
      writeFileSync(join(worktree,".arena-release"),"");
    }
    const until=Date.now()+15000;
    let match;
    do {
      await delay(50);
      match=await call(path);
    } while(match.status==="running"&&Date.now()<until);
    [candidate]=match.candidates;
    assert.equal(match.status,"error",JSON.stringify(candidate));
    assert.equal(candidate.answer,"Read complete.\nFirst answer.");
    assert.equal(candidate.run_id,run);
    assert.equal(candidate.thread_id,thread);
    assert.equal(candidate.diff_lines,0);
    assert.equal(candidate.acceptance_passed,false);
    assert.equal(candidate.gates_passed,1);
    assert.equal(candidate.gates_total,2);
    assert.deepEqual(candidate.verdicts.map(v=>[v.attempt,v.gate_name,v.ok]),[
      [2,"current failure",false],[2,"current pass",true],
    ]);
    const {verdicts}=await call("/api/studio/gates?thread_id="+thread);
    assert.deepEqual(verdicts.map(v=>v.id).sort(),["fail","foreign-run","old","pass"]);
  });
});
