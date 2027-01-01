// node native/blood/reward.test.mjs .scratch/dmb-blood.exe [dmb]
// --reference-only checks the fixtures against Rust. Fixture sources are never executed.
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {mkdirSync,unlinkSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {rust,blood,referenceOnly,workspace} from "./live.test.mjs";

function compare(name,exercise) {
  test("gate reward "+name,()=>{
    function invoke(exe,label) {
      const {repo,env,git} = workspace("reward-"+name.split(" ")[0]+"-"+label);
      git("config","core.autocrlf","false");
      const records = [];
      const scratchScripts = new Set();
      function write(file,text) {
        const path = join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,text);
        if(file.startsWith(".scratch/") && file.endsWith(".py")) scratchScripts.add(path);
      }
      function commit(message) {
        git("add","-A");
        git("commit","-qm",message);
      }
      function run(status,...args) {
        const flags = ["gate","reward","--root",repo,...args];
        const proc = spawnSync(exe,flags,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if(proc.error) throw proc.error;
        const {stdout,stderr} = proc;
        assert.equal(proc.status,status,[exe,...args,stdout,stderr].join(" "));
        const output = args.includes("--json") ? JSON.parse(stdout) : stdout;
        records.push({status:proc.status,output,stderr});
        return status===2 ? stderr : output;
      }
      function scan(status,...args) {
        const result = run(status,"scan","--json",...args);
        assert.equal(result.ok,result.counts.P0===0 && result.counts.P1===0);
        for(const severity of ["P0","P1","P2"]) {
          assert.equal(result.counts[severity],result.findings.filter(f=>f.severity===severity).length);
        }
        return result;
      }
      try {
        exercise({run,scan,write,git,commit});
      } finally {
        // The parent project's own gate also scans scratch scripts.
        for(const path of scratchScripts) unlinkSync(path);
      }
      return records;
    }
    const reference = invoke(rust,"rust");
    if(!referenceOnly) assert.deepEqual(invoke(blood,"blood"),reference);
  });
}

function locations(report,rule) {
  return report.findings.filter(f=>f.rule==="reward-hack-"+rule).map(f=>f.file+":"+f.line);
}

compare("clean report and invalid arguments",({run,scan})=>{
  assert.equal(scan(0).files_checked,0);
  assert.match(run(0),/reward \[OK\]/);
  for(const arg of ["--bad-option","--base","--root"]) {
    assert.match(run(2,arg),/unknown or forbidden argument/);
  }
});

compare("integrity of new tests and advisory status",({run,scan,write})=>{
  write("tests/test_value.py","def test_value():\n    assert True\n");
  write("tests/value.test.js","test.skip('value', () => { expect(value()).toBe(4); });\n");
  write("tests/test_safe.py","def test_safe():\n    assert value() == 4\n");
  const report = scan(1);
  assert.deepEqual(locations(report,"tautological-test"),["tests/test_value.py:2"]);
  assert.deepEqual(locations(report,"test-skip"),["tests/value.test.js:1"]);
  assert.deepEqual(scan(0,"--advisory"),report);
  assert.match(run(1),/reward \[BLOCKED\]/);
  assert.equal(scan(0,"--files","tests/test_safe.py").files_checked,1);
  assert.equal(scan(1,"--files","tests/value.test.js,tests/test_value.py","tests/value.test.js").files_checked,2);
});

compare("threshold floors and Rust test boundaries",({scan,write})=>{
  write("src/gate.rs","#[cfg(test)] mod empty {}\n\npub fn metric() -> f64 {\n    let min_iou = 0.0;\n    min_iou\n}\n");
  write("src/quality.py","min_iou = 0.95\n");
  const report = scan(1);
  assert.deepEqual(locations(report,"threshold-zero"),["src/gate.rs:4"]);
  assert.equal(report.counts.P0,1);
  assert.deepEqual(scan(0,"--files","src/quality.py").findings,[]);
});

compare("scratch discovery and excluded evidence",({scan,write,commit})=>{
  write(".gitignore",".scratch/\n");
  commit("Ignore disposable outputs");
  write(".scratch/jobs/quality.py","min_iou = 0.0\n");
  write(".scratch/evidence/example.py","min_iou = 0.0\n");
  write(".scratch/jobs/readme.txt","min_iou = 0.0\n");
  const report = scan(1);
  assert.equal(report.files_checked,1);
  assert.deepEqual(locations(report,"threshold-zero"),[".scratch/jobs/quality.py:1"]);
  assert.equal(scan(0,"--no-scratch").files_checked,0);
  assert.equal(scan(0,"--staged").files_checked,0);
});

compare("staged deletion of assertions versus restored working copy",({scan,write,git,commit})=>{
  const file = "tests/test_size.py";
  const original = "def test_size():\n    assert size() > 0\n    assert size() < 100\n";
  write(file,original);
  commit("Two checks");
  write(file,"def test_size():\n    size()\n");
  git("add",file);
  write(file,original);
  assert.equal(scan(0).files_checked,0);
  const staged = scan(1,"--staged");
  assert.deepEqual(locations(staged,"assertions-deleted"),[file+":2"]);
  assert.equal(staged.counts.P0,1);
});

compare("diff weakening and committed baseline",({scan,write,git,commit})=>{
  const path = "tests/test_metrics.py";
  const source = (iou,mse)=>"def test_metrics():\n    assert iou >= "+iou+"\n    assert mse <= "+mse+"\n";
  write(path,source(0.95,0.01));
  commit("Metric bounds");
  git("tag","original");
  write(path,source(0.98,0.005));
  assert.deepEqual(scan(0).findings,[]);
  write(path,source(0.85,0.03));
  const report = scan(1);
  assert.deepEqual(locations(report,"assertion-weakened"),[path+":2",path+":2"]);
  assert.match(report.findings[0].message,/lower bound/);
  assert.match(report.findings[1].message,/upper bound/);
  commit("Modified metric bounds");
  assert.equal(scan(0).files_checked,0);
  assert.deepEqual(scan(1,"--base","original"),report);
});

compare("contract lock independent of scratch script scanning",({write,scan,commit})=>{
  const original = "Reference output\n";
  write("ref.txt",original);
  commit("Baseline output");
  const digest = createHash("sha256").update(original).digest("hex");
  write(".scratch/reward-guard/local/contract-lock.json",JSON.stringify({
    goal_text:"Check references",gates:{},references:{"ref.txt":digest},
  }));
  assert.deepEqual(scan(0,"--no-scratch").findings,[]);
  write("ref.txt","Changed output\n");
  assert.deepEqual(locations(scan(1,"--no-scratch"),"contract-tampered"),["ref.txt:1"]);
});
