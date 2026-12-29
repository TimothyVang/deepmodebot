// node native/blood/provider_login.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// --reference-only uses just Rust. All keys and homes below are disposable.
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import test from "node:test";
import {blood,referenceOnly,rows,rust,workspace} from "./live.test.mjs";
import {query,serve,token} from "./http.test.mjs";

const unknown="no-such-fixture-provider";
const secret="synthetic-key-fixture";
const path="/api/studio/providers";

function compare(name,exercise) {
  test("Studio providers "+name,async()=>{
    async function scenario(exe,label) {
      const context=workspace("login-"+name.split(" ")[0]+"-"+label);
      const {repo,env,db}=context;
      Object.assign(env,{
        ZAI_OAUTH_CLIENT_ID:"local-example",
        ZAI_OAUTH_AUTHORIZE_URL:"http://127.0.0.1:1/authorize",
        ZAI_OAUTH_TOKEN_URL:"http://127.0.0.1:1/token",
      });
      const records=[];
      function cli(args,status=0,program=exe) {
        const result=spawnSync(program,["providers",...args],{
          env,cwd:repo,encoding:"utf8",windowsHide:true,timeout:10000,input:"",
        });
        if(result.error) throw result.error;
        const {stdout,stderr}=result;
        assert.ok(!(stdout+stderr).includes(secret));
        assert.equal(result.status,status,args[0]+" "+stdout+" "+stderr);
        records.push({status,stdout:args.includes("--json")?JSON.parse(stdout):stdout,stderr});
        return records.at(-1).stdout;
      }
      function server(exercise) {
        return serve(exe,context,true,async origin=>{
          async function call(route,body,status=200) {
            const res=await query(origin,path+route,body===undefined?"GET":"POST",body,{Authorization:"Bearer "+token});
            const text=res.raw.toString();
            assert.ok(!text.includes(secret));
            assert.equal(res.status,status,route+" "+text);
            assert.match(res.headers["content-type"],/^application\/json/);
            const value=JSON.parse(text);
            records.push({status,value});
            return value;
          }
          return exercise(call);
        });
      }
      function saved() {
        const data=rows(db,"local_credentials","id").map(({created_at,updated_at,...row})=>{
          assert.ok(Number.isFinite(Date.parse(created_at))&&Number.isFinite(Date.parse(updated_at)));
          return row;
        });
        records.push(data);
        return data;
      }
      await exercise({cli,server,saved});
      return records;
    }
    const expected=await scenario(rust,"rust");
    if(!referenceOnly) assert.deepEqual(await scenario(blood,"blood"),expected);
  });
}

compare("apikey CLI persistence and HTTP readback",async({cli,server,saved})=>{
  cli(["apikey"],1);
  cli(["apikey","zai"],1);
  cli(["apikey","zai","  "],1);
  assert.deepEqual(saved(),[]);
  assert.equal(cli(["apikey","zai","  "+secret+"  "]).trim(),"Saved local API key for zai");
  const [first]=saved();
  assert.equal(first.provider,"zai");
  assert.equal(first.data_json.key,secret);
  await server(async call=>{
    const connected=await call("?q=zai&connected=true");
    assert.equal(connected.total,1);
    assert.equal(connected.providers[0].id,"zai");
    await call("/apikey",{},400);
    await call("/apikey",{provider:"zai",api_key:" "},400);
    await call("/apikey",Buffer.from("{"),400);
    assert.deepEqual(await call("/apikey",{provider:"zai",api_key:secret+"-second"}),{ok:true,provider:"zai"});
    // Rust accepts a local key for custom IDs even when OAuth login is unavailable.
    await call("/apikey",{provider:unknown,api_key:secret+"-custom"});
    await call("/login",{provider:unknown},400);
  });
  const local=saved();
  assert.deepEqual(local.map(r=>r.data_json.key),[secret,secret+"-second",secret+"-custom"]);
  const list=cli(["list","--connected","--json"],0,rust);
  assert.ok(list.some(r=>r.id==="zai"&&r.connected));
});

compare("invalid login inputs and unknown sessions",async({cli,server,saved})=>{
  // CLI login starts a browser for supported OAuth flows. Only exercise errors there.
  cli(["login"],1);
  cli(["login",unknown],1);
  cli(["login","zai"],1);
  await server(async call=>{
    await call("/login",undefined,405);
    for(const input of [{},{provider:""},{provider:123},Buffer.from("{"),{provider:unknown},{provider:"zai"}])
      await call("/login",input,400);
    await call("/login/status",undefined,404);
    await call("/login/status?session_id=missing",undefined,404);
    await call("/login/code",{},400);
    await call("/login/code",{session_id:"missing",code:""},400);
    await call("/login/code",Buffer.from("{"),400);
  });
  assert.deepEqual(saved(),[]);
});

compare("manual OAuth start and status without exchange",async({server,saved})=>{
  const sessions=new Set(),states=new Set();
  await server(async call=>{
    // Only manual-only catalog entries. Parse the generated URL locally and never follow it.
    for(const provider of ["zai-coding-plan","gitlab-duo-agent","zai-coding-plan"]) {
      const pending=await call("/login",{provider});
      assert.equal(pending.provider_id,provider);
      assert.equal(pending.flow_kind,"oauth-code");
      assert.equal(pending.status,"pending");
      assert.ok(Number.isFinite(Date.parse(pending.created_at)));
      const id=pending.session_id;
      assert.match(id,/^[0-9a-f]{24}$/);
      assert.ok(!sessions.has(id));
      sessions.add(id);
      const auth=new URL(pending.auth_url);
      const params=auth.searchParams;
      const state=params.get("state");
      assert.match(state,/^[0-9a-f]{32}$/);
      assert.ok(!states.has(state));
      states.add(state);
      assert.equal(params.get("response_type"),"code");
      assert.equal(params.has("code_verifier"),false);
      const status=await call("/login/status?session_id="+id);
      assert.deepEqual(status,pending);
      if(provider==="zai-coding-plan") {
        assert.equal(auth.origin,"http://127.0.0.1:1");
        assert.equal(params.get("client_id"),"local-example");
        for(const code of ["","unpaired","test#not-matching","http://127.0.0.1:1/callback?code=test&state=wrong"])
          await call("/login/code",{session_id:id,code},400);
      } else {
        assert.equal(params.get("code_challenge_method"),"S256");
        assert.match(params.get("code_challenge"),/^[A-Za-z0-9_-]{43}$/);
        params.set("code_challenge","<challenge>");
      }
      params.set("state","<state>");
      for(const obj of [pending,status]) Object.assign(obj,{
        created_at:"<time>",session_id:"<session>",auth_url:auth.href,
      });
    }
  });
  assert.deepEqual(saved(),[]);
  await server(call=>call("/login/status?session_id="+[...sessions][0],undefined,404));
});
