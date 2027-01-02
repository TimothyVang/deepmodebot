package dmb

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wfInventoryFixture(h *Host, root string, name, text string) (jsonx.Value, error) {
	if err := h.Fs.WriteText(nativeJoin(root, name), text); err != nil {
		return jsonx.Value{}, err
	}
	return wfcFile(name, hex.EncodeToString(rt.SHA256([]byte(text)))), nil
}

func Test_WorkflowInventoryTests_WorkflowInventoryValidatesPinnedPathsAndReportsPendingAndInvalidJourneys(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	here := nativeJoin(root, "evals/workflows")
	runs := nativeJoin(root, ".scratch/workflows")
	if err := h.Fs.MakeDirAll(nativeJoin(here, "sources")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(nativeJoin(here, "seeds")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(here, "seeds/start.json"), `{"seed.txt":"initial"}`); err != nil {
		t.Fatal(err)
	}
	scenario := `{"scenarios":[{"id":"demo","runner":"local","seed":"start","prompts":["work"],"checks":[{"id":"check"}],"artifacts":["result.txt"]}]}`
	if err := h.Fs.WriteText(nativeJoin(here, "scenarios.json"), scenario); err != nil {
		t.Fatal(err)
	}
	commit := strings.Repeat("a", 40)
	source := rt.Replace(`{"commit":"PIN","repository":"example/tools","prefix":"suite/","truncated":false,"files":[{"path":"agents/demo.md","size":5},{"path":"unrelated"}]}`, "PIN", commit)
	upstream := nativeJoin(here, "sources/"+wfPlugin+".json")
	if err := h.Fs.WriteText(upstream, source); err != nil {
		t.Fatal(err)
	}
	matrix := rt.Replace(rt.Replace(`{"schema_version":1,"entries":[{"id":"SOURCE:agents/demo.md","upstream":"SOURCE","path":"agents/demo.md","commit":"PIN","source_url":"https://github.com/example/tools/blob/PIN/suite/agents/demo.md","disposition":"mapped","distribution":"shipped","limits":"local route","routes":["route.md"],"scenarios":["demo"],"state":"mapped","evidence":[]}]}`, "PIN", commit), "SOURCE", wfPlugin)
	path := nativeJoin(here, "matrix.json")
	if err := h.Fs.WriteText(path, matrix); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(workflowValidate(h, root))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "missing local route: route.md") {
		t.Fatal("assert failed: !(ok && failure.Message == \"missing local route: route.md\")")
	}
	if err := h.Fs.WriteText(nativeJoin(root, "route.md"), "route"); err != nil {
		t.Fatal(err)
	}
	v, err := workflowValidate(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := workflowReport(h, root)
	if err != nil {
		t.Fatal(err)
	}
	v3, ok2 := v2.Get("local_journeys")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v4, ok3 := v3.Get("passed_per_attempt")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !v4.IsNull() {
		t.Fatal("assert failed: !v4.IsNull()")
	}
	for _, name := range []string{"b", "a"} {
		dir := nativeJoin(runs, name)
		if err := h.Fs.MakeDirAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(nativeJoin(dir, "run.json"), `{"scenario":"demo"}`); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText(nativeJoin(runs, "b/result.json"), "{}"); err != nil {
		t.Fatal(err)
	}
	report, err := workflowReport(h, root)
	if err != nil {
		t.Fatal(err)
	}
	journeys, ok4 := report.Get("local_journeys")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	v5, ok5 := journeys.Get("attempts_including_pending")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.AsInt(), new(2)) {
		t.Fatal("assert failed: !rt.Equal(v5.AsInt(), new(2))")
	}
	v6, ok6 := journeys.Get("by_scenario")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	v7, ok7 := v6.Get("demo")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v7, modelList([]string{"pending", "invalid"})) {
		t.Fatal("assert failed: !rt.Equal(v7, modelList([]string{\"pending\", \"invalid\"}))")
	}
	v8, ok8 := journeys.Get("passed_per_attempt")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v8.AsFloat(), new(float64(0.0))) {
		t.Fatal("assert failed: !rt.Equal(v8.AsFloat(), new(float64(0.0)))")
	}
	if len(rulesRows(journeys, "invalid_evidence")) != 1 {
		t.Fatal("assert failed: len(rulesRows(journeys, \"invalid_evidence\")) != 1")
	}
	if err := h.Fs.WriteText(path, rt.Replace(matrix, `"disposition":"mapped"`, `"disposition":"missing"`)); err != nil {
		t.Fatal(err)
	}
	var errorValue string
	subject := rt.Try(workflowValidate(h, root))
	matched := false
	if subject.Err != nil {
		if failure2, ok9 := subject.Err.(UsageError); ok9 {
			matched = true
			errorValue = failure2.Message
		}
	}
	if !matched {
		errorValue = ""
	}
	if errorValue != "shipped "+wfPlugin+" workflow must be mapped: "+wfPlugin+":agents/demo.md" {
		t.Fatal("assert failed: errorValue != \"shipped \" + wfPlugin + \" workflow must be mapped: \" + wfPlugin + \":agents/demo.md\"")
	}
	if err := h.Fs.WriteText(upstream, rt.Replace(source, "false", "true")); err != nil {
		t.Fatal(err)
	}
	if rt.Try(workflowValidate(h, root)).Err == nil {
		t.Fatal("assert failed: rt.Try(workflowValidate(h, root)).Err == nil")
	}
}

func Test_WorkflowInventoryTests_WorkflowVerificationRequiresAnOrderedChainOfCapturesWithMatchingChecksAndStdout(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	if err := h.Fs.MakeDirAll(nativeJoin(root, "first")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(nativeJoin(root, "second")); err != nil {
		t.Fatal(err)
	}
	scenario, err := jsonx.Parse(`{"prompts":["one","two"],"checks":[{"id":"build"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	var suite rt.Map[string, jsonx.Value]
	suite.Insert("demo", scenario)
	digest := cockpitStr(wfDigest(scenario))
	meta, err := wfInventoryFixture(h, root, "run.json", `{"initial_files":{"x":1}}`)
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := wfInventoryFixture(h, root, "stdout.log", "successful output")
	if err != nil {
		t.Fatal(err)
	}
	first, err := jsonx.Parse(`{"phase":1,"input_snapshot":{"x":1},"snapshot":{"x":2},"exit_code":0,"status":"completed"}`)
	if err != nil {
		t.Fatal(err)
	}
	one := tourPut(tourPut(first, "stdout", stdout), "scenario_digest", digest)
	second := tourPut(one, "phase", cockpitNum(2))
	v, ok := one.Get("snapshot")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	two := tourPut(second, "input_snapshot", v)
	ref1, err := wfInventoryFixture(h, root, "first/capture.json", one.Encode())
	if err != nil {
		t.Fatal(err)
	}
	ref2, err := wfInventoryFixture(h, root, "second/capture.json", two.Encode())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jsonx.Parse(`{"status":"passed","scenario":"demo","checks":[{"id":"build","passed":true}],"schema_version":2}`)
	if err != nil {
		t.Fatal(err)
	}
	row := tourPut(tourPut(raw, "scenario_digest", digest), "run_metadata", meta)
	result := tourPut(row, "evidence", tourRows([]jsonx.Value{ref2, ref1}))
	if err := wfVerifyResult(h, root, result, suite); err != nil {
		t.Fatal(err)
	}
	partial := tourPut(row, "evidence", tourRows([]jsonx.Value{ref1}))
	result2 := rt.TryUnit(wfVerifyResult(h, root, partial, suite))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure.Message == "passing result lacks every phase capture") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"passing result lacks every phase capture\")")
	}
	changed := tourPut(result, "scenario_digest", cockpitStr("stale"))
	result3 := rt.TryUnit(wfVerifyResult(h, root, changed, suite))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure2, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure2.Message == "passing result has stale or incomplete scenario checks") {
		t.Fatal("assert failed: !(ok3 && failure2.Message == \"passing result has stale or incomplete scenario checks\")")
	}
	if err := h.Fs.WriteText(nativeJoin(root, "stdout.log"), "edited"); err != nil {
		t.Fatal(err)
	}
	result4 := rt.TryUnit(wfVerifyResult(h, root, result, suite))
	if result4.Err == nil {
		t.Fatal("assert failed: result4.Err == nil")
	}
	failure3, ok4 := result4.Err.(UsageError)
	if !(ok4 && failure3.Message == "missing or changed evidence: stdout.log") {
		t.Fatal("assert failed: !(ok4 && failure3.Message == \"missing or changed evidence: stdout.log\")")
	}
	if err := h.Fs.WriteText(nativeJoin(root, "stdout.log"), "successful output"); err != nil {
		t.Fatal(err)
	}
	bad, err := wfInventoryFixture(h, root, "second/capture.json", second.Encode())
	if err != nil {
		t.Fatal(err)
	}
	broken := tourPut(row, "evidence", tourRows([]jsonx.Value{ref1, bad}))
	result5 := rt.TryUnit(wfVerifyResult(h, root, broken, suite))
	if result5.Err == nil {
		t.Fatal("assert failed: result5.Err == nil")
	}
	failure4, ok5 := result5.Err.(UsageError)
	if !(ok5 && failure4.Message == "passing result contains failed or mismatched execution") {
		t.Fatal("assert failed: !(ok5 && failure4.Message == \"passing result contains failed or mismatched execution\")")
	}
}

func Test_WorkflowInventoryTests_WorkflowFailedResultsStillRequireGenuineEvidenceAndRejectLinks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	item, err := wfInventoryFixture(h, root, "raw", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jsonx.Parse(`{"status":"failed","scenario":"demo","scenario_digest":"scenario"}`)
	if err != nil {
		t.Fatal(err)
	}
	result := tourPut(raw, "evidence", tourRows([]jsonx.Value{item}))
	var suite rt.Map[string, jsonx.Value]
	if err := wfVerifyResult(h, root, result, suite); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(wfVerifyFile(h, root, item, true)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(wfVerifyFile(h, root, item, true)).Err == nil")
	}
	if err := h.Fs.Symlink(nativeJoin(root, "raw"), nativeJoin(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(wfVerifyFile(h, root, tourPut(item, "path", cockpitStr("alias")), false)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(wfVerifyFile(h, root, tourPut(item, \"path\", cockpitStr(\"alias\")), false)).Err == nil")
	}
	if err := h.Fs.WriteText(nativeJoin(root, "raw"), "edit"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(wfVerifyResult(h, root, result, suite)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(wfVerifyResult(h, root, result, suite)).Err == nil")
	}
}
