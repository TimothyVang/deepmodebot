// node native/blood/proxy.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// --reference-only uses the Rust sandbox implementation alone.
import assert from "node:assert/strict";
import {symlinkSync,writeFileSync} from "node:fs";
import {connect} from "node:net";
import {join} from "node:path";
import test from "node:test";
import {setTimeout as delay} from "node:timers/promises";
import {bin,blood,referenceOnly,rust,workspace} from "./live.test.mjs";
import {query,serve,token} from "./http.test.mjs";

const sentinel="fixture-never-forward";
const boxes="/api/v2/sandboxes/boxes";
const alias="/api/sandbox";
const name="proxy-fixture";

// Executed solely by the disposable box. The parent receives fixed labels,
// never the child environment, authentication headers or response bodies.
async function insideBox() {
  const http=await import("node:http");
  const url="http://127.0.0.1:"+process.argv[2];
  const key=process.env.DMB_SECRET_PROXY_TOKEN;
  if(process.env.DMB_SECRET_PROXY!==url||!key||process.env.DMB_STUDIO_TOKEN) process.exit(10);
  function check(headers,status,message) {
    return new Promise((resolve,reject)=>{
      const req=http.request(url,{headers,agent:false,signal:AbortSignal.timeout(2500)},res=>{
        let body="";
        res.on("data",chunk=>body+=chunk);
        res.on("error",reject);
        res.on("end",()=>res.statusCode===status&&body===message?resolve():reject());
      });
      req.on("error",reject);
      req.end();
    });
  }
  await check({"X-DMB-Proxy-Token":key},400,"missing target URL");
  await check({"X-DMB-Proxy-Token":key,"X-DMB-Target-URL":"http://127.0.0.1:1/"},
    403,"secret proxy only permits https:// targets");
  await check({"Proxy-Authorization":"Bearer "+key,"X-DMB-Target-URL":"https://127.0.0.1:1/"},
    403,'host "127.0.0.1" not in secret proxy allowlist');
  process.stdout.write("checked");
}

function closed(port) {
  return new Promise((resolve,reject)=>{
    const socket=connect({host:"127.0.0.1",port});
    socket.setTimeout(1000,()=>socket.destroy(new Error("loopback probe timed out")));
    socket.once("connect",()=>{ socket.destroy(); resolve(false); });
    socket.once("error",err=>err.code==="ECONNREFUSED"?resolve(true):reject(err));
  });
}

async function exercise(exe,label) {
  const context=workspace("proxy-"+label);
  const {repo,initial}=context;
  writeFileSync(join(repo,"probe.mjs"),"("+insideBox.toString()+")().catch(()=>process.exit(11));\n");
  return serve(exe,context,true,async origin=>{
    const statuses=[];
    async function call(path,method="GET",data,status=200) {
      const res=await query(origin,path,method,data,{Authorization:"Bearer "+token});
      statuses.push(res.status);
      assert.equal(res.status,status,method+" "+path);
      const text=res.raw.toString();
      assert.ok(!text.includes(token)&&!text.includes(sentinel)&&!text.includes("X-Sentinel"));
      assert.ok(!/proxy_token|proxy_rules|DMB_SECRET_PROXY|[0-9a-f]{48}/i.test(text));
      try { return JSON.parse(text); }
      catch { assert.fail("Expected sandbox JSON"); }
    }
    const path=boxes+"/"+name;
    const spec={name,tier:"local",repo_root:repo,proxy_rules:{"example.com":{"X-Sentinel":sentinel}}};
    const box=await call(alias,"POST",spec,201);
    const port=box.proxy_port;
    assert.ok(Number.isInteger(port)&&port>0&&port<=65535);
    assert.ok(box.id&&Number.isFinite(Date.parse(box.created_at)));
    assert.equal(box.name,name);
    assert.equal(box.status,"running");
    assert.equal(box.base_commit,initial);
    assert.equal(box.repo_root,repo);
    assert.equal(box.root_path,repo);
    assert.deepEqual(await call(path),box);
    assert.deepEqual(await call(boxes),{sandboxes:[box]});
    const address="http://127.0.0.1:"+port;
    for(const headers of [{},{"X-DMB-Proxy-Token":"wrong"}]) {
      const reply=await query(address,"/","GET",undefined,headers);
      assert.equal(reply.status,407);
      assert.ok(reply.raw.toString()==="unauthorized secret proxy request");
      statuses.push(reply.status);
    }
    // The only target is a loopback literal rejected before any outbound connection.
    const shellPath=process.platform==="win32"?'"'+process.execPath+'"':"'"+process.execPath.replaceAll("'","'\\''")+"'";
    const result=await call(path+"/execute","POST",{command:shellPath+" probe.mjs "+port,timeout:10});
    assert.equal(result.exit_code,0);
    assert.ok(result.success&&result.stdout==="checked"&&result.stderr==="");
    assert.deepEqual(await call(path,"DELETE"),{deleted:name});
    assert.deepEqual(await call(path,"GET",undefined,404),{error:"sandbox not found"});
    assert.deepEqual(await call(boxes),{sandboxes:[]});
    const deadline=Date.now()+5000;
    while(!await closed(port)) {
      assert.ok(Date.now()<deadline,"proxy listener stayed open after box deletion");
      await delay(50);
    }
    // Verify the listener disappeared while the Studio server stayed up.
    assert.deepEqual(await call(alias),{sandboxes:[]});
    return {statuses,fields:Object.keys(box).sort(),tier:box.tier,exit:result.exit_code};
  });
}

test("Studio sandbox proxy keeps headers private, enforces policy and stops on deletion",async()=>{
  if(process.platform!=="win32") symlinkSync("/bin/sh",join(bin,"sh"));
  const expected=await exercise(rust,"rust");
  if(!referenceOnly) assert.deepEqual(await exercise(blood,"blood"),expected);
});

test("proxy listener closes after forced Studio exit",{skip:referenceOnly},async()=>{
  const context=workspace("proxy-shutdown");
  const port=await serve(blood,context,true,async origin=>{
    const spec={name,tier:"local",repo_root:context.repo,proxy_rules:{"example.com":{"X-Sentinel":sentinel}}};
    const reply=await query(origin,boxes,"POST",spec,{Authorization:"Bearer "+token});
    assert.equal(reply.status,201);
    const {proxy_port}=JSON.parse(reply.raw.toString());
    assert.equal(await closed(proxy_port),false);
    return proxy_port;
  });
  const deadline=Date.now()+5000;
  while(!await closed(port)) {
    assert.ok(Date.now()<deadline,"proxy listener stayed open after Studio exited");
    await delay(50);
  }
});
