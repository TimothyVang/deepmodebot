package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type OmpExecResult struct {
	OK           bool
	ExitCode     int32
	TimedOut     bool
	Response     string
	StopReason   *string
	ErrorMessage *string
	Model        *string
	Provider     *string
	Usage        *jsonx.Value
	Stderr       string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *OmpExecResult) SetDefaults() {
	v.ExitCode = 1
}

type OmpStream struct {
	Result    OmpExecResult
	Fallback  []string
	Remaining int
	Skipping  bool
	Clipped   bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *OmpStream) SetDefaults() {
	v.Result = OmpExecResult{ExitCode: 1}
	v.Remaining = 262144
}

func ndjsonField(value jsonx.Value, key string) *string {
	found := value.Lookup(key)
	if found == nil {
		return nil
	}
	if found.IsNull() {
		return nil
	}
	found2 := found.AsString()
	if found2 == nil {
		found2 = new(orderedJSON(*found))
	}
	return new(*found2)
}

func ompMessageContent(state *OmpStream, msg jsonx.Value) {
	if found := msg.Lookup("content"); found != nil {
		if found.IsList() {
			items := found.Items()

			var text strings.Builder
			for i := range len(items) {
				if streamString(items[i], []string{"type"}) == "text" {
					text.WriteString(rt.Or(ndjsonField(items[i], "text"), ""))
				}
			}
			state.Result.Response = text.String()
		} else if found2 := found.AsString(); found2 != nil {
			state.Result.Response = *found2
		}
	}
}

func ndjsonLine(state *OmpStream, raw string) {
	line := rt.Trim(raw)
	if line == "" {
		return
	}
	event, err := jsonx.Parse(line)
	if err != nil {
		if state.Remaining > 0 {
			var clean string
			if strings.HasSuffix(raw, "\r") {
				clean = raw[:len(raw)-1]
			} else {
				clean = raw
			}
			slice := firstChars(clean, state.Remaining)
			for range rt.Chars(slice) {
				state.Remaining--
			}
			state.Fallback = append(state.Fallback, slice)
		}
		return
	}
	kind := streamString(event, []string{"type"})
	if kind == "result" && state.Result.Response == "" {
		state.Result.Response = streamString(event, []string{"result"})
	}
	if kind != "message_end" {
		return
	}
	found := event.Lookup("message")
	if found == nil {
		return
	}
	if streamString(*found, []string{"role"}) != "assistant" {
		return
	}
	ompMessageContent(state, *found)
	if found2 := ndjsonField(*found, "stopReason"); found2 != nil {
		state.Result.StopReason = new(*found2)
	}
	if found3 := ndjsonField(*found, "errorMessage"); found3 != nil {
		state.Result.ErrorMessage = new(*found3)
	}
	if found4 := ndjsonField(*found, "model"); found4 != nil {
		state.Result.Model = new(*found4)
	}
	if found5 := ndjsonField(*found, "provider"); found5 != nil {
		state.Result.Provider = new(*found5)
	}
	usage, _ := found.Get("usage")
	if !usage.IsNull() {
		state.Result.Usage = new(usage)
	}
}

// Discard oversized lines through the next newline without losing later messages.
func ompChunk(state *OmpStream, pending *[]byte, data []byte) {
	start := 0
	for i := range len(data) {
		if data[i] != 10 {
			continue
		}
		if !state.Skipping && len(*pending)+i-start < 16777216 {
			*pending = append(*pending, data[start:i]...)
			ndjsonLine(state, rt.Lossy(*pending))
		}
		state.Skipping = false
		*pending = (*pending)[:0]
		start = i + 1
	}
	if !state.Skipping {
		if len(*pending)+len(data)-start > 16777216 {
			state.Skipping = true
			*pending = (*pending)[:0]
		} else {
			*pending = append(*pending, data[start:len(data)]...)
		}
	}
}

func ompStderr(state *OmpStream, data []byte, finish bool) {
	state.Result.Stderr += rt.Lossy(data)
	if !finish && len(state.Result.Stderr) < 327680 {
		return
	}
	text := state.Result.Stderr
	end := len(text)
	count := 0
	for end > 0 && count < 65536 {
		end--
		for end > 0 && text[end] >= 128 && text[end] < 192 {
			end--
		}
		count++
	}
	if end > 0 {
		state.Clipped = true
	}
	state.Result.Stderr = text[end:len(text)]
	if finish {
		var prefixValue string
		if state.Clipped {
			prefixValue = "[stderr truncated]\n"
		} else {
			prefixValue = ""
		}
		tail := rt.Trim(state.Result.Stderr)
		state.Result.Stderr = prefixValue + tail
	}
}

func ompFinish(state *OmpStream, pending []byte, seconds float64) {
	if !state.Skipping {
		ndjsonLine(state, rt.Lossy(pending))
	}
	if state.Result.Response == "" {
		state.Result.Response = rt.Trim(strings.Join(state.Fallback, "\n"))
	}
	ompStderr(state, []byte(""), true)
	if state.Result.TimedOut {
		message := "omp timed out after " + rt.ShowFloat(seconds) + "s and its process tree was terminated."
		state.Result.ExitCode = 124
		state.Result.StopReason = new("timeout")
		state.Result.ErrorMessage = new(message)
		if !(state.Result.Stderr == "") {
			state.Result.Stderr += "\n"
		}
		state.Result.Stderr += message
	}
	state.Result.OK = state.Result.ExitCode == 0 && rt.Or(state.Result.StopReason, "") != "error"
}
