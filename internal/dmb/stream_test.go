package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Stream_QuotaFailureTakesPrecedenceOverBoundedRateLimitMarkers(t *testing.T) {
	if classifyFailure("HTTP 429: Five-Hour Limit") != "quota" {
		t.Fatal("assert failed: classifyFailure(\"HTTP 429: Five-Hour Limit\") != \"quota\"")
	}
	if classifyFailure("HTTP 429") != "rate_limit" {
		t.Fatal("assert failed: classifyFailure(\"HTTP 429\") != \"rate_limit\"")
	}
	if classifyFailure("Retry-After") != "rate_limit" {
		t.Fatal("assert failed: classifyFailure(\"Retry-After\") != \"rate_limit\"")
	}
	if classifyFailure("ID 14290") != "error" {
		t.Fatal("assert failed: classifyFailure(\"ID 14290\") != \"error\"")
	}
}

func Test_Stream_StreamPreservesMixedMessageOrderAndNestedToolFields(t *testing.T) {
	line := `{"session_id":"","thread_id":"id","result":"hello","message":{"content":[{"type":"thinking","text":"plan"},{"type":"tool_use","name":"read","input":{"CommandLine":"check","TargetFile":"a"}},{"type":"text","text":"end"}],"usage":{"input_tokens":8,"output_tokens":2}}}`
	events := streamEvents(line, "stamp")
	if len(events) != 6 {
		t.Fatal("assert failed: len(events) != 6")
	}
	if events[0].SessionID != "id" {
		t.Fatal("assert failed: events[0].SessionID != \"id\"")
	}
	if !(events[1].Raw == line && events[1].Text == "hello") {
		t.Fatal("assert failed: !(events[1].Raw == line && events[1].Text == \"hello\")")
	}
	if !(events[2].Kind == "thinking" && events[2].Text == "plan") {
		t.Fatal("assert failed: !(events[2].Kind == \"thinking\" && events[2].Text == \"plan\")")
	}
	if !(events[3].Command == "check" && events[3].FilePath == "a") {
		t.Fatal("assert failed: !(events[3].Command == \"check\" && events[3].FilePath == \"a\")")
	}
	if !(events[3].ToolInput.IsObject() && events[3].ToolName == "read") {
		t.Fatal("assert failed: !(events[3].ToolInput.IsObject() && events[3].ToolName == \"read\")")
	}
	if !(events[4].Text == "end" && events[4].Raw == "") {
		t.Fatal("assert failed: !(events[4].Text == \"end\" && events[4].Raw == \"\")")
	}
	if !(events[5].TokensIn == 8 && events[5].TokensOut == 2) {
		t.Fatal("assert failed: !(events[5].TokensIn == 8 && events[5].TokensOut == 2)")
	}
	for _, event := range events {
		if event.Timestamp != "stamp" {
			t.Fatal("assert failed: event.Timestamp != \"stamp\"")
		}
	}
}

func Test_Stream_StreamHandlesItemCommandsResultsPlainTextAndUnknownObjects(t *testing.T) {
	command := streamEvents(`{"item":{"type":"command_execution","command":"check","aggregated_output":"ok","exit_code":0}}`, "")
	if !(command[0].ToolName == "execute" && rt.Equal(command[0].ExitCode, new(int32(0)))) {
		t.Fatal("assert failed: !(command[0].ToolName == \"execute\" && rt.Equal(command[0].ExitCode, new(int32(0))))")
	}
	if !(command[0].Text == "ok" && command[0].Command == "check") {
		t.Fatal("assert failed: !(command[0].Text == \"ok\" && command[0].Command == \"check\")")
	}
	result := streamEvents(`{"event":"TOOL_RESULT","content":"value","exit_code":2}`, "")
	if !(len(result) == 1 && result[0].Kind == "tool_result" && rt.Equal(result[0].ExitCode, new(int32(2)))) {
		t.Fatal("assert failed: !(len(result) == 1 && result[0].Kind == \"tool_result\" && rt.Equal(result[0].ExitCode, new(int32(2))))")
	}
	tool := streamEvents(`{"type":"tool_call","tool":"read","input":{"TargetFile":"ignored","cmd":"cat"}}`, "")
	if !(tool[0].FilePath == "" && tool[0].Command == "cat") {
		t.Fatal("assert failed: !(tool[0].FilePath == \"\" && tool[0].Command == \"cat\")")
	}
	if streamEvents("plain", "")[0].Text != "plain" {
		t.Fatal("assert failed: streamEvents(\"plain\", \"\")[0].Text != \"plain\"")
	}
	if streamEvents("[]", "")[0].Kind != "text" {
		t.Fatal("assert failed: streamEvents(\"[]\", \"\")[0].Kind != \"text\"")
	}
	if streamEvents("{}", "")[0].Kind != "raw" {
		t.Fatal("assert failed: streamEvents(\"{}\", \"\")[0].Kind != \"raw\"")
	}
}
