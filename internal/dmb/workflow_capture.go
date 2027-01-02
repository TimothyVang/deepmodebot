package dmb

import (
	"math"
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type WfPrepared struct {
	Scenario       string                 `json:"scenario,required"`
	ScenarioDigest string                 `json:"scenario_digest,required"`
	SkillDigest    string                 `json:"skill_digest,required"`
	Prompts        []WfcFile              `json:"prompts,required"`
	InitialFiles   rt.Map[string, string] `json:"initial_files,required"`
}

type WfCaptureInputs struct {
	Project  string
	Phase    string
	Relative string
	Meta     WfPrepared
	Prompt   jsonx.Value
	Request  []byte
	Snapshot jsonx.Value
}

func wfPriorSnapshot(h *Host, folder string, meta WfPrepared, phase int) (jsonx.Value, error) {
	if phase == 1 {
		return wfSnapshotJSON(meta.InitialFiles), nil
	}
	path, err := workflowInside(h, folder, "phase-"+strconv.Itoa(phase-1)+"/capture.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := wfLoad(h, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	raw := v.Encode()
	prev, err := jsonx.Decode[WfInventoryCapture](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: path + ": " + guardJSONError(raw, bad)}
	}
	if _, _, err := wfInventoryRef(prev.Stdout); err != nil {
		return jsonx.Value{}, err
	}
	if prev.Status != "completed" || prev.ExitCode != 0 {
		return jsonx.Value{}, UsageError{Message: "prior phase did not complete successfully"}
	}
	return prev.Snapshot, nil
}

func wfCheckedInputs(h *Host, root string, spec WfPhaseRequest) (WfCaptureInputs, error) {
	if !wfValidID(spec.ID) {
		return WfCaptureInputs{}, UsageError{Message: "run ID must be a lowercase slug of at most 64 characters"}
	}
	rel := ".scratch/workflows/" + spec.ID
	folder, err := workflowInside(h, root, rel)
	if err != nil {
		return WfCaptureInputs{}, err
	}
	path, err := workflowInside(h, folder, "run.json")
	if err != nil {
		return WfCaptureInputs{}, err
	}
	v, err := wfLoad(h, path)
	if err != nil {
		return WfCaptureInputs{}, err
	}
	raw := v.Encode()
	meta, err := jsonx.Decode[WfPrepared](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return WfCaptureInputs{}, UsageError{Message: path + ": " + guardJSONError(raw, bad)}
	}
	suite, err := wfSuite(h, nativeJoin(root, "evals/workflows"))
	if err != nil {
		return WfCaptureInputs{}, err
	}
	scenario, ok := suite.Get(meta.Scenario)
	if !ok {
		return WfCaptureInputs{}, UsageError{Message: "unknown prepared scenario"}
	}
	if wfDigest(scenario) != meta.ScenarioDigest {
		return WfCaptureInputs{}, UsageError{Message: "scenario changed since prepare; create a fresh run"}
	}
	project, err := workflowInside(h, folder, "project")
	if err != nil {
		return WfCaptureInputs{}, err
	}
	v2, err := workflowInside(h, project, ".omp/skills")
	if err != nil {
		return WfCaptureInputs{}, err
	}
	skills, err := wfSnapshot(h, v2, nil)
	if err != nil {
		return WfCaptureInputs{}, err
	}
	if wfDigest(wfSnapshotJSON(skills)) != meta.SkillDigest {
		return WfCaptureInputs{}, UsageError{Message: "installed skills changed since prepare"}
	}
	if spec.Phase < 1 || spec.Phase > len(rulesRows(scenario, "prompts")) {
		return WfCaptureInputs{}, UsageError{Message: "invalid phase"}
	}
	name := "phase-" + strconv.Itoa(spec.Phase)
	phase, err := workflowInside(h, folder, name)
	if err != nil {
		return WfCaptureInputs{}, err
	}
	v3, _ := h.Fs.Exists(phase)
	if v3 {
		return WfCaptureInputs{}, UsageError{Message: "phase already attempted; never overwrite failed attempts"}
	}
	v4, err := wfSnapshot(h, project, nil)
	if err != nil {
		return WfCaptureInputs{}, err
	}
	snapshotValue := wfSnapshotJSON(v4)
	v5, err := wfPriorSnapshot(h, folder, meta, spec.Phase)
	if err != nil {
		return WfCaptureInputs{}, err
	}
	if !evalJSONEqual(snapshotValue, v5) {
		return WfCaptureInputs{}, UsageError{Message: "candidate input changed since prepare or preceding phase capture"}
	}
	if spec.Model == "" || !slices.Contains(spec.Argv, spec.Model) {
		return WfCaptureInputs{}, UsageError{Message: "supply an explicit approved model as a command argument and matching --model label"}
	}
	link, ok2 := rt.At(meta.Prompts, spec.Phase-1)
	if !ok2 {
		return WfCaptureInputs{}, UsageError{Message: "missing phase prompt"}
	}
	prompt := wfcFile(link.Path, link.Sha256)
	request, err := wfEvidence(h, root, prompt, true)
	if err != nil {
		return WfCaptureInputs{}, err
	}
	return WfCaptureInputs{
		Project:  project,
		Phase:    phase,
		Relative: rel + "/" + name,
		Meta:     meta,
		Prompt:   prompt,
		Request:  request,
		Snapshot: snapshotValue,
	}, nil
}

func wfCaptureLog(h *Host, input WfCaptureInputs, name string) (jsonx.Value, error) {
	file, err := workflowInside(h, input.Phase, name)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := h.Fs.Exists(file)
	if !v {
		if err := workflowWriteNew(h, file, []byte("")); err != nil {
			return jsonx.Value{}, err
		}
	}
	v2, err := wfFileHash(h, file)
	if err != nil {
		return jsonx.Value{}, err
	}
	return wfcFile(input.Relative+"/"+name, v2), nil
}

type WfExecution struct {
	Status string
	Code   jsonx.Value
	Error  *string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *WfExecution) SetDefaults() {
	v.Code = jsonx.Value{}
}

func wfExecute(h *Host, input WfCaptureInputs, spec WfPhaseRequest) WfExecution {
	code, err := wfRunPhase(h, input.Project, input.Phase, input.Request, spec)
	if err != nil {
		failure := err.(UsageError)
		return WfExecution{Status: "launch-error", Error: new(failure.Message), Code: jsonx.Value{}}
	}
	if code == nil {
		return WfExecution{
			Status: "timeout",
			Error:  new("process exceeded " + strconv.Itoa(spec.Timeout) + " seconds; inspect any descendant processes before retrying"),
			Code:   jsonx.Value{},
		}
	}
	var v string
	if *code == 0 {
		v = "completed"
	} else {
		v = "failed"
	}
	v2, err := jsonx.Parse(strconv.Itoa(int(*code)))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return WfExecution{Status: v, Code: v2}
}

func wfCaptureArtifacts(h *Host, input WfCaptureInputs) (rt.Map[string, string], error) {
	folder, err := workflowInside(h, input.Phase, "artifacts")
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	v, err := wfSnapshot(h, input.Project, new(folder))
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	return v, nil
}

func workflowCapture(h *Host, root string, args []string) (bool, jsonx.Value, error) {
	spec, err := wfCaptureArgs(args)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	input, err := wfCheckedInputs(h, root, spec)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	if err := freezeNewDir(h, input.Phase); err != nil {
		return false, jsonx.Value{}, err
	}
	started := rt.Replace(liveStamp(h), "Z", "+00:00")
	timer := h.Clock.Now()
	run := wfExecute(h, input, spec)
	artifacts, err := wfCaptureArtifacts(h, input)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			if run.Status == "completed" {
				run.Status = "capture-error"
			}
			if run.Error != nil {
				run.Error = new(*run.Error + "; artifact capture: " + failure.Message)
			} else {
				run.Error = new(failure.Message)
			}
			artifacts = rt.Map[string, string]{}
		}
	}
	wall := math.Round(float64(h.Clock.Now()-timer)/1000000.0) / 1000.0
	var errorValue jsonx.Value
	if run.Error != nil {
		errorValue = cockpitStr(*run.Error)
	} else {
		errorValue = jsonx.Value{}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "phase", B: cockpitNum(spec.Phase)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "scenario", B: cockpitStr(input.Meta.Scenario)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "scenario_digest", B: cockpitStr(input.Meta.ScenarioDigest)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "model", B: cockpitStr(spec.Model)}
	v, err := jsonx.Parse(jsonx.Encode(spec.Argv))
	if err != nil {
		v = jsonx.Value{}
	}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "command", B: v}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "started_at", B: cockpitStr(started)}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "wall_seconds", B: outcomeJudgeReal(wall)}
	v10 := rt.Tuple2[string, jsonx.Value]{A: "exit_code", B: run.Code}
	v11 := rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(run.Status)}
	v12 := rt.Tuple2[string, jsonx.Value]{A: "error", B: errorValue}
	v13 := rt.Tuple2[string, jsonx.Value]{A: "prompt", B: input.Prompt}
	v6, err := wfCaptureLog(h, input, "stdout.txt")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	v15 := rt.Tuple2[string, jsonx.Value]{A: "stdout", B: v6}
	v14, err := wfCaptureLog(h, input, "stderr.txt")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	record := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, v7, v8, v9, v10, v11, v12, v13, v15, rt.Tuple2[string, jsonx.Value]{A: "stderr", B: v14}, rt.Tuple2[string, jsonx.Value]{A: "input_snapshot", B: input.Snapshot}, rt.Tuple2[string, jsonx.Value]{A: "snapshot", B: wfSnapshotJSON(artifacts)}})
	v16, err := workflowInside(h, input.Phase, "capture.json")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	if err := wfWriteRecord(h, v16, record); err != nil {
		return false, jsonx.Value{}, err
	}
	return run.Status == "completed", record, nil
}
