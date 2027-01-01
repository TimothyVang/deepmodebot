// node native/blood/tournament.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/tournament.test.mjs --reference-only path/to/reference/dmb.exe
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {readFileSync,writeFileSync} from "node:fs";
import {join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace,moveFolder} from "./live.test.mjs";

const lenses=["seam-archaeologist","sota-paper-researcher","premise-attacker","radical-simplifier"];
const [a,b,c,d]=lenses;
const titles=["Split the formatter","Measure title lengths","Keep the title optional","Use one line"];
const prompt="Build a notes app like https://github.com/acme/paper with offline edits";
const source="README.md:1-2";

function compare(label,exercise) {
  test("tournament "+label,()=>{
    function scenario(exe) {
      const {repo,env}=workspace("tournament-"+label);
      writeFileSync(join(repo,"README.md"),"# Local notes\nTitles are optional.\nOffline edits are supported.\n");
      const dir=join(repo,".scratch","tournaments","notes");
      const records=[];
      function run(args,status=0,input="",binary=exe) {
        const argv=["tournament",...args];
        const proc=spawnSync(binary,argv,{cwd:repo,env,input,encoding:"utf8",timeout:30000,windowsHide:true});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[binary,...argv,stdout.slice(0,700),stderr].join(" "));
        const output=args.includes("--json")&&stdout.trim()?JSON.parse(stdout):stdout;
        records.push({argv,output,stderr,status});
        return output;
      }
      function state() {
        const bracket=JSON.parse(readFileSync(join(dir,"bracket.json"),"utf8"));
        records.push(bracket);
        return bracket;
      }
      const init=["init","--root",repo,"--slug","notes","--entrants","4","--prompt-stdin","--json"];
      const start=()=>run(init,0,"\ufeff  "+prompt+"\r\n");
      const status=()=>run(["status","--dir",dir,"--json"]);
      function pitch(entrant,code=0,receipt=source,kind="architecture") {
        const index=lenses.indexOf(entrant);
        return run([index===1?"submit":"pitch","--dir",dir,"--entrant",entrant,
          "--title",titles[index]??"Unknown","--thesis","Keep notes readable on narrow screens.",
          "--gap-kind",kind,"--receipt",receipt,"--counter-risk","Long titles may wrap.",
          ...(index===1?["--receipt","cmd:git status -> modified README.md"]:[])],code);
      }
      function rebut(match,entrant,target,code=0) {
        return run(["rebut","--dir",dir,"--match",match,"--entrant",entrant,"--target",target,
          "--attack","The design omits optional titles.","--receipt","README.md:2"],code);
      }
      function judge(match,winner,extra=[],code=0) {
        return run([match==="sf-2"?"advance":"judge","--dir",dir,"--match",match,"--winner",winner,
          "--judge-model","local-fixture","--verified-receipt","README.md:2",
          "--rationale","Handles missing titles.",...extra],code);
      }
      function drop(entrant,code=0) {
        return run(["dropout","--dir",dir,"--entrant",entrant,"--reason","Duplicate approach"],code);
      }
      function render() {
        const report=run(["render","--dir",dir,"--json"]);
        assert.equal(report.out,join(dir,"proposal.md"));
        assert.equal(readFileSync(report.out,"utf8"),report.markdown);
        const text=run(["report","--dir",dir,"--out","summary.md"]);
        assert.equal(text,report.markdown);
        assert.equal(readFileSync(join(repo,"summary.md"),"utf8"),text);
        return text;
      }
      exercise({repo,dir,run,state,init,start,status,pitch,rebut,judge,drop,render});
      return {home:env.HOME,records};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood),expected);
  });
}

compare("route",({repo,run})=>{
  const argv=["route","--root",repo,"--json"];
  const result=run([...argv,"--prompt",prompt]);
  assert.deepEqual(run([...argv,"--prompt","-"],0,"\ufeff"+prompt+"\n"),result);
  assert.ok(result.mode);
  assert.match(run(["route","--stdin","--empty-dir"],0,"Build a local notes app"),/^mode=/);
  run(["route","--has-factory","--prompt","Improve this project","--json"]);
  run([...argv,"--prompt","Fix title parsing in src/format.ts"]);
});

compare("bracket",({dir,run,state,init,start,status,pitch,rebut,judge,drop,render})=>{
  const initial=start();
  assert.equal(initial.dir,dir);
  assert.equal(initial.entrant_count,4);
  assert.deepEqual(initial.entrants.map(e=>e.id),lenses);
  assert.deepEqual(initial.matches.map(m=>m.entrants),[[a,b],[c,d],[]]);
  assert.doesNotMatch(initial.seed_blind_prompt,/acme/);
  assert.equal(state().prompt,prompt);
  run(init,2,prompt);
  run(["render","--dir",dir],2);
  assert.deepEqual(status().pending_pitches,lenses);
  assert.match(pitch(a),/1 submitted receipt/);
  assert.match(pitch(b,0,"README.md:2","research"),/2 submitted receipts/);
  assert.deepEqual(status().ready_matches,["sf-1"]);
  pitch(c,0,"README.md:3","hybrid");
  pitch(d);
  assert.deepEqual(status().ready_matches,["sf-1","sf-2"]);
  rebut("sf-1",a,b);
  rebut("sf-1",b,a);
  judge("sf-1",a,["--graft-from",b,"--graft","Measure line wrapping."]);
  pitch(a,2);
  judge("sf-1",a,[],2);
  judge("final",a,[],2);
  rebut("final",a,c,2);
  judge("sf-2",c);
  assert.deepEqual(status().ready_matches,["final"]);
  rebut("final",a,c);
  assert.match(judge("final",c,["--graft-from",a,"--graft","Keep formatting separate."]),/champion/);
  drop(c,2);
  const ranked=run(["rank","--dir",dir,"--json"]);
  assert.equal(ranked.champion,c);
  assert.equal(ranked.runner_up,a);
  assert.equal(ranked.ranked_portfolio_count,4);
  assert.deepEqual(ranked.ranked_portfolio.map(row=>row.entrant),[c,a,b,d]);
  assert.deepEqual(ranked.ranked_portfolio[1].grafted_insights,["Keep formatting separate."]);
  assert.deepEqual(run(["status","--dir",dir,"--json"],0,"",rust),ranked);
  assert.match(run(["status","--dir",dir]),/pending_pitches=0/);
  const final=state();
  assert.equal(final.matches[0].rebuttals.length,2);
  assert.equal(final.matches[2].result.winner,c);
  const markdown=render();
  assert.ok(markdown.includes(titles[2]));
  assert.ok(markdown.includes("Keep formatting separate."));
  assert.ok(markdown.includes("README.md:3"));
  assert.ok(markdown.includes("README.md:2"));
  const reset=run([...init,"--force"],0,"Fresh plan");
  assert.ok(reset.entrants.every(e=>!e.pitch));
  assert.deepEqual(status().pending_pitches,lenses);
});

compare("dropout",({start,status,state,pitch,drop,judge,render})=>{
  start();
  drop(a);
  drop(a,2);
  pitch(a,2);
  drop(b);
  assert.equal(state().matches[0].result.forfeit,true);
  assert.deepEqual(status().pending_pitches,[c,d]);
  pitch(c);
  pitch(d);
  judge("sf-2",d);
  assert.deepEqual(status().ready_matches,["final"]);
  judge("final",d);
  assert.equal(status().runner_up,c);
  assert.equal(state().entrants[0].dropout_reason,"Duplicate approach");
  const markdown=render();
  assert.match(markdown,/forfeited \(all entrants dropped out\)/);
  assert.match(markdown,/advanced unopposed/);
  assert.ok(markdown.includes(source));
});

compare("forfeit",({start,drop,status,state,run,dir})=>{
  start();
  for (const id of lenses) drop(id);
  assert.ok(state().matches.every(m=>m.result.forfeit));
  assert.equal(status().champion,null);
  assert.deepEqual(status().ready_matches,[]);
  run(["report","--dir",dir],2);
});

compare("validation",({repo,dir,run,start,state,pitch,drop,judge,rebut})=>{
  run(["--help"]);
  for (const args of [
    [],["unknown"],["route","--stdin"],["route","--unknown"],["init"],["pitch"],["judge"],
    ["status"],["rebut"],["dropout"],["render"],["status","--dir",dir],
    ["init","--root",repo,"--slug","Bad","--prompt","Title"],
    ["init","--root",repo,"--slug","notes","--entrants","3","--prompt","Title"],
    ["init","--root",repo,"--slug","notes","--entrants","abc"],
    ["init","--root",repo,"--slug","notes","--prompt","   "],
  ]) run(args,2);
  start();
  const before=state();
  for (const receipt of ["bad","missing.md:1","README.md:3-1","README.md:4","cmd:git status","cmd:git status -> "]) {
    pitch(a,2,receipt);
  }
  pitch("unknown",2);
  pitch(a,2,source,"other");
  drop("unknown",2);
  judge("sf-1",a,[],2);
  rebut("sf-1",a,b,2);
  assert.deepEqual(state(),before);
  pitch(a);
  pitch(b);
  rebut("sf-1",a,a,2);
  rebut("sf-1",a,c,2);
  judge("sf-1",c,[],2);
  judge("sf-1",a,["--graft-from",b],2);
  judge("sf-1",a,["--graft-from",c,"--graft","Other match"],2);
  assert.equal(state().matches[0].result,null);
});
