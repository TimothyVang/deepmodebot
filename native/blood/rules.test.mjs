// node native/blood/rules.test.mjs .scratch/dmb-blood.exe [dmb]
import assert from "node:assert/strict";
import {assertSpawned} from "./fixture.mjs";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {existsSync,mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {rust,blood,referenceOnly,workspace,moveFolder} from "./live.test.mjs";

const baseline = "# Rules\n- Keep commits atomic.\n";
const draft = baseline+"- Run the local checks.\n";
const store = ".deepmodebot/rules";
const hash = body=>createHash("sha256").update(body).digest("hex");

function compare(name,exercise) {
  test("owner rules "+name,()=>{
    const label = "rules-"+name.split(" ")[0];
    function scenario(exe) {
      const {repo,env,git} = workspace(label);
      const sink = join(env.HOME,"notifications.jsonl");
      env.DEEPMODEBOT_NOTIFY_SINK = sink;
      git("config","core.autocrlf","false");
      const records = [];
      const read = file=>readFileSync(join(repo,file),"utf8");
      function write(file,body,root=repo) {
        const path = join(root,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,body);
      }
      write("AGENTS.md",baseline);
      write(".gitignore","/.scratch/\n");
      write(".scratch/draft.md",draft);
      // The CLI requires the owner's terminal for init. Supply a known v2
      // baseline as input and keep every confirmation attempt noninteractive.
      function seed(root=repo) {
        const approved = {};
        if(root===repo) {
          approved["AGENTS.md"] = hash(baseline);
          write(store+"/approved/"+hash(baseline),baseline);
        }
        const history = [{at:"2026-01-02T03:04:05Z",action:"init",items:Object.keys(approved)}];
        write(store+"/ledger.json",JSON.stringify({version:2,approved,history},null,2)+"\n",root);
        if(root===repo) {
          git("add",".");
          git("commit","-qm","Owner baseline");
        }
      }
      function run(args,{status=0,input="",json=false,program=exe}={}) {
        const result = spawnSync(program,args,{cwd:repo,env,input,encoding:"utf8",timeout:30000,windowsHide:true});
        assertSpawned(result);
        const {stdout,stderr} = result;
        assert.equal(result.status,status,[program,...args,stdout,stderr].join(" "));
        const output = json ? JSON.parse(stdout) : stdout;
        records.push({output,stderr,status});
        return {output,stderr};
      }
      const rules = (args,opts)=>run(["rules",...args],opts);
      const json = (args,status=0)=>rules([...args,"--json"],{json:true,status}).output;
      const gate = (args,status=0)=>run(["gate","rules",...args,"--json"],{json:true,status}).output;
      function notifications() {
        const rows = readFileSync(sink,"utf8").trim().split(/\r?\n/).map(line=>JSON.parse(line));
        records.push(rows);
        return rows;
      }
      function propose() {
        const {output} = rules(["propose","--item","AGENTS.md","--file",".scratch/draft.md","--by","reviewer","--reason","Add local test step","--json"]);
        const id = "p"+hash("AGENTS.md\0"+draft).slice(0,7);
        assert.ok(output.includes("["+id+"]"));
        assert.equal(read("AGENTS.md"),baseline);
        const proposal = JSON.parse(read(store+"/proposals/"+id+".json"));
        assert.equal(proposal.content,draft);
        assert.equal(proposal.base_sha256,hash(baseline));
        records.push(proposal);
        return id;
      }
      exercise({repo,env,git,read,write,seed,run,rules,json,gate,notifications,propose});
      const normalized = JSON.parse(JSON.stringify(records,(key,value)=>{
        if(key==="proposed_at") {
          assert.ok(Number.isFinite(Date.parse(value)));
          return "<time>";
        }
        return value;
      }));
      return {home:env.HOME,records:normalized};
    }
    const expected = scenario(rust);
    if(referenceOnly) return;
    // Watch fingerprints include absolute paths. Reuse the same isolated
    // home path with entirely fresh Git, ledger, notification and cache state.
    moveFolder(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("disabled ledger, user scope and argument errors",({json,rules,gate,repo,write})=>{
  write(".cursor/rules/style.mdc","Use sentence case.\n");
  write("node_modules/pkg/AGENTS.md","Dependency\n");
  const disabled = json(["status","--root",repo]);
  assert.equal(disabled.enabled,false);
  assert.deepEqual(disabled.rule_files,[".cursor/rules/style.mdc","AGENTS.md"]);
  assert.equal(gate([]).enabled,false);
  assert.equal(json(["check"]).ok,true);
  assert.match(rules(["status"]).output,/approval is off/);
  assert.equal(json(["status","--user"]).enabled,false);
  assert.match(rules(["init"],{status:1}).stderr,/terminal/);
  assert.equal(existsSync(join(repo,store,"ledger.json")),false);
  for(const args of [["review"],["propose"],["propose","--item","README.md","--file",".scratch/draft.md","--reason","ordinary file"],["watch","--format","bad"],["watch","--notify","invalid"]]) {
    assert.ok(rules(args,{status:1}).stderr);
  }
});

compare("proposal review, history and owner confirmation",({seed,rules,json,gate,read,propose})=>{
  seed();
  const initial = read(store+"/ledger.json");
  assert.equal(json(["status"]).items[0].state,"approved");
  assert.equal(json(["log"])[0].action,"init");
  assert.match(rules(["log"]).output,/baseline of 1/);
  assert.match(rules(["approve","--all"]).output,/No pending/);
  const id = propose();
  assert.equal(json(["status"]).pending,1);
  assert.equal(json(["review"])[0].id,id);
  assert.match(rules(["review"]).output,/local checks/);
  const pending = gate([]);
  assert.equal(pending.ok,true);
  assert.equal(pending.findings[0].rule,"rules-proposal-pending");
  assert.equal(pending.findings[0].severity,"P2");
  assert.equal(json(["check","--staged"]).ok,true);
  for(const args of [["approve",id],["reject","--all"]]) {
    assert.match(rules(args,{status:1}).stderr,/terminal/);
    assert.equal(read(store+"/ledger.json"),initial);
    assert.equal(read("AGENTS.md"),baseline);
    assert.equal(json(["review"])[0].id,id);
  }
  assert.ok(rules(["reject","unknown"],{status:1}).stderr);
});

compare("staged and unstaged rule edits",({seed,write,git,gate,json,rules})=>{
  seed();
  assert.equal(gate([]).ok,true);
  write("AGENTS.md",draft);
  assert.equal(gate(["check"],1).ok,false);
  assert.equal(json(["status"]).items[0].state,"changed");
  assert.equal(gate(["--staged"]).ok,true);
  git("add","AGENTS.md");
  write("AGENTS.md",baseline);
  assert.equal(gate([]).ok,true);
  assert.equal(gate(["--staged","--base","HEAD"],1).ok,false);
  assert.match(rules(["check","--staged"],{status:1}).output,/BLOCKED/);
});

compare("watch formats and notification deduplication",({seed,env,rules,propose,notifications})=>{
  const watch = (format,args=[])=>rules(["watch","--format",format,...args],{json:format!=="text"}).output;
  assert.match(watch("text"),/rules init --user/);
  seed(env.HOME);
  seed();
  assert.equal(watch("text").trim(),"deepmodebot rules: nothing pending.");
  propose();
  const channels = ["--notify","toast,orca"];
  assert.equal(watch("json",channels).pending,1);
  assert.equal(watch("json",channels).pending,1);
  assert.match(watch("agy").systemMessage,/AGENTS\.md/);
  assert.match(watch("claude").hookSpecificOutput.additionalContext,/AGENTS\.md/);
  assert.match(watch("omp").message,/AGENTS\.md/);
  const sent = notifications();
  assert.equal(sent.filter(n=>n.channel==="toast").length,1);
  assert.deepEqual(sent.filter(n=>n.channel==="orca").map(n=>n.unread),[true,false]);
});

compare("guard paths and command input",({repo,seed,rules,notifications})=>{
  function guard(paths,command="") {
    return rules(["guard"],{input:JSON.stringify({cwd:repo,paths,command}),json:true}).output;
  }
  assert.equal(guard(["AGENTS.md"]).block,false);
  seed();
  assert.equal(guard(["README.md"],"git status").block,false);
  assert.equal(guard(["AGENTS.md"]).block,true);
  assert.equal(guard(["AGENTS.md"]).block,true);
  assert.equal(notifications().length,1);
  assert.equal(guard([store+"/ledger.json"]).block,true);
  assert.equal(guard([],"echo updated >> AGENTS.md").block,true);
  assert.equal(guard([],"dmb rules approve --all").block,true);
  assert.equal(guard([],"git commit --no-verify -m test").block,true);
});

compare("memory convention enters owner review",({seed,json,run,repo})=>{
  run(["memory","put","--root",repo,"--key","style","--kind","convention","--content","Use sentence case for headings."],{program:rust});
  seed();
  const pending = json(["review"]);
  assert.ok(pending.some(change=>change.item==="memory:style"));
  assert.equal(json(["status"]).pending,1);
});

compare("committed trust, history and snapshot integrity",({seed,write,read,gate,git})=>{
  seed();
  const path = store+"/ledger.json";
  const original = read(path);
  const ledger = JSON.parse(original);
  const check = (rule,args=[])=>{
    const result = gate(args,1);
    assert.ok(result.findings.some(f=>f.rule===rule && f.severity==="P0"),JSON.stringify(result));
  };
  check("rules-base-missing",["--base","absent-ref"]);
  write(path,JSON.stringify({...ledger,history:[]}));
  check("rules-ledger-rollback");
  write(path,JSON.stringify({...ledger,approved:{}}));
  check("rules-ledger-edited");
  write(path,"{");
  check("rules-ledger-malformed");
  write(path,original);
  write(store+"/approved/"+hash(baseline),"edited");
  check("rules-snapshot-missing");
  git("rm","--cached",path);
  check("rules-ledger-removed",["--staged"]);
});

compare("secondary slop check keeps stdout valid JSON",({seed,write,run})=>{
  seed();
  write("AGENTS.md",draft);
  const {output,stderr} = run(["gate","slop","--no-linters","--json"],{json:true,status:1});
  assert.equal(output.ok,true);
  assert.match(stderr,/rule-gate \[BLOCKED\]/);
  assert.match(stderr,/rules-unapproved/);
});
