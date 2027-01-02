package dmb

import (
	"testing"
)

func Test_RulesMemory_OwnerDecisionsRestoreMemoryTextAndRemoveOnlyConventions(t *testing.T) {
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
	if err := rulesMemoryTx(db, "style", new(rulesBytes("first")), 1.0); err != nil {
		t.Fatal(err)
	}
	if err := rulesMemoryTx(db, "style", new(rulesBytes("next")), 2.0); err != nil {
		t.Fatal(err)
	}
	v, err := scalar(db, "SELECT count(*) FROM memories WHERE content='next' AND source='rule-ledger' AND created_at=1")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	if err := rulesMemoryTx(db, "style", nil, 3.0); err != nil {
		t.Fatal(err)
	}
	v2, err := scalar(db, "SELECT count(*) FROM memories")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
}
