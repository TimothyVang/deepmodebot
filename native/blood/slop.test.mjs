// node native/blood/slop.test.mjs .scratch/dmb-blood.exe [dmb]
// --reference-only checks the fixtures against Rust.
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {rust,blood,referenceOnly,workspace} from "./live.test.mjs";

function compare(name,exercise) {
  test("gate slop "+name,()=>{
    function invoke(exe,label) {
      const {repo,env,git} = workspace("slop-"+name.split(" ")[0]+"-"+label);
      git("config","core.autocrlf","false");
      const records = [];
      function write(file,content) {
        const target = join(repo,file);
        mkdirSync(dirname(target),{recursive:true});
        writeFileSync(target,content);
      }
      function commit(message) {
        git("add","-A");
        git("commit","-qm",message);
      }
      function run(status,...args) {
        const flags = ["gate","slop","--no-linters","--root",repo,...args];
        const proc = spawnSync(exe,flags,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if(proc.error) throw proc.error;
        const {stdout,stderr} = proc;
        assert.equal(proc.status,status,[exe,...args,stdout,stderr].join(" "));
        records.push({status:proc.status,stdout,stderr});
        return {stdout,stderr};
      }
      function scan(status,...args) {
        const report = JSON.parse(run(status,"--json",...args).stdout);
        assert.equal(report.ok,status===0);
        assert.deepEqual(report.linters,[]);
        for(const severity of ["P0","P1","P2"]) {
          assert.equal(report.counts[severity],report.findings.filter(f=>f.severity===severity).length);
        }
        return report;
      }
      exercise({git,write,commit,run,scan});
      return records;
    }
    const reference = invoke(rust,"rust");
    if(!referenceOnly) assert.deepEqual(invoke(blood,"blood"),reference);
  });
}

function locations(report,rule) {
  return report.findings.filter(f=>f.rule===rule).map(f=>f.file+":"+f.line);
}

compare("arguments and clean report",({scan,run})=>{
  assert.equal(scan(0).files_checked,0);
  assert.match(run(0).stdout,/slop \[OK\]/);
  assert.match(run(0,"--prompt").stdout,/0 blocking/);
  assert.match(run(2,"--base").stderr,/requires a ref/);
  assert.match(run(2,"--base","--json").stderr,/requires a ref/);
  assert.match(run(2,"--base","nonexistent-fixture-branch").stderr,/cannot resolve a merge base/);
});

compare("config and explicit file selection",({write,run,scan})=>{
  write("tsconfig.json","{}\n");
  write("lib/main.js","export function value() { return 12; }\n");
  const blocked = scan(1);
  assert.deepEqual(locations(blocked,"config-tamper"),["tsconfig.json:1"]);
  assert.equal(blocked.files_checked,2);
  assert.match(run(1).stdout,/P1:config-tamper/);
  // Rust prints the empty-prompt fallback even when config-tamper blocks.
  assert.equal(run(1,"--prompt").stdout,blocked.guardrail_prompt || "slop-gate [OK]: 0 blocking guardrail violations.\n");
  assert.equal(scan(0,"--allow-config-change").files_checked,2);
  assert.equal(scan(0,"--files","./lib/main.js","lib\\main.js").files_checked,1);
  assert.equal(scan(1,"--files","./tsconfig.json, lib/main.js","tsconfig.json").files_checked,2);
});

compare("staged snapshot differs from working tree",({git,write,scan})=>{
  write("src/util.ts","// @ts-ignore\nexport const n = 2;\n");
  git("add","src/util.ts");
  write("src/util.ts","export const n = 3;\n");
  write("unstaged.js","// eslint-disable-next-line\nexport const mod = 4;\n");
  const staged = scan(1,"--staged");
  assert.equal(staged.files_checked,1);
  assert.deepEqual(locations(staged,"suppression-comment"),["src/util.ts:1"]);
  const work = scan(1);
  assert.equal(work.files_checked,2);
  assert.deepEqual(locations(work,"suppression-comment"),["unstaged.js:1"]);
  git("add","src/util.ts");
  assert.equal(scan(0,"--staged").files_checked,1);
});

compare("baseline and changed lines",({git,write,commit,scan})=>{
  const original = "// eslint-disable-next-line\nexport const original = 1;\n";
  write("src/main.ts",original);
  commit("Existing directive");
  git("tag","before");
  write("src/main.ts",original+"export const changed = 2;\n");
  assert.deepEqual(scan(0).findings,[]);
  write("src/main.ts",original+"// @ts-ignore\nexport const changed = 2;\n");
  assert.deepEqual(locations(scan(1),"suppression-comment"),["src/main.ts:3"]);
  commit("New directive");
  assert.equal(scan(0,"--base","HEAD").files_checked,0);
  assert.deepEqual(locations(scan(1,"--base","before"),"suppression-comment"),["src/main.ts:3"]);
  assert.deepEqual(locations(scan(1,"--files","src/main.ts"),"suppression-comment"),["src/main.ts:1","src/main.ts:3"]);
});

compare("suppressions in source versus strings",({write,scan})=>{
  write("app.py","label = '# noqa'\nvalue = 3  # noqa: F401\n");
  write("app.go",'package app\nvar label = "//nolint"\n//nolint:unused\nvar n = 2\n');
  write("app.js",'const label = "// eslint-disable";\n/* eslint-disable */\n');
  write("lib.rs","#[allow(dead_code)]\nfn value() -> i32 { 5 }\n");
  const result = scan(1);
  assert.deepEqual(locations(result,"suppression-comment"),["app.go:3","app.js:2","app.py:2","lib.rs:1"]);
});

compare("structural empty files and assertions",({write,scan,git})=>{
  write("tests/test_helpers.py","# No declarations\n");
  write("suite.test.ts",'test("empty", () => {});\ntest("constant", () => { expect(true).toBe(true); });\n');
  write("unused.test.js",'const sample = "test()";\n');
  git("add","-A");
  for (const args of [[],["--staged"]]) {
    const result = scan(1,...args);
    assert.deepEqual(locations(result,"empty-test-file"),["tests/test_helpers.py:1","unused.test.js:1"]);
    assert.deepEqual(locations(result,"test-theater-empty"),["suite.test.ts:1"]);
    assert.deepEqual(locations(result,"test-theater-tautology"),["suite.test.ts:2"]);
  }
});

compare("policy boundaries and reasoned exemptions",({write,commit,scan})=>{
  write(".deepmodebot/policy.xml",[
    "<policy>",'<runtime no-python="true"/>',
    '<allow-suppression path="generated.ts" reason="Generated by fixture"/>',
    '<allow-suppression path="handwritten.ts" reason=" "/>',
    '<forbid from="src/*.js" to="internal" reason="Separate layers"/>',"</policy>","",
  ].join("\n"));
  commit("Fixture policy");
  write("generated.ts","// @ts-ignore\nexport const generated = 42;\n");
  write("handwritten.ts","// @ts-ignore\nexport const written = 42;\n");
  write("src/api.js",'import {value} from "internal";\n');
  write("src/script.py","value = 32\n");
  const result = scan(1);
  assert.deepEqual(locations(result,"suppression-comment"),["handwritten.ts:1"]);
  assert.deepEqual(locations(result,"arch-boundary"),["src/api.js:1"]);
  assert.deepEqual(locations(result,"rust-only-no-python"),["src/script.py:1"]);
});

compare("complexity regression in staged and explicit scopes",({git,write,commit,scan})=>{
  const file = "src/price.js";
  const original = "export function price(n) { return n; }\n";
  write(file,original);
  commit("Simple price calculation");
  write(file,[
    "export function price(n) {",
    "  if (n < 0) return 0;",
    "  if (n < 10) return n + 1;",
    "  if (n < 20) return n + 2;",
    "  if (n < 30) return n + 3;",
    "  return n;",
    "}","",
  ].join("\n"));
  for (const args of [[],["--files",file]]) {
    assert.deepEqual(locations(scan(1,...args),"code-quality-regression"),[file+":1"]);
  }
  git("add",file);
  write(file,original);
  assert.deepEqual(locations(scan(1,"--staged"),"code-quality-regression"),[file+":1"]);
  scan(0);
});

compare("untested threshold on changed lines",({write,commit,scan})=>{
  write("tests/test_example.py","def test_example():\n    assert len('ab') == 2\n");
  commit("Existing tests");
  const source = Array.from({length:30},(_,i)=>"const value"+i+" = "+i+";\n");
  write("lib.js",source.slice(0,29).join(""));
  scan(0);
  write("lib.js",source.join(""));
  assert.deepEqual(locations(scan(1),"untested-code-diff"),["lib.js:1"]);
  scan(0,"--allow-untested");
});
