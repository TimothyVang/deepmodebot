package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wfNewMapping(name string, id, path string) (jsonx.Value, error) {
	skill := strings.HasSuffix(path, "/SKILL.md")
	parts := rt.Split(path, "/")
	var stem string
	if skill {
		stem = parts[len(parts)-2]
	} else {
		stem = parts[len(parts)-1]
	}
	if !skill && len(stem) > 3 && strings.HasSuffix(stem, ".md") {
		stem = stem[:len(stem)-3]
	}
	if stem == "" {
		return jsonx.Value{}, UsageError{Message: "missing workflow name"}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "upstream", B: cockpitStr(name)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "path", B: cockpitStr(path)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(stem)}
	var v string
	if skill {
		v = "skill"
	} else {
		v = "workflow"
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(v)}, rt.Tuple2[string, jsonx.Value]{A: "distribution", B: cockpitStr("shipped")}, rt.Tuple2[string, jsonx.Value]{A: "disposition", B: cockpitStr("missing")}, rt.Tuple2[string, jsonx.Value]{A: "routes", B: tourRows([]jsonx.Value{})}, rt.Tuple2[string, jsonx.Value]{A: "scenarios", B: tourRows([]jsonx.Value{})}, rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("blocked")}, rt.Tuple2[string, jsonx.Value]{A: "evidence", B: tourRows([]jsonx.Value{})}, rt.Tuple2[string, jsonx.Value]{A: "limits", B: cockpitStr("New upstream item awaiting local route mapping.")}}), nil
}

func wfRefreshEntry(name, path string, source WfDriftSnapshot, previous, overrides jsonx.Value) (jsonx.Value, error) {
	id := name + ":" + path
	var row jsonx.Value
	if previous.IsNull() {
		v, err := wfNewMapping(name, id, path)
		if err != nil {
			return jsonx.Value{}, err
		}
		row = v
	} else {
		row = previous
	}
	if !row.IsObject() {
		return jsonx.Value{}, UsageError{Message: "invalid workflow mapping row"}
	}
	fields := decisionFields(row)
	fields.Insert("commit", cockpitStr(source.Commit))
	fields.Insert("source_url", cockpitStr("https://github.com/"+source.Repository+"/blob/"+source.Commit+"/"+source.Prefix+path))
	v, _ := overrides.Get(id)
	changes := decisionFields(v)
	for _, key := range slices.Clone(changes.Keys()) {
		if ciIn([]string{"id", "upstream", "path", "commit", "source_url"}, key) {
			return jsonx.Value{}, UsageError{Message: "refresh override changes source identity: " + id}
		}
		v2, _ := changes.Get(key)
		fields.Insert(key, v2)
	}
	if name == wfPlugin && strings.HasPrefix(path, "automations/benny/") {
		fields.Insert("disposition", cockpitStr("not-applicable"))
	}
	return rulesObj(fields), nil
}

func wfRefreshMatrix(matrix jsonx.Value, snapshots rt.Map[string, WfDriftSnapshot], overrides jsonx.Value) (jsonx.Value, int, error) {
	var previous rt.Map[string, jsonx.Value]
	v, _ := matrix.Get("entries")
	v2, err := impactSummaryArray(v, "missing matrix entries")
	if err != nil {
		return jsonx.Value{}, 0, err
	}
	for _, row := range v2 {
		found := hookString(row, "id")
		if found == nil {
			return jsonx.Value{}, 0, UsageError{Message: "missing mapping ID"}
		}
		id := *found
		if previous.Has(id) {
			return jsonx.Value{}, 0, UsageError{Message: "duplicate mapping ID"}
		}
		previous.Insert(id, row)
	}
	var entries []jsonx.Value
	names := slices.Clone(snapshots.Keys())
	rt.Sort(names)
	for _, name := range names {
		found := snapshots.Lookup(name)
		if found == nil {
			continue
		}
		source := *found
		v3, err := wfDriftInventory(source, true)
		if err != nil {
			return jsonx.Value{}, 0, err
		}
		paths := slices.Clone(v3.Keys())
		rt.Sort(paths)
		for _, path := range paths {
			prior, _ := previous.Get(name + ":" + path)
			v4, err := wfRefreshEntry(name, path, source, prior, overrides)
			if err != nil {
				return jsonx.Value{}, 0, err
			}
			entries = append(entries, v4)
		}
	}
	fields := decisionFields(matrix)
	fields.Insert("entries", tourRows(entries))
	return rulesObj(fields), len(entries), nil
}

func wfDriftWrite(h *Host, path, text string) error {
	if err := h.Fs.WriteAtomic(path, []byte(text)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func wfNewPreview(h *Host, target string) error {
	v, err := h.Fs.Exists(target)
	if err != nil {
		v = true
	}
	if v {
		return UsageError{Message: "refresh output already exists: " + target}
	}
	return nil
}

func wfPreviewFiles(h *Host, staging, target string, outputs []rt.Tuple2[string, string]) error {
	sources := nativeJoin(staging, "sources")
	if err := h.Fs.CreateDir(sources); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: sources + ": " + gateMapError(failure.Kind)}
	}
	for _, item := range outputs {
		v, err := workflowInside(h, staging, item.A)
		if err != nil {
			return err
		}
		if err := workflowWriteNew(h, v, []byte(item.B)); err != nil {
			return err
		}
	}
	if err := wfNewPreview(h, target); err != nil {
		return err
	}
	if err := h.Fs.Rename(staging, target); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: target + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func wfPublishPreview(h *Host, target string, outputs []rt.Tuple2[string, string]) error {
	parent, err := rt.ParentPathIn(rt.HostFlavor(), target)
	if err != nil {
		return UsageError{Message: "missing refresh output parent"}
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: parent + ": " + gateMapError(failure.Kind)}
	}
	bytesValue, err := h.Random.Bytes(16)
	if err != nil {
		return UsageError{Message: "cannot generate workflow refresh staging name"}
	}
	staging := nativeJoin(parent, ".workflow-refresh-"+hex.EncodeToString(bytesValue))
	if err := h.Fs.CreateDir(staging); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: staging + ": " + gateMapError(failure.Kind)}
	}
	if err := wfPreviewFiles(h, staging, target, outputs); err != nil {
		failure := err.(UsageError)
		if err := h.Fs.RemoveTree(staging); err != nil {
			failure2 := err.(sys.IoError)
			return UsageError{Message: failure.Message + "; could not clean " + staging + ": " + gateMapError(failure2.Kind)}
		}
		return UsageError{Message: failure.Message}
	}
	return nil
}

func workflowRefresh(h *Host, root string, args []string) (string, error) {
	here, err := workflowInside(h, root, "evals/workflows")
	if err != nil {
		return "", err
	}
	var preview *string
	if len(args) == 2 && args[0] == "--out" {
		target, err := workflowInside(h, root, args[1])
		if err != nil {
			return "", err
		}
		if err := wfNewPreview(h, target); err != nil {
			return "", err
		}
		preview = new(target)
	} else if !(len(args) == 0) {
		return "", UsageError{Message: "expected [--out DIRECTORY]"}
	}
	v, err := workflowInside(h, here, "matrix.json")
	if err != nil {
		return "", err
	}
	matrix, err := wfLoad(h, v)
	if err != nil {
		return "", err
	}
	v2, err := workflowInside(h, here, "refresh-mappings.json")
	if err != nil {
		return "", err
	}
	overrides, err := wfLoad(h, v2)
	if err != nil {
		return "", err
	}
	var snapshots rt.Map[string, WfDriftSnapshot]
	for _, name := range wfDriftNames {
		v3, err := wfLiveSnapshot(h, root, name)
		if err != nil {
			return "", err
		}
		snapshots.Insert(name, v3)
	}
	newMatrix, count, err := wfRefreshMatrix(matrix, snapshots, overrides)
	if err != nil {
		return "", err
	}
	var outputs []rt.Tuple2[string, string]
	var commits rt.Map[string, jsonx.Value]
	names := slices.Clone(snapshots.Keys())
	rt.Sort(names)
	for _, name2 := range names {
		found := snapshots.Lookup(name2)
		if found == nil {
			continue
		}
		snapshotValue := *found
		commits.Insert(name2, cockpitStr(snapshotValue.Commit))
		outputs = append(outputs, rt.Tuple2[string, string]{A: "sources/" + name2 + ".json", B: prettyJSON(jsonx.Encode(snapshotValue)) + "\n"})
	}
	outputs = append(outputs, rt.Tuple2[string, string]{A: "matrix.json", B: prettyJSON(orderedJSON(newMatrix)) + "\n"})
	if preview != nil {
		if err := wfPublishPreview(h, *preview, outputs); err != nil {
			return "", err
		}
	} else {
		var targets []string
		for _, item := range outputs {
			v3, err := workflowInside(h, here, item.A)
			if err != nil {
				return "", err
			}
			targets = append(targets, v3)
		}
		for i := range len(targets) {
			if err := wfDriftWrite(h, targets[i], outputs[i].B); err != nil {
				return "", err
			}
		}
	}
	report := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "entries", B: cockpitNum(count)}, rt.Tuple2[string, jsonx.Value]{A: "commits", B: rulesObj(commits)}})
	return prettyJSON(orderedJSON(report)) + "\n", nil
}
