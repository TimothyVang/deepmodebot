// node native/blood/guardrails.test.mjs .scratch/dmb-blood.exe [dmb]
// --reference-only checks Rust behavior in isolated repositories.
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {rust,blood,referenceOnly,workspace} from "./live.test.mjs";

function compare(name,exercise) {
  test("guardrails "+name,()=>{
    const {repo,env,git} = workspace("guardrails-"+name.split(" ")[0]);
    git("config","core.autocrlf","false");
    function write(file,text) {
      const path = join(repo,file);
      mkdirSync(dirname(path),{recursive:true});
      writeFileSync(path,text);
    }
    function invoke(exe) {
      const records = [];
      function run(status,command,...args) {
        const flags = ["gate","guardrails",command,"--root",repo,"--no-linters",...args];
        const proc = spawnSync(exe,flags,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if(proc.error) throw proc.error;
        const {stdout,stderr} = proc;
        assert.equal(proc.status,status,[exe,command,...args,stderr,stdout.slice(0,1000)].join(" "));
        const output = args.includes("--json") ? JSON.parse(stdout) : stdout;
        records.push({status:proc.status,output,stderr});
        return status && stderr ? stderr : output;
      }
      function scan(status,...args) {
        const result = run(status,"scan","--json",...args);
        assert.equal(result.ok,status===0);
        assert.deepEqual(result.linters_ran,[]);
        for(const severity of ["P0","P1","P2"]) {
          assert.equal(result.counts[severity],result.findings.filter(f=>f.severity===severity).length);
        }
        return result;
      }
      exercise({run,scan,write,git,repo});
      return records;
    }
    const reference = invoke(rust);
    if(!referenceOnly) assert.deepEqual(invoke(blood),reference);
  });
}

compare("catalog and filters",({run})=>{
  const catalog = run(0,"list","--json");
  assert.equal(catalog.total,100);
  assert.equal(new Set(catalog.rules.map(r=>r.id)).size,100);
  for(const [key,value] of [["category","tests"],["surface","epistemic"],["category","missing"]]) {
    const expected = catalog.rules.filter(r=>r[key]===value);
    assert.deepEqual(run(0,"list","--json","--"+key,value),{total:expected.length,rules:expected});
  }
  assert.match(run(0,"list","--category","tests"),/10 rule\(s\)/);
});

compare("explain by ID, slug, alias and linter",({run})=>{
  const first = run(0,"explain","AI001","--json");
  assert.equal(first.rule.id,"AI001");
  assert.equal(run(0,"explain",first.rule.slug),first.prompt+"\n");
  assert.deepEqual(run(0,"explain","universal-claim","--json"),first);
  assert.equal(run(0,"explain","ruff-S603","--json").rule.id,"AI063");
  assert.match(run(1,"explain","not-a-rule"),/no guardrail matched/);
  assert.match(run(2,"explain"),/requires a rule ID/);
});

compare("render-md stdout and file",({run,repo,write})=>{
  const md = run(0,"render-md");
  assert.match(md,/AI001/);
  assert.match(md,/AI100/);
  const file = join("reference","catalog.md");
  write(file,"replace this\n");
  assert.equal(run(0,"render-md","--out",file).trim(),"wrote "+file);
  assert.equal(readFileSync(join(repo,file),"utf8"),md);
  assert.match(run(1,"render-md","--out","."),/render-md error/);
});

compare("docs prompt and staged scan",({run,scan,write,git})=>{
  write("README.md","# Fixture\n100% bug-free and [TBD].\n");
  git("add","README.md");
  const report = scan(1);
  assert.equal(report.files_checked,1);
  for(const id of ["AI001","AI081"]) assert.ok(report.findings.some(f=>f.guardrail_id===id && f.line===2));
  assert.match(report.guardrail_prompt,/<guardrail-directives>/);
  assert.equal(run(1,"prompt"),report.guardrail_prompt);
  assert.equal(run(1,"scan","--prompt"),report.guardrail_prompt);
  assert.match(run(1,"scan"),/guardrails \[BLOCKED\]/);
  write("README.md","Local fixture\n");
  assert.deepEqual(scan(1,"--staged").findings,report.findings);
  assert.deepEqual(scan(0).findings,[]);
  assert.match(run(0,"prompt"),/0 violations/);
});

compare("config and code diagnostics",({scan,write})=>{
  write("bad.json","{bad json");
  write("config.toml","[unclosed\n");
  write("src/app.py","import yaml\nyaml.load(data)\n");
  write("src/safe.py","import yaml\nyaml.safe_load(data)\n");
  write("docs/specs/example.md","# Example\n");
  const all = scan(1,"--all-files");
  for(const [file,id] of [["bad.json","AI085"],["config.toml","AI085"],["src/app.py","AI068"],["docs/specs/example.md","AI083"]]) {
    assert.ok(all.findings.some(f=>f.file===file && f.guardrail_id===id),JSON.stringify(all.findings));
  }
  assert.equal(all.findings.some(f=>f.file==="src/safe.py"),false);
  assert.deepEqual(scan(0,"--files","src/safe.py").findings,[]);
  assert.equal(scan(1,"--files","src/app.py").findings[0].guardrail_id,"AI068");
});

compare("custom rule loading, patterns, aliases and exclusions",({run,scan,write})=>{
  write(".deepmodebot/guardrails/local_rule.md",[
    "---","id: LOCAL-42","severity: p0","globs: docs/*.md","linter: fixture-check, local-check",
    "pattern: legacy[0-9]+","absent_pattern: ^Owner:","wrong: Check local documentation.",
    "---","Provide an owner and remove old labels.","",
  ].join("\n"));
  write(".deepmodebot/guardrails/reserved.md","---\nid: AI001\n---\nDo not replace a built-in.\n");
  write(".deepmodebot/guardrails/invalid.md","Missing frontmatter\n");
  const custom = run(0,"list","--json","--category","custom");
  assert.equal(custom.total,1);
  const [rule] = custom.rules;
  assert.equal(rule.id,"LOCAL-42");
  assert.equal(rule.slug,"local-rule");
  assert.equal(rule.severity,"P0");
  const explained = run(0,"explain","fixture-check","--json");
  assert.deepEqual(explained.rule,rule);
  assert.match(explained.prompt,/Provide an owner/);
  write("docs/demo.md","# Demo\nlegacy7\nlegacy23\n");
  write("notes.md","legacy5\n");
  const report = scan(1,"--files","docs/demo.md","notes.md");
  assert.deepEqual(report.findings.map(f=>[f.guardrail_id,f.file,f.line]),[
    ["LOCAL-42","docs/demo.md",2],["LOCAL-42","docs/demo.md",1],
  ]);
  assert.match(report.guardrail_prompt,/Provide an owner/);
  write("docs/demo.md","# Demo\nOwner: Fixture team\n");
  assert.deepEqual(scan(0,"--files","docs/demo.md").findings,[]);
});
