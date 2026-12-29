// node native/blood/review_reproduce.test.mjs --reference-only path/to/reference/dmb.exe
// node native/blood/review_reproduce.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync} from "node:fs";
import {join} from "node:path";
import test from "node:test";
import {blood, referenceOnly, rust, workspace} from "./live.test.mjs";

const sha = bytes => createHash("sha256").update(bytes).digest("hex");
const digest = data => sha(JSON.stringify(data, (_, value) =>
  value && typeof value === "object" && !Array.isArray(value)
    ? Object.fromEntries(Object.keys(value).sort().map(key => [key, value[key]]))
    : value));

function buildVerifier(root) {
  const cwd = join(root,"verifier");
  mkdirSync(cwd);
  const script = join(cwd,process.platform === "win32" ? "check-label.exe" : "check-label");
  writeFileSync(join(cwd,"package.blood"),'Package { name: "fixture", version: "0.0.1", entry: "fixture.main" }');
  writeFileSync(join(cwd,"main.blood"),String.raw`namespace fixture
pub fn main() -> u8 needs { std.sys.Fs,std.sys.Stdio,std.sys.Env } fails { std.sys.IoError } {
    let args = std.os.args()
    if args.len() != 4 || args[0] != "--worktree" || args[2] != "--test-id" { return 2 }
    let tree = args[1]
    let raw = std.sys.Fs.read_text("$tree/labels.json") ?? { return 2 }
    let labels = std.json.Value.parse(raw) ?? { return 2 }
    let menu = labels.get("menu") ?? { return 2 }
    let passed = (menu.get("save") ?? .Null).as_str() == .Some("Save")
    let id = std.json.encode(args[3])
    std.sys.Stdio.write_out("{\"schema\":1,\"test_id\":$id,\"passed\":$passed}\n")?
    0
}
`);
  const built = spawnSync("blood",["build","-o",script],{cwd,encoding:"utf8",windowsHide:true,timeout:120000});
  if (built.error) throw built.error;
  assert.equal(built.status,0,built.stdout+built.stderr);
  return script;
}

test("review-reproduce checks approvals, cleans snapshots and issues interoperable review receipts",()=>{
  const {repo,env,git} = workspace("review-reproduce");
  const root = env.HOME;
  const work = join(root,".worktrees","review-evidence");
  const write = (name,value)=>{
    const bytes = typeof value === "string" ? value : JSON.stringify(value,null,2)+"\n";
    writeFileSync(join(root,name),bytes);
    return sha(bytes);
  };
  git("config","core.autocrlf","false");
  function commit(label) {
    write("repo/labels.json",{menu:{save:label}});
    git("add","labels.json");
    git("commit","-qm","Label the button "+label);
    return git("rev-parse","HEAD");
  }
  const base = commit("Save");
  const head = commit("Svae");
  const before = git("worktree","list","--porcelain");
  const case_id = "button-label";
  const finding = {path:"labels.json",message:"Save is misspelled in the menu"};
  const finding_sha256 = digest(finding);
  const expected_bugs = ["save-typo"];
  const corpus = {schema:1,cases:[{id:case_id,kind:"bug",expected_bugs}]};
  write("corpus.json",corpus);
  const identity = {corpus_sha256:digest(corpus),model_requested:"fixture",model_observed:"fixture",
    mode:"offline",cli:"fixture",settings:{}};
  const run_sha256 = write("run.json",{...identity,corpus_path:"corpus.json",
    context_bindings:{[case_id]:{base,head}},results:[{case_id,status:"valid",findings:[finding]}]});
  write("adjudication.json",{...identity,run_sha256,cases:[{case_id,status:"valid",expected_bugs,
    findings:[{finding,finding_sha256,adjudication:"true_positive",maps_to:expected_bugs[0],
      rationale:"The head spelling differs from the expected Save label."}]}]});

  const script = buildVerifier(root);
  const script_sha256 = sha(readFileSync(script));
  const test_id = "save-label";
  const verifier = {schema:1,base,head,finding_sha256,test_id,script,script_sha256};
  write("verifier.json",verifier);
  const staticChecks = [
    {type:"text_contains",path:"README.md",text:"Local fixture"},
    {type:"json_equals",path:"labels.json",pointer:"/menu/save",expected:"Save"},
  ];
  const plan = {schema:1,base,head,case_id,finding_sha256,
    commands:[...staticChecks,{type:"consumer_verifier",test_id}]};
  const approve = (name,data)=>{
    write(name,data);
    return ["--plan",name,"--approve-sha256",digest(data)];
  };
  const approved = approve("plan.json",plan);
  const staticOnly = approve("static.json",{...plan,commands:staticChecks});
  const missing = approve("missing.json",{...plan,commands:[{...staticChecks[0],path:"absent.txt"}]});
  const stale = approve("stale.json",{...plan,head:base});
  const consent = ["--verifier","verifier.json","--verifier-approve-sha256",digest(verifier)];
  const common = ["review-reproduce","run.json","--repo","repo"];
  const engines = referenceOnly ? [["rust",rust]] : [["rust",rust],["blood",blood]];
  const invoke = (exe,args,code=0)=>{
    const result = spawnSync(exe,["verify-control",args[0],"--root",root,...args.slice(1)],{
      cwd:root,env,input:"",encoding:"utf8",windowsHide:true,timeout:45000,
    });
    if (result.error) throw result.error;
    const {status,stdout,stderr} = result;
    assert.equal(status,code,[exe,...args,stdout,stderr].join(" "));
    if (existsSync(work)) assert.deepEqual(readdirSync(work),[],"temporary snapshots must be removed");
    if (code === 2) {
      assert.equal(stdout,"");
      return stderr.trim();
    }
    assert.equal(stderr,"");
    return JSON.parse(stdout);
  };
  const receipts = [];
  let shared;
  for (const [engine,exe] of engines) {
    const out = ".scratch/"+engine+"-receipt.json";
    const reproduce = (args,code)=>invoke(exe,[...common,...args],code);
    for (const [args,message] of [
      [approved.slice(0,2),"--approve-sha256 is required"],
      [[...approved.slice(0,-1),"0".repeat(64)],"operator approval must equal the canonical plan SHA-256"],
      [approved,"consumer execution requires matching independent verifier approval"],
      [[...approved,...consent.slice(0,-1),"0".repeat(64)],"consumer execution requires matching independent verifier approval"],
      [[...staticOnly,...consent],"verifier authorization supplied without a consumer command"],
      [stale,"reproduction must match the pinned review context binding"],
    ]) {
      assert.equal(reproduce([...args,"--out",out],2),"error: "+message);
      assert.ok(!existsSync(join(root,out)));
    }
    const observations = reproduce(staticOnly,1);
    assert.equal(observations.status,"inconclusive");
    assert.equal(observations.actionable,false);
    assert.deepEqual(observations.base_outcomes,[[true,true],[true,true]]);
    assert.deepEqual(observations.head_outcomes,[[true,false],[true,false]]);
    const blocked = reproduce(missing,1);
    assert.equal(blocked.status,"blocked");
    assert.equal(blocked.blocker.kind,"input_unavailable");
    assert.equal(blocked.blocker.message,"required probe input is missing: absent.txt");
    for (const {receipt_sha256,...data} of [observations,blocked]) {
      assert.equal(receipt_sha256,digest(data));
    }
    shared ??= {observations,blocked};
    assert.deepEqual({observations,blocked},shared);
    assert.equal(git("rev-parse","HEAD"),head);
    assert.equal(git("status","--porcelain","-uall"),"");
    assert.equal(git("worktree","list","--porcelain"),before);
    // The historical CLI can score native receipts but cannot run a native verifier.
    if (engine === "rust") continue;
    const receipt = reproduce([...approved,...consent,"--out",out],0);
    assert.equal(receipt.status,"reproduced");
    assert.equal(receipt.actionable,true);
    assert.equal(receipt.run_sha256,run_sha256);
    assert.deepEqual(receipt.base_outcomes,[[true,true,true],[true,true,true]]);
    assert.deepEqual(receipt.head_outcomes,[[true,false,false],[true,false,false]]);
    assert.deepEqual(JSON.parse(readFileSync(join(root,out),"utf8")),receipt);
    const {receipt_sha256,...data} = receipt;
    assert.equal(receipt_sha256,digest(data));
    receipts.push({out});
    assert.equal(git("rev-parse","HEAD"),head);
    assert.equal(git("status","--porcelain","-uall"),"");
    assert.equal(git("worktree","list","--porcelain"),before);
    assert.equal(sha(readFileSync(script)),script_sha256);
  }
  let referenceMetrics;
  for (const {out} of receipts) {
    for (const [,exe] of engines) {
      const metrics = invoke(exe,["review-reliability","run.json","adjudication.json","--reproduction",out]);
      assert.equal(metrics.reproduction_coverage,1);
      assert.equal(metrics.reproducibility,1);
      assert.equal(metrics.reproduced_positive_findings,1);
      assert.deepEqual(metrics.reproduction_statuses,{blocked:0,fixed:0,inconclusive:0,reproduced:1});
      referenceMetrics ??= metrics;
      assert.deepEqual(metrics,referenceMetrics);
    }
  }
});
