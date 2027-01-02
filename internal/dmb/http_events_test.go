package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPEvents_HTTPSSESerializesOptionalUpdateFieldsAndEscapedTextAsASingleDataLine(t *testing.T) {
	h := &Host{}
	h.Stdio = sys.CaptureStdio()
	v2 := new(int32(0))
	v, err := jsonx.Parse(`{"b":2,"a":1}`)
	if err != nil {
		t.Fatal(err)
	}
	event := StreamEvent{Kind: "tool_call", Text: "first\nsecond", Timestamp: "t", ExitCode: v2, TokensIn: 3, ToolInput: v}
	httpEvent(h, "updates", httpUpdateData(event))
	v3, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if v3 != `event: updates
data: {"exit_code":0,"kind":"tool_call","text":"first\nsecond","timestamp":"t","tokens_in":3,"tool_input":{"a":1,"b":2}}

` {
		t.Fatal("assert failed: v3 != `event: updates\ndata: {\"exit_code\":0,\"kind\":\"tool_call\",\"text\":\"first\\nsecond\",\"timestamp\":\"t\",\"tokens_in\":3,\"tool_input\":{\"a\":1,\"b\":2}}\n\n`")
	}
}

func Test_HTTPEvents_HTTPSSEEmitsParsedUpdatesOnlyInWorkerMode(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	h.Stdio = sys.CaptureStdio()
	result := ChildResult{Harness: "codex"}
	childLine(h, &result, "hello", false)
	v, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if v != "" {
		t.Fatal("assert failed: v != \"\"")
	}
	result.Sse = true
	childLine(h, &result, "world", true)
	v2, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "event: updates\ndata: "+httpUpdateData(result.Events[1])+"\n\n" {
		t.Fatal("assert failed: v2 != \"event: updates\\ndata: \" + httpUpdateData(result.Events[1]) + \"\\n\\n\"")
	}
	v3, err := h.Stdio.StderrText()
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "" {
		t.Fatal("assert failed: v3 != \"\"")
	}
}

func Test_HTTPEvents_HTTPSSEGatesOmitFalseAndEmptyFieldsAndRetainOrderedResults(t *testing.T) {
	skip := GateDecision{Action: "allow", Message: "Read-only", Skipped: true}
	if httpGateData(skip) != `{"action":"allow","message":"Read-only","skipped":true}` {
		t.Fatal("assert failed: httpGateData(skip) != `{\"action\":\"allow\",\"message\":\"Read-only\",\"skipped\":true}`")
	}
	retry := GateDecision{Action: "retry", Fingerprint: "f", Results: []GateResult{GateResult{Name: "verify", ExitCode: 1}}}
	if httpGateData(retry) != `{"action":"retry","fingerprint":"f","message":"","results":[{"exit_code":1,"name":"verify","ok":false,"output":""}]}` {
		t.Fatal("assert failed: httpGateData(retry) != `{\"action\":\"retry\",\"fingerprint\":\"f\",\"message\":\"\",\"results\":[{\"exit_code\":1,\"name\":\"verify\",\"ok\":false,\"output\":\"\"}]}`")
	}
}
