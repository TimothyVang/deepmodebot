package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_DirectDialectsTest_DirectProviderRequestsPreserveToolDeclarationsAndAdjacentResults(t *testing.T) {
	sample, err := jsonx.Parse(`{
        "tools":[{"name":"sum","description":"Add","parameters":{"type":"object"}}],
        "turns":[{"role":"system","content":"policy"},{"role":"user","content":"request"},
            {"role":"assistant","content":"calculating","tool_calls":[
                {"id":"a","function":{"name":"sum","arguments":"{\"n\":2}"}},
                {"id":"b","function":{"name":"sum","arguments":"bad"}}]},
            {"role":"tool","tool_call_id":"a","name":"sum","content":"2"},
            {"role":"tool","tool_call_id":"b","name":"sum","content":"0"}]
    }`)
	if err != nil {
		t.Fatal(err)
	}
	tools := rulesRows(sample, "tools")
	turns := rulesRows(sample, "turns")
	chat := directPayload("chat", "m", "policy", turns, tools)
	v, _ := chat.Get("messages")
	v2, _ := sample.Get("turns")
	if !evalJSONEqual(v, v2) {
		t.Fatal("assert failed: !evalJSONEqual(v, v2)")
	}
	v3, _ := chat.Get("tools")
	if orderedJSON(v3) != `[{"function":{"description":"Add","name":"sum","parameters":{"type":"object"}},"type":"function"}]` {
		t.Fatal("assert failed: orderedJSON(v3) != `[{\"function\":{\"description\":\"Add\",\"name\":\"sum\",\"parameters\":{\"type\":\"object\"}},\"type\":\"function\"}]`")
	}
	responses, err := jsonx.Parse(`{
        "model":"m","tools":[{"type":"function","name":"sum","description":"Add","parameters":{"type":"object"}}],
        "input":[{"role":"system","content":"policy"},{"role":"user","content":"request"},
                {"role":"assistant","content":"calculating"},
                {"type":"function_call","call_id":"a","name":"sum","arguments":"{\"n\":2}"},
                {"type":"function_call","call_id":"b","name":"sum","arguments":"bad"},
                {"type":"function_call_output","call_id":"a","output":"2"},
                {"type":"function_call_output","call_id":"b","output":"0"}]
    }`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(directPayload("responses", "m", "policy", turns, tools), responses) {
		t.Fatal("assert failed: !evalJSONEqual(directPayload(\"responses\", \"m\", \"policy\", turns, tools), responses)")
	}
	anthropic, err := jsonx.Parse(`{
        "model":"m","max_tokens":4096,"system":"policy",
        "tools":[{"name":"sum","description":"Add","input_schema":{"type":"object"}}],
        "messages":[{"role":"user","content":"request"},
            {"role":"assistant","content":[{"type":"text","text":"calculating"},
                {"type":"tool_use","id":"a","name":"sum","input":{"n":2}},
                {"type":"tool_use","id":"b","name":"sum","input":{}}]},
            {"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"2"},
                {"type":"tool_result","tool_use_id":"b","content":"0"}]}]
    }`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(directPayload("anthropic", "m", "policy", turns, tools), anthropic) {
		t.Fatal("assert failed: !evalJSONEqual(directPayload(\"anthropic\", \"m\", \"policy\", turns, tools), anthropic)")
	}
	gemini, err := jsonx.Parse(`{
        "systemInstruction":{"parts":[{"text":"policy"}]},
        "tools":[{"functionDeclarations":[{"name":"sum","description":"Add","parameters":{"type":"object"}}]}],
        "contents":[{"role":"user","parts":[{"text":"request"}]},
            {"role":"model","parts":[{"text":"calculating"},
                {"functionCall":{"name":"sum","args":{"n":2}}},
                {"functionCall":{"name":"sum","args":{}}}]},
            {"role":"user","parts":[{"functionResponse":{"name":"sum","response":{"result":"2"}}},
                {"functionResponse":{"name":"sum","response":{"result":"0"}}}]}]
    }`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(directPayload("gemini", "m", "policy", turns, tools), gemini) {
		t.Fatal("assert failed: !evalJSONEqual(directPayload(\"gemini\", \"m\", \"policy\", turns, tools), gemini)")
	}
}

func Test_DirectDialectsTest_DirectOpenAIToolCallsParseStringArgumentsAndPreferStructuredText(t *testing.T) {
	chat, err := jsonx.Parse(`{"choices":[{"message":{"content":"hi","tool_calls":[
        {"id":"one","function":{"name":"sum","arguments":"{\"n\":2}"}},
        {"id":"two","function":{"name":"sum","arguments":"[1]"}}]}}],
        "usage":{"prompt_tokens":7,"completion_tokens":3}}`)
	if err != nil {
		t.Fatal(err)
	}
	a := directStep("chat", chat)
	if !(a.Input == 7 && a.Output == 3 && a.Text == "hi") {
		t.Fatal("assert failed: !(a.Input == 7 && a.Output == 3 && a.Text == \"hi\")")
	}
	if !(len(a.Calls) == 2 && a.Calls[0].ID == "one" && a.Calls[0].Name == "sum") {
		t.Fatal("assert failed: !(len(a.Calls) == 2 && a.Calls[0].ID == \"one\" && a.Calls[0].Name == \"sum\")")
	}
	if !(orderedJSON(a.Calls[0].Arguments) == "{\"n\":2}" && orderedJSON(a.Calls[1].Arguments) == "{}") {
		t.Fatal("assert failed: !(orderedJSON(a.Calls[0].Arguments) == \"{\\\"n\\\":2}\" && orderedJSON(a.Calls[1].Arguments) == \"{}\")")
	}
	responses, err := jsonx.Parse(`{"output_text":"fallback","output":[
        {"type":"message","content":[{"text":"a"},{"text":" b"}]},
        {"type":"function_call","id":"backup","name":"sum","arguments":"bad"},
        {"type":"function_call","id":"other","call_id":"primary","name":"sum","arguments":"{}"}],
        "usage":{"input_tokens":8,"output_tokens":1}}`)
	if err != nil {
		t.Fatal(err)
	}
	b := directStep("responses", responses)
	if !(b.Text == "a b" && b.Input == 8 && b.Output == 1) {
		t.Fatal("assert failed: !(b.Text == \"a b\" && b.Input == 8 && b.Output == 1)")
	}
	if !(len(b.Calls) == 2 && b.Calls[0].ID == "backup" && b.Calls[1].ID == "primary") {
		t.Fatal("assert failed: !(len(b.Calls) == 2 && b.Calls[0].ID == \"backup\" && b.Calls[1].ID == \"primary\")")
	}
	if orderedJSON(b.Calls[0].Arguments) != "{}" {
		t.Fatal("assert failed: orderedJSON(b.Calls[0].Arguments) != \"{}\"")
	}
	if directStep("responses", tourPut(responses, "output", jsonx.Value{})).Text != "fallback" {
		t.Fatal("assert failed: directStep(\"responses\", tourPut(responses, \"output\", jsonx.Value{})).Text != \"fallback\"")
	}
}

func Test_DirectDialectsTest_DirectBlockRepliesRetainToolOrderTokenCountsAndProviderIdentifiers(t *testing.T) {
	ant, err := jsonx.Parse(`{"content":[{"type":"text","text":"a"},{"type":"unknown","text":"skip"},
        {"type":"tool_use","id":"tool","name":"sum","input":{"n":2}},{"type":"text","text":"b"}],
        "usage":{"input_tokens":3,"output_tokens":1}}`)
	if err != nil {
		t.Fatal(err)
	}
	a := directStep("anthropic", ant)
	if !(a.Text == "ab" && len(a.Calls) == 1 && a.Calls[0].ID == "tool") {
		t.Fatal("assert failed: !(a.Text == \"ab\" && len(a.Calls) == 1 && a.Calls[0].ID == \"tool\")")
	}
	if !(a.Input == 3 && a.Output == 1 && cqAckNumber(a.Calls[0].Arguments, "n") == 2) {
		t.Fatal("assert failed: !(a.Input == 3 && a.Output == 1 && cqAckNumber(a.Calls[0].Arguments, \"n\") == 2)")
	}
	gem, err := jsonx.Parse(`{"candidates":[{"content":{"parts":[{"text":"hello"},
        {"functionCall":{"name":"sum","args":{"n":5}}},{"functionCall":{"name":"sum","args":[]}}]}}],
        "usageMetadata":{"promptTokenCount":9,"candidatesTokenCount":2}}`)
	if err != nil {
		t.Fatal(err)
	}
	g := directStep("gemini", gem)
	if !(g.Text == "hello" && g.Input == 9 && g.Output == 2) {
		t.Fatal("assert failed: !(g.Text == \"hello\" && g.Input == 9 && g.Output == 2)")
	}
	if !(len(g.Calls) == 2 && g.Calls[0].ID == "gem-1" && g.Calls[1].ID == "gem-2") {
		t.Fatal("assert failed: !(len(g.Calls) == 2 && g.Calls[0].ID == \"gem-1\" && g.Calls[1].ID == \"gem-2\")")
	}
	if !(cqAckNumber(g.Calls[0].Arguments, "n") == 5 && orderedJSON(g.Calls[1].Arguments) == "{}") {
		t.Fatal("assert failed: !(cqAckNumber(g.Calls[0].Arguments, \"n\") == 5 && orderedJSON(g.Calls[1].Arguments) == \"{}\")")
	}
	for _, kind := range []string{"chat", "responses", "anthropic", "gemini"} {
		empty := directStep(kind, jsonx.Value{})
		if !(len(empty.Calls) == 0 && empty.Text == "" && empty.Input == 0 && empty.Output == 0) {
			t.Fatal("assert failed: !(len(empty.Calls) == 0 && empty.Text == \"\" && empty.Input == 0 && empty.Output == 0)")
		}
	}
}
