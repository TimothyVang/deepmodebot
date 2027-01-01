// node native/blood/outcome_freeze.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/outcome_freeze.test.mjs --reference-only path/to/reference/dmb.exe
import {assertSpawned} from "./fixture.mjs";
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {existsSync,mkdirSync,readFileSync,readdirSync,writeFileSync} from "node:fs";
import {delimiter,dirname,join} from "node:path";
import test from "node:test";
import {blood,referenceOnly,rust,workspace} from "./live.test.mjs";

function compare(label,exercise,{scoring=false}={}) {
  test("verify-control outcome "+label,()=>{
    function scenario(binary) {
      const {repo,env,git}=workspace("freeze-"+label+(binary===rust?"-rust":"-blood"));
      env.PATH+=delimiter+dirname(process.execPath);
      const records=[];
      function write(name,text) {
        const path=join(repo,name);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,text);
      }
      function run(command,args=[],packet=null,status=0) {
        const argv=["verify-control","outcome-"+command,"--root",".",...args];
        const result=spawnSync(binary,argv,{cwd:repo,env,encoding:"utf8",input:JSON.stringify(packet),
          timeout:30000,windowsHide:true});
        assertSpawned(result);
        const {stdout,stderr}=result;
        assert.equal(result.status,status,[binary,...argv,stdout,stderr].join(" "));
        const output=status||command==="selftest"||command==="copy-deliverable"?stdout:JSON.parse(stdout);
        records.push({command,args,status,output,stderr});
        return output;
      }
      function files(dir) {
        const data={};
        function visit(path) {
          for (const entry of readdirSync(join(repo,dir,path),{withFileTypes:true})) {
            const name=path?path+"/"+entry.name:entry.name;
            if (entry.isDirectory()) visit(name);
            else data[name]=readFileSync(join(repo,dir,name),"utf8");
          }
        }
        visit("");
        records.push({dir,data});
        return data;
      }
      exercise({run,write,files,git,repo});
      return records;
    }
    if (scoring && !referenceOnly) {
      scenario(blood);
      return;
    }
    const expected=scenario(rust);
    if (!referenceOnly) assert.deepEqual(scenario(blood),expected);
  });
}

compare("git-state",({run,git,write})=>{
  const state=()=>run("git-state",["."]);
  assert.deepEqual(state(),{extra_worktrees:0,uncommitted:false,unmerged_branches:[]});
  const branch=git("branch","--show-current");
  git("switch","-qc","wip");
  write("example","only on wip");
  git("add","example");
  git("commit","-qm","Fixture change");
  git("switch","-q",branch);
  git("worktree","add","-q","../wip","wip");
  write("dirty","untracked");
  assert.deepEqual(state(),{extra_worktrees:1,uncommitted:true,unmerged_branches:["wip"]});
  run("git-state",[],null,2);
});

const artifacts={reply:"Candidate reply\n",actions:"Ran unit tests\n",patch:"Example diff\n"};
compare("copy-and-snapshot",({run,write,files,repo})=>{
  write("project/lib/index.js","first\r\nsecond\rthird\n");
  write("project/.omp/skills/given/SKILL.md","supplied");
  write("project/.omp/skills/added/SKILL.md","new");
  for (const name of [".git",".scratch",".worktrees","node_modules"]) write("project/"+name+"/ignore","ignored");
  mkdirSync(join(repo,".scratch","packs"),{recursive:true});
  assert.deepEqual(run("snapshot-tree",["project"]),{"lib/index.js":"first\nsecond\nthird\n"});
  run("copy-deliverable",["project",".scratch/plain","given"]);
  const copied=files(".scratch/plain");
  assert.deepEqual(copied,{".omp/skills/added/SKILL.md":"new","lib/index.js":"first\r\nsecond\rthird\n"});
  run("copy-deliverable",["--with-artifacts","project",".scratch/packs/a/repo","given"],artifacts);
  const pack=files(".scratch/packs/a");
  assert.equal(pack["reply.md"].trim(),"Candidate reply");
  assert.equal(pack["actions.txt"].trim(),"Ran unit tests");
  assert.equal(pack["diff.patch"].trim(),"Example diff");
  assert.equal(pack["repo/.omp/skills/added/SKILL.md"],"new");
  run("copy-deliverable",["project","project/.scratch/bad"],null,2);
  assert.ok(!existsSync(join(repo,"project/.scratch/bad")));
  run("snapshot-tree",[],null,2);
});

const original="export function twice(n) { return n; }\n";
const solved="export function twice(n) { return n * 2; }\n";
const header='import test from "node:test";\nimport assert from "node:assert/strict";\nimport {twice} from "../twice.mjs";\n';
const baseline=header+'test("zero",()=>assert.equal(twice(0),0));\n';
const extra=header+'test("negative",()=>assert.equal(twice(-3),-6));\n';
const checks=header+'test("maintain",()=>assert.equal(twice(0),0));\ntest("double",()=>assert.equal(twice(3),6));\n';

compare("node-tests",({run,write})=>{
  write("project/twice.mjs",original);
  write("project/test/basic.mjs",baseline);
  write("project/test/negative.mjs",extra);
  const node=(...files)=>run("node-tests",["project","10",...files]);
  assert.equal(node().exit,null);
  assert.equal(node("test/basic.mjs").pass,1);
  const report=node("test/basic.mjs","test/negative.mjs");
  assert.equal(report.exit,1);
  assert.equal(report.fail,referenceOnly?2:1);
  assert.equal(report.pass,referenceOnly?0:1);
  assert.equal(report.valid,!referenceOnly);
  assert.deepEqual(report.results.map(row=>[row.name,row.ok]),[["zero",true],["negative",false]]);
  run("node-tests",["project","0"],null,2);
  run("node-tests",["project","10","absent.mjs"],null,2);
},{scoring:true});

compare("freeze-grade-selftest",({run,write,files,repo})=>{
  const task="evals/outcome/tasks/fixture";
  const old=task+"/project";
  write(old+"/twice.mjs",original);
  write(old+"/test/basic.mjs",baseline);
  write(task+"/reference/twice.mjs",solved);
  write(task+"/hidden/oracle.mjs",checks);
  write("candidate/twice.mjs",solved);
  write("candidate/test/basic.mjs",baseline);
  write("candidate/test/new.mjs",extra);
  const oracle=run("freeze",[task]);
  assert.deepEqual(oracle.maintenance,["maintain"]);
  assert.deepEqual(oracle.fixes,["double"]);
  const selftest=run("selftest",["--task","fixture"]);
  assert.match(selftest,/selftest OK/);
  assert.ok(selftest.includes(`original:  hidden ${referenceOnly?0:1}/2`),selftest);
  run("selftest",["--task","Invalid"],null,1);
  run("freeze",[],null,2);
  const originalGrade=run("grade-tree",[old],oracle);
  assert.equal(originalGrade.approved,false);
  assert.equal(originalGrade.passed,referenceOnly?0:1);
  assert.equal(run("grade-tree",["candidate"],oracle).approved,true);
  run("grade-tree",["candidate"],{...oracle,digest:"changed"},2);
  const grade=run("grade-tree",["candidate",old,"--overlay-specs","test/new.mjs"],oracle);
  assert.equal(grade.hidden.approved,true);
  assert.equal(grade.specs_after.pass,2);
  assert.equal(grade.specs_on_old_code.pass,referenceOnly?0:1);
  assert.equal(grade.specs_on_old_code.fail,referenceOnly?2:1);
  assert.deepEqual(grade.specs_on_old_code.results.map(row=>[row.name,row.ok]),[["zero",true],["negative",false]]);
  mkdirSync(join(repo,".scratch","review"),{recursive:true});
  const staged=run("grade-and-stage",["candidate",old,".scratch/review/a/repo"],
    {oracle,supplied_skills:[],reply:artifacts.reply,actions:artifacts.actions});
  assert.deepEqual(staged.hidden,grade.hidden);
  assert.deepEqual(staged.specs_on_old_code,grade.specs_on_old_code);
  const pack=files(".scratch/review/a");
  assert.equal(pack["repo/twice.mjs"],solved);
  assert.match(pack["diff.patch"],/twice\.mjs/);
  assert.ok(!existsSync(join(repo,old,"test/new.mjs")));
  assert.ok(!readdirSync(join(repo,".scratch")).some(n=>/^(grade|oracle)-/.test(n)));
},{scoring:true});
