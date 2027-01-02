package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func evalReadJSON(h *Host, path string) (jsonx.Value, error) {
	v, err := outcomeEventText(h, path, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	text := rt.Or(v, "")
	v2, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: path + ": " + guardJSONError(text, bad)}
	}
	return v2, nil
}

func evalReplaceJSON(h *Host, path string, value jsonx.Value) error {
	text := workflowLocalText(prettyJSON(orderedJSON(value)) + "\n")
	if err := h.Fs.WriteAtomic(path, []byte(text)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func evalRunLock(h *Host, dir, name string) (*sys.File, error) {
	path, err := workflowInside(h, dir, name)
	if err != nil {
		return nil, err
	}
	lock, err := h.Fs.Open(path, sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "opening evaluator run lock: " + gateMapError(failure.Kind)}
	}
	if err := h.Fs.Lock(lock, sys.TryLockExclusive); err != nil {
		failure := err.(sys.IoError)
		_ = h.Fs.Close(lock)
		return nil, UsageError{Message: "evaluator run lock unavailable: " + gateMapError(failure.Kind)}
	}
	return lock, nil
}

type EvalCandidate struct {
	Number int
	Paths  EvalPaths
	Skills []string
	Prompt string
}

func evalPreparedCandidates(h *Host, scratch string, runs, prefixValue string, key jsonx.Value) ([]EvalCandidate, error) {
	entries, _ := key.Get("candidates")
	names := ompKeys(entries)
	if len(names) == 0 {
		return nil, UsageError{Message: "missing candidate assignments; run outcome setup first"}
	}
	var candidates []EvalCandidate
	for _, name := range names {
		n, _ := rt.ParseCount(name)
		if n == 0 || strconv.Itoa(n) != name {
			return nil, UsageError{Message: "invalid candidate number: " + name}
		}
		directory, err := workflowInside(h, runs, name)
		if err != nil {
			return nil, err
		}
		for _, artifact := range []string{"events.jsonl", "stderr.txt", "command.json", "sessions"} {
			v, err := workflowInside(h, directory, artifact)
			if err != nil {
				return nil, err
			}
			v2, _ := h.Fs.Exists(v)
			if v2 {
				return nil, UsageError{Message: "candidate outputs already exist; choose a new --run-id instead of overwriting evidence"}
			}
		}
		workspace, err := workflowInside(h, scratch, prefixValue+"-"+name)
		if err != nil {
			return nil, err
		}
		info, _ := entries.Get(name)
		found := hookString(info, "folder")
		if found == nil {
			return nil, UsageError{Message: "candidate is missing its folder"}
		}
		recorded := *found
		if !sameWorkspace(recorded, workspace) || !wsIsDir(h, workspace) {
			return nil, UsageError{Message: "candidate " + name + " does not match its prepared workspace"}
		}
		v, err := workflowInside(h, directory, "prompt.txt")
		if err != nil {
			return nil, err
		}
		v2, err := outcomeEventText(h, v, false)
		if err != nil {
			return nil, err
		}
		raw := rt.Or(v2, "")
		prompt := rt.Replace(rt.Replace(raw, "\r\n", "\n"), "\r", "\n")
		v3, _ := info.Get("skills")
		encoded := v3.Encode()
		skills, err := jsonx.Decode[[]string](encoded)
		if err != nil {
			bad := err.(jsonx.Bad)
			return nil, UsageError{Message: "candidate " + name + " skills: " + guardJSONError(encoded, bad)}
		}
		paths := EvalPaths{Name: name, Directory: directory, Workspace: workspace}
		candidates = append(candidates, EvalCandidate{Number: n, Paths: paths, Skills: skills, Prompt: prompt})
	}
	slices.SortStableFunc(candidates, func(a EvalCandidate, b EvalCandidate) int {
		if a.Number < b.Number {
			return -1
		}
		if a.Number > b.Number {
			return 1
		}
		return 0
	})
	return candidates, nil
}

func evalExitFields(value jsonx.Value, result EvalExit) jsonx.Value {
	v, err := jsonx.Parse(strconv.FormatInt(result.Code, 10))
	if err != nil {
		v = jsonx.Value{}
	}
	updated := tourPut(value, "exit", v)
	return tourPut(updated, "wall_seconds", cockpitNum(result.Seconds))
}

func evalSaveJudge(h *Host, directory string, result EvalExit) error {
	path, err := workflowInside(h, directory, "meta.json")
	if err != nil {
		return err
	}
	v, err := evalReadJSON(h, path)
	if err != nil {
		return err
	}
	if err := evalReplaceJSON(h, path, evalExitFields(v, result)); err != nil {
		return err
	}
	return nil
}

func evalSaveCandidates(h *Host, path string, key jsonx.Value, results rt.Map[string, EvalExit]) error {
	runtimeValue, _ := key.Get("runtime")
	v, _ := key.Get("candidates")
	candidates := decisionFields(v)
	for _, name := range slices.Clone(results.Keys()) {
		row, _ := candidates.Get(name)
		if !row.IsObject() {
			return UsageError{Message: "invalid candidate row"}
		}
		result, ok4 := results.Get(name)
		if !ok4 {
			return UsageError{Message: "missing candidate result"}
		}
		updated := evalExitFields(row, result)
		for _, field := range []string{"model", "max_cost", "max_time"} {
			v2, _ := runtimeValue.Get(field)
			updated = tourPut(updated, field, v2)
		}
		candidates.Insert(name, updated)
	}
	if err := evalReplaceJSON(h, path, tourPut(key, "candidates", rulesObj(candidates))); err != nil {
		return err
	}
	return nil
}

func evalCandidates(h *Host, root string, opts EvalOptions, output *string) error {
	prefixValue := evalPrefix(opts)
	scratch, err := workflowInside(h, root, ".scratch")
	if err != nil {
		return err
	}
	runs, err := workflowInside(h, scratch, prefixValue+"-runs")
	if err != nil {
		return err
	}
	lock, err := evalRunLock(h, runs, "live-run.lock")
	if err != nil {
		return err
	}
	defer func() {
		_ = h.Fs.Close(lock)
	}()
	keyPath, err := workflowInside(h, runs, "key.json")
	if err != nil {
		return err
	}
	key, err := evalReadJSON(h, keyPath)
	if err != nil {
		return err
	}
	candidates, err := evalPreparedCandidates(h, scratch, runs, prefixValue, key)
	if err != nil {
		return err
	}
	var workspaces []string
	for _, candidate := range candidates {
		workspaces = append(workspaces, candidate.Paths.Workspace)
	}
	runtimeValue, err := evalRuntime(h, opts.Models, workspaces)
	if err != nil {
		return err
	}
	model := opts.Models[0]
	version, err := evalVersion(h, runtimeValue, root)
	if err != nil {
		return err
	}
	ids, _ := runtimeValue.Credentials.GetClone(model)
	fields := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "model", B: cockpitStr(model)}, rt.Tuple2[string, jsonx.Value]{A: "max_cost", B: outcomeJudgeReal(opts.MaxCost)}, rt.Tuple2[string, jsonx.Value]{A: "max_time", B: cockpitStr(opts.MaxTime)}, rt.Tuple2[string, jsonx.Value]{A: "omp", B: cockpitStr(version)}, rt.Tuple2[string, jsonx.Value]{A: "oauth_credential_ids", B: modelList(ids)}})
	updated := tourPut(key, "runtime", fields)
	var attemptsValue []EvalAttempt
	for _, candidate2 := range candidates {
		attempt, err := evalAttempt(h, runtimeValue, opts, candidate2.Paths, model, candidate2.Skills, outcomeTrim(candidate2.Prompt), false)
		if err != nil {
			return err
		}
		if err := outcomeWriteRuntimeConfig(h, attempt.Directory, model); err != nil {
			return err
		}
		command := workflowLocalText(prettyJSON(jsonx.Encode(attempt.Argv)) + "\n")
		v, err := workflowInside(h, attempt.Directory, "command.json")
		if err != nil {
			return err
		}
		if err := workflowWriteNew(h, v, []byte(command)); err != nil {
			return err
		}
		attemptsValue = append(attemptsValue, attempt)
	}
	if err := evalReplaceJSON(h, keyPath, updated); err != nil {
		return err
	}
	var results rt.Map[string, EvalExit]
	// Preserve finished attempts even if the batch stops before the remaining jobs exit.
	batch := rt.TryUnit(outcomeBatch(h, runtimeValue, attemptsValue, nil, output, &results, false))
	saved := rt.TryUnit(evalSaveCandidates(h, keyPath, updated, results))
	if batch.Err != nil {
		errorValue := batch.Err.(UsageError)
		return errorValue
	}
	if saved.Err != nil {
		errorValue2 := saved.Err.(UsageError)
		return errorValue2
	}
	return nil
}
