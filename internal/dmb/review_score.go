package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rvReceipt(item jsonx.Value, result, entry jsonx.Value, id string) (string, []jsonx.Value, []jsonx.Value, error) {
	v, _ := result.Get("status")
	status, err := rvText(v, "case status")
	if err != nil {
		return "", nil, nil, err
	}
	ok4 := boardDisplay(item, "status", "") != status
	if !ok4 {
		v2, _ := item.Get("error")
		v3, _ := result.Get("error")
		ok4 = !evalJSONEqual(v2, v3)
	}
	if ok4 {
		return "", nil, nil, UsageError{Message: "adjudication changed run status or error for " + id}
	}
	expected, err := rvOptional(entry, "expected_bugs")
	if err != nil {
		return "", nil, nil, err
	}
	v4, _ := item.Get("expected_bugs")
	v5, err := rvArray(v4, "expected_bugs")
	if err != nil {
		return "", nil, nil, err
	}
	if !evalJSONEqual(tourRows(v5), tourRows(expected)) {
		return "", nil, nil, UsageError{Message: "adjudication changed expected labels for " + id}
	}
	originals, err := rvOptional(result, "findings")
	if err != nil {
		return "", nil, nil, err
	}
	v6, _ := item.Get("findings")
	findings, err := rvArray(v6, "findings")
	if err != nil {
		return "", nil, nil, err
	}
	if len(originals) != len(findings) {
		return "", nil, nil, UsageError{Message: "adjudication changed finding count for " + id}
	}
	for i := range len(findings) {
		var row jsonx.Value = findings[i]
		message := "adjudication changed model finding for " + id
		found, ok7 := row.Get("finding")
		if !ok7 {
			return "", nil, nil, UsageError{Message: message}
		}
		if !evalJSONEqual(found, originals[i]) || boardDisplay(row, "finding_sha256", "") != reviewScoreDigest(originals[i]) {
			return "", nil, nil, UsageError{Message: message}
		}
	}
	return status, expected, findings, nil
}

func rvCount(findings, expected []jsonx.Value, id string) (int, int, error) {
	var mapped rt.Set[string]
	for _, row := range findings {
		target, _ := row.Get("maps_to")
		if rt.Trim(boardDisplay(row, "rationale", "")) == "" {
			return 0, 0, UsageError{Message: "pending or unsupported adjudication for " + id}
		}
		subject := boardDisplay(row, "adjudication", "")
		switch subject {
		case "true_positive":
			if !rt.Contains(expected, target) {
				return 0, 0, UsageError{Message: "true positive must map to an expected bug in " + id}
			}
			v, err := rvText(target, "bug label")
			if err != nil {
				return 0, 0, err
			}
			mapped.Insert(v)
		case "false_positive":
			if !target.IsNull() {
				return 0, 0, UsageError{Message: "false positive must not map to an expected bug in " + id}
			}
		default:
			return 0, 0, UsageError{Message: "pending or unsupported adjudication for " + id}
		}
	}
	// A repeated match adds no evidence and still consumes one prediction.
	return mapped.Len(), len(findings) - mapped.Len(), nil
}

type RvTotals struct {
	Tp            int
	Fp            int
	Expected      int
	Clean         int
	CleanFp       int
	ValidExpected int
	ValidClean    int
	FailedBug     int
	FailedClean   int
	Invalid       []jsonx.Value
}

func rvAdd(totals *RvTotals, item jsonx.Value, result, entry jsonx.Value, id string) error {
	status, expected, findings, err := rvReceipt(item, result, entry, id)
	if err != nil {
		return err
	}
	bug := boardDisplay(entry, "kind", "") == "bug"
	if bug {
		totals.Expected += len(expected)
	} else {
		totals.Clean++
	}
	if status != "valid" {
		if !(len(findings) == 0) {
			return UsageError{Message: "failed case " + id + " must not contain findings"}
		}
		if bug {
			totals.FailedBug++
		} else {
			totals.FailedClean++
		}
		errorValue := boardDisplay(result, "error", "")
		v2 := rt.Tuple2[string, jsonx.Value]{A: "case_id", B: cockpitStr(id)}
		var v string
		if errorValue == "" {
			v = status
		} else {
			v = errorValue
		}
		totals.Invalid = append(totals.Invalid, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(v)}}))
		return nil
	}
	if bug {
		totals.ValidExpected += len(expected)
	} else {
		totals.ValidClean++
	}
	tp, fp, err := rvCount(findings, expected, id)
	if err != nil {
		return err
	}
	totals.Tp += tp
	totals.Fp += fp
	if !bug && fp != 0 {
		totals.CleanFp++
	}
	return nil
}

func rvMetrics(tValue RvTotals) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "true_positives", B: cockpitNum(tValue.Tp)}, rt.Tuple2[string, jsonx.Value]{A: "false_positives", B: cockpitNum(tValue.Fp)}, rt.Tuple2[string, jsonx.Value]{A: "missed_expected_bugs", B: cockpitNum(tValue.Expected - tValue.Tp)}, rt.Tuple2[string, jsonx.Value]{A: "precision", B: rvReliabilityRatio(tValue.Tp, tValue.Tp+tValue.Fp)}, rt.Tuple2[string, jsonx.Value]{A: "bug_recall", B: rvReliabilityRatio(tValue.Tp, tValue.Expected)}, rt.Tuple2[string, jsonx.Value]{A: "clean_case_false_positive_rate", B: rvReliabilityRatio(tValue.CleanFp, tValue.ValidClean)}, rt.Tuple2[string, jsonx.Value]{A: "expected_bug_denominator_including_failures", B: cockpitNum(tValue.Expected)}, rt.Tuple2[string, jsonx.Value]{A: "valid_expected_bug_denominator", B: cockpitNum(tValue.ValidExpected)}, rt.Tuple2[string, jsonx.Value]{A: "valid_true_positives", B: cockpitNum(tValue.Tp)}, rt.Tuple2[string, jsonx.Value]{A: "clean_case_attempts", B: cockpitNum(tValue.Clean)}, rt.Tuple2[string, jsonx.Value]{A: "valid_clean_cases", B: cockpitNum(tValue.ValidClean)}, rt.Tuple2[string, jsonx.Value]{A: "failed_bug_cases", B: cockpitNum(tValue.FailedBug)}, rt.Tuple2[string, jsonx.Value]{A: "failed_clean_cases", B: cockpitNum(tValue.FailedClean)}, rt.Tuple2[string, jsonx.Value]{A: "invalid_cases", B: tourRows(tValue.Invalid)}})
}

func rvCheckCorpus(run, corpus jsonx.Value) error {
	if boardDisplay(run, "corpus_sha256", "") != reviewScoreDigest(corpus) {
		return UsageError{Message: "current corpus differs from the corpus bound to the run"}
	}
	return nil
}

func rvScore(run jsonx.Value, adjudication, corpus jsonx.Value, digest string) (jsonx.Value, error) {
	bound := rt.Equal(hookString(adjudication, "run_sha256"), new(digest))
	for _, key := range []string{"model_requested", "model_observed", "cli", "mode", "settings", "corpus_sha256"} {
		v, _ := adjudication.Get(key)
		v2, _ := run.Get(key)
		if !evalJSONEqual(v, v2) {
			bound = false
		}
	}
	if !bound {
		return jsonx.Value{}, UsageError{Message: "adjudication does not match exact run/corpus/model/CLI version/mode/settings"}
	}
	if err := rvCheckCorpus(run, corpus); err != nil {
		return jsonx.Value{}, err
	}
	results, err := rvOptional(run, "results")
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := adjudication.Get("cases")
	rows, err := rvArray(v, "adjudication cases")
	if err != nil {
		return jsonx.Value{}, err
	}
	order := "adjudication must contain exactly one row for every run case in order"
	if len(rows) != len(results) {
		return jsonx.Value{}, UsageError{Message: order}
	}
	for i := range len(rows) {
		v2, _ := rows[i].Get("case_id")
		v3, _ := results[i].Get("case_id")
		if !evalJSONEqual(v2, v3) {
			return jsonx.Value{}, UsageError{Message: order}
		}
	}
	cases, err := rvScoringCases(corpus)
	if err != nil {
		return jsonx.Value{}, err
	}
	totals := RvTotals{}
	var seen rt.Set[string]
	for i := range len(results) {
		v2, _ := results[i].Get("case_id")
		id, err := rvText(v2, "case id")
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
		if err := rvAdd(&totals, rows[i], results[i], entry, id); err != nil {
			return jsonx.Value{}, err
		}
	}
	return rvMetrics(totals), nil
}
