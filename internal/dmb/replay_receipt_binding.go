package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const replayBindingArgs string = "expected TASK CANDIDATE MEASUREMENTS ATTEMPT IMAGE TIMEOUT"

func replayOracleCheck(h *Host, oracle, measurement jsonx.Value, root string, hidden rt.Map[string, string]) (jsonx.Value, error) {
	if oracle.IsNull() {
		saved, _ := measurement.Get("hidden")
		v, v2 := saved.Get("approved")
		if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
			return jsonx.Value{}, UsageError{Message: "saved approval requires its original frozen oracle"}
		}
		return jsonx.Value{}, nil
	}
	v2 := hookString(oracle, "digest")
	v, err := outcomeDigest(oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !rt.Equal(v2, new(v)) {
		return jsonx.Value{}, UsageError{Message: "frozen oracle digest mismatch"}
	}
	expected, _ := oracle.Get("checks")
	if !expected.IsObject() {
		return jsonx.Value{}, UsageError{Message: "missing frozen checks"}
	}
	mismatch := UsageError{Message: "original frozen oracle no longer matches hidden checks"}
	if decisionFields(expected).Len() != hidden.Len() {
		return jsonx.Value{}, mismatch
	}
	for _, name := range slices.Clone(hidden.Keys()) {
		v3, err := workflowInside(h, root, name)
		if err != nil {
			return jsonx.Value{}, err
		}
		v4, err := outcomeEventText(h, v3, false)
		if err != nil {
			return jsonx.Value{}, err
		}
		text := rt.Or(v4, "")
		v6 := hex.EncodeToString(rt.SHA256([]byte(text)))
		v5, _ := hidden.Get(name)
		if v6 != v5 || !rt.Equal(hookString(expected, name), new(rt.Replace(rt.Replace(text, "\r\n", "\n"), "\r", "\n"))) {
			return jsonx.Value{}, mismatch
		}
	}
	specs, _ := oracle.Get("specs")
	if !specs.IsObject() {
		return jsonx.Value{}, UsageError{Message: "missing frozen specs"}
	}
	names := slices.Clone(decisionFields(specs).Keys())
	rt.Sort(names)
	return cockpitStr(replayDigest(outcomeModelList(names))), nil
}

func replaySubtree(files rt.Map[string, string], prefixValue string) rt.Map[string, string] {
	var tree rt.Map[string, string]
	for _, name := range slices.Clone(files.Keys()) {
		if strings.HasPrefix(name, prefixValue) {
			v2 := name[len(prefixValue):]
			v, _ := files.Get(name)
			tree.Insert(v2, v)
		}
	}
	return tree
}

func replayHiddenSkip(name string) bool {
	for _, part := range rt.Split(name, "/") {
		if replayRuntimeMetadata(part) {
			return true
		}
	}
	return false
}

func replayMatchesHidden(all, hidden rt.Map[string, string]) bool {
	subset := replaySubtree(all, "hidden/")
	count := 0
	for _, name := range slices.Clone(hidden.Keys()) {
		if replayHiddenSkip(name) {
			continue
		}
		v, _ := subset.Get(name)
		v2, _ := hidden.Get(name)
		if v != v2 {
			return false
		}
		count++
	}
	return count == subset.Len()
}

func replayPatch(base, candidate rt.Map[string, string]) jsonx.Value {
	var patch rt.Map[string, jsonx.Value]
	for _, name := range slices.Clone(base.Keys()) {
		old, _ := base.Get(name)
		next, _ := candidate.Get(name)
		if old == next {
			continue
		}
		var after jsonx.Value
		if candidate.Has(name) {
			after = cockpitStr(next)
		} else {
			after = jsonx.Value{}
		}
		patch.Insert(name, tourRows([]jsonx.Value{cockpitStr(old), after}))
	}
	for _, name2 := range slices.Clone(candidate.Keys()) {
		if !base.Has(name2) {
			v2 := jsonx.Value{}
			v, _ := candidate.Get(name2)
			patch.Insert(name2, tourRows([]jsonx.Value{v2, cockpitStr(v)}))
		}
	}
	return rulesObj(patch)
}

func replayMap(files rt.Map[string, string]) jsonx.Value {
	v, err := jsonx.Parse(jsonx.Encode(files))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func replayBindingData(h *Host, root string, args []string) (jsonx.Value, jsonx.Value, jsonx.Value, error) {
	if len(args) != 6 {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, UsageError{Message: replayBindingArgs}
	}
	timeout, err := rt.ParseCount(args[5])
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, UsageError{Message: "invalid replay timeout"}
	}
	if !outcomeImageID(args[4]) || timeout == 0 || timeout > 600 {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, UsageError{Message: "a full local image ID and timeout between 1 and 600 are required"}
	}
	task, err := workflowInside(h, root, args[0])
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	candidate, err := workflowInside(h, root, args[1])
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	measurements, err := workflowInside(h, root, args[2])
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	v, err := outcomeEventText(h, measurements, false)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	raw := rt.Or(v, "")
	rows, err := replayParse(raw)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	measurement, ok := rows.Get(args[3])
	if !ok {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, UsageError{Message: "unknown replay attempt"}
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), measurements)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, UsageError{Message: "missing measurements parent"}
	}
	v2, err := workflowInside(h, parent, "key.json")
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	v3, err := outcomeEventText(h, v2, true)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	key, err := replayParse(rt.Or(v3, "{}"))
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	oracle, _ := key.Get("oracle")
	hiddenDir, err := workflowInside(h, task, "hidden")
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	hidden, err := replayCopySnapshot(h, hiddenDir, nil, false)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	baseline, err := replayOracleCheck(h, oracle, measurement, hiddenDir, hidden)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	var tests []string
	for _, name := range slices.Clone(hidden.Keys()) {
		if strings.HasSuffix(name, ".mjs") {
			tests = append(tests, ".acceptance/"+name)
		}
	}
	rt.Sort(tests)
	if len(tests) == 0 {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, UsageError{Message: "oracle has no .mjs checks"}
	}
	v4, err := workflowInside(h, task, "project")
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	if !wsIsDir(h, v4) {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, UsageError{Message: "missing replay base project"}
	}
	files, err := replayCopySnapshot(h, task, nil, true)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	base := replaySubtree(files, "project/")
	if !replayMatchesHidden(files, hidden) {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, UsageError{Message: "replay task and oracle snapshots disagree"}
	}
	snapshotValue, err := replayCopySnapshot(h, candidate, nil, true)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	v5, err := outcomeLocalImage(h, root, []string{args[4]})
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	image := rt.Trim(v5)
	command, err := replayDescribe(h, image, tests)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "task", B: replayMap(files)}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr(replayFilesDigest(base))}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "candidate", B: cockpitStr(replayFilesDigest(snapshotValue))}
	v10 := rt.Tuple2[string, jsonx.Value]{A: "patch", B: cockpitStr(replayDigest(replayPatch(base, snapshotValue)))}
	v11 := rt.Tuple2[string, jsonx.Value]{A: "oracle", B: cockpitStr(replayFilesDigest(hidden))}
	v12 := rt.Tuple2[string, jsonx.Value]{A: "measurement", B: cockpitStr(hex.EncodeToString(rt.SHA256([]byte(raw))))}
	v13 := rt.Tuple2[string, jsonx.Value]{A: "image", B: cockpitStr(image)}
	v14 := rt.Tuple2[string, jsonx.Value]{A: "command", B: cockpitStr(replayDigest(command))}
	v6, _ := command.Get("binary_sha256")
	binding := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v7, v8, v9, v10, v11, v12, v13, v14, rt.Tuple2[string, jsonx.Value]{A: "verifier", B: v6}, rt.Tuple2[string, jsonx.Value]{A: "timeout", B: cockpitNum(timeout)}, rt.Tuple2[string, jsonx.Value]{A: "key", B: cockpitStr(replayDigest(key))}, rt.Tuple2[string, jsonx.Value]{A: "baseline_command", B: baseline}})
	return binding, oracle, measurement, nil
}

func replayBinding(h *Host, root string, args []string) (jsonx.Value, error) {
	binding, oracle, measurement, err := replayBindingData(h, root, args)
	if err != nil {
		return jsonx.Value{}, err
	}
	return tourRows([]jsonx.Value{binding, oracle, measurement}), nil
}
