package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopAttempt_LoopRateBackoffHonorsRetryAfterWithoutExceedingTheOneHourCeiling(t *testing.T) {
	if loopRateDelay(60.0, nil) != 60.0 {
		t.Fatal("assert failed: loopRateDelay(60.0, nil) != 60.0")
	}
	if loopRateDelay(120.0, new(float64(1.0))) != 120.0 {
		t.Fatal("assert failed: loopRateDelay(120.0, new(float64(1.0))) != 120.0")
	}
	if loopRateDelay(60.0, new(float64(72.5))) != 72.5 {
		t.Fatal("assert failed: loopRateDelay(60.0, new(float64(72.5))) != 72.5")
	}
	if loopRateDelay(60.0, new(float64(7200.0))) != 3600.0 {
		t.Fatal("assert failed: loopRateDelay(60.0, new(float64(7200.0))) != 3600.0")
	}
	if loopRateDelay(4000.0, nil) != 3600.0 {
		t.Fatal("assert failed: loopRateDelay(4000.0, nil) != 3600.0")
	}
}

func Test_LoopAttempt_LoopAttemptsPermitBodyEditsButStopOnChangedFrontmatterOrProtectedInputs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.NullStdio()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	root, err := h.Fs.Resolve("/repo")
	if err != nil {
		t.Fatal(err)
	}
	path := nativeJoin(root, "goal.md")
	protected := nativeJoin(root, "checks.txt")
	contract := `---
goal: ship
check: verify
protect: checks.txt
max_iterations: 1
---
`
	if err := h.Fs.WriteText(path, contract+"initial"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(protected, "original"); err != nil {
		t.Fatal(err)
	}
	v, err := loopParseGoal(h, path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := LoopContext{
		Goal:              v,
		GoalRel:           "goal.md",
		GoalLabel:         path,
		Root:              root,
		Protect:           []string{"checks.txt"},
		ManifestRel:       "",
		ManifestData:      nil,
		ActiveSprint:      nil,
		SprintSource:      nil,
		LogDir:            "",
		TrailRel:          "",
		Opts:              LoopCliOpts{},
		ForbidSlop:        true,
		ForbidRewardHacks: true,
		ProtectConfigs:    false,
	}
	run := LoopRun{
		Ctx:            rt.Clone(ctx),
		State:          GoalProgress{Iteration: 1, Identity: GoalIdentity{}},
		Cycles:         1,
		Cap:            nil,
		Own:            rt.Set[string]{},
		Skip:           rt.Set[string]{},
		Guard:          loopProtectDigest(h, root, ctx.Protect),
		Gate:           LoopGate{Stage: "not_run", Output: "", ExitCode: nil},
		Imp:            LoopImproveCheckpoint{Cycle: 1},
		InvocationCost: LoopCost{},
		Learning:       LoopLearning{},
		Validation:     LoopLearning{},
		Research:       LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}},
	}
	v2, err := loopAttemptInputs(h, run, false)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "initial" {
		t.Fatal("assert failed: v2 != \"initial\"")
	}
	if err := h.Fs.WriteText(path, contract+"revised"); err != nil {
		t.Fatal(err)
	}
	v3, err := loopAttemptInputs(h, run, true)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "revised" {
		t.Fatal("assert failed: v3 != \"revised\"")
	}
	if err := h.Fs.WriteText(path, rt.Replace(contract, "ship", "rewrite")); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(loopAttemptInputs(h, run, true))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(LoopStop)
	if !(ok && failure.Code == 4 && failure.Reason == "tampered_frontmatter") {
		t.Fatal("assert failed: !(ok && failure.Code == 4 && failure.Reason == \"tampered_frontmatter\")")
	}
	if err := h.Fs.WriteText(path, contract); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(protected, "modified"); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(loopAttemptInputs(h, run, false))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(LoopStop)
	if !(ok2 && failure2.Code == 4 && failure2.Reason == "integrity_violation") {
		t.Fatal("assert failed: !(ok2 && failure2.Code == 4 && failure2.Reason == \"integrity_violation\")")
	}
	result3 := rt.Try(loopAttemptInputs(h, run, true))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(LoopStop)
	if !(ok3 && failure3.Code == 4 && failure3.Reason == "tampered_protected") {
		t.Fatal("assert failed: !(ok3 && failure3.Code == 4 && failure3.Reason == \"tampered_protected\")")
	}
}
