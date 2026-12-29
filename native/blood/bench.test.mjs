// node native/blood/bench.test.mjs .scratch/dmb-blood.exe [dmb]
import assert from "node:assert/strict";
import {execFile} from "node:child_process";
import {createServer} from "node:http";
import {once} from "node:events";
import test from "node:test";
import {rust,blood,referenceOnly} from "./live.test.mjs";

function bench(exe,args,expected) {
  return new Promise((resolve,reject)=>{
    execFile(exe,["gate","bench",...args],{windowsHide:true,timeout:15000},(error,stdout,stderr)=>{
      if ((error?.code ?? 0)!==expected) return reject(error ?? new Error(stdout+stderr));
      resolve({stdout,stderr});
    });
  });
}

test("benchmark errors and usage match Rust",async()=>{
  for (const args of [[],["unknown"],["cmd"],["cmd","--runs"],["cmd","--max-peak-mb","0"],
    ["http"],["http","--url","https://localhost/"],["http","--url","http://[::1"],
    ["http","--url","http://localhost:oops"],["cmd","--help"],["http","--help"]]) {
    const status=args.includes("--help")?0:2;
    const expected=await bench(rust,args,status);
    if (!referenceOnly) assert.deepEqual(await bench(blood,args,status),expected,args.join(" "));
  }
});

for (const exe of referenceOnly?[rust]:[rust,blood]) {
  test(exe+" measures process tree peak and preserves argv",async()=>{
    const args=["cmd","--runs","1","--warmup","0","--json"];
    const command=["--",process.execPath,"-e",
      'if(process.argv[1]!==\'a "b" c\')process.exit(3);console.log("ignored");'+
      'require("child_process").execFileSync(process.execPath,["-e","Buffer.alloc(64*1024*1024, 1)"])','a "b" c'];
    const result=await bench(exe,[...args,"--max-peak-mb","10",...command],1);
    const row=JSON.parse(result.stdout);
    assert.equal(row.mode,"cmd");
    assert.equal(row.errors,0);
    assert.equal(row.runs,1);
    assert.ok(row.peak_mb>=64);
    assert.ok(row.min_ms>0 && row.min_ms===row.p95_ms);
    assert.match(result.stderr,/peak memory .*MB is over the 10MB budget/);
    const failure=await bench(exe,[...args,process.execPath,"-e","process.exit(4)"],1);
    assert.equal(JSON.parse(failure.stdout).errors,1);
  });

  test(exe+" counts persistent, chunked and failed HTTP requests",async t=>{
    const seen=new Set();
    const server=createServer((req,res)=>{
      if(req.headers["accept-encoding"]==="gzip") seen.add(req.url);
      if(req.url==="/chunk") { res.write("first"); res.addTrailers({"X-End":"yes"}); }
      if(req.url==="/error") { res.statusCode=503; res.setHeader("Connection","close"); }
      res.end("last");
    });
    server.listen(0,"127.0.0.1");
    await once(server,"listening");
    t.after(()=>{server.close();server.closeAllConnections()});
    for (const path of ["/normal","/chunk","/error"]) {
      const url="http://127.0.0.1:"+server.address().port+path;
      const failure=path==="/error";
      const result=await bench(exe,["http","--url",url,"--duration","0.25","--warmup","0.05","--concurrency","2","--gzip","--json"],failure?1:0);
      const row=JSON.parse(result.stdout);
      assert.ok(seen.has(path));
      assert.equal(row.concurrency,2);
      assert.equal(row.url,url);
      assert.ok(row.requests>1);
      assert.equal(row.errors,failure?row.requests:0);
      assert.equal(row.rps,row.requests*4);
      assert.ok(row.p50_ms<=row.p95_ms && row.p95_ms<=row.p99_ms && row.p99_ms<=row.max_ms);
    }
  });
}
