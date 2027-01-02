// node native/blood/http.test.mjs .scratch/dmb-blood.exe [dmb]
// --reference-only exercises Rust on ephemeral loopback ports.
import assert from "node:assert/strict";
import {spawn,spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {copyFileSync,existsSync,mkdirSync,readFileSync,symlinkSync,unlinkSync,utimesSync,writeFileSync} from "node:fs";
import {DatabaseSync} from "node:sqlite";
import {request} from "node:http";
import {gzipSync} from "node:zlib";
import {basename,delimiter,dirname,join,resolve} from "node:path";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {rust,blood,referenceOnly,workspace,rows,bin} from "./live.test.mjs";

const token = "local-http-fixture-token";
const time = "2025-01-02T03:04:05Z";

// Only this exact child is ever signalled. Keep the handle until its pipes close.
async function serve(exe,context,auth,exercise,bareName=false) {
  const {repo,env,db} = context;
  for (const dir of [".claude/projects",".omp/agent/sessions",".gemini/antigravity-cli/brain"]) {
    assert.equal(existsSync(join(env.HOME,dir)),false);
  }
  if(auth) env.DMB_STUDIO_TOKEN = token;
  if(bareName) env.PATH = dirname(exe)+delimiter+env.PATH;
  const child = spawn(exe,["serve","--addr","127.0.0.1:0","--repo",repo],{
    argv0:bareName ? basename(exe) : exe,cwd:repo,env,windowsHide:true,stdio:["ignore","pipe","pipe"],
  });
  const stopped = new Promise(resolve=>child.once("close",resolve));
  const stop = ()=>{
    if(child.pid && child.exitCode===null && child.signalCode===null) child.kill("SIGKILL");
  };
  process.once("exit",stop);
  let log = "";
  let timer;
  try {
    const origin = await new Promise((resolve,reject)=>{
      timer = setTimeout(()=>reject(new Error("Missing server startup URL\n"+log)),10000);
      child.once("error",reject);
      child.once("close",code=>reject(new Error("Server exited "+code+"\n"+log)));
      for(const stream of [child.stdout,child.stderr]) {
        stream.setEncoding("utf8");
        stream.on("data",chunk=>{
          log += chunk;
          const match = log.match(/listening on (http:\/\/127\.0\.0\.1:[1-9]\d*)\s/);
          if(match) resolve(match[1]);
        });
      }
    });
    clearTimeout(timer);
    assert.ok(existsSync(db),"server did not open fixture DB: "+log);
    return await exercise(origin);
  } finally {
    clearTimeout(timer);
    stop();
    await stopped;
    process.off("exit",stop);
  }
}

function query(origin,path,method,body,headers) {
  const data = Buffer.isBuffer(body) ? body : body===undefined ? undefined : JSON.stringify(body);
  if(data!==undefined) {
    headers["Content-Type"] ??= "application/json";
    if(!headers["Transfer-Encoding"]) headers["Content-Length"] = Buffer.byteLength(data);
  }
  return new Promise((resolve,reject)=>{
    // A synchronous harness turn includes Git checkpointing, as in mcp.test.mjs.
    const signal = AbortSignal.timeout(/\/(?:runs\/(?:wait|stream)|evals\/run)$/.test(path) ? 60000 : 5000);
    const req = request(origin+path,{agent:false,method,headers,signal},res=>{
      const parts = [];
      res.on("data",chunk=>parts.push(chunk));
      res.on("error",reject);
      res.on("end",()=>resolve({status:res.statusCode,headers:res.headers,raw:Buffer.concat(parts)}));
    });
    req.on("error",reject);
    req.end(data);
  });
}

function compare(name,exercise,auth=false) {
  test("Studio HTTP "+name,async()=>{
    async function invoke(exe,label) {
      const context = workspace("http-"+name.split(" ")[0]+"-"+label);
      const {repo,initial} = context;
      return serve(exe,context,auth,async origin=>{
        const ids = new Map([[repo,"<repo>"],[initial,"<head>"],[origin,"<origin>"]]);
        const records = [];
        function remember(id,name) {
          assert.ok(typeof id==="string" && id.length>0);
          if(ids.has(id)) assert.equal(ids.get(id),name);
          ids.set(id,name);
        }
        async function call(path,method="GET",body,status=200,headers={}) {
          const res = await query(origin,path,method,body,{...headers});
          const text = res.raw.toString("utf8");
          assert.equal(res.status,status,[method,path,text.slice(0,900)].join(" "));
          const type = res.headers["content-type"];
          let value;
          if(path==="/" || path==="/index.html") {
            assert.match(type,/^text\/html/);
            assert.match(text,/<title>Deepmode Studio/);
            value = createHash("sha256").update(res.raw).digest("hex");
          } else if(status===204 || (path==="/mcp" && status===202)) {
            assert.equal(text,"");
            value = null;
          } else {
            assert.match(type,/^application\/json/);
            value = JSON.parse(text);
            if(path.split("?")[0]==="/api/studio/sim" && Array.isArray(value.files)) {
              const byName = value.files.toSorted((a,b)=>a.name<b.name?-1:1);
              // The reference returns directory order, which depends on the filesystem.
              if(label==="blood") assert.deepEqual(value.files,byName);
              value.files = byName;
            }
          }
          const cors = {};
          if(headers.Origin) {
            for(const header of ["access-control-allow-origin","access-control-allow-methods","access-control-allow-headers","vary"]) {
              cors[header] = res.headers[header];
            }
            assert.equal(cors["access-control-allow-origin"],origin);
            assert.equal(cors.vary,"Origin");
            assert.match(cors["access-control-allow-methods"],/POST/);
            assert.match(cors["access-control-allow-headers"],/Authorization/);
          }
          records.push({status:res.status,type,cors,value});
          return value;
        }
        await exercise({call,origin,remember,repo,initial,db:context.db});
        return JSON.parse(JSON.stringify(records,(key,value)=>{
          if(["created_at","updated_at","decided_at"].includes(key)) {
            assert.ok(typeof value==="string" && Number.isFinite(Date.parse(value)),key+"="+value);
            return "<timestamp>";
          }
          return ids.get(value) ?? value;
        }));
      });
    }
    const reference = await invoke(rust,"rust");
    if(!referenceOnly) assert.deepEqual(await invoke(blood,"blood"),reference);
  });
}

export {serve,query,token};

function registerHttpTests() {
compare("public aliases, token and same-origin CORS",async({call,origin})=>{
  const health = await call("/health");
  assert.equal(health.ok,true);
  assert.equal(health.status,"ok");
  assert.deepEqual(await call("/ok"),health);
  assert.equal(await call("/"),await call("/index.html"));
  const info = await call("/info");
  assert.equal(info.instance_flags.deepmode_self_hosted,true);
  assert.deepEqual(await call("/api/v1/info"),info);
  assert.deepEqual(await call("/threads","GET",undefined,401),{error:"unauthorized"});
  await call("/threads","OPTIONS",undefined,204,{Origin:origin,"Access-Control-Request-Method":"POST"});
  assert.deepEqual(await call("/threads","GET",undefined,200,{Origin:origin,Authorization:"Bearer "+token}),[]);
  assert.deepEqual(await call("/threads/search","POST",{},200,{Origin:origin,"X-API-Key":token}),[]);
},true);

compare("MCP discovery, chunked calls and notifications",async({call})=>{
  const tools = await call("/mcp");
  assert.equal(tools.protocol,"mcp-streamable-http");
  const init = await call("/mcp","POST",{jsonrpc:"2.0",method:"initialize",id:"é" },200,{"Transfer-Encoding":"chunked"});
  assert.equal(init.id,"é");
  await call("/mcp","POST",{jsonrpc:"2.0",method:"notifications/initialized"},202);
  const response = await call("/mcp","POST",{jsonrpc:"2.0",method:"tools/list",id:2});
  assert.deepEqual(response.result.tools,tools.tools);
  await call("/mcp","POST",{jsonrpc:"2.0",method:"unknown",id:3});
});

test("Studio HTTP bridge discovers local MCP servers and forwards tool calls",async()=>{
  async function exercise(exe,label) {
    const context = workspace("http-bridge-"+label);
    const home = context.env.HOME;
    const script = join(home,"fixture bridge.cjs");
    const secret = "fixture-only-env-value";
    // Only the configured child should receive the synthetic server variable.
    writeFileSync(script,`
      const lines = require("node:readline").createInterface({input:process.stdin});
      let ready = false;
      lines.on("line",line=>{
        const {id,method,params} = JSON.parse(line);
        function send(body) { console.log(JSON.stringify({jsonrpc:"2.0",id,...body})); }
        function fail(message) { send({error:{code:-32602,message}}); }
        if(method==="initialize") {
          if(process.env.DMB_STUDIO_TOKEN || process.env.FIXTURE_LABEL!=="fixture-only-env-value")
            return fail("incorrect child environment");
          if(process.argv[2]==="reject") return fail("fixture refused");
          if(params.clientInfo.name!=="deepmode-studio") return fail("missing client info");
          return send({result:{protocolVersion:params.protocolVersion,capabilities:{tools:{}},
            serverInfo:{name:"fixture",version:"1"}}});
        }
        if(method==="notifications/initialized") { ready = true; return; }
        if(!ready) return fail("notification required");
        if(method==="tools/list") return send({result:{tools:[
          {name:"echo",description:"Local echo",inputSchema:{type:"object",properties:{message:{type:"string"}}}},
          {name:"empty"}
        ]}});
        if(method==="tools/call" && params.name==="echo") return send({result:{
          content:[{type:"text",text:params.arguments.message}],isError:false
        }});
        fail("unknown fixture tool");
      });
    `);
    const local = {command:process.execPath,args:[script],env:{FIXTURE_LABEL:secret}};
    const rejected = {...local,args:[script,"reject"]};
    function configure(relative,mcpServers) {
      const path = join(home,relative);
      mkdirSync(dirname(path),{recursive:true});
      writeFileSync(path,JSON.stringify({mcpServers}));
    }
    configure(".gemini/config/mcp_config.json",{
      fixture:local,"deepmode-studio":local,recursive:{command:join(home,"DMB-STUDIO")},empty:{command:""},
    });
    configure(".omp/agent/mcp.json",{fixture:rejected,refused:rejected});
    configure(".claude.json",{fixture:rejected,secondary:local});
    return serve(exe,context,true,async origin=>{
      async function call(path,body,status=200) {
        const res = await query(origin,"/api/studio/mcp/"+path,body===undefined?"GET":"POST",body,{"X-API-Key":token});
        assert.ok(!res.raw.includes(secret) && !res.raw.includes(token),"bridge exposed a fixture value");
        assert.equal(res.status,status,path+" "+res.raw.toString().slice(0,600));
        return JSON.parse(res.raw);
      }
      const {servers} = await call("servers");
      servers.sort((a,b)=>a.name.localeCompare(b.name));
      assert.deepEqual(servers,[
        {name:"fixture",source:"agy",command:process.execPath,args:[script]},
        {name:"refused",source:"omp",command:process.execPath,args:[script,"reject"]},
        {name:"secondary",source:"claude",command:process.execPath,args:[script]},
      ]);
      assert.deepEqual(await call("tools",undefined,400),{error:"server query param required"});
      const missing = {error:'mcp server "missing" not configured'};
      assert.deepEqual(await call("tools?server=missing",undefined,502),missing);
      assert.deepEqual(await call("call",undefined,405),{error:"POST required"});
      assert.deepEqual(await call("call",{server:"fixture"},400),{error:"server and tool required"});
      assert.deepEqual(await call("call",{server:"missing",tool:"echo"},502),missing);
      assert.deepEqual(await call("tools?server=refused",undefined,502),{error:"mcp refused initialize error: fixture refused"});
      const tools = await call("tools?server=fixture");
      assert.deepEqual(tools,{server:"fixture",tools:[
        {server:"fixture",name:"echo",full_name:"mcp__fixture__echo",description:"Local echo",
          input_schema:{type:"object",properties:{message:{type:"string"}}}},
        {server:"fixture",name:"empty",full_name:"mcp__fixture__empty",input_schema:{type:"object",properties:{}}},
      ]});
      const message = "Synthetic echo\nsecond line";
      const result = await call("call",{server:"fixture",tool:"echo",arguments:{message}});
      assert.equal(result.ok,true);
      assert.deepEqual(JSON.parse(result.output),{content:[{type:"text",text:message}],isError:false});
      assert.deepEqual(await call("call",{server:"fixture",tool:"unknown"},502),{error:"mcp fixture error: unknown fixture tool"});
      return {tools,result};
    });
  }
  const expected = await exercise(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await exercise(blood,"blood"),expected);
});

test("Studio HTTP reuses the bound server and keeps prompts inside the repository",async()=>{
  async function boundaries(exe,label) {
    const context = workspace("http-bounds-"+label);
    const {repo,env} = context;
    const other = join(env.HOME,"other");
    mkdirSync(other);
    writeFileSync(join(other,"SKILL.md"),"outside fixture");
    const skills = join(repo,".agents","skills");
    mkdirSync(skills,{recursive:true});
    const link = join(skills,"linked");
    symlinkSync(other,link,process.platform==="win32"?"junction":"dir");
    return serve(exe,context,true,async origin=>{
      const active = spawnSync(exe,["serve","--if-not-running","--addr",new URL(origin).host],{
        cwd:repo,env,windowsHide:true,timeout:5000,encoding:"utf8",
      });
      assert.ifError(active.error);
      assert.equal(active.status,0,active.stderr);
      assert.equal(active.stdout,"");
      const headers = {"X-API-Key":token};
      const list = await query(origin,"/prompts","GET",undefined,headers);
      assert.deepEqual(JSON.parse(list.raw).prompts,[]);
      for(const path of [".agents/skills/linked/SKILL.md","../other/SKILL.md"]) {
        const denied = await query(origin,"/prompts","POST",{path},{...headers});
        assert.equal(denied.status,403);
        assert.ok(!denied.raw.toString().includes("outside fixture"));
      }
    }).finally(()=>unlinkSync(link));
  }
  await boundaries(rust,"rust");
  if(!referenceOnly) await boundaries(blood,"blood");
});

test("Studio HTTP analytics reports the latest quota window and model speed",async()=>{
  async function analytics(exe,label) {
    const context = workspace("http-analytics-"+label);
    const dir = join(context.env.HOME,".omp","agent");
    mkdirSync(dir,{recursive:true});
    const db = new DatabaseSync(join(dir,"agent.db"));
    try {
      db.exec(`
        CREATE TABLE model_perf(model_key,samples,output_tokens,gen_ms,ttft_samples,ttft_ms);
        INSERT INTO model_perf VALUES ('example',2,100,2000,2,300);
        CREATE TABLE usage_history(id,provider,account_key,limit_id,email,label,window_label,used_fraction,status,resets_at,recorded_at);
        INSERT INTO usage_history VALUES
          (1,'example','a',1,NULL,'early',NULL,0.1,NULL,0,1699999999),
          (2,'example','a',1,NULL,'latest',NULL,0.5,'ok',1700000000900,1700000000);
      `);
    } finally { db.close(); }
    return serve(exe,context,true,async origin=>{
      const headers = {"X-API-Key":token};
      const first = await query(origin,"/api/analytics","GET",undefined,headers);
      const second = await query(origin,"/api/studio/analytics","GET",undefined,headers);
      assert.equal(first.status,200);
      assert.equal(second.status,200);
      const data = JSON.parse(first.raw);
      assert.deepEqual(data,JSON.parse(second.raw));
      assert.equal(data.model_perf[0].tok_per_sec,50);
      assert.equal(data.model_perf[0].avg_ttft_ms,150);
      assert.deepEqual(data.quota_windows.map(r=>r.label),["latest"]);
      assert.equal(data.quota_windows[0].resets_at,"2023-11-14T22:13:20Z");
      return data;
    });
  }
  const expected = await analytics(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await analytics(blood,"blood"),expected);
});

test("Studio HTTP waits for a local thread turn and persists the answer",async()=>{
  async function turn(exe,label) {
    const context = workspace("http-wait-"+label);
    return serve(exe,context,true,async origin=>{
      async function post(path,body,status=200) {
        const res = await query(origin,path,"POST",body,{"X-API-Key":token});
        assert.equal(res.status,status,res.raw.toString().slice(0,600));
        return JSON.parse(res.raw);
      }
      const missing = await post("/threads/missing/runs/wait",{},500);
      const thread = await post("/threads",{repo_root:context.repo,sandbox_tier:"local",harness:"claude"});
      const path = "/threads/"+thread.thread_id+"/runs";
      const run = await post(path+"/wait",{
        input:{messages:[{content:"Inspect MCP README"}]},
        config:{configurable:{harness:"claude",model:"fixture-model"}},
      });
      assert.equal(run.thread_id,thread.thread_id);
      assert.equal(run.status,"success");
      assert.equal(run.outputs.answer,"Read complete.\nFirst answer.");
      const list = await query(origin,path,"GET",undefined,{"X-API-Key":token});
      assert.equal(list.status,200);
      const [saved] = JSON.parse(list.raw);
      assert.equal(saved.id,run.id);
      assert.equal(saved.outputs.answer,run.outputs.answer);
      return {missing,inputs:run.inputs,answer:run.outputs.answer,status:run.status,model:run.model};
    });
  }
  const expected = await turn(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await turn(blood,"blood"),expected);
});

test("Studio HTTP deletion removes its clean Git worktree and preserves the source",async()=>{
  async function exercise(exe,label) {
    const context = workspace("http-delete-"+label);
    return serve(exe,context,true,async origin=>{
      const headers = {"X-API-Key":token};
      const created = await query(origin,"/threads","POST",{
        repo_root:context.repo,sandbox_tier:"worktree",harness:"claude",
      },{...headers});
      assert.equal(created.status,200,created.raw.toString());
      const {thread_id,worktree_path,base_commit} = JSON.parse(created.raw);
      assert.equal(base_commit,context.initial);
      assert.notEqual(worktree_path,context.repo);
      assert.ok(existsSync(join(worktree_path,"README.md")));
      const deleted = await query(origin,"/threads/"+thread_id,"DELETE",undefined,headers);
      assert.equal(deleted.status,200);
      assert.deepEqual(JSON.parse(deleted.raw),{deleted:thread_id});
      assert.equal(existsSync(worktree_path),false);
      assert.ok(existsSync(join(context.repo,"README.md")));
    });
  }
  await exercise(rust,"rust");
  if(!referenceOnly) await exercise(blood,"blood");
});

compare("sandboxes manage local and worktree lifecycles through both aliases",async({call,repo,initial,remember})=>{
  const alias = "/api/sandbox", boxes = "/api/v2/sandboxes/boxes";
  const echo = {command:"echo sandbox-fixture",timeout:5};
  const missing = {error:"sandbox not found"};
  assert.deepEqual(await call(alias),{sandboxes:[]});
  assert.deepEqual(await call(boxes,"PUT",{},405),{error:"GET or POST required"});
  assert.deepEqual(await call(boxes+"/missing","GET",undefined,404),missing);
  assert.deepEqual(await call(boxes+"/missing","POST",{},405),{error:"GET or DELETE required"});
  assert.deepEqual(await call(boxes+"/missing/execute","POST",echo,400),{error:'sandbox "missing" not found'});
  assert.deepEqual(await call(alias,"POST",{name:"bad name",tier:"local"},400),{error:'invalid sandbox name "bad name"'});
  assert.deepEqual(await call(boxes,"POST",{name:"fixture",tier:"invalid"},400),{error:'unsupported sandbox tier "invalid"'});
  assert.deepEqual(await call(boxes),{sandboxes:[]});
  // Restrict the disposable PATH to the fixture, Git and the shell's echo builtin.
  const shell = join(bin,"sh");
  if(process.platform!=="win32") symlinkSync("/bin/sh",shell);
  try {
    for(const tier of ["local","worktree"]) {
      const name = "test-"+tier;
      const creation = tier==="local" ? alias : boxes;
      const alternate = tier==="local" ? boxes : alias;
      const route = boxes+"/"+name;
      const spec = {name,tier,repo_root:repo};
      const box = await call(creation,"POST",spec,201);
      remember(box.id,"<"+tier+"-id>");
      assert.equal(box.name,name);
      assert.equal(box.tier,tier);
      assert.equal(box.repo_root,repo);
      assert.equal(box.base_commit,initial);
      assert.equal(box.status,"running");
      if(tier==="local") assert.equal(box.root_path,repo);
      else {
        assert.equal(box.root_path,join(dirname(repo),"worktrees",name));
        remember(box.root_path,"<worktree>");
        assert.equal(readFileSync(join(box.root_path,"README.md"),"utf8").trim(),"Local fixture");
      }
      assert.deepEqual(await call(alternate,"POST",spec,201),box);
      const changed = {...spec,tier:tier==="local" ? "worktree" : "local"};
      assert.deepEqual(await call(creation,"POST",changed,400),{
        error:'sandbox "'+name+'" already exists with different configuration',
      });
      assert.deepEqual(await call(alternate),{sandboxes:[box]});
      assert.deepEqual(await call(route),box);
      const result = await call(route+"/execute","POST",echo);
      assert.equal(result.exit_code,0,result.stderr);
      assert.equal(result.success,true);
      assert.equal(result.stdout.trim(),"sandbox-fixture");
      assert.deepEqual(await call(route,"DELETE"),{deleted:name});
      assert.deepEqual(await call(route,"GET",undefined,404),missing);
      assert.deepEqual(await call(creation),{sandboxes:[]});
      assert.equal(existsSync(box.root_path),tier==="local");
      assert.ok(existsSync(join(repo,"README.md")));
    }
  } finally {
    if(process.platform!=="win32") unlinkSync(shell);
  }
  const thread = await call("/threads","POST",{repo_root:repo,sandbox_tier:"local",harness:"claude"});
  const name = "th-"+thread.thread_id.slice(0,8);
  const registered = await call(boxes+"/"+name);
  remember(thread.thread_id,"<thread>");
  remember(registered.id,"<thread-box>");
  remember(name,"<thread-name>");
  assert.equal(registered.thread_id,thread.thread_id);
  assert.equal(registered.name,name);
  assert.equal(registered.tier,"local");
  assert.equal(registered.root_path,repo);
  assert.deepEqual(await call(alias),{sandboxes:[registered]});
  assert.deepEqual(await call("/threads/"+thread.thread_id,"DELETE"),{deleted:thread.thread_id});
  assert.deepEqual(await call(boxes+"/"+name,"GET",undefined,404),missing);
  assert.deepEqual(await call(boxes),{sandboxes:[]});
  assert.ok(existsSync(join(repo,"README.md")));
});

test("Studio HTTP concurrent health request during a partial upload",async()=>{
  async function concurrent(exe,label) {
    const context = workspace("http-concurrent-"+label);
    await serve(exe,context,true,async origin=>{
      const body = JSON.stringify({method:"ping",id:1,jsonrpc:"2.0"});
      const headers = {"X-API-Key":token,"Content-Type":"application/json","Content-Length":Buffer.byteLength(body),"Expect":"100-continue"};
      const upload = request(origin+"/mcp",{method:"POST",agent:false,headers,signal:AbortSignal.timeout(10000)});
      try {
        await new Promise((resolve,reject)=>{
          upload.once("error",reject);
          upload.once("close",()=>reject(new Error("upload closed before 100 Continue")));
          upload.once("continue",resolve);
          upload.flushHeaders();
        });
        upload.write("{");
        const health = await query(origin,"/health","GET",undefined,{});
        assert.equal(health.status,200);
        assert.equal(JSON.parse(health.raw).ok,true);
        const status = await new Promise((resolve,reject)=>{
          upload.once("error",reject);
          upload.once("response",res=>{
            res.on("error",reject);
            res.on("end",()=>resolve(res.statusCode));
            res.resume();
          });
          upload.end(body.slice(1));
        });
        assert.equal(status,200);
      } finally { upload.destroy(); }
    });
  }
  await concurrent(rust,"rust");
  if(!referenceOnly) await concurrent(blood,"blood");
});

function sseFrame(frame) {
  const lines = frame.split("\n").filter(line=>line && !line.startsWith(":"));
  if(!lines.length) return null;
  const event = lines.find(line=>line.startsWith("event:"))?.slice(6).trim();
  const data = lines.filter(line=>line.startsWith("data:")).map(line=>line.slice(5)).join("\n");
  return {event,data:JSON.parse(data)};
}

function assertTurnEvents(events) {
  assert.deepEqual(events.map(e=>e.event),["metadata",...Array(6).fill("updates"),"gate","values","end"]);
  const metadata = events[0].data;
  const end = events.at(-1).data;
  assert.match(metadata.run_id,/^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/i);
  assert.equal(end.run_id,metadata.run_id);
  metadata.run_id = end.run_id = "<run>";
  const updates = events.slice(1,7).map(e=>{
    assert.ok(Number.isFinite(Date.parse(e.data.timestamp)),JSON.stringify(e.data));
    e.data.timestamp = "<timestamp>";
    return e.data;
  });
  assert.deepEqual(metadata,{harness:"claude",model:"fixture-model",run_id:"<run>"});
  assert.deepEqual(updates.map(e=>e.kind),["session","tool_call","text","usage","tool_result","text"]);
  assert.equal(updates[0].session_id,"fixture-session");
  assert.deepEqual(updates[1].tool_input,{file_path:"README.md"});
  assert.equal(updates[2].text,"Read complete.");
  assert.equal(updates[3].tokens_in,17);
  assert.equal(updates[3].tokens_out,5);
  assert.equal(updates[4].text,"internal tool result");
  assert.equal(updates[5].text,"First answer.");
  assert.deepEqual(JSON.parse(updates[5].raw),{type:"result",result:"First answer."});
  assert.equal(events[7].data.action,"allow");
  assert.equal(events[7].data.skipped,true);
  assert.deepEqual(events[8].data.messages,[
    {role:"user",type:"human",content:"Inspect MCP README"},
    {role:"assistant",type:"ai",content:"Read complete.\nFirst answer."},
  ]);
  assert.deepEqual(end,{run_id:"<run>",status:"success"});
}

test("Studio HTTP global events wrap a live local turn in authenticated SSE envelopes",async()=>{
  async function exercise(exe,label) {
    const context = workspace("http-events-"+label);
    return serve(exe,context,true,async origin=>{
      const path = "/api/studio/events";
      const denied = await query(origin,path,"GET",undefined,{});
      assert.equal(denied.status,401);
      assert.deepEqual(JSON.parse(denied.raw),{error:"unauthorized"});
      const headers = {"X-API-Key":token};
      const created = await query(origin,"/threads","POST",{
        repo_root:context.repo,sandbox_tier:"local",harness:"claude",
      },{...headers});
      assert.equal(created.status,200);
      const {thread_id} = JSON.parse(created.raw);
      const subscriber = new AbortController();
      const signal = AbortSignal.any([subscriber.signal,AbortSignal.timeout(60000)]);
      try {
        const stream = await fetch(origin+path,{headers:{...headers,Accept:"text/event-stream"},signal});
        assert.equal(stream.status,200);
        assert.match(stream.headers.get("content-type"),/^text\/event-stream\b/);
        async function receive() {
          const envelopes = [];
          let buffer = "";
          for await(const chunk of stream.body.pipeThrough(new TextDecoderStream())) {
            const frames = (buffer+chunk).replaceAll("\r\n","\n").split("\n\n");
            buffer = frames.pop();
            for(const frame of frames) {
              const parsed = sseFrame(frame);
              if(!parsed) continue;
              assert.equal(parsed.event,parsed.data.event);
              envelopes.push(parsed.data);
              if(parsed.event==="end") return envelopes;
              assert.notEqual(parsed.event,"error",frame);
            }
          }
          assert.fail("global event stream closed before end");
        }
        const [events,res] = await Promise.all([
          receive(),
          query(origin,"/threads/"+thread_id+"/runs/wait","POST",{
            prompt:"Inspect MCP README",harness:"claude",model:"fixture-model",
          },headers),
        ]);
        assert.equal(res.status,200,res.raw.toString().slice(0,600));
        const run = JSON.parse(res.raw);
        assert.equal(run.status,"success");
        assert.equal(run.thread_id,thread_id);
        assert.equal(run.outputs.answer,"Read complete.\nFirst answer.");
        for(const envelope of events) {
          assert.equal(envelope.thread_id,thread_id);
          assert.equal(envelope.run_id,run.id);
          assert.ok(Number.isFinite(Date.parse(envelope.timestamp)));
          envelope.thread_id = "<thread>";
          envelope.run_id = "<run>";
          envelope.timestamp = "<timestamp>";
        }
        assert.equal(events[0].data.run_id,run.id);
        assertTurnEvents(events);
        return events;
      } finally {
        subscriber.abort();
      }
    });
  }
  const expected = await exercise(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await exercise(blood,"blood"),expected);
});

test("Studio HTTP SSE streams a local thread turn",async()=>{
  async function stream(exe,label) {
    const context = workspace("http-stream-"+label);
    return serve(exe,context,true,async origin=>{
      const created = await query(origin,"/threads","POST",{
        repo_root:context.repo,sandbox_tier:"local",harness:"claude",
      },{"X-API-Key":token});
      assert.equal(created.status,200);
      const {thread_id} = JSON.parse(created.raw);
      const res = await query(origin,"/threads/"+thread_id+"/runs/stream","POST",{
        prompt:"Inspect MCP README",harness:"claude",model:"fixture-model",
      },{"X-API-Key":token,Accept:"text/event-stream"});
      assert.equal(res.status,200,res.raw.toString().slice(0,600));
      assert.match(res.headers["content-type"],/^text\/event-stream\b/);
      const text = res.raw.toString("utf8").replaceAll("\r\n","\n");
      assert.ok(text.endsWith("\n\n"),"unterminated SSE frame");
      const events = text.split("\n\n").map(sseFrame).filter(Boolean);
      assertTurnEvents(events);
      return events;
    });
  }
  const expected = await stream(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await stream(blood,"blood"),expected);
});

test("Studio HTTP streaming cancellation receives metadata before the harness returns",async()=>{
  async function exercise(exe,label) {
    const context = workspace("http-stream-cancel-"+label);
    writeFileSync(join(context.repo,".http-wait-enabled"),"");
    return serve(exe,context,true,async origin=>{
      async function call(path,body) {
        const res = await query(origin,path,body ? "POST" : "GET",body,{"X-API-Key":token});
        assert.equal(res.status,200,res.raw.toString().slice(0,600));
        return JSON.parse(res.raw);
      }
      const thread = await call("/threads",{repo_root:context.repo,sandbox_tier:"local",harness:"claude"});
      const path = "/threads/"+thread.thread_id+"/runs";
      const res = await fetch(origin+path+"/stream",{
        method:"POST",headers:{"X-API-Key":token,"Content-Type":"application/json"},
        body:JSON.stringify({prompt:"Wait for HTTP cancellation",harness:"claude",model:"fixture-model"}),
        signal:AbortSignal.timeout(12000),
      });
      assert.equal(res.status,200);
      let text = "";
      let id;
      for await(const chunk of res.body.pipeThrough(new TextDecoderStream())) {
        text += chunk;
        if(id || !text.includes("\n\n")) continue;
        const data = text.split("\n").find(line=>line.startsWith("data:"));
        id = JSON.parse(data.slice(5)).run_id;
        assert.ok(id);
        const until = Date.now()+5000;
        while(!existsSync(join(context.repo,".http-waiting")) && Date.now()<until) {
          await new Promise(resolve=>setTimeout(resolve,30));
        }
        assert.ok(existsSync(join(context.repo,".http-waiting")));
        const [active] = await call(path);
        assert.equal(active.id,id);
        assert.equal(active.status,"running");
        assert.deepEqual(await call(path+"/"+id+"/cancel",{}),{run_id:id,cancelled:true});
      }
      assert.ok(id);
      assert.match(text,/event: ?error/);
      const [saved] = await call(path);
      assert.equal(saved.status,"error");
      assert.equal(saved.error,"run cancelled");
      return saved.error;
    },label==="blood");
  }
  const expected = await exercise(rust,"rust");
  if(!referenceOnly) assert.equal(await exercise(blood,"blood"),expected);
});

test("Studio HTTP async runs persist the accepted ID and support live cancellation",async()=>{
  async function exercise(exe,label) {
    const context = workspace("http-async-"+label);
    return serve(exe,context,true,async origin=>{
      async function call(path,method="GET",body,status=200) {
        const res = await query(origin,path,method,body,{"X-API-Key":token});
        assert.equal(res.status,status,path+" "+res.raw.toString().slice(0,600));
        return JSON.parse(res.raw);
      }
      async function start(prompt) {
        const thread = await call("/threads","POST",{
          repo_root:context.repo,sandbox_tier:"local",harness:"claude",
        });
        const path = "/threads/"+thread.thread_id;
        const pending = await call(path+"/runs","POST",{prompt,harness:"claude",model:"fixture-model"},202);
        assert.equal(pending.thread_id,thread.thread_id);
        assert.equal(pending.status,"pending");
        assert.ok(pending.run_id && Number.isFinite(Date.parse(pending.created_at)));
        return {path,id:pending.run_id,thread:thread.thread_id};
      }
      async function poll(turn,status,limit,ready=()=>true) {
        const deadline = Date.now()+limit;
        let run;
        do {
          // The background task may not have inserted the root when 202 arrives.
          [run] = await call(turn.path+"/runs");
          if(run) {
            assert.equal(run.id,turn.id);
            assert.equal(run.thread_id,turn.thread);
            if(run.status===status) {
              if(await ready()) return run;
            } else assert.equal(run.status,"running",JSON.stringify(run));
          }
          await new Promise(resolve=>setTimeout(resolve,50));
        } while(Date.now()<deadline);
        assert.fail("Timed out polling "+turn.id+" "+JSON.stringify(run));
      }
      const first = await start("Inspect MCP README");
      const success = await poll(first,"success",30000);
      assert.equal(success.outputs.answer,"Read complete.\nFirst answer.");
      const {run} = await call("/runs/"+first.id);
      assert.equal(run.id,first.id);
      assert.equal(run.outputs.answer,success.outputs.answer);

      writeFileSync(join(context.repo,".http-wait-enabled"),"");
      const second = await start("Wait for HTTP cancellation");
      assert.notEqual(first.thread,second.thread);
      assert.notEqual(first.id,second.id);
      await poll(second,"running",10000,()=>existsSync(join(context.repo,".http-waiting")));
      assert.equal((await call("/health")).ok,true);
      assert.equal((await call(second.path)).status,"busy");
      const cancel = second.path+"/runs/"+second.id+"/cancel";
      assert.deepEqual(await call(cancel,"POST"),{run_id:second.id,cancelled:true});
      // Rust writes the run and idle thread in separate transactions.
      const stopped = await poll(second,"error",5000,async()=>(await call(second.path)).status==="idle");
      assert.equal(stopped.error,"run cancelled");
      return [success,stopped].map(({inputs,status,model,harness,error,outputs})=>({
        inputs,status,model,harness,error,answer:outputs?.answer,
      }));
    });
  }
  const expected = await exercise(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await exercise(blood,"blood"),expected);
});

compare("prompts discovery, limits and persisted snapshots",async({call,repo})=>{
  const content = "a".repeat(399)+"é with more text";
  writeFileSync(join(repo,"AGENTS.md"),content);
  const dir = join(repo,"plugins","sample","skills","test");
  mkdirSync(dir,{recursive:true});
  writeFileSync(join(dir,"SKILL.md"),"A skill");
  const list = await call("/prompts");
  assert.deepEqual(list,await call("/api/studio/prompts"));
  assert.deepEqual(list.prompts.map(x=>x.path),["AGENTS.md","plugins/sample/skills/test/SKILL.md"]);
  const hash = createHash("sha256").update(content).digest("hex").slice(0,16);
  assert.equal(list.prompts[0].sha256,hash);
  assert.equal(list.prompts[0].preview,"a".repeat(399)+"\n...");
  const saved = await call("/prompts","POST",{path:"AGENTS.md",note:"baseline"});
  assert.deepEqual(saved,{ok:true,path:"AGENTS.md",sha256:hash});
  const entry = await call("/store/items?namespace=prompt_snapshots&key=AGENTS.md%40"+hash);
  assert.equal(entry.value.content,content);
  assert.equal(entry.value.note,"baseline");
  await call("/api/studio/prompts","POST",{path:"image.png"},403);
  await call("/prompts","POST",{},400);
  writeFileSync(join(repo,"huge.md"),Buffer.alloc(1048577));
  await call("/prompts","POST",{path:"huge.md"},413);
});

compare("multipart compressed trace ingestion",async({call})=>{
  const part = '--trace\r\nContent-Disposition: form-data; name="post.example-part"\r\n\r\n'+
    JSON.stringify({name:"example",start_time:time,inputs:{message:"hello"}})+'\r\n--trace--\r\n';
  const accepted = await call("/api/v1/runs/multipart","POST",gzipSync(part),202,{
    "Content-Type":"multipart/form-data; boundary=trace","Content-Encoding":"gzip",
  });
  assert.equal(accepted.accepted,1);
  const run = await call("/runs/example-part");
  assert.equal(run.run.inputs.message,"hello");
});

compare("threads create, read, copy and delete",async({call,repo,initial,remember})=>{
  assert.deepEqual(await call("/threads"),[]);
  const thread = await call("/threads","POST",{
    repo_root:repo,sandbox_tier:"local",harness:"claude",model:"fixture",metadata:{purpose:"HTTP test"},
  });
  const id = thread.thread_id;
  remember(id,"<thread>");
  assert.equal(thread.status,"idle");
  assert.equal(thread.repo_root,repo);
  assert.equal(thread.base_commit,initial);
  assert.deepEqual(await call("/threads/"+id),thread);
  assert.deepEqual(await call("/threads/search","POST",{}),[thread]);
  const state = await call("/threads/"+id+"/state");
  assert.deepEqual(state.checkpoint,{thread_id:id,checkpoint_id:""});
  assert.deepEqual(state.values,thread.values);
  assert.deepEqual(state.metadata,thread.metadata);
  assert.deepEqual(await call("/threads/"+id+"/history"),[]);
  assert.deepEqual(await call("/threads/"+id+"/runs"),[]);
  const child = await call("/threads/"+id+"/copy","POST",{model:"copy"});
  remember(child.thread_id,"<copy>");
  assert.equal(child.metadata.forked_from_thread,id);
  assert.equal(child.model,"copy");
  assert.deepEqual(child.values,thread.values);
  for(const tid of [child.thread_id,id]) {
    assert.deepEqual(await call("/threads/"+tid,"DELETE"),{deleted:tid});
    assert.deepEqual(await call("/threads/"+tid,"GET",undefined,404),{error:"thread not found"});
  }
  assert.deepEqual(await call("/threads"),[]);
});

test("Studio HTTP ingestion imports recent synthetic CLI transcripts and excludes stale files",async()=>{
  const now = Math.floor(Date.now()/1000);
  async function ingest(exe,label) {
    const context = workspace("http-ingest-"+label);
    return serve(exe,context,true,async origin=>{
      async function runs() {
        const res = await query(origin,"/runs?session_name=cli-sessions","GET",undefined,{"X-API-Key":token});
        assert.equal(res.status,200);
        return JSON.parse(res.raw).runs;
      }
      assert.deepEqual(await runs(),[]);
      // Only generate files under the isolated HOME after Studio starts.
      function transcript(harness,relative,lines,age,prompt) {
        const path = join(context.env.HOME,relative);
        mkdirSync(dirname(path),{recursive:true});
        const data = lines.map(row=>typeof row==="string" ? row : JSON.stringify(row)).join("\n")+"\n";
        writeFileSync(path,data,{flag:"wx"});
        const mtime = now-age*3600;
        utimesSync(path,mtime,mtime);
        const id = "cli-"+createHash("sha256").update(harness+":"+path).digest("hex").slice(0,16);
        return {id,mtime,inputs:{source_file:basename(path),prompt,events:lines.length},
          outputs:{size_bytes:Buffer.byteLength(data),events:lines.length}};
      }
      transcript("claude",".claude/projects/test-project/stale.jsonl",[{prompt:"Older than 72 hours"}],73);
      const fixtures = {
        agy:transcript("agy",".gemini/antigravity-cli/brain/sample/.system_generated/logs/transcript.jsonl",
          ["malformed",{prompt:"  Inspect local files  ",text:"Lower priority"}],71,"Inspect local files"),
        claude:transcript("claude",".claude/projects/test-project/session.jsonl",
          [{prompt:"tiny",content:"Check the README"},{text:"Next message"}],1,"Check the README"),
        omp:transcript("omp",".omp/agent/sessions/sample.jsonl",
          [{user_input:"Summarize changes"},{text:"Done."}],0,"Summarize changes"),
      };
      // The watcher scans at startup and then every 45 seconds.
      await new Promise(resolve=>setTimeout(resolve,45000));
      const deadline = Date.now()+10000;
      let records = await runs();
      while(records.length<3 && Date.now()<deadline) {
        await new Promise(resolve=>setTimeout(resolve,250));
        records = await runs();
      }
      assert.deepEqual(records.map(r=>r.harness).sort(),Object.keys(fixtures));
      return records.map(run=>{
        const fixture = fixtures[run.harness];
        assert.equal(run.id,fixture.id);
        assert.equal(run.trace_id,fixture.id);
        assert.equal(run.session_name,"cli-sessions");
        assert.equal(run.status,"success");
        assert.deepEqual(run.tags,["auto-ingested",run.harness]);
        assert.deepEqual(run.inputs,fixture.inputs);
        assert.deepEqual(run.outputs,fixture.outputs);
        assert.equal(Date.parse(run.start_time),fixture.mtime*1000);
        assert.equal(run.end_time,run.start_time);
        // The deterministic ID incorporates each server's unique home path.
        return {...run,id:"<id>",trace_id:"<id>"};
      });
    });
  }
  const reference = ingest(rust,"rust");
  if(referenceOnly) return await reference;
  const [expected,actual] = await Promise.all([reference,ingest(blood,"blood")]);
  assert.deepEqual(actual,expected);
});

test("Studio HTTP scheduler creates a cron thread and records the completed turn",async()=>{
  async function scheduled(exe,label) {
    const context = workspace("http-scheduler-"+label);
    return serve(exe,context,true,async origin=>{
      async function call(path,body) {
        const res = await query(origin,path,body ? "POST" : "GET",body,{"X-API-Key":token});
        assert.equal(res.status,200,res.raw.toString().slice(0,600));
        return JSON.parse(res.raw);
      }
      assert.deepEqual(await call("/threads"),[]);
      const payload = {prompt:"Inspect MCP README",model:"fixture-model"};
      const cron = await call("/crons",{
        cron_id:"fixture-live",name:"scheduled inspection",schedule:"* * * * *",
        harness:"claude",payload,created_at:time,
      });
      assert.equal(cron.enabled,true);
      assert.equal(cron.thread_id,undefined);
      assert.equal(cron.last_run_at,undefined);
      // The real scheduler first ticks 30 seconds after startup.
      const deadline = Date.now()+55000;
      await new Promise(resolve=>setTimeout(resolve,25000));
      let saved;
      do {
        [saved] = await call("/crons");
        if(saved?.last_run_at) break;
        await new Promise(resolve=>setTimeout(resolve,500));
      } while(Date.now()<deadline);
      assert.ok(Number.isFinite(Date.parse(saved?.last_run_at)),JSON.stringify(saved));
      assert.deepEqual(saved,{...cron,last_run_at:saved.last_run_at});
      const threads = await call("/threads");
      assert.equal(threads.length,1);
      const [thread] = threads;
      assert.ok(thread.thread_id);
      assert.equal(thread.metadata.source,"cron");
      assert.equal(thread.repo_root,context.repo);
      const runs = await call("/threads/"+thread.thread_id+"/runs");
      assert.equal(runs.length,1);
      const [run] = runs;
      assert.equal(run.thread_id,thread.thread_id);
      assert.equal(run.status,"success",JSON.stringify(run));
      assert.equal(run.outputs.answer,"Read complete.\nFirst answer.");
      assert.equal(thread.status,"idle");
      assert.equal(thread.values.messages.at(-1).content,run.outputs.answer);
      assert.equal(run.inputs.prompt,payload.prompt);
      assert.equal(run.model,payload.model);
      return {cron,metadata:thread.metadata,values:thread.values,assistant:thread.assistant_id,
        harness:run.harness,inputs:run.inputs,answer:run.outputs.answer};
    });
  }
  const reference = scheduled(rust,"rust");
  if(referenceOnly) return await reference;
  const [expected,actual] = await Promise.all([reference,scheduled(blood,"blood")]);
  assert.deepEqual(actual,expected);
});

compare("actions preserve rule metadata and ledger history",async({call,repo,remember})=>{
  const route = "/api/studio/rules/decide";
  const path = join(repo,".deepmodebot","rules","ledger.json");
  remember(path,"<ledger>");
  assert.deepEqual(await call(route,"GET",undefined,405),{error:"POST required"});
  for(const rule_id of [""," ","bad..id","bad\nid"]) {
    assert.deepEqual(await call(route,"POST",{rule_id,decision:"approved"},400),{
      error:"valid rule_id and decision required",
    });
  }
  assert.deepEqual(await call(route,"POST",{rule_id:"fixture",decision:"pending"},400),{
    error:"decision must be approved or rejected",
  });
  assert.equal(existsSync(path),false);
  async function decide(rule_id,decision,note="") {
    assert.deepEqual(await call(route,"POST",{repo,rule_id,decision,note}),{ok:true,rule_id,decision});
    const ledger = JSON.parse(readFileSync(path));
    assert.deepEqual(await call("/api/rules"),{exists:true,path,ledger});
    const entry = ledger.entries[rule_id];
    assert.equal(entry.status,decision);
    assert.equal(entry.decided_via,"deepmode-studio");
    assert.ok(Number.isFinite(Date.parse(entry.decided_at)));
    return ledger;
  }
  const first = await decide("fixture","approved","initial review");
  assert.equal(first.schema_version,1);
  assert.deepEqual(first.history,[]);
  assert.equal(first.entries.fixture.id,"fixture");
  assert.equal(first.entries.fixture.note,"initial review");
  first.history.push({id:"earlier",action:"created"});
  first.entries.other = {id:"other",status:"pending"};
  first.entries.fixture.evidence = ["local"];
  first.description = "retained";
  writeFileSync(path,JSON.stringify(first));
  const next = await decide("fixture","rejected");
  assert.deepEqual(next,{...first,entries:{...first.entries,fixture:{
    ...first.entries.fixture,status:"rejected",decided_at:next.entries.fixture.decided_at,
  }}});
  const amended = await decide("fixture","approved","second review");
  assert.equal(amended.entries.fixture.note,"second review");
  assert.deepEqual(amended.history,first.history);
  writeFileSync(path,"not JSON");
  const repaired = await decide("fresh","approved");
  assert.deepEqual(Object.keys(repaired.entries),["fresh"]);
  assert.deepEqual(repaired.history,[]);
});

test("Studio HTTP actions queue steering behind a live run and cancel it",async()=>{
  // The fixture markers dirty the checkout. Both servers must run the real
  // verification gate, installed next to each executable outside fixture PATH.
  const gate = process.platform==="win32" ? "dmb-gate.exe" : "dmb-gate";
  if(!referenceOnly) copyFileSync(join(dirname(rust),gate),join(dirname(blood),gate));
  async function exercise(exe,label) {
    const context = workspace("http-steering-"+label);
    writeFileSync(join(context.repo,".http-wait-enabled"),"");
    return serve(exe,context,true,async origin=>{
      async function call(path,body,status=200) {
        const res = await query(origin,path,body===undefined ? "GET" : "POST",body,{"X-API-Key":token});
        assert.equal(res.status,status,path+" "+res.raw.toString().slice(0,600));
        return JSON.parse(res.raw);
      }
      const local = {harness:"claude",model:"fixture-model"};
      const {thread_id} = await call("/threads",{...local,repo_root:context.repo,sandbox_tier:"local"});
      const path = "/threads/"+thread_id;
      const steer = path+"/steer", runs = path+"/runs";
      const accepted = {steered:true,cancelled:false,thread_id};
      assert.deepEqual(await call(steer,{},202),accepted);
      assert.deepEqual(await call(steer,{message:"   "},202),accepted);
      assert.deepEqual(await call(steer,{action:"cancel"}),{cancelled:false,thread_id});
      assert.deepEqual(await call(steer,{action:"cancel",run_id:"missing"}),{cancelled:false,thread_id});
      assert.deepEqual(await call(runs),[]);
      const {run_id} = await call(runs,{...local,prompt:"Wait for HTTP cancellation"},202);
      const marker = join(context.repo,".http-waiting");
      const start = Date.now();
      while(!existsSync(marker) && Date.now()-start<10000) await new Promise(resolve=>setTimeout(resolve,50));
      assert.ok(existsSync(marker),"waiting fixture did not start");
      const message = "Inspect MCP README";
      assert.deepEqual(await call(steer,{...local,message},202),accepted);
      // The queued message cannot start while the fixture holds this thread.
      await new Promise(resolve=>setTimeout(resolve,200));
      const active = await call(runs);
      assert.equal(active.length,1);
      assert.equal(active[0].id,run_id);
      assert.equal(active[0].status,"running");
      assert.deepEqual(await call(steer,{action:"cancel",run_id}),{cancelled:true,thread_id});
      const until = Date.now()+30000;
      let previous,override;
      do {
        const records = await call(runs);
        assert.ok(records.length<=2);
        previous = records.find(r=>r.id===run_id);
        override = records.find(r=>r.id!==run_id);
        if(override && override.status!=="running") break;
        await new Promise(resolve=>setTimeout(resolve,100));
      } while(Date.now()<until);
      assert.equal(previous.status,"error");
      assert.equal(previous.error,"run cancelled");
      assert.equal(override?.status,"success",JSON.stringify(override));
      const gates = rows(context.db,"gate_verdicts","rowid").filter(row=>row.run_id===override.id);
      assert.deepEqual(gates.map(row=>[row.gate_name,row.ok]),[["trace",1],["dmb-gate:slop",1]]);
      assert.match(gates[1].output,/dmb-gate slop/);
      assert.equal(override.thread_id,thread_id);
      assert.equal(override.inputs.prompt,"[Live Steering Override] "+message);
      assert.equal(override.outputs.answer,"Read complete.\nFirst answer.");
      assert.ok(Date.parse(override.start_time)>=Date.parse(previous.end_time));
      return {inputs:override.inputs,answer:override.outputs.answer,cancellation:previous.error};
    });
  }
  const expected = await exercise(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await exercise(blood,"blood"),expected);
});

test("Studio HTTP config validates patches, redacts secrets and persists across restart",async()=>{
  async function exercise(exe,label) {
    const context = workspace("http-config-"+label);
    const home = context.env.HOME;
    const path = join(home,"runtime.json");
    const extra_env = {FIXTURE_VALUE:"synthetic-plain-value",FIXTURE_KEY:"synthetic-key-value"};
    const original = JSON.stringify({...JSON.parse(readFileSync(path)),extra_env});
    writeFileSync(path,original);
    const results = [];
    async function config(origin,method="GET",body,status=200) {
      const res = await query(origin,"/api/studio/config",method,body,{"X-API-Key":token});
      assert.equal(res.status,status);
      for(const value of [token,...Object.values(extra_env)]) {
        assert.ok(!res.raw.includes(value),"configuration response exposed a fixture value");
      }
      const value = JSON.parse(res.raw);
      if(status===200) {
        assert.equal(value.auth_token,"[REDACTED]");
        assert.deepEqual(value.extra_env,{FIXTURE_VALUE:"[REDACTED]",FIXTURE_KEY:"[REDACTED]"});
        assert.equal(value.bind_addr,new URL(origin).host);
        value.bind_addr = "<bound-address>";
      }
      results.push(value);
      return value;
    }
    function persisted(origin,response) {
      assert.deepEqual(JSON.parse(readFileSync(path)),{
        ...response,bind_addr:new URL(origin).host,auth_token:token,extra_env,
      });
    }
    const saved = await serve(exe,context,true,async origin=>{
      const initial = await config(origin);
      assert.equal(initial.repo_root,context.repo);
      assert.equal(initial.db_path,context.db);
      for(const patch of [
        {allowed_harnesses:["claude","bad"]},
        {harness_priority:["unavailable"]},
        {default_harness:"unsupported"},
        {default_sandbox:"invalid",allowed_harnesses:["omp"],use_subscription:false},
      ]) {
        const {error} = await config(origin,"POST",patch,400);
        assert.match(error,/unsupported/);
        assert.equal(readFileSync(path,"utf8"),original);
        assert.deepEqual(await config(origin),initial);
      }
      const updated = await config(origin,"PUT",{
        allowed_harnesses:[" OMP ","ClAuDe","omp"],harness_priority:[" CLAUDE ","oMp"],
        default_harness:" OMP ",default_sandbox:" WorkTree ",use_subscription:false,
        max_iterations:77,auth_token:"ignored",extra_env:{OTHER:"ignored"},unknown_field:true,
      });
      assert.deepEqual(updated,{...initial,allowed_harnesses:["omp","claude","omp"],
        harness_priority:["claude","omp"],default_harness:"omp",default_sandbox:"worktree",use_subscription:false});
      persisted(origin,updated);
      const final = await config(origin,"POST",{
        allowed_harnesses:[],harness_priority:[],default_harness:" AUTO ",default_sandbox:"  ",use_subscription:true,
      });
      assert.deepEqual(final,{...updated,default_harness:"auto",use_subscription:true});
      persisted(origin,final);
      assert.deepEqual(await config(origin),final);
      return final;
    });
    // Reuse the same disposable home, with the token supplied solely by the saved file.
    delete context.env.DMB_STUDIO_TOKEN;
    await serve(exe,context,false,async origin=>{
      assert.deepEqual(await config(origin),saved);
    });
    return JSON.parse(JSON.stringify(results,(_,value)=>
      typeof value==="string" && value.startsWith(home) ? "<home>"+value.slice(home.length) : value));
  }
  const expected = await exercise(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await exercise(blood,"blood"),expected);
});

compare("dashboard reads Studio records, thread diffs and repository files",async({call,origin,remember,repo,initial,db})=>{
  const studio = "/api/studio/";
  const gates = studio+"gates", quotas = studio+"quotas", experiments = studio+"experiments";
  const memory = studio+"memory", sim = studio+"sim", rules = studio+"rules";
  const diff = id=>studio+"threads/"+id+"/diff";
  for(const path of [gates,quotas,experiments,"/api/evals",diff("missing"),memory,"/api/memory",sim,rules,"/api/rules"]) {
    const res = await query(origin,path,"POST",{}, {});
    assert.equal(res.status,405,path);
    assert.equal(res.raw.length,0,path);
  }
  assert.deepEqual(await call(gates),{verdicts:[]});
  assert.deepEqual(await call(quotas),{events:[]});
  assert.deepEqual(await call(experiments),{experiments:[]});
  assert.deepEqual(await call(diff("missing"),"GET",undefined,404),{error:"thread not found"});
  const thread = await call("/threads","POST",{repo_root:repo,sandbox_tier:"local",harness:"claude"});
  remember(thread.thread_id,"<thread>");
  const clean = await call(diff(thread.thread_id));
  assert.deepEqual(clean,{thread_id:thread.thread_id,worktree:repo,base_commit:initial,diff:""});
  writeFileSync(join(repo,"README.md"),"Local fixture\nDashboard change\n");
  const dirty = await call(diff(thread.thread_id));
  assert.match(dirty.diff,/^\+Dashboard change$/m);

  function seed(path,sql) {
    const conn = new DatabaseSync(path);
    try { conn.exec(sql); } finally { conn.close(); }
  }
  seed(db,`
    INSERT INTO gate_verdicts(id,run_id,thread_id,gate_name,ok,exit_code,problems_json,created_at) VALUES
      ('gate-one','run-one','one','quality',1,0,'[]','2025-01-01T00:00:00Z'),
      ('gate-two','run-two','other thread','lint',0,1,'["missing fixture"]','2025-01-02T00:00:00Z');
    INSERT INTO quota_events(harness,provider,model,kind,blocked_until_ms,detail,created_at)
      VALUES ('claude','local','fixture-model','limit',1234567890123,'test limit','2025-01-01T00:00:00Z');
    INSERT INTO experiments(id,name,dataset_id,harness,status,summary_json,created_at,finished_at)
      VALUES ('experiment-one','local eval','fixture','claude','success','{"score":0.75}',
        '2025-01-01T00:00:00Z','2025-01-01T00:01:00Z');
  `);
  const {verdicts} = await call(gates);
  assert.deepEqual(verdicts.map(v=>v.ok),[false,true]);
  assert.deepEqual(verdicts[0].problems,["missing fixture"]);
  assert.deepEqual(await call(gates+"?thread_id=other%20thread"),{verdicts:[verdicts[0]]});
  assert.deepEqual(await call(gates+"?thread_id=missing"),{verdicts:[]});
  assert.equal((await call(quotas)).events[0].blocked_until_ms,1234567890123);
  const results = await call(experiments);
  assert.deepEqual(results.experiments[0].summary,{score:0.75});
  assert.deepEqual(await call("/api/evals"),results);

  const db_path = join(repo,".scratch","deepmode-memory.db");
  const dir = join(repo,".deepmodebot","sim");
  const path = join(repo,".deepmodebot","rules","ledger.json");
  remember(db_path,"<memory>");
  remember(dir,"<sim>");
  remember(path,"<rules>");
  assert.deepEqual(await call(memory),{exists:false,db_path,records:[],audits:[]});
  assert.deepEqual(await call(sim),{exists:false,dir,files:[]});
  assert.deepEqual(await call(rules),{exists:false,path,ledger:null});
  mkdirSync(dirname(db_path),{recursive:true});
  seed(db_path,`
    CREATE TABLE memories(id INTEGER,key TEXT,kind TEXT,content TEXT,priority INTEGER,tags TEXT,source TEXT,updated_at TEXT);
    INSERT INTO memories VALUES
      (1,'first','note','Local note',3,NULL,NULL,'2025-01-01T00:00:00Z'),
      (2,'second','fact','Known detail',7,'dashboard tag','test','2025-01-02T00:00:00Z');
    CREATE TABLE memory_audit(key TEXT,categories TEXT,created_at TEXT);
    INSERT INTO memory_audit VALUES('audit-key','example','2025-01-01T00:00:00Z');
  `);
  const all = await call(memory+"?repo="+encodeURIComponent(repo));
  assert.equal(all.exists,true);
  assert.deepEqual(all.records.map(r=>r.key),["second","first"]);
  assert.equal(all.audits[0].key,"audit-key");
  assert.deepEqual(await call("/api/memory"),all);
  assert.deepEqual(await call(memory+"?q=%20dashboard%20tag%20"),{...all,records:[all.records[0]]});
  assert.deepEqual(await call("/api/memory?q=no-match"),{...all,records:[]});
  mkdirSync(join(dir,"nested"),{recursive:true});
  writeFileSync(join(dir,"sample.json"),'{"attempt":2}');
  writeFileSync(join(dir,"notes.txt"),"plain text");
  writeFileSync(join(dir,"large.txt"),Buffer.alloc(1048577));
  const snapshot = await call(sim);
  assert.equal(snapshot.exists,true);
  assert.deepEqual(Object.fromEntries(snapshot.files.map(f=>[f.name,f.content])),{
    "sample.json":{attempt:2},"notes.txt":"plain text",
  });
  mkdirSync(dirname(path),{recursive:true});
  writeFileSync(path,"invalid JSON");
  assert.deepEqual(await call(rules),{exists:true,path,ledger:null});
  const ledger = {rules:[{name:"sample",active:true}]};
  writeFileSync(path,JSON.stringify(ledger));
  assert.deepEqual(await call(rules),{exists:true,path,ledger});
  assert.deepEqual(await call("/api/rules"),{exists:true,path,ledger});
});

compare("store items and dormant schedule",async({call})=>{
  const item = {namespace:["app","prefs"],key:"theme",value:{dark:true,notes:["café",1]}};
  const key = "?namespace=app%2Fprefs&key=theme";
  assert.deepEqual(await call("/store/items"+key,"GET",undefined,404),{error:"item not found"});
  assert.deepEqual(await call("/store/items","PUT",item),{ok:true});
  assert.deepEqual(await call("/store"+key),item);
  const updated = {...item,value:{dark:false}};
  await call("/store","POST",updated);
  assert.deepEqual(await call("/store/items"+key),updated);
  assert.deepEqual(await call("/crons"),[]);
  // February never has a 31st. This schedule cannot start a harness.
  const cron = await call("/crons","POST",{
    cron_id:"cron-fixture",name:"fixture",schedule:"0 0 31 2 *",harness:"claude",payload:{},created_at:time,
  });
  assert.equal(cron.enabled,true);
  assert.deepEqual(await call("/crons"),[cron]);
});

test("Studio HTTP evaluations score local examples and persist failures and feedback",async()=>{
  async function exercise(exe,label) {
    const context = workspace("http-evaluations-"+label);
    return serve(exe,context,true,async origin=>{
      async function call(path,body,status=200) {
        const res = await query(origin,path,body===undefined ? "GET" : "POST",body,{"X-API-Key":token});
        assert.equal(res.status,status,path+" "+res.raw.toString().slice(0,600));
        return JSON.parse(res.raw);
      }
      const short = "/api/evals/run", studio = "/api/studio/evals/run";
      const spec = {harness:"claude",model:"fixture-model"};
      const prompt = "Inspect MCP README", answer = "Read complete.\nFirst answer.";
      async function dataset(id,cases) {
        await call("/datasets",{id,name:id});
        for(const {id:example,inputs,outputs} of cases) {
          await call("/examples",{id:example,dataset_id:id,inputs,outputs});
        }
        return {...spec,name:id,dataset_id:id};
      }
      assert.deepEqual(await call(short,undefined,405),{error:"POST required"});
      assert.deepEqual(await call(studio,{...spec,dataset_id:"absent"},400),{error:'dataset "absent" not found'});
      const invalid = await dataset("invalid",[]);
      assert.deepEqual(await call(short,invalid,400),{error:'dataset "invalid" has no examples'});
      await call("/examples",{dataset_id:"invalid",inputs:{prompt},outputs:{expected:"x",answer:"y"}});
      assert.deepEqual(await call(studio,invalid,400),{error:"example has multiple expectations"});
      assert.deepEqual(await call("/api/evals"),{experiments:[]});
      assert.deepEqual((await call("/runs")).runs,[]);

      const ids = new Map();
      function remember(id,label) {
        assert.ok(id && !ids.has(id));
        ids.set(id,label);
      }
      async function evaluate(path,name,cases) {
        const exp = await call(path,await dataset(name,cases));
        remember(exp.id,name);
        assert.equal(exp.name,name);
        assert.equal(exp.dataset_id,name);
        assert.equal(exp.harness,spec.harness);
        const stored = await call("/api/studio/experiments");
        assert.deepEqual(stored.experiments.find(item=>item.id===exp.id),exp);
        const {runs} = await call("/runs?session_name="+encodeURIComponent("eval:"+name));
        assert.equal(runs.length,cases.length);
        const records = [];
        let elapsed = 0, failedMs = 0, errors = 0, scored = 0, passed = 0;
        for(const item of cases) {
          const run = runs.find(r=>r.outputs.example_id===item.id);
          assert.ok(run,item.id);
          remember(run.id,"run-"+item.id);
          assert.equal(run.trace_id,run.id);
          assert.deepEqual(run.inputs,item.inputs);
          assert.deepEqual(run.tags,["eval",exp.id,spec.harness]);
          assert.equal(run.status,item.error ? "error" : "success");
          assert.equal(run.error,item.error);
          assert.equal(run.outputs.answer,item.error ? "quota exceeded" : answer);
          const expected = Object.values(item.outputs)[0] ?? null;
          assert.equal(run.outputs.expected,expected);
          assert.ok(Number.isInteger(run.latency_ms) && run.latency_ms>=0);
          elapsed += run.latency_ms;
          if(item.error) { errors++; failedMs += run.latency_ms; }
          const feedback = await call("/feedback?run_id="+run.id);
          if(item.score===undefined) assert.deepEqual(feedback,[]);
          else {
            scored++;
            passed += item.score;
            assert.equal(feedback.length,1);
            const [entry] = feedback;
            remember(entry.id,"feedback-"+item.id);
            assert.equal(entry.run_id,run.id);
            assert.equal(entry.key,item.key);
            assert.equal(entry.score,item.score);
            assert.equal(entry.source,"deepmode-eval");
            assert.equal(entry.value,expected);
          }
          records.push({run,feedback});
        }
        assert.equal(exp.status,errors ? "failed" : "completed");
        assert.deepEqual(exp.summary,{
          total:cases.length,finished:cases.length,errors,scored,passed,unscored:cases.length-scored,
          pass_rate:scored ? passed/scored : null,avg_ms:Math.floor(elapsed/cases.length),
          failure_latency_ms:failedMs,avg_failure_ms:errors ? Math.floor(failedMs/errors) : 0,
        });
        return {exp,records};
      }
      const completed = await evaluate(short,"scoring",[
        {id:"exact",inputs:{prompt},outputs:{expected:" "+answer+" "},key:"exact",score:1},
        {id:"substring",inputs:{question:prompt},outputs:{contains:"First answer"},key:"contains",score:1},
        {id:"mismatch",inputs:{query:prompt},outputs:{target:"First answer."},key:"exact",score:0},
        {id:"unscored",inputs:{text:prompt},outputs:{}},
      ]);
      const failed = await evaluate(studio,"failure",[
        {id:"quota",inputs:{input:"Exercise quota"},outputs:{answer:"expected"},error:"quota",key:"exact",score:0},
      ]);
      assert.equal((await call("/api/evals")).experiments.length,2);
      return JSON.parse(JSON.stringify([completed,failed],(key,value)=>{
        if(["created_at","finished_at","start_time","end_time"].includes(key)) {
          assert.ok(Number.isFinite(Date.parse(value)));
          return "<time>";
        }
        if(["latency_ms","avg_ms","failure_latency_ms","avg_failure_ms"].includes(key)) return "<duration>";
        return ids.get(value) ?? value;
      }));
    });
  }
  const expected = await exercise(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await exercise(blood,"blood"),expected);
});

compare("datasets, examples and alternate API prefix",async({call})=>{
  assert.deepEqual(await call("/datasets"),[]);
  assert.deepEqual(await call("/datasets","POST",{},400),{error:"name required"});
  const dataset = await call("/api/v1/datasets","POST",{id:"sample",name:"Local cases",description:"Testing"});
  assert.equal(dataset.data_type,"kv");
  assert.deepEqual(await call("/datasets"),[dataset]);
  const example = await call("/examples","POST",{
    id:"example",dataset_id:dataset.id,inputs:{question:"2 + 2"},outputs:{answer:4},metadata:{suite:"local"},created_at:time,
  });
  assert.deepEqual(await call("/api/v1/examples?dataset=sample"),[example]);
  assert.deepEqual(await call("/examples?dataset_id=sample"),[example]);
  assert.deepEqual(await call("/examples?dataset=other"),[]);
});

compare("traces, sessions, query and feedback",async({call,remember})=>{
  const sessions = await call("/sessions");
  assert.deepEqual(sessions.map(s=>s.name),["default"]);
  remember(sessions[0].id,"<default-session>");
  const payload = {
    id:"example-run",trace_id:"trace-one",session_name:"local case",name:"local trace",
    run_type:"chain",start_time:time,end_time:"2025-01-02T03:04:07Z",
    inputs:{prompt:"2 + 2"},outputs:{answer:4},tags:["fixture"],
    extra:{metadata:{thread_id:"example-thread",ls_model_name:"test",ls_provider:"fixture"}},
  };
  const run = await call("/runs","POST",payload,202);
  assert.equal(run.latency_ms,2000);
  assert.equal(run.status,"success");
  assert.equal(run.thread_id,"example-thread");
  assert.equal(run.provider,"fixture");
  const batch = await call("/api/v1/runs/batch","POST",{post:[{
    ...payload,id:"example-child",parent_run_id:run.id,run_type:"tool",name:"calculator",start_time:"2025-01-02T03:04:06Z",
  }]},202);
  assert.deepEqual(batch,{accepted:1});
  assert.deepEqual((await call("/runs?session_name=local%20case&root_only=1")).runs,[run]);
  const both = await call("/api/v1/runs/query","POST",{trace:"trace-one",limit:10});
  assert.equal(both.runs.length,2);
  assert.deepEqual((await call("/runs/query","POST",{thread_id:"example-thread",is_root:true})).runs,[run]);
  const feedback = await call("/feedback","POST",{
    id:"example-feedback",run_id:run.id,key:"accuracy",score:1,comment:"correct",created_at:time,
  });
  assert.equal(feedback.source,"api");
  assert.deepEqual(await call("/api/v1/feedback?run_id=example-run"),[feedback]);
  const detail = await call("/api/v1/runs/example-run");
  assert.deepEqual(detail.run,run);
  assert.deepEqual(detail.trace_runs,both.runs);
  assert.deepEqual(detail.feedback,[feedback]);
  assert.deepEqual(await call("/runs/not-found","GET",undefined,404),{error:"run not found"});
  const all = await call("/api/v1/sessions");
  assert.equal(all.length,2);
  remember(all.find(s=>s.name==="local case").id,"<trace-session>");
});
}

if(resolve(process.argv[1])===fileURLToPath(import.meta.url)) registerHttpTests();
