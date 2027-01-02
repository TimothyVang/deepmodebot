package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopStatus_LoopStatusDistinguishesBlockedUnstartedCompletedAndStaleSprintSummaries(t *testing.T) {
	summary, err := jsonx.Parse(`{"scope":{"active_sprint":2,"deferred_slices":["polish"]},"exit_code":0}`)
	if err != nil {
		t.Fatal(err)
	}
	result := loopBuildStatusGuidance("goal.md", "trail", new(summary), jsonx.Value{}, true, false, nil)
	if boardDisplay(result, "state", "") != "sprint_complete_deferred_remaining" {
		t.Fatal("assert failed: boardDisplay(result, \"state\", \"\") != \"sprint_complete_deferred_remaining\"")
	}
	if boardDisplay(result, "resume_command", "") != "dmb loop improve goal.md --sprint 3" {
		t.Fatal("assert failed: boardDisplay(result, \"resume_command\", \"\") != \"dmb loop improve goal.md --sprint 3\"")
	}
	stale := loopBuildStatusGuidance("goal.md", "trail", new(summary), jsonx.Value{}, false, true, new(int64(5)))
	if boardDisplay(stale, "state", "") != "not_started_delivery_goal" {
		t.Fatal("assert failed: boardDisplay(stale, \"state\", \"\") != \"not_started_delivery_goal\"")
	}
	if boardDisplay(stale, "resume_command", "") != "dmb loop run goal.md --sprint 5" {
		t.Fatal("assert failed: boardDisplay(stale, \"resume_command\", \"\") != \"dmb loop run goal.md --sprint 5\"")
	}
	blocked, err := jsonx.Parse("{\"sme_gate_blocked\":true}")
	if err != nil {
		t.Fatal(err)
	}
	paused := loopBuildStatusGuidance("goal.md", "trail", nil, blocked, false, true, new(int64(1)))
	if boardDisplay(paused, "state", "") != "paused_sme_gate" {
		t.Fatal("assert failed: boardDisplay(paused, \"state\", \"\") != \"paused_sme_gate\"")
	}
	current, err := jsonx.Parse(`{"deferred_slices":[],"scope_complete":true}`)
	if err != nil {
		t.Fatal(err)
	}
	complete := loopBuildStatusGuidance("goal.md", "trail", new(summary), current, false, false, new(int64(2)))
	if boardDisplay(complete, "state", "") != "complete" {
		t.Fatal("assert failed: boardDisplay(complete, \"state\", \"\") != \"complete\"")
	}
	if boardDisplay(complete, "resume_command", "") != "dmb loop check goal.md --json" {
		t.Fatal("assert failed: boardDisplay(complete, \"resume_command\", \"\") != \"dmb loop check goal.md --json\"")
	}
}

func Test_LoopStatus_LoopGuidanceRoutesQuotaFailuresDuringDeliveryToTheHarness(t *testing.T) {
	raw := `{"exit_code":2,"stage":"delivery","exit_reason":"quota_exhausted"}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	retry := loopBuildStatusGuidance("g", "t", new(v), jsonx.Value{}, false, false, nil)
	if boardDisplay(retry, "state", "") != "stalled_or_capped" {
		t.Fatal("assert failed: boardDisplay(retry, \"state\", \"\") != \"stalled_or_capped\"")
	}
	if boardDisplay(retry, "resume_command", "") != "dmb loop run g" {
		t.Fatal("assert failed: boardDisplay(retry, \"resume_command\", \"\") != \"dmb loop run g\"")
	}
	pending, err := jsonx.Parse(rt.Replace(raw, "quota_exhausted", "delivery_blocked"))
	if err != nil {
		t.Fatal(err)
	}
	result := loopBuildStatusGuidance("g", "t", new(pending), jsonx.Value{}, false, false, nil)
	if boardDisplay(result, "state", "") != "delivery_pending" {
		t.Fatal("assert failed: boardDisplay(result, \"state\", \"\") != \"delivery_pending\"")
	}
	if boardDisplay(result, "resume_command", "") != "dmb loop check g --json" {
		t.Fatal("assert failed: boardDisplay(result, \"resume_command\", \"\") != \"dmb loop check g --json\"")
	}
	if boardDisplay(loopClassifyStatus(4, "delivery", false, "t", "c"), "state", "") != "integrity_violation" {
		t.Fatal("assert failed: boardDisplay(loopClassifyStatus(4, \"delivery\", false, \"t\", \"c\"), \"state\", \"\") != \"integrity_violation\"")
	}
	if boardDisplay(loopClassifyStatus(6, "harness", false, "t", "c"), "state", "") != "paused_checkpoint" {
		t.Fatal("assert failed: boardDisplay(loopClassifyStatus(6, \"harness\", false, \"t\", \"c\"), \"state\", \"\") != \"paused_checkpoint\"")
	}
}

func Test_LoopStatus_LoopStatusPrefersInterruptedRunStateToAnOlderSuccessfulSummary(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/log"); err != nil {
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
		Root:              "/",
		Protect:           []string{"src"},
		ManifestRel:       "",
		ManifestData:      nil,
		ActiveSprint:      nil,
		SprintSource:      nil,
		LogDir:            "/log",
		TrailRel:          "log/trail.tsv",
		Opts:              LoopCliOpts{},
		ForbidSlop:        true,
		ForbidRewardHacks: true,
		ProtectConfigs:    true,
	}
	text := loopStatus(h, ctx)
	if !strings.HasPrefix(text, "goal status: ship\n  state: not_started\n  no runs recorded yet\n") {
		t.Fatal("assert failed: !strings.HasPrefix(text, \"goal status: ship\\n  state: not_started\\n  no runs recorded yet\\n\")")
	}
	if err := h.Fs.WriteText("/log/latest-summary.json", `{"exit_code":0,"exit_reason":"passed","stage":"checks"}`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(loopStatus(h, ctx), "  state: complete\n  last run: exit_code=0 reason=passed stage=checks\n") {
		t.Fatal("assert failed: !strings.Contains(loopStatus(h, ctx), \"  state: complete\\n  last run: exit_code=0 reason=passed stage=checks\\n\")")
	}
	if err := h.Fs.WriteText("/log/run-state.json", jsonx.Encode(GoalProgress{Iteration: 1, Limit: 3, Identity: GoalIdentity{}})); err != nil {
		t.Fatal(err)
	}
	ctx.Opts.AsJSON = true
	payload, err := jsonx.Parse(loopStatus(h, ctx))
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(payload, "resume_command", "") != "dmb loop resume" {
		t.Fatal("assert failed: boardDisplay(payload, \"resume_command\", \"\") != \"dmb loop resume\"")
	}
	v, ok := payload.Get("guidance")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v, "state", "") != "interrupted" {
		t.Fatal("assert failed: boardDisplay(v, \"state\", \"\") != \"interrupted\"")
	}
	state, _ := payload.Get("run_state")
	if _, ok := state.Get("deadline_ms"); ok {
		t.Fatalf("untimed run has a deadline: %s", state)
	}
	deadline := int64(1750000000000)
	if err := h.Fs.WriteText("/log/run-state.json", jsonx.Encode(GoalProgress{Iteration: 1, Limit: 3, DeadlineMS: &deadline})); err != nil {
		t.Fatal(err)
	}
	payload, err = jsonx.Parse(loopStatus(h, ctx))
	if err != nil {
		t.Fatal(err)
	}
	state, _ = payload.Get("run_state")
	got, _ := state.Get("deadline_ms")
	if got.AsInt64() == nil || *got.AsInt64() != deadline {
		t.Fatalf("timed run lost its deadline: %s", state)
	}
}
