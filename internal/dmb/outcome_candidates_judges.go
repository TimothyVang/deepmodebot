package dmb

import (
	"encoding/hex"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func evalSelection(opts EvalOptions) []string {
	args := []string{"--task", opts.Task}
	if opts.RunID != nil {
		args = append(args, "--run-id")
		args = append(args, *opts.RunID)
	}
	return args
}

func evalJudgeDirs(h *Host, runs string) ([]string, error) {
	var dirs []string
	for _, name := range []string{"judge-1", "judge-2", "judge-models.json", "judges.json"} {
		path, err := workflowInside(h, runs, name)
		if err != nil {
			return nil, err
		}
		v, _ := h.Fs.Exists(path)
		if v {
			return nil, UsageError{Message: "judge evidence already exists; use dmb verify-control outcome-judge-reparse or choose a new --run-id"}
		}
		if len(dirs) < 2 {
			dirs = append(dirs, path)
		}
	}
	return dirs, nil
}

// The publication lock spans both copies so the judges see the same generation.
// Release it before launching either judge, retaining the live-run lock.
func evalJudgePacks(h *Host, root string, opts EvalOptions, scratch, runs string) (EvalRuntime, string, []string, error) {
	source, err := workflowInside(h, scratch, evalPrefix(opts)+"-review")
	if err != nil {
		return EvalRuntime{}, "", nil, err
	}
	publication, err := evalRunLock(h, runs, "collection-publish.lock")
	if err != nil {
		return EvalRuntime{}, "", nil, err
	}
	defer func() {
		_ = h.Fs.Close(publication)
	}()
	runtimeValue, err := evalRuntime(h, opts.Models, []string{source})
	if err != nil {
		return EvalRuntime{}, "", nil, err
	}
	prompt, err := outcomeJudgePreview(h, root, evalSelection(opts))
	if err != nil {
		return EvalRuntime{}, "", nil, err
	}
	var packs []string
	for range 2 {
		bytesValue, err := h.Random.Bytes(8)
		if err != nil {
			return EvalRuntime{}, "", nil, UsageError{Message: "cannot generate judge staging name"}
		}
		dir, err := workflowInside(h, scratch, "judge-"+hex.EncodeToString(bytesValue))
		if err != nil {
			return EvalRuntime{}, "", nil, err
		}
		if err := freezeNewDir(h, dir); err != nil {
			return EvalRuntime{}, "", nil, err
		}
		pack := nativeJoin(dir, "pack")
		if err := outcomeCopyJudgePack(h, source, pack); err != nil {
			return EvalRuntime{}, "", nil, err
		}
		packs = append(packs, pack)
	}
	return runtimeValue, prompt, packs, nil
}

func evalJudges(h *Host, root string, opts EvalOptions, output *string) error {
	if opts.Preview {
		v, err := outcomeJudgePreview(h, root, evalSelection(opts))
		if err != nil {
			return err
		}
		*output += v
		return nil
	}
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
	dirs, err := evalJudgeDirs(h, runs)
	if err != nil {
		return err
	}
	runtimeValue, prompt, packs, err := evalJudgePacks(h, root, opts, scratch, runs)
	if err != nil {
		return err
	}
	models := jsonx.Encode(opts.Models)
	v, err := workflowInside(h, runs, "judge-models.json")
	if err != nil {
		return err
	}
	if err := workflowWriteNew(h, v, []byte(models)); err != nil {
		return err
	}
	var attemptsValue []EvalAttempt
	for i := range len(dirs) {
		if err := freezeNewDir(h, dirs[i]); err != nil {
			return err
		}
		meta := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "model", B: cockpitStr(opts.Models[i])}, rt.Tuple2[string, jsonx.Value]{A: "pack", B: cockpitStr(packs[i])}})
		if err := evalReplaceJSON(h, nativeJoin(dirs[i], "meta.json"), meta); err != nil {
			return err
		}
		if err := outcomeWriteRuntimeConfig(h, dirs[i], opts.Models[i]); err != nil {
			return err
		}
		paths := EvalPaths{Name: strconv.Itoa(i + 1), Directory: dirs[i], Workspace: packs[i]}
		v2, err := evalAttempt(h, runtimeValue, opts, paths, opts.Models[i], []string{}, prompt, false)
		if err != nil {
			return err
		}
		attemptsValue = append(attemptsValue, v2)
	}
	var results rt.Map[string, EvalExit]
	if err := outcomeBatch(h, runtimeValue, attemptsValue, nil, output, &results, true); err != nil {
		return err
	}
	v2, err := outcomeJudgeObservations(h, root, opts.Task, prefixValue, false)
	if err != nil {
		return err
	}
	*output += v2
	return nil
}
