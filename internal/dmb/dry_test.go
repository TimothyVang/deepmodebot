package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Dry_ExactThreadIDsTakePrecedenceOverAmbiguousPrefixes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE threads(thread_id TEXT, repo_root TEXT, updated_at INTEGER); INSERT INTO threads VALUES('abc','/a',1),('abcd','/b',2),('abce','/a',3)"); err != nil {
		t.Fatal(err)
	}
	exact, err := threadCandidates(h, db, "abc", ".")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(exact) == 1 && exact[0] == "abc") {
		t.Fatal("assert failed: !(len(exact) == 1 && exact[0] == \"abc\")")
	}
	prefixValue, err := threadCandidates(h, db, "ab", ".")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(prefixValue) == 3 && prefixValue[0] == "abce") {
		t.Fatal("assert failed: !(len(prefixValue) == 3 && prefixValue[0] == \"abce\")")
	}
	v, err := threadCandidates(h, db, "", "/a")
	if err != nil {
		t.Fatal(err)
	}
	if v[0] != "abce" {
		t.Fatal("assert failed: v[0] != \"abce\"")
	}
}
