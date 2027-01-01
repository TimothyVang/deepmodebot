// node native/blood/diff_coverage.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/diff_coverage.test.mjs --reference-only [dmb]
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

// Keep patch files, reports and plans outside the Git worktree. Both binaries
// see the same commit IDs and paths, and write independent plan files.
function compare(name,prepare) {
  test("diff-coverage "+name,()=>{
    const {repo,env,git,initial}=workspace("diff-coverage-"+name);
    git("config","core.autocrlf","false");
    const store=(path,data)=>{
      mkdirSync(dirname(path),{recursive:true});
      writeFileSync(path,data);
      return path;
    };
    const file=(path,data)=>store(join(repo,path),data);
    const fixture=(path,data)=>store(join(env.HOME,path),data);
    const exercise=prepare({file,fixture,git,initial,repo});
    const before=git("status","--porcelain=v1","-uall");
    function run(exe,label) {
      const records=[];
      const cli=(args,expected=0)=>{
        const result=spawnSync(exe,["diff-coverage",...args],{
          cwd:repo,env,input:"",encoding:"utf8",timeout:30000,windowsHide:true,
        });
        if(result.error) throw result.error;
        const {status,stdout,stderr}=result;
        assert.equal(status,expected,[label,...args,stdout,stderr].join(" "));
        const output=args.includes("--json") && stdout ? JSON.parse(stdout) : stdout;
        records.push({status,output,stderr});
        return output;
      };
      exercise(cli,join(env.HOME,label+"-plan.json"));
      assert.equal(git("status","--porcelain=v1","-uall"),before);
      return records;
    }
    const expected=run(rust,"rust");
    if(!referenceOnly) assert.deepEqual(run(blood,"blood"),expected);
  });
}

compare("plan",({file,fixture,git,initial,repo})=>{
  file("src/session.rs","pub fn login() {}\n");
  file("src/math.rs","fn sum() {}\nfn diff() {}\n");
  file("src/calc.rs","fn one() {}\n");
  file("docs/guide.md","Guide\n");
  file("tests/sample.rs","#[test]\nfn test_sum() {}\n");
  file("web/card.tsx","export const Card = () => null;\n");
  file("package-lock.json","{}\n");
  file("bundle.min.js","let a=1;\n");
  file("image.bin",Buffer.from([0,1,2,3]));
  git("rm","-q","README.md");
  git("add",".");
  git("commit","-qm","Add files for review");
  const range=["--base",initial,"--head","HEAD"];
  const patch=fixture("review.patch",git("diff","--no-color",initial,"HEAD")+"\n");
  file("src/math.rs","fn sum() {}\nfn diff() {}\nfn ratio() {}\n");
  file("src/notes here.rs","fn example() {}\n");
  return (cli,out)=>{
    const committed=cli(["plan",repo,...range,"--max-batch-files","1","--out",out,"--json"]);
    assert.deepEqual(JSON.parse(readFileSync(out,"utf8")),committed);
    assert.equal(committed.total_changed,10);
    assert.deepEqual(committed.excluded.map(x=>x.reason).sort(),["binary","deleted","lockfile","minified"]);
    assert.equal(committed.reviewable_count,6);
    assert.equal(committed.batches.length,6);
    assert.equal(committed.loc_summary.meaningful_added,5);
    const fromPatch=cli(["plan","--diff",patch,"--max-file-lines","1","--json"]);
    assert.equal(fromPatch.excluded.filter(x=>x.reason.startsWith("oversized")).length,2);
    cli(["plan","--diff",patch,"--max-batch-lines","2"]);
    const working=cli(["plan","--repo",repo,"--include-untracked","--json"]);
    assert.deepEqual(working.reviewable.map(x=>x.path).sort(),["src/math.rs","src/notes here.rs"]);
    assert.equal(cli(["plan","--json"]).total_changed,1);
    cli(["plan","--diff","not-found.patch"],1);
    cli(["plan","--unknown"],2);
    cli(["--help"]);
  };
});

compare("verify",({file,fixture,repo})=>{
  file("mod.rs","fn main() {\n    run();\n}\n");
  file("tools.rs","fn run() {}\n");
  file("docs/notes.md","Notes\n");
  file("Cargo.lock","version = 4\n");
  const valid=fixture("valid.json",JSON.stringify({findings:[
    {path:"mod.rs",line:2,start_line:1,end_line:3},{path:"tools.rs",line:0,end_line:null},
  ]}));
  const invalid=fixture("invalid.json",JSON.stringify([
    {},{path:"missing.rs",line:1},{path:"mod.rs",line:4,start_line:3,end_line:1},
    {path:"tools.rs",line:-1},
  ]));
  const empty=fixture("empty.patch","");
  return (cli,out)=>{
    const plan=cli(["plan","--include-untracked","--out",out,"--json"]);
    assert.equal(plan.reviewable_count,3);
    const verify=["verify",out];
    const partial=cli([...verify,"--reviewed","mod.rs","--json"],1);
    assert.equal(partial.coverage_rate,0.3333);
    assert.deepEqual(partial.missing_files.slice().sort(),["docs/notes.md","tools.rs"]);
    cli([...verify,"--reviewed","mod.rs"],1);
    const complete=cli([...verify,"--repo",repo,"--reviewed","mod.rs","tools.rs","--skipped","docs/notes.md=  copy edit  ","--findings",valid,"--json"]);
    assert.equal(complete.ok,true);
    assert.equal(complete.skipped_files,1);
    assert.equal(complete.skipped["docs/notes.md"],"copy edit");
    assert.equal(complete.excluded_files,1);
    cli([...verify,"--all-reviewed","--skipped","tools.rs=already reviewed"]);
    const errors=cli([...verify,"--all-reviewed","--findings",invalid,"--json"],1);
    assert.equal(errors.position_errors.length,5);
    assert.equal(errors.reviewed_files,3);
    cli([...verify,"--all-reviewed","--findings",invalid],1);
    cli([...verify,"--skipped","mod.rs"],2);
    cli([...verify,"--skipped","mod.rs= "],2);
    cli(["verify"],2);
    cli(["verify","missing-plan.json"],1);
    cli(["plan","--diff",empty,"--out",out,"--json"]);
    const none=cli([...verify,"--json"]);
    assert.equal(none.total_files,0);
    assert.equal(none.coverage_rate,1);
  };
});

compare("report",({file,fixture,git,initial,repo})=>{
  file("pkg/calc.go","package calc\nfunc Total() int {\n  n := 2\n  return n\n}\n");
  git("add","pkg/calc.go");
  git("commit","-qm","Add calculation");
  const patch=fixture("calc.patch",git("diff","--no-color","-U0",initial,"HEAD")+"\n");
  const empty=fixture("blank.patch","");
  const lcov=fixture("coverage.info","TN:\nSF:pkg/calc.go\nDA:2,1\nDA:3,0\nDA:4,0\nDA:5,1\nend_of_record\n");
  const xml=fixture("coverage.xml",'<coverage><packages><package><classes><class filename="pkg/calc.go"><lines><line number="2" hits="1"/><line number="3" hits="1"/><line number="4" hits="0"/><line hits="1" number="5"/></lines></class></classes></package></packages></coverage>');
  const go=fixture("cover.out","mode: set\nexample.org/demo/pkg/calc.go:2.1,3.9 2 1\nexample.org/demo/pkg/calc.go:4.1,5.2 2 0\n");
  const unmatched=fixture("other.info","SF:other.go\nDA:1,1\nend_of_record\n");
  const unknown=fixture("unknown.txt","No coverage here\n");
  return cli=>{
    const report=["report","--diff",patch];
    for(const [format,path,pct] of [["lcov",lcov,50],["cobertura",xml,75],["gocover",go,50]]) {
      const auto=cli([...report,"--coverage",path,"--json"]);
      assert.equal(auto.format,format);
      assert.equal(auto.coverage_percent,pct);
      assert.equal(auto.total_changed_lines,5);
      assert.equal(auto.instrumented_changed_lines,4);
      const explicit=cli([...report,"--"+format,path,"--min-pct",String(pct),"--json"]);
      assert.deepEqual(explicit,auto);
      cli([...report,"--"+format,path,"--min-pct",String(pct+1)],1);
    }
    const fromGit=cli(["coverage","--repo",repo,"--base",initial,"--head","HEAD","--lcov",lcov,"--json"]);
    assert.deepEqual(fromGit.files[0].uncovered_hunks,[{start_line:3,end_line:4}]);
    assert.equal(cli(["--diff",patch,"--lcov",unmatched,"--json"]).coverage_percent,0);
    assert.equal(cli(["report","--diff",empty,"--coverage",lcov,"--json"]).coverage_percent,100);
    cli([...report,"--coverage",unknown],1);
    cli([...report,"--min-pct","101","--lcov",lcov],2);
    cli([...report,"--min-pct","NaN"],2);
    cli([...report,"--min-pct"],2);
    cli(report,2);
  };
});
