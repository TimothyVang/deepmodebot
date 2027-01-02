package dmb

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WfInventoryResult struct {
	Status         string          `json:"status,required"`
	Scenario       string          `json:"scenario,required"`
	ScenarioDigest string          `json:"scenario_digest,required"`
	Evidence       []jsonx.Value   `json:"evidence,required"`
	SchemaVersion  *uint32         `json:"schema_version"`
	RunMetadata    *jsonx.Value    `json:"run_metadata"`
	Checks         []WfCheckSchema `json:"checks"`
	Errors         []jsonx.Value   `json:"errors"`
}

type WfInventoryCapture struct {
	Phase          int         `json:"phase,required"`
	Status         string      `json:"status,required"`
	ExitCode       int32       `json:"exit_code,required"`
	ScenarioDigest string      `json:"scenario_digest,required"`
	InputSnapshot  jsonx.Value `json:"input_snapshot,required"`
	Snapshot       jsonx.Value `json:"snapshot,required"`
	Stdout         jsonx.Value `json:"stdout,required"`
}

func wfFileHash(h *Host, path string) (string, error) {
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	hash := sha256.New()
	chunk := []byte(nil)
	for {
		chunk = chunk[:0]
		n, err := h.Fs.ReadSomeMax(fd, &chunk, 65536)
		if err != nil {
			failure := err.(sys.IoError)
			return "", UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		}
		if n == 0 {
			break
		}
		hash.Write(chunk)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func wfInventoryRef(item jsonx.Value) (string, string, error) {
	found := hookString(item, "path")
	if found == nil {
		return "", "", UsageError{Message: "missing evidence path"}
	}
	name := *found
	found2 := hookString(item, "sha256")
	if found2 == nil {
		return "", "", UsageError{Message: "missing evidence sha256"}
	}
	digest := *found2
	return name, digest, nil
}

func wfEvidence(h *Host, root string, item jsonx.Value, nonempty bool) ([]byte, error) {
	name, digest, err := wfInventoryRef(item)
	if err != nil {
		return nil, err
	}
	v, err := workflowInside(h, root, name)
	if err != nil {
		return nil, err
	}
	bytesValue, err := wfRead(h, v)
	if err != nil {
		return nil, err
	}
	if nonempty && len(bytesValue) == 0 || hex.EncodeToString(rt.SHA256(bytesValue)) != digest {
		return nil, UsageError{Message: "missing or changed evidence: " + name}
	}
	return bytesValue, nil
}

func wfVerifyFile(h *Host, root string, item jsonx.Value, nonempty bool) error {
	name, digest, err := wfInventoryRef(item)
	if err != nil {
		return err
	}
	path, err := workflowInside(h, root, name)
	if err != nil {
		return err
	}
	info, err := h.Fs.Lstat(path)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	ok := info.Kind != sys.KindFile || nonempty && info.Len == 0
	if !ok {
		v, err := wfFileHash(h, path)
		if err != nil {
			return err
		}
		ok = v != digest
	}
	if ok {
		return UsageError{Message: "missing or changed evidence: " + name}
	}
	return nil
}

func wfInventoryEvidenceJSON(h *Host, root string, item jsonx.Value, nonempty bool) (jsonx.Value, error) {
	bytesValue, err := wfEvidence(h, root, item, nonempty)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := wfParse(bytesValue, boardDisplay(item, "path", ""))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func wfInventoryCaptures(h *Host, root string, result WfInventoryResult) ([]WfInventoryCapture, error) {
	var seen rt.Set[string]
	var capturesValue []WfInventoryCapture
	for _, item := range result.Evidence {
		name := boardDisplay(item, "path", "")
		file, _ := rt.FileNameIn(rt.HostFlavor(), name)
		if result.Status == "passed" && file == "capture.json" && !seen.Has(name) {
			seen.Insert(name)
			raw, err := wfInventoryEvidenceJSON(h, root, item, false)
			if err != nil {
				return nil, err
			}
			capture, err := jsonx.Decode[WfInventoryCapture](raw.Encode())
			if err != nil {
				return nil, UsageError{Message: name + ": invalid capture"}
			}
			if _, _, err := wfInventoryRef(capture.Stdout); err != nil {
				return nil, err
			}
			capturesValue = append(capturesValue, capture)
		} else if err := wfVerifyFile(h, root, item, false); err != nil {
			return nil, err
		}
	}
	slices.SortStableFunc(capturesValue, func(a WfInventoryCapture, b WfInventoryCapture) int {
		if a.Phase < b.Phase {
			return -1
		}
		if a.Phase > b.Phase {
			return 1
		}
		return 0
	})
	return capturesValue, nil
}

func wfInventoryChecks(result WfInventoryResult, scenario jsonx.Value) error {
	var ids rt.Set[string]
	for _, check := range result.Checks {
		ids.Insert(check.ID)
	}
	var expected rt.Set[string]
	for _, check2 := range rulesRows(scenario, "checks") {
		expected.Insert(boardDisplay(check2, "id", ""))
	}
	stale := UsageError{Message: "passing result has stale or incomplete scenario checks"}
	if ids.Len() != len(result.Checks) || ids.Len() != expected.Len() || wfDigest(scenario) != result.ScenarioDigest {
		return stale
	}
	for _, check3 := range result.Checks {
		if !expected.Has(check3.ID) {
			return stale
		}
	}
	return nil
}

func wfVerifyResult(h *Host, root string, result jsonx.Value, suite rt.Map[string, jsonx.Value]) error {
	invalid := UsageError{Message: "invalid collected result or missing raw evidence"}
	row, err := jsonx.Decode[WfInventoryResult](result.Encode())
	if err != nil {
		return invalid
	}
	if !ciIn([]string{"passed", "failed", "blocked"}, row.Status) || row.ScenarioDigest == "" || len(row.Evidence) == 0 {
		return invalid
	}
	if row.RunMetadata != nil {
		if _, _, err := wfInventoryRef(*row.RunMetadata); err != nil {
			return err
		}
	}
	capturesValue, err := wfInventoryCaptures(h, root, row)
	if err != nil {
		return err
	}
	if row.Status != "passed" {
		return nil
	}
	unchecked := UsageError{Message: "passing result lacks input-bound successful checks"}
	if !rt.Equal(row.SchemaVersion, new(uint32(2))) || len(row.Checks) == 0 || !(len(row.Errors) == 0) {
		return unchecked
	}
	for _, check := range row.Checks {
		if !rt.Equal(check.Passed, new(true)) {
			return unchecked
		}
	}
	if row.RunMetadata == nil {
		return UsageError{Message: "missing run metadata"}
	}
	var metadata jsonx.Value = *row.RunMetadata
	meta, err := wfInventoryEvidenceJSON(h, root, metadata, true)
	if err != nil {
		return err
	}
	scenario, ok := suite.Get(row.Scenario)
	if !ok {
		return UsageError{Message: "unknown result scenario"}
	}
	if err := wfInventoryChecks(row, scenario); err != nil {
		return err
	}
	missing := UsageError{Message: "passing result lacks every phase capture"}
	if len(capturesValue) != len(rulesRows(scenario, "prompts")) {
		return missing
	}
	for i := range len(capturesValue) {
		if capturesValue[i].Phase != i+1 {
			return missing
		}
	}
	expected, ok2 := meta.Get("initial_files")
	if !ok2 {
		return UsageError{Message: "missing initial snapshot"}
	}
	for _, capture := range capturesValue {
		if !evalJSONEqual(capture.InputSnapshot, expected) || capture.Status != "completed" || capture.ExitCode != 0 || capture.ScenarioDigest != row.ScenarioDigest {
			return UsageError{Message: "passing result contains failed or mismatched execution"}
		}
		expected = capture.Snapshot
		if err := wfVerifyFile(h, root, capture.Stdout, true); err != nil {
			return err
		}
	}
	return nil
}
