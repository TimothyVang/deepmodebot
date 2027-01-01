// node native/blood/ws.test.mjs .scratch/dmb-blood.exe [dmb]
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {copyFileSync, mkdirSync, readFileSync, unlinkSync, writeFileSync} from "node:fs";
import {join} from "node:path";
import {DatabaseSync} from "node:sqlite";
import test from "node:test";
import {blood, referenceOnly, rust, workspace} from "./live.test.mjs";

// macOS links its own SQLite, which lays out the same rows in a different number of pages.
const ownSqlite = process.platform === "darwin";

function snapshot(path) {
  const db = new DatabaseSync(path, {readOnly:true});
  try {
    const rows = sql => db.prepare(sql).all();
    assert.deepEqual(rows("PRAGMA foreign_key_check"), []);
    return {
      files:rows("SELECT repo_key,worktree_key,rel_path,size,lang,role,blob_sha FROM files ORDER BY worktree_key,rel_path"),
      symbols:rows("SELECT repo_key,worktree_key,rel_path,name,kind,line,signature FROM symbols ORDER BY worktree_key,rel_path,line,name"),
      removed:rows("SELECT * FROM worktree_deleted ORDER BY worktree_key,rel_path"),
    };
  } finally {
    db.close();
  }
}

if (!referenceOnly) test("Blood indexes and measures its own entry point and excludes raw source examples",()=>{
  const {repo,env,git}=workspace("blood-source-map");
  for (const name of ["main.blood","quality_blood.blood"]) {
    copyFileSync(new URL("./"+name,import.meta.url),join(repo,name));
    git("add",name);
  }
  git("commit","-qm","Index Blood source files");
  const db=join(env.HOME,"source.db");
  function run(...args) {
    const result=spawnSync(blood,[...args,"--json"],{cwd:repo,env,encoding:"utf8",windowsHide:true,timeout:30000});
    assert.equal(result.status,0,result.stderr);
    return JSON.parse(result.stdout);
  }
  const index=()=>run("map","build","--offline","--no-orca","--db",db);
  index();
  const rows=snapshot(db);
  assert.ok(rows.files.some(f=>f.rel_path==="main.blood" && f.lang==="blood" && f.role==="entrypoint"));
  const names=rows.symbols.filter(s=>s.kind==="function").map(s=>s.name).sort();
  assert.deepEqual(names,["cq_blood_decls","cq_blood_string","cq_blood_string_byte","main"]);
  const helper=rows.symbols.find(s=>s.name==="cq_blood_string_byte");
  assert.equal(helper.rel_path,"quality_blood.blood");
  const source=readFileSync(join(repo,helper.rel_path),"utf8").split("\n");
  assert.match(source[helper.line-1],/^priv fn cq_blood_string_byte\(/);
  const legacy=new DatabaseSync(db);
  try {
    legacy.exec("DELETE FROM symbols WHERE rel_path='main.blood'; UPDATE files SET lang='text' WHERE rel_path='main.blood'");
  } finally { legacy.close(); }
  run("map","sync","--offline","--no-orca","--db",db);
  assert.deepEqual(snapshot(db),rows);
  const mapped=run("gate","map","--root",repo);
  assert.deepEqual(mapped.entries.flatMap(item=>item.symbols).sort(),names);
  const measured=run("gate","quality","scan","--functions","--all","--no-receipt");
  assert.deepEqual(measured.functions.map(item=>item.name).sort(),names);
  assert.equal(measured.functions.find(item=>item.name===helper.name).line,helper.line);
  const main=measured.functions.find(item=>item.name==="main");
  assert.ok(main.end_line>main.line && main.cyclomatic>1);
});

function fixture(label) {
  const {repo, env, git} = workspace(label);
  mkdirSync(join(repo,"src"));
  writeFileSync(join(repo,".gitignore"), "/.scratch/\n");
  writeFileSync(join(repo,"README.md"), "# Local demo\n## Architecture\n");
  writeFileSync(join(repo,"src/main.rs"), "pub struct EngineState { pub ticks: u64 }\npub fn boot_workspace_engine() {}\n");
  writeFileSync(join(repo,"src/helper.rs"), "pub fn helper_module() {}\n");
  git("add",".");
  git("commit","-qm","Map inputs");
  const paths = ["reference.db","candidate.db"].map(file => join(env.HOME,file));
  function compare(args, {cwd=repo, cross=false, text=false}={}) {
    function run(exe, db) {
      const command = ["map",...args,"--db",db,"--offline","--no-orca",...(text ? [] : ["--json"])];
      const result = spawnSync(exe,command,{cwd,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
      if (result.error) throw result.error;
      const {status,stderr,stdout} = result;
      assert.equal(status,0,[exe,...command,stderr,stdout].join(" "));
      assert.equal(stderr,"");
      if (text) {
        const shown = stdout.replaceAll("\r\n","\n").replace(/ in [\d.]+ms/g," in <time>ms");
        return ownSqlite ? shown.replace(/\b[1-9]\d*\.\d( ?KB\b)/g,"<size>$1") : shown;
      }
      const data = JSON.parse(stdout);
      for (const row of data.workspaces ?? []) {
        assert.ok(Number.isFinite(row.updated_at) && row.updated_at > 0);
        delete row.updated_at;
      }
      for (const row of [data,data.sync].filter(Boolean)) {
        if ("elapsed_ms" in row) {
          assert.ok(Number.isFinite(row.elapsed_ms) && row.elapsed_ms >= 0);
          delete row.elapsed_ms;
        }
        if (ownSqlite && row.db_size_kb > 0) row.db_size_kb = "<size>";
        if ("db_path" in row) {
          assert.equal(row.db_path.replaceAll("\\","/"),db.replaceAll("\\","/"));
          row.db_path = "<db>";
        }
      }
      return data;
    }
    const expected = run(rust,paths[Number(cross)]);
    if (!referenceOnly) {
      assert.deepEqual(run(blood,paths[Number(!cross)]),expected,args.join(" "));
    }
    return expected;
  }
  function checkRows() {
    const expected = snapshot(paths[0]);
    if (!referenceOnly) assert.deepEqual(snapshot(paths[1]),expected);
    return expected;
  }
  function query(name,cwd=repo) {
    const hits = compare(["query",name,"--no-sync"],{cwd,cross:!referenceOnly});
    assert.equal(hits.count,hits.results.length);
    return hits.results.map(row => row.name);
  }
  function eachDb(fn) {
    for (const path of referenceOnly ? paths.slice(0,1) : paths) {
      const db = new DatabaseSync(path);
      try {
        fn(db);
        assert.deepEqual(db.prepare("PRAGMA foreign_key_check").all(),[]);
      } finally {
        db.close();
      }
    }
  }
  return {repo,env,git,compare,checkRows,query,eachDb};
}

test("workspace map offline build, fast overview and incremental sync across implementations", () => {
  const {repo,git,compare,checkRows,query} = fixture("map");
  assert.equal(compare(["status"]).exists,false);
  const first = compare(["build"]);
  assert.equal(first.orca_used,false);
  assert.ok(first.files_indexed >= 3);
  assert.equal(first.total_symbols,5);
  assert.deepEqual(checkRows().symbols.filter(s=>s.kind==="heading").map(s=>s.name),["Local demo","Architecture"]);
  assert.deepEqual(query("EngineState"),["EngineState"]);
  const fast = compare(["overview","--fast"],{cross:!referenceOnly});
  assert.equal(fast.sync.files_indexed,0);
  assert.ok(fast.sync.files_skipped >= 3);
  assert.match(fast.overview_text,/README\.md/);
  assert.match(compare(["overview","--format","text"],{text:true}),/src\/main\.rs/);
  writeFileSync(join(repo,"src/main.rs"),"pub fn changed_workspace_entrypoint() {}\n");
  unlinkSync(join(repo,"src/helper.rs"));
  writeFileSync(join(repo,"src/new.rs"),"pub struct NewWidget;\n");
  git("add","src/new.rs");
  const delta = compare(["sync","--fast"]);
  assert.equal(delta.files_indexed,2);
  assert.equal(delta.files_removed,1);
  assert.equal(delta.total_symbols,4);
  checkRows();
  assert.deepEqual(query("EngineState"),[]);
  assert.deepEqual(query("helper_module"),[]);
  assert.deepEqual(query("NewWidget"),["NewWidget"]);
  assert.equal(compare(["status"],{cross:!referenceOnly}).total_symbols,4);
  assert.match(compare(["sync"],{text:true}),/0 indexed/);
});

test("workspace map linked checkout overlays isolate modifications and deletions", () => {
  const {repo,env,git,compare,checkRows,query} = fixture("worktrees");
  const side = join(env.HOME,"side");
  git("worktree","add","-q","-b","map-side",side);
  assert.equal(compare(["sync"]).workspaces_count,2);
  writeFileSync(join(side,"src/main.rs"),"pub fn checkout_only() {}\n");
  unlinkSync(join(side,"src/helper.rs"));
  const overlay = compare(["overview"],{cwd:side,cross:!referenceOnly});
  assert.equal(overlay.branch,"map-side");
  assert.equal(overlay.workspaces.length,2);
  assert.notEqual(overlay.checkout,overlay.main_checkout);
  const index = checkRows();
  assert.ok(index.removed.some(row=>row.rel_path === "src/helper.rs"));
  assert.equal(compare(["status"],{cwd:side}).total_symbols,3);
  assert.equal(compare(["status"],{cwd:repo}).total_symbols,5);
  assert.deepEqual(query("Architecture",side),["Architecture"]);
  assert.deepEqual(query("checkout_only",side),["checkout_only"]);
  assert.deepEqual(query("checkout_only",repo),[]);
  assert.deepEqual(query("helper_module",side),[]);
  assert.deepEqual(query("helper_module",repo),["helper_module"]);
});

test("offline workspace aliases and cached PRs preserve branch, dirty and detached details", () => {
  const {env,git,compare,eachDb} = fixture("map-lists");
  const side = join(env.HOME,"side branch");
  git("worktree","add","-q","-b","map-review",side);
  git("worktree","add","-q","--detach",join(env.HOME,"detached"));
  assert.deepEqual(compare(["prs"]),{count:0,prs:[]});
  assert.equal(compare(["prs"],{text:true}),"no open PRs indexed\n");
  const initial = compare(["workspaces"]);
  assert.equal(initial.count,3);
  assert.ok(initial.workspaces.every(w=>w.source==="git" && !w.is_dirty));
  assert.equal(initial.workspaces.filter(w=>w.is_detached).length,1);
  writeFileSync(join(side,"src/helper.rs"),"pub fn changed_on_branch() {}\n");
  eachDb(db=>db.exec(`
    INSERT INTO prs(repo_key,number,title,head_branch,base_branch,is_draft,merge_state,review_decision,checks_summary,synced_at)
      SELECT repo_key,42,'Linked change','map-review','main',1,'CLEAN','APPROVED','2 passed',1234 FROM repos;
    INSERT INTO prs(repo_key,number,title,head_branch,base_branch,synced_at)
      SELECT repo_key,12,'Unlinked change','no-checkout','main',1234 FROM repos;
  `));
  const updated = compare(["worktrees","--fast"],{cwd:side,cross:!referenceOnly});
  const linked = updated.workspaces.find(w=>w.branch==="map-review");
  assert.equal(linked.dirty_count,1);
  assert.equal(linked.pr.number,42);
  assert.equal(linked.pr.is_draft,true);
  const text = compare(["workspaces"],{text:true});
  assert.match(text,/\[map-review\] dirty\(1\) \(git\) PR#42/);
  assert.match(text,/\[detached@[0-9a-f]{12}\] clean/);
  const {prs,count} = compare(["prs","--all-repos"]);
  assert.equal(count,2);
  assert.equal(prs[0].worktree_path,linked.path);
  assert.equal(prs[0].worktree_dirty,true);
  assert.equal(prs[1].worktree_path,null);
  assert.equal(compare(["prs"],{text:true}),`#42 [draft map-review->main] Linked change | CLEAN, APPROVED, 2 passed | wt=${linked.path}\n#12 [no-checkout->main] Unlinked change | OPEN | wt=none\n`);
});

test("workspace prune removes expired cache rows and missing repositories, keeping fresh entries", () => {
  const {compare,eachDb,checkRows} = fixture("map-prune");
  const empty = compare(["prune"]);
  assert.equal(empty.before_bytes,0);
  assert.equal(empty.after_bytes,0);
  assert.equal(compare(["workspaces"]).count,1);
  const fresh = Math.floor(Date.now()/1000);
  eachDb(db=>db.exec(`
    INSERT INTO workspaces(repo_key,worktree_key,path,updated_at)
      SELECT repo_key,'stale',main_checkout,1 FROM repos;
    INSERT INTO files(repo_key,worktree_key,rel_path,mtime_ns,size,lang,role)
      SELECT repo_key,'stale','gone.rs',0,1,'rust','source' FROM repos;
    INSERT INTO worktree_deleted SELECT repo_key,'stale','removed.rs' FROM repos;
    INSERT INTO prs(repo_key,number,title,synced_at) SELECT repo_key,1,'old',1 FROM repos;
    INSERT INTO prs(repo_key,number,title,synced_at) SELECT repo_key,2,'fresh',${fresh} FROM repos;
    INSERT INTO project_state(repo_key,state_key,source_kind,source_path,updated_at)
      SELECT repo_key,'old','goal','old.md',1 FROM repos;
    INSERT INTO repos(repo_key,name,main_checkout,common_dir,last_sync_ts)
      VALUES('missing','deleted project','missing-checkout','missing-common',${fresh});
  `));
  const result = compare(["prune","--days","30"]);
  for (const field of ["dropped_repos","dropped_workspaces","dropped_prs","dropped_states"]) {
    assert.equal(result[field],1,field);
  }
  assert.ok(result.before_bytes>0 && result.after_bytes>0);
  assert.equal(result.reclaimed_bytes,Math.max(0,result.before_bytes-result.after_bytes));
  const remaining = checkRows();
  assert.ok(remaining.files.length>0 && remaining.files.every(f=>f.worktree_key!=="stale"));
  assert.deepEqual(remaining.removed,[]);
  assert.deepEqual(compare(["prs"]).prs.map(p=>p.number),[2]);
  assert.match(compare(["prune"],{text:true}),/^pruned: repos=0 workspaces=0 prs=0 states=0 /);
});
