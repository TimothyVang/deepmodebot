package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var loopImproveStages []string = []string{"audit_and_build", "critique_and_harden", "simplify_and_prove"}

type LoopImproveCheckpoint struct {
	AuditText       string
	Completed       bool
	Idx             int
	Cycle           int
	Changed         []string
	StagesDone      []string
	InitialFindings int
	CycleStartFiles rt.Map[string, string]
	RatchetBaseline *jsonx.Value
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LoopImproveCheckpoint) SetDefaults() {
	v.Cycle = 1
}

// The ratchet gained optional fields after the first checkpoint format.
type LoopBaselineFields struct {
	HeadSha        *string                  `json:"head_sha"`
	Metrics        *RatchetMetrics          `json:"metrics"`
	PreUntracked   []string                 `json:"pre_untracked,required"`
	PreStaged      []string                 `json:"pre_staged"`
	PreStagedBlobs rt.Map[string, []string] `json:"pre_staged_blobs"`
	PreOversized   []string                 `json:"pre_oversized,required"`
	PreDirtyHex    rt.Map[string, *string]  `json:"pre_dirty_hex"`
}

func loopCheckpointBaseline(value jsonx.Value) *jsonx.Value {
	if !value.IsObject() {
		return nil
	}
	fields, err := jsonx.Decode[LoopBaselineFields](value.Encode())
	if err != nil {
		return nil
	}
	for _, key := range slices.Clone(fields.PreStagedBlobs.Keys()) {
		v, _ := fields.PreStagedBlobs.GetClone(key)
		if len(v) != 2 {
			return nil
		}
	}
	fields.PreUntracked = loopCheckpointPaths(fields.PreUntracked)
	fields.PreStaged = loopCheckpointPaths(fields.PreStaged)
	fields.PreOversized = loopCheckpointPaths(fields.PreOversized)
	v, err := jsonx.Parse(jsonx.Encode(fields))
	if err != nil {
		return nil
	}
	return new(v)
}

func loopCheckpointPaths(paths []string) []string {
	var seen rt.Set[string]
	for _, path := range paths {
		seen.Insert(path)
	}
	return slopUnique(seen)
}

func loopLoadImproveCheckpoint(h *Host, logDir string) *LoopImproveCheckpoint {
	raw, err := h.Fs.ReadText(nativeJoin(logDir, "improve-checkpoint.json"))
	if err != nil {
		return nil
	}
	value, err := jsonx.Parse(raw)
	if err != nil {
		return nil
	}
	if mcpBool(value, "completed") {
		return nil
	}
	idx := planCount(value, "idx")
	cycle := planCount(value, "cycle")
	v, _ := value.Get("cycle_start_files")
	files := decisionFields(v)
	var start rt.Map[string, string]
	for _, key := range slices.Clone(files.Keys()) {
		v2, _ := files.Get(key)
		if found := v2.AsString(); found != nil {
			start.Insert(key, *found)
		}
	}
	var v2 int
	if idx > 2 {
		v2 = 2
	} else {
		v2 = idx
	}
	var v3 int
	if cycle == 0 {
		v3 = 1
	} else {
		v3 = cycle
	}
	v5 := visualStrings(value, "changed")
	v6 := visualStrings(value, "stages_done")
	v7 := planCount(value, "initial_findings")
	v4, _ := value.Get("ratchet_baseline")
	return new(LoopImproveCheckpoint{
		Idx:             v2,
		Cycle:           v3,
		Changed:         v5,
		StagesDone:      v6,
		InitialFindings: v7,
		CycleStartFiles: start,
		RatchetBaseline: loopCheckpointBaseline(v4),
	})
}

func loopCheckpointSummary(state LoopImproveCheckpoint) jsonx.Value {
	var idx int
	if state.Idx > 2 {
		idx = 2
	} else {
		idx = state.Idx
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "cycle", B: cockpitNum(state.Cycle)}, rt.Tuple2[string, jsonx.Value]{A: "stage", B: cockpitStr(loopImproveStages[idx])}, rt.Tuple2[string, jsonx.Value]{A: "stages_done", B: modelList(state.StagesDone)}, rt.Tuple2[string, jsonx.Value]{A: "changed", B: modelList(state.Changed)}})
}

func loopSaveImproveCheckpoint(h *Host, logDir, root string, skip rt.Set[string], state LoopImproveCheckpoint, completed bool) (string, error) {
	if err := h.Fs.MakeDirAll(logDir); err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: "create log dir failed: " + gateMapError(failure.Kind)}
	}
	current := loopSnapshotFiles(h, root, skip)
	payload := decisionFields(loopCheckpointSummary(state))
	payload.Insert("schema_version", cockpitNum(1))
	payload.Insert("updated_at", cockpitStr(cqIso(h)))
	payload.Insert("idx", cockpitNum(state.Idx))
	payload.Insert("initial_findings", cockpitNum(state.InitialFindings))
	payload.Insert("changed", modelList(loopChangedKeys(state.CycleStartFiles, current)))
	payload.Insert("completed", jsonx.Bool(completed))
	v, err := jsonx.Parse(jsonx.Encode(state.CycleStartFiles))
	if err != nil {
		v = jsonx.Value{}
	}
	payload.Insert("cycle_start_files", v)
	found := state.RatchetBaseline
	if found == nil {
		found = new(jsonx.Value{})
	}
	payload.Insert("ratchet_baseline", *found)
	dest := nativeJoin(logDir, "improve-checkpoint.json")
	if err := boardAtomic(h, logDir, dest, prettyJSON(simJSON(rulesObj(payload)))+"\n"); err != nil {
		return "", err
	}
	return dest, nil
}
