package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopEvolve_LoopEvolveRequiresIndependentReplayWinsAndRollsBackARegression(t *testing.T) {
	db := LoopLearning{Contract: "target"}
	validation := LoopLearning{Contract: "separate"}
	for _, id := range []string{"heldout", "train", "repeat", "final"} {
		base := LoopTrial{
			RunID:        id,
			Iteration:    1,
			Premature:    true,
			ElapsedMs:    100,
			Priced:       true,
			Workspace:    "clean",
			Worker:       "local",
			Tokens:       new(12),
			PeakRssBytes: new(512),
			Research:     LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}},
		}
		candidate := LoopTrial{
			RunID:        id,
			Iteration:    2,
			Strategy:     1,
			Completed:    true,
			After:        []string{"joined"},
			ElapsedMs:    100,
			Priced:       true,
			Workspace:    "clean",
			Worker:       "local",
			Tokens:       new(11),
			PeakRssBytes: new(512),
			Research:     LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}},
		}
		if id == "heldout" {
			validation.Trials = []LoopTrial{rt.Clone(base), rt.Clone(candidate)}
			continue
		}
		var snapshotValue LoopLearning
		if id == "final" {
			snapshotValue = rt.Clone(validation)
		} else {
			snapshotValue = LoopLearning{}
		}
		loopEvolve(&db, &base, snapshotValue)
		loopEvolve(&db, &candidate, snapshotValue)
		if id != "final" && !(db.Incumbent == 0 && candidate.Decision == "insufficient_evidence") {
			t.Fatal("assert failed: !(db.Incumbent == 0 && candidate.Decision == \"insufficient_evidence\")")
		}
	}
	if !(db.Incumbent == 1 && db.Generation == 1) {
		t.Fatal("assert failed: !(db.Incumbent == 1 && db.Generation == 1)")
	}
	regression := LoopTrial{
		Strategy:  1,
		Regressed: true,
		Research:  LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}},
	}
	loopEvolve(&db, &regression, validation)
	if !(db.Incumbent == 0 && regression.Decision == "rollback") {
		t.Fatal("assert failed: !(db.Incumbent == 0 && regression.Decision == \"rollback\")")
	}
	if !rt.Equal(loopBenchmark(validation, 0, 1, "other", true), new(0)) {
		t.Fatal("assert failed: !rt.Equal(loopBenchmark(validation, 0, 1, \"other\", true), new(0))")
	}
	validation.Trials[1].Workspace = "partial"
	if !rt.Equal(loopBenchmark(validation, 0, 1, "local", true), new(0)) {
		t.Fatal("assert failed: !rt.Equal(loopBenchmark(validation, 0, 1, \"local\", true), new(0))")
	}
	validation.Trials[1].Workspace = "clean"
	validation.Trials[1].Recovered = true
	if !rt.Equal(loopBenchmark(validation, 0, 1, "local", true), new(0)) {
		t.Fatal("assert failed: !rt.Equal(loopBenchmark(validation, 0, 1, \"local\", true), new(0))")
	}
	validation.Trials[1].Regressed = true
	if loopBenchmark(validation, 0, 1, "local", true) != nil {
		t.Fatal("assert failed: loopBenchmark(validation, 0, 1, \"local\", true) != nil")
	}
}

func Test_LoopEvolve_LoopEvolveRejectsMissingEvidenceSlowerWorkersAndDroppedChecks(t *testing.T) {
	base := LoopTrial{
		After:     []string{"old"},
		Tokens:    new(12),
		ElapsedMs: 100,
		Priced:    true,
		Research:  LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}},
	}
	trial := LoopTrial{
		Completed: true,
		After:     []string{"old", "new"},
		ElapsedMs: 100,
		Priced:    true,
		Research:  LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}},
	}
	if loopTrialWins(base, trial) {
		t.Fatal("assert failed: loopTrialWins(base, trial)")
	}
	trial.Tokens = new(10)
	if loopTrialWins(base, trial) {
		t.Fatal("assert failed: loopTrialWins(base, trial)")
	}
	base.PeakRssBytes = new(1024)
	trial.PeakRssBytes = new(2048)
	if loopTrialWins(base, trial) {
		t.Fatal("assert failed: loopTrialWins(base, trial)")
	}
	trial.PeakRssBytes = new(1024)
	if !loopTrialWins(base, trial) {
		t.Fatal("assert failed: !loopTrialWins(base, trial)")
	}
	trial.Unmet = []string{"missing"}
	if loopTrialWins(base, trial) {
		t.Fatal("assert failed: loopTrialWins(base, trial)")
	}
	trial.Unmet = []string{}
	trial.Priced = false
	if loopTrialWins(base, trial) {
		t.Fatal("assert failed: loopTrialWins(base, trial)")
	}
	trial.Priced = true
	trial.ElapsedMs = 130
	if loopTrialWins(base, trial) {
		t.Fatal("assert failed: loopTrialWins(base, trial)")
	}
	trial.ElapsedMs = 90
	trial.After = []string{"new"}
	if loopTrialWins(base, trial) {
		t.Fatal("assert failed: loopTrialWins(base, trial)")
	}
}
