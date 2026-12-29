// node native/blood/proof.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/proof.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {chmodSync,mkdirSync,readFileSync,renameSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

const slug="small-sums";
const goal="1 + 1 + 1 = 3";
const dir=".scratch/formal-verification/"+slug;
const challenge="theorem pair : 1 + 1 = 2 := by sorry\nlemma triple : 2 + 1 = 3 := by sorry\n";
const solution="theorem pair : 1 + 1 = 2 := by rfl\nlemma triple : 2 + 1 = 3 := by rfl\n";

function compare(label,exercise) {
  test("proof "+label,()=>{
    function scenario(exe) {
      const {repo,env,git}=workspace("proof-"+label);
      const records=[];
      const read=path=>readFileSync(join(repo,path),"utf8");
      function write(path,body) {
        const target=join(repo,path);
        mkdirSync(dirname(target),{recursive:true});
        writeFileSync(target,body);
      }
      function run(args,status=0,{plain=false,alias=false,program=exe}={}) {
        const argv=[alias?"proof":"verify-proof",...args,...(plain?[]:["--json"])];
        const proc=spawnSync(program,argv,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[program,...argv,stdout,stderr].join(" "));
        const output=plain || !stdout.trim() ? stdout : JSON.parse(stdout);
        records.push({output,stderr,status});
        return output;
      }
      const target=["--root",repo,"--slug",slug];
      const dag=(action,args=[],...rest)=>run(["dag",action,...target,...args],...rest);
      function snapshot() {
        const data=JSON.parse(read(dir+"-dag.json"));
        records.push(data,read(dir+"-ledger.md"));
        return data;
      }
      exercise({run,repo,env,git,read,write,records,dag,target,snapshot});
      return {home:env.HOME,records:JSON.parse(JSON.stringify(records,(key,value)=>{
        if (key==="timestamp") {
          assert.ok(Number.isFinite(Date.parse(value)));
          return "<time>";
        }
        return value;
      }))};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    renameSync(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("audit",({run,write})=>{
  run([],2,{plain:true});
  run(["--help"],0,{plain:true});
  run(["help"],0,{plain:true,alias:true});
  run(["unknown"],2);
  run(["audit-static","--path"],2,{plain:true});
  run(["audit-static","--bad"],2);
  run(["audit-static","--path","absent"],1);
  const audit=["audit-static","--path","examples"];
  write("examples/valid.lean","/- sorry\n /- admit -/ -/\n-- native_decide\n"+solution);
  write("examples/sum.v","(* Axiom extra : 2 = 2.\nAdmitted. *)\nLemma pair : 1 + 1 = 2. Proof. reflexivity. Qed.\n");
  write("examples/sum.thy",'lemma pair: "(1::nat) + 1 = 2" by simp\n');
  write("examples/sum.tla","(* OMITTED *)\nTHEOREM 1+1=2 \\* OMITTED\n");
  write("examples/sum.smt2","(assert (= (+ 1 1) 2))\n(check-sat)\n");
  write("examples/sum.tex","$1 + 1 = 2$ % addition\n");
  write("examples/notes.md","sorry\n");
  write("examples/.scratch/ignore.lean","sorry\n");
  const clean=run(audit);
  assert.equal(clean.scanned_files,6);
  assert.ok(clean.valid);
  write("examples/invalid.lean","/- nested /- sorry -/\n admit -/\naxiom pair : 1 + 1 = 2\n"+
    "theorem triple : 2 + 1 = 3 := by sorry\nlemma four : 2 + 2 = 4 := by admit\n"+
    "theorem five : 2 + 3 = 5 := by native_decide\nunsafe def sum := 1 + 1\n");
  write("examples/sum.v","(* Admitted.\n*)\nAxiom pair : 1 + 1 = 2.\nLemma triple : 2 + 1 = 3. Admitted.\n");
  write("examples/sum.thy",'axiomatization where pair: "(1::nat) + 1 = 2"\nlemma triple: "(2::nat) + 1 = 3" sorry\n');
  write("examples/sum.tla","THEOREM 1 + 1 = 2\nPROOF OMITTED\n");
  const invalid=run(audit,1,{alias:true});
  assert.equal(invalid.findings.length,10);
  assert.equal(invalid.findings.find(item=>item.rule_id==="PROOF-LEAN-AXIOM").line,3);
  assert.deepEqual(run(["audit-static","--path","examples/invalid.lean"],1).findings,
    invalid.findings.filter(item=>item.file==="invalid.lean"));
  run(audit,1,{plain:true});
});

compare("alignment",({run,write})=>{
  const args=["audit-static","--challenge","problem.lean","--solution","answer.lean","--formalization","claims.yaml"];
  write("problem.lean",challenge);
  write("answer.lean",solution.replace("1 + 1","1  +\n 1"));
  write("claims.yaml","nl_statement: Small sums\nclaims:\n  - pair\n  - triple\n");
  assert.equal(run(args).scanned_files,1);
  run(args,0,{alias:true,plain:true});
  write("answer.lean","theorem pair : 2 + 1 = 3 := by sorry\n");
  write("claims.yaml","declaration: pair_extra\n");
  const failed=run(args,1);
  for (const snippet of ["statement mismatch","missing challenge declaration","PROOF-LEAN-SORRY","undocumented","provenance"]) {
    assert.ok(failed.comparator_errors.some(line=>line.includes(snippet)),snippet);
  }
  write("answer.lean",solution);
  write("claims.yaml","nl_statement: [\n");
  run(args,1);
  write("problem.lean","-- No declarations\n");
  run(["audit-static","--challenge","problem.lean","--solution","answer.lean"],1);
  run(["audit-static","--challenge","missing.lean","--solution","answer.lean"],1);
});

compare("dag",({run,write,read,dag,snapshot})=>{
  run(["dag"],2,{plain:true});
  run(["dag","unknown"],2);
  dag("status",[],2);
  dag("init",[],2);
  dag("init",["--goal",goal],0,{plain:true,program:rust});
  assert.deepEqual(dag("status",["--strict"],2).ready_leaves,["root_goal"]);
  const nodes=[{id:"pair",statement:"1 + 1 = 2"},{id:"next",statement:"2 + 1 = 3",status:"sorry_stub"},
    {id:"sum",statement:goal,depends_on:["pair","next"]}];
  const init=["--goal",goal,"--nodes-json","claims.json"];
  for (const invalid of [
    [{...nodes[0],depends_on:["missing"]}],
    [{...nodes[0],depends_on:["sum"]},nodes[1],nodes[2]],
    [{...nodes[0],status:"unknown"}],
    [{...nodes[0],status:"proved_dual_verified",receipt:"1 + 1 = 2",auditors:["Ann","ANN"]}],
  ]) {
    write("claims.json",JSON.stringify(invalid));
    dag("init",init,2);
  }
  write("claims.json",JSON.stringify(nodes));
  const first=dag("init",init,0,{alias:true});
  assert.deepEqual(first.ready_leaves,["next","pair"]);
  assert.deepEqual(first.sorry_stubs,["next"]);
  const update=(node,status,args=[],...rest)=>dag("update",["--node",node,"--status",status,...args],...rest);
  const before=snapshot();
  update("pair","kernel_verified",[],2);
  update("sum","proved_single",["--receipt",goal],2);
  update("pair","open",["--depends-on","sum"],2);
  assert.deepEqual(snapshot(),before);
  const single=update("pair","proved_single",["--auditor","Alice","--receipt","1 + 1 = 2"]);
  assert.deepEqual(single.pending_dual_audit,["pair"]);
  update("pair","proved_dual_verified",["--auditor","alice"],2);
  update("pair","proved_dual_verified",["--auditor","Ben"],0,{plain:true,alias:true});
  assert.deepEqual(update("next","falsified",["--statement","2 + 1 = 4"]).falsified,["next"]);
  const ready=update("next","kernel_verified",["--statement","2 + 1 = 3","--receipt","2 + 1 = 3"],0,{program:rust});
  assert.deepEqual(ready.ready_leaves,["sum"]);
  const final=update("sum","kernel_verified",["--depends-on","pair","next","--receipt",goal]);
  assert.ok(final.theorem_proved);
  assert.deepEqual(dag("status",["--strict"],0,{program:rust}),dag("status",["--strict"],0,{alias:true}));
  dag("status",[],0,{plain:true});
  assert.deepEqual(snapshot().nodes.pair.auditors,["Alice","Ben"]);
  assert.match(read(dir+"-ledger.md"),/THEOREM_PROVED/);
});

compare("able-to-fail",({run,write,read,target,repo,env,git})=>{
  env.GIT_AUTHOR_DATE=env.GIT_COMMITTER_DATE="2025-02-01T10:00:00Z";
  git("config","core.autocrlf","false");
  write("sum.cjs",[
    'const expected = Number(process.argv[2]);',
    'if (!Number.isInteger(expected)) { console.error("usage: sum NUMBER"); process.exit(2); }',
    'console.log("1 + 1 =",1 + 1);',
    'if (1 + 1 !== expected) process.exit(1);',
  ].join("\n"));
  const windows=process.platform==="win32";
  const script=windows?"sum.cmd":"sum-check";
  write(script,windows ? '@echo off\r\nset /a actual=1+1\r\nif "%1"=="--mutate" if not "%2"=="%actual%" exit /b 1\r\nexit /b 0\r\n'
    : '#!/bin/sh\nexpected=2\nif [ "$1" = "--mutate" ]; then expected=$2; fi\n[ "$((1+1))" = "$expected" ]\n');
  if (!windows) chmodSync(join(repo,script),0o755);
  git("add",".");
  git("commit","--amend","--reset-author","-qm","Arithmetic examples");
  const args=["able-to-fail",...target];
  run(["able-to-fail"],2);
  run(args,2);
  run(["able-to-fail","--root",repo,"--slug","Bad_Name","--script",script],2);
  const cmd='"'+process.execPath.replaceAll("\\","/")+'" sum.cjs ';
  const pair=(normal,changed)=>[...args,"--cmd",cmd+normal,"--mutate-cmd",cmd+changed,"--covered","sum.cjs",script];
  function check(argv,status=0) {
    const {receipt_path,...data}=run(argv,status,{alias:true});
    assert.equal(receipt_path,join(repo,dir+"-receipt.json"));
    assert.equal(data.sync_sha,git("rev-parse","--short","HEAD"));
    assert.deepEqual(JSON.parse(read(dir+"-receipt.json")),data);
    return data;
  }
  assert.deepEqual(check(pair(2,3)).covered_files,["sum.cjs",script]);
  assert.match(check(pair(2,2),1).errors[0],/VACUOUS_CHECK/);
  assert.match(check(pair(2,"wrong"),1).errors[0],/CLI_USAGE_ERROR/);
  assert.match(check(pair(3,3),1).errors[0],/clean verification command failed/);
  const scriptArgs=[...args,"--script",script,"--mutate-arg","3"];
  assert.deepEqual(check(scriptArgs).covered_files,[script]);
  run(scriptArgs,0,{plain:true});
});
