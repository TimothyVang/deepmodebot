// node native/blood/dev.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/dev.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {existsSync,lstatSync,mkdirSync,readFileSync,realpathSync,writeFileSync} from "node:fs";
import {dirname,join,sep} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace,moveFolder} from "./live.test.mjs";

function compare(label,exercise) {
  test("dev "+label,()=>{
    function scenario(exe) {
      const {repo,env,git}=workspace("dev-"+label);
      assert.ok(lstatSync(join(repo,".git")).isDirectory());
      assert.equal(realpathSync(git("rev-parse","--show-toplevel")),realpathSync(repo));
      const records=[];
      const exists=file=>existsSync(join(repo,file));
      const read=file=>readFileSync(join(repo,file),"utf8");
      function write(file,body) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof body==="string" ? body : JSON.stringify(body,null,2)+"\n");
      }
      function run(command,args=[],status=0,{plain=false,alias=false,program=exe}={}) {
        const argv=[...(alias?["dev"]:[]),command,...args,...(plain?[]:["--json"])];
        if (args.includes("--fix")) assert.equal(args[args.indexOf("--root")+1],repo);
        if (command==="eval-routing") {
          assert.ok(args.some(arg=>["--help","--dry-run","--predictions"].includes(arg)));
        }
        const proc=spawnSync(program,argv,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[program,...argv,stdout,stderr].join(" "));
        const output=plain || !stdout.trim() ? stdout : JSON.parse(stdout);
        records.push({output,status,stderr});
        return output;
      }
      exercise({repo,write,read,exists,records,run,historical:exe===rust});
      return {home:env.HOME,records};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

const catalog=readFileSync(new URL("./upstream.blood",import.meta.url),"utf8");
const [,reviewName]=catalog.match(/^priv const REPO_REVIEW_TOOL: str = r"([^"]+)"/m);

compare("upstream names",({write,run,records,historical})=>{
  const path="native/blood/upstream.blood";
  const declaration=catalog.split(/\r?\n/).find(line=>line.startsWith("priv const WF_PLUGIN:"));
  assert.ok(declaration);
  write(path,catalog);
  // The pre-port checker flags all eight declarations. Blood exempts only
  // the exact declarations in upstream.blood. Verify each contract before
  // comparing the additional violations and all other report fields.
  const baseline=run("check",[],historical ? 1 : 0);
  const declarations=catalog.split(/\r?\n/).flatMap((line,index)=>
    line.startsWith("priv const ") ? [path+":"+(index+1)+": banned name"] : []);
  assert.equal(declarations.length,8);
  assert.equal(baseline.ok,!historical);
  assert.deepEqual(baseline.problems.map(msg=>msg.split(' "')[0]),historical ? declarations : []);
  const initial=records.pop();
  assert.equal(initial.stderr,"");
  write(path,catalog+"\n// "+reviewName+"\n"+declaration+" // "+reviewName+"\n");
  write("native/blood/other.blood",declaration+"\n");
  write("native/blood/fixture.test.mjs","// "+reviewName+"\n");
  const report=run("check",[],1);
  const {problems}=report;
  assert.deepEqual(problems.filter(p=>baseline.problems.includes(p)),baseline.problems);
  const additional=problems.filter(p=>!baseline.problems.includes(p));
  records[records.length-1].output={...report,problems:additional};
  assert.equal(additional.filter(msg=>msg.startsWith(path+":") && msg.includes("banned name")).length,2);
  for(const file of ["other.blood","fixture.test.mjs"]) {
    assert.ok(problems.some(msg=>msg.startsWith("native/blood/"+file+":1: banned name")));
  }
});

const sample="---\nname: demo\ndescription: A short demo skill\n---\n# Demo\n";
compare("check",({run,repo,write})=>{
  const check=(...args)=>run("check",...args);
  check(["--help"],0,{plain:true});
  check(["--root"],2,{plain:true});
  check(["--root","--fix-invalid"],2);
  check(["--unknown"],2);
  const skill="plugins/demo/skills/demo/SKILL.md";
  const marketplace=".agents/plugins/marketplace.json";
  const plugin="plugins/demo/.codex-plugin/plugin.json";
  write(skill,sample);
  write(plugin,{name:"demo",description:"Demo plugin",version:"1.0.0"});
  write(marketplace,{metadata:{version:"1.0.0"},plugins:[{name:"demo",source:{path:"plugins/demo"},version:"1.0.0"}]});
  assert.deepEqual(check(),{root:repo,ok:true,notes:[],fixed:[],problems:[]});
  check(["--root",repo],0,{alias:true,plain:true});
  write("AGENTS.md","# Instructions\n");
  assert.equal(check().notes.length,1);
  write(marketplace,{metadata:{version:"1.0.0"},plugins:[
    {name:"demo",version:"1.1.0",source:"missing",policy:{authentication:"NONE"}}]});
  write(plugin,{name:"WrongName",version:"1.2.3",logo:"missing.svg"});
  write("plugins/demo/hooks.json",{before:"unexpected scalar"});
  write("plugins/demo/mcp_config.json",{mcpServers:[]});
  write("plugins/demo/agents/review.md","# Agent\n");
  write("plugins/demo/agents/review/agent.md","# Duplicate\n");
  write(skill,sample+"See references/not-found.md and overview.md#usage.\n");
  write(".omp/skills/another/SKILL.md","# Missing metadata\n");
  write(".agents/skills/other/SKILL.md",sample);
  write("notes.md",reviewName+"\n"+"é".repeat(381)+"\n");
  write(".scratch/ignored.md",reviewName+"\n");
  const report=check(["--root",repo],1,{alias:true});
  for (const issue of ["version mismatch","authentication","kebab-case","missing description","mcpServers",
    "duplicates","broken link","anchor link","missing frontmatter","banned name","762 bytes"]) {
    assert.ok(report.problems.some(message=>message.includes(issue)),issue);
  }
  assert.ok(report.problems.every(message=>!message.includes(".scratch")));
  check([],1,{plain:true});
});

const brand={
  name:"Demo",displayName:"Demo Review",slug:"demo",commandName:"demo",mainSkillName:"demo",
  stackSkillName:"demo-stack",envPrefix:"DEMO",botTrigger:"@demo",tagline:"Review changes",
  description:"Local test documentation",author:{name:"Example",url:"https://example.invalid/author/"},
  homepage:"https://example.invalid/docs",repo:"example/demo",supportUrl:"https://example.invalid/support",
  colors:{primary:"#132435",accent:"#0022ee",surface:"#ffffff",background:"#fafafa",text:"#111111",muted:"#666666"},
  logo:"logo.svg",favicon:"icon.svg",
};

compare("docs",({repo,run,write,read,exists,records})=>{
  const docs=(...args)=>run("llms-full",...args);
  const src="brand/brand.json";
  const dest="docs/llms-full.txt";
  const refs="plugins/demo/skills/demo/references/";
  const root=["--root",repo];
  docs(["--help"],0,{plain:true,alias:true});
  write(src,{...brand,slug:"Invalid!"});
  docs(root,2);
  write(src,brand);
  docs(root,2);
  write("brand/logo.svg","<svg/>\n");
  write("brand/icon.svg","<svg/>\n");
  write("docs/guide.md","# Documentation\n");
  docs(root,1);
  for (const file of ["flows","techniques/github-app","techniques/pr-conversation","techniques/issue-conversation"]) {
    write(refs+file+".md"," \r\n# "+file+"\r\n\r\nRésumé — notes\r\n ");
  }
  assert.ok(docs([...root,"--check"],1).changed);
  assert.ok(!exists(dest));
  const initial=docs(["--brand",src,...root],0,{alias:true});
  const body=read(dest);
  assert.equal(initial.bytes,Buffer.byteLength(body));
  assert.equal(initial.path,repo+sep+dest);
  assert.ok(!body.includes("\r"));
  assert.equal(body.split("\nSource: ").length,6);
  records.push(body);
  assert.equal(docs(["--check"],0,{program:rust}).changed,false);
  write(dest,body.replaceAll("\n","\r\n"));
  docs(["--check"],0,{plain:true});
  write("README.md","# Updated documentation\n");
  docs(["--check"],1);
  assert.match(run("check",root,1).problems.join("\n"),/embedded files are stale/);
  assert.deepEqual(run("check",[...root,"--fix"],0,{alias:true}).fixed,[dest]);
  assert.match(read(dest),/# Updated documentation/);
  records.push(read(dest));
  assert.equal(docs(["--check"]).changed,false);
  write(dest,read(dest).replace("/blob/main/README.md","/blob/main/absent.md"));
  assert.equal(run("check",[...root,"--fix"],1).fixed.length,0);
  write(dest,body.replace("example/demo/blob/main/","example/wrong/blob/main/"));
  run("check",root,1);
  write(src,{...brand,colors:{...brand.colors,accent:"blue"}});
  docs(root,2);
});

compare("routing",({run,write,read,records})=>{
  const route=(...args)=>run("eval-routing",...args);
  const skillPath="plugins/deepmodebot/skills/deepmodebot/SKILL.md";
  const casesPath="evals/routing/cases.json";
  const cases=[
    {id:"small",route:"bug-fix",size:"S",request:"Fix this typo."},
    {id:"medium",route:"review",size:"M",context:"Local override",request:"Review this diff."},
    {id:"large",route:"architecture",size:"L",request:"Plan a module split."},
    {id:"skip",route:"none",size:"none",request:"Say hello."},
    {id:"absent",route:"docs",size:"S",request:"Add a note."},
  ];
  route(["--help"],0,{plain:true});
  write(skillPath,sample);
  write(casesPath,{context:"Fixture context",cases});
  const dry=route(["--dry-run"],0,{alias:true});
  assert.equal(dry.cases,5);
  assert.equal(dry.skill_sha256,createHash("sha256").update(sample).digest("hex"));
  assert.match(dry.prompts[0].prompt,/Fixture context/);
  assert.match(dry.prompts[1].prompt,/Local override/);
  const filter=["--only","skip","--only","medium"];
  const selected=route([skillPath,"--cases",casesPath,...filter,"--dry-run"]);
  assert.deepEqual(selected.prompts.map(p=>p.id),["medium","skip"]);
  route(["--dry-run","--only","large"],0,{plain:true});
  assert.equal(route(["--only","missing","--dry-run"]).cases,0);
  const predictions=["--predictions","predictions.json"];
  write("predictions.json",{
    small:{route:"**Bug Fix**",size:"s"},
    medium:'Earlier {"route":"other"}\nFinal {"route":"skill://demo/Review.md","size":"L"}',
    large:"No route available",skip:{route:"none"},
  });
  const report=route([...predictions,"--out","result.json"]);
  assert.deepEqual(report.scores,{cases:5,route:3,size:2,both:2});
  assert.equal(report.results[4].answer,null);
  const saved=JSON.parse(read("result.json"));
  assert.deepEqual(saved,report);
  records.push(saved);
  route([...predictions,...filter],0,{plain:true,alias:true});
  write("predictions.json","{");
  route(predictions,1);
  write(casesPath,{cases:[{id:"bad",size:"XL"}]});
  route(["--dry-run"],1);
  write(casesPath,"{");
  route(["--dry-run"],1);
});
