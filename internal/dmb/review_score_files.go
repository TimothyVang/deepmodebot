package dmb

import (
	"encoding/hex"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvBoundCorpus(h *Host, root string, run jsonx.Value) (jsonx.Value, error) {
	v, _ := run.Get("corpus_path")
	v2, err := rvText(v, "corpus path")
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := rvLoadCorpus(h, nativeJoin(root, v2))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func rvFromFiles(h *Host, root string, run, adjudication string) (jsonx.Value, error) {
	raw, err := wfRead(h, nativeJoin(root, run))
	if err != nil {
		return jsonx.Value{}, err
	}
	data, err := rvParse(raw)
	if err != nil {
		return jsonx.Value{}, err
	}
	sheet, err := rvLoad(h, nativeJoin(root, adjudication))
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := rvBoundCorpus(h, root, data)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := rvScore(data, sheet, v, hex.EncodeToString(rt.SHA256(raw)))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func rvWorksheet(run, corpus jsonx.Value, digest string) (jsonx.Value, error) {
	if err := rvCheckCorpus(run, corpus); err != nil {
		return jsonx.Value{}, err
	}
	cases, err := rvScoringCases(corpus)
	if err != nil {
		return jsonx.Value{}, err
	}
	var observed rt.Set[string]
	var sheets []jsonx.Value
	var seen rt.Set[string]
	v, _ := run.Get("results")
	v2, err := rvArray(v, "run results")
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, result := range v2 {
		v3, _ := result.Get("case_id")
		id, err := rvText(v3, "case id")
		if err != nil {
			return jsonx.Value{}, err
		}
		if !seen.Insert(id) {
			return jsonx.Value{}, UsageError{Message: "duplicate run case: " + id}
		}
		entry, ok3 := cases.Get(id)
		if !ok3 {
			return jsonx.Value{}, UsageError{Message: "unknown case " + id}
		}
		model := boardDisplay(result, "model_observed", "")
		if !(model == "") {
			observed.Insert(model)
		}
		var findings []jsonx.Value
		v4, err := rvOptional(result, "findings")
		if err != nil {
			return jsonx.Value{}, err
		}
		for _, finding := range v4 {
			findings = append(findings, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "finding_sha256", B: cockpitStr(reviewScoreDigest(finding))}, rt.Tuple2[string, jsonx.Value]{A: "finding", B: finding}, rt.Tuple2[string, jsonx.Value]{A: "maps_to", B: jsonx.Value{}}, rt.Tuple2[string, jsonx.Value]{A: "adjudication", B: cockpitStr("")}, rt.Tuple2[string, jsonx.Value]{A: "rationale", B: cockpitStr("")}}))
		}
		v7 := rt.Tuple2[string, jsonx.Value]{A: "case_id", B: cockpitStr(id)}
		v5, _ := result.Get("status")
		v6, err := rvText(v5, "case status")
		if err != nil {
			return jsonx.Value{}, err
		}
		v9 := rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(v6)}
		v8, _ := result.Get("error")
		v11 := rt.Tuple2[string, jsonx.Value]{A: "error", B: v8}
		v10, err := rvOptional(entry, "expected_bugs")
		if err != nil {
			return jsonx.Value{}, err
		}
		sheets = append(sheets, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v7, v9, v11, rt.Tuple2[string, jsonx.Value]{A: "expected_bugs", B: tourRows(v10)}, rt.Tuple2[string, jsonx.Value]{A: "findings", B: tourRows(findings)}}))
	}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "run_sha256", B: cockpitStr(digest)}
	v3, _ := run.Get("corpus_sha256")
	v7 := rt.Tuple2[string, jsonx.Value]{A: "corpus_sha256", B: v3}
	v6, _ := run.Get("model_requested")
	v9 := rt.Tuple2[string, jsonx.Value]{A: "model_requested", B: v6}
	v8, err := jsonx.Parse(jsonx.Encode(slopUnique(observed)))
	if err != nil {
		v8 = jsonx.Value{}
	}
	v11 := rt.Tuple2[string, jsonx.Value]{A: "model_observed", B: v8}
	v10, _ := run.Get("cli")
	v13 := rt.Tuple2[string, jsonx.Value]{A: "cli", B: v10}
	v12, _ := run.Get("mode")
	v15 := rt.Tuple2[string, jsonx.Value]{A: "mode", B: v12}
	v14, _ := run.Get("settings")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v4, v5, v7, v9, v11, v13, v15, rt.Tuple2[string, jsonx.Value]{A: "settings", B: v14}, rt.Tuple2[string, jsonx.Value]{A: "cases", B: tourRows(sheets)}}), nil
}

func rvOutputPath(h *Host, root, out string) (string, error) {
	message := "adjudication output must be under .scratch/review-runs"
	scratch, err := realPath(h, nativeJoin(root, ".scratch/review-runs"))
	if err != nil {
		return "", UsageError{Message: message}
	}
	path, err := realPath(h, nativeJoin(root, out))
	if err != nil {
		return "", UsageError{Message: message}
	}
	v, err := inside(h, scratch, path)
	if err != nil {
		v = true
	}
	ok := v
	if !ok {
		v2, _ := inside(h, path, scratch)
		ok = !v2
	}
	ok2 := ok
	if !ok2 {
		v3, _ := inside(h, scratch, root)
		ok2 = !v3
	}
	if ok2 {
		return "", UsageError{Message: message}
	}
	return path, nil
}

func rvAdjudicate(h *Host, root string, run, out string) (string, error) {
	path, err := rvOutputPath(h, root, out)
	if err != nil {
		return "", err
	}
	raw, err := wfRead(h, nativeJoin(root, run))
	if err != nil {
		return "", err
	}
	data, err := rvParse(raw)
	if err != nil {
		return "", err
	}
	v, err := rvBoundCorpus(h, root, data)
	if err != nil {
		return "", err
	}
	worksheet, err := rvWorksheet(data, v, hex.EncodeToString(rt.SHA256(raw)))
	if err != nil {
		return "", err
	}
	v2, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return "", UsageError{Message: "missing output directory"}
	}
	if err := f2pMkdir(h, v2); err != nil {
		return "", err
	}
	if err := rvWriteFile(h, path, prettyJSON(orderedJSON(worksheet))+"\n"); err != nil {
		return "", err
	}
	return path, nil
}

func rvWriteFile(h *Host, path, body string) error {
	fd, err := h.Fs.OpenMode(path, sys.OpenCreateNew, 384)
	if err != nil {
		failure := err.(sys.IoError)
		var reason string
		if failure.Kind == sys.Exists && sys.Target() == sys.Windows {
			reason = "The file exists. (os error 80)"
		} else {
			reason = gateMapError(failure.Kind)
		}
		return UsageError{Message: path + ": " + reason}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, []byte(body)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	if err := h.Fs.Sync(fd, sys.SyncStable); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}
