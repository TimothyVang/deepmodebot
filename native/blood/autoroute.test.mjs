// node native/blood/autoroute.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/autoroute.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

const decision={
  primary_mode:"feature",size:"M",self_grill:"checks",confidence:0.93,
  decoded_intent:"Add a notes panel",deliverables:["Notes panel"],
};
function normalizeNonce(text) {
  const tags=[...text.matchAll(/<\/?untrusted_(?:\*|user_prompt|decision|repo_facts|sibling_skills)_([a-f0-9]{16})>/g)];
  if (!tags.length) return text;
  const nonce=tags[0][1];
  assert.ok(tags.every(m=>m[1]===nonce));
  assert.ok(text.includes("<untrusted_user_prompt_"+nonce+">"));
  assert.ok(text.includes("</untrusted_user_prompt_"+nonce+">"));
  return text.replaceAll("_"+nonce+">","_NONCE>");
}

function compare(label,exercise) {
  test("autoroute "+label,()=>{
    const {repo,env,git}=workspace("autoroute-"+label);
    function write(rel,content) {
      const path=join(repo,rel);
      mkdirSync(dirname(path),{recursive:true});
      writeFileSync(path,content);
    }
    env.DEEPMODEBOT_SKILL_DIR=join(repo,"skills","deepmodebot");
    write("skills/deepmodebot/SKILL.md","# Local catalog\n");
    for (const [dir,names] of Object.entries({
      playbooks:["feature","bug-fix","investigation","tournament","phased-build"],
      techniques:["self-grill","no-comments","architect","security-audit","prior-art","why"],
    })) for (const name of names) write("skills/deepmodebot/references/"+dir+"/"+name+".md","# "+name+"\n\nUse "+name+" on local changes.\n");
    write("skills/deepmodebot/references/flows.md","# Local flows\n\nRead the workflow.\n");
    for (const skill of ["frontend-ui","secrets-and-auth","software-architecture","motion-graphics"]) {
      write("skills/"+skill+"/SKILL.md","---\ndescription: Local "+skill+" guide\n---\n");
    }
    write(".agents/skills/verify-demo/SKILL.md","# Verify demo\n\nCheck the panel.\n");
    write(".agents/skills/verify-demo/guide.md","# Guide\n");
    write("GLOSSARY.md","# Local glossary\n");
    write("factory.json","{}\n");
    git("add","-A");
    git("commit","-qm","Local routing catalog");

    function run(args,input="",status=0) {
      const argv=["autoroute",...args];
      function invoke(exe) {
        const proc=spawnSync(exe,argv,{cwd:repo,env,input,encoding:"utf8",timeout:30000,windowsHide:true});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[exe,...argv,stdout.slice(0,800),stderr].join(" "));
        const text=normalizeNonce(stdout);
        const output=args.includes("--json")&&text.trim()?JSON.parse(text):text;
        return {output,stderr};
      }
      const expected=invoke(rust);
      if (!referenceOnly) assert.deepEqual(invoke(blood),expected,JSON.stringify({argv,input}));
      return expected.output;
    }
    function verify(fields,prompt="Add a notes panel",args=[],status=0) {
      return run(["verify","--decision-stdin","--prompt",prompt,"--json",...args],JSON.stringify({...decision,...fields}),status);
    }
    exercise({repo,env,git,run,verify,write});
  });
}

compare("route",({repo,run})=>{
  for (const [label,count] of [["A",1],["B",2]]) {
    const result=run(["route","--prompt","Add a notes panel for fixture "+label,
      "--root",repo,"--harness","claude","--json"]);
    assert.equal(result.status,"APPROVED");
    assert.equal(result.rounds_used,count);
    if (count===2) assert.equal(result.rounds[1].decision.critic_reviewed,true);
  }
});

compare("menu",({repo,run})=>{
  const prompt="Build a React dashboard like Linear with SQLite and OAuth";
  const packet=run(["menu","--stdin","--root",repo,"--json"],"  "+prompt+"\r\n");
  assert.equal(packet.prompt,prompt);
  assert.equal(packet.repo_facts.has_factory,true);
  assert.equal(packet.repo_facts.has_glossary_or_adrs,true);
  assert.deepEqual(packet.repo_facts.verify_skills,[".agents/skills/verify-demo/SKILL.md"]);
  assert.deepEqual(packet.catalog_counts,{playbooks:5,techniques:6,references:1,sibling_skills:5});
  assert.ok(packet.advisory_prior.seed_analysis.de_anchor_required);
  assert.ok(packet.advisory_prior.reference_skill_hints.includes("skill://frontend-ui"));
  assert.match(packet.llm_router_prompt,/<untrusted_sibling_skills_NONCE>/);
  assert.equal(run(["menu","--root",repo,"--prompt",prompt]),packet.llm_router_prompt+"\n");
  const simple=run(["menu","--prompt","Skip hardcore and check README.md","--json"]);
  assert.deepEqual(simple.repo_facts,{has_root:false});
  assert.equal(simple.hardcore_mode,false);
  assert.match(simple.llm_router_prompt,/<untrusted_user_prompt_NONCE>/);
});

compare("repairs",({repo,env,run,verify})=>{
  const result=verify({secondary_techniques:["self-grill","self-grill"],lean_mode:true},"Add a React panel",["--strict"]);
  assert.equal(result.status,"APPROVED");
  assert.equal(result.auto_repairs.route_file,"references/playbooks/feature.md");
  assert.deepEqual(result.auto_repairs.add_reference_skills,["skill://frontend-ui"]);
  assert.deepEqual(result.auto_repairs.add_secondary_techniques,["no-comments"]);
  assert.deepEqual(result.locked_plan.secondary_techniques,["no-comments","self-grill"]);
  assert.ok(result.locked_plan.read_targets.includes("skill://frontend-ui"));
  const large=verify({size:"L",self_grill:"both",deliverables:["Panel","Tests"]},"Add OAuth login");
  assert.ok(large.auto_repairs.add_secondary_techniques.includes("security-audit"));
  assert.ok(large.auto_repairs.add_secondary_techniques.includes("architect"));
  assert.equal(large.locked_plan.effort,"xhigh");
  const local=verify({primary_mode:"skill://verify-demo",route_file:"skill://verify-demo/guide.md",
    reference_skills:["verify-demo/guide.md","skill://verify-demo/guide.md"]},"Check panel behavior",["--root",repo]);
  assert.equal(local.status,"APPROVED");
  assert.deepEqual(local.locked_plan.reference_skills,["skill://verify-demo/guide.md"]);
  const path=join(env.HOME,"decision.json");
  writeFileSync(path,JSON.stringify({...decision,size:"S",confidence:"0.81"}));
  assert.match(run(["verify","--decision-file",path]),/APPROVED/);
  const read=verify({primary_mode:"investigation",size:"none",self_grill:"none"},"Read the project guide");
  assert.equal(read.status,"APPROVED");
});

compare("critic",({verify,run})=>{
  const first=verify({confidence:0.72},"Add notes",["--strict"],2);
  assert.equal(first.status,"CRITIC_REQUIRED");
  assert.match(first.critic_prompt,/<untrusted_decision_NONCE>/);
  assert.deepEqual(first.critic_reasons,["confidence 0.72 < 0.80"]);
  assert.equal(first.locked_plan,null);
  assert.equal(verify({confidence:0.72,critic_reviewed:true},"Add notes",["--critic-round","2","--strict"]).status,"APPROVED");
  assert.equal(verify({},"Self-grill this diff").status,"CRITIC_REQUIRED");
  for (const fields of [
    {critic_reviewed:true},{primary_mode:"absent"},{route_file:"references/playbooks/bug-fix.md"},
    {size:"none"},{primary_mode:"investigation",size:"M"},{secondary_techniques:"oops",reference_skills:{}},
    {size:"XL",self_grill:"never",confidence:1.25,hardcore_mode:"yes",deliverables:[],decoded_intent:""},
    {reference_skills:["missing","frontend-ui/absent.md"],secondary_techniques:["unknown"]},
    {hardcore_mode:false},{confidence:"unknown"},
  ]) {
    const bad=verify(fields);
    assert.equal(bad.status,"REJECTED",JSON.stringify(fields));
    assert.ok(bad.violations.length);
    assert.equal(bad.locked_plan,null);
  }
  assert.equal(verify({size:"S",self_grill:"none"},"Update OAuth login",["--strict"],2).status,"REJECTED");
  assert.match(run(["verify","--decision-stdin"],"{}"),/REJECTED/);
});

compare("seeds",({verify})=>{
  const link="Build notes like https://github.com/acme/paper with offline sync";
  assert.equal(verify({size:"S"},link).status,"REJECTED");
  const compared=verify({self_grill:"none"},link);
  assert.equal(compared.auto_repairs.upgrade_self_grill,"both");
  assert.ok(compared.locked_plan.secondary_techniques.includes("prior-art"));
  assert.ok(compared.locked_plan.secondary_techniques.includes("architect"));
  assert.equal(compared.locked_plan.seed_ledger.min_alternatives,2);
  assert.doesNotMatch(compared.locked_plan.seed_ledger.seed_blind_prompt,/acme/);
  const prompt="Build a local index with a radix tree";
  const seed={seed:"radix tree",kind:"mechanism",quote:"radix tree"};
  const ledger=verify({underlying_job:"Index notes",candidate_seeds:[seed]},prompt).locked_plan.seed_ledger;
  assert.match(ledger.seed_blind_prompt,/\[SEED-MASKED\]/);
  assert.equal(ledger.underlying_job,"Index notes");
  assert.equal(verify({candidate_seeds:[{...seed,pinned:true}]},prompt).locked_plan.seed_ledger.min_alternatives,0);
  for (const candidate_seeds of [true,[{...seed,quote:"wrong quote"}],[{...seed,kind:"other"}],[{...seed,seed:""}]]) {
    assert.equal(verify({candidate_seeds},prompt).status,"REJECTED");
  }
});

compare("reroute",({repo,run,git,write})=>{
  const args=["reroute","--root",repo,"--current-mode","bug-fix","--current-size","S"];
  const clean=run([...args,"--json"]);
  assert.equal(clean.reroute_needed,false);
  const two=run([...args,"--competing-shapes","2","--json"]);
  assert.deepEqual(two.add_techniques,["architect"]);
  write("src/auth.ts","// Local user record\nexport const active = user => user.active;\n");
  git("add","src/auth.ts");
  const changed=run([...args,"--competing-shapes","3","--failed-attempts","2","--json"]);
  assert.equal(changed.recommended_mode,"investigation");
  assert.equal(changed.recommended_size,"M");
  assert.deepEqual(changed.add_principles,["attack-the-premise"]);
  assert.deepEqual(changed.add_techniques,["arena","no-comments","security-audit","self-grill"]);
  assert.match(run(args),/reroute_needed=true/);
});

compare("errors",({repo,run})=>{
  run(["--help"]);
  for (const args of [
    [],["unknown"],["menu","--prompt"],["menu","--stdin"],["menu","--bad"],
    ["menu","--prompt","fix it","--root",join(repo,"absent")],
    ["verify"],["verify","--strict"],["verify","--critic-round","3"],["verify","--decision-stdin"],
    ["verify","--decision-file"],["verify","--unknown"],["reroute"],["reroute","--current-mode"],
    ["reroute","--failed-attempts","oops"],["reroute","--competing-shapes","-1"],["reroute","--bad"],
  ]) run(args,args.includes("--decision-stdin")?"{":"",2);
});

compare("api-engineering",({repo,run,verify,write})=>{
  write("skills/api-engineering/SKILL.md","---\ndescription: API engineering guide\n---\n");
  for (const prompt of [
    "design a webhook",
    "design a public REST API",
    "design a login API",
    "design a highly available payments API",
    "document an HTTP endpoint",
    "document an HTTP endpoint reachable through a VPC endpoint",
    "implement a RESTful service",
    "implement Standard Webhooks verification",
    "verify Stripe webhook signatures using the raw body",
    "ensure idempotency for payments",
    "ensure idempotency for payments stored in a database",
    "ensure idempotency for client requests stored in a database",
    "ensure idempotency for POST mutations backed by a database",
    "implement idempotency keys",
    "prevent SSRF in webhook delivery",
    "build a GraphQL endpoint",
    "define a gRPC service",
    "stream updates over server-sent events",
    "add a WebSocket reconnect loop",
  ]) {
    const packet=run(["menu","--root",repo,"--prompt",prompt,"--json"]);
    assert.ok(packet.advisory_prior.reference_skill_hints.includes("skill://api-engineering"),prompt);
  }
  for (const negativePrompt of [
    "ensure idempotency for database migrations",
    "ensure idempotency for database migrations on retry",
    "ensure idempotency for database mutations",
    "ensure idempotency for database deletes",
    "create a VPC endpoint",
    "create a VPC interface endpoint",
    "create a public VPC endpoint",
  ]) {
    const packet=run(["menu","--root",repo,"--prompt",negativePrompt,"--json"]);
    assert.ok(!packet.advisory_prior.reference_skill_hints.includes("skill://api-engineering"),negativePrompt);
  }
  const checked=verify({},"design a webhook",["--strict"]);
  assert.equal(checked.status,"APPROVED");
  assert.deepEqual(checked.auto_repairs.add_reference_skills,["skill://api-engineering"]);
});
