package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func replayRuntimeMetadata(name string) bool {
	return ciIn([]string{".git", ".omp", ".scratch", ".worktrees", "node_modules"}, name)
}

func replayDiscard(mode string) (bool, error) {
	switch mode {
	case "candidate":
		return true, nil
	case "oracle":
		return false, nil
	default:
		return false, UsageError{Message: "expected candidate or oracle"}
	}
}

// Workflow bindings hash compact, sorted JSON with non-ASCII UTF-16 units escaped.
func replayFilesDigest(files rt.Map[string, string]) string {
	return replayDigest(replayMap(files))
}

func replayInventory(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) == 0 || len(args)%2 != 0 {
		return jsonx.Value{}, UsageError{Message: "expected one or more DIRECTORY candidate|oracle pairs"}
	}
	var inventories []jsonx.Value
	i := 0
	for i < len(args) {
		source, err := workflowInside(h, root, args[i])
		if err != nil {
			return jsonx.Value{}, err
		}
		v, err := replayDiscard(args[i+1])
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, err := replayCopySnapshot(h, source, nil, v)
		if err != nil {
			return jsonx.Value{}, err
		}
		inventories = append(inventories, replayMap(v2))
		i += 2
	}
	return tourRows(inventories), nil
}

func replayStage(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 3 && len(args) != 4 {
		return jsonx.Value{}, UsageError{Message: "expected SOURCE STAGE_DIRECTORY candidate|oracle [EXPECTED_DIGEST]"}
	}
	discard, err := replayDiscard(args[2])
	if err != nil {
		return jsonx.Value{}, err
	}
	source, err := workflowInside(h, root, args[0])
	if err != nil {
		return jsonx.Value{}, err
	}
	stage, err := replayStagedDirectory(h, root, args[1])
	if err != nil {
		return jsonx.Value{}, err
	}
	var expected *string
	if len(args) == 4 {
		expected = new(args[3])
	} else {
		expected = nil
	}
	v, err := replayStageSnapshot(h, source, stage, discard, expected)
	if err != nil {
		return jsonx.Value{}, err
	}
	return replayMap(v), nil
}

// The replay container reads these mounts as uid 65534, so 0700 directories would be unreadable on Linux.
func replayMountDir(h *Host, path string) error {
	if err := h.Fs.CreateDirMode(path, 493); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func replayStageSnapshot(h *Host, source, stage string, discard bool, expected *string) (rt.Map[string, string], error) {
	ok := !wsIsDir(h, source)
	if !ok {
		v, err := inside(h, stage, source)
		if err != nil {
			v = true
		}
		ok = v
	}
	ok2 := ok
	if !ok2 {
		v2, err := inside(h, source, stage)
		if err != nil {
			v2 = true
		}
		ok2 = v2
	}
	if ok2 {
		return rt.Map[string, string]{}, UsageError{Message: "expected separate replay source and staging directories"}
	}
	inventory, err := replayCopySnapshot(h, source, nil, discard)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	if expected != nil && *expected != replayFilesDigest(inventory) {
		return rt.Map[string, string]{}, UsageError{Message: "replay source bytes differ from the binding"}
	}
	if err := replayMountDir(h, stage); err != nil {
		return rt.Map[string, string]{}, err
	}
	staged, err := replayCopySnapshot(h, source, new(stage), discard)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	if staged.Len() != inventory.Len() {
		return rt.Map[string, string]{}, UsageError{Message: "replay staging changed file bytes"}
	}
	for _, key := range slices.Clone(inventory.Keys()) {
		v3, _ := staged.Get(key)
		v4, _ := inventory.Get(key)
		if v3 != v4 {
			return rt.Map[string, string]{}, UsageError{Message: "replay staging changed file bytes"}
		}
	}
	return inventory, nil
}

// Reject links and special files before filtering candidate runtime metadata.
func replayDirectoryEntry(h *Host, path string) (bool, error) {
	info, err := h.Fs.Lstat(path)
	if err != nil {
		failure := err.(sys.IoError)
		return false, UsageError{Message: gateMapError(failure.Kind)}
	}
	if info.Kind != sys.KindDir && info.Kind != sys.KindFile {
		return false, UsageError{Message: "nonregular replay input: " + path}
	}
	return info.Kind == sys.KindDir, nil
}

func replayCaptureFile(h *Host, path, name string, dest *string) (string, error) {
	captured := path
	if dest != nil {
		v, err := workflowInside(h, *dest, name)
		if err != nil {
			return "", err
		}
		captured = v
		info, err := h.Fs.Stat(path)
		if err != nil {
			failure := err.(sys.IoError)
			return "", UsageError{Message: gateMapError(failure.Kind)}
		}
		data, err := h.Fs.Read(path)
		if err != nil {
			failure := err.(sys.IoError)
			return "", UsageError{Message: gateMapError(failure.Kind)}
		}
		var mode uint16
		if info.Mode&73 != 0 {
			mode = 493
		} else {
			mode = 420
		}
		if err := rvBlobWrite(h, captured, mode, data); err != nil {
			return "", err
		}
	}
	sha := boardDigest(h, captured)
	if len(sha) != 64 {
		return "", UsageError{Message: "cannot read replay input: " + captured}
	}
	return sha, nil
}

func replayCopySnapshot(h *Host, source string, dest *string, discard bool) (rt.Map[string, string], error) {
	ok := !wsIsDir(h, source)
	if !ok {
		v, err := replayDirectoryEntry(h, source)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		ok = !v
	}
	if ok {
		return rt.Map[string, string]{}, UsageError{Message: "invalid inventory directory: " + source}
	}
	if dest != nil {
		v2, err := replayDirectoryEntry(h, *dest)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		if !v2 {
			return rt.Map[string, string]{}, UsageError{Message: "invalid inventory directory: " + *dest}
		}
	}
	pending := []string{""}
	var files rt.Map[string, string]
	for !(len(pending) == 0) {
		prefixValue, ok2 := rt.Pop(&pending)
		if !ok2 {
			break
		}
		directory, err := workflowInside(h, source, prefixValue)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		v3, err := freezeEntries(h, directory)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		for _, entry := range v3 {
			dir, err := replayDirectoryEntry(h, nativeJoin(directory, entry.Name))
			if err != nil {
				return rt.Map[string, string]{}, err
			}
			if discard && replayRuntimeMetadata(entry.Name) {
				continue
			}
			var name string
			if prefixValue == "" {
				name = entry.Name
			} else {
				name = prefixValue + "/" + entry.Name
			}
			path, err := workflowInside(h, source, name)
			if err != nil {
				return rt.Map[string, string]{}, err
			}
			if dir {
				if err := replayCopyFile(h, dest, name); err != nil {
					return rt.Map[string, string]{}, err
				}
				pending = append(pending, name)
				continue
			}
			sha, err := replayCaptureFile(h, path, name, dest)
			if err != nil {
				return rt.Map[string, string]{}, err
			}
			files.Insert(name, sha)
		}
	}
	return files, nil
}

func replayCopyFile(h *Host, dest *string, name string) error {
	if dest != nil {
		v4, err := workflowInside(h, *dest, name)
		if err != nil {
			return err
		}
		if err := replayMountDir(h, v4); err != nil {
			return err
		}
	}
	return nil
}

func replayValidateMountTree(h *Host, root string, staged bool) error {
	v, err := replayDirectoryEntry(h, root)
	if err != nil {
		return err
	}
	if !v {
		return UsageError{Message: "invalid inventory directory: " + root}
	}
	pending := []string{root}
	for !(len(pending) == 0) {
		dir, ok := rt.Pop(&pending)
		if !ok {
			break
		}
		v2, err := freezeEntries(h, dir)
		if err != nil {
			return err
		}
		for _, entry := range v2 {
			path := nativeJoin(dir, entry.Name)
			directory, err := replayDirectoryEntry(h, path)
			if err != nil {
				return err
			}
			if staged && replayRuntimeMetadata(entry.Name) {
				return UsageError{Message: "runtime metadata in staged replay input: " + path}
			}
			if directory {
				pending = append(pending, path)
			}
		}
	}
	return nil
}

func replayStagedDirectory(h *Host, root, value string) (string, error) {
	prefixValue := ".scratch/tmp/replay-"
	suffix := "/candidate"
	bad := UsageError{Message: "expected a replay staging directory"}
	if !strings.HasPrefix(value, prefixValue) || !strings.HasSuffix(value, suffix) || len(value) <= len(prefixValue)+len(suffix) {
		return "", bad
	}
	end := len(value) - len(suffix)
	for i := len(prefixValue); i < end; i++ {
		if !rewardWord(value[i]) {
			return "", bad
		}
	}
	v, err := workflowInside(h, root, value)
	if err != nil {
		return "", err
	}
	return v, nil
}

func replayRestoreSpecs(h *Host, project string, specs rt.Map[string, string]) error {
	names := slices.Clone(specs.Keys())
	rt.Sort(names)
	var targets []string
	for _, name := range names {
		if name == "" || strings.Contains(name, ":") {
			return UsageError{Message: "unsafe frozen spec path: " + name}
		}
		for _, part := range rt.Split(name, "/") {
			if part == "" || part == "." || part == ".." || part == ".acceptance" || replayRuntimeMetadata(part) {
				return UsageError{Message: "unsafe frozen spec path: " + name}
			}
		}
		v, err := workflowInside(h, project, name)
		if err != nil {
			return err
		}
		targets = append(targets, v)
	}
	for i := range len(targets) {
		path := targets[i]
		parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
		if err != nil {
			return UsageError{Message: "missing frozen spec parent"}
		}
		if err := h.Fs.MakeDirAll(parent); err != nil {
			failure := err.(sys.IoError)
			return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		}
		v, _ := specs.Get(names[i])
		if err := boardReplace(h, path, workflowLocalText(v), 420); err != nil {
			failure := err.(sys.IoError)
			return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		}
	}
	return nil
}
