package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPOpenaiTest_StudioChatRequestPreservesSupportedOptionsAndRejectsMalformedMessages(t *testing.T) {
	body := `{"model":"demo/one","messages":[{"role":"user","content":"hi"}],"max_tokens":32,"temperature":0.25,"ignored":true}`
	job, err := httpOpenaiParse(body, false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(jsonx.Encode(job))
	if err != nil {
		t.Fatal(err)
	}
	encoded := orderedJSON(v)
	decoded, err := jsonx.Decode[OpenAiJob](encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !(!decoded.Responses && !decoded.Request.Stream && decoded.Request.Model == "demo/one") {
		t.Fatal("assert failed: !(!decoded.Responses && !decoded.Request.Stream && decoded.Request.Model == \"demo/one\")")
	}
	if !(rt.Equal(decoded.Request.Temperature, new(float64(0.25))) && decoded.Request.MaxTokens == 32) {
		t.Fatal("assert failed: !(rt.Equal(decoded.Request.Temperature, new(float64(0.25))) && decoded.Request.MaxTokens == 32)")
	}
	if decoded.Request.Messages[0].Content != "hi" {
		t.Fatal("assert failed: decoded.Request.Messages[0].Content != \"hi\"")
	}
	if strings.Contains(httpOpenaiInputs(decoded.Request), "ignored") {
		t.Fatal("assert failed: strings.Contains(httpOpenaiInputs(decoded.Request), \"ignored\")")
	}
	if rt.Try(httpOpenaiParse(`{"messages":[{"role":"user"}]}`, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(httpOpenaiParse(`{\"messages\":[{\"role\":\"user\"}]}`, false)).Err == nil")
	}
	if rt.Try(httpOpenaiParse(`{"messages":[{"role":"user","content":[]} ]}`, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(httpOpenaiParse(`{\"messages\":[{\"role\":\"user\",\"content\":[]} ]}`, false)).Err == nil")
	}
}

func Test_HTTPOpenaiTest_StudioResponsesAcceptsTextAndRoleObjectsAndEmitsNestedOutput(t *testing.T) {
	simple, err := httpOpenaiParse(`{"input":"hello","stream":true}`, true)
	if err != nil {
		t.Fatal(err)
	}
	if !(simple.Request.Messages[0].Role == "user" && simple.Request.Messages[0].Content == "hello") {
		t.Fatal("assert failed: !(simple.Request.Messages[0].Role == \"user\" && simple.Request.Messages[0].Content == \"hello\")")
	}
	if simple.Request.Stream {
		t.Fatal("assert failed: simple.Request.Stream")
	}
	job, err := httpOpenaiParse(`{"input":[false,{"role":"system","content":"setup"},{"role":"","content":[]}]}`, true)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(job.Request.Messages) == 2 && job.Request.Messages[0].Role == "system") {
		t.Fatal("assert failed: !(len(job.Request.Messages) == 2 && job.Request.Messages[0].Role == \"system\")")
	}
	if !(job.Request.Messages[1].Role == "user" && job.Request.Messages[1].Content == "") {
		t.Fatal("assert failed: !(job.Request.Messages[1].Role == \"user\" && job.Request.Messages[1].Content == \"\")")
	}
	result := CompletionResult{Provider: "demo", Model: "tiny", Text: "a\n\"b\"", PromptTokens: 8, CompletionTokens: 3, TotalTokens: 11}
	data, err := jsonx.Parse(httpOpenaiReply(job, result, "12345678-901abc", 42))
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(data, "id", "") == "resp_12345678-901" && boardDisplay(data, "model", "") == "demo/tiny") {
		t.Fatal("assert failed: !(boardDisplay(data, \"id\", \"\") == \"resp_12345678-901\" && boardDisplay(data, \"model\", \"\") == \"demo/tiny\")")
	}
	var item jsonx.Value = rulesRows(data, "output")[0]
	if boardDisplay(rulesRows(item, "content")[0], "text", "") != result.Text {
		t.Fatal("assert failed: boardDisplay(rulesRows(item, \"content\")[0], \"text\", \"\") != result.Text")
	}
	if boardDisplay(data, "output_text", "") != result.Text {
		t.Fatal("assert failed: boardDisplay(data, \"output_text\", \"\") != result.Text")
	}
	v, ok := data.Get("usage")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v2, ok2 := v.Get("input_tokens")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsInt64(), new(int64(8))) {
		t.Fatal("assert failed: !rt.Equal(v2.AsInt64(), new(int64(8)))")
	}
}

func Test_HTTPOpenaiTest_StudioChatSSEUsesTwoChunksAndAFinalTerminatorWithoutSplittingEmbeddedNewlines(t *testing.T) {
	result := CompletionResult{Provider: "demo", Model: "tiny", Text: "ok\n\ndata: test", PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7}
	job, err := httpOpenaiParse("{}", false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := jsonx.Parse(httpOpenaiReply(job, result, "12345678-901abc", 42))
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(data, "object", "") != "chat.completion" {
		t.Fatal("assert failed: boardDisplay(data, \"object\", \"\") != \"chat.completion\"")
	}
	v, ok := rulesRows(data, "choices")[0].Get("message")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v, "content", "") != result.Text {
		t.Fatal("assert failed: boardDisplay(v, \"content\", \"\") != result.Text")
	}
	v2, ok2 := data.Get("usage")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := v2.Get("total_tokens")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsInt64(), new(int64(7))) {
		t.Fatal("assert failed: !rt.Equal(v3.AsInt64(), new(int64(7)))")
	}
	job.Request.Stream = true
	body := httpOpenaiReply(job, result, "12345678-901abc", 42)
	parts := rt.Split(body, "\n\n")
	if !(len(parts) >= 3 && parts[2] == "data: [DONE]" && strings.HasSuffix(body, "\n\n")) {
		t.Fatal("assert failed: !(len(parts) >= 3 && parts[2] == \"data: [DONE]\" && strings.HasSuffix(body, \"\\n\\n\"))")
	}
	start, err := jsonx.Parse(parts[0][6:])
	if err != nil {
		t.Fatal(err)
	}
	stop, err := jsonx.Parse(parts[1][6:])
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(start, "id", "") == "chatcmpl-12345678-901" && boardDisplay(stop, "id", "") == boardDisplay(start, "id", "")) {
		t.Fatal("assert failed: !(boardDisplay(start, \"id\", \"\") == \"chatcmpl-12345678-901\" && boardDisplay(stop, \"id\", \"\") == boardDisplay(start, \"id\", \"\"))")
	}
	v4, ok4 := rulesRows(start, "choices")[0].Get("delta")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v4, "content", "") != result.Text {
		t.Fatal("assert failed: boardDisplay(v4, \"content\", \"\") != result.Text")
	}
	if boardDisplay(rulesRows(stop, "choices")[0], "finish_reason", "") != "stop" {
		t.Fatal("assert failed: boardDisplay(rulesRows(stop, \"choices\")[0], \"finish_reason\", \"\") != \"stop\"")
	}
	worker := []byte(nil)
	worker = append(worker, ("200\n" + body)...)
	frame, err := rt.Text(httpWaitWire(worker, ""))
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(frame, "Content-Type: text/event-stream\r\n") && strings.Contains(frame, "Cache-Control: no-cache\r\n")) {
		t.Fatal("assert failed: !(strings.Contains(frame, \"Content-Type: text/event-stream\\r\\n\") && strings.Contains(frame, \"Cache-Control: no-cache\\r\\n\"))")
	}
	if !strings.HasSuffix(frame, body) {
		t.Fatal("assert failed: !strings.HasSuffix(frame, body)")
	}
}

func Test_HTTPOpenaiTest_StudioChatTracesStoreNormalizedRequestTokenCountsAndSearchableOutput(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	req := CompletionRequest{Model: "demo/tiny"}
	result := CompletionResult{Provider: "demo", Model: "tiny", Text: "fixture", PromptTokens: 4, CompletionTokens: 1, TotalTokens: 5}
	if err := httpOpenaiTrace(h, db, req, result, "2025-01-01T00:00:00Z", 20); err != nil {
		t.Fatal(err)
	}
	v, err := scalar(db, "SELECT count(*) FROM runs WHERE session_name='provider-gateway' AND name='gateway:demo/tiny' AND total_tokens=5 AND latency_ms=20 AND inputs_json NOT LIKE '%max_tokens%' AND inputs_json NOT LIKE '%temperature%'")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := scalar(db, "SELECT count(*) FROM runs_fts WHERE runs_fts MATCH 'fixture'")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
}
