package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OmpNdjson_OMPTerminalAssistantContentOverridesResultEventsAndDropsReasoning(t *testing.T) {
	state := OmpStream{Result: OmpExecResult{ExitCode: 1}, Remaining: 262144}
	state.Result.ExitCode = 0
	ndjsonLine(&state, `{"type":"result","result":"early"}`)
	ndjsonLine(&state, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","text":"hidden"},{"type":"text","text":"value="},{"type":"text","text":3}],"model":"fixture","stopReason":"error","usage":{"in":1}}}`)
	ndjsonLine(&state, `{"type":"result","result":"late"}`)
	ompFinish(&state, []byte(nil), 1.0)
	if !(!state.Result.OK && state.Result.Response == "value=3") {
		t.Fatal("assert failed: !(!state.Result.OK && state.Result.Response == \"value=3\")")
	}
	if !(rt.Equal(state.Result.Model, new("fixture")) && state.Result.Usage != nil) {
		t.Fatal("assert failed: !(rt.Equal(state.Result.Model, new(\"fixture\")) && state.Result.Usage != nil)")
	}
}

func Test_OmpNdjson_OMPCarriesPartialUTF8AndPreservesBoundedFallbackOnTimeout(t *testing.T) {
	state := OmpStream{Remaining: 6, Result: OmpExecResult{ExitCode: 1}}
	pending := []byte(nil)
	data := []byte("café\r\nab-break")
	ompChunk(&state, &pending, data[:4])
	ompChunk(&state, &pending, data[4:len(data)])
	state.Result.TimedOut = true
	ompFinish(&state, pending, 0.5)
	if !(state.Result.Response == "café\nab" && state.Result.ExitCode == 124) {
		t.Fatal("assert failed: !(state.Result.Response == \"café\\nab\" && state.Result.ExitCode == 124)")
	}
}
