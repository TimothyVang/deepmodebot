// node native/blood/gap.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/gap.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {existsSync,mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace,moveFolder} from "./live.test.mjs";

const slug="queue-audit";
const dir=".scratch/research/"+slug;
const ledger=dir+"/ledger.json";
const question="How does QueueStore preserve pending jobs?";
const claim="QueueStore persists pending jobs in a durable journal before dispatch.";
const receipt="src/queue.ts:1-2";
const probe="Inspect the source for a race between journal writes and dispatch.";
const init=["--question",question,"--sources","local, docs","--scope-entities","QueueStore, QueueStore"];
const claimArgs=["--id","C1","--claim",claim,"--evidence-tier","code-verified",
  "--primary-receipt",receipt,"--disconfirmation-probe",probe,"--disconfirmation-result","survived"];
const gapArgs=["--id","G1","--capability","QueueStore | replay","--source-ref","rfc:9110",
  "--repo-state","partial","--repo-evidence",receipt,"--priority","P1","--leverage","Deduplicate queued jobs."];
const strict=["--strict","--require-gap-matrix"];
const gate=["gate","gap"];

function compare(label,exercise) {
  test("gap "+label,()=>{
    function scenario(exe) {
      const {repo,env}=workspace("gap-"+label);
      const records=[];
      const read=path=>readFileSync(join(repo,path),"utf8");
      const exists=path=>existsSync(join(repo,path));
      function write(path,body) {
        mkdirSync(dirname(join(repo,path)),{recursive:true});
        writeFileSync(join(repo,path),body);
      }
      function run(args,status=0,plain=false,program=exe) {
        const argv=plain ? args : [...args,"--json"];
        const proc=spawnSync(program,argv,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[program,...argv,stdout,stderr].join(" "));
        const output=plain || !stdout.trim() ? stdout : JSON.parse(stdout);
        records.push({status,output,stderr});
        return output;
      }
      function research(command,args=[],status=0,{alias=true,plain=false,target,program}={}) {
        const prefix=alias ? ["research"] : gate;
        return run([...prefix,command,...(target??["--root",repo,"--slug",slug]),...args],status,plain,program);
      }
      if (label!=="scan") write("src/queue.ts","// "+claim+"\nexport const queue = [];\n");
      exercise({run,research,read,write,exists,repo,records});
      if (exists(ledger)) {
        records.push(JSON.parse(read(ledger)));
        const audit=read(dir+"/audit.jsonl").trim().split("\n").map(line=>JSON.parse(line));
        assert.equal(audit[0].event,"init-research");
        records.push(audit);
      }
      return {home:env.HOME,records:JSON.parse(JSON.stringify(records,(key,value)=>{
        if (["ts","created_at","updated_at"].includes(key)) {
          assert.ok(Number.isFinite(Date.parse(value)));
          return "<timestamp>";
        }
        return value;
      }))};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("scan",({run,write,repo})=>{
  run([...gate,"--help"],0,true);
  run(["research","--help"],0,true);
  run(["research","record-claim","--help"],0,true);
  run([...gate,"unknown"],2,true);
  run([...gate,"scan","--unknown"],2);
  const scan=[...gate,"scan","--root",repo];
  assert.deepEqual(run(scan).findings,[]);
  write("scripts/cli_tool.py","import argparse\np = argparse.ArgumentParser()\np.add_argument('--root')\n");
  write("README.md","Run `python scripts/cli_tool.py --root . --unknown-flag`.\n");
  write("src/svc.py","def stub():\n    pass\n\ndef blackhole():\n    try:\n        work()\n    except Exception:\n        pass\n");
  write("src/net.ts","// replaces scripts/cli_tool.py\nexport function run(p: Promise<void>) { p.catch(() => {}); }\n");
  write("src/service.js","function next() { throw new Error('not implemented'); }\n");
  write("src/abstract.py","from abc import ABC, abstractmethod\nclass Service(ABC):\n    @abstractmethod\n    def dispatch(self): ...\n");
  write("src/job.test.ts","function fake() { throw new Error('not implemented'); }\n");
  write(".scratch/ignored.py","def broken(): pass\n");
  const found=run(scan,1);
  assert.equal(found.ok,false);
  for (const rule of ["hollow-stub-body","swallowed-exception","doc-script-flag-drift","stale-replaces-claim"]) {
    assert.ok(found.findings.some(item=>item.rule===rule),rule);
  }
  assert.deepEqual(run([...gate,"--advisory"]),found);
  assert.match(run([...scan,"--fail-on-p1"],1,true),/GAPS_FOUND/);
});

compare("ledger",({research:r,read,exists,write})=>{
  const direct={alias:false};
  r("status",[],1);
  r("init-research",["--slug","Bad_Slug","--question",question],1);
  r("init-research",["--question"," "],1);
  const start=r("init-research",init,0,direct);
  assert.ok(start.ok);
  assert.equal(read(".scratch/.gitignore"),"*\n");
  r("init-research",init,1);
  const empty=r("verify-research",[...strict,"--render"],1);
  assert.equal(empty.status,"NEEDS_WORK");
  assert.ok(!exists(dir+"/report.md"));
  const q=["--question","Can the journal lose newly queued jobs?","--priority","high","--discovered-by","review"];
  assert.equal(r("add-question",q).recorded_question.id,"Q1");
  r("add-question",q,1);
  r("add-question",[...q,"--force","--id","Q2"],0,direct);
  r("update-question",["--id","Q2","--status","failed","--error","missing fixture"],0,direct);
  r("update-question",["--id","Q2","--status","discarded","--priority","low"]);
  r("update-question",["--id","Q1","--status","in_progress"]);
  assert.equal(r("status",[],0,{target:["--dir",dir]}).questions.next_question.id,"Q1");
  r("update-question",["--id","Q1","--status","resolved"]);
  const first=r("record-claim",[...claimArgs,"--question-id","Q1","--specific-to-source","yes",
    "--counterfactual","Without the journal a crash loses pending jobs.","--tags","queue, review,queue"]);
  assert.ok(first.support.score>0.5);
  r("curate-claim",["--id","C1","--status","curated","--tags","verified, durable"],0,direct);
  const replaced=r("record-claim",claimArgs,0,direct);
  assert.equal(replaced.recorded_claim.curation_status,"curated");
  assert.equal(replaced.total_claims,1);
  r("record-claim",["--id","C2","--claim","Dispatch precedes durable writes.","--evidence-tier","docs-only",
    "--primary-receipt","https://example.invalid/queue","--disconfirmation-probe",probe,"--disconfirmation-result","qualified"]);
  r("curate-claim",["--id","C2","--status","discarded"]);
  const contradiction=["--claim-a","C1","--claim-b","C2","--summary","Timing differs | verify ordering","--resolution-question","Q1"];
  r("record-contradiction",contradiction);
  r("record-gap",gapArgs);
  assert.equal(r("status",[],0,direct).contradictions.open,1);
  assert.ok(r("verify-research",strict,1,direct).violations.some(v=>v.includes("X1")));
  r("record-contradiction",[...contradiction,"--id","X1","--status","resolved","--resolution","Code takes precedence."],0,direct);
  r("record-gap",[...gapArgs,"--id","G2","--priority","P0","--repo-evidence","missing:replay"],0,direct);
  const status=r("status",[],0,{target:["--dir",ledger]});
  assert.equal(status.ready,true);
  assert.deepEqual(r("status",[],0,{program:rust}),status);
  r("status",[],0,{plain:true});
  const verified=r("verify-research",[...strict,"--min-support","0.5","--render"]);
  assert.equal(verified.status,"PASS");
  assert.equal(read(dir+"/report.md"),verified.markdown);
  assert.match(verified.markdown,/## References/);
  r("verify-research",[...strict,"--render","out/queue.md"],0,{plain:true,alias:false});
  assert.equal(read("out/queue.md"),verified.markdown);
  r("verify-research",["--render","../outside.md"],1);
  write("src/queue.ts","// unrelated text\nexport const removed = 0;\n");
  assert.match(r("verify-research",["--min-support","0.5"],1).violations.join("\n"),/lexical support/);
});

compare("citations",({research:r,write,read,records})=>{
  r("init-research",init);
  r("record-claim",claimArgs);
  r("record-gap",gapArgs);
  r("verify-research",["--render","report.md"]);
  const check=(args=[],status=0,options)=>r("check-citations",["--file","report.md",...args],status,options);
  assert.deepEqual(check(["--strict"]).canonical,[receipt,"rfc:9110"]);
  write("report.md","Evidence [8] then [5]. Keep `[91]`.\n\n```text\n[92]\n```\n\n## References\n\n- [8] `rfc:9110`\n- [5] `"+receipt+"`\n\n## After\nTail\n");
  const before=check();
  assert.deepEqual(before.invalid_inline,[5,8]);
  check(["--strict"],1);
  const repaired=check(["--repair","--strict"],0,{alias:false});
  assert.ok(repaired.changed);
  const text=read("report.md");
  records.push(text);
  assert.ok(text.includes("Evidence [2] then [1]. Keep `[91]`."));
  assert.ok(text.includes("[92]") && text.includes("## After"));
  assert.equal(check(["--repair"]).changed,false);
  check(["--strict"],0,{plain:true});
  write("report.md","Invented [1].\n\n## References\n\n- [1] `missing.txt`\n");
  assert.equal(check(["--repair","--strict"],1).hallucinated_refs.length,1);
  records.push(read("report.md"));
  write("report.md","No references section [1].\n");
  check(["--repair","--strict"]);
  records.push(read("report.md"));
});

compare("failures",({research:r,read})=>{
  r("init-research",["--question",question]);
  r("init-research",[...init,"--force"]);
  const original=read(ledger);
  r("add-question",["--question",question,"--priority","urgent"],1);
  r("update-question",["--id","missing","--status","resolved"],1);
  r("curate-claim",["--id","absent","--status","curated"],1);
  r("record-contradiction",["--claim-a","C1","--claim-b","C1","--summary","same"],1);
  r("record-gap",[...gapArgs,"--repo-state","absent"],1);
  r("record-gap",[...gapArgs,"--priority","P9"],1);
  r("record-claim",[...claimArgs,"--specific-to-source","maybe"],2);
  for (const [flag,value] of [["--evidence-tier","unknown"],["--question-id","Q9"],["--disconfirmation-probe","weak"],
    ["--primary-receipt","src/queue.ts:77"],["--primary-receipt",ledger],["--primary-receipt","../outside.txt"]]) {
    r("record-claim",[...claimArgs,flag,value],1);
  }
  r("check-citations",[],2);
  r("check-citations",["--file","../outside.md"],1);
  r("verify-research",["--min-support","2"],2);
  r("status",["--bad"],2);
  assert.equal(read(ledger),original);
});
