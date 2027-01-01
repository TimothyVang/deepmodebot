// node native/blood/gate.test.mjs .scratch/dmb-blood.exe [dmb]
// --reference-only validates the disposable fixtures against Rust.
import assert from "node:assert/strict";
import {assertSpawned} from "./fixture.mjs";
import {spawnSync} from "node:child_process";
import {existsSync, mkdirSync, readFileSync, realpathSync, symlinkSync, unlinkSync, writeFileSync} from "node:fs";
import {fileURLToPath} from "node:url";
import {dirname, join} from "node:path";
import test from "node:test";
import {rust, blood, referenceOnly, workspace} from "./live.test.mjs";

function compare(name, exercise) {
  test("gate " + name, t => {
    const context = workspace("gate-" + name.split(" ")[0]);
    const invoke = exe => {
      const results = [];
      function run(args, status=0, input="", topLevel=false) {
        const proc = spawnSync(exe,topLevel ? args : ["gate",...args],{
          cwd:context.repo, env:context.env, input, encoding:"utf8", windowsHide:true, timeout:30000,
        });
        assertSpawned(proc);
        const {stdout,stderr} = proc;
        assert.equal(proc.status,status,[exe,...args,stdout,stderr].join(" "));
        results.push({status:proc.status,stdout,stderr});
        return {stdout,stderr};
      }
      exercise(run, context, exe===rust?"rust":"blood", t);
      return results;
    };
    const reference = invoke(rust);
    if (!referenceOnly) assert.deepEqual(invoke(blood),reference);
  });
}

compare("standalone defaults, version, flags and unknown command",(run,context)=>{
  context.env.DMB_INVOKED_AS = "dmb-gate";
  const version = run(["--version"],0,"",true);
  assert.match(version.stdout,/^dmb-gate \d+\./);
  assert.deepEqual(run(["-V"],0,"",true),version);
  assert.deepEqual(run([],0,"",true),run(["slop"],0,"",true));
  assert.deepEqual(run(["--json"],0,"",true),run(["slop","--json"],0,"",true));
  assert.match(run(["no-command"],2,"",true).stderr,/unknown subcommand/);
});

compare("quality aliases and implicit spec verdict",run=>{
  for(const alias of ["quality","code-quality","codequality"]) {
    const help = run([alias,"--help"]);
    assert.match(help.stdout,/dmb-gate quality/);
    assert.deepEqual(run([alias,"--help"],0,"",true),help);
  }
  for(const alias of ["spec","spec-rubric"]) {
    const verdict = run([alias,"verdict","--json"],1);
    assert.equal(JSON.parse(verdict.stdout).verdict,"NO_SPEC_BOARD");
    assert.deepEqual(run([alias,"--json"],1),verdict);
    assert.match(run([alias,"status"],1).stdout,/No active/);
  }
});

compare("usage and invalid flags",run=>{
  for (const command of ["map","guard"]) {
    assert.match(run([command,"--help"]).stdout,/Usage: dmb gate/);
    for(const args of [["unexpected"],["--unknown"],["--root"],["--root","--help"],[command==="map"?"--out":"--path"]]) {
      assert.match(run([command,...args],2).stderr,/Usage: dmb gate/);
    }
  }
});

compare("guard checks stdin and explicit targets",(run,{repo,env})=>{
  for(const input of ["","  \n","{}","null",JSON.stringify({input:{Path:"src/new.rs"}})]) {
    assert.deepEqual(run(["guard"],0,input),{stdout:"",stderr:""});
  }
  assert.match(run(["guard"],2,"{").stderr,/malformed stdin JSON/);
  run(["guard","--root",repo,"--path","README.md"],0,"{");
  run(["guard","--path","sub/../new.rs"]);
  for(const path of ["sub/../../outside/file.rs","../repo-other/probe.rs",join(env.HOME,"outside","file.rs")]) {
    assert.match(run(["guard","--path",path],2).stderr,/outside project root/);
  }
  for(const input of [{file_path:"../out.rs"},{arguments:{TargetFile:"../out.rs"}},
    {tool_input:{input:{path:"../out.rs"}}},{file_path:"../out.rs",path:"inside.rs"}]) {
    assert.match(run(["guard"],2,JSON.stringify(input)).stderr,/BLOCKED/);
  }
});

compare("extras allow configured sibling roots only",(run,{repo,env})=>{
  const extra = join(env.HOME,"other project");
  mkdirSync(extra,{recursive:true});
  const config = join(repo,".deepmodebot.json");
  writeFileSync(config,"{");
  run(["guard","--path","../shared/src.rs"],2);
  writeFileSync(config,JSON.stringify({extraWriteRoots:[" ../shared ",false,"",extra]}));
  run(["guard","--path","../shared/src.rs"]);
  run(["guard"],0,JSON.stringify({tool_input:{Path:join(extra,"src.rs")}}));
  run(["guard","--path","../shared-other/src.rs"],2);
  run(["guard","--path","../shared/../other/src.rs"],2);
});

compare("map symbols, JSON and nested output",(run,{repo,git},label)=>{
  const sources = {
    "src/lib.rs":["pub struct Node<T> {}\r\npub enum State {}\r\npub async fn serve() {}\r\n  fn helper() {}",["Node","State","serve","helper"]],
    "src/main.go":["type Map[K comparable] struct{}\nfunc (m Map) Lookup() {}\n",["Map","Lookup"]],
    "module.py":["class Unit:\n    def ignored(): pass\nasync def café(): pass\n",["Unit","café"]],
    "app.tsx":["export function Page<T>() {}\n",["Page"]],
    "utils.ts":["export async function load() {}\n",["load"]],
    "tool.mjs":["export class Runner {}\n",["Runner"]],
    "long.js":[Array.from({length:34},(_,i)=>"function f"+i+"() {}\n").join(""),Array.from({length:32},(_,i)=>"f"+i)],
    "big.rs":["fn skipped() {}\n"+" ".repeat(512000),[]],
  };
  for(const [path,[text]] of Object.entries({...sources,"target/build.rs":["fn ignore() {}"],"notes.txt":["fn ignored() {}"]})) {
    const filename = join(repo,path);
    mkdirSync(dirname(filename),{recursive:true});
    writeFileSync(filename,text);
  }
  const branch = git("branch","--show-current");
  const output = join("artifacts",label,"map.json");
  const {stdout} = run(["map","--root",repo,"--json","--out",output]);
  assert.equal(readFileSync(join(repo,output),"utf8"),stdout.trimEnd());
  const map = JSON.parse(stdout);
  assert.equal(map.branch,branch);
  assert.equal(map.files,Object.keys(sources).length);
  assert.equal(map.symbols,Object.values(sources).reduce((sum,[,names])=>sum+names.length,0));
  assert.deepEqual(map.entries.map(e=>e.path).sort(),Object.keys(sources).sort());
  for(const entry of map.entries) {
    const [text,symbols] = sources[entry.path];
    assert.deepEqual(entry.symbols,symbols);
    assert.equal(entry.bytes,Buffer.byteLength(text));
    assert.equal(entry.lines,entry.path==="big.rs"?0:text.trimEnd().split("\n").length);
  }
  assert.equal(run(["map"]).stdout.trim(),"dmb-gate map: branch="+branch+" files="+map.files+" symbols="+map.symbols);
  assert.match(run(["map","--out",repo],1).stderr,/failed to write/);
  assert.match(run(["map","--out",join("README.md","map.json")],1).stderr,/failed to create/);
});

compare("detached empty map",(run,{git})=>{
  git("checkout","--detach","-q");
  assert.equal(run(["map"]).stdout.trim(),"dmb-gate map: branch=detached files=0 symbols=0");
  assert.deepEqual(JSON.parse(run(["map","--json"]).stdout).entries,[]);
});

function seed(root, files) {
  for (const [path,content] of Object.entries(files)) {
    const target = join(root,path);
    mkdirSync(dirname(target),{recursive:true});
    writeFileSync(target,content);
  }
}

compare("cleanup dry-run, removal and preserved directories",(run,{repo},label,t)=>{
  // --apply is restricted to this test's fresh, disposable Git repository.
  const scratch = realpathSync(fileURLToPath(new URL("../../.scratch/",import.meta.url)));
  const root = realpathSync(repo);
  assert.equal(dirname(dirname(dirname(root))),scratch);
  assert.equal(dirname(root),join(dirname(dirname(root)),"gate-cleanup"));
  assert.equal(root,join(dirname(root),"repo"));
  const command = ["cleanup","--root",root];
  const targets = {
    "a.pyc":"one","src/b.pyc":"two","src/__pycache__/a.pyc":"a",
    "src/__pycache__/nested/record":"abc",".pytest_cache/state":"ok",
    "src/.mypy_cache/record":"cache","src/.ruff_cache/state":"x",
  };
  const keep = {
    "src/live.py":"source","file.pyc.txt":"notes","node_modules/test.pyc":"node",
    "src/target/.ruff_cache/data":"built",".venv/module.pyc":"venv",
    "src/venv/module.pyc":"venv",".worktrees/app/__pycache__/cache":"worktree",
  };
  // Recreate every target before each executable's run.
  seed(root,{...targets,...keep});
  const sibling = join(dirname(root),"sibling");
  seed(sibling,{"linked.pyc":"external"});
  const link = join(root,"linked");
  if (label==="rust") {
    symlinkSync(sibling,link,process.platform==="win32"?"junction":"dir");
    t.after(()=>unlinkSync(link));
  }
  assert.equal(realpathSync(link),realpathSync(sibling));
  const intact = files=>{
    for(const [path,content] of Object.entries(files)) assert.equal(readFileSync(join(root,path),"utf8"),content);
  };
  assert.match(run(command).stdout,/dry-run.*6 cache target/);
  assert.match(run([...command,"--apply","--dry-run"]).stdout,/dry-run.*6 cache target/);
  run([...command,"--apply","--unknown"],2);
  const dry = JSON.parse(run([...command,"--dry-run","--json"]).stdout);
  assert.equal(dry.apply,false);
  assert.equal(dry.removed,0);
  assert.equal(dry.count,6);
  assert.equal(dry.bytes,18);
  assert.deepEqual(dry.targets.map(t=>t.path).sort(),
    [".pytest_cache","a.pyc","src/.mypy_cache","src/.ruff_cache","src/__pycache__","src/b.pyc"]);
  intact({...targets,...keep});
  const applied = JSON.parse(run([...command,"--apply","--json"]).stdout);
  assert.deepEqual(applied,{...dry,apply:true,removed:6});
  for(const path of dry.targets) assert.equal(existsSync(join(root,path.path)),false);
  intact(keep);
  assert.match(run([...command,"--apply"]).stdout,/0 cache target.*removed 0/);
  assert.equal(readFileSync(join(link,"linked.pyc"),"utf8"),"external");
  intact(keep);
});

compare("skills default discovery and relative selections",(run,{repo})=>{
  const base = join(repo,"plugins","deepmodebot","skills");
  const check = ["skill-check"];
  const header = "---\r\nname: main\r\ndescription: Demo\r\n---\r\n";
  seed(base,{
    "main/SKILL.md":header+"`./references/group/intro.md` `skill://other/SKILL.md` `assets/*.json`",
    "main/references/group/intro.md":"Run `node scripts/task.mjs`",
    "main/scripts/task.mjs":"// example",
    "other/SKILL.md":"---\nname: other\ndescription: Another\n---\n",
  });
  assert.match(run(check).stdout,/2 skill\(s\) validated/);
  const one = JSON.parse(run([...check,"--root",base,"main","--json"]).stdout);
  assert.equal(one.skills,1);
  assert.equal(one.ok,true);
  assert.deepEqual(one.problems,[]);
  run([...check,join(base,"main"),join(base,"other")]);
  run([...check,"--root"],2);
  run([...check,"--unknown"],2);
  const none = JSON.parse(run([...check,"--root",base,"--json"],1).stdout);
  assert.deepEqual(none.problems,["no skill directories found"]);
});

compare("invalid skill frontmatter, paths and sibling references",(run,{repo})=>{
  const base = join(repo,"custom");
  seed(base,{
    "broken/SKILL.md":"---\nname: broken\n---\n`assets/a.json` `assets/a.json` `skill://missing` `skill://other/absent.md`",
    "broken/references/sub/doc.md":"`bash scripts/missing.sh` `assets/<example>.json`",
    "other/SKILL.md":"# Missing frontmatter\n",
    "big/SKILL.md":"---\n"+"é".repeat(12000),
  });
  const check = ["skill-check","--root",base,"broken","other","big","absent"];
  const result = JSON.parse(run([...check,"--json"],1).stdout);
  assert.equal(result.ok,false);
  assert.equal(result.skills,4);
  assert.equal(result.problems.length,9);
  const report = result.problems.join("\n");
  for (const match of [/frontmatter missing/,/unknown sibling skill/,/missing sibling target/,
    /references\/sub\/doc.md/,/missing YAML frontmatter/,/24004 bytes/,/unclosed YAML/,/missing SKILL.md/]) {
    assert.match(report,match);
  }
  assert.equal(result.problems.filter(p=>p.includes("assets/a.json")).length,1);
  assert.match(run(check,1).stdout,/9 problem/);
});
