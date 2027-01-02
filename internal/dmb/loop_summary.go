package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func loopSummaryResume(goal string, identity GoalIdentity, gate LoopGate, code byte) string {
	found := gate.ManifestSummary
	if found == nil {
		found = new(jsonx.Value{})
	}
	var scope jsonx.Value = *found
	if code == 6 && gate.Stage == "sprint_checkpoint" {
		return loopNextSprintCommand(goal, identity.ActiveSprint, identity.IsImprove, scope)
	}
	if code == 0 || code == 4 || gate.Stage == "delivery" {
		return "dmb loop check " + goal + " --json"
	}
	return loopRunCommand(goal, identity.ActiveSprint, identity.IsImprove)
}

func loopInvocationCost(cost LoopCost) jsonx.Value {
	var amount jsonx.Value = jsonx.Value{}
	if cost.Priced > 0 {
		v, err := jsonx.Parse(jsonx.Encode(cost.Reported))
		if err != nil {
			v = jsonx.Value{}
		}
		amount = v
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "priced_attempts", B: cockpitNum(cost.Priced)}, rt.Tuple2[string, jsonx.Value]{A: "unpriced_attempts", B: cockpitNum(cost.Unpriced)}, rt.Tuple2[string, jsonx.Value]{A: "reported_usd", B: amount}})
}

func loopRunResumeCommand(run LoopRun, identity GoalIdentity, code byte) string {
	if run.Ctx.Opts.Supervise && code != 0 {
		return "dmb loop " + loopShlexJoin(run.State.Args)
	}
	return loopSummaryResume(run.Ctx.GoalRel, identity, run.Gate, code)
}

func loopSummaryData(h *Host, run LoopRun, code byte, reason string, iters int, includeImprove bool) jsonx.Value {
	ctx := run.Ctx
	identity := run.State.Identity
	identity.ActiveSprint = ctx.ActiveSprint
	resume := loopRunResumeCommand(run, identity, code)
	elapsed := float64(h.Clock.Now()-run.Started) / 1000000000.0
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("run_id", cockpitStr(run.State.RunID))
	if ctx.Opts.Supervise {
		fields.Insert("supervised", jsonx.Bool(true))
		fields.Insert("strategy", cockpitNum(run.Strategy))
		fields.Insert("generation", cockpitNum(run.Learning.Generation))
	}
	v, _ := ctx.Goal.Fields.Get("goal")
	fields.Insert("goal", cockpitStr(v))
	fields.Insert("goal_file", cockpitStr(ctx.GoalRel))
	fields.Insert("harness", cockpitStr(identity.Harness))
	fields.Insert("iterations_run", cockpitNum(iters))
	fields.Insert("exit_code", cockpitNum(int(code)))
	fields.Insert("exit_reason", cockpitStr(reason))
	if run.Gate.ExitCode != nil {
		v2, err := jsonx.Parse(strconv.Itoa(int(*run.Gate.ExitCode)))
		if err != nil {
			v2 = jsonx.Value{}
		}
		fields.Insert("check_exit", v2)
	} else {
		fields.Insert("check_exit", cockpitStr("timeout"))
	}
	fields.Insert("stage", cockpitStr(run.Gate.Stage))
	v2, err := jsonx.Parse(jsonx.Encode(ctx.ActiveSprint))
	if err != nil {
		v2 = jsonx.Value{}
	}
	fields.Insert("active_sprint", v2)
	found := run.Gate.ManifestSummary
	if found == nil {
		found = new(jsonx.Value{})
	}
	fields.Insert("scope", *found)
	if ctx.ManifestData != nil {
		fields.Insert("manifest_sha256", cockpitStr(loopManifestDigest(*ctx.ManifestData)))
		fields.Insert("frontmatter_sha256", cockpitStr(ctx.Goal.FrontmatterSha256))
	}
	fields.Insert("resume_command", cockpitStr(resume))
	v3, err := jsonx.Parse(jsonx.Encode(elapsed))
	if err != nil {
		v3 = jsonx.Value{}
	}
	fields.Insert("elapsed_seconds", v3)
	v4, err := jsonx.Parse(jsonx.Encode(run.InitialSeconds))
	if err != nil {
		v4 = jsonx.Value{}
	}
	fields.Insert("initial_verification_seconds", v4)
	v5, err := jsonx.Parse(jsonx.Encode(run.VerificationSeconds))
	if err != nil {
		v5 = jsonx.Value{}
	}
	fields.Insert("verification_seconds", v5)
	fields.Insert("verification_rounds", cockpitNum(run.Rounds))
	fields.Insert("invocation_cost", loopInvocationCost(run.InvocationCost))
	v6, err := jsonx.Parse(jsonx.Encode(run.State.SpentUsd))
	if err != nil {
		v6 = jsonx.Value{}
	}
	fields.Insert("spent_usd", v6)
	v7, err := jsonx.Parse(jsonx.Encode(run.Cap))
	if err != nil {
		v7 = jsonx.Value{}
	}
	fields.Insert("max_cost_usd", v7)
	if ms := run.State.DeadlineMS; ms != nil {
		fields.Insert("deadline_ms", jsonx.Number(strconv.FormatInt(*ms, 10)))
	}
	if includeImprove {
		fields.Insert("improve", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "cycle", B: cockpitNum(run.Imp.Cycle)}, rt.Tuple2[string, jsonx.Value]{A: "cycles_target", B: cockpitNum(run.Cycles)}, rt.Tuple2[string, jsonx.Value]{A: "stages_completed", B: modelList(run.Imp.StagesDone)}, rt.Tuple2[string, jsonx.Value]{A: "initial_findings", B: cockpitNum(run.Imp.InitialFindings)}, rt.Tuple2[string, jsonx.Value]{A: "changed_files", B: modelList(run.Imp.Changed)}}))
	}
	return rulesObj(fields)
}

func loopLogDirectory(h *Host, root string, dir, id string) (string, error) {
	if !boardSafeID(id) || strings.Contains(id, ".") {
		return "", DbError{Message: "invalid loop run ID"}
	}
	v, err := boardContained(h, root, dir)
	if err != nil {
		return "", err
	}
	return v, nil
}

func loopSaveSummary(h *Host, run LoopRun, data jsonx.Value) error {
	id := run.State.RunID
	dir, err := loopLogDirectory(h, run.Ctx.Root, run.Ctx.LogDir, id)
	if err != nil {
		return err
	}
	text := prettyJSON(simJSON(data)) + "\n"
	if err := boardAtomic(h, dir, id+"-summary.json", text); err != nil {
		return err
	}
	if err := boardAtomic(h, dir, "latest-summary.json", text); err != nil {
		return err
	}
	loopStateClear(h, dir)
	return nil
}

func loopWriteSummary(h *Host, run LoopRun, code byte, reason string, iters int, includeImprove bool) {
	if err := loopSaveSummary(h, run, loopSummaryData(h, run, code, reason, iters, includeImprove)); err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("warning: cannot save loop summary: " + failure.Message)
		}
	}
}

func loopSaveAttempt(h *Host, dir string, state GoalProgress, log, row string) error {
	if err := boardAtomic(h, dir, state.RunID+"-iteration-"+strconv.Itoa(state.Iteration)+".log", log); err != nil {
		return err
	}
	path, err := boardContained(h, dir, "trail.tsv")
	if err != nil {
		return err
	}
	prior, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case rt.Malformed:
			return DbError{Message: "invalid UTF-8 in trail.tsv"}
		case sys.IoError:
			if failure.Kind == sys.NotFound {
				return nil
			}
			return DbError{Message: "read trail.tsv: " + gateMapError(failure.Kind)}
		default:
			panic("unreachable")
		}
	}
	if err := boardAtomic(h, dir, path, prior+row); err != nil {
		return err
	}
	return nil
}

func loopLogAttempt(h *Host, run LoopRun, exit *int32, log string, elapsed float64) {
	s := run.State
	dir, err := loopLogDirectory(h, run.Ctx.Root, run.Ctx.LogDir, s.RunID)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("warning: cannot log loop attempt: " + failure.Message)
		return
	}
	var result string
	if exit != nil {
		result = strconv.Itoa(int(*exit))
	} else {
		result = "timeout"
	}
	seconds := int64(math.Round(elapsed))
	row := cqIso(h) + "\t" + s.RunID + "\t" + strconv.Itoa(s.Iteration) + "\t" + s.Identity.Harness + "\t" + result + "\t-\t" + strconv.FormatInt(seconds, 10) + "\tharness\n"
	if err := loopSaveAttempt(h, dir, s, log, row); err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("warning: cannot log loop attempt: " + failure.Message)
		}
	}
}
