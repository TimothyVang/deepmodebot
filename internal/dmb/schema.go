package dmb

const memorySchema string = `CREATE TABLE IF NOT EXISTS kv_meta (
k TEXT PRIMARY KEY,
v TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS memories (
id INTEGER PRIMARY KEY AUTOINCREMENT,
key TEXT UNIQUE NOT NULL,
kind TEXT NOT NULL,
priority INTEGER NOT NULL DEFAULT 2,
content TEXT NOT NULL,
tags TEXT NOT NULL DEFAULT '',
source TEXT NOT NULL DEFAULT '',
content_hash TEXT NOT NULL,
tokens_est INTEGER NOT NULL,
hits INTEGER NOT NULL DEFAULT 0,
created_at REAL NOT NULL,
updated_at REAL NOT NULL,
last_accessed REAL NOT NULL,
expires_at REAL
);
CREATE INDEX IF NOT EXISTS idx_mem_rank ON memories(priority, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_mem_kind ON memories(kind, priority);
CREATE INDEX IF NOT EXISTS idx_mem_hash ON memories(content_hash);
CREATE INDEX IF NOT EXISTS idx_mem_exp ON memories(expires_at) WHERE expires_at IS NOT NULL;

CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
key, kind, tags, content,
content='memories', content_rowid='id',
tokenize='porter unicode61'
);
CREATE TRIGGER IF NOT EXISTS memories_ai AFTER INSERT ON memories BEGIN
INSERT INTO memories_fts(rowid, key, kind, tags, content)
VALUES (new.id, new.key, new.kind, new.tags, new.content);
END;
CREATE TRIGGER IF NOT EXISTS memories_ad AFTER DELETE ON memories BEGIN
INSERT INTO memories_fts(memories_fts, rowid, key, kind, tags, content)
VALUES ('delete', old.id, old.key, old.kind, old.tags, old.content);
END;
CREATE TRIGGER IF NOT EXISTS memories_au AFTER UPDATE OF key, kind, tags, content ON memories BEGIN
INSERT INTO memories_fts(memories_fts, rowid, key, kind, tags, content)
VALUES ('delete', old.id, old.key, old.kind, old.tags, old.content);
INSERT INTO memories_fts(rowid, key, kind, tags, content)
VALUES (new.id, new.key, new.kind, new.tags, new.content);
END;
CREATE TABLE IF NOT EXISTS memory_audit (
id INTEGER PRIMARY KEY AUTOINCREMENT,
key TEXT NOT NULL,
categories TEXT NOT NULL,
created_at REAL NOT NULL
);`

const updateTrigger string = `DROP TRIGGER IF EXISTS memories_au;
CREATE TRIGGER memories_au AFTER UPDATE OF key, kind, tags, content ON memories BEGIN
INSERT INTO memories_fts(memories_fts, rowid, key, kind, tags, content)
VALUES ('delete', old.id, old.key, old.kind, old.tags, old.content);
INSERT INTO memories_fts(rowid, key, kind, tags, content)
VALUES (new.id, new.key, new.kind, new.tags, new.content);
END;`

const auditMigration string = `DROP INDEX IF EXISTS idx_audit_digest;
ALTER TABLE memory_audit RENAME TO memory_audit_old;
CREATE TABLE memory_audit (
id INTEGER PRIMARY KEY AUTOINCREMENT,
key TEXT NOT NULL,
categories TEXT NOT NULL,
created_at REAL NOT NULL
);
INSERT INTO memory_audit(id, key, categories, created_at)
SELECT id, key, categories, created_at FROM memory_audit_old;
DROP TABLE memory_audit_old;`
