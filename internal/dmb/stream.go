package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type StreamEvent struct {
	Kind      string
	Text      string
	ToolName  string
	ToolInput jsonx.Value
	Command   string
	FilePath  string
	ExitCode  *int32
	SessionID string
	TokensIn  int64
	TokensOut int64
	Raw       string
	Timestamp string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *StreamEvent) SetDefaults() {
	v.ToolInput = jsonx.Value{}
}

func classifyFailure(text string) string {
	quota := compileRule("(?i)usage limit|weekly limit|five[- ]hour limit|5[- ]hour limit|session limit|insufficient_quota|quota exceeded|credit balance")
	if findRule(quota, text, 0) != nil {
		return "quota"
	}
	rate := compileRule("(?i)\\b429\\b|rate[- ]limit|too many requests|overloaded_error|retry[- ]after")
	if findRule(rate, text, 0) != nil {
		return "rate_limit"
	}
	return "error"
}

func streamString(obj jsonx.Value, keys []string) string {
	for _, key := range keys {
		found := obj.Lookup(key)
		if found == nil {
			continue
		}
		value := rt.Or(found.AsString(), "")
		if !(value == "") {
			return value
		}
	}
	return ""
}

func streamExit(obj jsonx.Value) *int32 {
	found := obj.Lookup("exit_code")
	if found == nil {
		return nil
	}
	found2 := found.AsInt64()
	if found2 == nil {
		return nil
	}
	return new(int32(*found2))
}

func streamTool(obj jsonx.Value, nested bool) StreamEvent {
	var name string
	if nested {
		name = streamString(obj, []string{"name"})
	} else {
		name = streamString(obj, []string{"name", "tool"})
	}
	input, _ := obj.Get("input")
	command := streamString(input, []string{"command", "CommandLine", "cmd"})
	paths := []string{"file_path", "path", "Path"}
	if nested {
		paths = append(paths, "TargetFile")
	}
	filePath := streamString(input, paths)
	return StreamEvent{Kind: "tool_call", ToolName: name, Command: command, FilePath: filePath, ToolInput: input}
}

func streamMessage(msg jsonx.Value, out *[]StreamEvent) {
	if found := msg.Lookup("content"); found != nil && found.IsList() {
		items := found.Items()
		for i := range len(items) {
			kind := rt.AsciiLower(streamString(items[i], []string{"type"}))
			switch kind {
			case "text", "thinking":
				var text string
				if kind == "thinking" {
					text = streamString(items[i], []string{"thinking", "text"})
				} else {
					text = streamString(items[i], []string{"text"})
				}
				if !(text == "") {
					*out = append(*out, StreamEvent{Kind: kind, Text: text, ToolInput: jsonx.Value{}})
				}
			case "tool_use", "tool_call":
				*out = append(*out, streamTool(items[i], true))
			default:
			}
		}
	}
	if found2 := msg.Lookup("usage"); found2 != nil {
		v, _ := found2.Get("input_tokens")
		tokensIn := rt.Or(v.AsInt64(), 0)
		v2, _ := found2.Get("output_tokens")
		tokensOut := rt.Or(v2.AsInt64(), 0)
		if tokensIn > 0 || tokensOut > 0 {
			*out = append(*out, StreamEvent{Kind: "usage", TokensIn: tokensIn, TokensOut: tokensOut, ToolInput: jsonx.Value{}})
		}
	}
}

func streamEvents(line, stamp string) []StreamEvent {
	obj, err := jsonx.Parse(line)
	if err != nil {
		obj = jsonx.Value{}
	}
	if !obj.IsObject() {
		return []StreamEvent{StreamEvent{Kind: "text", Text: line, Raw: line, Timestamp: stamp, ToolInput: jsonx.Value{}}}
	}
	var out []StreamEvent
	sessionID := streamString(obj, []string{"session_id", "conversation_id", "thread_id"})
	if !(sessionID == "") {
		out = append(out, StreamEvent{Kind: "session", SessionID: sessionID, ToolInput: jsonx.Value{}})
	}
	kind := rt.AsciiLower(streamString(obj, []string{"type", "event"}))
	text := streamString(obj, []string{"result", "text", "delta", "content"})
	if !(text == "") && kind != "tool_result" {
		out = append(out, StreamEvent{Kind: "text", Text: text, Raw: line, ToolInput: jsonx.Value{}})
	}
	if found := obj.Lookup("message"); found != nil {
		streamMessage(*found, &out)
	}
	if found2 := obj.Lookup("item"); found2 != nil {
		subject := rt.AsciiLower(streamString(*found2, []string{"type"}))
		switch subject {
		case "agent_message", "message":
			body := streamString(*found2, []string{"text"})
			if !(body == "") {
				out = append(out, StreamEvent{Kind: "text", Text: body, ToolInput: jsonx.Value{}})
			}
		case "command_execution":
			out = append(out, StreamEvent{
				Kind:      "tool_call",
				ToolName:  "execute",
				Command:   streamString(*found2, []string{"command"}),
				Text:      streamString(*found2, []string{"aggregated_output"}),
				ExitCode:  streamExit(*found2),
				ToolInput: jsonx.Value{},
			})
		default:
		}
	}
	switch kind {
	case "tool_use", "tool_call":
		out = append(out, streamTool(obj, false))
	case "tool_result":
		out = append(out, StreamEvent{
			Kind:      "tool_result",
			ToolName:  streamString(obj, []string{"name", "tool"}),
			Text:      streamString(obj, []string{"content", "output"}),
			ExitCode:  streamExit(obj),
			ToolInput: jsonx.Value{},
		})
	default:
	}
	if len(out) == 0 {
		out = append(out, StreamEvent{Kind: "raw", Raw: line, ToolInput: jsonx.Value{}})
	}
	for i := range len(out) {
		out[i].Timestamp = stamp
	}
	return out
}

func parseStreamLine(h *Host, harness, line string) []StreamEvent {
	return streamEvents(line, rt.FormatTime(h.Clock.Wall()))
}
