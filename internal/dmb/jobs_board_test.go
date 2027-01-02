package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_JobsBoard_StatusOutputNamesTheCommitAndEveryChangedFile(t *testing.T) {
	status := "# branch.oid abc\x00# branch.head main\x001 .M N... 100644 100644 100644 aa bb src/a b.rs\x00u UU N... 1 2 3 4 a b c both.rs\x00? new file.txt\x00"
	found := jobsUncommitted(status)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found.A == "abc" && strings.Join(found.B, "|") == "src/a b.rs|both.rs|new file.txt") {
		t.Fatal("assert failed: !(found.A == \"abc\" && strings.Join(found.B, \"|\") == \"src/a b.rs|both.rs|new file.txt\")")
	}
	if jobsUncommitted("? x\x00") != nil {
		t.Fatal("assert failed: jobsUncommitted(\"? x\\x00\") != nil")
	}
}

func Test_JobsBoard_ARefusedChangeLeavesTheBoardAsItWas(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE jobs (id TEXT PRIMARY KEY, body TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := jobsChange(db, JobEditAdd{Job: jobNew("a", "A", 5, []string{}, []string{"x"})}); err != nil {
		t.Fatal(err)
	}
	if rt.Try(jobsChange(db, JobEditAdd{Job: jobNew("b", "B", 5, []string{"missing"}, []string{})})).Err == nil {
		t.Fatal("assert failed: rt.Try(jobsChange(db, JobEditAdd{Job: jobNew(\"b\", \"B\", 5, []string{\"missing\"}, []string{})})).Err == nil")
	}
	if rt.Try(jobsChange(db, JobEditLanded{ID: "a", Head: "", TrunkCommit: ""})).Err == nil {
		t.Fatal("assert failed: rt.Try(jobsChange(db, JobEditLanded{ID: \"a\", Head: \"\", TrunkCommit: \"\"})).Err == nil")
	}
	if _, err := jobsChange(db, JobEditAdd{Job: jobNew("c", "C", 5, []string{"a"}, []string{})}); err != nil {
		t.Fatal(err)
	}
	jobs, err := jobsRead(db)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(jobs) == 2 && jobs[0].State == jobReady && jobs[1].Needs[0] == "a") {
		t.Fatal("assert failed: !(len(jobs) == 2 && jobs[0].State == jobReady && jobs[1].Needs[0] == \"a\")")
	}
	if _, err := jobsChange(db, JobEditRemove{ID: "c"}); err != nil {
		t.Fatal(err)
	}
	v, err := jobsRead(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 1 {
		t.Fatal("assert failed: len(v) != 1")
	}
}
