package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BoardEvidence_BoardEvidenceRequiresPositiveExecutionAndNoIgnoredOrFailedRustSuites(t *testing.T) {
	empty := "test result: ok. 0 passed; 0 failed; 0 ignored; 7 filtered out"
	good := "test result: ok. 2 passed; 0 failed; 0 ignored; 0 filtered out"
	if boardTestOutputPassed(empty) {
		t.Fatal("assert failed: boardTestOutputPassed(empty)")
	}
	if !boardTestOutputPassed(empty + "\r\n" + good) {
		t.Fatal("assert failed: !boardTestOutputPassed(empty + \"\\r\\n\" + good)")
	}
	if boardTestOutputPassed(good + "\ntest result: ok. 1 passed; 0 failed; 1 ignored;") {
		t.Fatal("assert failed: boardTestOutputPassed(good + \"\\ntest result: ok. 1 passed; 0 failed; 1 ignored;\")")
	}
	if boardTestOutputPassed("test result: FAILED. 1 passed; 1 failed; 0 ignored;\nRan 1 test in 1s\nOK") {
		t.Fatal("assert failed: boardTestOutputPassed(\"test result: FAILED. 1 passed; 1 failed; 0 ignored;\\nRan 1 test in 1s\\nOK\")")
	}
	if boardTestOutputPassed("fake " + good) {
		t.Fatal("assert failed: boardTestOutputPassed(\"fake \" + good)")
	}
}

func Test_BoardEvidence_BoardEvidenceRequiresOneCompleteTAPSummaryOrOneSuccessfulUnittestRun(t *testing.T) {
	tap := `# tests 2
# pass 2
# fail 0
# cancelled 0
# skipped 0
# todo 0
`
	if !boardTestOutputPassed(tap) {
		t.Fatal("assert failed: !boardTestOutputPassed(tap)")
	}
	if boardTestOutputPassed(rt.Replace(tap, "# skipped 0", "# skipped 1")) {
		t.Fatal("assert failed: boardTestOutputPassed(rt.Replace(tap, \"# skipped 0\", \"# skipped 1\"))")
	}
	if boardTestOutputPassed(rt.Replace(tap, "# fail 0", "")) {
		t.Fatal("assert failed: boardTestOutputPassed(rt.Replace(tap, \"# fail 0\", \"\"))")
	}
	if boardTestOutputPassed(tap + "# pass 2\n") {
		t.Fatal("assert failed: boardTestOutputPassed(tap + \"# pass 2\\n\")")
	}
	if boardTestOutputPassed(tap + tap) {
		t.Fatal("assert failed: boardTestOutputPassed(tap + tap)")
	}
	run := "Ran 1 test in 0.001s\r\n\r\nOK\r\n"
	if !boardTestOutputPassed(run) {
		t.Fatal("assert failed: !boardTestOutputPassed(run)")
	}
	if boardTestOutputPassed(run + run) {
		t.Fatal("assert failed: boardTestOutputPassed(run + run)")
	}
	if boardTestOutputPassed("Ran 2 tests in 1s\nOK\nskipped=1") {
		t.Fatal("assert failed: boardTestOutputPassed(\"Ran 2 tests in 1s\\nOK\\nskipped=1\")")
	}
	if boardTestOutputPassed("Ran 0 tests in 1s\nOK") {
		t.Fatal("assert failed: boardTestOutputPassed(\"Ran 0 tests in 1s\\nOK\")")
	}
	if boardTestOutputPassed("OK") {
		t.Fatal("assert failed: boardTestOutputPassed(\"OK\")")
	}
}

func Test_BoardEvidence_BoardEvidenceClearsOldSubcheckResultsBeforeRejectingDuplicateProof(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Process = sys.SystemProcess()
	row := BoardSpec{
		ID:              "S1",
		Title:           "check",
		ProofKind:       "cmd",
		ProofCmd:        "git status",
		Status:          "open",
		Score:           0,
		VerifiedTreeSha: "",
		Subchecks:       jsonx.Value{},
		GapTo100:        "",
		NextAction:      "",
		BlockEvidence:   "",
		BlockUnblock:    "",
		Rounds:          0,
	}
	checks := []BoardCheck{BoardCheck{ID: "c1", Label: "repeat", ProofKind: "cmd", ProofCmd: "git status", Passed: true}, BoardCheck{ID: "c2", Label: "other", Passed: true}}
	result := rt.Try(boardSubchecks(h, "/repo", row, &checks, 1, BoardCache{Cached: false}))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(DbError)
	if errValue.Message != "duplicate proof for subcheck c1" {
		t.Fatal("assert failed: errValue.Message != \"duplicate proof for subcheck c1\"")
	}
	if !(!checks[0].Passed && !checks[1].Passed) {
		t.Fatal("assert failed: !(!checks[0].Passed && !checks[1].Passed)")
	}
	checks[0].ProofCmd = ""
	result2 := rt.Try(boardSubchecks(h, "/repo", row, &checks, 1, BoardCache{Cached: false}))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	invalid := result2.Err.(DbError)
	if invalid.Message != "subcheck c1 failed: missing or invalid independent subcheck proof" {
		t.Fatal("assert failed: invalid.Message != \"subcheck c1 failed: missing or invalid independent subcheck proof\"")
	}
}
