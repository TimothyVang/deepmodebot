package dmb

import (
	"strings"
	"testing"
)

func Test_JobsEdit_AJobGoesFromTheBoardToAWorkerBackAndOntoTheTrunk(t *testing.T) {
	var jobs []WorkJob
	if _, err := jobEdit(&jobs, JobEditAdd{Job: jobNew("fix-1", "Fix it", 30, []string{}, []string{"src/a.rs"})}); err != nil {
		t.Fatal(err)
	}
	if jobEditError(&jobs, JobEditAdd{Job: jobNew("FIX-1", "", 1, []string{}, []string{})}) != "job fix-1 is already on the board" {
		t.Fatal("assert failed: jobEditError(&jobs, JobEditAdd{Job: jobNew(\"FIX-1\", \"\", 1, []string{}, []string{})}) != \"job fix-1 is already on the board\"")
	}
	v, err := jobEdit(&jobs, JobEditClaim{Owner: "ann", Now: 100, StallAfter: 1200})
	if err != nil {
		t.Fatal(err)
	}
	if v != "fix-1" {
		t.Fatal("assert failed: v != \"fix-1\"")
	}
	v2, err := jobEdit(&jobs, JobEditClaim{Owner: "ann", Now: 900, StallAfter: 1200})
	if err != nil {
		t.Fatal(err)
	}
	if !(v2 == "fix-1" && jobs[0].Progress == 100) {
		t.Fatal("assert failed: !(v2 == \"fix-1\" && jobs[0].Progress == 100)")
	}
	v3, err := jobEdit(&jobs, JobEditClaim{Owner: "bob", Now: 900, StallAfter: 1200})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "" {
		t.Fatal("assert failed: v3 != \"\"")
	}
	v4, err := jobEdit(&jobs, JobEditClaim{Owner: "bob", Now: 2000, StallAfter: 1200})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "fix-1" {
		t.Fatal("assert failed: v4 != \"fix-1\"")
	}
	if jobEditError(&jobs, JobEditBeat{ID: "fix-1", Owner: "ann", Now: 2001}) != "job fix-1 now belongs to bob; stop working on it" {
		t.Fatal("assert failed: jobEditError(&jobs, JobEditBeat{ID: \"fix-1\", Owner: \"ann\", Now: 2001}) != \"job fix-1 now belongs to bob; stop working on it\"")
	}
	if jobEditError(&jobs, JobEditSendBack{ID: "fix-1", Why: "red"}) != "job fix-1 is not finished, so it cannot be sent back" {
		t.Fatal("assert failed: jobEditError(&jobs, JobEditSendBack{ID: \"fix-1\", Why: \"red\"}) != \"job fix-1 is not finished, so it cannot be sent back\"")
	}
	if _, err := jobEdit(&jobs, JobEditBuilt{ID: "fix-1", Owner: "bob"}); err != nil {
		t.Fatal(err)
	}
	if _, err := jobEdit(&jobs, JobEditSendBack{ID: "fix-1", Why: "red"}); err != nil {
		t.Fatal(err)
	}
	if !(jobs[0].State == jobReady && jobs[0].Fix && jobs[0].Note == "red" && jobs[0].Returned == 1) {
		t.Fatal("assert failed: !(jobs[0].State == jobReady && jobs[0].Fix && jobs[0].Note == \"red\" && jobs[0].Returned == 1)")
	}
	if _, err := jobEdit(&jobs, JobEditClaim{Owner: "bob", Now: 3000, StallAfter: 1200}); err != nil {
		t.Fatal(err)
	}
	if _, err := jobEdit(&jobs, JobEditBuilt{ID: "fix-1", Owner: "bob"}); err != nil {
		t.Fatal(err)
	}
	if _, err := jobEdit(&jobs, JobEditLanded{ID: "fix-1", Head: "abc", TrunkCommit: "def"}); err != nil {
		t.Fatal(err)
	}
	if !(jobs[0].State == jobLanded && jobs[0].Head == "abc" && jobs[0].TrunkCommit == "def" && !jobs[0].Fix) {
		t.Fatal("assert failed: !(jobs[0].State == jobLanded && jobs[0].Head == \"abc\" && jobs[0].TrunkCommit == \"def\" && !jobs[0].Fix)")
	}
}

func Test_JobsEdit_TheLastFailedAttemptSetsAJobAsideAndUnparkBringsItBack(t *testing.T) {
	jobs := []WorkJob{jobNew("a", "", 1, []string{}, []string{})}
	if _, err := jobEdit(&jobs, JobEditClaim{Owner: "w", Now: 1, StallAfter: 9}); err != nil {
		t.Fatal(err)
	}
	v, err := jobEdit(&jobs, JobEditGiveBack{ID: "a", Owner: "w", Why: "no result", Tries: 2})
	if err != nil {
		t.Fatal(err)
	}
	if v != "" {
		t.Fatal("assert failed: v != \"\"")
	}
	if _, err := jobEdit(&jobs, JobEditClaim{Owner: "w", Now: 2, StallAfter: 9}); err != nil {
		t.Fatal(err)
	}
	v2, err := jobEdit(&jobs, JobEditGiveBack{ID: "a", Owner: "w", Why: "no result", Tries: 2})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "failed 2 times, last because: no result" {
		t.Fatal("assert failed: v2 != \"failed 2 times, last because: no result\"")
	}
	if !(jobs[0].State == jobParked && jobs[0].Owner == "") {
		t.Fatal("assert failed: !(jobs[0].State == jobParked && jobs[0].Owner == \"\")")
	}
	if _, err := jobEdit(&jobs, JobEditUnpark{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	if !(jobs[0].State == jobReady && jobs[0].Failed == 0) {
		t.Fatal("assert failed: !(jobs[0].State == jobReady && jobs[0].Failed == 0)")
	}
	if jobEditError(&jobs, JobEditUnpark{ID: "a"}) != "job a is not parked" {
		t.Fatal("assert failed: jobEditError(&jobs, JobEditUnpark{ID: \"a\"}) != \"job a is not parked\"")
	}
}

func Test_JobsEdit_JobNamesAreSafeAsFoldersAndBranches(t *testing.T) {
	for _, id := range []string{"a", "A-1", "0.x_y", "v1.2"} {
		if !jobIDOK(id) {
			t.Fatal("assert failed: !jobIDOK(id)")
		}
	}
	for _, id2 := range []string{"", ".a", "-a", "a.", "a-", "a..b", "a/b", "a b", "é"} {
		if jobIDOK(id2) {
			t.Fatal("assert failed: jobIDOK(id2)")
		}
	}
	if !(!jobIDOK(strings.Repeat("x", 49)) && jobIDOK(strings.Repeat("x", 48))) {
		t.Fatal("assert failed: !(!jobIDOK(strings.Repeat(\"x\", 49)) && jobIDOK(strings.Repeat(\"x\", 48)))")
	}
}
