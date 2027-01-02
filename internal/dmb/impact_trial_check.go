package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func trialObject(h *Host, dir, name string) (jsonx.Value, error) {
	v, err := impactReadObject(h, dir, name)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v == nil {
		return jsonx.Value{}, UsageError{Message: "missing " + name}
	}
	return *v, nil
}

func trialTap(h *Host, dir string, row jsonx.Value) (OutcomeTap, error) {
	v, _ := row.Get("verifier_exit")
	found := v.AsInt64()
	if found == nil {
		return OutcomeTap{}, UsageError{Message: "invalid verifier exit"}
	}
	code := *found
	v2, err := impactReadArtifact(h, dir, "verification.tap")
	if err != nil {
		return OutcomeTap{}, err
	}
	if v2 == nil {
		return OutcomeTap{}, UsageError{Message: "missing verification.tap"}
	}
	data := *v2
	stdout, err := rt.Text(data)
	if err != nil {
		return OutcomeTap{}, UsageError{Message: "invalid UTF-8"}
	}
	return OutcomeTap{Code: code, Stdout: stdout}, nil
}

func trialControl(h *Host, root string, relative, oracle string) (jsonx.Value, error) {
	var controls []OutcomeTap
	for _, label := range []string{"original", "reference"} {
		dir, err := impactEvidenceDirectory(h, root, relative+"/"+label)
		if err != nil {
			return jsonx.Value{}, err
		}
		v, err := trialObject(h, dir, "result.json")
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, err := trialTap(h, dir, v)
		if err != nil {
			return jsonx.Value{}, err
		}
		controls = append(controls, v2)
	}
	v, err := impactControl(oracle, controls[0], controls[1])
	if err != nil {
		return jsonx.Value{}, err
	}
	return tourPut(v, "status", cockpitStr("passed")), nil
}

func trialControls(h *Host, root string, frozen ImpactFrozen) (jsonx.Value, error) {
	relative := frozen.Relative + "/preflight"
	parent, err := impactEvidenceDirectory(h, root, relative)
	if err != nil {
		return jsonx.Value{}, err
	}
	var sessions []string
	v, err := h.Fs.List(parent)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot read preflight evidence"}
	}
	for _, entry := range v {
		if strings.HasPrefix(entry.Name, "check-") {
			sessions = append(sessions, entry.Name)
		}
	}
	rt.Sort(sessions)
	var result jsonx.Value = jsonx.Value{}
	for _, name := range sessions {
		dir, err := impactEvidenceDirectory(h, root, relative+"/"+name)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, err := impactReadObject(h, dir, "summary.json")
		if err != nil {
			return jsonx.Value{}, err
		}
		if v2 == nil {
			continue
		}
		tasks, _ := v2.Get("tasks")
		if boardDisplay(*v2, "manifest", "") != frozen.Digest || len(ompKeys(tasks)) != len(ompKeys(frozen.Cases)) {
			return jsonx.Value{}, UsageError{Message: "control manifest mismatch"}
		}
		for _, id := range ompKeys(frozen.Cases) {
			v3, err := impactTask(frozen, id)
			if err != nil {
				return jsonx.Value{}, err
			}
			oracle := boardDisplay(v3, "oracle", "")
			verified, err := trialControl(h, root, relative+"/"+name+"/"+id, oracle)
			if err != nil {
				return jsonx.Value{}, err
			}
			v4, _ := tasks.Get(id)
			if !evalJSONEqual(verified, v4) {
				return jsonx.Value{}, UsageError{Message: "changed controls"}
			}
		}
		result = tasks
	}
	if result.IsNull() {
		return jsonx.Value{}, UsageError{Message: "no calibrated original and reference"}
	}
	return result, nil
}

func trialTrace(h *Host, folder string, trial ImpactTrial, row jsonx.Value) error {
	trace, err := outcomeReadTrace(h, folder, true)
	if err != nil {
		return err
	}
	v, _ := trial.Settings.Get("confidence_protocol")
	if rt.Equal(v.AsInt64(), new(int64(1))) {
		confidence := outcomeConfidenceValue(trace.Reply)
		v2, _ := row.Get("confidence")
		if !evalJSONEqual(v2, confidence) {
			return UsageError{Message: "confidence changed after verification"}
		}
	}
	usage := outcomeUsage(trace)
	ok4 := trace.Reply == "" || len(trace.Models) != 1 || trace.Models[0] != trial.Model
	if !ok4 {
		v3, _ := row.Get("models")
		ok4 = !rt.Equal(v3, outcomeModelList(trace.Models))
	}
	ok7 := ok4 || !(len(outcomeOutsidePaths(h, trace.Calls, nativeJoin(folder, "project"))) == 0)
	if !ok7 {
		v4, _ := usage.Get("tokens")
		v5, _ := row.Get("tokens")
		ok7 = !rt.Equal(v4, v5)
	}
	if ok7 {
		return UsageError{Message: "unverified or drifted execution record"}
	}
	return nil
}

func trialVerify(h *Host, root, id string) (ImpactTrial, error) {
	trial, err := strategyTrial(h, root, id)
	if err != nil {
		return ImpactTrial{}, err
	}
	path := "evals/impact/corpus.json"
	public := nativeJoin(root, path)
	if !fileExists(h, public) {
		public = nativeJoin(rt.Or(assetsRoot(h), root), path)
	}
	v, err := impactReadCorpus(h, public)
	if err != nil {
		return ImpactTrial{}, err
	}
	excluded, err := impactSummaryArray(v, "expected public controls")
	if err != nil {
		return ImpactTrial{}, err
	}
	var tasks []jsonx.Value
	for _, key := range ompKeys(trial.Frozen.Cases) {
		v2, err := impactTask(trial.Frozen, key)
		if err != nil {
			return ImpactTrial{}, err
		}
		tasks = append(tasks, v2)
	}
	if _, err := impactCases(tourRows(tasks), excluded); err != nil {
		return ImpactTrial{}, err
	}
	controls, err := trialControls(h, root, trial.Frozen)
	if err != nil {
		return ImpactTrial{}, err
	}
	for _, row := range trial.Rows {
		if !strategyClean(row, trial.Model) {
			return ImpactTrial{}, UsageError{Message: "promotion requires independent, clean, completed task pairs"}
		}
		v2, err := isumID(row)
		if err != nil {
			return ImpactTrial{}, err
		}
		folder, err := impactEvidenceDirectory(h, root, trial.Frozen.Relative+"/"+v2)
		if err != nil {
			return ImpactTrial{}, err
		}
		if err := trialTrace(h, folder, trial, row); err != nil {
			return ImpactTrial{}, err
		}
		verdict, _ := controls.Get(boardDisplay(row, "task", ""))
		v3, _ := verdict.Get("reference")
		expected := ompKeys(v3)
		rt.Sort(expected)
		tap, err := trialTap(h, folder, row)
		if err != nil {
			return ImpactTrial{}, err
		}
		if _, err := impactCheckedControl(tap, expected); err != nil {
			return ImpactTrial{}, err
		}
		if tap.Code == 0 != (boardDisplay(row, "status", "") == "passed") {
			return ImpactTrial{}, UsageError{Message: "inconclusive verifier cannot count as a baseline loss"}
		}
	}
	return trial, nil
}
