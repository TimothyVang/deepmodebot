package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ReviewScore_ReviewScoringBindsCaseOrderAndObservationsAndKeepsFailedCasesInRecall(t *testing.T) {
	corpus, err := jsonx.Parse(`{"cases":[{"id":"a","kind":"bug","expected_bugs":["margin"]},{"id":"b","kind":"bug","expected_bugs":["size"]},{"id":"c","kind":"clean"},{"id":"d","kind":"clean"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	results, err := jsonx.Parse(`{"model_observed":["demo"],"results":[{"case_id":"a","status":"valid","model_observed":"demo","findings":["margin","margin"]},{"case_id":"b","status":"timeout"},{"case_id":"c","status":"valid"},{"case_id":"d","status":"failed","error":"missing report"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	run := tourPut(results, "corpus_sha256", cockpitStr(reviewScoreDigest(corpus)))
	sheet, err := rvWorksheet(run, corpus, "raw")
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(rvScore(run, sheet, corpus, "raw"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "pending or unsupported adjudication for a") {
		t.Fatal("assert failed: !(ok && failure.Message == \"pending or unsupported adjudication for a\")")
	}
	cases := rulesRows(sheet, "cases")
	finding := rulesRows(cases[0], "findings")
	row := tourPut(tourPut(tourPut(finding[0], "adjudication", cockpitStr("true_positive")), "maps_to", cockpitStr("margin")), "rationale", cockpitStr("Matches expected formatting"))
	cases[0] = tourPut(cases[0], "findings", tourRows([]jsonx.Value{row, row}))
	graded := tourPut(sheet, "cases", tourRows(cases))
	metrics, err := rvScore(run, graded, corpus, "raw")
	if err != nil {
		t.Fatal(err)
	}
	v, _ := metrics.Get("precision")
	if !rt.Equal(v.AsFloat(), new(float64(0.5))) {
		t.Fatal("assert failed: !rt.Equal(v.AsFloat(), new(float64(0.5)))")
	}
	v2, _ := metrics.Get("bug_recall")
	if !rt.Equal(v2.AsFloat(), new(float64(0.5))) {
		t.Fatal("assert failed: !rt.Equal(v2.AsFloat(), new(float64(0.5)))")
	}
	v3, _ := metrics.Get("valid_clean_cases")
	if !rt.Equal(v3.AsInt(), new(1)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsInt(), new(1))")
	}
	if len(rulesRows(metrics, "invalid_cases")) != 2 {
		t.Fatal("assert failed: len(rulesRows(metrics, \"invalid_cases\")) != 2")
	}
	if rt.Try(rvScore(run, graded, corpus, "other")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvScore(run, graded, corpus, \"other\")).Err == nil")
	}
	if rt.Try(rvScore(run, tourPut(graded, "cases", tourRows([]jsonx.Value{})), corpus, "raw")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvScore(run, tourPut(graded, \"cases\", tourRows([]jsonx.Value{})), corpus, \"raw\")).Err == nil")
	}
	cases[0] = tourPut(cases[0], "findings", tourRows([]jsonx.Value{row, tourPut(row, "finding", cockpitStr("size"))}))
	result2 := rt.Try(rvScore(run, tourPut(sheet, "cases", tourRows(cases)), corpus, "raw"))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok5 := result2.Err.(UsageError)
	if !(ok5 && failure2.Message == "adjudication changed model finding for a") {
		t.Fatal("assert failed: !(ok5 && failure2.Message == \"adjudication changed model finding for a\")")
	}
}

func Test_ReviewScore_ReviewScoringRejectsUnsupportedAssignmentsAndReportsUndefinedPrecision(t *testing.T) {
	positive, err := jsonx.Parse(`{"adjudication":"true_positive","maps_to":"margin","rationale":"observed"}`)
	if err != nil {
		t.Fatal(err)
	}
	negative := tourPut(positive, "adjudication", cockpitStr("false_positive"))
	if rt.Try2(rvCount([]jsonx.Value{positive}, []jsonx.Value{}, "sample")).Err == nil {
		t.Fatal("assert failed: rt.Try2(rvCount([]jsonx.Value{positive}, []jsonx.Value{}, \"sample\")).Err == nil")
	}
	if rt.Try2(rvCount([]jsonx.Value{negative}, []jsonx.Value{}, "sample")).Err == nil {
		t.Fatal("assert failed: rt.Try2(rvCount([]jsonx.Value{negative}, []jsonx.Value{}, \"sample\")).Err == nil")
	}
	v, _ := rvMetrics(RvTotals{}).Get("precision")
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
}
