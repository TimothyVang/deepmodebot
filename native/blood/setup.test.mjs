// node native/blood/setup.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/setup.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {existsSync,lstatSync,mkdirSync,readdirSync,readFileSync,realpathSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import {DatabaseSync} from "node:sqlite";
import test from "node:test";
import {blood,rust,referenceOnly,workspace,moveFolder} from "./live.test.mjs";

const config=".deepmodebot/models.json";
const ci=".deepmodebot/ci.yml";
const policy=".deepmodebot/policy.xml";
const sim=".deepmodebot/sim.json";
const memory=".scratch/deepmode-memory.db";
const hook=".git/hooks/pre-commit";
const dependabot=".github/dependabot.yml";
const instructions=["AGENTS.md","CLAUDE.md",".omp/RULES.md"];
const generated=[ci,policy,sim,...instructions];

function compare(label,exercise) {
  test("setup "+label,()=>{
    function scenario(exe) {
      const {repo,env,git}=workspace("setup-"+label);
      assert.ok(lstatSync(join(repo,".git")).isDirectory());
      assert.equal(realpathSync(git("rev-parse","--show-toplevel")),realpathSync(repo));
      assert.equal(realpathSync(git("rev-parse","--absolute-git-dir")),realpathSync(join(repo,".git")));
      env.DEEPMODEBOT_NOTIFY_SINK=join(env.HOME,"notifications.jsonl");
      git("config","core.autocrlf","false");
      const records=[];
      const exists=file=>existsSync(join(repo,file));
      const read=file=>readFileSync(join(repo,file),"utf8");
      function write(file,text) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,text);
      }
      function capture(files) {
        const snapshot=Object.fromEntries(files.map(f=>[f,f.endsWith(".json")?JSON.parse(read(f)):read(f)]));
        records.push(snapshot);
        return snapshot;
      }
      function run(args,status=0,{plain=false,program=exe}={}) {
        const argv=plain ? args : [...args,"--json"];
        const result=spawnSync(program,argv,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if (result.error) throw result.error;
        const {stdout,stderr}=result;
        assert.equal(result.status,status,[program,...argv,stdout,stderr].join(" "));
        const output=plain || !stdout.trim() ? stdout : JSON.parse(stdout);
        records.push({output,stderr,status});
        return output;
      }
      const project=(args=[],...rest)=>run(["project-setup","--root",repo,...args],...rest);
      const model=(cmd,args=[],...rest)=>run(["model-setup",cmd,"--root",repo,...args],...rest);
      const init=(args=[],...rest)=>run(["init",...args],...rest);
      exercise({repo,env,git,write,read,exists,capture,records,run,project,model,init});
      if (exists(memory)) {
        const db=new DatabaseSync(join(repo,memory),{readOnly:true});
        try {
          const notes=db.prepare("SELECT key,kind,priority,content,tags,source,content_hash,tokens_est FROM memories ORDER BY key").all();
          assert.equal(notes.length,1);
          assert.equal(notes[0].key,"project:ci-gate");
          records.push(notes);
        } finally {
          db.close();
        }
      }
      return {home:env.HOME,records:JSON.parse(JSON.stringify(records,(key,value)=>{
        if (key==="proposed_at") {
          assert.ok(Number.isFinite(Date.parse(value)));
          return "<time>";
        }
        return value;
      }))};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("project",({project,run,repo,write,exists,read,capture})=>{
  run(["project-setup","--help"],0,{plain:true});
  for (const flag of ["--bad","--root","--root="]) run(["project-setup",flag],2,{plain:true});
  assert.equal(project(["--check"],1).initialized,false);
  project(["--check"],1,{plain:true});
  assert.ok(!exists(ci) && !exists(memory));
  const agents="# Team notes\n\n```md\n<!-- deepmodebot:begin -->\n```\n";
  write("AGENTS.md",agents);
  write("CLAUDE.md","@AGENTS.md\nKeep the owner notes.\n");
  write(".omp/RULES.md","Before\n<!-- deepmodebot:begin -->\nObsolete\n<!-- deepmodebot:end -->\nAfter\n");
  write("package.json",JSON.stringify({scripts:{lint:"eslint .",test:"node --test",typecheck:"tsc"}}));
  write("Cargo.toml",'[package]\nname = "sample"\nversion = "0.1.0"\n');
  write("go.mod","module example.invalid/sample\n");
  write("pyproject.toml","[tool.ruff]\n[tool.mypy]\n[tool.pytest.ini_options]\n");
  write("scripts/check.py","print('local fixture')\n");
  write(".agents/skills/verify-example/SKILL.md","# Example checks\n");
  write("app/index.html","<h1>Reports</h1>\n");
  const first=project(["--dependabot"]);
  assert.equal(first.root,repo);
  assert.equal(first.db,join(repo,memory));
  assert.ok(exists(memory) && !exists(hook));
  assert.match(read(ci),/dmb gate ui --root . --fail-on-p1/);
  assert.ok(read("AGENTS.md").includes(agents.trim()));
  assert.equal(read("CLAUDE.md"),"@AGENTS.md\nKeep the owner notes.\n");
  assert.ok(!read(".omp/RULES.md").includes("Obsolete"));
  const files=[...generated,dependabot];
  const saved=capture(files);
  assert.equal(project(["--check"],0,{program:rust}).initialized,true);
  assert.deepEqual(project(["--dependabot"]).actions,[]);
  assert.deepEqual(capture(files),saved);
  run(["project-setup","--root="+repo,"--check"],0,{plain:true});
  write(ci,read(ci)+"# owner configuration\n");
  write("TASTE.md","# Design\n");
  write("UX_RULES.md","# Controls\n");
  project(["--check"],1);
  project([],0,{plain:true});
  assert.match(read(ci),/# owner configuration/);
  capture(files);
});

compare("hooks",({project,read,write,git,exists,capture})=>{
  const install=["--install-hooks"];
  const initial=project([],0,{program:rust});
  assert.ok(initial.ok);
  assert.equal(project(["--check"]).initialized,true);
  git("config","core.hooksPath",".githooks");
  assert.match(project(install).actions.join("\n"),/core\.hooksPath/);
  assert.ok(!exists(hook));
  git("config","--unset","core.hooksPath");
  assert.match(project(install).actions.join("\n"),/installed .*pre-commit/);
  assert.match(read(hook),/dmb gate slop --root . --staged/);
  const first=capture([hook]);
  project(install);
  assert.deepEqual(capture([hook]),first);
  const custom="#!/bin/sh\n# Existing custom hook\n";
  write(hook,custom);
  assert.match(project(install).actions.join("\n"),/custom hook/);
  write(".husky/pre-commit","# Configured elsewhere\n");
  assert.match(project(install).actions.join("\n"),/hook manager/);
  assert.equal(read(hook),custom);
});

compare("bootstrap-tests",({project,write,exists})=>{
  const verify=["--verify-bootstrap-tests"];
  project(verify,0,{plain:true});
  write("node_modules/pkg/ignored.js","module.exports = 1;\n");
  project(verify,0,{plain:true});
  write("src/main.js","module.exports = 42;\n");
  project(verify,1,{plain:true});
  write("tests/main.js","require('node:assert').equal(require('../src/main'),42);\n");
  project(verify,1,{plain:true});
  assert.ok(!exists(ci));
  for (const marker of ["<!-- deepmodebot:begin -->","<!-- deepmodebot:end -->"]) {
    write("AGENTS.md",marker+"\n");
    project(["--check"],1);
    project([],1);
  }
});

compare("owner",({repo,write,read,git,project,init,exists,records})=>{
  const original="# Owner rules\nKeep changes local.\n";
  const digest=createHash("sha256").update(original).digest("hex");
  const store=".deepmodebot/rules";
  write("AGENTS.md",original);
  write(store+"/approved/"+digest,original);
  write(store+"/ledger.json",JSON.stringify({version:2,approved:{"AGENTS.md":digest},
    history:[{at:"2026-01-02T03:04:05Z",action:"init",items:1}]}));
  git("add",".");
  git("commit","-qm","Owner baseline");
  const result=init([repo]);
  assert.equal(result.actions.filter(action=>action.startsWith("proposed ")).length,4);
  assert.equal(read("AGENTS.md"),original);
  assert.ok(!exists(policy) && !exists("GLOSSARY.md"));
  const folder=store+"/proposals";
  const files=readdirSync(join(repo,folder)).filter(name=>name.endsWith(".json")).sort();
  assert.equal(files.length,4);
  records.push(files.map(name=>JSON.parse(read(folder+"/"+name))));
  project(["--check"],1,{program:rust});
});

compare("init",({repo,init,read,write,capture,exists,records,git})=>{
  init(["--help"],0,{plain:true});
  init([repo,"--check"],1);
  init(["--root="+repo,"--verify-bootstrap-tests"],0,{plain:true});
  assert.ok(!exists("GLOSSARY.md") && !exists(ci));
  write("src/report.js","module.exports = 'sample';\n");
  write("docs/guide.md","# Notes\n");
  git("add","src","docs");
  const first=init([repo],0,{plain:true});
  assert.match(first,/deepmodebot init/);
  assert.match(records.at(-1).stderr,/folder structure:/);
  assert.match(read("AGENTS.md"),/`src\/` \| \{one job\}/);
  const files=[...generated,"GLOSSARY.md"];
  const initial=capture(files);
  init(["--root",repo,"--check"],0,{program:rust});
  init(["--root="+repo]);
  assert.deepEqual(capture(files),initial);
  write("tests/report.js","require('../src/report');\n");
  git("add","tests");
  init([]);
  assert.match(read("AGENTS.md"),/`tests\/` \| \{one job\}/);
  capture(files);
});

compare("models",({run,model,repo,exists,read,write,capture})=>{
  const defaults=model("inspect");
  assert.equal(defaults.defaults_version,3);
  assert.deepEqual(model("detect"),defaults);
  assert.deepEqual(run(["model-setup","--root="+repo]),defaults);
  assert.ok(!exists(config));
  for (const [budget,tier] of [["large","xhigh"],["medium","high"],["small","medium"]]) {
    const plan=model("plan",["--budget",budget]);
    assert.equal(plan.roles.bug_fix,"claude-opus-5-5-"+tier+"-fast");
  }
  const flags=["--budget=medium","--set","bug-fix=custom-high","--set=judgment and prose=inherit-parent",
    "--set","arena runners=custom-high, custom-low"];
  write(".agents/skills/verify-example/SKILL.md","# Verify fixture\n");
  const plan=model("plan",flags);
  assert.ok(plan.has_verify_skill);
  assert.equal(plan.roles.bug_fix,"custom-high");
  assert.deepEqual(model("write",flags),plan);
  const first=capture([config]);
  assert.deepEqual(first[config].roles,plan.roles);
  assert.deepEqual(model("inspect",[],0,{program:rust}),model("inspect"));
  model("write",flags,0,{plain:true});
  assert.deepEqual(capture([config]),first);
  const original=read(config);
  for (const args of [["--budget","tiny"],["--set","missing"],["--set","unknown=auto"]]) model("plan",args,2);
  model("unknown",[],2,{plain:true});
  const invalid=["--set","arena cross-judge pool=auto,gemini-4-neon-high","--set","bug_fix=claude-opus-5-5-max-fast"];
  assert.ok(model("plan",invalid,1).errors.length>=2);
  model("write",invalid,2);
  model("write",["--set","arena_cross_judge_pool=gpt-5-high,gpt-5-low"],2,{plain:true});
  assert.ok(model("plan",["--available","custom-high,custom-low"],1).needs_choice.length);
  assert.equal(read(config),original);
});

compare("migration",({model,write,capture})=>{
  write(config,JSON.stringify({defaults_version:1,budget:"unlimited",roles:{
    "hardest tasks":"claude-opus-5-5-xhigh-fast","bug-fix":"grok-4-high",
    "judgment and prose":"inherit-parent","arena runners":["claude-fable-5-2-high","claude-opus-5-5-high-fast","gemini-4-neon-high"],
    "arena cross-judge pool":["claude-fable-5-2-high","claude-opus-5-5-high-fast","gemini-4-pro-high"],
  }}));
  const migrated=model("plan");
  assert.ok(migrated.dropped_roles.includes("hardest tasks"));
  assert.equal(migrated.budget,"large");
  assert.equal(migrated.roles.judgment_and_prose,"inherit-parent");
  model("write",[],0,{program:rust});
  const saved=capture([config]);
  assert.deepEqual(model("inspect").roles,saved[config].roles);
  model("write");
  assert.deepEqual(capture([config]),saved);
  write(config,"{");
  model("inspect",[],2);
});
