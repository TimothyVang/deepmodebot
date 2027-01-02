package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ReviewReproduceTests_ReviewRegressionPlansRequireExactOperatorApprovalAndOneMatchingValidFinding(t *testing.T) {
	finding, err := jsonx.Parse(`{"title":"The save button has the wrong label"}`)
	if err != nil {
		t.Fatal(err)
	}
	sha := reviewScoreDigest(finding)
	base := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	head := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	v2 := rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "case_id", B: cockpitStr("label")}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "finding_sha256", B: cockpitStr(sha)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr(base)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "head", B: cockpitStr(head)}
	v, err := jsonx.Parse(`{"type":"text_contains","path":"label.txt","text":"Save"}`)
	if err != nil {
		t.Fatal(err)
	}
	plan := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, v6, rt.Tuple2[string, jsonx.Value]{A: "commands", B: tourRows([]jsonx.Value{v})}})
	binding := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr(base)}, rt.Tuple2[string, jsonx.Value]{A: "head", B: cockpitStr(head)}})
	bindings := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "label", B: binding}})
	row := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "case_id", B: cockpitStr("label")}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("valid")}, rt.Tuple2[string, jsonx.Value]{A: "findings", B: tourRows([]jsonx.Value{finding})}})
	record := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "results", B: tourRows([]jsonx.Value{row})}, rt.Tuple2[string, jsonx.Value]{A: "context_bindings", B: bindings}})
	approval := reviewScoreDigest(plan)
	fields, err := rvApprovedPlan(plan, approval, record)
	if err != nil {
		t.Fatal(err)
	}
	v7, ok := fields.Get("status")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v7, cockpitStr("blocked")) {
		t.Fatal("assert failed: !rt.Equal(v7, cockpitStr(\"blocked\"))")
	}
	legacy, err := jsonx.Parse(`{"type":"python_compiles","path":"labels.py"}`)
	if err != nil {
		t.Fatal(err)
	}
	v8, err := rvReceiptTestIds([]jsonx.Value{legacy})
	if err != nil {
		t.Fatal(err)
	}
	if len(v8) != 0 {
		t.Fatal("assert failed: len(v8) != 0")
	}
	oldPlan := tourPut(plan, "commands", tourRows([]jsonx.Value{legacy}))
	result := rt.Try(rvApprovedPlan(oldPlan, reviewScoreDigest(oldPlan), record))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok2 := result.Err.(UsageError)
	if !(ok2 && failure.Message == "use go_compiles with a standalone Go source") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"use go_compiles with a standalone Go source\")")
	}
	if rt.Try(rvApprovedPlan(plan, "incorrect", record)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvApprovedPlan(plan, \"incorrect\", record)).Err == nil")
	}
	duplicate := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "results", B: tourRows([]jsonx.Value{row, row})}, rt.Tuple2[string, jsonx.Value]{A: "context_bindings", B: bindings}})
	if rt.Try(rvApprovedPlan(plan, approval, duplicate)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvApprovedPlan(plan, approval, duplicate)).Err == nil")
	}
}

func Test_ReviewReproduceTests_ReviewSnapshotAcceptsOnlyRegularBlobsWithCanonicalCaseDistinctPaths(t *testing.T) {
	var paths rt.Set[string]
	oid := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	path, hash, mode, err := rvReproEntry("100644 blob "+oid+"\tlabels/Title.txt", &paths)
	if err != nil {
		t.Fatal(err)
	}
	if !(path == "labels/Title.txt" && hash == oid && mode == 420) {
		t.Fatal("assert failed: !(path == \"labels/Title.txt\" && hash == oid && mode == 420)")
	}
	if rt.Try3(rvReproEntry("100644 blob "+oid+"\tlabels/title.txt", &paths)).Err == nil {
		t.Fatal("assert failed: rt.Try3(rvReproEntry(\"100644 blob \" + oid + \"\\tlabels/title.txt\", &paths)).Err == nil")
	}
	if rt.Try3(rvReproEntry("120000 blob "+oid+"\tlink", &paths)).Err == nil {
		t.Fatal("assert failed: rt.Try3(rvReproEntry(\"120000 blob \" + oid + \"\\tlink\", &paths)).Err == nil")
	}
	if rt.Try3(rvReproEntry("100644 blob "+oid+"\t../other", &paths)).Err == nil {
		t.Fatal("assert failed: rt.Try3(rvReproEntry(\"100644 blob \" + oid + \"\\t../other\", &paths)).Err == nil")
	}
}

func Test_ReviewReproduceTests_ReviewRegressionOptionsAcceptInlineValuesButRejectUnknownOrIncompleteSwitches(t *testing.T) {
	run, flags, err := rvReproOptions([]string{"--repo=demo", "review.json", "--timeout", "1.5"})
	if err != nil {
		t.Fatal(err)
	}
	if run != "review.json" {
		t.Fatal("assert failed: run != \"review.json\"")
	}
	v, ok := flags.Get("--repo")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "demo" {
		t.Fatal("assert failed: v != \"demo\"")
	}
	v2, ok2 := flags.Get("--timeout")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "1.5" {
		t.Fatal("assert failed: v2 != \"1.5\"")
	}
	if rt.Try2(rvReproOptions([]string{"review.json", "--unknown"})).Err == nil {
		t.Fatal("assert failed: rt.Try2(rvReproOptions([]string{\"review.json\", \"--unknown\"})).Err == nil")
	}
	if rt.Try2(rvReproOptions([]string{"review.json", "--repo", "--timeout", "3"})).Err == nil {
		t.Fatal("assert failed: rt.Try2(rvReproOptions([]string{\"review.json\", \"--repo\", \"--timeout\", \"3\"})).Err == nil")
	}
}

func Test_ReviewReproduceTests_ReviewRegressionJSONChecksDistinguishNumbersAndEnforceCanonicalPointers(t *testing.T) {
	command, err := jsonx.Parse(`{"type":"json_equals","path":"options.json","pointer":"/theme","expected":"light"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rvJSONEquals([]byte(`{"theme":"light"}`), command) {
		t.Fatal("assert failed: !rvJSONEquals([]byte(`{\"theme\":\"light\"}`), command)")
	}
	if rvJSONEquals([]byte(`{"theme":"dark"}`), command) {
		t.Fatal("assert failed: rvJSONEquals([]byte(`{\"theme\":\"dark\"}`), command)")
	}
	if rvJSONEquals([]byte("invalid JSON"), command) {
		t.Fatal("assert failed: rvJSONEquals([]byte(\"invalid JSON\"), command)")
	}
	v, err := jsonx.Parse("[1]")
	if err != nil {
		t.Fatal(err)
	}
	if rvPointer(v, "/00") != nil {
		t.Fatal("assert failed: rvPointer(v, \"/00\") != nil")
	}
}
