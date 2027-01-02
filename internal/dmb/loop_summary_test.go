package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopSummary_LoopSummariesDistinguishExplicitlyFreeAttemptsFromMissingPrices(t *testing.T) {
	empty := loopInvocationCost(LoopCost{})
	v, ok := empty.Get("reported_usd")
	if !ok {
		v = cockpitStr("missing")
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
	unknown := loopInvocationCost(LoopCost{Unpriced: 2})
	if planCount(unknown, "unpriced_attempts") != 2 {
		t.Fatal("assert failed: planCount(unknown, \"unpriced_attempts\") != 2")
	}
	v2, ok2 := unknown.Get("reported_usd")
	if !ok2 {
		v2 = cockpitStr("missing")
	}
	if !v2.IsNull() {
		t.Fatal("assert failed: !v2.IsNull()")
	}
	free := loopInvocationCost(LoopCost{Priced: 1, Unpriced: 1})
	v3, _ := free.Get("reported_usd")
	if !rt.Equal(v3.AsFloat(), new(float64(0.0))) {
		t.Fatal("assert failed: !rt.Equal(v3.AsFloat(), new(float64(0.0)))")
	}
	if planCount(free, "priced_attempts") != 1 {
		t.Fatal("assert failed: planCount(free, \"priced_attempts\") != 1")
	}
	if planCount(free, "unpriced_attempts") != 1 {
		t.Fatal("assert failed: planCount(free, \"unpriced_attempts\") != 1")
	}
}

func Test_LoopSummary_LoopSummaryResumesDeferredWorkAndRechecksIntegrityOrDelivery(t *testing.T) {
	identity := GoalIdentity{ActiveSprint: new(int64(2)), IsImprove: true}
	v2 := new(int32(6))
	v, err := jsonx.Parse(`{"deferred_slices":["later"],"next_sprint":4}`)
	if err != nil {
		t.Fatal(err)
	}
	gate := LoopGate{Stage: "sprint_checkpoint", ExitCode: v2, Output: "", ManifestSummary: new(v)}
	if loopSummaryResume("goal", identity, gate, 6) != "dmb loop improve goal --sprint 4" {
		t.Fatal("assert failed: loopSummaryResume(\"goal\", identity, gate, 6) != \"dmb loop improve goal --sprint 4\"")
	}
	if loopSummaryResume("goal", identity, gate, 4) != "dmb loop check goal --json" {
		t.Fatal("assert failed: loopSummaryResume(\"goal\", identity, gate, 4) != \"dmb loop check goal --json\"")
	}
	if loopSummaryResume("goal", identity, gate, 1) != "dmb loop improve goal --sprint 2" {
		t.Fatal("assert failed: loopSummaryResume(\"goal\", identity, gate, 1) != \"dmb loop improve goal --sprint 2\"")
	}
	gate.Stage = "delivery"
	if loopSummaryResume("goal", identity, gate, 1) != "dmb loop check goal --json" {
		t.Fatal("assert failed: loopSummaryResume(\"goal\", identity, gate, 1) != \"dmb loop check goal --json\"")
	}
}

func Test_LoopSummary_LoopAttemptLogsStayWithinTheGoalDirectoryAndRetainPriorTrailEntries(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo/log"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	state := GoalProgress{RunID: "20240101T000000-42", Iteration: 3, Identity: GoalIdentity{}}
	if rt.Try(loopLogDirectory(h, "/repo", "/repo/log", "../escape")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopLogDirectory(h, \"/repo\", \"/repo/log\", \"../escape\")).Err == nil")
	}
	if rt.Try(loopLogDirectory(h, "/repo", "/repo/link", state.RunID)).Err == nil {
		t.Fatal("assert failed: rt.Try(loopLogDirectory(h, \"/repo\", \"/repo/link\", state.RunID)).Err == nil")
	}
	dir, err := loopLogDirectory(h, "/repo", "/repo/log", state.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/log/trail.tsv", "first\n"); err != nil {
		t.Fatal(err)
	}
	if err := loopSaveAttempt(h, dir, state, "details", "second\n"); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/repo/log/trail.tsv")
	if err != nil {
		t.Fatal(err)
	}
	if v != "first\nsecond\n" {
		t.Fatal("assert failed: v != \"first\\nsecond\\n\"")
	}
	v2, err := h.Fs.ReadText("/repo/log/20240101T000000-42-iteration-3.log")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "details" {
		t.Fatal("assert failed: v2 != \"details\"")
	}
}

func Test_LoopSummary_LoopSummariesRecordTimeoutsAndImproveStateBeforeClearingTheCheckpoint(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.NullStdio()
	if err := h.Fs.MakeDirAll("/repo/log"); err != nil {
		t.Fatal(err)
	}
	goal, err := loopParseGoalText(`---
goal: ship
check: test
protect: src
max_iterations: 3
---
`, "g")
	if err != nil {
		t.Fatal(err)
	}
	ctx := LoopContext{
		Goal:              goal,
		GoalRel:           "g",
		GoalLabel:         "g",
		Root:              "/repo",
		Protect:           []string{"src"},
		ManifestRel:       "",
		ManifestData:      nil,
		ActiveSprint:      nil,
		SprintSource:      nil,
		LogDir:            "/repo/log",
		TrailRel:          "log/trail.tsv",
		Opts:              LoopCliOpts{},
		ForbidSlop:        true,
		ForbidRewardHacks: true,
		ProtectConfigs:    true,
	}
	run := LoopRun{
		Ctx:            ctx,
		State:          GoalProgress{RunID: "example", Identity: GoalIdentity{Harness: "demo", IsImprove: true}},
		Cycles:         3,
		Cap:            nil,
		Own:            rt.Set[string]{},
		Skip:           rt.Set[string]{},
		Started:        h.Clock.Now(),
		Gate:           LoopGate{Stage: "not_run", Output: "", ExitCode: nil},
		Imp:            LoopImproveCheckpoint{Cycle: 1},
		InvocationCost: LoopCost{},
		Learning:       LoopLearning{},
		Validation:     LoopLearning{},
		Research:       LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}},
	}
	if err := h.Fs.WriteText("/repo/log/run-state.json", "{}"); err != nil {
		t.Fatal(err)
	}
	loopWriteSummary(h, run, 1, "timeout", 2, true)
	if fileExists(h, "/repo/log/run-state.json") {
		t.Fatal("assert failed: fileExists(h, \"/repo/log/run-state.json\")")
	}
	text, err := h.Fs.ReadText("/repo/log/example-summary.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/repo/log/latest-summary.json")
	if err != nil {
		t.Fatal(err)
	}
	if text != v {
		t.Fatal("assert failed: text != v")
	}
	data, err := jsonx.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(data, "check_exit", "") != "timeout" {
		t.Fatal("assert failed: boardDisplay(data, \"check_exit\", \"\") != \"timeout\"")
	}
	if boardDisplay(data, "resume_command", "") != "dmb loop improve g" {
		t.Fatal("assert failed: boardDisplay(data, \"resume_command\", \"\") != \"dmb loop improve g\"")
	}
	v2, _ := data.Get("improve")
	if planCount(v2, "cycles_target") != 3 {
		t.Fatal("assert failed: planCount(v2, \"cycles_target\") != 3")
	}
	v3, ok2 := data.Get("max_cost_usd")
	if !ok2 {
		v3 = cockpitStr("missing")
	}
	if !v3.IsNull() {
		t.Fatal("assert failed: !v3.IsNull()")
	}
}
