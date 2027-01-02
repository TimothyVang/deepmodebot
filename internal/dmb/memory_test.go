package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Memory_OldAuditRowsAndFTSTriggersMigrateTogether(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := initSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "ALTER TABLE memory_audit ADD COLUMN override_digest TEXT; INSERT INTO memory_audit(key, categories, created_at) VALUES ('demo','flag',1); DROP TRIGGER memories_au; CREATE TRIGGER memories_au AFTER UPDATE ON memories BEGIN SELECT 1; END;"); err != nil {
		t.Fatal(err)
	}
	if err := initSchema(db); err != nil {
		t.Fatal(err)
	}
	v, err := scalar(db, "SELECT COUNT(*) FROM memory_audit WHERE key='demo' AND categories='flag'")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := scalar(db, "SELECT COUNT(*) FROM pragma_table_info('memory_audit') WHERE name='override_digest'")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
	if err := execute(db, "INSERT INTO memories(key,kind,content,content_hash,tokens_est,created_at,updated_at,last_accessed) VALUES ('item','fact','original','abc',5,0,0,0); UPDATE memories SET content='replacement'"); err != nil {
		t.Fatal(err)
	}
	v3, err := scalar(db, "SELECT count(*) FROM memories_fts WHERE memories_fts MATCH 'replacement'")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := scalar(db, "SELECT count(*) FROM memories_fts WHERE memories_fts MATCH 'original'")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0 {
		t.Fatal("assert failed: v4 != 0")
	}
}

func Test_Memory_CompactionRollsBackExpiryWhenTrimmingFails(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := initSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO memories(key,kind,content,content_hash,tokens_est,created_at,updated_at,last_accessed,expires_at) VALUES ('expired','fact','past','a',1,0,0,0,1),('live','fact','current','b',2,0,0,0,NULL); CREATE TRIGGER reject_live BEFORE DELETE ON memories WHEN old.key='live' BEGIN SELECT RAISE(ABORT,'protected'); END;"); err != nil {
		t.Fatal(err)
	}
	stats := MemoryStats{Kinds: rt.Map[string, int64]{}}
	result := rt.TryUnit(compactDB(db, 0, &stats))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	v, err := scalar(db, "SELECT COUNT(*) FROM memories")
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	if err := execute(db, "DROP TRIGGER reject_live"); err != nil {
		t.Fatal(err)
	}
	if err := compactDB(db, 1, &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Expired != 1 {
		t.Fatal("assert failed: stats.Expired != 1")
	}
	if stats.Trimmed != 0 {
		t.Fatal("assert failed: stats.Trimmed != 0")
	}
	if stats.Records != 1 {
		t.Fatal("assert failed: stats.Records != 1")
	}
	v2, err := scalar(db, "SELECT count(*) FROM memories_fts WHERE memories_fts MATCH 'past'")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
}
