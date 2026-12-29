// node native/blood/webhook.test.mjs <blood-exe|--reference-only> [rust-exe]
import assert from "node:assert/strict";
import {spawn,spawnSync} from "node:child_process";
import {createHmac} from "node:crypto";
import {once} from "node:events";
import {mkdirSync,mkdtempSync,rmSync} from "node:fs";
import {request} from "node:http";
import {createServer} from "node:net";
import {join,resolve} from "node:path";
import {setTimeout as sleep} from "node:timers/promises";
import {fileURLToPath} from "node:url";
import test,{after} from "node:test";

const [candidate,reference] = process.argv.slice(2);
assert.ok(candidate,"supply a Blood executable or --reference-only");
const rust = reference ? resolve(reference) : "dmb";
const blood = candidate === "--reference-only" ? null : resolve(candidate);
const scratch = fileURLToPath(new URL("../../.scratch/",import.meta.url));
mkdirSync(scratch,{recursive:true});
const cwd = mkdtempSync(join(scratch,"webhook-"));
after(()=>rmSync(cwd,{recursive:true,force:true,maxRetries:10,retryDelay:200}));
const env = {HOME:cwd,USERPROFILE:cwd,TEMP:cwd,TMP:cwd,TMPDIR:cwd,PATH:process.env.PATH};
if (process.platform==="win32") Object.assign(env,{SystemRoot:process.env.SystemRoot,WINDIR:process.env.WINDIR});
const secret = "synthetic-loopback-fixture";
const host = "127.0.0.1";
const cli = ["net","webhook"];

function flags(exe) {
  return [["-help"],["--secret-env","TEST_EMPTY"],["-secret-env=TEST_UNSET"],["--addr"],["--unknown"]].map((args,i)=>{
    const res=spawnSync(exe,[...cli,...args],{env:{...env,TEST_EMPTY:"  "},cwd,encoding:"utf8",windowsHide:true,timeout:8000});
    if (res.error) throw res.error;
    assert.equal(res.status,i===0?0:1,res.stderr);
    if (i===0) assert.match(res.stdout,/Usage: dmb-net webhook/);
    if (i===1||i===2) assert.match(res.stderr,/fail-closed/);
    return [res.status,res.stdout,res.stderr];
  });
}

test("webhook CLI rejects missing secrets and malformed flags before binding",()=>{
  const expected=flags(rust);
  if (blood) assert.deepEqual(flags(blood),expected);
});

async function loopbackPort() {
  const server=createServer();
  server.listen(0,host);
  await once(server,"listening");
  const {port}=server.address();
  await new Promise(resolve=>server.close(resolve));
  return port;
}

function send(port,path,method,headers={},body=Buffer.alloc(0),chunked=false) {
  return new Promise((resolve,reject)=>{
    const req=request({host,port,path,method,headers,agent:false,signal:AbortSignal.timeout(12000)},res=>{
      let data="";
      res.setEncoding("utf8");
      res.on("data",chunk=>data+=chunk);
      res.on("error",reject);
      res.on("end",()=>resolve([res.statusCode,res.headers["content-type"]?.startsWith("application/json") && data ? JSON.parse(data):data]));
    });
    req.on("error",reject);
    if (chunked) req.write(body.subarray(0,2));
    req.end(chunked ? body.subarray(2) : body);
  });
}

async function exercise(exe) {
  const port=await loopbackPort();
  const addr=host+":"+port;
  const child=spawn(exe,[...cli,"--addr="+addr,"-secret-env","TEST_WEBHOOK"],{
    cwd,env:{...env,TEST_WEBHOOK:secret},windowsHide:true,stdio:["ignore","pipe","pipe"]
  });
  const closed=once(child,"close");
  let stdout="",stderr="";
  child.stdout.setEncoding("utf8").on("data",data=>stdout+=data);
  child.stderr.setEncoding("utf8").on("data",data=>stderr+=data);
  const waitFor=async predicate=>{
    for(let n=0;n<400;n++){
      if(predicate()) return;
      if(child.exitCode!==null) break;
      await sleep(25);
    }
    assert.fail(exe+" did not produce expected output\n"+stdout+"\n"+stderr);
  };
  try {
    await waitFor(()=>stdout.includes("\n"));
    assert.equal(stdout.split("\n")[0].trim(),"dmb-net webhook listening on "+addr);
    const replies=[];
    const get=async (path,status)=>{
      const reply=await send(port,path,"GET");
      assert.equal(reply[0],status,path);
      replies.push(reply);
    };
    await get("/health",200);
    await get("/healthz",200);
    await get("/webhook",405);
    const sign=body=>"sha256="+createHmac("sha256",secret).update(body).digest("hex");
    const deliver=async (body,id,status,signature=sign(body),chunked=false)=>{
      const headers={"X-GitHub-Event":"push"};
      if(id) headers["X-GitHub-Delivery"]=id;
      if(signature) headers["X-Hub-Signature-256"]=signature;
      const reply=await send(port,"/webhook","POST",headers,body,chunked);
      assert.equal(reply[0],status,JSON.stringify(reply));
      replies.push(reply);
    };
    const body=Buffer.from('{"action":"opened","number":7}');
    await deliver(body,"a",401,null);
    await deliver(body,"a",401,sign("different"));
    await deliver(body,"",400);
    await deliver(body,"a",202,sign(body).replace(/^sha256=(.*)$/,(_,v)=>"sha256="+v.toUpperCase()),true);
    await deliver(body,"b",409);
    await deliver(Buffer.from("{}"),"a",409);
    await deliver(Buffer.from([255,0,128]),"binary",202);
    await deliver(Buffer.alloc(1<<20,120),"limit",202);
    await deliver(Buffer.alloc((1<<20)+1,120),"too-big",413);
    await waitFor(()=>stdout.split("\n").length>=5);
    const events=stdout.trim().split("\n").slice(1).map(line=>JSON.parse(line)).sort((a,b)=>a.delivery.localeCompare(b.delivery));
    assert.deepEqual(events,[
      {event:"push",delivery:"a",bytes:body.length,payload:JSON.parse(body)},
      {event:"push",delivery:"binary",bytes:3},
      {event:"push",delivery:"limit",bytes:1<<20},
    ]);
    assert.equal(stderr,"");
    return {replies,events};
  } finally {
    child.kill("SIGTERM");
    const timer=setTimeout(()=>child.kill("SIGKILL"),3000);
    try { await closed; } finally { clearTimeout(timer); }
  }
}

test("webhook loopback validates signatures, deduplication and payload limits",async()=>{
  const expected=await exercise(rust);
  if(blood) assert.deepEqual(await exercise(blood),expected);
});