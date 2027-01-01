// node native/blood/mcp.test.mjs .scratch/dmb-blood.exe [dmb]
// --reference-only runs the same behavioral checks against Rust alone.
import assert from "node:assert/strict";
import {spawn, spawnSync} from "node:child_process";
import {once} from "node:events";
import {existsSync, readFileSync, symlinkSync} from "node:fs";
import {join} from "node:path";
import test from "node:test";
import {rust,blood,referenceOnly,workspace,fake,image,bin,rows} from "./live.test.mjs";

// The local sandbox uses a shell for its echo builtin. Do not add /bin or
// the user's PATH to the environment containing the test-only harness.
if (process.platform !== "win32") symlinkSync("/bin/sh",join(bin,"sh"));

function frame(request, header = false) {
  const data = typeof request === "string" ? request : JSON.stringify(request);
  if (!header) return data+"\n";
  return "Content-Type: application/vscode-jsonrpc; charset=utf-8\r\n"+
    "X-Test: fixture\r\ncontent-length: "+Buffer.byteLength(data)+"\r\n\r\n"+data;
}

function request(id,method,params = {}) {
  return {jsonrpc:"2.0",id,method,params};
}

// Read exactly one response at a time, retaining any following bytes. A client
// must be able to send its next request before the server sees EOF.
async function withServer(exe,args,fixture,body) {
  const {repo,env} = fixture;
  const child = spawn(exe,[...args,"--repo",repo],{
    cwd:repo,env,windowsHide:true,stdio:["pipe","pipe","pipe"],timeout:60000,
  });
  const closed = once(child,"close");
  let errors = "";
  child.stderr.setEncoding("utf8").on("data",chunk=>{errors += chunk;});
  const output = child.stdout[Symbol.asyncIterator]();
  let buffer = Buffer.alloc(0);
  async function more() {
    const {done,value} = await output.next();
    assert.ok(!done,"MCP closed before responding: "+errors);
    buffer = Buffer.concat([buffer,value]);
    assert.ok(buffer.length < 16*1024*1024);
  }
  async function receive(id,header = false) {
    const delimiter = header ? "\r\n\r\n" : "\n";
    while (buffer.indexOf(delimiter)<0) await more();
    const end = buffer.indexOf(delimiter);
    let payload = buffer.subarray(0,end);
    buffer = buffer.subarray(end+delimiter.length);
    if (header) {
      const match = /^Content-Length: (\d+)$/i.exec(payload.toString());
      assert.ok(match,"expected a Content-Length response");
      const size = Number(match[1]);
      while (buffer.length<size) await more();
      payload = buffer.subarray(0,size);
      buffer = buffer.subarray(size);
    }
    const message = JSON.parse(new TextDecoder("utf-8",{fatal:true}).decode(payload));
    assert.equal(message.jsonrpc,"2.0");
    assert.equal(message.id,id);
    return message;
  }
  const send = data=>child.stdin.write(data);
  let serial = 10;
  async function call(name,arguments_ = {},expectedError = "") {
    const id = serial++;
    const header = id%2===0;
    send(frame(request(id,"tools/call",{name,arguments:arguments_}),header));
    const {result,error} = await receive(id,header);
    assert.equal(error,undefined);
    assert.equal(result.content.length,1);
    const [{type,text}] = result.content;
    assert.equal(type,"text");
    if (expectedError) {
      assert.equal(result.isError,true);
      assert.equal(text,expectedError);
      return text;
    }
    assert.ok(!result.isError,text);
    return JSON.parse(text);
  }
  try {
    const result = await body({send,receive,call});
    child.stdin.end();
    for (;;) {
      const next = await output.next();
      if (next.done) break;
      buffer = Buffer.concat([buffer,next.value]);
    }
    const [code,signal] = await closed;
    assert.equal(code,0,errors || signal);
    assert.equal(buffer.length,0,"unexpected extra response");
    return result;
  } finally {
    if (child.exitCode === null && child.signalCode === null) child.kill();
    await closed;
  }
}

const methods = ["thread_create","thread_run","thread_fork","trace_query","providers_list","sandbox_exec"];
async function handshake(exe,fixture) {
  return withServer(exe,["mcp","studio"],fixture,async ({send,receive})=>{
    send("\n"+frame(request("init-☃","initialize"),true)+
      frame(request(undefined,"notifications/initialized"))+
      frame(request(null,"ping"),true)+frame(request(0,"ping"))+
      frame(request(2,"tools/list"),true)+frame(request(3,"unknown"))+
      frame(request(4,"tools/call"),true)+frame("{")+frame(request(5,"ping")));
    const init = (await receive("init-☃",true)).result;
    assert.equal(init.protocolVersion,"2025-11-25");
    assert.equal(init.serverInfo.name,"deepmodebot-studio");
    assert.deepEqual(init.capabilities,{tools:{}});
    assert.deepEqual((await receive(0)).result,{});
    const {tools} = (await receive(2,true)).result;
    assert.deepEqual(tools.map(tool=>tool.name),methods);
    assert.deepEqual((await receive(3)).error,{code:-32601,message:"method not found: unknown"});
    assert.deepEqual((await receive(4,true)).error,{code:-32602,message:"missing tool name"});
    const parse = (await receive(null)).error;
    assert.equal(parse.code,-32700);
    assert.match(parse.message,/^Parse error:/);
    assert.deepEqual((await receive(5)).result,{});
    assert.equal(existsSync(fixture.db),false,"handshake eagerly opened SQLite");
    return {init,tools};
  });
}

async function tools(exe,fixture) {
  const {repo,db,git,initial} = fixture;
  return withServer(exe,["serve","--stdio"],fixture,async ({call})=>{
    assert.deepEqual(await call("trace_query"),[]);
    assert.ok(existsSync(db),"first tools/call failed to initialize SQLite");
    await call("missing-tool",{},'unknown tool "missing-tool"');
    await call("thread_run",{thread_id:"missing",harness:"claude"},'thread "missing" not found');
    await call("thread_fork",{thread_id:"missing"},'source thread "missing" not found');
    await call("sandbox_exec",{name:"missing",command:"echo fixture"},'sandbox "missing" not found');
    const connected = await call("providers_list",{connected_only:true});
    assert.deepEqual(connected,[]);
    const providers = await call("providers_list");
    assert.ok(Array.isArray(providers) && providers.length>0);
    const create = await call("thread_create",{
      repo_root:repo,sandbox_tier:"local",harness:"claude",model:"fixture-model",
    });
    const thread = create.thread_id;
    assert.ok(thread);
    assert.equal(create.status,"idle");
    assert.equal(create.repo_root,repo);
    assert.equal(create.worktree_path,repo);
    assert.equal(create.base_commit,initial);
    const echo = await call("sandbox_exec",{name:"th-"+thread.slice(0,8),command:"echo mcp-fixture"});
    assert.equal(echo.exit_code,0,echo.stderr);
    assert.equal(echo.success,true);
    assert.equal(echo.stdout.trim(),"mcp-fixture");
    assert.deepEqual(readFileSync(fake),image);
    const run = await call("thread_run",{
      thread_id:thread,prompt:"Inspect MCP README",harness:"claude",model:"fixture-model",
    });
    assert.equal(run.status,"success");
    assert.equal(run.thread_id,thread);
    assert.equal(run.total_tokens,22);
    assert.equal(run.outputs.answer,"Read complete.\nFirst answer.");
    const traces = await call("trace_query",{thread_id:thread,harness:"claude"});
    assert.equal(traces.length,3);
    assert.deepEqual(traces.map(t=>t.run_type).sort(),["chain","llm","tool"]);
    for (const trace of traces) assert.equal(trace.trace_id,run.id);
    const limited = await call("trace_query",{thread_id:thread,limit:1});
    assert.deepEqual(limited,[traces[0]]);
    assert.deepEqual(await call("trace_query",{thread_id:thread,harness:"omp"}),[]);
    const found = await call("trace_query",{thread_id:thread,query:"README"});
    assert.ok(found.some(t=>t.id===run.id));
    const checkpoints = rows(db,"checkpoints","turn_index");
    assert.equal(checkpoints.length,1);
    const [cp] = checkpoints;
    assert.equal(cp.metadata_json.run_id,run.id);
    const head = git("rev-parse","HEAD");
    assert.equal(head,cp.git_commit);
    assert.equal(git("rev-parse","HEAD^"),initial);
    const fork = await call("thread_fork",{
      thread_id:thread,checkpoint_id:cp.checkpoint_id,model:"fork-model",
    });
    assert.notEqual(fork.thread_id,thread);
    assert.equal(fork.model,"fork-model");
    assert.equal(fork.harness,"claude");
    assert.deepEqual(fork.metadata,{forked_from_thread:thread,forked_from_checkpoint:cp.checkpoint_id});
    assert.deepEqual(fork.values,cp.values_json);
    assert.equal(rows(db,"threads","thread_id").length,2);
    const ids = new Map([[repo,"repo"],[initial,"initial"],[head,"head"],[thread,"thread"],
      [fork.thread_id,"fork"],[cp.checkpoint_id,"checkpoint"]]);
    for (const trace of traces) ids.set(trace.id,trace.run_type+"-id");
    return JSON.parse(JSON.stringify({providers,create,echo,run,traces,found,fork},(key,value)=>{
      if (["created_at","updated_at","start_time","end_time"].includes(key)) {
        assert.ok(Number.isFinite(Date.parse(value)),value);
        return "time";
      }
      if (key==="latency_ms") {
        assert.ok(Number.isInteger(value) && value>=0);
        return "duration";
      }
      return ids.get(value) ?? value;
    }));
  });
}

function badHeaders(exe,fixture) {
  for (const [input,message] of [
    ["Content-Length: 2\r\nContent-Length: 3\r\n\r\n{}","conflicting duplicate Content-Length"],
    ["Content-Length: 16777217\r\n\r\n","exceeds 16777216 byte limit"],
    ["Content-Type: application/json\r\n\r\n{}","missing Content-Length"],
  ]) {
    const {status,error,stdout,stderr} = spawnSync(exe,["mcp","studio"],{
      cwd:fixture.repo,env:fixture.env,windowsHide:true,input,encoding:"utf8",timeout:10000,
    });
    if (error) throw error;
    assert.equal(status,1,stderr);
    assert.equal(stdout,"");
    assert.ok(stderr.includes(message),stderr);
    assert.equal(existsSync(fixture.db),false);
  }
}

for (const [name,exercise] of [
  ["mixed JSONL and byte-counted MCP frames, notifications, errors and lazy boot",handshake],
  ["reject conflicting, oversized and incomplete MCP headers",badHeaders],
  ["stdio tools share a local sandbox, fixture run, traces and checkpoint fork",tools],
]) {
  test(name,async ()=>{
    const reference = await exercise(rust,workspace("rust-"+exercise.name));
    if (!referenceOnly) assert.deepEqual(await exercise(blood,workspace("blood-"+exercise.name)),reference);
  });
}
