package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_BoardChange_BoardChangesPreserveProofDefinitionsAndCapSubcheckProgressAtEighty(t *testing.T) {
	checks := []BoardCheck{BoardCheck{ID: "A", Label: "first", Passed: false, ProofCmd: "check-a"}, BoardCheck{ID: "B", Label: "second", Passed: false}, BoardCheck{ID: "C", Label: "third", Passed: false}}
	if err := boardMarkChecks(&checks, []string{"A = TRUE", "B=1", "B=fail"}); err != nil {
		t.Fatal(err)
	}
	if !(checks[0].ProofCmd == "check-a" && checks[0].Passed && !checks[1].Passed) {
		t.Fatal("assert failed: !(checks[0].ProofCmd == \"check-a\" && checks[0].Passed && !checks[1].Passed)")
	}
	v, err := boardWipScore("board", "S1", nil, checks)
	if err != nil {
		t.Fatal(err)
	}
	if v != 27 {
		t.Fatal("assert failed: v != 27")
	}
	if err := boardMarkChecks(&checks, []string{"B=pass", "C=true"}); err != nil {
		t.Fatal(err)
	}
	v2, err := boardWipScore("board", "S1", nil, checks)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 80 {
		t.Fatal("assert failed: v2 != 80")
	}
	v3, err := boardWipScore("board", "S1", new(int64(25)), checks)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 25 {
		t.Fatal("assert failed: v3 != 25")
	}
	if rt.Try(boardWipScore("board", "S1", new(int64(100)), checks)).Err == nil {
		t.Fatal("assert failed: rt.Try(boardWipScore(\"board\", \"S1\", new(int64(100)), checks)).Err == nil")
	}
	if rt.Try(boardWipScore("board", "S1", new(int64(45)), checks)).Err == nil {
		t.Fatal("assert failed: rt.Try(boardWipScore(\"board\", \"S1\", new(int64(45)), checks)).Err == nil")
	}
	if rt.Try(boardWipScore("board", "S1", nil, []BoardCheck{})).Err == nil {
		t.Fatal("assert failed: rt.Try(boardWipScore(\"board\", \"S1\", nil, []BoardCheck{})).Err == nil")
	}
	for _, bad := range []string{"A", "X=pass", "B=pending"} {
		if rt.TryUnit(boardMarkChecks(&checks, []string{bad})).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(boardMarkChecks(&checks, []string{bad})).Err == nil")
		}
	}
}
