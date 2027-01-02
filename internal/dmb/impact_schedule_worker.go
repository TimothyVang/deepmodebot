package dmb

import (
	"encoding/hex"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Assign before starting any grandchildren. The non-inheritable handle lives until
// worker exit, including forced exits, so the OS closes the entire job at once.
func scheduleContain(processes, memoryMib int) error {
	if sys.Target() != sys.Windows {
		return nil
	}
	job := CiVolumesCreateJob(0, 0)
	if job == 0 {
		return UsageError{Message: "cannot create experiment job"}
	}
	limits := rt.Filled[int](18, 0)
	limits[2] = 0x2208
	limits[5] = processes
	limits[15] = memoryMib * 1048576
	if CiVolumesJobLimits(job, 9, limits, 144) == 0 || CiVolumesAssignJob(job, CiVolumesCurrentProcess()) == 0 {
		CiVolumesClose(job)
		return UsageError{Message: "cannot contain experiment"}
	}
	return nil
}

func scheduleResult(h *Host, folder, name string) (jsonx.Value, error) {
	v, err := impactReadArtifact(h, folder, name)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v == nil {
		return jsonx.Value{}, UsageError{Message: "missing schedule evidence " + name}
	}
	data := *v
	v2, err := impactScheduleJSON(data)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func scheduleControls(h *Host, root string, opt ImpactPlanOptions) (jsonx.Value, error) {
	created, err := impactPlanCreate(h, root, opt)
	if err != nil {
		return jsonx.Value{}, err
	}
	status, result, err := impactExecuteControls(h, root, []string{"run", "--id", opt.ID, "--limit", strconv.Itoa(opt.Limit)}, boardDisplay(created, "manifest", ""))
	if err != nil {
		return jsonx.Value{}, err
	}
	rows := rulesRows(result, "attempted")
	if status != 0 || len(rows) != opt.Limit {
		return jsonx.Value{}, UsageError{Message: "control experiment failed to complete"}
	}
	for _, row := range rows {
		pair, err := impactSummaryArray(row, "invalid attempt")
		if err != nil {
			return jsonx.Value{}, err
		}
		if len(pair) != 2 || !ciIn([]string{"passed", "failed"}, rt.Or(pair[1].AsString(), "")) {
			return jsonx.Value{}, UsageError{Message: "control experiment failed to complete"}
		}
	}
	return result, nil
}

func scheduleExperiment(h *Host, root string, request, job jsonx.Value, allow bool) (jsonx.Value, error) {
	v2 := boardDisplay(job, "id", "")
	v, _ := job.Get("seed")
	opt := ImpactPlanOptions{ID: v2, Seed: v, Image: boardDisplay(request, "image", ""), Limit: 180}
	if boardDisplay(request, "mode", "") == "controls" {
		opt.Controls = true
		v3, err := impactLimit(request, "limit", 1)
		if err != nil {
			return jsonx.Value{}, err
		}
		opt.Limit = v3
		v4, err := scheduleControls(h, root, opt)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v4, nil
	}
	if !allow || boardDisplay(request, "mode", "") != "campaign" {
		return jsonx.Value{}, UsageError{Message: "model schedule requires explicit --allow-model-runs"}
	}
	v5, err := outcomeJudgeStrings(request, "exclude")
	if err != nil {
		return jsonx.Value{}, err
	}
	opt.Excluded = v5
	if err := scheduleModel(&opt, request); err != nil {
		return jsonx.Value{}, err
	}
	v6, err := outcomeJudgeStrings(request, "model")
	if err != nil {
		return jsonx.Value{}, err
	}
	v7, err := impactLimit(request, "family_size", 1)
	if err != nil {
		return jsonx.Value{}, err
	}
	cfg := CampaignConfig{
		Plan:    opt,
		Models:  v6,
		Family:  v7,
		Pool:    boardDisplay(request, "pool", ""),
		History: boardDisplay(request, "history", ""),
		Live:    true,
		Cycles:  1,
	}
	v8, err := campaignPlan(h, root, cfg)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v8, nil
}

func scheduleWorker(h *Host, root string, args []string) error {
	allow := len(args) == 4 && args[3] == "--allow-model-runs"
	if len(args) != 3 && !allow || !impactValidID(args[0]) || !impactValidID(args[1]) {
		return UsageError{Message: "invalid scheduled experiment"}
	}
	if err := scheduleContain(96, 6144); err != nil {
		return err
	}
	folder, data, err := impactSchedulePlan(h, root, args[0])
	if err != nil {
		return err
	}
	plan, err := impactScheduleJSON(data)
	if err != nil {
		return err
	}
	claim, err := scheduleResult(h, folder, "claimed.json")
	if err != nil {
		return err
	}
	started, err := scheduleResult(h, folder, args[1]+".started.json")
	if err != nil {
		return err
	}
	if args[2] != reviewScoreDigest(plan) || args[2] != boardDisplay(claim, "approval", "") || args[2] != boardDisplay(started, "plan", "") || hex.EncodeToString(rt.SHA256(data)) != boardDisplay(claim, "snapshot", "") || impactScheduleState(h, folder) != "claimed" {
		return UsageError{Message: "inactive or changed schedule"}
	}
	window, err := scheduleWindow(h, folder, plan)
	if err != nil {
		return err
	}
	if err := scheduleCheck(h, window); err != nil {
		return err
	}
	if _, err := impactJobIds(args[0], plan); err != nil {
		return err
	}
	for _, job := range rulesRows(plan, "jobs") {
		if boardDisplay(job, "id", "") != args[1] {
			continue
		}
		now, _, err := impactScheduleTime(h)
		if err != nil {
			return err
		}
		v, err := impactLimit(job, "due", 0)
		if err != nil {
			return err
		}
		if now < v {
			return UsageError{Message: "experiment is not due"}
		}
		if err := impactPublishMarker(h, folder, args[1]+".running.json", started, ""); err != nil {
			return err
		}
		v2, _ := plan.Get("request")
		result, err := scheduleExperiment(h, root, v2, job, allow)
		if err != nil {
			return err
		}
		if err := impactPublishMarker(h, folder, args[1]+".result.json", result, ""); err != nil {
			return err
		}
		return nil
	}
	return UsageError{Message: "unknown scheduled experiment"}
}
