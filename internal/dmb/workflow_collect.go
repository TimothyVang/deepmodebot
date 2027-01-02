package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WfcFile struct {
	Path   string `json:"path,required"`
	Sha256 string `json:"sha256,required"`
}

type WfcMeta struct {
	Scenario       string                 `json:"scenario,required"`
	ScenarioDigest string                 `json:"scenario_digest,required"`
	SkillDigest    string                 `json:"skill_digest,required"`
	Prompts        []WfcFile              `json:"prompts,required"`
	InitialFiles   rt.Map[string, string] `json:"initial_files,required"`
	SeedDigest     string                 `json:"seed_digest,required"`
	SkillCommit    string                 `json:"skill_commit,required"`
}

type WfcPhase struct {
	Phase          int                    `json:"phase,required"`
	ScenarioDigest string                 `json:"scenario_digest,required"`
	InputSnapshot  rt.Map[string, string] `json:"input_snapshot,required"`
	Snapshot       rt.Map[string, string] `json:"snapshot,required"`
	Model          string                 `json:"model,required"`
	Command        []string               `json:"command,required"`
	Status         string                 `json:"status,required"`
	ExitCode       *int32                 `json:"exit_code"`
	Prompt         WfcFile                `json:"prompt,required"`
	Stdout         WfcFile                `json:"stdout,required"`
	Stderr         WfcFile                `json:"stderr,required"`
}

type WfcProbes struct {
	Capture               WfcFile              `json:"capture,required"`
	Scenario              string               `json:"scenario,required"`
	ScenarioDigest        string               `json:"scenario_digest,required"`
	Checks                rt.Map[string, bool] `json:"checks,required"`
	Evidence              []WfcFile            `json:"evidence,required"`
	AllArtifactChecksPass bool                 `json:"all_artifact_checks_pass,required"`
}

type WfcState struct {
	Root    string
	Folder  string
	Meta    WfcMeta
	Errors  []string
	Records []jsonx.Value
}

func wfcFile(path, digest string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "path", B: cockpitStr(path)}, rt.Tuple2[string, jsonx.Value]{A: "sha256", B: cockpitStr(digest)}})
}

func wfRecord(h *Host, root, path string) (jsonx.Value, error) {
	base := rt.Replace(root, "\\", "/")
	var prefixValue string
	if strings.HasSuffix(base, "/") {
		prefixValue = base
	} else {
		prefixValue = base + "/"
	}
	full := rt.Replace(path, "\\", "/")
	if !strings.HasPrefix(full, prefixValue) {
		return jsonx.Value{}, UsageError{Message: "prefix not found"}
	}
	name := full[len(prefixValue):]
	v, err := workflowInside(h, root, name)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := wfFileHash(h, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return wfcFile(name, v2), nil
}

func wfNonemptyFile(h *Host, path string) bool {
	meta, err := h.Fs.Stat(path)
	if err != nil {
		return false
	}
	return meta.Kind == sys.KindFile && meta.Len != 0
}

func wfcSameSnapshot(a, b rt.Map[string, string]) bool {
	if a.Len() != b.Len() {
		return false
	}
	for _, name := range slices.Clone(a.Keys()) {
		old, ok := a.Get(name)
		if !ok {
			return false
		}
		current, ok2 := b.Get(name)
		if !ok2 {
			return false
		}
		if old != current {
			return false
		}
	}
	return true
}

func wfcArtifacts(h *Host, state *WfcState, folder string, snapshotValue rt.Map[string, string]) error {
	names := slices.Clone(snapshotValue.Keys())
	rt.Sort(names)
	for _, name := range names {
		path, err := workflowInside(h, folder, name)
		if err != nil {
			return err
		}
		if fileExists(h, path) {
			item, err := wfRecord(h, state.Root, path)
			if err != nil {
				return err
			}
			v2 := boardDisplay(item, "sha256", "")
			v, _ := snapshotValue.Get(name)
			if v2 == v {
				state.Records = append(state.Records, item)
				continue
			}
		}
		state.Errors = append(state.Errors, "missing/changed phase artifact: "+name)
	}
	return nil
}

func wfcValidatePhase(h *Host, state *WfcState, dir string, index int, previous rt.Map[string, string], phase WfcPhase) error {
	if !wfcSameSnapshot(phase.InputSnapshot, previous) {
		state.Errors = append(state.Errors, "phase "+strconv.Itoa(index)+": starting tree does not match preceding captured state")
	}
	if phase.ScenarioDigest != state.Meta.ScenarioDigest || phase.Phase != index || len(state.Meta.Prompts) < index || state.Meta.Prompts[index-1].Path != phase.Prompt.Path || state.Meta.Prompts[index-1].Sha256 != phase.Prompt.Sha256 {
		state.Errors = append(state.Errors, "phase "+strconv.Itoa(index)+": input binding mismatch")
	}
	if phase.Model == "" || !slices.Contains(phase.Command, phase.Model) {
		state.Errors = append(state.Errors, "phase "+strconv.Itoa(index)+": model not explicit in command")
	}
	v, err := workflowInside(h, state.Root, phase.Stdout.Path)
	if err != nil {
		return err
	}
	if !wfNonemptyFile(h, v) {
		state.Errors = append(state.Errors, "phase "+strconv.Itoa(index)+": empty or missing raw output")
	}
	for _, item := range []rt.Tuple2[string, WfcFile]{rt.Tuple2[string, WfcFile]{A: "stdout", B: phase.Stdout}, rt.Tuple2[string, WfcFile]{A: "stderr", B: phase.Stderr}, rt.Tuple2[string, WfcFile]{A: "prompt", B: phase.Prompt}} {
		if _, err := workflowInside(h, state.Root, item.B.Path); err != nil {
			return err
		}
		item2 := wfcFile(item.B.Path, item.B.Sha256)
		if rt.TryUnit(wfVerifyFile(h, state.Root, item2, false)).Err != nil {
			state.Errors = append(state.Errors, "changed/missing "+item.A+" in phase "+strconv.Itoa(index))
		}
		state.Records = append(state.Records, item2)
	}
	if phase.Status != "completed" || rt.Or(phase.ExitCode, -1) != 0 {
		state.Errors = append(state.Errors, "phase "+strconv.Itoa(index)+": "+phase.Status)
	}
	v2, err := workflowInside(h, dir, "artifacts")
	if err != nil {
		return err
	}
	if err := wfcArtifacts(h, state, v2, phase.Snapshot); err != nil {
		return err
	}
	return nil
}

func wfcPhases(h *Host, state *WfcState, count int) (*rt.Map[string, string], error) {
	previous := rt.Clone(state.Meta.InitialFiles)
	captured := false
	end := count + 1
	for index := 1; index < end; index++ {
		dir, err := workflowInside(h, state.Folder, "phase-"+strconv.Itoa(index))
		if err != nil {
			return nil, err
		}
		path, err := workflowInside(h, dir, "capture.json")
		if err != nil {
			return nil, err
		}
		if !fileExists(h, path) {
			state.Errors = append(state.Errors, "missing phase "+strconv.Itoa(index))
			continue
		}
		v, err := wfRecord(h, state.Root, path)
		if err != nil {
			return nil, err
		}
		state.Records = append(state.Records, v)
		value, err := wfLoad(h, path)
		if err != nil {
			failure := err.(UsageError)
			state.Errors = append(state.Errors, "phase "+strconv.Itoa(index)+": invalid capture record: "+failure.Message)
			continue
		}
		raw := value.Encode()
		phase, err := jsonx.Decode[WfcPhase](raw)
		if err != nil {
			bad := err.(jsonx.Bad)
			state.Errors = append(state.Errors, "phase "+strconv.Itoa(index)+": invalid capture record: "+path+": "+guardJSONError(raw, bad))
			continue
		}
		if err := wfcValidatePhase(h, state, dir, index, previous, phase); err != nil {
			return nil, err
		}
		previous = phase.Snapshot
		captured = true
	}
	if captured {
		return new(previous), nil
	}
	return nil, nil
}

func wfcProbeRecords(h *Host, state *WfcState, probes WfcProbes, count int) error {
	capture, err := workflowInside(h, state.Folder, "phase-"+strconv.Itoa(count)+"/capture.json")
	if err != nil {
		return err
	}
	item := wfcFile(probes.Capture.Path, probes.Capture.Sha256)
	ok := !fileExists(h, capture)
	if !ok {
		v2 := orderedJSON(item)
		v, err := wfRecord(h, state.Root, capture)
		if err != nil {
			return err
		}
		ok = v2 != orderedJSON(v)
	}
	if ok {
		state.Errors = append(state.Errors, "artifact checks have wrong capture binding")
	}
	if probes.ScenarioDigest != state.Meta.ScenarioDigest || probes.Scenario != state.Meta.Scenario {
		state.Errors = append(state.Errors, "artifact checks have wrong scenario binding")
	}
	ok2 := probes.AllArtifactChecksPass && !(probes.Checks.Len() == 0)
	for _, key := range slices.Clone(probes.Checks.Keys()) {
		v3, _ := probes.Checks.Get(key)
		if !v3 {
			ok2 = false
		}
	}
	if !ok2 {
		state.Errors = append(state.Errors, "independent artifact checks failed")
	}
	var known rt.Set[string]
	for _, record := range state.Records {
		known.Insert(orderedJSON(record))
	}
	files := []jsonx.Value{item}
	for _, file := range probes.Evidence {
		files = append(files, wfcFile(file.Path, file.Sha256))
	}
	for _, record2 := range files {
		if err := wfVerifyFile(h, state.Root, record2, true); err != nil {
			return err
		}
		key2 := orderedJSON(record2)
		if !known.Has(key2) {
			state.Records = append(state.Records, record2)
			known.Insert(key2)
		}
	}
	return nil
}

func wfcProbes(h *Host, state *WfcState, scenario, meta jsonx.Value, count int) error {
	bytesValue, err := h.Random.Bytes(16)
	if err != nil {
		return UsageError{Message: "cannot generate collected check directory"}
	}
	path, err := workflowInside(h, state.Folder, "collected-checks-"+hex.EncodeToString(bytesValue)+"/checks.json")
	if err != nil {
		return err
	}
	if len(state.Errors) == 0 {
		if err := wfStaticProbe(h, state.Root, state.Folder, path, scenario, meta); err != nil {
			switch failure := err.(type) {
			case UsageError:
				state.Errors = append(state.Errors, "artifact probe execution failed: "+failure.Message)
			}
		}
	}
	if !fileExists(h, path) {
		state.Errors = append(state.Errors, "independent artifact checks not supplied")
		return nil
	}
	v, err := wfRecord(h, state.Root, path)
	if err != nil {
		return err
	}
	state.Records = append(state.Records, v)
	value, err := wfLoad(h, path)
	if err != nil {
		failure := err.(UsageError)
		state.Errors = append(state.Errors, "invalid artifact probe result: "+failure.Message)
		return nil
	}
	raw := value.Encode()
	probes, err := jsonx.Decode[WfcProbes](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		state.Errors = append(state.Errors, "invalid artifact probe result: "+path+": "+guardJSONError(raw, bad))
		return nil
	}
	if err := wfcProbeRecords(h, state, probes, count); err != nil {
		return err
	}
	return nil
}

type WfcAssessment struct {
	Reviewer string        `json:"reviewer"`
	Checks   []jsonx.Value `json:"checks,required"`
}

func wfcCompleteAssessment(assessment WfcAssessment, scenario jsonx.Value) bool {
	if rt.Trim(assessment.Reviewer) == "" {
		return false
	}
	var expected rt.Set[string]
	for _, check := range rulesRows(scenario, "checks") {
		expected.Insert(boardDisplay(check, "id", ""))
	}
	var seen rt.Set[string]
	for _, check2 := range assessment.Checks {
		found := hookString(check2, "id")
		if found == nil {
			return false
		}
		id := *found
		if !expected.Has(id) || seen.Has(id) {
			return false
		}
		seen.Insert(id)
	}
	return seen.Len() == expected.Len()
}

func wfcAssessment(h *Host, state *WfcState, assessment *string, scenario jsonx.Value) ([]jsonx.Value, error) {
	if assessment == nil {
		state.Errors = append(state.Errors, "independent assessment not supplied")
		return []jsonx.Value{}, nil
	}
	path, err := workflowInside(h, state.Root, *assessment)
	if err != nil {
		return nil, err
	}
	v, err := wfLoad(h, path)
	if err != nil {
		return nil, err
	}
	raw := v.Encode()
	response, err := jsonx.Decode[WfcAssessment](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, UsageError{Message: path + ": " + guardJSONError(raw, bad)}
	}
	v2, err := wfRecord(h, state.Root, path)
	if err != nil {
		return nil, err
	}
	state.Records = append(state.Records, v2)
	if !wfcCompleteAssessment(response, scenario) {
		state.Errors = append(state.Errors, "assessment must name reviewer and contain every required check exactly once")
	}
	for _, item := range response.Checks {
		names := rulesRows(item, "evidence")
		v3, _ := item.Get("passed")
		if !v3.IsBool() || rt.Trim(boardDisplay(item, "rationale", "")) == "" || len(names) == 0 {
			state.Errors = append(state.Errors, "incomplete assessment: "+boardDisplay(item, "id", "missing ID"))
		}
		for _, entry := range names {
			found := entry.AsString()
			if found == nil {
				return nil, UsageError{Message: "assessment evidence path must be text"}
			}
			file := *found
			target, err := workflowInside(h, state.Root, file)
			if err != nil {
				return nil, err
			}
			if wfNonemptyFile(h, target) {
				v4, err := wfRecord(h, state.Root, target)
				if err != nil {
					return nil, err
				}
				state.Records = append(state.Records, v4)
			} else {
				state.Errors = append(state.Errors, "missing assessment evidence: "+file)
			}
		}
	}
	return response.Checks, nil
}

func wfcCurrent(h *Host, state *WfcState, scenario jsonx.Value, last *rt.Map[string, string]) error {
	project, err := workflowInside(h, state.Folder, "project")
	if err != nil {
		return err
	}
	current, err := wfSnapshot(h, project, nil)
	if err != nil {
		return err
	}
	if last != nil && !wfcSameSnapshot(*last, current) {
		state.Errors = append(state.Errors, "project changed after last capture")
	}
	v, _ := scenario.Get("immutable")
	if !v.IsList() {
		return UsageError{Message: "missing immutable inputs"}
	}
	items := v.Items()
	for i := range len(items) {
		found := items[i].AsString()
		if found == nil {
			return UsageError{Message: "non-text immutable input"}
		}
		name := *found
		ok4 := current.Has(name) != state.Meta.InitialFiles.Has(name)
		if !ok4 {
			v2, _ := current.Get(name)
			v3, _ := state.Meta.InitialFiles.Get(name)
			ok4 = v2 != v3
		}
		if ok4 {
			state.Errors = append(state.Errors, "protected input changed: "+name)
		}
	}
	for _, pattern := range visualStrings(scenario, "artifacts") {
		var found bool
		found2 := false
		for _, name := range slices.Clone(current.Keys()) {
			if wfArtifactMatches(pattern, name) {
				v2, err := workflowInside(h, project, name)
				if err != nil {
					return err
				}
				if wfNonemptyFile(h, v2) {
					found = true
					found2 = true
					break
				}
			}
		}
		if !found2 {
			found = false
		}
		if !found {
			state.Errors = append(state.Errors, "missing artifact: "+pattern)
		}
	}
	return nil
}

func wfcResult(state WfcState, metadata jsonx.Value, checks []jsonx.Value) (bool, jsonx.Value) {
	passed := len(state.Errors) == 0
	for _, check := range checks {
		if !mcpBool(check, "passed") {
			passed = false
		}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "schema_version", B: cockpitNum(2)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "run_metadata", B: metadata}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "scenario", B: cockpitStr(state.Meta.Scenario)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "scenario_digest", B: cockpitStr(state.Meta.ScenarioDigest)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "skill_commit", B: cockpitStr(state.Meta.SkillCommit)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "skill_digest", B: cockpitStr(state.Meta.SkillDigest)}
	var v string
	if passed {
		v = "passed"
	} else {
		v = "failed"
	}
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, v6, v7, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(v)}, rt.Tuple2[string, jsonx.Value]{A: "checks", B: tourRows(checks)}, rt.Tuple2[string, jsonx.Value]{A: "errors", B: modelList(state.Errors)}, rt.Tuple2[string, jsonx.Value]{A: "evidence", B: tourRows(state.Records)}})
	return passed, result
}

func workflowCollect(h *Host, root, id string, assessment *string) (bool, jsonx.Value, error) {
	if !wfValidID(id) {
		return false, jsonx.Value{}, UsageError{Message: "run ID must be a lowercase slug of at most 64 characters"}
	}
	folder, err := workflowInside(h, root, ".scratch/workflows/"+id)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	path, err := workflowInside(h, folder, "result.json")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	v, _ := h.Fs.Exists(path)
	if v {
		return false, jsonx.Value{}, UsageError{Message: "result already exists; preserve the original attempt"}
	}
	v2, err := workflowInside(h, folder, "run.json")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	bytesValue, err := wfRead(h, v2)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	raw, err := wfParse(bytesValue, "run.json")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	text := raw.Encode()
	meta, err := jsonx.Decode[WfcMeta](text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return false, jsonx.Value{}, UsageError{Message: "run.json: " + guardJSONError(text, bad)}
	}
	here := nativeJoin(root, "evals/workflows")
	suite, err := wfSuite(h, here)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	scenario, ok := suite.Get(meta.Scenario)
	if !ok {
		return false, jsonx.Value{}, UsageError{Message: "unknown prepared scenario"}
	}
	metadata := wfcFile(".scratch/workflows/"+id+"/run.json", hex.EncodeToString(rt.SHA256(bytesValue)))
	state := WfcState{Root: root, Folder: folder, Meta: meta, Records: []jsonx.Value{metadata}}
	if wfDigest(scenario) != state.Meta.ScenarioDigest {
		state.Errors = append(state.Errors, "scenario changed since prepare")
	}
	found := hookString(scenario, "seed")
	if found == nil {
		return false, jsonx.Value{}, UsageError{Message: "missing scenario seed"}
	}
	seed := *found
	v3, err := workflowInside(h, here, "seeds/"+seed+".json")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	v4, err := wfLoad(h, v3)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	if wfDigest(v4) != state.Meta.SeedDigest {
		state.Errors = append(state.Errors, "seed changed since prepare")
	}
	count := len(visualStrings(scenario, "prompts"))
	last, err := wfcPhases(h, &state, count)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	if err := wfcCurrent(h, &state, scenario, last); err != nil {
		return false, jsonx.Value{}, err
	}
	if err := wfcProbes(h, &state, scenario, raw, count); err != nil {
		return false, jsonx.Value{}, err
	}
	checks, err := wfcAssessment(h, &state, assessment, scenario)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	if rt.TryUnit(wfVerifyFile(h, root, metadata, true)).Err != nil {
		state.Errors = append(state.Errors, "run metadata changed during collection")
	}
	passed, result := wfcResult(state, metadata, checks)
	if err := wfWriteRecord(h, path, result); err != nil {
		return false, jsonx.Value{}, err
	}
	return passed, result, nil
}
