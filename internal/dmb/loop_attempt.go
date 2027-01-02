package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// The body may evolve between iterations. Re-read it only after validating
// the immutable frontmatter and protected inputs for this attempt.
func loopAttemptInputs(h *Host, run LoopRun, after bool) (string, error) {
	iteration := run.State.Iteration
	goal, err := loopParseGoal(h, run.Ctx.GoalLabel)
	if err != nil {
		var reason string
		if after {
			reason = "agent changed goal frontmatter"
		} else {
			reason = "goal frontmatter is missing or corrupted"
		}
		h.Stdio.Eprintln("iteration " + strconv.Itoa(iteration) + ": " + reason + "; stopping")
		return "", LoopStop{Code: 4, Reason: "tampered_frontmatter"}
	}
	changed := goal.FrontmatterSha256 != run.Ctx.Goal.FrontmatterSha256
	if after && changed {
		h.Stdio.Eprintln("iteration " + strconv.Itoa(iteration) + ": agent changed goal frontmatter; stopping")
		return "", LoopStop{Code: 4, Reason: "tampered_frontmatter"}
	}
	protected := loopChangedKeys(run.Guard, loopProtectDigest(h, run.Ctx.Root, run.Ctx.Protect))
	if after && !(len(protected) == 0) {
		h.Stdio.Eprintln("iteration " + strconv.Itoa(iteration) + ": agent changed protected files (" + strings.Join(protected, ", ") + "); stopping")
		return "", LoopStop{Code: 4, Reason: "tampered_protected"}
	}
	configs := run.Ctx.ProtectConfigs && !(len(loopChangedKeys(run.ConfigGuard, loopGuardrailState(h, run.Ctx.Root, run.Own))) == 0)
	if after && configs {
		h.Stdio.Eprintln("iteration " + strconv.Itoa(iteration) + ": agent changed guardrail configs; stopping")
		return "", LoopStop{Code: 4, Reason: "tampered_configs"}
	}
	if changed || !(len(protected) == 0) || configs {
		h.Stdio.Eprintln("iteration " + strconv.Itoa(iteration) + ": goal frontmatter or protected files changed; stopping")
		return "", LoopStop{Code: 4, Reason: "integrity_violation"}
	}
	return goal.Body, nil
}

func loopRateDelay(backoff float64, suggested *float64) float64 {
	seconds := rt.Or(suggested, 0.0)
	if seconds >= 3600.0 || backoff >= 3600.0 {
		return 3600.0
	}
	if seconds > backoff {
		return seconds
	}
	return backoff
}

func loopAdmitWorker(h *Host, run *LoopRun, dir string) error {
	if !run.Ctx.Opts.Supervise {
		loopStateSave(h, &run.State, dir, "harness")
		return nil
	}
	if loopCancelled(h, *run) {
		return LoopStop{Code: 6, Reason: "cancelled"}
	}
	if run.Cap != nil && run.State.UnpricedWorker {
		return LoopStop{Code: 2, Reason: "unknown_cost"}
	}
	if loopOverBudget(h, *run, run.State.Iteration) {
		return LoopStop{Code: 2, Reason: "cost_cap"}
	}
	run.State.UnpricedWorker = run.Cap != nil
	if err := loopCheckpointRequired(h, &run.State, dir, "harness"); err != nil {
		return err
	}
	return nil
}

func loopAccountWorker(h *Host, run *LoopRun, log, dir string) error {
	if run.Ctx.Opts.Supervise {
		loopWorkerUsage(run, log)
	}
	if found := loopExtractCostUsdFromLog(log); found != nil {
		run.State.SpentUsd += *found
		run.InvocationCost.Reported += *found
		run.InvocationCost.Priced++
		run.State.UnpricedWorker = false
	} else {
		run.InvocationCost.Unpriced++
	}
	if run.Ctx.Opts.Supervise {
		if err := loopCheckpointRequired(h, &run.State, dir, "checking"); err != nil {
			return err
		}
	} else {
		loopStateSave(h, &run.State, dir, "checking")
	}
	return nil
}

func loopAttempt(h *Host, run *LoopRun, lock *sys.File) (*int32, error) {
	fields := rt.Clone(run.Ctx.Goal.Fields)
	v, _ := fields.Get("iteration_minutes")
	minutes, err := rt.ParseFloat(v)
	if err != nil {
		minutes = 60.0
	}
	v2, _ := fields.Get("rate_limit_retries")
	maxRetries, err := rt.ParseCount(v2)
	if err != nil {
		maxRetries = 2
	}
	v3, _ := fields.Get("rate_limit_backoff_seconds")
	backoff, err := rt.ParseFloat(v3)
	if err != nil {
		backoff = 60.0
	}
	retries := 0
	dir := run.Ctx.LogDir
	for {
		if err := loopCheckTime(h, run.State); err != nil {
			return nil, err
		}
		body, err := loopAttemptInputs(h, *run, false)
		if err != nil {
			return nil, err
		}
		current := loopCostFields(fields, run.Cap, run.State.SpentUsd)
		extra := loopHarnessArgs(run.State, fields)
		cmd, err := loopHarnessCommand(current, run.State.Identity.Harness, extra)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln(failure.Message)
			return nil, LoopStop{Code: 1, Reason: "harness_failure"}
		}
		prompt := loopPrompt(h, *run, body, false)
		if err := loopCheckTime(h, run.State); err != nil {
			return nil, err
		}
		if err := loopAdmitWorker(h, run, dir); err != nil {
			return nil, err
		}
		start := h.Clock.Now()
		exit, log, err := loopRunHarness(h, run.Ctx.Root, cmd, minutes, prompt, lock, run.Ctx.Opts.Supervise)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("iteration " + strconv.Itoa(run.State.Iteration) + ": failed to launch harness: " + failure.Message)
			return nil, LoopStop{Code: 5, Reason: "harness_failure"}
		}
		if err := loopAccountWorker(h, run, log, dir); err != nil {
			return nil, err
		}
		loopLogAttempt(h, *run, exit, log, float64(h.Clock.Now()-start)/1000000000.0)
		if _, err := loopAttemptInputs(h, *run, true); err != nil {
			return nil, err
		}
		if exit == nil || rt.Equal(exit, new(int32(0))) {
			return exit, nil
		}
		kind, suggested := loopClassifyHarnessFailure(log)
		if kind == "other" {
			return exit, nil
		}
		if kind == "rate_limit" && retries < maxRetries {
			delay := loopRateDelay(backoff, suggested)
			loopSleep(h, run.State, delay)
			retries++
			backoff = loopRateDelay(backoff*2.0, nil)
			continue
		}
		if loopUseFallback(&run.State, fields) || loopWaitForQuota(h, &run.State, dir, fields) {
			continue
		}
		return nil, LoopStop{Code: 5, Reason: kind + "_exhausted"}
	}
}
