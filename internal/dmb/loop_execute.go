package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func loopVerifyRound(h *Host, run *LoopRun) {
	started := h.Clock.Now()
	gate := loopEvaluateGates(h, run.Ctx, run.Skip, run.Slop, rt.Map[string, int]{}, true)
	run.VerificationSeconds += float64(h.Clock.Now()-started) / 1000000000.0
	run.Rounds++
	if run.Rounds == 1 {
		run.InitialSeconds = run.VerificationSeconds
	} else if gate.ManifestSummary == nil && loopStopReason(gate.Stage) != nil {
		gate.ManifestSummary = run.Gate.ManifestSummary
	}
	if run.Ctx.Opts.Supervise {
		if result := rt.Try(loopAttemptInputs(h, *run, true)); result.Err != nil {
			stop := result.Err.(LoopStop)
			gate = loopInvalid(stop.Reason)
		}
	}
	run.Gate = gate
}

func loopEnd(h *Host, run LoopRun, code byte, reason string, iters int, started bool) byte {
	loopWriteSummary(h, run, code, reason, iters, started && run.State.Identity.IsImprove)
	return code
}

func loopCycle(run LoopRun) LoopImproveCycle {
	ctx := run.Ctx
	return LoopImproveCycle{
		Root:          ctx.Root,
		RunID:         run.State.RunID,
		LogDir:        ctx.LogDir,
		Own:           rt.Clone(run.Own),
		SlopSkip:      rt.Clone(run.Skip),
		Protect:       slices.Clone(ctx.Protect),
		ImproveCycles: run.Cycles,
		RatchetCfg:    loopRatchetConfig(ctx.Goal.Fields, ctx.Opts.RatchetFlag, ctx.Opts.NetNegativeFlag),
	}
}

func loopRestoreCycle(h *Host, run *LoopRun) {
	ctx := run.Ctx
	found := loopLoadImproveCheckpoint(h, ctx.LogDir)
	if found == nil {
		found = new(LoopImproveCheckpoint{CycleStartFiles: loopSnapshotFiles(h, ctx.Root, run.Own), Cycle: 1})
	}
	imp := *found
	if loopCycle(*run).RatchetCfg.Enabled && imp.RatchetBaseline == nil {
		imp.RatchetBaseline = new(loopBaseline(h, ctx.Root))
	}
	items, text := loopCollectProjectAudit(h, ctx.Root, loopAuditRepo(h, ctx.Root), run.Skip)
	imp.AuditText = text
	if len(imp.StagesDone) == 0 {
		imp.InitialFindings = len(items)
		_, _ = loopSaveImproveCheckpoint(h, ctx.LogDir, ctx.Root, run.Own, imp, false)
	}
	run.Imp = imp
}

func loopOverBudget(h *Host, run LoopRun, iter int) bool {
	if run.Cap == nil {
		return false
	}
	capValue := *run.Cap
	spent := run.State.SpentUsd
	if capValue-spent > 0.000000001 {
		return false
	}
	h.Stdio.Eprintln("iteration " + strconv.Itoa(iter) + ": max cost cap reached ($" + loopCostString(spent, false) + " >= $" + loopCostString(capValue, false) + "); stopping")
	return true
}

func loopHasNext(state GoalProgress) bool {
	return state.Limit == 0 || state.Iteration < state.Limit
}

func loopStallDefault(run LoopRun) int {
	if !run.Ctx.Opts.Supervise {
		return 3
	}
	found := run.Gate.ManifestSummary
	if found == nil {
		found = new(jsonx.Value{})
	}
	failed := len(rulesRows(*found, "slices"))
	found2 := run.Gate.ManifestSummary
	if found2 == nil {
		found2 = new(jsonx.Value{})
	}
	passed := planCount(*found2, "passed")
	remaining := failed - min(failed, passed)
	evidence := !(len(run.Research.Local) == 0) || !(len(run.Research.PublicSources) == 0)
	var v int
	if evidence {
		v = 4
	} else {
		v = 3
	}
	return max(v, min(remaining, 12))
}

func loopAfterCheck(state *GoalProgress, fields rt.Map[string, string], defaultStall int) error {
	v, _ := fields.Get("stall_after")
	stall, err := rt.ParseCount(v)
	if err != nil {
		stall = defaultStall
	}
	v2, _ := fields.Get("checkpoint_every")
	checkpoint, _ := rt.ParseCount(v2)
	state.ConsecutiveFailures++
	if checkpoint != 0 && state.Iteration%checkpoint == 0 {
		if state.Unchanged >= stall {
			return LoopStop{Code: 3, Reason: "stalled"}
		}
		return LoopStop{Code: 6, Reason: "checkpoint"}
	}
	v3, _ := fields.Get("escalate_after")
	escalate := rt.Try(rt.ParseCount(v3)).Option()
	if !state.Escalated && !state.OnFallback && loopHasNext(*state) && escalate != nil && state.ConsecutiveFailures >= *escalate {
		state.Escalated = true
		state.Unchanged = 0
	} else if state.Unchanged >= stall {
		return LoopStop{Code: 3, Reason: "stalled"}
	}
	return nil
}

func loopInitialResult(h *Host, run LoopRun, improve bool) (*byte, error) {
	if found := loopFirstStopReason(run.Gate, run.State.Iteration); found != nil {
		reason, code := (*found).A, (*found).B
		h.Stdio.Eprintln(run.Gate.Output)
		return new(loopEnd(h, run, code, reason, 0, false)), nil
	}
	if !improve && rt.Equal(run.Gate.ExitCode, new(int32(0))) {
		if err := h.Stdio.Write([]byte("check already passes; nothing to do\n")); err != nil {
			return nil, err
		}
		return new(loopEnd(h, run, 0, "already_met", 0, false)), nil
	}
	return nil, nil
}

func loopCheckRound(h *Host, run *LoopRun, iter int, improve bool) (*byte, error) {
	if found := loopStopReason(run.Gate.Stage); found != nil {
		reason, code := (*found).A, (*found).B
		h.Stdio.Eprintln(run.Gate.Output)
		return new(loopEnd(h, *run, code, reason, iter, true)), nil
	}
	if rt.Equal(run.Gate.ExitCode, new(int32(0))) {
		if !improve {
			if err := h.Stdio.Write([]byte("goal met\n")); err != nil {
				return nil, err
			}
			return new(loopEnd(h, *run, 0, "goal_met", iter, true)), nil
		}
		cycle := loopCycle(*run)
		subject := loopAdvanceImproveStage(h, cycle, &run.Imp)
		switch kind := subject.(type) {
		case ImproveAdvanceNextStage:
			run.State.Unchanged = 0
			run.State.ConsecutiveFailures = 0
			return nil, nil
		case ImproveAdvanceCompleted:
			if err := h.Stdio.Write([]byte("3-loop improvement complete\n")); err != nil {
				return nil, err
			}
			return new(loopEnd(h, *run, 0, "improve_complete", iter, true)), nil
		case ImproveAdvanceRatchetRejected:
			run.Gate.ExitCode = new(int32(1))
			run.Gate.Stage = "ratchet"
			run.Gate.Output = kind.Value
		}
	}
	return nil, nil
}

func loopDispatchRound(h *Host, run *LoopRun, lock *sys.File, workspace *string) (*int32, bool, error) {
	supervised := run.Ctx.Opts.Supervise
	var trial LoopTrial
	if supervised {
		trial = loopTrialStart(h, run)
	} else {
		trial = LoopTrial{Research: LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}}}
	}
	if supervised && loopCancelled(h, *run) {
		return nil, false, LoopStop{Code: 6, Reason: "cancelled"}
	}
	started := h.Clock.Now()
	spent := run.State.SpentUsd
	exit, err := loopAttempt(h, run, lock)
	if err != nil {
		return nil, false, err
	}
	progressed := false
	if !supervised {
		after := loopWorkspaceState(h, run.Ctx.Root, run.Own)
		progressed = after != *workspace
		*workspace = after
	}
	loopVerifyRound(h, run)
	if supervised {
		if loopCancelled(h, *run) {
			return nil, false, LoopStop{Code: 6, Reason: "cancelled"}
		}
		subject := rt.Try(loopRecordTrial(h, run, &trial, started, spent, exit))
		if subject.Err == nil {
			progressed = subject.Value
		} else {
			e := subject.Err.(DbError)
			h.Stdio.Eprintln(e.Message)
			return nil, false, LoopStop{Code: 4, Reason: "replay_write_failed"}
		}
	}
	return exit, progressed, nil
}

func loopPlanRetry(h *Host, run *LoopRun, exit *int32, progressed bool, previous *string) (float64, error) {
	fields := run.Ctx.Goal.Fields
	var delay float64
	subject := rt.Try(loopAfterHarness(&run.State, exit, fields))
	if subject.Err == nil {
		delay = subject.Value
	} else {
		e := subject.Err.(DbError)
		return 0, LoopStop{Code: 5, Reason: e.Message}
	}
	output := loopNormalizeStallOutput(run.Gate.Output)
	if progressed || !run.Ctx.Opts.Supervise && output != *previous {
		run.State.Unchanged = 0
	} else {
		run.State.Unchanged++
	}
	*previous = output
	if err := loopCheckTime(h, run.State); err != nil {
		return 0, err
	}
	if loopOverBudget(h, *run, run.State.Iteration) {
		return 0, LoopStop{Code: 2, Reason: "cost_cap"}
	}
	stall := loopStallDefault(*run)
	if err := loopAfterCheck(&run.State, fields, stall); err != nil {
		return 0, err
	}
	if run.Ctx.Opts.Supervise {
		if err := loopCheckpointRequired(h, &run.State, run.Ctx.LogDir, "retry"); err != nil {
			return 0, err
		}
	}
	return delay, nil
}

func loopPrepareExecution(h *Host, run *LoopRun) (*byte, error) {
	ctx := run.Ctx
	improve := run.State.Identity.IsImprove
	run.Slop = loopHeadSlopCounts(h, ctx.Root, run.Skip)
	run.Started = h.Clock.Now()
	if err := loopCheckTime(h, run.State); err != nil {
		stop := err.(LoopStop)
		return new(loopEnd(h, *run, stop.Code, stop.Reason, run.State.Iteration, false)), nil
	}
	loopVerifyRound(h, run)
	if ctx.Opts.Supervise && loopCancelled(h, *run) {
		return new(loopEnd(h, *run, 6, "cancelled", run.State.Iteration, true)), nil
	}
	if result, err := loopInitialResult(h, *run, improve); result != nil || err != nil {
		return result, err
	}
	if ctx.Opts.Supervise && run.Cap != nil && run.State.UnpricedWorker {
		return new(loopEnd(h, *run, 2, "unknown_cost", run.State.Iteration, true)), nil
	}
	if improve {
		loopRestoreCycle(h, run)
	}
	return nil, nil
}

func loopExecute(h *Host, run *LoopRun, lock *sys.File) (byte, error) {
	result, err := loopPrepareExecution(h, run)
	if result != nil || err != nil {
		return rt.Or(result, 0), err
	}
	ctx := run.Ctx
	improve := run.State.Identity.IsImprove
	raw, _ := ctx.Goal.Fields.Get("cooldown_seconds")
	cooldown, _ := rt.ParseFloat(raw)
	previous := loopNormalizeStallOutput(run.Gate.Output)
	var workspace string
	if !ctx.Opts.Supervise {
		workspace = loopWorkspaceState(h, ctx.Root, run.Own)
	}
	run.Own.Insert(".scratch/loop")
	var delay float64
	for loopHasNext(run.State) {
		loopSleep(h, run.State, delay)
		delay = 0.0
		iter := run.State.Iteration + 1
		if loopOverBudget(h, *run, iter) {
			return loopEnd(h, *run, 2, "cost_cap", iter-1, true), nil
		}
		if iter > 1 {
			loopSleep(h, run.State, cooldown)
		}
		if err := loopCheckTime(h, run.State); err != nil {
			stop := err.(LoopStop)
			return loopEnd(h, *run, stop.Code, stop.Reason, iter-1, true), nil
		}
		run.State.Iteration = iter
		attempts := run.InvocationCost.Priced + run.InvocationCost.Unpriced
		var exit *int32
		var progressed bool
		subject := rt.Try2(loopDispatchRound(h, run, lock, &workspace))
		if subject.Err == nil {
			exit, progressed = subject.Value.A, subject.Value.B
		} else {
			stop := subject.Err.(LoopStop)
			if stop.Reason == "time_window" && attempts == run.InvocationCost.Priced+run.InvocationCost.Unpriced {
				run.State.Iteration--
			}
			return loopEnd(h, *run, stop.Code, stop.Reason, run.State.Iteration, true), nil
		}
		v3, err := loopCheckRound(h, run, iter, improve)
		if err != nil {
			return 0, err
		}
		if v3 != nil {
			return *v3, nil
		}
		if rt.Equal(run.Gate.ExitCode, new(int32(0))) {
			continue
		}
		subject2 := rt.Try(loopPlanRetry(h, run, exit, progressed, &previous))
		if subject2.Err == nil {
			delay = subject2.Value
		} else {
			stop2 := subject2.Err.(LoopStop)
			return loopEnd(h, *run, stop2.Code, stop2.Reason, iter, true), nil
		}
	}
	return loopEnd(h, *run, 2, "iteration_cap", run.State.Limit, true), nil
}
