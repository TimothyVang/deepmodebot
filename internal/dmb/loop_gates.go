package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type LoopGate struct {
	ExitCode        *int32
	Stage           string
	Output          string
	ManifestSummary *jsonx.Value
}

func loopInvalid(reason string) LoopGate {
	return LoopGate{ExitCode: new(int32(4)), Stage: "invalid_feedback", Output: reason}
}

func loopNewRuleViolations(findings []rt.Tuple4[string, int, string, string], baseline rt.Map[string, int], stage, policy string) *LoopGate {
	var seen rt.Map[string, int]
	var added []string
	for _, item := range findings {
		key := loopSlopKey(item.A, item.C)
		v, _ := seen.Get(key)
		count := v + 1
		seen.Insert(key, count)
		v2, _ := baseline.Get(key)
		if count > v2 {
			added = append(added, item.A+":"+strconv.Itoa(item.B)+": ["+item.C+"] "+item.D)
		}
	}
	if len(added) == 0 {
		return nil
	}
	return new(LoopGate{ExitCode: new(int32(1)), Stage: stage, Output: "[" + policy + " gate failed]\n" + strings.Join(added, "\n") + "\n"})
}

func loopPolicyFailure(h *Host, ctx LoopContext, skip rt.Set[string], slop, reward rt.Map[string, int]) *LoopGate {
	if ctx.ForbidSlop {
		found := loopScanRepoSlopNative(h, ctx.Root, skip)
		if found2 := loopNewRuleViolations(found, slop, "slop_guard", "forbid_slop"); found2 != nil {
			return new(*found2)
		}
	}
	if ctx.ForbidRewardHacks {
		return loopNewRuleViolations(loopScanRepoRewardNative(h, ctx.Root, skip), reward, "reward_guard", "forbid_reward_hacks")
	}
	return nil
}

func loopSimFailure(h *Host, root string) *LoopGate {
	report := simCheck(h, root, nil, false, nil)
	counts := gateCounts(report.Findings)
	if !report.Enforced || counts.P0 == 0 && counts.P1 == 0 {
		return nil
	}
	var msg strings.Builder
	msg.WriteString("[sim_guard failed]\n")
	for _, f := range report.Findings {
		msg.WriteString("  [" + f.Severity + "] " + f.Rule + ": " + f.Message + "\n")
	}
	return new(LoopGate{ExitCode: new(int32(1)), Stage: "sim_guard", Output: msg.String()})
}

func loopCheckHoldouts(h *Host, root string) *LoopGate {
	var report jsonx.Value
	subject := rt.Try(loopRunHoldouts(h, root))
	if subject.Err == nil {
		report = subject.Value
	} else {
		e := subject.Err.(DbError)
		return new(LoopGate{Stage: "tampered_holdout", ExitCode: new(int32(4)), Output: "[private holdout error] " + e.Message + "\n"})
	}
	if mcpBool(report, "ok") {
		return nil
	}
	return new(LoopGate{
		Stage:    "holdout",
		ExitCode: new(int32(1)),
		Output:   "[private holdout gate failed]\n" + prettyJSON(orderedJSON(report)) + "\n",
	})
}

func loopCommandGate(h *Host, ctx LoopContext, cmd string, minutes float64, stage string) LoopGate {
	subject := rt.Try2(loopFeedbackCheck(h, cmd, ctx.Root, ctx.Protect, minutes))
	if subject.Err == nil {
		code, out := subject.Value.A, subject.Value.B
		return LoopGate{ExitCode: code, Stage: stage, Output: out}
	}
	e := subject.Err.(DbError)
	return loopInvalid(e.Message)
}

func loopManifestGate(h *Host, ctx LoopContext, data jsonx.Value, minutes float64) LoopGate {
	code, output, summary := loopEvaluateManifest(h, data, ctx.Root, ctx.Protect, minutes, ctx.ActiveSprint)
	gate := LoopGate{ExitCode: code, Stage: "manifest", Output: output, ManifestSummary: new(summary)}
	if mcpBool(summary, "invalid_feedback") {
		gate.Stage = "invalid_feedback"
		gate.ExitCode = new(int32(4))
	} else if mcpBool(summary, "sme_gate_blocked") {
		gate.Stage = "sme_gate"
		gate.ExitCode = new(int32(6))
	} else if !mcpBool(summary, "ready") && boardRenderScore(summary, "total") > 0 && boardRenderScore(summary, "passed") == boardRenderScore(summary, "total") {
		gate.Stage = "inventory_gate"
		gate.ExitCode = new(int32(6))
	}
	return gate
}

func loopEvaluateGates(h *Host, ctx LoopContext, skip rt.Set[string], slop, reward rt.Map[string, int], holdouts bool) LoopGate {
	if found := loopSimFailure(h, ctx.Root); found != nil {
		return *found
	}
	fields := ctx.Goal.Fields
	check, _ := fields.Get("check")
	if result := rt.Try2(loopFeedbackCommand(check)); result.Err != nil {
		e := result.Err.(DbError)
		return loopInvalid(e.Message)
	}
	v, _ := fields.Get("fast_check")
	fast := rt.Trim(v)
	if !(fast == "") {
		v2, _ := fields.Get("fast_check_minutes")
		fastM, err := rt.ParseFloat(v2)
		if err != nil {
			fastM = 5.0
		}
		gate := loopCommandGate(h, ctx, fast, fastM, "fast_check")
		if !rt.Equal(gate.ExitCode, new(int32(0))) {
			return gate
		}
	}
	if found2 := loopPolicyFailure(h, ctx, skip, slop, reward); found2 != nil {
		return *found2
	}
	v3, _ := fields.Get("check_minutes")
	minutes, err := rt.ParseFloat(v3)
	if err != nil {
		minutes = 15.0
	}
	var summary *jsonx.Value
	if ctx.ManifestData != nil {
		gate2 := loopManifestGate(h, ctx, *ctx.ManifestData, minutes)
		if !rt.Equal(gate2.ExitCode, new(int32(0))) {
			return gate2
		}
		summary = gate2.ManifestSummary
	}
	gate3 := loopCommandGate(h, ctx, check, minutes, "check")
	gate3.ManifestSummary = summary
	if !rt.Equal(gate3.ExitCode, new(int32(0))) {
		return gate3
	}
	if holdouts {
		if found3 := loopCheckHoldouts(h, ctx.Root); found3 != nil {
			failed := *found3
			failed.ManifestSummary = summary
			return failed
		}
	}
	if summary != nil && !mcpBool(*summary, "scope_complete") {
		gate3.Stage = "sprint_checkpoint"
		gate3.ExitCode = new(int32(6))
		gate3.Output += ("\nGoal incomplete; deferred slices: " + strings.Join(visualStrings(*summary, "deferred_slices"), ", ") + "\n")
		return gate3
	}
	gate3.Stage = "passed"
	return loopVerifyDelivery(h, gate3, ctx.Root, fields)
}

func loopCheck(h *Host, ctx LoopContext) (byte, string) {
	skip := loopSkip(ctx)
	slop := loopHeadSlopCounts(h, ctx.Root, skip)
	start := h.Clock.Now()
	gate := loopEvaluateGates(h, ctx, skip, slop, rt.Map[string, int]{}, true)
	var status byte
	if gate.ExitCode == nil {
		status = 5
	} else if gate.ExitCode != nil && *gate.ExitCode == 0 {
		status = 0
	} else {
		status = byte(max(1, min(255, *gate.ExitCode)))
	}
	if !ctx.Opts.AsJSON {
		return status, gate.Output
	}
	seconds := float64(h.Clock.Now()-start) / 1000000000.0
	v2 := rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(status == 0)}
	v, err := jsonx.Parse(jsonx.Encode(gate.ExitCode))
	if err != nil {
		v = jsonx.Value{}
	}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "exit_code", B: v}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "stage", B: cockpitStr(gate.Stage)}
	v3, err := jsonx.Parse(jsonx.Encode(seconds))
	if err != nil {
		v3 = jsonx.Value{}
	}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "verification_seconds", B: v3}
	found := gate.ManifestSummary
	if found == nil {
		found = new(jsonx.Value{})
	}
	payload := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v4, v5, v6, rt.Tuple2[string, jsonx.Value]{A: "manifest", B: *found}, rt.Tuple2[string, jsonx.Value]{A: "output", B: cockpitStr(gate.Output)}})
	return status, prettyJSON(orderedJSON(payload)) + "\n"
}
