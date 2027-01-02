package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopState_LoopRetryBudgetFallbackAndRecovery(t *testing.T) {
	var fields rt.Map[string, string]
	fields.Insert("fallback_harness_args", "small")
	state := GoalProgress{QuotaWaitedMinutes: 1.0, Escalated: true, Identity: GoalIdentity{}}
	if !loopUseFallback(&state, fields) {
		t.Fatal("assert failed: !loopUseFallback(&state, fields)")
	}
	if loopUseFallback(&state, fields) {
		t.Fatal("assert failed: loopUseFallback(&state, fields)")
	}
	if loopHarnessArgs(state, fields) != "small" {
		t.Fatal("assert failed: loopHarnessArgs(state, fields) != \"small\"")
	}
	v, err := loopAfterHarness(&state, new(int32(1)), fields)
	if err != nil {
		t.Fatal(err)
	}
	if v != 10.0 {
		t.Fatal("assert failed: v != 10.0")
	}
	v2, err := loopAfterHarness(&state, nil, fields)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 20.0 {
		t.Fatal("assert failed: v2 != 20.0")
	}
	if rt.Try(loopAfterHarness(&state, nil, fields)).Err == nil {
		t.Fatal("assert failed: rt.Try(loopAfterHarness(&state, nil, fields)).Err == nil")
	}
	v3, err := loopAfterHarness(&state, new(int32(0)), fields)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0.0 {
		t.Fatal("assert failed: v3 != 0.0")
	}
	if !(state.HarnessFailures == 0 && state.QuotaWaitedMinutes == 0.0) {
		t.Fatal("assert failed: !(state.HarnessFailures == 0 && state.QuotaWaitedMinutes == 0.0)")
	}
}

func Test_LoopState_LoopResumesAMatchingIdentityWhileRetainingUsageAndEnforcingGuards(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.CaptureStdio()
	dir := "/repo/.scratch/loop/demo"
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	state := GoalProgress{RunID: "prior", Iteration: 2, SpentUsd: 1.25, Limit: 5, GuardDigest: "same", Identity: GoalIdentity{}}
	loopStateSave(h, &state, dir, "checking")
	next := GoalProgress{PID: 42, Limit: 7, GuardDigest: "same", Args: []string{"run", "goal.md"}, Identity: GoalIdentity{}}
	resumed, err := loopResumeOr(h, next, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(resumed.PID == 42 && resumed.Iteration == 2 && resumed.Limit == 7 && resumed.RunID == "prior") {
		t.Fatal("assert failed: !(resumed.PID == 42 && resumed.Iteration == 2 && resumed.Limit == 7 && resumed.RunID == \"prior\")")
	}
	if !strings.Contains(loopUsage(resumed), "$1.2500 spent") {
		t.Fatal("assert failed: !strings.Contains(loopUsage(resumed), \"$1.2500 spent\")")
	}
	if boardDisplay(loopStateGuidance(resumed, "status", false), "resume_command", "") != "dmb loop resume" {
		t.Fatal("assert failed: boardDisplay(loopStateGuidance(resumed, \"status\", false), \"resume_command\", \"\") != \"dmb loop resume\"")
	}
	next.GuardDigest = "changed"
	if rt.Try(loopResumeOr(h, next, dir, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(loopResumeOr(h, next, dir, false)).Err == nil")
	}
	v, err := loopResumeOr(h, next, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if v.Iteration != 0 {
		t.Fatal("assert failed: v.Iteration != 0")
	}
	loopStateClear(h, dir)
	if loopStateLoad(h, dir) != nil {
		t.Fatal("assert failed: loopStateLoad(h, dir) != nil")
	}
}
