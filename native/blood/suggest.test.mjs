// node native/blood/suggest.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/suggest.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

function compare(label,exercise) {
  test("prompt suggest "+label,()=>{
    const {repo,env,git}=workspace("suggest-"+label);
    function write(rel,text) {
      const path=join(repo,rel);
      mkdirSync(dirname(path),{recursive:true});
      writeFileSync(path,text);
    }
    function commit(message) {
      git("add","-A");
      git("commit","-qm",message);
    }
    function run(args,status=0) {
      const argv=["prompt","suggest",...args];
      function invoke(exe) {
        const proc=spawnSync(exe,argv,{cwd:repo,env,input:"",encoding:"utf8",timeout:30000,windowsHide:true});
        if (proc.error) throw proc.error;
        const {stderr}=proc;
        const stdout = exe === rust ? proc.stdout.replaceAll("parity across docs and native Rust binaries.",
          "parity across docs and native binaries.") : proc.stdout;
        assert.equal(proc.status,status,[exe,...argv,stdout,stderr].join(" "));
        const output=!status&&args.includes("--json")?JSON.parse(stdout):stdout;
        return {output,stderr};
      }
      const expected=invoke(rust);
      if (!referenceOnly) assert.deepEqual(invoke(blood),expected,JSON.stringify(argv));
      if (status) assert.ok(expected.stderr.trim());
      return expected.output;
    }
    const report=(...args)=>run(["--root",repo,"--json",...args]);
    const text=(...args)=>run(["--root",repo,...args]);
    exercise({repo,write,git,commit,run,report,text});
  });
}

compare("minimal",({report,text})=>{
  const result=report();
  assert.equal(result.code_file_count,0);
  assert.equal(result.total_leverage_tasks,0);
  assert.deepEqual(result.suggestions,[]);
  assert.deepEqual(result,report("--limit","0"));
  assert.match(text(),/High-Leverage Project Map \(0\/0 task/);
});

compare("docs",({write,commit,report,text})=>{
  write("docs/guide.md",[
    "# Guide",
    "[Readme](../README.md#examples) [remote](https://example.invalid) [section](#details)",
    "[Page](missing.md?test=1#demo) [other](<missing file.md>)",
    "This always works.",
    "All tests pass.",
    "Never claim 100% accuracy.",
    "This never fails closed.",
    "`100% reliable` and `[example](bogus.md)`",
    "- [ ] Add offline import with rollback",
    "- [x] Document the format",
    "- [ ] <placeholder>",
    "~~~md",
    "- [ ] Ignore the example",
    "[ignore](absent.md) Zero bugs",
    "~~~",
  ].join("\n"));
  write("docs/roadmap.md","* [ ] Test the new file format\n");
  write("docs/example.template.md","- [ ] Do not turn this into work\n");
  write("docs/references/api.md","- [ ] This is a sample checklist\n");
  write("AGENTS.md","- [ ] This is an instruction\n");
  commit("Document import");
  const result=report();
  assert.equal(result.broken_link_hits,2);
  assert.equal(result.overclaim_hits,2);
  assert.equal(result.roadmap_unchecked_hits,2);
  assert.ok(result.suggestions.some(s=>s.evidence.includes("docs/guide.md:3 -> missing.md")));
  assert.ok(result.suggestions.some(s=>s.kind==="capability"));
  assert.match(text(),/Fix broken documentation links/);
});

compare("ranking",({write,commit,report,text})=>{
  write("services/api/routes.py","from fastapi import FastAPI\napp = FastAPI()\n# TODO: validate the payload\n");
  write("services/api/fetch.py","import requests\nasync def pull(url):\n    requests.get(url)\n    for item in items:\n        await db.execute(item)\n");
  write("src/agent/worker.ts","import {generateText} from 'ai';\n// FIXME: handle cancellation\nexport const run = generateText;\n");
  write("src/agent/client.ts","import {run} from './worker';\nexport const call = run;\n");
  for (const name of ["Form","Panel","Dialog"]) {
    write("src/ui/"+name+".tsx","export function "+name+"() {\n  return <div />;\n}\n");
  }
  write("src/store/cache.ts","// HACK: remove global state\nexport const cache = new Map();\n");
  write("src/store/reader.ts","import {cache} from './cache';\nexport const read = key => cache.get(key);\n");
  write("src/store/tests/read.test.ts","// TODO: ignored test debt\nimport {read} from '../reader';\n");
  write("docs/plan.md","[missing](roadmap.md)\n- [ ] Ship keyboard navigation\n");
  commit("Create subsystems");
  write("src/store/reader.ts","import {cache} from './cache';\nexport function read(key) {\n  return cache.get(key);\n}\n");
  commit("Update reader");
  const result=report();
  assert.equal(result.code_file_count,10);
  assert.equal(result.debt_marker_hits,3);
  assert.ok(result.perf_audit_hits>0);
  assert.equal(result.core_modules.length,9);
  const {suggestions}=result;
  assert.equal(suggestions.length,result.total_leverage_tasks);
  assert.ok(suggestions.length>8);
  assert.equal(result.full_scope,true);
  assert.equal(result.truncated,false);
  assert.deepEqual(result.subsystems_mapped,[...new Set(suggestions.map(s=>s.subsystem))].sort());
  for (const item of suggestions) {
    assert.equal(item.wave,{P0:1,P1:2,P2:3}[item.priority]);
    assert.ok(item.leverage_score>=10&&item.leverage_score<=99);
    assert.ok(item.evidence.length);
  }
  const sorted=[...suggestions].sort((a,b)=>a.wave-b.wave||b.leverage_score-a.leverage_score||
    (a.title<b.title?-1:a.title>b.title?1:0));
  assert.deepEqual(suggestions,sorted);
  for (const kind of ["overclaim","capability","verification","gap","gardening","perf","hardcore"]) {
    assert.ok(suggestions.some(s=>s.kind===kind),kind);
  }
  assert.ok(suggestions.some(s=>s.title.includes("architecture decision records")));
  const limited=report("--limit","3");
  assert.deepEqual(limited,{...result,full_scope:false,truncated:true,suggestions:suggestions.slice(0,3)});
  assert.deepEqual(report("--limit","1000"),{...result,full_scope:false});
  const output=text("--limit","3");
  assert.ok(output.includes("3/"+suggestions.length+" task(s)"));
  for (const item of limited.suggestions) assert.ok(output.includes(item.title));
  assert.ok(!output.includes(suggestions[3].title));
  write(".agents/skills/verify-demo/SKILL.md","# Local verification\n");
  write("tests/agent.eval.ts","export const cases = [];\n");
  write("services/api/guards.py","from pydantic import BaseModel\n");
  write("GLOSSARY.md","# Domain glossary\n");
  commit("Add verification surfaces");
  const updated=report();
  assert.deepEqual(updated.verify_skills,[".agents/skills/verify-demo/SKILL.md"]);
  assert.ok(!updated.suggestions.some(s=>s.kind==="verification"||/architecture decision records|eval harness|rate-limit guards/.test(s.title)));
});

compare("git",({write,commit,git,report,text})=>{
  write(".gitignore","generated/\n");
  write("src/auth.ts","export const isAllowed = user => user.active;\n");
  commit("Add local user check");
  write("generated/ignore.ts","// TODO: skipped\n");
  write("generated/ignore.md","[missing](none.md)\n");
  write("src/auth.ts","// TODO: describe the rule\nexport const isAllowed = user => Boolean(user.active);\n");
  git("add","src/auth.ts");
  write("src/format.ts","export const describe = user => user.name;\n");
  write("docs/backlog.md","- [ ] Write import instructions\n");
  const dirty=report();
  assert.notEqual(dirty.diff_size,"none");
  assert.equal(dirty.code_file_count,2);
  assert.equal(dirty.debt_marker_hits,1);
  assert.equal(dirty.broken_link_hits,0);
  assert.equal(dirty.roadmap_unchecked_hits,1);
  assert.ok(dirty.suggestions.some(s=>s.kind==="checks"&&s.priority==="P0"));
  assert.match(text(),/Add failing-without-fix regression tests/);
  write("tests/auth.test.ts","import {isAllowed} from '../src/auth';\n");
  git("add","tests/auth.test.ts");
  assert.ok(!report().suggestions.some(s=>s.title.startsWith("Add failing-without-fix")));
});

compare("errors",({repo,run})=>{
  for (const args of [
    [],["--root"],["--root",join(repo,"absent")],["--root",join(repo,"README.md")],
    ["--root",repo,"--unknown"],["--limit"],["--limit","-1"],["--limit","abc"],
  ]) run(args,2);
});
