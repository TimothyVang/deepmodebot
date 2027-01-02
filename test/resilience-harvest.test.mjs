import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { dmbBin } from "./dmb-bin.mjs";

const scratch = fileURLToPath(new URL("../.scratch/tmp/", import.meta.url));
const shared = "1".repeat(64);
const superseded = "2".repeat(64);
const stale = "3".repeat(64);
const secret = "sk-proj-planted-secret-never-print-987654321";

function fixture(t) {
  mkdirSync(scratch, { recursive: true });
  const base = mkdtempSync(join(scratch, "harvest-"));
  const root = join(base, "repo");
  mkdirSync(root);
  t.after(() => rmSync(base, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }));
  return {
    root,
    base,
    run(...options) {
      const r = spawnSync(dmbBin(), ["gate", "harvest", "--root", root, "--json", ...options], {
        cwd: root, encoding: "utf8", timeout: 10_000,
      });
      assert.ifError(r.error);
      assert.doesNotMatch(r.stdout + r.stderr, /planted-secret-never-print/);
      return r;
    },
  };
}

function successful(r) {
  assert.equal(r.status, 0, r.stderr);
  return JSON.parse(r.stdout);
}

function writeBot(root) {
  const path = join(root, "bot.json");
  writeFileSync(path, JSON.stringify({ items: {
    "acme/repo#pr:5": { status: "merged-red", lastError: secret, failureSignature: shared },
    "acme/repo#pr:6": { status: "closed", lastError: secret, failureSignature: shared },
    [`${secret}/unsafe`]: { status: "blocked", failureSignature: shared },
  }, redMain: { "acme/repo:main": { failing: [secret], failureSignature: shared } } }));
  return path;
}

test("harvest supports explicit bot snapshots in projects without a loop directory", (t) => {
  const p = fixture(t);
  const bot = writeBot(p.root);
  const before = readFileSync(bot);
  assert.deepEqual(successful(p.run()), []);
  const [cluster, ...extra] = successful(p.run("--bot-state", "bot.json"));
  assert.deepEqual(extra, []);
  assert.equal(cluster.signature, shared);
  assert.deepEqual(cluster.runs, ["bot/acme/repo#pr:5", "bot/red-main/acme/repo:main"]);
  assert.equal(cluster.enforcement_rung, "2_static_gate");
  assert.deepEqual(readFileSync(bot), before);

  writeFileSync(join(p.root, "invalid.json"), `{${secret}`);
  const invalid = p.run("--bot-state", "invalid.json");
  assert.equal(invalid.status, 1);
  assert.match(invalid.stderr, /invalid bot-state snapshot/);
  writeBot(p.base);
  const outside = p.run("--bot-state", join(p.base, "bot.json"));
  assert.equal(outside.status, 1);
  assert.match(outside.stderr, /escapes project root/);
});

test("harvest groups cross-source fingerprints without counting stale or duplicate receipts", async (t) => {
  if (Number(process.versions.node.split(".")[0]) < 22) return t.skip("SQLite fixture requires Node 22+");
  const { DatabaseSync } = await import("node:sqlite");
  const p = fixture(t);
  writeBot(p.root);
  const loop = join(p.root, ".scratch", "loop", "goal");
  mkdirSync(loop, { recursive: true });
  const summary = (id, signature, streak, exit_code = 3) => JSON.stringify({
    failure_signature: signature, run_id: id, failure_streak: streak, exit_code, stage: "check", terminal_output: secret,
  });
  writeFileSync(join(loop, "run-1-summary.json"), summary("run-1", shared, 3));
  writeFileSync(join(loop, "run-2-summary.json"), summary("run-2", stale, 1));
  writeFileSync(join(loop, "copied-summary.json"), summary("run-2", stale, 8));
  writeFileSync(join(loop, "latest-summary.json"), summary("run-3", stale, 8));
  writeFileSync(join(loop, "run-4-summary.json"), summary("run-4", stale, 8, 0));

  const dbPath = join(p.root, "studio.db");
  const db = new DatabaseSync(dbPath);
  db.exec(`CREATE TABLE gate_verdicts (
    id TEXT PRIMARY KEY, run_id TEXT, thread_id TEXT, attempt INTEGER, gate_name TEXT,
    ok INTEGER, exit_code INTEGER, fingerprint TEXT, output TEXT, created_at TEXT);`);
  const insert = db.prepare("INSERT INTO gate_verdicts VALUES (?,?,?,?,?,?,?,?,?,?)");
  for (const [id, run, attempt, gate, ok, code, signature] of [
    ["a", "arena-1", 1, "lint", 0, 1, shared],
    ["b", "arena-1", 1, "lint", 0, 1, shared],
    ["c", "arena-1", 1, "fence", 0, 1, shared],
    ["d", "arena-2", 1, "lint", 0, 1, superseded],
    ["e", "arena-2", 2, "lint", 1, 0, ""],
    ["f", "arena-3", 1, "lint", 0, 1, superseded],
    ["g", "arena-4", 1, "lint", 0, 78, superseded],
  ]) insert.run(id, run, "thread-1", attempt, gate, ok, code, signature, secret, "2026-12-01");
  db.close();
  const before = readFileSync(dbPath);
  const files = readdirSync(p.root);
  const [cluster, ...extra] = successful(p.run("--bot-state", "bot.json", "--studio-db", "studio.db"));
  assert.deepEqual(extra, []);
  assert.equal(cluster.signature, shared);
  assert.equal(cluster.longest_streak, 3);
  assert.equal(cluster.enforcement_rung, "1_codebase");
  assert.deepEqual(cluster.runs, ["arena/thread-1/arena-1", "bot/acme/repo#pr:5", "bot/red-main/acme/repo:main", "goal/run-1"]);
  assert.deepEqual(readdirSync(p.root), files);
  assert.deepEqual(readFileSync(dbPath), before);
  writeFileSync(join(p.root, "invalid.db"), secret);
  const invalid = p.run("--studio-db", "invalid.db");
  assert.equal(invalid.status, 1);
  assert.match(invalid.stderr, /invalid Studio SQLite snapshot/);
});

test("harvest refuses live WAL and accepts a standalone backup including uncheckpointed rows", async (t) => {
  if (Number(process.versions.node.split(".")[0]) < 22) return t.skip("SQLite fixture requires Node 22+");
  const { DatabaseSync } = await import("node:sqlite");
  const p = fixture(t);
  const dbPath = join(p.root, "studio.db");
  const db = new DatabaseSync(dbPath);
  try {
    db.exec(`PRAGMA journal_mode=WAL;
      PRAGMA wal_autocheckpoint=0;
      CREATE TABLE gate_verdicts (
        id TEXT PRIMARY KEY, run_id TEXT, thread_id TEXT, attempt INTEGER, gate_name TEXT,
        ok INTEGER, exit_code INTEGER, fingerprint TEXT, output TEXT, created_at TEXT);`);
    db.exec("PRAGMA wal_checkpoint(TRUNCATE)");
    const insert = db.prepare("INSERT INTO gate_verdicts VALUES (?,?,?,?,?,?,?,?,?,?)");
    for (const run of ["one", "two"]) {
      insert.run(run, run, "thread", 1, "test", 0, 1, shared, secret, "2026-12-01");
    }
    const files = readdirSync(p.root).sort();
    assert.ok(files.includes("studio.db-wal"));
    assert.ok(files.includes("studio.db-shm"));
    const snapshots = files.map(name => readFileSync(join(p.root, name)));
    assert.ok(readFileSync(`${dbPath}-wal`).length > 32);
    const live = p.run("--studio-db", "studio.db");
    assert.equal(live.status, 1);
    assert.match(live.stderr, /standalone SQLite backup/);
    assert.deepEqual(readdirSync(p.root).sort(), files);
    assert.deepEqual(files.map(name => readFileSync(join(p.root, name))), snapshots);

    const backup = join(p.root, "backup.db");
    db.prepare("VACUUM INTO ?").run(backup);
    const before = readFileSync(backup);
    const [cluster, ...rest] = successful(p.run("--studio-db", "backup.db"));
    assert.deepEqual(cluster.runs, ["arena/thread/one", "arena/thread/two"]);
    assert.deepEqual(rest, []);
    assert.deepEqual(readFileSync(backup), before);
    assert.deepEqual(readdirSync(p.root).sort(), [...files, "backup.db"].sort());
  } finally {
    db.close();
  }

  const closed = readdirSync(p.root).sort();
  assert.ok(!closed.includes("studio.db-wal"));
  const before = readFileSync(dbPath);
  const walModeWithoutSidecars = p.run("--studio-db", "studio.db");
  assert.equal(walModeWithoutSidecars.status, 1);
  assert.match(walModeWithoutSidecars.stderr, /standalone SQLite backup/);
  assert.deepEqual(readFileSync(dbPath), before);
  assert.deepEqual(readdirSync(p.root).sort(), closed);
});
