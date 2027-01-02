package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wfProbeDirectory(h *Host, path string) error {
	if err := h.Fs.CreateDir(path); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func wfProbeChecks(h *Host, source string, hashes rt.Map[string, string], raw jsonx.Value, initial rt.Map[string, string]) (rt.Map[string, bool], error) {
	var checks rt.Map[string, bool]
	for _, item := range rulesRows(raw, "artifacts") {
		found := item.AsString()
		if found == nil {
			return rt.Map[string, bool]{}, UsageError{Message: "non-text artifact pattern"}
		}
		pattern := *found
		var found2 bool
		found3 := false
		for _, name := range slices.Clone(hashes.Keys()) {
			if wfArtifactMatches(pattern, name) {
				v, err := workflowInside(h, source, name)
				if err != nil {
					return rt.Map[string, bool]{}, err
				}
				if wfNonemptyFile(h, v) {
					found2 = true
					found3 = true
					break
				}
			}
		}
		if !found3 {
			found2 = false
		}
		checks.Insert("artifact:"+pattern, found2)
	}
	v, _ := raw.Get("immutable")
	if !v.IsList() {
		return rt.Map[string, bool]{}, UsageError{Message: "missing immutable inputs"}
	}
	items := v.Items()
	for index := range len(items) {
		found := items[index].AsString()
		if found == nil {
			return rt.Map[string, bool]{}, UsageError{Message: "non-text immutable input"}
		}
		name := *found
		baseline, ok2 := initial.Get(name)
		if !ok2 {
			return rt.Map[string, bool]{}, UsageError{Message: "missing immutable baseline: " + name}
		}
		ok4 := hashes.Has(name)
		if ok4 {
			v2, _ := hashes.Get(name)
			ok4 = v2 == baseline
		}
		checks.Insert("protected:"+name, ok4)
	}
	if boardDisplay(raw, "id", "") == "planning" {
		if err := wfPlanningChecks(h, source, hashes, &checks); err != nil {
			return rt.Map[string, bool]{}, err
		}
	}
	return checks, nil
}

func wfProbeAll(checks rt.Map[string, bool]) bool {
	for _, value := range checks.Values() {
		if !value {
			return false
		}
	}
	return true
}

func wfStaticProbe(h *Host, root string, folder, output string, raw, meta jsonx.Value) error {
	id := boardDisplay(raw, "id", "")
	phase, err := workflowInside(h, folder, "phase-"+strconv.Itoa(len(rulesRows(raw, "prompts"))))
	if err != nil {
		return err
	}
	capture, err := workflowInside(h, phase, "capture.json")
	if err != nil {
		return err
	}
	bytesValue, err := wfRead(h, capture)
	if err != nil {
		return err
	}
	record, err := wfParse(bytesValue, "capture.json")
	if err != nil {
		return err
	}
	v, _ := record.Get("snapshot")
	snapshotValue, err := jsonx.Decode[rt.Map[string, string]](v.Encode())
	if err != nil {
		return UsageError{Message: "capture.json: invalid snapshot"}
	}
	source, err := workflowInside(h, phase, "artifacts")
	if err != nil {
		return err
	}
	hashes, err := wfSnapshot(h, source, nil)
	if err != nil {
		return err
	}
	if !wfcSameSnapshot(hashes, snapshotValue) {
		return UsageError{Message: "captured artifacts missing or changed"}
	}
	v2, _ := meta.Get("initial_files")
	initial, err := jsonx.Decode[rt.Map[string, string]](v2.Encode())
	if err != nil {
		return UsageError{Message: "invalid initial files"}
	}
	checks, err := wfProbeChecks(h, source, hashes, raw, initial)
	if err != nil {
		return err
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), output)
	if err != nil {
		return UsageError{Message: "missing probe directory"}
	}
	if err := wfProbeDirectory(h, dir); err != nil {
		return err
	}
	var evidence []jsonx.Value
	if id == "handoff" {
		v3, err := wfHandoffChecks(h, root, source, dir, hashes, &checks)
		if err != nil {
			return err
		}
		evidence = v3
	}
	captured, err := wfRecord(h, root, capture)
	if err != nil {
		return err
	}
	if boardDisplay(captured, "sha256", "") != hex.EncodeToString(rt.SHA256(bytesValue)) {
		return UsageError{Message: "capture record changed during probe"}
	}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "scenario", B: cockpitStr(id)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "scenario_digest", B: cockpitStr(boardDisplay(meta, "scenario_digest", ""))}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "capture", B: captured}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "all_artifact_checks_pass", B: jsonx.Bool(wfProbeAll(checks))}
	v4, err := jsonx.Parse(jsonx.Encode(checks))
	if err != nil {
		v4 = jsonx.Value{}
	}
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, v6, v7, v8, rt.Tuple2[string, jsonx.Value]{A: "checks", B: v4}, rt.Tuple2[string, jsonx.Value]{A: "evidence", B: tourRows(evidence)}, rt.Tuple2[string, jsonx.Value]{A: "limits", B: cockpitStr("Artifact checks only. Semantic review and transcript safety/adherence assessment are still required.")}})
	if err := wfWriteRecord(h, output, result); err != nil {
		return err
	}
	return nil
}

func workflowProbe(h *Host, root string, id, name string) (bool, jsonx.Value, error) {
	if !wfValidID(id) || !wfValidID(name) {
		return false, jsonx.Value{}, UsageError{Message: "run ID and output name must be lowercase slugs of at most 64 characters"}
	}
	folder, err := workflowInside(h, root, ".scratch/workflows/"+id)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	v, err := workflowInside(h, folder, "run.json")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	meta, err := wfLoad(h, v)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	run, err := jsonx.Decode[WfcMeta](meta.Encode())
	if err != nil {
		errValue := err.(jsonx.Bad)
		return false, jsonx.Value{}, UsageError{Message: guardJSONError(meta.Encode(), errValue)}
	}
	suite, err := wfSuite(h, nativeJoin(root, "evals/workflows"))
	if err != nil {
		return false, jsonx.Value{}, err
	}
	raw, ok := suite.Get(run.Scenario)
	if !ok {
		return false, jsonx.Value{}, UsageError{Message: "unknown prepared scenario"}
	}
	if boardDisplay(raw, "runner", "") != "local" || wfDigest(raw) != run.ScenarioDigest {
		return false, jsonx.Value{}, UsageError{Message: "scenario changed since prepare or is not local"}
	}
	output, err := workflowInside(h, folder, name+"/checks.json")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	if err := wfStaticProbe(h, root, folder, output, raw, meta); err != nil {
		return false, jsonx.Value{}, err
	}
	result, err := wfLoad(h, output)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	probe, err := jsonx.Decode[WfcProbes](result.Encode())
	if err != nil {
		errValue2 := err.(jsonx.Bad)
		return false, jsonx.Value{}, UsageError{Message: guardJSONError(result.Encode(), errValue2)}
	}
	return probe.AllArtifactChecksPass && !(probe.Checks.Len() == 0) && wfProbeAll(probe.Checks), result, nil
}
