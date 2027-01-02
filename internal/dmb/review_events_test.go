package dmb

import (
	"math"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ReviewEvents_ReviewEventsUseTheLastResponseAndAggregateUsageAcrossMessages(t *testing.T) {
	first := `{"type":"message_end","message":{"role":"assistant","model":"local","provider":"fixture","credentialId":"one","stopReason":"stop","usage":{"input":10,"cacheRead":2,"cacheWrite":3,"output":4,"cost":{"total":0.0123456}},"content":[{"type":"text","text":"unfinished"}]}}`
	last := `{"type":"message_end","message":{"role":"assistant","model":"local","provider":"fixture","credentialId":"one","stopReason":"stop","usage":{"input":5,"output":6,"cost":{"total":0.1}},"content":[{"type":"text","text":"{\"findings\":"},{"type":"text","text":"[]}"}]}}`
	row, err := jsonx.Parse(`{"case_id":"demo"}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := rvEvents(&row, first+"\r\n\n"+last, "fixture/local", []string{"one"}, 0); err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(row, "case_id", "") == "demo" && boardDisplay(row, "status", "") == "valid") {
		t.Fatal("assert failed: !(boardDisplay(row, \"case_id\", \"\") == \"demo\" && boardDisplay(row, \"status\", \"\") == \"valid\")")
	}
	v, _ := row.Get("usage_tokens")
	if orderedJSON(v) != `{"input":20,"output":10}` {
		t.Fatal("assert failed: orderedJSON(v) != `{\"input\":20,\"output\":10}`")
	}
	v2, _ := row.Get("usage_cost")
	if !rt.Equal(v2.AsFloat(), new(float64(0.112346))) {
		t.Fatal("assert failed: !rt.Equal(v2.AsFloat(), new(float64(0.112346)))")
	}
	v3, _ := row.Get("findings")
	if orderedJSON(v3) != "[]" {
		t.Fatal("assert failed: orderedJSON(v3) != \"[]\"")
	}
	if !(rvRoundDecimal(2.5, 0) == 2.0 && rvRoundDecimal(3.5, 0) == 4.0) {
		t.Fatal("assert failed: !(rvRoundDecimal(2.5, 0) == 2.0 && rvRoundDecimal(3.5, 0) == 4.0)")
	}
}

func Test_ReviewEvents_ReviewEventsEnforceProvenanceAndRejectToolsOrPartialResponses(t *testing.T) {
	line := `{"type":"message_end","message":{"role":"assistant","model":"local","provider":"fixture","credentialId":"one","stopReason":"stop","content":[{"type":"text","text":"{\"findings\":[]}"}]}}`
	changed := rt.Replace(line, "one", "two")
	result := rt.Try(rvEventParse(line+"\n"+changed, "fixture/local", []string{"one", "two"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "OAuth credential changed within one case") {
		t.Fatal("assert failed: !(ok && failure.Message == \"OAuth credential changed within one case\")")
	}
	if rt.Try(rvEventParse(line, "fixture/other", []string{"one"})).Err == nil {
		t.Fatal("assert failed: rt.Try(rvEventParse(line, \"fixture/other\", []string{\"one\"})).Err == nil")
	}
	if rt.Try(rvEventParse(line, "fixture/local", []string{"two"})).Err == nil {
		t.Fatal("assert failed: rt.Try(rvEventParse(line, \"fixture/local\", []string{\"two\"})).Err == nil")
	}
	var row jsonx.Value = jsonx.Value{}
	result2 := rt.TryUnit(rvEvents(&row, "{\"type\":\"tool_start\"}\n"+line, "fixture/local", []string{"one"}, 0))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "reviewer attempted tool access") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"reviewer attempted tool access\")")
	}
	if boardDisplay(row, "model_observed", "") != "fixture/local" {
		t.Fatal("assert failed: boardDisplay(row, \"model_observed\", \"\") != \"fixture/local\"")
	}
	if row.Lookup("findings") != nil {
		t.Fatal("assert failed: row.Lookup(\"findings\") != nil")
	}
	if rt.TryUnit(rvEvents(&row, rt.Replace(line, "\"stop\"", "\"length\""), "fixture/local", []string{"one"}, 0)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(rvEvents(&row, rt.Replace(line, \"\\\"stop\\\"\", \"\\\"length\\\"\"), \"fixture/local\", []string{\"one\"}, 0)).Err == nil")
	}
	result3 := rt.TryUnit(rvEvents(&row, line, "fixture/local", []string{"one"}, 3))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure3.Message == "omp exited 3") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"omp exited 3\")")
	}
	if rt.Try(rvAddUsage(math.MaxInt, cockpitNum(1))).Err == nil {
		t.Fatal("assert failed: rt.Try(rvAddUsage(math.MaxInt, cockpitNum(1))).Err == nil")
	}
	if rt.Try(rvAddUsage(1, cockpitStr("2"))).Err == nil {
		t.Fatal("assert failed: rt.Try(rvAddUsage(1, cockpitStr(\"2\"))).Err == nil")
	}
}

func Test_ReviewEvents_ReviewFindingsValidateASingleJSONBlockAndTypedEntries(t *testing.T) {
	body := `{"findings":[{"id":"A","file":"header.txt","line":1,"severity":"P2","claim":"label changed","evidence":"label"}]}`
	fenced := "Intro\n```JSON\n" + body + "\n```\nSummary"
	v, err := rvParseFindings(fenced)
	if err != nil {
		t.Fatal(err)
	}
	v3 := orderedJSON(v)
	v2, err := rvParseFindings(body)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != orderedJSON(v2) {
		t.Fatal("assert failed: v3 != orderedJSON(v2)")
	}
	if rt.Try(rvParseFindings(fenced+"\n"+fenced)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvParseFindings(fenced + \"\\n\" + fenced)).Err == nil")
	}
	if rt.Try(rvParseFindings(rt.Replace(body, "P2", "P3"))).Err == nil {
		t.Fatal("assert failed: rt.Try(rvParseFindings(rt.Replace(body, \"P2\", \"P3\"))).Err == nil")
	}
	if rt.Try(rvParseFindings(rt.Replace(body, "\"line\":1", "\"line\":1.5"))).Err == nil {
		t.Fatal("assert failed: rt.Try(rvParseFindings(rt.Replace(body, \"\\\"line\\\":1\", \"\\\"line\\\":1.5\"))).Err == nil")
	}
	if rt.Try(rvParseFindings(`{"findings":[],"extra":true}`)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvParseFindings(`{\"findings\":[],\"extra\":true}`)).Err == nil")
	}
}
