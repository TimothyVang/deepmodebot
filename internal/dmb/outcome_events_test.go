package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeEvents_OutcomeTraceTracksHelpersModelsTokenAccountingAndTheLastNonemptyReply(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/run/sessions/sub"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/run/events.jsonl", `{"type":"message_end","message":{"role":"assistant","provider":"z","model":"m","content":[{"type":"text","text":" reply "}],"usage":{"cost":{"total":0.123456},"totalTokens":4}}}
{"type":"tool_denied"}
{"type":"retry_start"}
{"type":"message","message":{"role":"assistant","provider":"z","model":"m","content":[{"type":"text","text":" "}],"usage":{"input":1,"output":2}}}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/run/sessions/sub/probe.jsonl", `{"type":"message","message":{"role":"assistant","provider":"a","model":"m","usage":{"input":2,"output":1,"cacheRead":3,"cost":{"total":"0.2"}},"content":[{"type":"text","text":"helper"},{"type":"tool_use","name":"Read","input":{"path":"x"}}]}}`); err != nil {
		t.Fatal(err)
	}
	trace, err := outcomeReadTrace(h, "/run", true)
	if err != nil {
		t.Fatal(err)
	}
	if !(trace.Reply == "reply" && rt.Equal(trace.Models, []string{"a/m", "z/m"}) && trace.Cost == 0.3235) {
		t.Fatal("assert failed: !(trace.Reply == \"reply\" && rt.Equal(trace.Models, []string{\"a/m\", \"z/m\"}) && trace.Cost == 0.3235)")
	}
	if !(rt.Equal(trace.Tokens, new(13)) && trace.Denials == 1 && trace.Retries == 1) {
		t.Fatal("assert failed: !(rt.Equal(trace.Tokens, new(13)) && trace.Denials == 1 && trace.Retries == 1)")
	}
	if !(len(trace.Calls) == 1 && rt.Equal(hookString(trace.Calls[0], "helper"), new("probe"))) {
		t.Fatal("assert failed: !(len(trace.Calls) == 1 && rt.Equal(hookString(trace.Calls[0], \"helper\"), new(\"probe\")))")
	}
	if err := h.Fs.WriteText("/run/events.jsonl", "invalid\n"); err != nil {
		t.Fatal(err)
	}
	v, err := outcomeReadTrace(h, "/run", true)
	if err != nil {
		t.Fatal(err)
	}
	if v.Tokens != nil {
		t.Fatal("assert failed: v.Tokens != nil")
	}
}
