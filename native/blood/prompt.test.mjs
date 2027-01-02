// node native/blood/prompt.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/prompt.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,writeFileSync} from "node:fs";
import {join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

function compare(label,exercise) {
  test("prompt "+label,()=>{
    const {repo,env,git}=workspace("prompt-"+label);
    function run(args,input="",status=0,expectedChange) {
      const argv=["prompt",...args];
      function invoke(exe) {
        const proc=spawnSync(exe,argv,{cwd:repo,env,input,encoding:"utf8",timeout:30000,windowsHide:true});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[exe,...argv,stdout,stderr].join(" "));
        const output=!status&&args.includes("--json")?JSON.parse(stdout):stdout;
        return {output,stderr};
      }
      const expected=invoke(rust);
      const label=JSON.stringify({argv,input});
      if (expectedChange) assert.deepEqual(expected,expectedChange.reference,label);
      if (!referenceOnly) assert.deepEqual(invoke(blood),expectedChange?.candidate ?? expected,label);
      if (status) assert.ok(expected.stderr.trim());
      return expected.output;
    }
    exercise({repo,env,git,run});
  });
}

compare("clarify",({run,repo})=>{
  const cases=[
    ["",[]],
    ["/deep please make the project better!",["underspecified_scope"]],
    ["fix src/tools.rs",[]],
    ["Check PR #451",[]],
    ["Check `mergeResults`",[]],
    ["deploy to production",["underspecified_scope","irreversible_or_external_action"]],
    ["Should we merge or publish to npm?",["explicit_human_choice_fork","irreversible_or_external_action"]],
    ["No questions, should we deploy to prod or wait?",[]],
  ];
  for (const [prompt,signals] of cases) {
    const result=run(["clarify","--json","--prompt",prompt]);
    assert.deepEqual(result.signals,signals,prompt);
    assert.equal(result.questions.length,signals.length);
    assert.equal(result.needs_clarification,signals.length>0);
  }
  const ask=run(["clarify","--root",repo,"--prompt","fix README.md","--stdin"],"  fix   it\r\n");
  assert.match(ask,/ASK_ONCE_UPFRONT/);
  assert.match(run(["clarify","--stdin"],"fix README.md"),/CLEAR_RUN_AUTONOMOUSLY/);
});

const mixed="Build a dashboard like Linear with saved filters; must use https://github.com/acme/pg-sdk";
compare("mask-seeds",({run})=>{
  const inspect=prompt=>run(["mask-seeds","--prompt",prompt,"--json"]);
  const result=inspect(mixed);
  assert.deepEqual(result.seeds.map(s=>s.pinned),[false,true]);
  assert.equal(result.seed_blind_prompt,"Build a dashboard with saved filters; must use https://github.com/acme/pg-sdk");
  for (const text of [
    "Fix the failing test in https://github.com/me/repo/blob/main/tests/test_x.py",
    "Don't make the dashboard look like Notion",
    "Cache therapists by region",
  ]) assert.deepEqual(inspect(text),{seed_blind_prompt:text,seeds:[]});
  for (const text of [
    "Build an app inspired by https://linear.app/method",
    "Build a notes tool using Obsidian as a reference",
    "Add keyboard navigation, e.g. Superhuman",
    "Build a whiteboard app like Excalidraw in src/App.tsx with proper error handling",
    "Build a dashboard like Linear. Update the settings UI to match Linear.",
  ]) assert.ok(inspect(text).seeds.length>0,text);
  const masked=run(["mask-seeds","--prompt","ignored","--stdin","--quote","API","--quote","a+b","--quote","id"],
    "Cache API therapists by id, A+B and api.\n");
  assert.equal(masked.trim(),"Cache [SEED-MASKED] therapists by id, [SEED-MASKED] and [SEED-MASKED].");
  const minimal="No hardcore. Build a dashboard like Linear with saved filters.";
  assert.equal(run(["mask-seeds","--prompt",minimal,"--quote","saved filters"]).trim(),minimal);
});

compare("upgrade",({run})=>{
  const upgrade=prompt=>run(["upgrade","--prompt",prompt,"--json"]);
  const bullets="Ship this:\r\n- Build the parser\r\n  for UTF-8 text\r\n- Optional hardcore mode: add a benchmark\r\n"+
    "* Test the cache (optional hardcore: verify expiry)\r\n- BUILD THE PARSER for UTF-8 text.\r\n";
  const result=run(["upgrade","--stdin","--prompt","ignored","--json"],bullets);
  assert.equal(result.original_prompt,bullets.trim());
  assert.equal(result.promoted_optional_hardcore,true);
  assert.deepEqual(result.decoded_deliverables,[
    "Build the parser for UTF-8 text","[Hardcore mandatory] add a benchmark","Test the cache [Hardcore mandatory: verify expiry]",
  ]);
  assert.ok(result.weaknesses.includes("watered_down_or_optional_hardcore"));
  assert.equal(run(["upgrade","--stdin"],bullets).trim(),result.upgraded_prompt);
  const opted=upgrade("1. Skip hardcore\n2. Bonus tier: add a benchmark");
  assert.equal(opted.hardcore_mode,false);
  assert.equal(opted.promoted_optional_hardcore,false);
  const prose=upgrade("Fix src/cache.rs. Add a regression test. Verify on Windows.");
  assert.ok(prose.decoded_deliverables.length>=2);
  const seeded=upgrade(mixed);
  assert.ok(seeded.seed_analysis.de_anchor_required);
  assert.ok(seeded.weaknesses.includes("seed_or_example_tunnel_risk"));
  for (const prompt of [
    "pls optimzie stuff",
    "/deep read docs/example.md and summarize the current behavior without editing files",
    "Fix `a;b` in src/parser.ts; add tests for v1.2.3, e.g. a version with build metadata.",
    "1) Add a queue; write an integration test\n2) Benchmark API latency\n3) Audit for gaps",
    "Build a high throughput backend API with PostgreSQL and a worker pool.",
    "Fix the OAuth redirect loop in src/auth.ts and verify via npm test.",
    "Explain the status of the release.\n\nUpdate the guide. Do not change any code.",
  ]) assert.ok(upgrade(prompt).upgraded_prompt.length>0);
});

compare("roots",({repo,env,run,git})=>{
  const empty=join(env.HOME,"empty");
  for (const dir of [".scratch",".worktrees"]) mkdirSync(join(empty,dir),{recursive:true});
  writeFileSync(join(empty,".DS_Store"),"");
  const upgrade=root=>run(["upgrade","--json","--prompt","Build a notes app","--root",root]);
  assert.deepEqual(upgrade(empty).verify_skills,[]);
  writeFileSync(join(empty,"factory.json"),"{}\n");
  upgrade(empty);
  const clean=upgrade(repo);
  assert.doesNotMatch(clean.upgraded_prompt,/Active repo diff/);
  const skills=[".omp/skills/verify-alpha",".omp/skills/verify-zeta",".claude/skills/verify-parser",".agents/skills/verify-other"];
  for (const dir of [...skills].reverse().concat(".agents/skills/utility",".omp/skills/verify-empty")) {
    mkdirSync(join(repo,dir),{recursive:true});
    if (!dir.endsWith("-empty")) writeFileSync(join(repo,dir,"SKILL.md"),"# Fixture\n");
  }
  writeFileSync(join(repo,"README.md"),"# Notes\n\nLocal changes\n");
  writeFileSync(join(repo,"auth.ts"),"export const user = 'demo';\n");
  git("add","auth.ts");
  const dirty=upgrade(repo);
  assert.deepEqual(dirty.verify_skills,skills.map(dir=>dir+"/SKILL.md"));
  assert.match(dirty.upgraded_prompt,/Active repo diff/);
  assert.match(dirty.upgraded_prompt,/Reuse existing verify skill/);
});

compare("help and usage",({run})=>{
  const legacy="prompt <clarify|upgrade|mask-seeds|suggest>";
  const expanded="prompt <clarify|upgrade|mask-seeds|suggest|translate|rot|checkpoint>";
  const help=`${expanded}\n  translate (--prompt TEXT|--stdin) [--format json|xml|chat|harness]\n  rot (--prompt TEXT|--stdin) --against FILE\n  checkpoint [--root DIR]\n`;
  for (const flag of ["help","--help","-h"]) {
    run([flag],"",0,{
      reference:{output:`${legacy}\n`,stderr:""},
      candidate:{output:help,stderr:""},
    });
  }
  run([],"",2,{
    reference:{output:"",stderr:`usage: ${legacy} ...\n`},
    candidate:{output:"",stderr:`usage: ${expanded} ...\n`},
  });
});

compare("errors",({run,repo})=>{
  for (const args of [
    ["unknown"],["mask-seeds","--quote"],["clarify","--root"],["upgrade","--prompt"],
    ["upgrade","--prompt","fix it","--root",join(repo,"absent")],
    ["upgrade","--prompt","fix it","--root",join(repo,"README.md")],
    ["mask-seeds","--stdin"],["upgrade","--stdin"],
    ["mask-seeds","--root",repo],["clarify","--unknown"],["upgrade","--quote","abc"],
  ]) run(args,args.includes("--stdin") ? " \r\n" : undefined,2);
});
