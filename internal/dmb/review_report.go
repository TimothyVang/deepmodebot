package dmb

import (
	"encoding/hex"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvRunID(h *Host) (string, error) {
	bytesValue, err := h.Random.Bytes(16)
	if err != nil {
		return "", UsageError{Message: "cannot generate run id"}
	}
	hValue := hex.EncodeToString(bytesValue)
	timeValue := traceIso(h.Clock.Wall())
	stamp := rt.Replace(rt.Replace(rt.Replace(rt.Replace(timeValue[:26], "-", ""), ":", ""), "T", "-"), ".", "-")
	variant := "89ab"[int(bytesValue[8]%4)]
	uuid := hValue[:8] + "-" + hValue[8:12] + "-4" + hValue[13:16] + "-"
	uuid += string(rune(uint32(uint32(variant))))
	return stamp + "-" + uuid + hValue[17:20] + "-" + hValue[20:32], nil
}

func rvInitial(h *Host, opts RvOptions, path string, corpus jsonx.Value, cases []jsonx.Value, dir string, cli jsonx.Value) jsonx.Value {
	var records []jsonx.Value
	var bindings rt.Map[string, jsonx.Value]
	for _, item := range cases {
		id := boardDisplay(item, "id", "")
		v, _ := item.Get("context")
		bindings.Insert(id, v)
		records = append(records, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "case_id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("pending")}, rt.Tuple2[string, jsonx.Value]{A: "findings", B: tourRows([]jsonx.Value{})}, rt.Tuple2[string, jsonx.Value]{A: "model_requested", B: cockpitStr(opts.Model)}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr("case not started")}}))
	}
	now := traceIso(h.Clock.Wall())
	v2 := rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "created_at", B: cockpitStr(now[:26] + "+00:00")}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "corpus_sha256", B: cockpitStr(reviewScoreDigest(corpus))}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "corpus_path", B: cockpitStr(path)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "artifact_directory", B: cockpitStr(dir)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "model_requested", B: cockpitStr(opts.Model)}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "mode", B: cockpitStr(opts.Mode)}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "cli", B: cli}
	v10 := rt.Tuple2[string, jsonx.Value]{A: "context_bindings", B: rulesObj(bindings)}
	v11 := rt.Tuple2[string, jsonx.Value]{A: "settings", B: modelList(rvSettings())}
	v12 := rt.Tuple2[string, jsonx.Value]{A: "timeout_seconds", B: cockpitNum(opts.Timeout)}
	v, err := jsonx.Parse(pythonJSONFloat(opts.Cost))
	if err != nil {
		v = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, v6, v7, v8, v9, v10, v11, v12, rt.Tuple2[string, jsonx.Value]{A: "max_cost_per_case", B: v}, rt.Tuple2[string, jsonx.Value]{A: "split", B: cockpitStr(opts.Split)}, rt.Tuple2[string, jsonx.Value]{A: "results", B: tourRows(records)}})
}

func rvReportText(initial jsonx.Value, records []jsonx.Value) string {
	fields := decisionFields(initial)
	var models []string
	var sources rt.Map[string, jsonx.Value]
	var coverage rt.Map[string, jsonx.Value]
	for _, row := range records {
		id := boardDisplay(row, "case_id", "")
		v, _ := row.Get("model_observed")
		if found := v.AsString(); found != nil && !ciIn(models, *found) {
			models = append(models, *found)
		}
		v2, _ := row.Get("context_sha256")
		sources.Insert(id, v2)
		v3, ok3 := row.Get("context_files")
		if !ok3 {
			v3 = tourRows([]jsonx.Value{})
		}
		v5 := rt.Tuple2[string, jsonx.Value]{A: "files", B: v3}
		v4, ok4 := row.Get("context_omissions")
		if !ok4 {
			v4 = tourRows([]jsonx.Value{})
		}
		coverage.Insert(id, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, rt.Tuple2[string, jsonx.Value]{A: "omissions", B: v4}}))
	}
	rt.Sort(models)
	fields.Insert("model_observed", modelList(models))
	fields.Insert("context_sources", rulesObj(sources))
	fields.Insert("context_coverage", rulesObj(coverage))
	fields.Insert("results", tourRows(records))
	return prettyJSON(orderedJSON(rulesObj(fields))) + "\n"
}

func rvCheckpoint(h *Host, path, text string, create bool) error {
	if create {
		leave, err := func() (leave bool, err error) {
			parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
			if err != nil {
				return false, UsageError{Message: "output needs a parent directory"}
			}
			if err := f2pMkdir(h, parent); err != nil {
				return false, err
			}
			v, err := rvRunID(h)
			if err != nil {
				return false, err
			}
			tmp := nativeJoin(parent, ".run-"+v+".tmp")
			if err := rvWriteFile(h, tmp, text); err != nil {
				return false, err
			}
			defer func() {
				_ = h.Fs.Remove(tmp)
			}()
			if err := h.Fs.Link(tmp, path); err != nil {
				failure := err.(sys.IoError)
				return false, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
			}
			return true, nil
		}()
		if err != nil {
			return err
		}
		if leave {
			return nil
		}
	}
	for i := range 5 {
		matched := false
		if result := rt.TryUnit(boardReplace(h, path, text, 384)); result.Err != nil {
			if failure, ok := result.Err.(sys.IoError); ok {
				matched = true
				if i == 4 || sys.Target() != sys.Windows {
					return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
				}
			}
		}
		if !matched {
			return nil
		}
	}
	return nil
}

func rvLiveRun(h *Host, root string, opts RvOptions) (int32, string, error) {
	path := wsReal(h, nativeJoin(root, opts.Corpus))
	corpus, err := rvLoadCorpus(h, path)
	if err != nil {
		return 0, "", err
	}
	cases, err := rvSelect(opts, corpus)
	if err != nil {
		return 0, "", err
	}
	scratch, err := rvCheckedPath(h, nativeJoin(root, ".scratch"), root)
	if err != nil {
		return 0, "", err
	}
	var contexts string
	if !(opts.Contexts == "") {
		v, err := rvCheckedPath(h, nativeJoin(root, opts.Contexts), scratch)
		if err != nil {
			return 0, "", err
		}
		contexts = v
	} else {
		if opts.Mode == "enriched" {
			return 0, "", UsageError{Message: "enriched mode requires --context-repos-dir containing the case-pinned repositories"}
		}
		contexts = ""
	}
	runs, err := rvCheckedPath(h, nativeJoin(scratch, "review-runs"), scratch)
	if err != nil {
		return 0, "", err
	}
	v, err := rvRunID(h)
	if err != nil {
		return 0, "", err
	}
	dir := nativeJoin(runs, v)
	var out string
	if opts.Out == "" {
		out = nativeJoin(dir, "run.json")
	} else {
		v2, err := rvCheckedPath(h, nativeJoin(root, opts.Out), runs)
		if err != nil {
			return 0, "", err
		}
		out = v2
	}
	if rt.Try(h.Fs.Lstat(out)).Err == nil {
		return 0, "", UsageError{Message: "run output already exists: " + out}
	}
	if err := f2pMkdir(h, runs); err != nil {
		return 0, "", err
	}
	if err := outcomeSetupDir(h, dir); err != nil {
		return 0, "", err
	}
	runtimeValue, err := rvRuntime(h, root, dir, opts.Model)
	if err != nil {
		return 0, "", err
	}
	report := rvInitial(h, opts, path, corpus, cases, dir, runtimeValue.CLI)
	records := rulesRows(report, "results")
	if err := rvCheckpoint(h, out, rvReportText(report, records), true); err != nil {
		return 0, "", err
	}
	var code int32
	for i := range len(cases) {
		records[i] = tourPut(tourPut(records[i], "status", cockpitStr("interrupted")), "error", cockpitStr("case started without a completed checkpoint"))
		if err := rvCheckpoint(h, out, rvReportText(report, records), false); err != nil {
			return 0, "", err
		}
		records[i] = rvLiveCase(h, cases[i], opts, runtimeValue, dir, contexts)
		if boardDisplay(records[i], "status", "") != "valid" {
			code = 1
		}
		if err := rvCheckpoint(h, out, rvReportText(report, records), false); err != nil {
			return 0, "", err
		}
	}
	return code, out, nil
}

func rvLiveCommand(h *Host, root string, args []string) (int32, string, string) {
	if len(args) == 1 && ciIn([]string{"--help", "-h"}, args[0]) {
		return 0, "Usage: dmb verify-control review-run --model MODEL [--corpus FILE] [--mode diff-only|enriched] [--split calibration|holdout] [--only CASE]... [--context-repos-dir DIR] [--max-cost COST] [--timeout SECONDS] [--out FILE]\n", ""
	}
	opts, err := rvOptions(args)
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "error: " + failure.Message + "\n"
	}
	code, out, err := rvLiveRun(h, root, opts)
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "error: " + failure.Message + "\n"
	}
	return code, out + "\n", ""
}
