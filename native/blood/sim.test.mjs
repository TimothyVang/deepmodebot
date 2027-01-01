// node native/blood/sim.test.mjs .scratch/dmb-blood.exe [dmb]
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {existsSync,mkdirSync,readFileSync,unlinkSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {rust,blood,referenceOnly,workspace,moveFolder} from "./live.test.mjs";

const store = ".deepmodebot/sim.json";
const receipt = ".scratch/sim/read-receipt.json";
const proposal = id=>".scratch/sim/proposals/"+id+".json";
const shard = id=>".deepmodebot/sim/shards/"+id+".json";
const hash = text=>createHash("sha256").update(text).digest("hex");
const cause = "Premature completion without evidence";
const edit = ["--what","Require executed evidence before completion in AGENTS.md.",
  "--domain","coding","--benchmark","sample","--policy","local","--predicted","t1,t2"];
const first = [...edit,"--root-cause",cause,"--files","./AGENTS.md","AGENTS.md"];
const trials = ["--passed","1","--total","2","--fixed","t1"];

function compare(label,exercise) {
  test("SIM "+label,()=>{
    const name = "sim-"+label.split(" ")[0];
    function scenario(exe) {
      const {repo,env,git} = workspace(name);
      const records = [];
      git("config","core.autocrlf","false");
      function write(file,text) {
        const path = join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,text);
      }
      function commit() {
        git("add","-A");
        git("commit","-qm","Fixture snapshot");
      }
      const read = file=>readFileSync(join(repo,file),"utf8");
      function stored(file) {
        const data = JSON.parse(read(file));
        records.push(data);
        return data;
      }
      function call(args,status,json,program=exe) {
        const res = spawnSync(program,args,{cwd:repo,env,input:"",encoding:"utf8",timeout:30000,windowsHide:true});
        if(res.error) throw res.error;
        const {stdout,stderr} = res;
        assert.equal(res.status,status,[program,...args,stdout,stderr].join(" "));
        const output = json ? JSON.parse(stdout) : stdout;
        records.push({status,output,stderr});
        return status===2 ? stderr : output;
      }
      function sim(cmd,args=[],{status=0,text=false,gate=false,program=exe}={}) {
        const json = !text && status!==2;
        const flags = json ? (cmd==="read" ? ["--format","json"] : ["--json"]) : [];
        return call([...(gate?["gate"]:[]),"sim",cmd,"--root",repo,...args,...flags],status,json,program);
      }
      const slop = (status,args=[])=>call(["gate","slop","--root",repo,"--json","--no-linters",...args],status,true);
      write(".gitignore","/.scratch/\n");
      write("AGENTS.md","# Instructions\n");
      exercise({sim,repo,read,stored,write,commit,git,slop});
      return {home:env.HOME,records:JSON.parse(JSON.stringify(records,(key,value)=>{
        if(key==="created_epoch") {
          assert.ok(Number.isFinite(value) && value>0);
          return "<time>";
        }
        if(key==="read_at") {
          assert.ok(Number.isFinite(Date.parse(value)));
          return "<time>";
        }
        return value;
      }))};
    }
    const expected = scenario(rust);
    if(referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("lifecycle, sharded history and merged reads",({sim,stored,read,commit,write})=>{
  assert.equal(sim("status").exists,false);
  assert.equal(sim("check").enforced,false);
  const init = sim("init");
  assert.equal(init.created,true);
  assert.equal(hash(read(store)),init.sha256);
  assert.equal(sim("init").created,false);
  assert.match(sim("init",[],{text:true}),/exists/);
  commit();
  assert.deepEqual(sim("read").problems,[]);
  assert.equal(stored(receipt).role,"proposer");
  const staged = sim("propose",first);
  assert.match(staged.proposal_id,/^r1-s1-[0-9a-f]{10}$/);
  assert.deepEqual(staged.files,["AGENTS.md"]);
  assert.deepEqual(staged.predicted,["t1","t2"]);
  assert.deepEqual(stored(proposal(staged.proposal_id)),staged);
  write("AGENTS.md","# Instructions\nReport executed checks.\n");
  const result = sim("record",["--proposal-id",staged.proposal_id,...trials]);
  assert.match(result.problem_id,/^P-[0-9a-f]{8}$/);
  assert.equal(result.updated_sim,true);
  assert.equal(hash(read(store)),init.sha256);
  const attempt = stored(shard(staged.proposal_id)).attempt;
  assert.deepEqual(attempt.fixed,["t1"]);
  assert.deepEqual(attempt.missed,["t2"]);
  assert.equal(stored(proposal(staged.proposal_id)).status,"recorded");
  assert.equal(stored(receipt).sim_sha256,result.sim_sha256);
  assert.equal(stored(receipt).role,"recorder");
  assert.equal(sim("status").read_receipt_fresh,true);
  assert.equal(sim("check",[],{gate:true}).ok,true);
  const merged = sim("read",[],{program:rust});
  assert.deepEqual(merged.problems[0].attempts,[attempt]);
  assert.match(sim("read",["--format","markdown"],{text:true}),/AGENTS\.md/);
  assert.match(sim("read",["--role","selector"],{text:true}),/role="selector"/);
  const repeat = [...edit,"--files","AGENTS.md","--problem",result.problem_id,"--round","2","--sample","retry","--proposal-id","follow-up"];
  assert.match(sim("propose",repeat,{text:true}),/follow-up/);
  sim("record",["--proposal","follow-up","--accepted","--passed","2","--total","2","--fixed","t1","t2"]);
  assert.equal(sim("status",[],{program:rust}).attempts,2);
  assert.match(sim("status",[],{text:true}),/problems=1 attempts=2/);
  // Shards merge by filename. The explicit follow-up sorts before r1-s1-*.
  assert.deepEqual(sim("read").problems[0].attempts.map(a=>a.round),[2,1]);
});

compare("staged coverage, secondary harness and slop integration",({sim,slop,write,commit,git})=>{
  sim("init");
  write("CLAUDE.md","# Instructions\n");
  commit();
  write("AGENTS.md","# Instructions\nReport executed checks.\n");
  git("add","AGENTS.md");
  const staged = ["--staged","--base","HEAD"];
  const missing = sim("check",staged,{status:1,gate:true});
  assert.equal(missing.findings[0].rule,"sim-missing-update");
  assert.deepEqual(sim("check",[...staged,"--advisory"]),missing);
  assert.match(sim("check",staged,{status:1,text:true}),/BLOCKED/);
  assert.ok(slop(1,["--staged"]).findings.some(f=>f.rule==="sim-missing-update"));
  sim("propose",first);
  const accepted = sim("record",trials);
  assert.equal(sim("check").ok,true);
  assert.equal(sim("check",staged,{status:1}).ok,false);
  git("add",shard(accepted.proposal_id));
  assert.equal(sim("check",staged).ok,true);
  assert.equal(slop(0,["--staged"]).ok,true);
  write("CLAUDE.md","# Instructions\nCheck the fixture.\n");
  const second = sim("check",[],{status:1});
  assert.ok(second.findings.some(f=>f.rule==="sim-missing-update" && f.file==="CLAUDE.md"));
  assert.ok(slop(1).findings.some(f=>f.rule==="sim-missing-update" && f.file==="CLAUDE.md"));
  assert.equal(sim("check",staged).ok,true);
});

compare("transfer provenance, stale read and history protection",({sim,read,stored,commit,repo})=>{
  sim("init");
  sim("propose",first);
  const result = sim("record",trials);
  commit();
  for(const mode of ["full","problem-only","none"]) {
    const dest = ".scratch/"+mode+".json";
    const transfer = sim("transfer",["--from",store,"--to",dest,"--mode",mode,"--into","target","--source-arm","origin",
      "--domain","coding","--policy","next","--benchmark","second"]);
    assert.equal(transfer.sha256,hash(read(dest)));
    const data = stored(dest);
    assert.equal(data.carried_from.source_sha256,result.sim_sha256);
    assert.equal(data.problems.length,mode==="none"?0:1);
    if(mode!=="none") assert.equal(data.problems[0].attempts.length,mode==="full"?1:0);
  }
  unlinkSync(join(repo,receipt));
  assert.match(sim("propose",first,{status:2}),/read the current SIM/);
  sim("read");
  assert.equal(sim("propose",[...first,"--proposal-id","unaccepted"]).problem_id,result.problem_id);
  const rejected = sim("record",["--no-accepted","--proposal-id","unaccepted"]);
  assert.equal(rejected.updated_sim,false);
  assert.equal(stored(proposal("unaccepted")).status,"rejected");
  assert.equal(sim("status").sha256,result.sim_sha256);
  unlinkSync(join(repo,shard(result.proposal_id)));
  assert.ok(sim("check",[],{status:1}).findings.some(f=>f.rule==="sim-history-tamper"));
});

compare("policy, malformed inputs and rejected attempts",({sim,repo,write,commit,stored})=>{
  write(".deepmodebot/policy.xml",'<policy><!-- <sim required="true"/> --></policy>');
  assert.equal(sim("check").enforced,false);
  write(".deepmodebot/policy.xml",'<policy><sim required="true" paths="custom/*.md" exclude="custom/skip.md"/></policy>');
  assert.equal(sim("check",[],{status:1}).findings[0].rule,"sim-missing-store");
  sim("init");
  commit();
  const selected = sim("check",["--files","custom/one.md,custom/skip.md","src/main.rs"],{status:1});
  assert.deepEqual(selected.harness_files_changed,["custom/one.md"]);
  for(const [cmd,args,reason] of [
    ["propose",[...first,"--split","held_out"],/evolve/],
    ["propose",[...first,"--what","short"],/15/],
    ["propose",[...first,"--problem","unknown"],/does not exist/],
    ["propose",[...first,"--files","**"],/wildcard/],
    ["propose",[...first,"--files","../outside"],/repo-relative/],
    ["record",trials,/proposal/],
    ["transfer",[],/--from/],
    ["transfer",["--from",store,"--mode","unknown"],/mode/],
    ["check",["--bad"],/unknown argument/],
  ]) assert.match(sim(cmd,args,{status:2}),reason);
  sim("propose",[...first,"--proposal-id","example"]);
  for(const args of [["--passed","3","--total","2"],[...trials,"--missed","t1"],[...trials,"--missed"]]) {
    assert.ok(sim("record",args,{status:2}));
    assert.equal(existsSync(join(repo,shard("example"))),false);
  }
  const data = stored(proposal("example"));
  write(proposal("example"),JSON.stringify({...data,what:"A changed edit after staging."}));
  assert.match(sim("record",trials,{status:2}),/edited after staging/);
  write(shard("malformed"),"{");
  assert.equal(sim("check",[],{status:1}).findings[0].rule,"sim-schema-invalid");
});
