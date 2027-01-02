package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func impactNativeAction(args []string) bool {
	if args[0] == "failures" {
		_, i := impactFailureOption(args, 1, "--store")
		op, _ := rt.At(args, i)
		return ciIn([]string{"ingest", "ingest-artifact", "register-runner", "confirm", "replay", "link-escape", "export"}, op)
	}
	if args[0] == "contracts" || args[0] == "fuzz" {
		return true
	}
	if args[0] == "recovery" {
		return true
	}
	if args[0] == "scheduler" {
		v2 := []string{"prepare", "run"}
		v, _ := rt.At(args, 1)
		return ciIn(v2, v)
	}
	if args[0] == "transfer" {
		return true
	}
	if args[0] == "strategy" {
		v4 := []string{"rank", "shadow", "dispatch"}
		v3, _ := rt.At(args, 1)
		return ciIn(v4, v3)
	}
	if args[0] == "campaign" {
		return true
	}
	if args[0] == "skills" {
		v6 := []string{"inspect", "preview"}
		v5, _ := rt.At(args, 1)
		return ciIn(v6, v5)
	}
	return ciIn([]string{"holdout", "plan", "report", "effort", "dashboard", "preflight", "run"}, args[0])
}

func impactTask(frozen ImpactFrozen, id string) (jsonx.Value, error) {
	found := hookString(frozen.Cases, id)
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "unknown task " + id}
	}
	raw := *found
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid task " + id}
	}
	return v, nil
}

func impactMaterialize(h *Host, folder string, task jsonx.Value, reference bool) error {
	v, _ := task.Get("files")
	inputs := decisionFields(v)
	if reference {
		v2, _ := task.Get("reference")
		changes := decisionFields(v2)
		for _, key := range changes.Keys() {
			v3, _ := changes.Get(key)
			inputs.Insert(key, v3)
		}
	}
	project := nativeJoin(folder, "project")
	if err := freezeNewDir(h, project); err != nil {
		return err
	}
	for _, key := range inputs.Keys() {
		path, err := workflowInside(h, project, key)
		if err != nil {
			return err
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
		if err != nil {
			return UsageError{Message: "invalid project path"}
		}
		if err := f2pMkdir(h, parent); err != nil {
			return err
		}
		v3, _ := inputs.Get(key)
		found := v3.AsString()
		if found == nil {
			return UsageError{Message: "expected text for " + key}
		}
		text := *found
		if err := workflowWriteNew(h, path, []byte(text)); err != nil {
			return err
		}
	}
	return nil
}

func impactOracle(h *Host, folder string, task jsonx.Value) error {
	oracle := nativeJoin(folder, "oracle")
	if err := freezeNewDir(h, oracle); err != nil {
		return err
	}
	if err := workflowWriteNew(h, nativeJoin(oracle, "check.mjs"), []byte(boardDisplay(task, "oracle", ""))); err != nil {
		return err
	}
	return nil
}

func impactElapsed(h *Host, start int) jsonx.Value {
	return outcomeJudgeReal(float64(h.Clock.Now()-start) / 1000000000.0)
}

func impactControlGrade(h *Host, root, relative string, task jsonx.Value, image string, reference bool) (jsonx.Value, OutcomeTap, error) {
	folder, err := impactEvidenceDirectory(h, root, relative)
	if err != nil {
		return jsonx.Value{}, OutcomeTap{}, err
	}
	if err := impactMaterialize(h, folder, task, reference); err != nil {
		return jsonx.Value{}, OutcomeTap{}, err
	}
	v, v2, err := impactGradeProject(h, root, relative, task, image)
	if err != nil {
		return jsonx.Value{}, OutcomeTap{}, err
	}
	return v, v2, nil
}

func impactGradeProject(h *Host, root, relative string, task jsonx.Value, image string) (jsonx.Value, OutcomeTap, error) {
	folder, err := impactEvidenceDirectory(h, root, relative)
	if err != nil {
		return jsonx.Value{}, OutcomeTap{}, err
	}
	if err := impactOracle(h, folder, task); err != nil {
		return jsonx.Value{}, OutcomeTap{}, err
	}
	start := h.Clock.Now()
	result, err := replayIsolated(h, root, []string{relative + "/project", relative + "/oracle", image, "60"})
	if err != nil {
		return jsonx.Value{}, OutcomeTap{}, err
	}
	if mcpBool(result, "timed_out") {
		return jsonx.Value{}, OutcomeTap{}, UsageError{Message: "isolated execution timed out"}
	}
	tap, err := replayCompleted(result)
	if err != nil {
		return jsonx.Value{}, OutcomeTap{}, err
	}
	if err := workflowWriteNew(h, nativeJoin(folder, "verification.tap"), []byte(tap.Stdout)); err != nil {
		return jsonx.Value{}, OutcomeTap{}, err
	}
	grade := impactVerify(boardDisplay(task, "oracle", ""), tap)
	return tourPut(grade, "verification_seconds", impactElapsed(h, start)), tap, nil
}

func impactBlocked(message string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("blocked")}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(message)}})
}

func impactTrial(h *Host, root string, frozen ImpactFrozen, job, task jsonx.Value, image string, snapshots rt.Map[string, OutcomeSkills]) (jsonx.Value, error) {
	arm := boardDisplay(job, "arm", "")
	relative := frozen.Relative + "/" + boardDisplay(job, "attempt", "")
	if snapshots.Len() == 0 {
		grade, _, err := impactControlGrade(h, root, relative, task, image, arm == "candidate")
		if err != nil {
			return jsonx.Value{}, err
		}
		return tourPut(tourPut(grade, "exit", cockpitNum(0)), "contaminated", jsonx.Bool(false)), nil
	}
	found := snapshots.Lookup(arm)
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "missing snapshot for " + arm}
	}
	settings, _ := frozen.Plan.Get("settings")
	folder, err := impactEvidenceDirectory(h, root, relative)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := impactMaterialize(h, folder, task, false); err != nil {
		return jsonx.Value{}, err
	}
	var retired string
	if arm == "candidate" {
		retired = rt.Or(hookString(settings, "retire_skill"), "")
	} else {
		retired = ""
	}
	var compressed string
	if arm == "candidate" {
		compressed = rt.Or(hookString(settings, "compress_skill"), "")
	} else {
		compressed = ""
	}
	input, err := impactAgentInput(h, nativeJoin(folder, "project"), *found, settings, boardDisplay(task, "prompt", ""), retired, compressed)
	if err != nil {
		return jsonx.Value{}, err
	}
	result, err := impactLaunchAttempt(h, root, relative, input)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := settings.Get("confidence_protocol")
	if !rt.Equal(v.AsInt64(), new(int64(1))) {
		result = tourPut(result, "confidence", jsonx.Value{})
	}
	v2, v3 := result.Get("status")
	if rt.TryOK(v2, v3, rt.NotFound{}).Err == nil {
		return result, nil
	}
	grade, _, err := impactGradeProject(h, root, relative, task, image)
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, key := range ompKeys(grade) {
		v4, _ := grade.Get(key)
		result = tourPut(result, key, v4)
	}
	return result, nil
}

func impactRecordAttempt(h *Host, root string, frozen ImpactFrozen, job jsonx.Value, image string, snapshots rt.Map[string, OutcomeSkills]) (string, error) {
	id := boardDisplay(job, "attempt", "")
	task, err := impactTask(frozen, boardDisplay(job, "task", ""))
	if err != nil {
		return "", err
	}
	folder := nativeJoin(frozen.Folder, id)
	if err := freezeNewDir(h, folder); err != nil {
		return "", err
	}
	start := h.Clock.Now()
	_, now, err := impactScheduleTime(h)
	if err != nil {
		return "", err
	}
	record := tourPut(tourPut(job, "manifest", cockpitStr(frozen.Digest)), "started", outcomeJudgeReal(now))
	if err := impactPublishMarker(h, folder, "started.json", record, ""); err != nil {
		return "", err
	}
	var result jsonx.Value
	subject := rt.Try(impactTrial(h, root, frozen, job, task, image, snapshots))
	if subject.Err == nil {
		result = subject.Value
	} else if subject.Err != nil {
		if failure, ok := subject.Err.(UsageError); ok {
			result = impactBlocked(failure.Message)
		}
	}
	fields := decisionFields(record)
	for _, key := range ompKeys(result) {
		v, _ := result.Get(key)
		fields.Insert(key, v)
	}
	_, ended, err := impactScheduleTime(h)
	if err != nil {
		return "", err
	}
	fields.Insert("wall_seconds", impactElapsed(h, start))
	fields.Insert("ended", outcomeJudgeReal(ended))
	if err := impactPublishMarker(h, folder, "result.json", rulesObj(fields), ""); err != nil {
		return "", err
	}
	return boardDisplay(result, "status", ""), nil
}

func impactRunTrials(h *Host, root string, frozen ImpactFrozen, image string, limit int, snapshots rt.Map[string, OutcomeSkills]) (int32, jsonx.Value, error) {
	var attempted []jsonx.Value
	var code int32
	for _, job := range rulesRows(frozen.Plan, "assignments") {
		id := boardDisplay(job, "attempt", "")
		path := nativeJoin(frozen.Folder, id)
		if rt.Try(h.Fs.Lstat(path)).Err == nil {
			continue
		}
		status, err := impactRecordAttempt(h, root, frozen, job, image, snapshots)
		if err != nil {
			return 0, jsonx.Value{}, err
		}
		attempted = append(attempted, tourRows([]jsonx.Value{cockpitStr(id), cockpitStr(status)}))
		if status == "blocked" || status == "model_drift" {
			code = 2
			break
		}
		if len(attempted) == limit {
			break
		}
	}
	v, _ := frozen.Plan.Get("settings")
	return code, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "mode", B: cockpitStr(boardDisplay(v, "mode", ""))}, rt.Tuple2[string, jsonx.Value]{A: "attempted", B: tourRows(attempted)}}), nil
}

func impactExecuteControls(h *Host, root string, args []string, expectedPin string) (int32, jsonx.Value, error) {
	opt, err := impactPlanOptions(args)
	if err != nil {
		return 0, jsonx.Value{}, err
	}
	if args[0] == "plan" {
		v, err := impactPlanCreate(h, root, opt)
		if err != nil {
			return 0, jsonx.Value{}, err
		}
		return 0, v, nil
	}
	frozen, err := impactFrozen(h, root, opt.ID)
	if err != nil {
		return 0, jsonx.Value{}, err
	}
	settings, _ := frozen.Plan.Get("settings")
	if !(expectedPin == "") && expectedPin != frozen.Digest {
		return 0, jsonx.Value{}, UsageError{Message: "changed campaign plan"}
	}
	image := boardDisplay(settings, "image", "")
	if args[0] == "preflight" {
		v2, err := impactPreflight(h, root, frozen, image)
		if err != nil {
			return 0, jsonx.Value{}, err
		}
		return 0, v2, nil
	}
	mode := boardDisplay(settings, "mode", "")
	var snapshots rt.Map[string, OutcomeSkills]
	if mode == "agent" {
		if !slices.Contains(args, "--allow-model-runs") {
			return 0, jsonx.Value{}, UsageError{Message: "live runs require --allow-model-runs"}
		}
		if _, err := impactPreflight(h, root, frozen, image); err != nil {
			return 0, jsonx.Value{}, err
		}
		v3, err := impactAgentSnapshots(h, root, settings)
		if err != nil {
			return 0, jsonx.Value{}, err
		}
		snapshots = v3
	} else if mode != "controls" {
		return 0, jsonx.Value{}, UsageError{Message: "invalid impact plan mode"}
	}
	v3, v4, err := impactRunTrials(h, root, frozen, image, opt.Limit, snapshots)
	if err != nil {
		return 0, jsonx.Value{}, err
	}
	return v3, v4, nil
}

func impactControlsCLI(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		var flags string
		subject := args[0]
		switch subject {
		case "plan":
			flags = " (--controls | --model MODEL --baseline REF --candidate REF --max-cost COST --max-time TIME [--retire-skill NAME | --compress-skill NAME]) [--image IMAGE] [--corpus FILE] [--exclude FILE] [--seed SEED]"
		case "run":
			flags = " [--limit 1..180] [--allow-model-runs]"
		default:
			flags = ""
		}
		return 0, "impact " + args[0] + " --id ID" + flags + "\n", "", slices.Clone(cmd)
	}
	status, result, err := impactExecuteControls(h, root, args, "")
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "impact " + args[0] + ": " + failure.Message + "\n", slices.Clone(cmd)
	}
	return status, prettyJSON(result.Encode()) + "\n", "", slices.Clone(cmd)
}
