package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LiveOutput_LiveUpdatesPrintToolDetailsAndTrimmedStatusWithoutDuplicatingTheAnswer(t *testing.T) {
	if updateLine(StreamEvent{Kind: "tool_call", ToolName: "bash", Command: "cargo test", FilePath: "a", ToolInput: jsonx.Value{}}) != "[tool] bash cargo test" {
		t.Fatal("assert failed: updateLine(StreamEvent{Kind: \"tool_call\", ToolName: \"bash\", Command: \"cargo test\", FilePath: \"a\", ToolInput: jsonx.Value{}}) != \"[tool] bash cargo test\"")
	}
	if updateLine(StreamEvent{Kind: "tool_call", FilePath: "a", ToolInput: jsonx.Value{}}) != "[tool] tool a" {
		t.Fatal("assert failed: updateLine(StreamEvent{Kind: \"tool_call\", FilePath: \"a\", ToolInput: jsonx.Value{}}) != \"[tool] tool a\"")
	}
	if updateLine(StreamEvent{Kind: "status", Text: "  working  ", ToolInput: jsonx.Value{}}) != "[status] working" {
		t.Fatal("assert failed: updateLine(StreamEvent{Kind: \"status\", Text: \"  working  \", ToolInput: jsonx.Value{}}) != \"[status] working\"")
	}
	if updateLine(StreamEvent{Kind: "text", Text: "hello", ToolInput: jsonx.Value{}}) != "" {
		t.Fatal("assert failed: updateLine(StreamEvent{Kind: \"text\", Text: \"hello\", ToolInput: jsonx.Value{}}) != \"\"")
	}
	if truncateChars("é猫!", 2) != "é猫..." {
		t.Fatal("assert failed: truncateChars(\"é猫!\", 2) != \"é猫...\"")
	}
	if truncateChars("é猫", 2) != "é猫" {
		t.Fatal("assert failed: truncateChars(\"é猫\", 2) != \"é猫\"")
	}
}

func Test_LiveOutput_GateSummariesPreserveFailureOrder(t *testing.T) {
	decision := GateDecision{
		Action:  "retry",
		Results: []GateResult{GateResult{Name: "slop", OK: true}, GateResult{Name: "spec"}, GateResult{Name: "verify"}},
	}
	if gateLine(decision) != "[gate] action=retry (1/3 ok, failed: spec, verify)" {
		t.Fatal("assert failed: gateLine(decision) != \"[gate] action=retry (1/3 ok, failed: spec, verify)\"")
	}
	if gateLine(GateDecision{Action: "skip"}) != "[gate] action=skip (0/0 ok)" {
		t.Fatal("assert failed: gateLine(GateDecision{Action: \"skip\"}) != \"[gate] action=skip (0/0 ok)\"")
	}
}

func Test_LiveOutput_LiveJSONEmbedsVerdictObjectsAndEscapesUserContent(t *testing.T) {
	result := LiveResult{
		ThreadID:     "thread",
		RunID:        "run",
		Status:       "success",
		Answer:       "a\n\"b\"",
		GateVerdicts: []string{"{\"attempt\":1}"},
		TotalTokens:  11,
	}
	doc, err := jsonx.Parse(resultJSON(result))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := doc.Get("answer")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsString(), new(result.Answer)) {
		t.Fatal("assert failed: !rt.Equal(v.AsString(), new(result.Answer))")
	}
	v2, ok2 := doc.Get("route")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2, jsonx.Value{}) {
		t.Fatal("assert failed: !rt.Equal(v2, jsonx.Value{})")
	}
	v3, ok3 := doc.Get("ok")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3, jsonx.Bool(true)) {
		t.Fatal("assert failed: !rt.Equal(v3, jsonx.Bool(true))")
	}
	v4, ok4 := doc.Get("gate_verdicts")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	v5, ok5 := v4.At(0)
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	v6, ok6 := v5.Get("attempt")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v6.AsInt64(), new(int64(1))) {
		t.Fatal("assert failed: !rt.Equal(v6.AsInt64(), new(int64(1)))")
	}
}
