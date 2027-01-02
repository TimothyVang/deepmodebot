package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_TraceParse_TraceParserHandlesUTF8BOMBlankLinesMalformedRowsAndFormatTies(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	path := "/demo.jsonl"
	if err := h.Fs.WriteText(path, "\ufeff\n{\"type\":\"session\"}\r\n\n{\"step_index\":0}\n"); err != nil {
		t.Fatal(err)
	}
	v, err := traceReadRows(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 2 {
		t.Fatal("assert failed: len(v) != 2")
	}
	if rt.Try(traceParse(h, path, "auto")).Err == nil {
		t.Fatal("assert failed: rt.Try(traceParse(h, path, \"auto\")).Err == nil")
	}
	v2, err := traceParse(h, path, "omp")
	if err != nil {
		t.Fatal(err)
	}
	if len(v2.Events) != 0 {
		t.Fatal("assert failed: len(v2.Events) != 0")
	}
	if rt.Try(traceParse(h, path, "unsupported")).Err == nil {
		t.Fatal("assert failed: rt.Try(traceParse(h, path, \"unsupported\")).Err == nil")
	}
	for _, raw := range []string{" \r\n", "[]", "{}\n\n???", "{}"} {
		if err := h.Fs.WriteText(path, raw); err != nil {
			t.Fatal(err)
		}
		if rt.Try(traceParse(h, path, "auto")).Err == nil {
			t.Fatal("assert failed: rt.Try(traceParse(h, path, \"auto\")).Err == nil")
		}
	}
}

func Test_TraceParse_TraceOMPMatchesResultsByIDAndRetainsUnknownAsynchronousExits(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	rows := []string{`{"type":"session"}`, `{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"Plan"},{"type":"toolCall","id":"a","name":"bash","arguments":{"command":"echo first"}},{"type":"toolCall","id":"b","name":"bash","arguments":{"command":"echo second"}}]}}`, `{"type":"message","message":{"role":"toolResult","toolCallId":"b","isError":false,"details":{"async":true},"content":"later"}}`, `{"type":"message","message":{"role":"toolResult","toolCallId":"a","isError":true,"details":{"exitCode":9},"content":[{"text":"first"},{"text":"second"}]}}`, `{"type":"message","message":{"role":"toolResult","toolCallId":"a","isError":false,"content":"duplicate"}}`}
	if err := h.Fs.WriteText("/demo", strings.Join(rows, "\n")); err != nil {
		t.Fatal(err)
	}
	result, err := traceParse(h, "/demo", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if !(result.Format == "omp" && result.AssistantTexts[0] == "Plan" && len(result.Events) == 2) {
		t.Fatal("assert failed: !(result.Format == \"omp\" && result.AssistantTexts[0] == \"Plan\" && len(result.Events) == 2)")
	}
	if !(result.Events[0].Index == 1 && rt.Equal(result.Events[0].ExitCode, new(int32(9)))) {
		t.Fatal("assert failed: !(result.Events[0].Index == 1 && rt.Equal(result.Events[0].ExitCode, new(int32(9))))")
	}
	if !rt.Equal(result.Events[0].OutputHash, new(workerDigest("first\nsecond"))) {
		t.Fatal("assert failed: !rt.Equal(result.Events[0].OutputHash, new(workerDigest(\"first\\nsecond\")))")
	}
	if !(result.Events[1].ExitCode == nil && rt.Equal(result.Events[1].OutputHash, new(workerDigest("later")))) {
		t.Fatal("assert failed: !(result.Events[1].ExitCode == nil && rt.Equal(result.Events[1].OutputHash, new(workerDigest(\"later\"))))")
	}
	errorValue, err := jsonx.Parse("{\"isError\":true}")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(traceMessageExit(workerExit(true, errorValue, "Process exited with code -7"), false), new(int32(-7))) {
		t.Fatal("assert failed: !rt.Equal(traceMessageExit(workerExit(true, errorValue, \"Process exited with code -7\"), false), new(int32(-7)))")
	}
}

func Test_TraceParse_TraceClaudeKeepsBackgroundAndInterruptedResultsSeparateFromTerminalExits(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	rows := []string{`{"type":"assistant","message":{"content":"Planning"}}`, `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"PowerShell","input":{"command":"echo demo"}},{"type":"tool_use","id":"b","name":"Bash","input":{"command":"echo async","run_in_background":true}},{"type":"tool_use","id":"c","name":"Bash","input":{"command":"echo stop"}}]}}`, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true,"content":"Exit code 4\nfailed"},{"type":"tool_result","tool_use_id":"b","is_error":false,"content":"started"}]}}`, `{"type":"user","toolUseResult":{"interrupted":true},"message":{"content":[{"type":"tool_result","tool_use_id":"c","is_error":false,"content":"interrupted"}]}}`}
	if err := h.Fs.WriteText("/demo", strings.Join(rows, "\n")); err != nil {
		t.Fatal(err)
	}
	result, err := traceParse(h, "/demo", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if !(result.Format == "claude" && len(result.Events) == 3 && result.AssistantTexts[0] == "Planning") {
		t.Fatal("assert failed: !(result.Format == \"claude\" && len(result.Events) == 3 && result.AssistantTexts[0] == \"Planning\")")
	}
	if !(result.Events[0].Tool == "PowerShell" && rt.Equal(result.Events[0].ExitCode, new(int32(4)))) {
		t.Fatal("assert failed: !(result.Events[0].Tool == \"PowerShell\" && rt.Equal(result.Events[0].ExitCode, new(int32(4))))")
	}
	if !(result.Events[1].ExitCode == nil && result.Events[1].OutputHash != nil) {
		t.Fatal("assert failed: !(result.Events[1].ExitCode == nil && result.Events[1].OutputHash != nil)")
	}
	if !(result.Events[2].ExitCode == nil && result.Events[2].OutputHash != nil) {
		t.Fatal("assert failed: !(result.Events[2].ExitCode == nil && result.Events[2].OutputHash != nil)")
	}
}

func Test_TraceParse_WorkerAndTraceViewsShareCallsWhilePreservingExitWidthsAndMissingIDs(t *testing.T) {
	v, err := jsonx.Parse(`{"type":"session","message":{"role":"assistant","content":"ignore"}}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := jsonx.Parse(`{"type":"message","message":{"role":"assistant","content":[{"type":"toolCall","name":"bash","arguments":{"command":"no-id"}},{"type":"toolCall","name":"other","arguments":{"command":"ignore"}},{"type":"toolCall","name":"bash","id":"a","arguments":{"command":"first"}},{"type":"toolCall","name":"bash","id":"a","arguments":{"command":"last"}},{"type":"toolCall","name":"bash","id":"b","arguments":{"command":"text"}}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	v3, err := jsonx.Parse(`{"type":"message","message":{"role":"toolResult","toolCallId":"a","details":{"exitCode":4294967298},"content":"result"}}`)
	if err != nil {
		t.Fatal(err)
	}
	v4, err := jsonx.Parse(`{"type":"message","message":{"role":"toolResult","toolCallId":"b","isError":true,"content":"Process exited with code 4294967298"}}`)
	if err != nil {
		t.Fatal(err)
	}
	rows := []jsonx.Value{v, v2, v3, v4}
	trace := traceMessages(rows, "omp")
	worker := workerMessages(rows, true)
	if !(len(trace.AssistantTexts) == 0 && len(trace.Events) == 4 && len(worker) == 4) {
		t.Fatal("assert failed: !(len(trace.AssistantTexts) == 0 && len(trace.Events) == 4 && len(worker) == 4)")
	}
	if !(trace.Events[0].Command == "no-id" && worker[0].Digest == "") {
		t.Fatal("assert failed: !(trace.Events[0].Command == \"no-id\" && worker[0].Digest == \"\")")
	}
	if !(trace.Events[1].OutputHash == nil && worker[1].Exit == nil) {
		t.Fatal("assert failed: !(trace.Events[1].OutputHash == nil && worker[1].Exit == nil)")
	}
	if !(trace.Events[2].Command == "last" && rt.Equal(trace.Events[2].ExitCode, new(int32(2)))) {
		t.Fatal("assert failed: !(trace.Events[2].Command == \"last\" && rt.Equal(trace.Events[2].ExitCode, new(int32(2))))")
	}
	if !(trace.Events[3].ExitCode == nil && trace.Events[3].OutputHash != nil) {
		t.Fatal("assert failed: !(trace.Events[3].ExitCode == nil && trace.Events[3].OutputHash != nil)")
	}
	if !(rt.Equal(worker[2].Exit, new(int64(4294967298))) && rt.Equal(worker[3].Exit, new(int64(4294967298)))) {
		t.Fatal("assert failed: !(rt.Equal(worker[2].Exit, new(int64(4294967298))) && rt.Equal(worker[3].Exit, new(int64(4294967298))))")
	}
}

func Test_TraceParse_TraceAntigravityInfersExitsOnlyForCompleteBatches(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	rows := []string{`{"content":"Checking","tool_calls":[{"name":"run_command","args":{"CommandLine":"echo test"}}]}`, `{"content":"status\nCommand exited with code -5.\nnoise\nCommand output:\r\ndemo"}`, `{"tool_calls":[{"name":"run_command","args":{"CommandLine":"echo x"}},{"name":"run_command","args":{"CommandLine":"echo y"}}]}`, `{"content":"Command exited with code 0."}`, `{"source":"MODEL","type":"PLANNER_RESPONSE","content":"Review"}`, `{"content":"Command exited with code 0."}`}
	if err := h.Fs.WriteText("/demo", strings.Join(rows, "\n")); err != nil {
		t.Fatal(err)
	}
	result, err := traceParse(h, "/demo", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if !(result.Format == "antigravity" && len(result.AssistantTexts) == 2 && len(result.Events) == 3) {
		t.Fatal("assert failed: !(result.Format == \"antigravity\" && len(result.AssistantTexts) == 2 && len(result.Events) == 3)")
	}
	if !(rt.Equal(result.Events[0].ExitCode, new(int32(-5))) && rt.Equal(result.Events[0].OutputHash, new(workerDigest("demo")))) {
		t.Fatal("assert failed: !(rt.Equal(result.Events[0].ExitCode, new(int32(-5))) && rt.Equal(result.Events[0].OutputHash, new(workerDigest(\"demo\"))))")
	}
	if !(result.Events[1].ExitCode == nil && result.Events[2].OutputHash == nil) {
		t.Fatal("assert failed: !(result.Events[1].ExitCode == nil && result.Events[2].OutputHash == nil)")
	}
}
