package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type DirectCall struct {
	ID        string      `json:"id,required"`
	Name      string      `json:"name,required"`
	Arguments jsonx.Value `json:"arguments,required"`
}

type DirectStep struct {
	Text   string       `json:"text"`
	Calls  []DirectCall `json:"calls"`
	Input  int64        `json:"input"`
	Output int64        `json:"output"`
}

func directArguments(fnData jsonx.Value) jsonx.Value {
	v, err := jsonx.Parse(boardDisplay(fnData, "arguments", "{}"))
	if err != nil {
		v = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	return v
}

func directDeclarations(kind string, tools []jsonx.Value) jsonx.Value {
	if kind == "gemini" {
		return tourRows([]jsonx.Value{cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "functionDeclarations", B: tourRows(tools)}})})
	}
	var declarations []jsonx.Value
	for _, tool := range tools {
		if kind == "chat" {
			declarations = append(declarations, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("function")}, rt.Tuple2[string, jsonx.Value]{A: "function", B: tool}}))
			continue
		}
		var fields rt.Map[string, jsonx.Value]
		v, _ := tool.Get("name")
		fields.Insert("name", v)
		v2, _ := tool.Get("description")
		fields.Insert("description", v2)
		if kind == "responses" {
			fields.Insert("type", cockpitStr("function"))
		}
		var schema string
		if kind == "responses" {
			schema = "parameters"
		} else {
			schema = "input_schema"
		}
		v3, _ := tool.Get("parameters")
		fields.Insert(schema, v3)
		declarations = append(declarations, rulesObj(fields))
	}
	return tourRows(declarations)
}

func directResponsesInput(turns []jsonx.Value) jsonx.Value {
	var input []jsonx.Value
	for _, turn := range turns {
		role := boardDisplay(turn, "role", "")
		content, _ := turn.Get("content")
		if role == "tool" {
			v2 := rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("function_call_output")}
			v, _ := turn.Get("tool_call_id")
			input = append(input, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, rt.Tuple2[string, jsonx.Value]{A: "call_id", B: v}, rt.Tuple2[string, jsonx.Value]{A: "output", B: content}}))
			continue
		}
		calls := rulesRows(turn, "tool_calls")
		if len(calls) == 0 {
			input = append(input, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr(role)}, rt.Tuple2[string, jsonx.Value]{A: "content", B: content}}))
			continue
		}
		if !(rt.Or(content.AsString(), "") == "") {
			input = append(input, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr("assistant")}, rt.Tuple2[string, jsonx.Value]{A: "content", B: content}}))
		}
		for _, call := range calls {
			funcValue, _ := call.Get("function")
			v4 := rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("function_call")}
			v3, _ := call.Get("id")
			v6 := rt.Tuple2[string, jsonx.Value]{A: "call_id", B: v3}
			v5, _ := funcValue.Get("name")
			v8 := rt.Tuple2[string, jsonx.Value]{A: "name", B: v5}
			v7, _ := funcValue.Get("arguments")
			input = append(input, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v4, v6, v8, rt.Tuple2[string, jsonx.Value]{A: "arguments", B: v7}}))
		}
	}
	return tourRows(input)
}

func directResultBlock(gemini bool, turn jsonx.Value) jsonx.Value {
	content, _ := turn.Get("content")
	if gemini {
		response := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "result", B: content}})
		v, _ := turn.Get("name")
		result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: v}, rt.Tuple2[string, jsonx.Value]{A: "response", B: response}})
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "functionResponse", B: result}})
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("tool_result")}
	v2, _ := turn.Get("tool_call_id")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, rt.Tuple2[string, jsonx.Value]{A: "tool_use_id", B: v2}, rt.Tuple2[string, jsonx.Value]{A: "content", B: content}})
}

func directTurnParts(gemini bool, content string, calls []jsonx.Value) jsonx.Value {
	var parts []jsonx.Value
	if !(content == "") {
		text := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(content)}})
		if !gemini {
			text = tourPut(text, "type", cockpitStr("text"))
		}
		parts = append(parts, text)
	}
	for _, call := range calls {
		funcValue, _ := call.Get("function")
		name, _ := funcValue.Get("name")
		args := directArguments(funcValue)
		if gemini {
			part := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: name}, rt.Tuple2[string, jsonx.Value]{A: "args", B: args}})
			parts = append(parts, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "functionCall", B: part}}))
		} else {
			v2 := rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("tool_use")}
			v, _ := call.Get("id")
			parts = append(parts, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, rt.Tuple2[string, jsonx.Value]{A: "id", B: v}, rt.Tuple2[string, jsonx.Value]{A: "name", B: name}, rt.Tuple2[string, jsonx.Value]{A: "input", B: args}}))
		}
	}
	return tourRows(parts)
}

func directBlockTurns(gemini bool, turns []jsonx.Value) jsonx.Value {
	var key string
	if gemini {
		key = "parts"
	} else {
		key = "content"
	}
	var messages []jsonx.Value
	var pending []jsonx.Value
	// A user array can take subsequent Anthropic results, including after a system turn.
	pendingUser := false
	for _, turn := range turns {
		role := boardDisplay(turn, "role", "")
		if role == "system" {
			continue
		}
		if role == "tool" {
			pending = append(pending, directResultBlock(gemini, turn))
			pendingUser = true
			continue
		}
		if pendingUser {
			messages = append(messages, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr("user")}, rt.Tuple2[string, jsonx.Value]{A: key, B: tourRows(pending)}}))
			pending = []jsonx.Value{}
			pendingUser = false
		}
		calls := rulesRows(turn, "tool_calls")
		content, _ := turn.Get("content")
		if !gemini && len(calls) == 0 {
			if role == "user" && content.IsList() {
				pending = rulesRows(turn, "content")
				pendingUser = true
			} else {
				messages = append(messages, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr(role)}, rt.Tuple2[string, jsonx.Value]{A: "content", B: content}}))
			}
			continue
		}
		var speaker string
		if !gemini {
			speaker = "assistant"
		} else if role == "assistant" {
			speaker = "model"
		} else {
			speaker = "user"
		}
		parts := directTurnParts(gemini, rt.Or(content.AsString(), ""), calls)
		messages = append(messages, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr(speaker)}, rt.Tuple2[string, jsonx.Value]{A: key, B: parts}}))
	}
	if pendingUser {
		messages = append(messages, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr("user")}, rt.Tuple2[string, jsonx.Value]{A: key, B: tourRows(pending)}}))
	}
	return tourRows(messages)
}

func directPayload(kind string, model, system string, turns, tools []jsonx.Value) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("tools", directDeclarations(kind, tools))
	if kind != "gemini" {
		fields.Insert("model", cockpitStr(model))
	}
	switch kind {
	case "gemini":
		text := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(system)}})
		fields.Insert("systemInstruction", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "parts", B: tourRows([]jsonx.Value{text})}}))
		fields.Insert("contents", directBlockTurns(true, turns))
	case "anthropic":
		fields.Insert("system", cockpitStr(system))
		fields.Insert("max_tokens", cockpitNum(4096))
		fields.Insert("messages", directBlockTurns(false, turns))
	case "responses":
		fields.Insert("input", directResponsesInput(turns))
	default:
		fields.Insert("messages", tourRows(turns))
	}
	return rulesObj(fields)
}

func directCall(id string, funcValue jsonx.Value, field string) DirectCall {
	var args jsonx.Value
	if field == "" {
		args = directArguments(funcValue)
	} else {
		v, _ := funcValue.Get(field)
		args = v
	}
	if !args.IsObject() {
		args = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	return DirectCall{ID: id, Name: boardDisplay(funcValue, "name", ""), Arguments: args}
}

func directOpenaiStep(step *DirectStep, parsed jsonx.Value, chat bool) {
	if chat {
		choice, ok := rt.At(rulesRows(parsed, "choices"), 0)
		if !ok {
			return
		}
		msg, ok2 := choice.Get("message")
		if !ok2 {
			return
		}
		step.Text = boardDisplay(msg, "content", "")
		for _, call := range rulesRows(msg, "tool_calls") {
			v2 := boardDisplay(call, "id", "")
			v, _ := call.Get("function")
			step.Calls = append(step.Calls, directCall(v2, v, ""))
		}
		return
	}
	for _, item := range rulesRows(parsed, "output") {
		if boardDisplay(item, "type", "") == "function_call" {
			step.Calls = append(step.Calls, directCall(cockpitAlias(item, "call_id", "id", ""), item, ""))
		} else {
			step.Text += pvParts(item, "content")
		}
	}
	if step.Text == "" {
		step.Text = boardDisplay(parsed, "output_text", "")
	}
}

func directStep(kind string, parsed jsonx.Value) DirectStep {
	var v string
	if kind == "gemini" {
		v = "usageMetadata"
	} else {
		v = "usage"
	}
	usage, _ := parsed.Get(v)
	var input string
	var output string
	switch kind {
	case "gemini":
		input, output = "promptTokenCount", "candidatesTokenCount"
	case "chat":
		input, output = "prompt_tokens", "completion_tokens"
	default:
		input, output = "input_tokens", "output_tokens"
	}
	v2, _ := usage.Get(input)
	v4 := rt.Or(v2.AsInt64(), 0)
	v3, _ := usage.Get(output)
	step := DirectStep{Input: v4, Output: rt.Or(v3.AsInt64(), 0)}
	if kind == "gemini" {
		candidate, ok4 := rt.At(rulesRows(parsed, "candidates"), 0)
		if !ok4 {
			return step
		}
		v5, _ := candidate.Get("content")
		parts := rulesRows(v5, "parts")
		for i := range len(parts) {
			step.Text += boardDisplay(parts[i], "text", "")
			v6, v7 := parts[i].Get("functionCall")
			if result := rt.TryOK(v6, v7, rt.NotFound{}); result.Err == nil {
				step.Calls = append(step.Calls, directCall("gem-"+strconv.Itoa(i), result.Value, "args"))
			}
		}
	} else if kind == "anthropic" {
		for _, block := range rulesRows(parsed, "content") {
			subject := boardDisplay(block, "type", "")
			switch subject {
			case "text":
				step.Text += boardDisplay(block, "text", "")
			case "tool_use":
				step.Calls = append(step.Calls, directCall(boardDisplay(block, "id", ""), block, "input"))
			default:
			}
		}
	} else {
		directOpenaiStep(&step, parsed, kind == "chat")
	}
	return step
}
