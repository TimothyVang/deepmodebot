package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LoopRatchetConfig struct {
	Enabled           bool
	StrictNetNegative bool
}

func loopRatchetConfig(fields rt.Map[string, string], ratchetFlag, netNegativeFlag bool) LoopRatchetConfig {
	v, _ := fields.Get("ratchet")
	fm := rt.AsciiLower(rt.Trim(v))
	strict := fm == "strict" || fm == "net-negative"
	enabled := ratchetFlag || strict || fm == "true" || fm == "1" || fm == "yes"
	return LoopRatchetConfig{Enabled: enabled, StrictNetNegative: netNegativeFlag || strict}
}

type ImproveAdvance interface{ isImproveAdvance() }

type ImproveAdvanceNextStage struct{}
type ImproveAdvanceCompleted struct{}
type ImproveAdvanceRatchetRejected struct{ Value string }

func (ImproveAdvanceNextStage) isImproveAdvance()       {}
func (ImproveAdvanceCompleted) isImproveAdvance()       {}
func (ImproveAdvanceRatchetRejected) isImproveAdvance() {}

type LoopImproveCycle struct {
	Root          string
	RunID         string
	LogDir        string
	Own           rt.Set[string]
	SlopSkip      rt.Set[string]
	Protect       []string
	ImproveCycles int
	RatchetCfg    LoopRatchetConfig
}

func loopCheckCycleRatchet(h *Host, ctx LoopImproveCycle, cycle int, changed []string, baseline *jsonx.Value) error {
	if !ctx.RatchetCfg.Enabled {
		return nil
	}
	if baseline == nil {
		return nil
	}
	var base jsonx.Value = *baseline
	metrics, _ := base.Get("metrics")
	if metrics.IsNull() {
		return nil
	}
	before, err := jsonx.Decode[RatchetMetrics](metrics.Encode())
	if err != nil {
		return DbError{Message: "invalid ratchet baseline metrics"}
	}
	floor, err := loopLoadFloor(h, ctx.Root)
	if err != nil {
		return err
	}
	after := loopMeasure(h, ctx.Root)
	verdict := loopEvaluateRatchet(before, after, floor, ctx.RatchetCfg.StrictNetNegative)
	if !verdict.Passed {
		if _, err := loopRevertToBaseline(h, ctx.Root, base, ctx.Protect); err != nil {
			return err
		}
		loopRecordCycleMemory(h, ctx.Root, ctx.RunID, cycle, false, verdict, changed)
		why := rt.Or(verdict.Reason, "ratchet regression")
		return DbError{Message: "Ratchet rejected cycle " + strconv.Itoa(cycle) + ": " + why + " (" + verdict.Summary + ")"}
	}
	if err := loopStoreFloor(h, ctx.Root, after, false); err != nil {
		return err
	}
	loopRecordCycleMemory(h, ctx.Root, ctx.RunID, cycle, true, verdict, changed)
	return nil
}

func loopResetRejectedCycle(state *LoopImproveCheckpoint) {
	var retained []string
	for _, stage := range state.StagesDone {
		if !strings.HasPrefix(stage, "c"+strconv.Itoa(state.Cycle)+":") {
			retained = append(retained, stage)
		}
	}
	state.StagesDone = retained
	state.Idx = 0
	state.Changed = []string{}
}

func loopAdvanceImproveStage(h *Host, ctx LoopImproveCycle, state *LoopImproveCheckpoint) ImproveAdvance {
	current := loopSnapshotFiles(h, ctx.Root, ctx.Own)
	changed := loopChangedKeys(state.CycleStartFiles, current)
	if state.Idx < 2 {
		state.StagesDone = append(state.StagesDone, "c"+strconv.Itoa(state.Cycle)+":"+loopImproveStages[state.Idx])
		state.Changed = changed
		state.Idx++
		_, _ = loopSaveImproveCheckpoint(h, ctx.LogDir, ctx.Root, ctx.Own, *state, false)
		return ImproveAdvanceNextStage{}
	}
	if err := loopCheckCycleRatchet(h, ctx, state.Cycle, changed, state.RatchetBaseline); err != nil {
		failure := err.(DbError)
		loopResetRejectedCycle(state)
		_, _ = loopSaveImproveCheckpoint(h, ctx.LogDir, ctx.Root, ctx.Own, *state, false)
		return ImproveAdvanceRatchetRejected{failure.Message}
	}
	state.StagesDone = append(state.StagesDone, "c"+strconv.Itoa(state.Cycle)+":"+loopImproveStages[2])
	state.Changed = changed
	if ctx.ImproveCycles == 0 || state.Cycle < ctx.ImproveCycles {
		state.Cycle++
		state.Idx = 0
		state.Changed = []string{}
		state.CycleStartFiles = current
		if ctx.RatchetCfg.Enabled {
			state.RatchetBaseline = new(loopBaseline(h, ctx.Root))
		} else {
			state.RatchetBaseline = nil
		}
		_, text := loopCollectProjectAudit(h, ctx.Root, loopAuditRepo(h, ctx.Root), ctx.SlopSkip)
		state.AuditText = text
		_, _ = loopSaveImproveCheckpoint(h, ctx.LogDir, ctx.Root, ctx.Own, *state, false)
		return ImproveAdvanceNextStage{}
	}
	_, _ = loopSaveImproveCheckpoint(h, ctx.LogDir, ctx.Root, ctx.Own, *state, true)
	return ImproveAdvanceCompleted{}
}

var loopDirectives []string = []string{"STAGE 1/3 — AUDIT & BUILD: Read the fresh project audit below. Pick the highest-leverage real defects, missing tests, incomplete flows, or structural weaknesses across the repo (not trivial cosmetic edits), and implement clean, well-tested fixes end to end. Do not introduce suppressions, broad exception swallowing, or TODO stubs.", "STAGE 2/3 — CRITIQUE & HARDEN: Re-read the files modified in Stage 1 and every caller/boundary they touch. Check edge cases, race conditions, error-handling holes, silent fallbacks, and untested branches. Write targeted regression tests that prove every edge case fails without the fix and passes with it.", "STAGE 3/3 — SIMPLIFY & PROVE: Review all changes across this cycle as a strict staff engineer. Remove dead code, duplicate logic, over-abstractions, and leftover debug noise without weakening any guardrail or test. Leave the diff minimal, idiomatic, and proven green by every check."}

func loopBuildStageDirective(idx int, cycle, totalCycles int, auditText string, changedFiles []string) string {
	i := min(idx, 2)
	cycleLabel := strconv.Itoa(cycle)
	if totalCycles != 0 {
		cycleLabel += "/" + strconv.Itoa(totalCycles)
	}
	parts := []string{"=== 3-STAGE IMPROVE LOOP (cycle " + cycleLabel + ", stage " + strconv.Itoa(i+1) + "/3: " + loopImproveStages[i] + ") ===", loopDirectives[i]}
	if !(len(changedFiles) == 0) {
		listed := slices.Clone(changedFiles[0:min(25, len(changedFiles))])
		parts = append(parts, "Files modified in this cycle: "+strings.Join(listed, ", "))
	}
	if !(rt.Trim(auditText) == "") {
		parts = append(parts, "Project audit snapshot:\n"+rt.Trim(auditText))
	}
	parts = append(parts, "=================================================================\n")
	return strings.Join(parts, "\n")
}

func loopImproveText(rec jsonx.Value, cycles int, maxCost *string, maxIterations *int) string {
	check := boardDisplay(rec, "check", "true")
	if check == "false" {
		check = "true"
	}
	lines := []string{"---", "goal: Run 3-stage deep improvement loop (audit/build -> critique/harden -> simplify/prove)", "mode: improve", "cycles: " + strconv.Itoa(cycles)}
	fast := boardDisplay(rec, "fast_check", "")
	if !(fast == "") {
		lines = append(lines, "fast_check: "+fast)
	}
	for _, line := range []string{"check: " + check, "protect: " + boardDisplay(rec, "protect", "none"), "protect_configs: true", "forbid_slop: true", "forbid_reward_hacks: true"} {
		lines = append(lines, line)
	}
	if maxIterations != nil {
		lines = append(lines, "max_iterations: "+strconv.Itoa(*maxIterations))
	}
	if maxCost != nil {
		lines = append(lines, "max_cost_usd: "+*maxCost)
	}
	for _, line2 := range []string{"stall_after: 3", "---", "Execute each stage cleanly and verify with real checks.", ""} {
		lines = append(lines, line2)
	}
	return strings.Join(lines, "\n")
}

func loopEnsureImproveGoal(h *Host, target *string, cycles int, maxCost *string, maxIterations *int) (string, error) {
	if target != nil {
		if result := rt.Try(h.Fs.Stat(*target)); result.Err == nil && result.Value.Kind == sys.KindFile {
			return *target, nil
		}
	}
	root, err := loopProjectRoot(h, rt.Or(target, "."))
	if err != nil {
		return "", err
	}
	if err := loopEnsureScratchGitignore(h, root); err != nil {
		return "", err
	}
	report := loopAuditRepo(h, root)
	dir := nativeJoin(root, ".scratch/goals")
	if !loopAtOrInside(h, dir, root) {
		return "", DbError{Message: "goals directory outside project root"}
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: "create goals dir failed: " + gateMapError(failure.Kind)}
	}
	path := nativeJoin(dir, "improve-3loop.md")
	v, _ := report.Get("recommended")
	text := loopImproveText(v, cycles, maxCost, maxIterations)
	if err := boardAtomic(h, root, path, text); err != nil {
		return "", err
	}
	return path, nil
}
