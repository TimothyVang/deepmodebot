package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_StudioDB_StudioDbCreatesStudioTablesIndicesFTSAndADefaultProject(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	db, err := openStudioDB(h, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	v, err := scalar(db, "PRAGMA busy_timeout")
	if err != nil {
		t.Fatal(err)
	}
	if v != 5000 {
		t.Fatal("assert failed: v != 5000")
	}
	v2, err := scalar(db, "PRAGMA foreign_keys")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := scalar(db, "SELECT count(*) FROM sqlite_master WHERE type='index' AND name GLOB 'idx_*'")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 9 {
		t.Fatal("assert failed: v3 != 9")
	}
	v4, err := scalar(db, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT GLOB 'sqlite_*' AND name NOT GLOB 'runs_fts_*'")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 17 {
		t.Fatal("assert failed: v4 != 17")
	}
	v5, err := scalar(db, "SELECT count(*) FROM sessions WHERE name='default' AND description='Default Deepmode Studio project' AND metadata_json='{}' AND length(id)=36 AND substr(id,15,1)='4' AND substr(id,20,1) GLOB '[89ab]' AND length(created_at)=30 AND datetime(created_at) IS NOT NULL")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 1 {
		t.Fatal("assert failed: v5 != 1")
	}
	if err := execute(db, "INSERT INTO runs_fts(id, name) VALUES ('r', 'review migration')"); err != nil {
		t.Fatal(err)
	}
	v6, err := scalar(db, "SELECT count(*) FROM runs_fts WHERE runs_fts MATCH 'migration'")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 1 {
		t.Fatal("assert failed: v6 != 1")
	}
}

func Test_StudioDB_StudioDbMigrationFillsAPartialSchemaAndPreservesExistingRecordsOnReopen(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE sessions(id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, description TEXT DEFAULT '', created_at TEXT NOT NULL, metadata_json TEXT NOT NULL DEFAULT '{}'); INSERT INTO sessions(id,name,created_at) VALUES ('kept','default','past');"); err != nil {
		t.Fatal(err)
	}
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO threads(thread_id, created_at, updated_at) VALUES ('first', 't', 't'); INSERT INTO runs(id, trace_id, name, start_time) VALUES ('a', 'a', 'compile', 't')"); err != nil {
		t.Fatal(err)
	}
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	v, err := scalar(db, "SELECT count(*) FROM sessions WHERE id='kept' AND name='default' AND created_at='past'")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := scalar(db, "SELECT count(*) FROM threads WHERE thread_id='first' AND status='idle' AND assistant_id='deepmode-worker' AND values_json='{\"messages\":[]}'")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := scalar(db, "SELECT count(*) FROM runs WHERE id='a' AND status='running' AND session_name='default' AND tags_json='[]'")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
}

func Test_StudioDB_StudioDbMigrationNamesTheFailingStatementOnIncompatibleSchema(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE checkpoints(legacy TEXT); INSERT INTO checkpoints VALUES ('kept')"); err != nil {
		t.Fatal(err)
	}
	if err := migrateStudioDB(db); err != nil {
		failure := err.(DbError)
		if !(strings.Contains(failure.Message, "migrate stmt failed:") && strings.Contains(failure.Message, "idx_checkpoints_thread")) {
			t.Fatal("assert failed: !(strings.Contains(failure.Message, \"migrate stmt failed:\") && strings.Contains(failure.Message, \"idx_checkpoints_thread\"))")
		}
		v, err := scalar(db, "SELECT count(*) FROM checkpoints WHERE legacy='kept'")
		if err != nil {
			t.Fatal(err)
		}
		if v != 1 {
			t.Fatal("assert failed: v != 1")
		}
		return
	}
	if !false {
		t.Fatal("assert failed: !false")
	}
}
