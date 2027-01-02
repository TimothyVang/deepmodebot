package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func pvSettings(fields *rt.Map[string, jsonx.Value], kind string, req CompletionRequest) {
	if req.MaxTokens > 0 {
		var key string
		switch kind {
		case "gemini":
			key = "maxOutputTokens"
		case "responses":
			key = "max_output_tokens"
		default:
			key = "max_tokens"
		}
		fields.Insert(key, cockpitNum(int(req.MaxTokens)))
	} else if kind == "anthropic" {
		fields.Insert("max_tokens", cockpitNum(2048))
	}
	if req.Temperature != nil {
		v, err := jsonx.Parse(jsonx.Encode(*req.Temperature))
		if err != nil {
			v = jsonx.Value{}
		}
		fields.Insert("temperature", v)
	}
}

func pvGemini(req CompletionRequest) jsonx.Value {
	var system []jsonx.Value
	var contents []jsonx.Value
	for _, msg := range req.Messages {
		part := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(msg.Content)}})
		if msg.Role == "system" {
			system = append(system, part)
			continue
		}
		var role string
		if msg.Role == "assistant" || msg.Role == "model" {
			role = "model"
		} else {
			role = "user"
		}
		contents = append(contents, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr(role)}, rt.Tuple2[string, jsonx.Value]{A: "parts", B: tourRows([]jsonx.Value{part})}}))
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("contents", tourRows(contents))
	if !(len(system) == 0) {
		fields.Insert("systemInstruction", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "parts", B: tourRows(system)}}))
	}
	var config rt.Map[string, jsonx.Value]
	pvSettings(&config, "gemini", req)
	if !(config.Len() == 0) {
		fields.Insert("generationConfig", rulesObj(config))
	}
	return rulesObj(fields)
}

func pvPayload(kind, model string, req CompletionRequest) jsonx.Value {
	if kind == "gemini" {
		return pvGemini(req)
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("model", cockpitStr(model))
	var system []string
	var messages []jsonx.Value
	for _, msg := range req.Messages {
		role := msg.Role
		if kind == "anthropic" {
			if role == "system" {
				system = append(system, msg.Content)
				continue
			}
			if role != "assistant" {
				role = "user"
			}
		}
		messages = append(messages, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr(role)}, rt.Tuple2[string, jsonx.Value]{A: "content", B: cockpitStr(msg.Content)}}))
	}
	if !(len(system) == 0) {
		fields.Insert("system", cockpitStr(strings.Join(system, "\n\n")))
	}
	var v string
	if kind == "responses" {
		v = "input"
	} else {
		v = "messages"
	}
	fields.Insert(v, tourRows(messages))
	pvSettings(&fields, kind, req)
	return rulesObj(fields)
}

func pvParts(data jsonx.Value, key string) string {
	var text strings.Builder
	for _, item := range rulesRows(data, key) {
		text.WriteString(boardDisplay(item, "text", ""))
	}
	return text.String()
}

func pvText(kind string, parsed jsonx.Value) string {
	if kind == "anthropic" {
		return pvParts(parsed, "content")
	}
	if kind == "responses" {
		var text strings.Builder
		text.WriteString(boardDisplay(parsed, "output_text", ""))
		if !(text.String() == "") {
			return text.String()
		}
		for _, output := range rulesRows(parsed, "output") {
			text.WriteString(pvParts(output, "content"))
		}
		return text.String()
	}
	if kind == "gemini" {
		candidate, ok := rt.At(rulesRows(parsed, "candidates"), 0)
		if !ok {
			return ""
		}
		v, _ := candidate.Get("content")
		return pvParts(v, "parts")
	}
	choice, ok3 := rt.At(rulesRows(parsed, "choices"), 0)
	if !ok3 {
		return ""
	}
	v2, _ := choice.Get("message")
	return boardDisplay(v2, "content", "")
}

func pvTotal(a, b int64) int64 {
	if b > 0 && a > int64(math.MaxInt64)-b {
		return int64(math.MaxInt64)
	}
	if b < 0 && a < int64(math.MinInt64)-b {
		return int64(math.MinInt64)
	}
	return a + b
}

func pvResult(kind string, provider, model string, parsed jsonx.Value) CompletionResult {
	var v string
	if kind == "gemini" {
		v = "usageMetadata"
	} else {
		v = "usage"
	}
	usage, _ := parsed.Get(v)
	var input string
	var output string
	var total string
	switch kind {
	case "gemini":
		input, output, total = "promptTokenCount", "candidatesTokenCount", "totalTokenCount"
	case "chat":
		input, output, total = "prompt_tokens", "completion_tokens", "total_tokens"
	default:
		input, output, total = "input_tokens", "output_tokens", "total_tokens"
	}
	v2, _ := usage.Get(input)
	prompt := rt.Or(v2.AsInt64(), 0)
	v3, _ := usage.Get(output)
	completion := rt.Or(v3.AsInt64(), 0)
	v4, _ := usage.Get(total)
	found := v4.AsInt64()
	if found == nil {
		found = new(pvTotal(prompt, completion))
	}
	count := *found
	if kind == "anthropic" || kind == "responses" && count == 0 {
		count = pvTotal(prompt, completion)
	}
	return CompletionResult{
		Provider:         provider,
		Model:            model,
		Text:             pvText(kind, parsed),
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      count,
	}
}
