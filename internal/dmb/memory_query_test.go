package dmb

import (
	"testing"
)

func Test_MemoryQuery_FTSCandidatesIncludePinnedRecordsAndExcludeExpiredMatches(t *testing.T) {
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
	if err := execute(db, "INSERT INTO memories(key,kind,priority,content,content_hash,tokens_est,created_at,updated_at,last_accessed,expires_at) VALUES ('pinned','decision',0,'permanent','a',1,0,0,0,NULL),('live','fact',2,'searchable','b',2,0,0,0,NULL),('expired','fact',1,'searchable','c',3,0,0,0,5)"); err != nil {
		t.Fatal(err)
	}
	rows, err := memoryCandidates(db, "search", "", 10.0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatal("assert failed: len(rows) != 2")
	}
	facts, err := memoryCandidates(db, "search", "fact", 10.0)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 1 {
		t.Fatal("assert failed: len(facts) != 1")
	}
	if facts[0].Entry.Key != "live" {
		t.Fatal("assert failed: facts[0].Entry.Key != \"live\"")
	}
	if !(facts[0].Boost >= 1.5) {
		t.Fatal("assert failed: !(facts[0].Boost >= 1.5)")
	}
	v, err := memoryCandidates(db, "unmatched", "fact", 10.0)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatal("assert failed: len(v) != 0")
	}
	if err := touchMemories(db, []int64{facts[0].ID}, 12.0); err != nil {
		t.Fatal(err)
	}
	v2, err := scalar(db, "SELECT hits FROM memories WHERE key='live'")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := scalar(db, "SELECT SUM(hits) FROM memories WHERE key!='live'")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
}
