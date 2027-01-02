package dmb

import (
	"encoding/hex"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func outcomeCollectReads(calls []jsonx.Value) ([]string, error) {
	var paths rt.Map[string, bool]
	for _, call := range calls {
		if boardDisplay(call, "name", "") != "read" {
			continue
		}
		args, _ := call.Get("args")
		if !args.IsObject() {
			return nil, UsageError{Message: "read event must have an arguments object"}
		}
		v, _ := args.Get("path")
		paths.Insert(outcomeDisplayScalar(v), true)
	}
	files := slices.Clone(paths.Keys())
	rt.Sort(files)
	return files, nil
}

type CollectionCandidate struct {
	Root    string
	Task    string
	Base    string
	Attempt string
	Repo    string
	Label   string
}

func outcomeCollectGrade(h *Host, candidate CollectionCandidate, info, oracle jsonx.Value) (jsonx.Value, error) {
	found := hookString(info, "folder")
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "candidate is missing its folder"}
	}
	folder := *found
	variant, ok := info.Get("variant")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "candidate is missing its variant"}
	}
	trace, transcript, err := outcomeCollectionTrace(h, candidate.Attempt, folder, candidate.Task)
	if err != nil {
		return jsonx.Value{}, err
	}
	files, err := outcomeCollectReads(trace.Calls)
	if err != nil {
		return jsonx.Value{}, err
	}
	var skills []string
	v, v2 := info.Get("skills")
	if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
		v3, err := outcomeJudgeStrings(info, "skills")
		if err != nil {
			return jsonx.Value{}, err
		}
		skills = v3
	}
	request := GradeAndStage{SuppliedSkills: skills, Oracle: oracle, Transcript: transcript}
	paths := GradePaths{Root: candidate.Root, Candidate: folder, Base: candidate.Base, Destination: candidate.Repo}
	result, err := outcomeGradeAndStage(h, paths, request)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !result.IsObject() {
		return jsonx.Value{}, UsageError{Message: "invalid grade output"}
	}
	fields := decisionFields(result)
	code, _ := info.Get("exit")
	finished := (rt.Equal(code.AsFloat(), new(float64(0.0))) || rt.Equal(code.AsBool(), new(false))) && !(trace.Reply == "")
	fields.Insert("label", cockpitStr(candidate.Label))
	fields.Insert("variant", variant)
	v4, _ := info.Get("ref")
	fields.Insert("ref", v4)
	fields.Insert("cost", outcomeJudgeReal(trace.Cost))
	fields.Insert("models", outcomeModelList(trace.Models))
	v5, _ := info.Get("model")
	fields.Insert("requested_model", v5)
	fields.Insert("exit", code)
	v6, _ := info.Get("wall_seconds")
	fields.Insert("wall_seconds", v6)
	fields.Insert("tool_calls", cockpitNum(len(trace.Calls)))
	fields.Insert("process_finished", jsonx.Bool(finished))
	fields.Insert("outside_paths", modelList(outcomeOutsidePaths(h, trace.Calls, folder)))
	fields.Insert("files_read", modelList(files))
	return rulesObj(fields), nil
}

func outcomeCollectPack(h *Host, root, task string, paths CollectionPaths) (string, string, error) {
	key, assignments, err := outcomePreparePack(h, paths)
	if err != nil {
		return "", "", err
	}
	pack := nativeJoin(paths.Stage, "pack")
	base := nativeJoin(pack, "base")
	candidates, _ := key.Get("candidates")
	oracle, _ := key.Get("oracle")
	var rows []rt.Tuple2[string, jsonx.Value]
	v, err := outcomeJudgePairs(assignments, false)
	if err != nil {
		return "", "", err
	}
	for _, item := range v {
		found := item.B.AsString()
		if found == nil {
			return "", "", UsageError{Message: "invalid candidate label"}
		}
		label := *found
		v2, err := workflowInside(h, paths.Runs, item.A)
		if err != nil {
			return "", "", err
		}
		v3, err := workflowInside(h, pack, label+"/repo")
		if err != nil {
			return "", "", err
		}
		candidate := CollectionCandidate{Root: root, Task: task, Base: base, Attempt: v2, Repo: v3, Label: label}
		v4, _ := candidates.Get(item.A)
		measurement, err := outcomeCollectGrade(h, candidate, v4, oracle)
		if err != nil {
			return "", "", err
		}
		rows = append(rows, rt.Tuple2[string, jsonx.Value]{A: item.A, B: measurement})
	}
	output, err := outcomeJudgeFinalizeCollection(h, paths.Stage, paths.Display, rows)
	if err != nil {
		return "", "", err
	}
	warning, err := outcomePublishPack(h, paths)
	if err != nil {
		return "", "", err
	}
	return output, warning, nil
}

func outcomeCollectCommand(h *Host, root string, args []string) (string, string, error) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		return "Usage: dmb verify-control outcome-collect [--task TASK] [--run-id ID]\n", "", nil
	}
	task := "billsplit"
	var id *string
	i := 0
	for i < len(args) {
		flag := args[i]
		if i+1 == len(args) {
			return "", "", UsageError{Message: "missing value for " + flag}
		}
		switch flag {
		case "--task":
			task = args[i+1]
		case "--run-id":
			id = new(args[i+1])
		default:
			return "", "", UsageError{Message: "unexpected collection option: " + flag}
		}
		i += 2
	}
	bytesValue, err := h.Random.Bytes(12)
	if err != nil {
		return "", "", UsageError{Message: "cannot generate collection staging name"}
	}
	stage := "collect-" + hex.EncodeToString(bytesValue)
	paths, err := outcomeCollectPaths(h, root, stage, task, id)
	if err != nil {
		return "", "", err
	}
	if err := freezeNewDir(h, paths.Stage); err != nil {
		return "", "", err
	}
	output, warning, err := outcomeCollectPack(h, root, task, paths)
	if err != nil {
		failure := err.(UsageError)
		if err := h.Fs.RemoveTree(paths.Stage); err != nil {
			failure2 := err.(sys.IoError)
			return "", "", UsageError{Message: failure.Message + "; could not clean " + paths.Stage + ": " + gateMapError(failure2.Kind)}
		}
		return "", "", UsageError{Message: failure.Message}
	}
	if err := h.Fs.RemoveTree(paths.Stage); err != nil {
		failure := err.(sys.IoError)
		return output, warning + "warning: could not clean " + paths.Stage + ": " + gateMapError(failure.Kind) + "\n", nil
	}
	return output, warning, nil
}
