package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopImprove_LoopImproveAcceptsRatchetOverridesAndResetsOnlyTheRejectedCycle(t *testing.T) {
	var fields rt.Map[string, string]
	fields.Insert("ratchet", " Strict ")
	strict := loopRatchetConfig(fields, false, false)
	if !(strict.Enabled && strict.StrictNetNegative) {
		t.Fatal("assert failed: !(strict.Enabled && strict.StrictNetNegative)")
	}
	fields.Insert("ratchet", "off")
	if !loopRatchetConfig(fields, true, false).Enabled {
		t.Fatal("assert failed: !loopRatchetConfig(fields, true, false).Enabled")
	}
	if loopRatchetConfig(fields, false, true).Enabled {
		t.Fatal("assert failed: loopRatchetConfig(fields, false, true).Enabled")
	}
	state := LoopImproveCheckpoint{
		Cycle:      2,
		Idx:        2,
		Changed:    []string{"src"},
		StagesDone: []string{"c1:simplify_and_prove", "c2:audit_and_build", "c2:critique_and_harden"},
	}
	loopResetRejectedCycle(&state)
	if !(state.Idx == 0 && state.Cycle == 2 && len(state.Changed) == 0) {
		t.Fatal("assert failed: !(state.Idx == 0 && state.Cycle == 2 && len(state.Changed) == 0)")
	}
	if !rt.Equal(state.StagesDone, []string{"c1:simplify_and_prove"}) {
		t.Fatal("assert failed: !rt.Equal(state.StagesDone, []string{\"c1:simplify_and_prove\"})")
	}
}

func Test_LoopImprove_LoopImproveStageDirectivesBoundChangedPathsAndPreserveAuditDetails(t *testing.T) {
	var files []string
	for i := range 30 {
		files = append(files, "file-"+strconv.Itoa(i))
	}
	text := loopBuildStageDirective(3, 2, 5, "   audit detail \n", files)
	if !strings.HasPrefix(text, "=== 3-STAGE IMPROVE LOOP (cycle 2/5, stage 3/3: simplify_and_prove) ===\n") {
		t.Fatal("assert failed: !strings.HasPrefix(text, \"=== 3-STAGE IMPROVE LOOP (cycle 2/5, stage 3/3: simplify_and_prove) ===\\n\")")
	}
	if !strings.Contains(text, "file-23, file-24\nProject audit snapshot:\naudit detail\n") {
		t.Fatal("assert failed: !strings.Contains(text, \"file-23, file-24\\nProject audit snapshot:\\naudit detail\\n\")")
	}
	if !(!strings.Contains(text, "file-25") && strings.HasSuffix(text, "=\n")) {
		t.Fatal("assert failed: !(!strings.Contains(text, \"file-25\") && strings.HasSuffix(text, \"=\\n\"))")
	}
	first := loopBuildStageDirective(0, 1, 1, "", []string{})
	if !(strings.Contains(first, "STAGE 1/3") && !strings.Contains(first, "Project audit snapshot:")) {
		t.Fatal("assert failed: !(strings.Contains(first, \"STAGE 1/3\") && !strings.Contains(first, \"Project audit snapshot:\"))")
	}
}

func Test_LoopImprove_LoopImproveGeneratedGoalsRetainRecommendedChecksAndConfiguredBudgets(t *testing.T) {
	rec, err := jsonx.Parse(`{"fast_check":"cargo check","check":"cargo test","protect":"tests"}`)
	if err != nil {
		t.Fatal(err)
	}
	goal, err := loopParseGoalText(loopImproveText(rec, 2, nil, nil), "improve")
	if err != nil {
		t.Fatal(err)
	}
	v, v2 := goal.Fields.Get("max_iterations")
	if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
		t.Fatal("assert failed: rt.TryOK(v, v2, rt.NotFound{}).Err == nil")
	}
	v3, v4 := goal.Fields.Get("max_cost_usd")
	if rt.TryOK(v3, v4, rt.NotFound{}).Err == nil {
		t.Fatal("assert failed: rt.TryOK(v3, v4, rt.NotFound{}).Err == nil")
	}
	v5, ok := goal.Fields.Get("check")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v5 != "cargo test" {
		t.Fatal("assert failed: v5 != \"cargo test\"")
	}
	v6, ok2 := goal.Fields.Get("fast_check")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v6 != "cargo check" {
		t.Fatal("assert failed: v6 != \"cargo check\"")
	}
	custom := loopImproveText(rec, 1, new("0.5"), new(5))
	if !strings.Contains(custom, "max_iterations: 5\nmax_cost_usd: 0.5\n") {
		t.Fatal("assert failed: !strings.Contains(custom, \"max_iterations: 5\\nmax_cost_usd: 0.5\\n\")")
	}
	if !strings.HasSuffix(custom, "Execute each stage cleanly and verify with real checks.\n") {
		t.Fatal("assert failed: !strings.HasSuffix(custom, \"Execute each stage cleanly and verify with real checks.\\n\")")
	}
}

func Test_LoopImprove_LoopImproveCheckpointsAdvanceOnlyAfterEachStageAndCloseAfterTheThird(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	h.Clock = sys.FixedClock()
	h.Tasks = rt.PoolTasks()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/example.txt", "modified"); err != nil {
		t.Fatal(err)
	}
	cfg := LoopRatchetConfig{Enabled: false, StrictNetNegative: false}
	ctx := LoopImproveCycle{
		Root:          "/repo",
		RunID:         "one",
		LogDir:        "/repo/.scratch/loop/demo",
		Own:           rt.Set[string]{},
		SlopSkip:      rt.Set[string]{},
		Protect:       []string{},
		ImproveCycles: 1,
		RatchetCfg:    cfg,
	}
	state := LoopImproveCheckpoint{Cycle: 1}
	if _, ok := loopAdvanceImproveStage(h, ctx, &state).(ImproveAdvanceNextStage); !ok {
		t.Fatal("assert failed: !ok")
	}
	if !(state.Idx == 1 && rt.Equal(state.Changed, []string{"example.txt"})) {
		t.Fatal("assert failed: !(state.Idx == 1 && rt.Equal(state.Changed, []string{\"example.txt\"}))")
	}
	found := loopLoadImproveCheckpoint(h, ctx.LogDir)
	if found == nil {
		found = new(LoopImproveCheckpoint{Cycle: 1})
	}
	resumed := *found
	if !(resumed.Idx == 1 && rt.Equal(resumed.StagesDone, []string{"c1:audit_and_build"})) {
		t.Fatal("assert failed: !(resumed.Idx == 1 && rt.Equal(resumed.StagesDone, []string{\"c1:audit_and_build\"}))")
	}
	if _, ok := loopAdvanceImproveStage(h, ctx, &resumed).(ImproveAdvanceNextStage); !ok {
		t.Fatal("assert failed: !ok")
	}
	if !(resumed.Idx == 2 && len(resumed.StagesDone) == 2) {
		t.Fatal("assert failed: !(resumed.Idx == 2 && len(resumed.StagesDone) == 2)")
	}
	if _, ok := loopAdvanceImproveStage(h, ctx, &resumed).(ImproveAdvanceCompleted); !ok {
		t.Fatal("assert failed: !ok")
	}
	if resumed.StagesDone[2] != "c1:simplify_and_prove" {
		t.Fatal("assert failed: resumed.StagesDone[2] != \"c1:simplify_and_prove\"")
	}
	if loopLoadImproveCheckpoint(h, ctx.LogDir) != nil {
		t.Fatal("assert failed: loopLoadImproveCheckpoint(h, ctx.LogDir) != nil")
	}
}
