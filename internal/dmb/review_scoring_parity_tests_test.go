package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvScoringFixture() (jsonx.Value, jsonx.Value, jsonx.Value, error) {
	corpus, err := jsonx.Parse(`{"cases":[
        {"id":"bug","kind":"bug","expected_bugs":["b1","b2"]},
        {"id":"clean","kind":"clean","expected_bugs":[]},
        {"id":"failed","kind":"bug","expected_bugs":["b3"]},
        {"id":"failed-clean","kind":"clean","expected_bugs":[]}] }`)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	raw, err := jsonx.Parse(`{"model_requested":"model-a","model_observed":["provider/model-a"],
        "cli":{"version":"18.19.0","sha256":"cli-hash"},"mode":"diff-only","settings":["--no-tools"],
        "results":[{"case_id":"bug","status":"valid","model_observed":"provider/model-a","findings":[
            {"id":"F1","file":"src/a.py","line":12,"claim":"a behavior is wrong"},
            {"id":"F2","file":"src/a.py","line":30,"claim":"a behavior is wrong"},
            {"id":"F3","file":"src/a.py","line":40,"claim":"a behavior is wrong"}]},
            {"case_id":"clean","status":"valid","findings":[{"id":"F1","file":"src/clean.py","line":12,"claim":"a behavior is wrong"}]},
            {"case_id":"failed","status":"failed","error":"timeout","findings":[]},
            {"case_id":"failed-clean","status":"failed","error":"malformed JSON","findings":[]}]}`)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	run := tourPut(raw, "corpus_sha256", cockpitStr(reviewScoreDigest(corpus)))
	sheet, err := rvWorksheet(run, corpus, "run-hash")
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	cases := rulesRows(sheet, "cases")
	for i := range 2 {
		findings := rulesRows(cases[i], "findings")
		for j := range len(findings) {
			hit := i == 0 && j == 0
			v2 := findings[j]
			var v string
			if hit {
				v = "true_positive"
			} else {
				v = "false_positive"
			}
			row := tourPut(v2, "adjudication", cockpitStr(v))
			if hit {
				row = tourPut(row, "maps_to", cockpitStr("b1"))
			}
			var v3 string
			if hit {
				v3 = "matches b1"
			} else {
				v3 = "unsupported claim"
			}
			findings[j] = tourPut(row, "rationale", cockpitStr(v3))
		}
		cases[i] = tourPut(cases[i], "findings", tourRows(findings))
	}
	return run, tourPut(sheet, "cases", tourRows(cases)), corpus, nil
}

func rvScoringFindings(sheet jsonx.Value, findings []jsonx.Value) jsonx.Value {
	cases := rulesRows(sheet, "cases")
	cases[0] = tourPut(cases[0], "findings", tourRows(findings))
	return tourPut(sheet, "cases", tourRows(cases))
}

func rvPinnedTestCorpus(h *Host) (jsonx.Value, error) {
	v, err := localRepoRoot(h, "")
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := rvLoadCorpus(h, nativeJoin(v, "evals/review/cases-v2.json"))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func Test_ReviewScoringParityTests_ReviewScoringCountsFailedBugsFailedControlsAndRepeatedClaimsSeparately(t *testing.T) {
	run, sheet, corpus, err := rvScoringFixture()
	if err != nil {
		t.Fatal(err)
	}
	score, err := rvScore(run, sheet, corpus, "run-hash")
	if err != nil {
		t.Fatal(err)
	}
	v, err := isumCount(score, "true_positives")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := isumCount(score, "false_positives")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 3 {
		t.Fatal("assert failed: v2 != 3")
	}
	v3, err := isumCount(score, "missed_expected_bugs")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 2 {
		t.Fatal("assert failed: v3 != 2")
	}
	v4, err := isumNumber(score, "bug_recall")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1.0/3.0 {
		t.Fatal("assert failed: v4 != 1.0 / 3.0")
	}
	v5, err := isumNumber(score, "clean_case_false_positive_rate")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 1.0 {
		t.Fatal("assert failed: v5 != 1.0")
	}
	v6, err := isumCount(score, "expected_bug_denominator_including_failures")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 3 {
		t.Fatal("assert failed: v6 != 3")
	}
	v7, err := isumCount(score, "failed_bug_cases")
	if err != nil {
		t.Fatal(err)
	}
	if v7 != 1 {
		t.Fatal("assert failed: v7 != 1")
	}
	v8, err := isumCount(score, "failed_clean_cases")
	if err != nil {
		t.Fatal(err)
	}
	if v8 != 1 {
		t.Fatal("assert failed: v8 != 1")
	}
	invalid, err := jsonx.Parse(`[{"case_id":"failed","error":"timeout"},{"case_id":"failed-clean","error":"malformed JSON"}]`)
	if err != nil {
		t.Fatal(err)
	}
	v9, _ := score.Get("invalid_cases")
	if !evalJSONEqual(v9, invalid) {
		t.Fatal("assert failed: !evalJSONEqual(v9, invalid)")
	}
	findings := rulesRows(rulesRows(sheet, "cases")[0], "findings")
	findings[1] = tourPut(tourPut(findings[1], "maps_to", cockpitStr("b1")), "adjudication", cockpitStr("true_positive"))
	duplicate, err := rvScore(run, rvScoringFindings(sheet, findings), corpus, "run-hash")
	if err != nil {
		t.Fatal(err)
	}
	v10, err := isumCount(duplicate, "true_positives")
	if err != nil {
		t.Fatal(err)
	}
	if v10 != 1 {
		t.Fatal("assert failed: v10 != 1")
	}
	v11, err := isumCount(duplicate, "false_positives")
	if err != nil {
		t.Fatal(err)
	}
	if v11 != 3 {
		t.Fatal("assert failed: v11 != 3")
	}
}

func Test_ReviewScoringParityTests_ReviewScoringRejectsPendingRemovedAddedAndEditedFindings(t *testing.T) {
	run, sheet, corpus, err := rvScoringFixture()
	if err != nil {
		t.Fatal(err)
	}
	cases := rulesRows(sheet, "cases")
	rows := rulesRows(cases[0], "findings")
	var first jsonx.Value = rows[0]
	rows[0] = tourPut(first, "adjudication", cockpitStr(""))
	result := rt.Try(rvScore(run, rvScoringFindings(sheet, rows), corpus, "run-hash"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "pending or unsupported adjudication for bug") {
		t.Fatal("assert failed: !(ok && failure.Message == \"pending or unsupported adjudication for bug\")")
	}
	original, _ := first.Get("finding")
	rows[0] = tourPut(first, "finding", tourPut(original, "claim", cockpitStr("changed")))
	result2 := rt.Try(rvScore(run, rvScoringFindings(sheet, rows), corpus, "run-hash"))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok3 := result2.Err.(UsageError)
	if !(ok3 && failure2.Message == "adjudication changed model finding for bug") {
		t.Fatal("assert failed: !(ok3 && failure2.Message == \"adjudication changed model finding for bug\")")
	}
	rows[0] = first
	invented := tourPut(original, "id", cockpitStr("invented"))
	rows = append(rows, tourPut(tourPut(rows[1], "finding", invented), "finding_sha256", cockpitStr(reviewScoreDigest(invented))))
	if rt.Try(rvScore(run, rvScoringFindings(sheet, rows), corpus, "run-hash")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvScore(run, rvScoringFindings(sheet, rows), corpus, \"run-hash\")).Err == nil")
	}
	if _, ok4 := rt.Pop(&rows); !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if _, ok5 := rt.Pop(&rows); !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if rt.Try(rvScore(run, rvScoringFindings(sheet, rows), corpus, "run-hash")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvScore(run, rvScoringFindings(sheet, rows), corpus, \"run-hash\")).Err == nil")
	}
	missing := tourPut(sheet, "cases", tourRows([]jsonx.Value{cases[1], cases[2], cases[3]}))
	if rt.Try(rvScore(run, missing, corpus, "run-hash")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvScore(run, missing, corpus, \"run-hash\")).Err == nil")
	}
}

func Test_ReviewScoringParityTests_ReviewScoringRefusesDuplicateCasesAndChangesToCaseStatusOrLabels(t *testing.T) {
	run, sheet, corpus, err := rvScoringFixture()
	if err != nil {
		t.Fatal(err)
	}
	cases := rulesRows(sheet, "cases")
	var first jsonx.Value = cases[0]
	cases[0] = tourPut(first, "status", cockpitStr("failed"))
	if rt.Try(rvScore(run, tourPut(sheet, "cases", tourRows(cases)), corpus, "run-hash")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvScore(run, tourPut(sheet, \"cases\", tourRows(cases)), corpus, \"run-hash\")).Err == nil")
	}
	cases[0] = tourPut(first, "expected_bugs", tourRows([]jsonx.Value{}))
	if rt.Try(rvScore(run, tourPut(sheet, "cases", tourRows(cases)), corpus, "run-hash")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvScore(run, tourPut(sheet, \"cases\", tourRows(cases)), corpus, \"run-hash\")).Err == nil")
	}
	cases[0] = first
	cases = append(cases, first)
	results := rulesRows(run, "results")
	results = append(results, results[0])
	duplicate := tourPut(run, "results", tourRows(results))
	result := rt.Try(rvScore(duplicate, tourPut(sheet, "cases", tourRows(cases)), corpus, "run-hash"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "duplicate run case: bug") {
		t.Fatal("assert failed: !(ok && failure.Message == \"duplicate run case: bug\")")
	}
}

func Test_ReviewScoringParityTests_ReviewScoringRejectsInvalidLabelsEvenWithMatchingCorpusHashes(t *testing.T) {
	run, sheet, corpus, err := rvScoringFixture()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		var labels jsonx.Value
		if i == 0 {
			labels = modelList([]string{"b1", "b1"})
		} else {
			labels = modelList([]string{"clean-label"})
		}
		entries := rulesRows(corpus, "cases")
		entries[i] = tourPut(entries[i], "expected_bugs", labels)
		changed := tourPut(corpus, "cases", tourRows(entries))
		digest := cockpitStr(reviewScoreDigest(changed))
		cases := rulesRows(sheet, "cases")
		cases[i] = tourPut(cases[i], "expected_bugs", labels)
		revised := tourPut(tourPut(sheet, "cases", tourRows(cases)), "corpus_sha256", digest)
		bound := tourPut(run, "corpus_sha256", digest)
		result := rt.Try(rvScore(bound, revised, changed, "run-hash"))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		failure, ok := result.Err.(UsageError)
		if !ok {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		if i == 0 {
			if failure.Message != "expected bug labels must be globally unique: bug" {
				t.Fatal("assert failed: failure.Message != \"expected bug labels must be globally unique: bug\"")
			}
		} else if failure.Message != "clean control has expected bug labels: clean" {
			t.Fatal("assert failed: failure.Message != \"clean control has expected bug labels: clean\"")
		}
	}
}

func Test_ReviewScoringParityTests_ReviewScoringBindsModelCLISettingsAndCorpusContents(t *testing.T) {
	run, sheet, corpus, err := rvScoringFixture()
	if err != nil {
		t.Fatal(err)
	}
	changes, err := jsonx.Parse(`{"model_requested":"other","cli":{"sha256":"other"},"settings":["--no-tools","--no-lsp"],"corpus_sha256":"other"}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range ompKeys(changes) {
		v, _ := changes.Get(key)
		changed := tourPut(sheet, key, v)
		result := rt.Try(rvScore(run, changed, corpus, "run-hash"))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok2 := result.Err.(UsageError)
		if !(ok2 && failure.Message == "adjudication does not match exact run/corpus/model/CLI version/mode/settings") {
			t.Fatal("assert failed: !(ok2 && failure.Message == \"adjudication does not match exact run/corpus/model/CLI version/mode/settings\")")
		}
	}
	entries := rulesRows(corpus, "cases")
	entries[0] = tourPut(entries[0], "expected_bugs", modelList([]string{"b1", "b2", "extra"}))
	if rt.Try(rvScore(run, sheet, tourPut(corpus, "cases", tourRows(entries)), "run-hash")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvScore(run, sheet, tourPut(corpus, \"cases\", tourRows(entries)), \"run-hash\")).Err == nil")
	}
}

func Test_ReviewScoringParityTests_ReviewScoringDistinguishesUndefinedPrecisionAndCleanRateFromZeroRecall(t *testing.T) {
	corpus, err := jsonx.Parse(`{"cases":[{"id":"bug","kind":"bug","expected_bugs":["b"]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jsonx.Parse(`{"model_observed":[],"results":[{"case_id":"bug","status":"valid","findings":[]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	run := tourPut(raw, "corpus_sha256", cockpitStr(reviewScoreDigest(corpus)))
	v, err := rvWorksheet(run, corpus, "run-hash")
	if err != nil {
		t.Fatal(err)
	}
	score, err := rvScore(run, v, corpus, "run-hash")
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := score.Get("precision")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v2.IsNull() {
		t.Fatal("assert failed: !v2.IsNull()")
	}
	v3, ok2 := score.Get("clean_case_false_positive_rate")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !v3.IsNull() {
		t.Fatal("assert failed: !v3.IsNull()")
	}
	v4, err := isumNumber(score, "bug_recall")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0.0 {
		t.Fatal("assert failed: v4 != 0.0")
	}
}

func Test_ReviewScoringParityTests_ReviewAdmissionRejectsMissingAndExternalContextsExternalOutputAndSplitLeakage(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.TestProcess()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Random = sys.FixedRandom()
	root, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	requests := []rt.Tuple2[[]string, string]{rt.Tuple2[[]string, string]{A: []string{"--mode", "enriched"}, B: "requires --context-repos-dir"}, rt.Tuple2[[]string, string]{A: []string{"--mode", "enriched", "--context-repos-dir", "evals/review"}, B: "must be beneath"}, rt.Tuple2[[]string, string]{A: []string{"--out", "evals/review/cases-v2.json"}, B: "must be beneath"}, rt.Tuple2[[]string, string]{A: []string{"--split", "holdout", "--only", "pytest-indirect-fixture-param-clean"}, B: "unknown or other-split"}}
	for _, item := range requests {
		args := []string{"--model", "test/model"}
		for _, opt := range item.A {
			args = append(args, opt)
		}
		code, out, errValue := rvLiveCommand(h, root, args)
		if !(code == 2 && out == "" && strings.Contains(errValue, item.B)) {
			t.Fatal("assert failed: !(code == 2 && out == \"\" && strings.Contains(errValue, item.B))")
		}
	}
}

func Test_ReviewScoringParityTests_ReviewAdmissionRejectsInvalidCostsBeforeTryingToLoadACorpus(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Random = sys.FixedRandom()
	for _, capValue := range []string{"nan", "inf", "-inf", "0", "-1"} {
		code, out, errValue := rvLiveCommand(h, "/repo", []string{"--model", "test/model", "--max-cost", capValue, "--corpus", "nonexistent.json"})
		if !(code == 2 && out == "" && strings.Contains(errValue, "positive and finite")) {
			t.Fatal("assert failed: !(code == 2 && out == \"\" && strings.Contains(errValue, \"positive and finite\"))")
		}
	}
}

func Test_ReviewScoringParityTests_ReviewAdmissionRejectsReservedPathsAndCaseInsensitiveCollisionsInThePinnedCorpus(t *testing.T) {
	var corpus jsonx.Value
	{
		{
			h := &Host{}
			h.Fs = sys.SystemFs()
			v, err := rvPinnedTestCorpus(h)
			if err != nil {
				t.Fatal(err)
			}
			corpus = v
		}
	}
	cases := rulesRows(corpus, "cases")
	var first jsonx.Value = cases[0]
	ids, err := jsonx.Parse(`{"values":["../previous","/absolute","C:\\outside","a/b","a\\b",".","","CON","com1",[],null]}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range rulesRows(ids, "values") {
		cases[0] = tourPut(first, "id", id)
		result := rt.TryUnit(rvValidateCorpus(tourPut(corpus, "cases", tourRows(cases))))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "case ids must be portable directory slugs") {
			t.Fatal("assert failed: !(ok && failure.Message == \"case ids must be portable directory slugs\")")
		}
	}
	cases[0] = first
	collision := cockpitStr(rt.AsciiUpper(boardDisplay(first, "id", "")))
	second := tourPut(cases[1], "id", collision)
	cases[1] = second
	result := rt.TryUnit(rvValidateCorpus(tourPut(corpus, "cases", tourRows(cases))))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "duplicate case id") {
		t.Fatal("assert failed: !(ok && failure.Message == \"duplicate case id\")")
	}
}

func Test_ReviewScoringParityTests_ReviewAdmissionBindsForwardBugsToTheOriginalReversePatchContext(t *testing.T) {
	var corpus jsonx.Value
	{
		{
			h := &Host{}
			h.Fs = sys.SystemFs()
			v, err := rvPinnedTestCorpus(h)
			if err != nil {
				t.Fatal(err)
			}
			corpus = v
		}
	}
	cases := rulesRows(corpus, "cases")
	checked := false
	for i := range len(cases) {
		var item jsonx.Value = cases[i]
		if boardDisplay(item, "input_direction", "") != "forward-repair" || boardDisplay(item, "kind", "") != "bug" {
			continue
		}
		if len(rulesRows(item, "expected_bugs")) == 0 {
			t.Fatal("assert failed: (len(rulesRows(item, \"expected_bugs\")) == 0)")
		}
		v, ok := item.Get("context")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		context := tourPut(v, "head", cockpitStr(strings.Repeat("0", 40)))
		cases[i] = tourPut(item, "context", context)
		result := rt.TryUnit(rvValidateCorpus(tourPut(corpus, "cases", tourRows(cases))))
		if result.Err != nil {
			if failure, ok2 := result.Err.(UsageError); ok2 {
				checked = strings.Contains(failure.Message, "immutable forward and reverse")
			}
		}
		break
	}
	if !checked {
		t.Fatal("assert failed: !checked")
	}
}
