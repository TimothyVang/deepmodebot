package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ReviewReliability_ReviewReliabilityCountsOnlyMatchingConsumerObservationsAcrossBothTrials(t *testing.T) {
	commands, err := jsonx.Parse(`[{"type":"json_equals","path":"info.json","pointer":"/name~1id","expected":"A"},{"type":"consumer_verifier","test_id":"label"}]`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := rvArray(commands, "commands")
	if err != nil {
		t.Fatal(err)
	}
	tests, err := rvReceiptTestIds(v)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 1 {
		t.Fatal("assert failed: len(tests) != 1")
	}
	receipt, err := jsonx.Parse(`{"base_outcomes":[[false,true],[true,true]],"head_outcomes":[[true,false],[true,false]]}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := rvReproductionStatus(receipt, 2, tests)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "reproduced" {
		t.Fatal("assert failed: v2 != \"reproduced\"")
	}
	v3, err := rvReproductionStatus(receipt, 2, []rt.Tuple2[int, string]{})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "inconclusive" {
		t.Fatal("assert failed: v3 != \"inconclusive\"")
	}
	fixed, err := jsonx.Parse(`{"base_outcomes":[[false],[false]],"head_outcomes":[[true],[true]]}`)
	if err != nil {
		t.Fatal(err)
	}
	v4, err := rvReproductionStatus(fixed, 1, []rt.Tuple2[int, string]{rt.Tuple2[int, string]{A: 0, B: "label"}})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "fixed" {
		t.Fatal("assert failed: v4 != \"fixed\"")
	}
	flaky, err := jsonx.Parse(`{"base_outcomes":[[true],[false]],"head_outcomes":[[true],[true]]}`)
	if err != nil {
		t.Fatal(err)
	}
	v5, err := rvReproductionStatus(flaky, 1, []rt.Tuple2[int, string]{rt.Tuple2[int, string]{A: 0, B: "label"}})
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "inconclusive" {
		t.Fatal("assert failed: v5 != \"inconclusive\"")
	}
	if rt.Try(rvReproductionStatus(flaky, 2, tests)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvReproductionStatus(flaky, 2, tests)).Err == nil")
	}
	if !(!rvCanonicalPointer("/a~") && !rvCanonicalPointer("a") && !rvCanonicalPointer("/~2")) {
		t.Fatal("assert failed: !(!rvCanonicalPointer(\"/a~\") && !rvCanonicalPointer(\"a\") && !rvCanonicalPointer(\"/~2\"))")
	}
	if !(rvCanonicalPointer("") && rvCanonicalPointer("/~0~1")) {
		t.Fatal("assert failed: !(rvCanonicalPointer(\"\") && rvCanonicalPointer(\"/~0~1\"))")
	}
}

func Test_ReviewReliability_ReviewReliabilityDeduplicatesMappedFindingsAndSkipsUndefinedRatios(t *testing.T) {
	adjudication, err := jsonx.Parse(`{"cases":[{"case_id":"alpha","findings":[{"finding_sha256":"one","adjudication":"true_positive","maps_to":"label"},{"finding_sha256":"two","adjudication":"true_positive","maps_to":"label"},{"finding_sha256":"one","adjudication":"unconfirmed"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	known, err := rvReliabilityFindings(adjudication)
	if err != nil {
		t.Fatal(err)
	}
	if known.Len() != 2 {
		t.Fatal("assert failed: known.Len() != 2")
	}
	v, ok := known.Get(rvReliabilityKey("alpha", "one"))
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	v2, ok2 := known.Get(rvReliabilityKey("alpha", "two"))
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	if value := rvReliabilityRatio(0, 0); !value.IsNull() {
		t.Fatal("assert failed: !value.IsNull()")
	}
	if !rt.Equal(rvReliabilityRatio(1, 2).AsFloat(), new(float64(0.5))) {
		t.Fatal("assert failed: !rt.Equal(rvReliabilityRatio(1, 2).AsFloat(), new(float64(0.5)))")
	}
}

func Test_ReviewReliability_ReviewReliabilityValidatesBlockedReceiptIntegrityAndRejectsDuplicateSubmissions(t *testing.T) {
	plan, err := jsonx.Parse(`{"schema":1,"case_id":"text","finding_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","base":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","head":"cccccccccccccccccccccccccccccccccccccccc","commands":[{"type":"text_contains","path":"label.txt","text":"name"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	run := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "context_bindings", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "text", B: plan}})}})
	v, _ := plan.Get("finding_sha256")
	finding := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "finding_sha256", B: v}, rt.Tuple2[string, jsonx.Value]{A: "adjudication", B: cockpitStr("true_positive")}, rt.Tuple2[string, jsonx.Value]{A: "maps_to", B: cockpitStr("label")}})
	item := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "case_id", B: cockpitStr("text")}, rt.Tuple2[string, jsonx.Value]{A: "findings", B: tourRows([]jsonx.Value{finding})}})
	adjudication := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "cases", B: tourRows([]jsonx.Value{item})}})
	fields := decisionFields(plan)
	fields.Insert("plan_sha256", cockpitStr(reviewScoreDigest(plan)))
	fields.Insert("run_sha256", cockpitStr(reviewScoreDigest(run)))
	fields.Insert("status", cockpitStr("blocked"))
	fields.Insert("actionable", jsonx.Bool(false))
	unsigned := rulesObj(fields)
	receipt := tourPut(unsigned, "receipt_sha256", cockpitStr(reviewScoreDigest(unsigned)))
	v2, err := rvVerifiedStatus(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "blocked" {
		t.Fatal("assert failed: v2 != \"blocked\"")
	}
	if rt.Try(rvVerifiedStatus(tourPut(receipt, "status", cockpitStr("fixed")))).Err == nil {
		t.Fatal("assert failed: rt.Try(rvVerifiedStatus(tourPut(receipt, \"status\", cockpitStr(\"fixed\")))).Err == nil")
	}
	result, err := rvReliabilityMetrics(jsonx.Value{}, run, adjudication, reviewScoreDigest(run), tourRows([]jsonx.Value{receipt}))
	if err != nil {
		t.Fatal(err)
	}
	v3, _ := result.Get("reproduction_coverage")
	if !rt.Equal(v3.AsFloat(), new(float64(1.0))) {
		t.Fatal("assert failed: !rt.Equal(v3.AsFloat(), new(float64(1.0)))")
	}
	v4, _ := result.Get("reproducibility")
	if !rt.Equal(v4.AsFloat(), new(float64(0.0))) {
		t.Fatal("assert failed: !rt.Equal(v4.AsFloat(), new(float64(0.0)))")
	}
	twice := tourRows([]jsonx.Value{receipt, receipt})
	if rt.Try(rvReliabilityMetrics(jsonx.Value{}, run, adjudication, reviewScoreDigest(run), twice)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvReliabilityMetrics(jsonx.Value{}, run, adjudication, reviewScoreDigest(run), twice)).Err == nil")
	}
}

func Test_ReviewReliability_ReviewReliabilityTiesVerifierApprovalToTestIdentityAndReviewRevisions(t *testing.T) {
	verifier, err := jsonx.Parse(`{"schema":1,"script":"check-label","script_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","test_id":"checks-label","finding_sha256":"label","base":"before","head":"after"}`)
	if err != nil {
		t.Fatal(err)
	}
	receipt := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "verifier", B: verifier}, rt.Tuple2[string, jsonx.Value]{A: "verifier_approval_sha256", B: cockpitStr(reviewScoreDigest(verifier))}, rt.Tuple2[string, jsonx.Value]{A: "finding_sha256", B: cockpitStr("label")}, rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr("before")}, rt.Tuple2[string, jsonx.Value]{A: "head", B: cockpitStr("after")}})
	if err := rvValidateConsumerBinding(receipt, []rt.Tuple2[int, string]{rt.Tuple2[int, string]{A: 0, B: "checks-label"}}); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(rvValidateConsumerBinding(receipt, []rt.Tuple2[int, string]{})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(rvValidateConsumerBinding(receipt, []rt.Tuple2[int, string]{})).Err == nil")
	}
	if rt.TryUnit(rvValidateConsumerBinding(receipt, []rt.Tuple2[int, string]{rt.Tuple2[int, string]{A: 0, B: "other-test"}})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(rvValidateConsumerBinding(receipt, []rt.Tuple2[int, string]{rt.Tuple2[int, string]{A: 0, B: \"other-test\"}})).Err == nil")
	}
	changed := tourPut(receipt, "head", cockpitStr("later"))
	if rt.TryUnit(rvValidateConsumerBinding(changed, []rt.Tuple2[int, string]{rt.Tuple2[int, string]{A: 0, B: "checks-label"}})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(rvValidateConsumerBinding(changed, []rt.Tuple2[int, string]{rt.Tuple2[int, string]{A: 0, B: \"checks-label\"}})).Err == nil")
	}
}
