package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func loopManifestDigest(data jsonx.Value) string {
	return hex.EncodeToString(rt.SHA256([]byte(orderedJSON(data))))
}

func loopNextSprintCommand(goal string, sprint *int64, improve bool, scope jsonx.Value) string {
	prev := rt.Or(sprint, 1)
	v, _ := scope.Get("next_sprint")
	found := v.AsInt64()
	if found == nil {
		found = new(min(prev, 9223372036854775806) + 1)
	}
	next := *found
	return loopRunCommand(goal, new(next), improve)
}

func loopRunCommand(goal string, sprint *int64, improve bool) string {
	var action string
	if improve {
		action = "improve"
	} else {
		action = "run"
	}
	command := "dmb loop " + action + " " + goal
	if sprint != nil {
		return command + " --sprint " + strconv.FormatInt(*sprint, 10)
	}
	return command
}

func loopGuidance(state string, action, command string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr(state)}, rt.Tuple2[string, jsonx.Value]{A: "next_action", B: cockpitStr(action)}, rt.Tuple2[string, jsonx.Value]{A: "resume_command", B: cockpitStr(command)}})
}

func loopUnstarted(goal, command string, delivery bool) jsonx.Value {
	var state string
	if delivery {
		state = "not_started_delivery_goal"
	} else {
		state = "not_started"
	}
	return loopGuidance(state, "Run `dmb loop check "+goal+"` for preflight, then launch `"+command+"`.", command)
}

func loopRecordedSprint(summary jsonx.Value) *int64 {
	value, _ := summary.Get("active_sprint")
	if evalInteger(value) && value.AsInt64() != nil {
		return value.AsInt64()
	}
	v, _ := summary.Get("scope")
	nested, _ := v.Get("active_sprint")
	if evalInteger(nested) {
		return nested.AsInt64()
	}
	return nil
}

func loopSummaryStage(summary jsonx.Value) string {
	stage := boardDisplay(summary, "stage", "")
	if stage == "delivery" {
		subject := boardDisplay(summary, "exit_reason", "")
		switch subject {
		case "quota_exhausted", "harness_failure", "harness_timeout", "rate_limit_exhausted":
			return "harness"
		default:
		}
	}
	return stage
}

func loopClassifyStatus(code int64, stage string, deferred bool, trail, cmd string) jsonx.Value {
	if code == 4 {
		return loopGuidance("integrity_violation", "Protected file or goal frontmatter changed; restore protected paths and recheck `"+cmd+"`.", cmd)
	}
	if (code == 0 || stage == "sprint_checkpoint") && deferred {
		return loopGuidance("sprint_complete_deferred_remaining", "Active sprint passed; review deferred slices and advance with `"+cmd+"`.", cmd)
	}
	if code == 0 {
		return loopGuidance("complete", "Goal predicate met; re-verify anytime with `"+cmd+"`.", cmd)
	}
	if stage == "delivery" {
		return loopGuidance("delivery_pending", "Local checks pass; push verified head, pass PR review + 3-seat panel + CI, merge, and recheck `"+cmd+"`.", cmd)
	}
	if code == 6 {
		return loopGuidance("paused_checkpoint", "Checkpoint pause reached; inspect `"+trail+"` and resume with `"+cmd+"`.", cmd)
	}
	if code == 2 || code == 3 {
		return loopGuidance("stalled_or_capped", "Loop stopped on cap or stall; inspect `"+trail+"`, record a pivot, then rerun `"+cmd+"`.", cmd)
	}
	return loopGuidance("incomplete", "Inspect `"+trail+"` and last check output, then rerun `"+cmd+"`.", cmd)
}

func loopScopeGuidance(scope jsonx.Value, stage string, code int64, run string, deferred bool) *jsonx.Value {
	if stage != "inventory_gate" && code != 0 {
		return nil
	}
	if stage == "inventory_gate" || !(len(rulesRows(scope, "blocked_inventory")) == 0) || !(len(rulesRows(scope, "pending_inventory")) == 0) {
		return new(loopGuidance("incomplete_inventory", "Resolve blocked and pending inventory, link each requirement to a checked slice, then run `"+run+"`.", run))
	}
	if scope.IsObject() && !deferred && !mcpBool(scope, "scope_complete") {
		return new(loopGuidance("incomplete", "Scope has not been verified; run `"+run+"`.", run))
	}
	return nil
}

func loopBuildStatusGuidance(goal, trail string, summary *jsonx.Value, scope jsonx.Value, improve, delivery bool, sprint *int64) jsonx.Value {
	found := summary
	if found == nil {
		found = new(jsonx.Value{})
	}
	supervised := mcpBool(*found, "supervised")
	var run string
	if supervised {
		found2 := summary
		if found2 == nil {
			found2 = new(jsonx.Value{})
		}
		run = boardDisplay(*found2, "resume_command", "")
	} else {
		run = loopRunCommand(goal, sprint, improve)
	}
	if mcpBool(scope, "sme_gate_blocked") {
		return loopGuidance("paused_sme_gate", "Clear sme_gate via sme-review, then run `"+run+"`.", run)
	}
	if summary == nil {
		return loopUnstarted(goal, run, delivery)
	}
	var sum jsonx.Value = *summary
	recorded := loopRecordedSprint(sum)
	if sprint != nil && recorded != nil && !rt.Equal(sprint, recorded) {
		return loopUnstarted(goal, run, delivery)
	}
	var active *int64
	if sprint != nil {
		active = sprint
	} else {
		active = recorded
	}
	exit, _ := sum.Get("exit_code")
	var code int64
	if evalInteger(exit) {
		code = rt.Or(exit.AsInt64(), -1)
	} else {
		code = -1
	}
	stage := loopSummaryStage(sum)
	var current jsonx.Value
	if scope.IsObject() {
		current = scope
	} else {
		v, _ := sum.Get("scope")
		current = v
	}
	deferred := !(len(rulesRows(current, "deferred_slices")) == 0)
	if found2 := loopScopeGuidance(current, stage, code, run, deferred); found2 != nil {
		return *found2
	}
	command := loopStatusCommand(goal, active, improve, current, code, stage, deferred, supervised, run)
	return loopClassifyStatus(code, stage, deferred, trail, command)
}

func loopStatusCommand(goal string, active *int64, improve bool, current jsonx.Value, code int64, stage string, deferred, supervised bool, run string) string {
	var command string
	if (code == 0 || stage == "sprint_checkpoint") && deferred {
		command = loopNextSprintCommand(goal, active, improve, current)
	} else if code == 4 || code == 0 || stage == "delivery" {
		command = "dmb loop check " + goal + " --json"
	} else if supervised {
		command = run
	} else {
		command = loopRunCommand(goal, active, improve)
	}
	return command
}

func loopStatusText(payload jsonx.Value) string {
	guidance, _ := payload.Get("guidance")
	lines := []string{"goal status: " + boardDisplay(payload, "goal", ""), "  state: " + boardDisplay(guidance, "state", "unknown")}
	last, _ := payload.Get("latest_summary")
	if last.IsObject() {
		v, ok3 := last.Get("exit_code")
		if !ok3 {
			v = cockpitStr("?")
		}
		code := simJSON(v)
		lines = append(lines, "  last run: exit_code="+code+" reason="+boardDisplay(last, "exit_reason", "?")+" stage="+boardDisplay(last, "stage", "?"))
	} else {
		lines = append(lines, "  no runs recorded yet")
	}
	d, _ := payload.Get("delivery")
	if d.IsObject() {
		lines = append(lines, "  delivery: "+boardDisplay(d, "repo", "")+":"+boardDisplay(d, "head", "")+" -> "+boardDisplay(d, "base", "")+" ("+boardDisplay(d, "workflow", "")+")")
	}
	lines = append(lines, "  next: "+boardDisplay(guidance, "next_action", ""))
	lines = append(lines, "  resume: "+boardDisplay(payload, "resume_command", ""))
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

func loopLatestSummary(h *Host, logDir string) *jsonx.Value {
	raw, err := h.Fs.ReadText(nativeJoin(logDir, "latest-summary.json"))
	if err != nil {
		return nil
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		return nil
	}
	return new(v)
}

func loopMatchesGoal(ctx LoopContext, last jsonx.Value) bool {
	if ctx.ManifestData != nil {
		return boardDisplay(last, "frontmatter_sha256", "") == ctx.Goal.FrontmatterSha256 && boardDisplay(last, "manifest_sha256", "") == loopManifestDigest(*ctx.ManifestData)
	}
	v, _ := last.Get("scope")
	return !v.IsObject() && !(last.Lookup("manifest_sha256") != nil)
}

func loopStatusScope(ctx LoopContext, summary *jsonx.Value) jsonx.Value {
	if ctx.ManifestData == nil {
		return jsonx.Value{}
	}
	var data jsonx.Value = *ctx.ManifestData
	found := summary
	if found == nil {
		found = new(jsonx.Value{})
	}
	var last jsonx.Value = *found
	recorded := loopRecordedSprint(last)
	var sprint *int64
	if ctx.ActiveSprint != nil {
		sprint = ctx.ActiveSprint
	} else {
		sprint = recorded
	}
	source := ctx.SprintSource
	if source == nil && recorded != nil {
		source = new("latest_summary")
	}
	var prior *jsonx.Value
	if summary != nil && rt.Equal(recorded, sprint) {
		v, _ := last.Get("scope")
		prior = new(v)
	}
	return loopBuildScopeSummary(ctx.ManifestRel, data, sprint, prior, source)
}

func loopStatus(h *Host, ctx LoopContext) string {
	history := loopLatestSummary(h, ctx.LogDir)
	var summary *jsonx.Value
	found := history
	if found == nil {
		found = new(jsonx.Value{})
	}
	if loopMatchesGoal(ctx, *found) {
		summary = history
	} else {
		summary = nil
	}
	scope := loopStatusScope(ctx, summary)
	var checkpoint jsonx.Value = jsonx.Value{}
	if found2 := loopLoadImproveCheckpoint(h, ctx.LogDir); found2 != nil {
		checkpoint = loopCheckpointSummary(*found2)
	}
	delivery := loopDeliveryStatus(ctx.Goal.Fields)
	var run jsonx.Value = jsonx.Value{}
	var guidance jsonx.Value
	if found3 := loopStateLoad(h, ctx.LogDir); found3 != nil {
		run = loopStateJSON(*found3)
		guidance = loopStateGuidance(*found3, "dmb loop status "+ctx.GoalRel, goalActive(h, ctx.LogDir))
	} else {
		guidance = loopBuildStatusGuidance(ctx.GoalRel, ctx.TrailRel, summary, scope, checkpoint.IsObject(), delivery.IsObject(), ctx.ActiveSprint)
	}
	resume := boardDisplay(guidance, "resume_command", "")
	v, _ := ctx.Goal.Fields.Get("goal")
	v2 := rt.Tuple2[string, jsonx.Value]{A: "goal", B: cockpitStr(v)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "goal_file", B: cockpitStr(ctx.GoalRel)}
	found4 := history
	if found4 == nil {
		found4 = new(jsonx.Value{})
	}
	payload := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, rt.Tuple2[string, jsonx.Value]{A: "latest_summary", B: *found4}, rt.Tuple2[string, jsonx.Value]{A: "run_state", B: run}, rt.Tuple2[string, jsonx.Value]{A: "scope", B: scope}, rt.Tuple2[string, jsonx.Value]{A: "delivery", B: delivery}, rt.Tuple2[string, jsonx.Value]{A: "improve_checkpoint", B: checkpoint}, rt.Tuple2[string, jsonx.Value]{A: "guidance", B: guidance}, rt.Tuple2[string, jsonx.Value]{A: "resume_command", B: cockpitStr(resume)}, rt.Tuple2[string, jsonx.Value]{A: "trail", B: cockpitStr(ctx.TrailRel)}})
	if ctx.Opts.AsJSON {
		return prettyJSON(simJSON(payload)) + "\n"
	}
	return loopStatusText(payload)
}
