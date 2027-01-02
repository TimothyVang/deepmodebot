package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_ProviderPayload_ProviderPayloadsSeparateSystemInstructionsAndNormalizeNonstandardRoles(t *testing.T) {
	req := CompletionRequest{
		Model:    "provider/requested",
		Stream:   true,
		Messages: []ChatMessage{ChatMessage{Role: "system", Content: "A"}, ChatMessage{Role: "tool", Content: "B"}, ChatMessage{Role: "system", Content: "C"}, ChatMessage{Role: "assistant", Content: "D"}, ChatMessage{Role: "model", Content: "E"}},
	}
	anthropic, err := jsonx.Parse("{\"model\":\"resolved\",\"max_tokens\":2048,\"system\":\"A\\n\\nC\",\n        \"messages\":[{\"role\":\"user\",\"content\":\"B\"},{\"role\":\"assistant\",\"content\":\"D\"},{\"role\":\"user\",\"content\":\"E\"}]}")
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(pvPayload("anthropic", "resolved", req), anthropic) {
		t.Fatal("assert failed: !evalJSONEqual(pvPayload(\"anthropic\", \"resolved\", req), anthropic)")
	}
	gemini, err := jsonx.Parse(`{"systemInstruction":{"parts":[{"text":"A"},{"text":"C"}]},
        "contents":[{"role":"user","parts":[{"text":"B"}]},{"role":"model","parts":[{"text":"D"}]},
                    {"role":"model","parts":[{"text":"E"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(pvPayload("gemini", "resolved", req), gemini) {
		t.Fatal("assert failed: !evalJSONEqual(pvPayload(\"gemini\", \"resolved\", req), gemini)")
	}
	req.Temperature = new(float64(0.5))
	req.MaxTokens = 17
	config, _ := pvPayload("gemini", "m", req).Get("generationConfig")
	v, err := jsonx.Parse(`{"maxOutputTokens":17,"temperature":0.5}`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(config, v) {
		t.Fatal("assert failed: !evalJSONEqual(config, v)")
	}
}

func Test_ProviderPayload_ProviderPayloadsKeepOpenAIRolesAndOmitTransportOptions(t *testing.T) {
	req := CompletionRequest{
		Messages:    []ChatMessage{ChatMessage{Role: "system", Content: "policy"}},
		MaxTokens:   8,
		Temperature: new(float64(0.25)),
		Stream:      true,
	}
	chat, err := jsonx.Parse(`{"model":"m","messages":[{"role":"system","content":"policy"}],"max_tokens":8,"temperature":0.25}`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(pvPayload("chat", "m", req), chat) {
		t.Fatal("assert failed: !evalJSONEqual(pvPayload(\"chat\", \"m\", req), chat)")
	}
	response, err := jsonx.Parse(`{"model":"m","input":[{"role":"system","content":"policy"}],"max_output_tokens":8,"temperature":0.25}`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(pvPayload("responses", "m", req), response) {
		t.Fatal("assert failed: !evalJSONEqual(pvPayload(\"responses\", \"m\", req), response)")
	}
	empty := pvPayload("responses", "m", CompletionRequest{MaxTokens: -1})
	v, err := jsonx.Parse(`{"model":"m","input":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(empty, v) {
		t.Fatal("assert failed: !evalJSONEqual(empty, v)")
	}
}

func Test_ProviderPayload_ProviderResultsHonorDialectSpecificTotalCountsAndTextSelection(t *testing.T) {
	anthropic, err := jsonx.Parse("{\"content\":[{\"text\":\"a\"},{\"type\":\"tool_use\"},{\"text\":\" b\"}],\n        \"usage\":{\"input_tokens\":2,\"output_tokens\":5,\"total_tokens\":99}}")
	if err != nil {
		t.Fatal(err)
	}
	a := pvResult("anthropic", "p", "m", anthropic)
	if !(a.Text == "a b" && a.PromptTokens == 2 && a.CompletionTokens == 5 && a.TotalTokens == 7) {
		t.Fatal("assert failed: !(a.Text == \"a b\" && a.PromptTokens == 2 && a.CompletionTokens == 5 && a.TotalTokens == 7)")
	}
	if !(a.Provider == "p" && a.Model == "m") {
		t.Fatal("assert failed: !(a.Provider == \"p\" && a.Model == \"m\")")
	}
	gemini, err := jsonx.Parse("{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"a\"},{\"text\":\"b\"}]}},{\"content\":{\"parts\":[{\"text\":\"skip\"}]}}],\n        \"usageMetadata\":{\"promptTokenCount\":2,\"candidatesTokenCount\":4,\"totalTokenCount\":10}}")
	if err != nil {
		t.Fatal(err)
	}
	g := pvResult("gemini", "p", "m", gemini)
	if !(g.Text == "ab" && g.PromptTokens == 2 && g.CompletionTokens == 4 && g.TotalTokens == 10) {
		t.Fatal("assert failed: !(g.Text == \"ab\" && g.PromptTokens == 2 && g.CompletionTokens == 4 && g.TotalTokens == 10)")
	}
	chat, err := jsonx.Parse("{\"choices\":[{\"message\":{\"content\":\"first\"}},{\"message\":{\"content\":\"later\"}}],\n        \"usage\":{\"prompt_tokens\":2,\"completion_tokens\":4,\"total_tokens\":0}}")
	if err != nil {
		t.Fatal(err)
	}
	c := pvResult("chat", "p", "m", chat)
	if !(c.Text == "first" && c.TotalTokens == 0 && c.PromptTokens == 2 && c.CompletionTokens == 4) {
		t.Fatal("assert failed: !(c.Text == \"first\" && c.TotalTokens == 0 && c.PromptTokens == 2 && c.CompletionTokens == 4)")
	}
	responses, err := jsonx.Parse("{\"output_text\":\"\",\"output\":[{\"content\":[{\"text\":\"a\"}]},{\"content\":[{\"text\":\"b\"}]}],\n        \"usage\":{\"input_tokens\":2,\"output_tokens\":4,\"total_tokens\":0}}")
	if err != nil {
		t.Fatal(err)
	}
	r := pvResult("responses", "p", "m", responses)
	if !(r.Text == "ab" && r.TotalTokens == 6) {
		t.Fatal("assert failed: !(r.Text == \"ab\" && r.TotalTokens == 6)")
	}
	if pvResult("responses", "p", "m", tourPut(responses, "output_text", cockpitStr("primary"))).Text != "primary" {
		t.Fatal("assert failed: pvResult(\"responses\", \"p\", \"m\", tourPut(responses, \"output_text\", cockpitStr(\"primary\"))).Text != \"primary\"")
	}
	for _, kind := range []string{"anthropic", "gemini", "chat", "responses"} {
		blank := pvResult(kind, "p", "m", jsonx.Value{})
		if !(blank.Text == "" && blank.TotalTokens == 0) {
			t.Fatal("assert failed: !(blank.Text == \"\" && blank.TotalTokens == 0)")
		}
	}
}
