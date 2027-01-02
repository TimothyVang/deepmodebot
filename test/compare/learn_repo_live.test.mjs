import assert from "node:assert/strict";
import {execFileSync, spawnSync} from "node:child_process";
import {copyFileSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync} from "node:fs";
import {delimiter, join, resolve} from "node:path";
import {DatabaseSync} from "node:sqlite";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {installFixture, testFolder} from "./fixture.mjs";
import {dmbBin} from "../dmb-bin.mjs";

const candidate = process.argv[2] ? resolve(process.argv[2]) : dmbBin();
const suffix = process.platform === "win32" ? ".exe" : "";
const scratch = fileURLToPath(new URL("../../.scratch/", import.meta.url));
const url = "https://example.invalid/owner/repo/pull/1";
const rules = ["Compare the checked commit before merging.", "Run the targeted café export check."];
const lines = rules.map(rule => `- ${rule}`);
const body = `These lessons come from earlier chats. Each one was backed by exact quotes, challenged by a second model, and compared with and without it.\n\n${lines.join("\n")}\n\nChecks run: dmb gate agents check, dmb gate slop.`;

test("learner sends multiline PR bodies through GitHub CLI and preserves the failed attempt", async t => {
  const dir = testFolder(scratch, "lesson-pr-");
  t.after(() => rmSync(dir, {recursive:true, force:true}));
  const tools = join(dir, "tools");
  mkdirSync(tools);
  installFixture(join(tools, `gh${suffix}`));
  installFixture(join(tools, `omp${suffix}`));
  const binary = join(tools, `dmb${suffix}`);
  copyFileSync(candidate, binary);

  for (const mode of ["create", "edit", "failure"]) await t.test(mode, () => {
    const root = join(dir, mode);
    const home = join(root, "home");
    const repo = join(root, "work tree");
    const remote = join(root, "origin.git");
    const learn = join(home, "learn");
    const captured = join(root, "body.md");
    mkdirSync(learn, {recursive:true});
    mkdirSync(join(repo, ".omp"), {recursive:true});
    mkdirSync(join(repo, "internal", "dmb"), {recursive:true});
    const env = {...process.env, HOME:home, USERPROFILE:home, DEEPMODEBOT_HOME:home,
      TMPDIR:root, TMP:root, TEMP:root, PATH:`${tools}${delimiter}${process.env.PATH}`,
      GIT_CONFIG_NOSYSTEM:"1", GIT_CONFIG_GLOBAL:join(home, "gitconfig"),
      DMB_LESSON_PR_FIXTURE:captured, DMB_LESSON_PR_MODE:mode};
    const run = (exe, ...args) => execFileSync(exe, args, {cwd:repo, env, encoding:"utf8", timeout:30_000, windowsHide:true});
    const git = (...args) => run("git", ...args);
    const dmb = (...args) => run(binary, ...args);
    git("init", "--quiet", "--bare", remote);
    git("init", "--quiet", "--initial-branch=main");
    git("config", "user.name", "Fixture");
    git("config", "user.email", "fixture@example.invalid");
    git("config", "core.autocrlf", "false");
    const block = "<!-- deepmodebot:begin -->\nFixture rules.\n<!-- deepmodebot:end -->\n";
    writeFileSync(join(repo, "AGENTS.md"), block);
    writeFileSync(join(repo, ".omp", "RULES.md"), block);
    writeFileSync(join(repo, "CLAUDE.md"), "@AGENTS.md\n");
    copyFileSync(new URL("../../internal/dmb/learn_repo.go", import.meta.url), join(repo, "internal", "dmb", "learn_repo.go"));
    dmb("gate", "sim", "init", "--root", ".");
    git("add", ".");
    git("commit", "--quiet", "-m", "Fixture repository");
    git("remote", "add", "origin", remote);
    git("push", "--quiet", "origin", "main");

    writeFileSync(join(learn, "config.json"), JSON.stringify({on:true, repo}));
    dmb("lessons", "status");
    const db = new DatabaseSync(join(learn, "learn.db"));
    try {
      db.exec("INSERT INTO cases VALUES (1, 'Fixture', '', '', 'solved', '', '2026-01-01')");
      const insert = db.prepare("INSERT INTO lessons (case_id,text,triggers,scope,state,always,created,live_at) VALUES (1,?,'[]','deepmode','live',1,'2026-01-01',?)");
      for (const [i, rule] of rules.entries()) insert.run(rule, `2026-01-0${2-i}`);
    } finally { db.close(); }

    dmb("lessons", "run");
    const receipt = join(learn, "sent.json");
    const sent = readFileSync(receipt, "utf8");
    const offer = JSON.parse(sent);
    assert.ok(offer.at);
    const head = git("--git-dir", remote, "rev-parse", "--verify", "--quiet", "refs/heads/deepmode/lessons").trim();
    const [record, rulesFile, ...extra] = git("--git-dir", remote, "diff-tree", "--no-commit-id", "--name-only", "-r", head).trim().split("\n");
    assert.match(record, /^\.deepmodebot\/sim\/shards\/lessons-[a-f0-9]{12}\.json$/);
    assert.deepEqual([rulesFile, ...extra], ["AGENTS.md"]);
    assert.equal(git("worktree", "list", "--porcelain").match(/^worktree /gm)?.length, 1);
    assert.equal(readFileSync(captured, "utf8"), body);
    if (mode === "failure") {
      assert.equal(offer.note, "not sent: update the pull request: the pull request could not be edited");
      assert.deepEqual([offer.open, offer.head, offer.lines], ["", "", []]);
      rmSync(captured);
      dmb("lessons", "run");
      assert.equal(readFileSync(receipt, "utf8"), sent);
      assert.equal(existsSync(captured), false);
    } else {
      assert.deepEqual([offer.note, offer.open, offer.head, offer.lines], [url, url, head, lines]);
    }
    if (mode === "edit") {
      const fresh = join(root, "fresh");
      git("clone", "--quiet", "--no-local", "--single-branch", "--branch", "main", remote, fresh);
      git("switch", "--quiet", "-c", "oversize", head);
      writeFileSync(join(repo, "large.txt"), "synthetic large diff\n".repeat(4_000));
      git("add", "large.txt");
      git("commit", "--quiet", "-m", "Oversized synthetic change");
      const offered = git("rev-parse", "HEAD").trim();
      git("push", "--quiet", "origin", "HEAD:refs/heads/deepmode/lessons");
      assert.throws(() => git("-C", fresh, "cat-file", "-e", `${offered}^{commit}`));
      env.DMB_LESSON_PR_HEAD = offered;
      writeFileSync(join(learn, "config.json"), JSON.stringify({on:true, repo:fresh}));
      writeFileSync(receipt, JSON.stringify({...offer, head:offered}));
      const result = spawnSync(binary, ["lessons", "run"], {cwd:fresh, env, encoding:"utf8", timeout:30_000, windowsHide:true});
      assert.equal(result.status, 0, result.stderr);
      assert.match(result.stderr, /not merged: the change is too large to review/);
      git("-C", fresh, "cat-file", "-e", `${offered}^{commit}`);
      assert.notEqual(JSON.parse(readFileSync(receipt, "utf8")).voted, offered);
    }
    const completed = new DatabaseSync(join(learn, "learn.db"), {readOnly:true});
    try { assert.equal(completed.prepare("SELECT count(*) AS n FROM runs").get().n, 0); }
    finally { completed.close(); }
  });
});
