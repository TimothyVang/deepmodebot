// node native/blood/whitelabel.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/whitelabel.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {existsSync,mkdirSync,readFileSync,readdirSync,renameSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

const source={
  name:"cobaltbot",displayName:"Cobaltbot",slug:"cobaltbot",commandName:"cobalt",
  mainSkillName:"cobaltbot",stackSkillName:"cobalt-stack",envPrefix:"COBALTBOT",botTrigger:"@cobaltbot",
  tagline:"Check a patch",description:"Patch checks",author:{name:"Cora Blue",url:"https://authors.invalid/cora"},
  homepage:"https://blue.invalid/docs/",repo:"BlueWorks/cobaltbot",supportUrl:"https://blue.invalid/help",
  colors:{primary:"#132435",accent:"#0022ee",surface:"#ffffff",background:"#fafafa",text:"#111111",muted:"#666666"},
  logo:"logo.svg",favicon:"favicon.svg",
};
const destination={
  ...source,name:"Owl Review",displayName:'Owl & "Pine" <Review>',slug:"owl-review",commandName:"owl",
  mainSkillName:"owls",stackSkillName:"owl-stack",envPrefix:"OWL",botTrigger:"/owl-bot",
  tagline:"Look twice",description:"A fresh review",author:{name:"Otto Green",url:"https://green.invalid/otto/"},
  homepage:"https://owl.invalid",repo:"GreenGroup/owl-review",supportUrl:"https://owl.invalid/help",
  logo:"art/mark.svg",favicon:"art/tab.svg",
};

function files(root) {
  if (!existsSync(root)) return null;
  return Object.fromEntries(readdirSync(root,{recursive:true,withFileTypes:true})
    .filter(entry=>entry.isFile())
    .map(entry=>{
      const path=join(entry.parentPath,entry.name);
      return [path.slice(root.length+1).replaceAll("\\","/"),readFileSync(path)];
    }));
}

function compare(label,exercise) {
  test("whitelabel "+label,()=>{
    function scenario(exe) {
      const {repo,env}=workspace("wl-"+label);
      const out=join(env.HOME,"output");
      const brand=join(env.HOME,"kit","brand.json");
      const records=[];
      function write(file,data,root=repo) {
        const path=join(root,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,typeof data==="string"||Buffer.isBuffer(data)?data:JSON.stringify(data,null,2)+"\n");
      }
      write("brand/brand.json",source);
      write("brand/logo.svg","<svg>old logo</svg>");
      write("brand/favicon.svg","<svg>old icon</svg>");
      write("brand.json",destination,dirname(brand));
      write(destination.logo,"<svg>new logo</svg>",dirname(brand));
      write(destination.favicon,"<svg>new icon</svg>",dirname(brand));
      function run(args,status=0,{plain=false,alias=false}={}) {
        const argv=[...(alias?["dev"]:[]),"whitelabel","--src",repo,...args,...(plain?[]:["--json"])];
        const proc=spawnSync(exe,argv,{cwd:repo,env,input:"",encoding:"utf8",timeout:30000,windowsHide:true});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[exe,...argv,stdout,stderr].join(" "));
        const output=plain||!stdout.trim()?stdout:JSON.parse(stdout);
        records.push({output,status,stderr});
        return output;
      }
      const build=["--brand",brand,"--out",out,"--no-media"];
      exercise({repo,out,brand,write,run,build,read:file=>readFileSync(join(out,file),"utf8")});
      assert.deepEqual(JSON.parse(readFileSync(join(repo,"brand/brand.json"),"utf8")),source);
      return {home:env.HOME,records,tree:files(out)};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    // Reuse the same absolute paths in CLI output with a fresh source and destination.
    renameSync(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood),expected);
  });
}

compare("build",({repo,out,write,run,build,read})=>{
  const plugin="plugins/cobaltbot/";
  const readme="# cobaltbot\n\nA cobaltbot plugin. /cobaltbot:cobalt /cobaltbot:review @cobaltbot\n"+
    "![Demo](docs/images/pr-19-thread.gif)\nA real run, not a mock-up: an upstream run\n"+
    "**Has it merged a real PR on its own?** Yes.\n\n![A real run of checks](sample.svg)\n";
  write("README.md",readme);
  write(plugin+"commands/cobalt.md","name: cobalt\n`/cobalt` `$cobaltbot` skill://cobaltbot skill://cobalt-stack\n");
  write(plugin+"skills/cobaltbot/assets/github-app/brand.json",{retain:42});
  write(plugin+"skills/cobalt-stack/SKILL.md","name: cobalt-stack\n");
  for (const name of ["claude","antigravity"]) write(plugin+"."+name+"-plugin/plugin.json",{version:"1.2.3"});
  for (const name of ["claude","omp"]) write("."+name+"-plugin/marketplace.json",{metadata:{},plugins:[{},{}]});
  write("bin/export_cobaltbot.py","COBALTBOT_CONFIG_DIR = 'export_cobaltbot.py'\r\n");
  write("urls.txt",["BlueWorks/cobaltbot","blueworks",source.homepage,"blue.invalid/docs",source.author.url,
    source.author.name,source.supportUrl,"name@cobaltbot2","xcobaltbotx"].join("\n"));
  write("docs/index.html",'<p>Cobaltbot</p>\n<script type="application/ld+json">{"title":"Cobaltbot"}</script>');
  write("docs/badge.svg","<svg>Cobaltbot</svg>");
  write("data.json",{title:"Cobaltbot"});
  write("docs/images/install.cast",'{"title": "dmb github-app install --check (local)"}\n"gh logged in as demo"\n"[ok] app demo already configured"\n"installed on example"\n');
  const license="Original copyright Cora Blue\r\n";
  write("LICENSE",license);
  write("NOTICE.md","Original `plugins/cobaltbot/skills/cobaltbot/`\n");
  write("legal/LICENSE.txt",license);
  const evidence="docs/evidence/cobaltbot/report.txt";
  write(evidence,"cobaltbot original\r\n");
  const excluded=[".git","node_modules",".scratch",".worktrees","__pycache__",".venv","target"];
  for (const dir of excluded.slice(1)) write(dir+"/dummy.txt","cobaltbot");
  excluded.push("docs/images/pr-19-thread.gif","docs/images/rebrand-original.png");
  for (const path of excluded.slice(-2)) write(path,"unpublished");
  const binary=[Buffer.from("/cobalt\0"),Buffer.from([255,...Buffer.from("/cobalt")])];
  binary.forEach((data,i)=>write("bin/"+i+".bin",data));

  const plan=run([...build,"--dry-run"]);
  assert.equal(plan.mode,"dry-run");
  assert.ok(plan.renamed_paths>=6);
  assert.match(run([...build,"--dry-run"],0,{plain:true,alias:true}),/OK \(dry-run\)/);
  assert.ok(!existsSync(out));
  const result=run([...build,"--apply"]);
  assert.deepEqual(result,{...plan,mode:"apply",leftovers:[]});
  assert.equal(readFileSync(join(repo,"README.md"),"utf8"),readme);
  assert.match(read("README.md"),/An Owl Review plugin\. \/owl-review:owl \/owl-review:review \/owl-bot/);
  assert.match(read("README.md"),/how-it-works\.gif/);
  assert.doesNotMatch(read("README.md"),/real run|real PR/);
  assert.match(read("docs/images/install.cast"),/example output/);
  assert.equal(read("plugins/owl-review/commands/owl.md"),"name: owl\n`/owl` `$owls` skill://owls skill://owl-stack\n");
  assert.equal(read("bin/export_owl_review.py"),"OWL_CONFIG_DIR = 'export_owl_review.py'\r\n");
  assert.equal(JSON.parse(read("data.json")).title,destination.displayName);
  assert.match(read("data.json"),/\\u003cReview>/);
  assert.match(read("docs/badge.svg"),/&amp;.*&lt;Review&gt;/);
  const html=read("docs/index.html");
  assert.match(html,/&amp;.*&lt;Review&gt;/);
  assert.equal(JSON.parse(html.match(/<script[^>]*>(.*?)<\/script>/)[1]).title,destination.displayName);
  assert.equal(JSON.parse(read("plugins/owl-review/.antigravity-plugin/plugin.json")).displayName,destination.displayName);
  assert.equal(JSON.parse(read("plugins/owl-review/skills/owls/assets/github-app/brand.json")).mention,"/owl-bot");
  assert.equal(JSON.parse(read(".omp-plugin/marketplace.json")).plugins[1].source,"./plugins/owl-review");
  assert.equal(read("brand/logo.svg"),"<svg>new logo</svg>");
  assert.equal(read("brand/favicon.svg"),"<svg>new icon</svg>");
  assert.equal(JSON.parse(read("brand/brand.json")).homepage,"https://owl.invalid/");
  assert.ok(read("LICENSE").startsWith(license));
  assert.match(read("LICENSE"),/Otto Green/);
  assert.match(read("NOTICE.md"),/plugins\/owl-review\/skills\/owls\//);
  assert.equal(read("legal/LICENSE.txt"),license);
  assert.equal(read(evidence),"cobaltbot original\r\n");
  for (const file of excluded) assert.ok(!existsSync(join(out,file)),file);
  binary.forEach((data,i)=>assert.deepEqual(readFileSync(join(out,"bin/"+i+".bin")),data));
  const check=["--check","--out",out];
  assert.deepEqual(run(check),{ok:true,leftovers:[]});
  assert.match(run(check,0,{plain:true}),/OK: 0 leftovers/);
  write("cobaltbot.txt","ok\nCoBaLtBoT\nCora Blue\n",out);
  write("foo.md","BlueWorks\n",out);
  const dirty=run(check,1);
  assert.equal(dirty.ok,false);
  assert.ok(dirty.leftovers.includes("cobaltbot.txt: name in path"));
  assert.ok(dirty.leftovers.includes('cobaltbot.txt:2: "CoBaLtBoT"'));
  assert.deepEqual(run(check,1,{plain:true}).trim().split(/\r?\n/),dirty.leftovers);
});

compare("leftovers",({write,run,build})=>{
  write("report.txt","CoBaLtBoT\n");
  assert.deepEqual(run(build,1).leftovers,['report.txt:1: "CoBaLtBoT"']);
});

compare("structured-data",({write,run,build,out})=>{
  write("docs/index.html",'<script type="application/ld+json">{"broken":}</script>');
  assert.equal(run([...build,"--dry-run"]).mode,"dry-run");
  assert.ok(!existsSync(out));
  run([...build,"--apply"],2);
});

compare("plain",({brand,out,run,read})=>{
  const message=run(["--brand",brand,"--out",out,"--no-check"],0,{plain:true});
  assert.match(message,/OK \(apply\)/);
  assert.match(read("brand/.whitelabel-build"),/Built by dmb whitelabel/);
});

compare("refusals",({repo,out,brand,write,run,build})=>{
  run([],2);
  run(["--help"],0,{plain:true});
  run(["--brand",brand,"--out",join(repo,"generated"),"--apply","--no-media"],2);
  assert.ok(!existsSync(join(repo,"generated")));
  for (const invalid of [
    {slug:"Invalid"},{commandName:"!"},{envPrefix:"lower"},{botTrigger:"missing-prefix"},
    {repo:"unknown"},{homepage:"local"},{author:{name:"",url:"https://example.invalid"}},
    {colors:{...source.colors,text:"red"}},{logo:"missing.svg"},{name:"COBALTBOT Edition"},
    {displayName:"é".repeat(31)},
  ]) {
    write("brand.json",{...destination,...invalid},dirname(brand));
    run([...build,"--dry-run"],2);
  }
  write("brand.json",destination,dirname(brand));
  write("cobaltbot.txt","old");
  write("owl-review.txt","new");
  run([...build,"--dry-run"],2);
  assert.ok(!existsSync(out));
});
