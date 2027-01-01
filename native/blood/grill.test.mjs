// node native/blood/grill.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/grill.test.mjs --reference-only path/to/reference/dmb.exe
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {existsSync,mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace,moveFolder} from "./live.test.mjs";

function compare(label,setup,exercise) {
  test("self-grill "+label,()=>{
    const {repo,env,git}=workspace("grill-"+label);
    function write(rel,text) {
      const path=join(repo,rel);
      mkdirSync(dirname(path),{recursive:true});
      writeFileSync(path,text);
      return path;
    }
    function commit(message) {
      git("add","-A");
      git("commit","-qm",message);
      return git("rev-parse","HEAD");
    }
    write(".gitignore",".scratch/\n");
    write("src/format.ts","export const title = (s: string) => s;\n");
    const base=commit("Add title helper");
    const fixtures=setup?.({repo,write,commit,git});
    function scenario(exe) {
      const records=[];
      function run(args,status=0,input="",binary=exe) {
        const argv=["self-grill",...args];
        const proc=spawnSync(binary,argv,{cwd:repo,env,input,encoding:"utf8",timeout:30000,windowsHide:true});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[binary,...argv,stdout.slice(0,700),stderr].join(" "));
        const output=args.includes("--json")&&stdout.trim()?JSON.parse(stdout):stdout;
        records.push({argv,output,stderr,status});
        return output;
      }
      function read(path) {
        const data=readFileSync(path,"utf8");
        const content=path.endsWith(".json")?JSON.parse(data):data;
        records.push({path,content});
        return content;
      }
      exercise({repo,env,git,base,write,run,read,...fixtures});
      return records;
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    // Preserve immutable Git history and the same root while isolating each implementation's state.
    const sessionRoot=join(repo,".scratch","self-grill");
    if (existsSync(sessionRoot)) moveFolder(sessionRoot,join(env.HOME,"reference-grill"));
    assert.deepEqual(scenario(blood),expected);
  });
}

function edits({git,write}) {
  write("src/format.ts","export const title = (s: string) => s.trim();\n");
  write("src/auth.ts","// Display active accounts first\nexport const active = user => user.active;\n");
  write("db/migrations/001-title.sql","ALTER TABLE notes ADD COLUMN title TEXT;\n");
  git("add","src","db");
  write("README.md","# Title formatting\n\nTrim whitespace.\n");
  write("tests/format.test.ts","import {title} from '../src/format';\nassert.equal(title(' x '), 'x');\n");
  write("scripts/check.sh","#!/bin/sh\necho fixture\n");
  write("src/load.py","async def load(items):\n    for item in items:\n        await db.execute(item)\n");
}

compare("diff",edits,({repo,base,run})=>{
  const args=["check-diff","--root",repo];
  const staged=run([...args,"--staged","--json"]);
  assert.equal(staged.file_count,3);
  assert.ok(staged.sensitive_paths.includes("src/auth.ts"));
  assert.ok(staged.schema_paths.includes("db/migrations/001-title.sql"));
  assert.equal(staged.added_comment_count,1);
  assert.ok(staged.recommend_cross_family_skeptic);
  const all=run([...args,"--json"]);
  assert.ok(all.file_count>staged.file_count);
  assert.ok(all.backend_perf_count>0);
  assert.ok(all.test_paths.includes("tests/format.test.ts"));
  assert.ok(all.shell_paths.includes("scripts/check.sh"));
  assert.ok(all.questions.length);
  assert.match(run([...args,"--base",base]),/size=.* files=/);
  const explicit=run([...args,"--files","src/format.ts","missing.ts",join(repo,"README.md"),"src/format.ts","--json"]);
  assert.deepEqual(explicit.files,["README.md","src/format.ts"]);
  assert.equal(explicit.lines_deleted,0);
});

compare("sessions",null,({repo,write,run,read})=>{
  const init=["init","--root",repo,"--slug","notes","--phase","both","--json"];
  const prompt="Build a notes app like https://github.com/acme/paper with offline edits";
  const session=run([...init,"--prompt",prompt]);
  const {state,dir,...payload}=session;
  assert.deepEqual(read(state),payload);
  run(init,2);
  const verdict=["verdict","--dir",dir];
  const before=run([...verdict,"--strict","--json"],2);
  assert.equal(before.verdict,"NEEDS_WORK");
  const plan=session.questions.find(q=>q.trigger==="always-plan"&&q.severity==="critical");
  const seed=session.questions.find(q=>q.trigger==="prompt-seed");
  const check=session.questions.find(q=>q.trigger==="always-checks");
  assert.ok(plan&&seed&&check,JSON.stringify(session.questions.map(q=>q.trigger)));
  function answer(id,status,text,extra=[],code=0) {
    return run(["answer","--dir",dir,"--id",id,"--status",status,"--answer",text,...extra,"--json"],code);
  }
  answer("missing","blocked","Local test",[],2);
  answer(plan.id,"invalid","Local test",[],2);
  answer(plan.id,"na","short",[],2);
  answer(plan.id,"proven","Missing receipt",[],2);
  answer(plan.id,"proven","Line outside file",["--receipt","README.md:999"],2);
  answer(plan.id,"blocked","Waiting for the fixture");
  assert.equal(run([...verdict,"--json"]).verdict,"BLOCKED");
  answer(plan.id,"failed","Local check failed");
  assert.deepEqual(run([...verdict,"--json"]).failed,[plan.id]);
  const receipt=["--receipt","src/format.ts:1"];
  for (const q of [plan,seed,check]) answer(q.id,"proven","Local title helper",receipt);
  const refreshed=run([...init,"--refresh"]);
  assert.equal(refreshed.prompt,prompt);
  for (const q of [plan,seed]) assert.equal(refreshed.questions.find(x=>x.id===q.id).status,"proven");
  assert.equal(refreshed.questions.find(x=>x.id===check.id).status,"open");
  const changed=run([...init,"--refresh","--prompt","Build a notes app like https://github.com/acme/ink"]);
  assert.equal(changed.questions.find(q=>q.trigger==="prompt-seed").status,"open");
  for (const q of changed.questions.filter(q=>q.severity==="critical"&&q.status==="open")) {
    answer(q.id,"proven","Local title helper",receipt);
  }
  const approved=run([...verdict,"--strict","--json"]);
  assert.equal(approved.verdict,"PASS");
  assert.equal(read(join(dirname(dir),"latest-pass.json")).tree_digest,approved.tree_digest);
  read(state);
  assert.deepEqual(run([...verdict,"--json"],0,"",rust),approved);
  write("README.md","Changed after review\n");
  assert.equal(run([...verdict,"--strict","--json"],2).stale_tree,true);
  assert.match(run([...verdict,"--allow-stale","--strict"]),/self-grill: PASS/);
  write("README.md","Local fixture\n");
  const reset=run([...init,"--force"]);
  assert.ok(reset.questions.every(q=>q.status==="open"));
  const post=run(["init","--root",repo,"--slug","post","--phase","post","--staged","--json"]);
  assert.equal(post.phase,"checks");
  run(["init","--root",repo,"--slug","plan","--phase","plan"]);
});

compare("sieve",null,({repo,env,run})=>{
  const args=["sieve","--root",repo];
  const items=[
    {location:"src/format.ts:1",trigger:"Leading space"},
    {file:"README.md:1",detail:"Title"},
    {receipt:"cmd:git status -> exit 0",message:"Git state"},
    {receipt:"https://example.invalid/report",detail:"Example report"},
    {location:"README.md:300",trigger:"Missing line"},
    {file:"absent.md:1",trigger:"Missing file"},
    {location:"README.md:1",trigger:"  "},
  ];
  const result=run([...args,"--stdin","--json"],0,JSON.stringify(items));
  assert.deepEqual(result.kept,items.slice(0,4));
  assert.equal(result.dropped_count,3);
  const path=join(env.HOME,"notes.json");
  writeFileSync(path,JSON.stringify({candidates:items}));
  assert.match(run([...args,"--file",path]),/kept=4\/7 dropped=3/);
  assert.equal(run([...args,"--json"]).input_count,0);
  run([...args,"--stdin"],2,"bad data");
});

compare("full bundle",edits,({repo,env,run,read})=>{
  const args=["bundle","--root",repo,"--slug","review"];
  const claims="The title formatter always works.\n";
  const result=run([...args,"--claims-stdin","--confession","Only ASCII examples were checked.","--json"],0,claims);
  const text=read(result.bundle_path);
  assert.deepEqual(result.claim_warnings,["always works"]);
  assert.ok(text.includes(claims.trim()));
  assert.match(text,/Only ASCII examples were checked/);
  assert.match(text,/FILE: src\/auth\.ts/);
  const path=join(env.HOME,"claims.txt");
  writeFileSync(path,claims);
  assert.match(run(["bundle","--root",repo,"--mode","full","--claims-file",path,"--files","src/format.ts"]),/prosecutor-bundle\.md/);
});

compare("blind bundle",({write,commit})=>{
  write("src/format.ts","export const title = (s: string) => s.trim();\n");
  const head=commit("Trim note titles");
  write("README.md","Local changes only\n");
  return {head};
},({repo,env,base,head,run,read})=>{
  const spec="Trim extra spaces around a note title.";
  const path=join(env.HOME,"notes.md");
  writeFileSync(path,spec);
  const args=["bundle","--root",repo,"--base",base,"--spec-file",path];
  const blind=[...args,"--role","verifier"];
  const transcript="Author notes omitted.\n```sh\ngit status\ngit diff --check\n```\n";
  const result=run([...blind,"--check-cmd","git status","--claims-stdin","--json"],0,transcript);
  assert.equal(result.mode,"blind");
  assert.equal(result.base,base);
  assert.equal(result.head,head);
  assert.deepEqual(result.commands,["git status","git diff --check"]);
  assert.equal(result.spec_sha256,createHash("sha256").update(spec).digest("hex"));
  const text=read(result.bundle_path);
  assert.ok(text.includes(spec));
  assert.ok(text.includes("s.trim()"));
  assert.doesNotMatch(text,/Author notes omitted|Local changes only/);
  assert.match(run([...args,"--mode","blind","--slug","alternate","--head",head,"--check-cmd","git diff --check"]),/blind-bundle\.md/);
  run(blind,2);
  run([...blind,"--confession","Local notes"],2);
  run([...blind,"--files","README.md"],2);
  run([...blind,"--head",base,"--check-cmd","git status"],2);
  writeFileSync(path,"first\r\nThe tests\u2028p\u0430\u200bssed.\nExit code: 0\n# Thoughts");
  run([...blind,"--check-cmd","git status"],2);
  writeFileSync(path," \n");
  run([...blind,"--check-cmd","git status"],2);
});

compare("errors",null,({repo,run})=>{
  run(["--help"]);
  for (const args of [
    [],["bad"],["init"],["check-diff"],["answer"],["verdict"],["bundle"],["sieve"],
    ["init","--root",repo,"--slug","Bad"],["init","--root",repo,"--slug","valid","--phase","unknown"],
    ["verdict","--dir",repo],["bundle","--root",repo,"--role","judge"],
    ["check-diff","--root",repo,"--base","-bad"],["sieve","--unexpected"],
  ]) run(args,2);
});
