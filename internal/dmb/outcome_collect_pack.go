package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type CollectionPaths struct {
	Source  string
	Runs    string
	Stage   string
	Pack    string
	Display string
}

func outcomeCollectPaths(h *Host, root string, stage, task string, id *string) (CollectionPaths, error) {
	invalid := UsageError{Message: "expected a collection staging directory name"}
	if !strings.HasPrefix(stage, "collect-") || len(stage) == 8 {
		return CollectionPaths{}, invalid
	}
	end := len(stage)
	for i := 8; i < end; i++ {
		b := stage[i]
		if !(b >= 97 && b <= 122) && !(b >= 48 && b <= 57) && b != 95 {
			return CollectionPaths{}, invalid
		}
	}
	_, prefixValue, err := outcomeJudgeTask(task, id)
	if err != nil {
		return CollectionPaths{}, err
	}
	scratch, err := workflowInside(h, root, ".scratch")
	if err != nil {
		return CollectionPaths{}, err
	}
	v, err := workflowInside(h, root, "evals/outcome/tasks/"+task+"/project")
	if err != nil {
		return CollectionPaths{}, err
	}
	v2, err := workflowInside(h, scratch, prefixValue+"-runs")
	if err != nil {
		return CollectionPaths{}, err
	}
	v3, err := workflowInside(h, scratch, stage)
	if err != nil {
		return CollectionPaths{}, err
	}
	v4, err := workflowInside(h, scratch, prefixValue+"-review")
	if err != nil {
		return CollectionPaths{}, err
	}
	return CollectionPaths{Source: v, Runs: v2, Stage: v3, Pack: v4, Display: nativeJoin(".scratch", prefixValue+"-review")}, nil
}

func outcomeCollectArgs(h *Host, root string, args []string) (CollectionPaths, error) {
	if len(args) != 2 && len(args) != 3 {
		return CollectionPaths{}, UsageError{Message: "expected STAGE TASK [RUN_ID]"}
	}
	var id *string
	if len(args) == 3 {
		id = new(args[2])
	} else {
		id = nil
	}
	v, err := outcomeCollectPaths(h, root, args[0], args[1], id)
	if err != nil {
		return CollectionPaths{}, err
	}
	return v, nil
}

func outcomePreparePack(h *Host, paths CollectionPaths) (jsonx.Value, jsonx.Value, error) {
	path, err := workflowInside(h, paths.Runs, "key.json")
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	v, err := outcomeEventText(h, path, false)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	raw := rt.Or(v, "")
	key, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, jsonx.Value{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	oracle, ok := key.Get("oracle")
	if !ok {
		return jsonx.Value{}, jsonx.Value{}, UsageError{Message: "run has no frozen oracle; create a fresh setup"}
	}
	v3 := boardDisplay(oracle, "digest", "")
	v2, err := outcomeDigest(oracle)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	if v3 != v2 {
		return jsonx.Value{}, jsonx.Value{}, UsageError{Message: "frozen oracle digest mismatch"}
	}
	v4, _ := key.Get("seed")
	found := v4.AsInt64()
	if found == nil {
		return jsonx.Value{}, jsonx.Value{}, UsageError{Message: "missing or invalid seed"}
	}
	seed := *found
	candidates, _ := key.Get("candidates")
	if !candidates.IsObject() {
		return jsonx.Value{}, jsonx.Value{}, UsageError{Message: "invalid candidate assignments"}
	}
	assignments, err := outcomeBlind(seed, ompKeys(candidates))
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	next, err := workflowInside(h, paths.Stage, "pack")
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	if err := freezeNewDir(h, next); err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	if err := outcomeCopyTree(h, paths.Source, nativeJoin(next, "base")); err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	return key, assignments, nil
}

func outcomePrepareCollection(h *Host, root string, args []string) (jsonx.Value, error) {
	v, err := outcomeCollectArgs(h, root, args)
	if err != nil {
		return jsonx.Value{}, err
	}
	key, assignments, err := outcomePreparePack(h, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "key", B: key}, rt.Tuple2[string, jsonx.Value]{A: "assignments", B: assignments}}), nil
}

func outcomeFinalizeCollection(h *Host, root string, args []string) (string, error) {
	paths, err := outcomeCollectArgs(h, root, args)
	if err != nil {
		return "", err
	}
	v, err := workflowInside(h, paths.Stage, "pack")
	if err != nil {
		return "", err
	}
	if !wsIsDir(h, v) {
		return "", UsageError{Message: "missing staged pack"}
	}
	v2, err := outcomeJudgeFinalizeCollectionFromStdin(h, paths.Stage, paths.Display)
	if err != nil {
		return "", err
	}
	return v2, nil
}

func outcomeRestorePack(h *Host, pack, backup string, replacing bool, errorValue string) string {
	if replacing {
		if err := h.Fs.Rename(backup, pack); err != nil {
			failure := err.(sys.IoError)
			return errorValue + "; could not restore previous pack: " + gateMapError(failure.Kind) + "; retained at " + backup
		}
	}
	return errorValue
}

// Keep the old pack next to the private staging directory until both renames
// have succeeded. If restoration fails it survives staging cleanup.
func outcomeSwapPack(h *Host, paths CollectionPaths) (string, error) {
	next, err := workflowInside(h, paths.Stage, "pack")
	if err != nil {
		return "", err
	}
	staged, err := workflowInside(h, paths.Stage, "measurements.json")
	if err != nil {
		return "", err
	}
	measurements, err := workflowInside(h, paths.Runs, "measurements.json")
	if err != nil {
		return "", err
	}
	if !wsIsDir(h, next) || !fileExists(h, staged) {
		return "", UsageError{Message: "missing staged pack or measurements"}
	}
	backup := paths.Stage + ".previous"
	replacing := rt.Try(h.Fs.Lstat(paths.Pack)).Err == nil
	if replacing {
		if !wsIsDir(h, paths.Pack) || rt.Try(h.Fs.Lstat(backup)).Err == nil {
			return "", UsageError{Message: "cannot archive the previous review pack"}
		}
		if err := h.Fs.Rename(paths.Pack, backup); err != nil {
			failure := err.(sys.IoError)
			return "", UsageError{Message: gateMapError(failure.Kind)}
		}
	}
	if err := h.Fs.Rename(next, paths.Pack); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: outcomeRestorePack(h, paths.Pack, backup, replacing, gateMapError(failure.Kind))}
	}
	if err := h.Fs.Rename(staged, measurements); err != nil {
		failure := err.(sys.IoError)
		errorValue := gateMapError(failure.Kind)
		if err := h.Fs.Rename(paths.Pack, next); err != nil {
			failure2 := err.(sys.IoError)
			return "", UsageError{Message: errorValue + "; could not roll back pack: " + gateMapError(failure2.Kind)}
		}
		return "", UsageError{Message: outcomeRestorePack(h, paths.Pack, backup, replacing, errorValue)}
	}
	if replacing {
		if err := h.Fs.RemoveTree(backup); err != nil {
			failure := err.(sys.IoError)
			return "warning: published pack; could not clean " + backup + ": " + gateMapError(failure.Kind) + "\n", nil
		}
	}
	return "", nil
}

func outcomePublishPack(h *Host, paths CollectionPaths) (string, error) {
	path, err := workflowInside(h, paths.Runs, "collection-publish.lock")
	if err != nil {
		return "", err
	}
	fd, err := h.Fs.Open(path, sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "opening collection publication lock: " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.Lock(fd, sys.TryLockExclusive); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "collection publication lock unavailable: " + gateMapError(failure.Kind)}
	}
	v, err := outcomeSwapPack(h, paths)
	if err != nil {
		return "", err
	}
	return v, nil
}

func outcomePublishCollection(h *Host, root string, args []string) (string, error) {
	v, err := outcomeCollectArgs(h, root, args)
	if err != nil {
		return "", err
	}
	v2, err := outcomePublishPack(h, v)
	if err != nil {
		return "", err
	}
	return v2, nil
}
