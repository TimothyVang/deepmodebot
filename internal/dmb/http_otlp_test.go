package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPOtlp_OTLPSpansPersistTraceRelationshipsTypedAttributesAndGeneratedIdentifiers(t *testing.T) {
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
	server := StudioMcp{
		DB: db,
		Cfg: StudioConfig{
			BindAddr:         "127.0.0.1:8765",
			UseSubscription:  true,
			DefaultHarness:   "auto",
			AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
			HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
			DefaultSandbox:   "worktree",
			MaxIterations:    8,
			MaxRejections:    12,
			StallLimit:       3,
		},
		Logins:        PvLogins{},
		WebhookReplay: HttpWebhookReplay{},
	}
	req := HttpRequest{
		Method: "POST",
		Path:   "/v1/traces",
		Body: `{
            "resourceSpans":[
              {"scopeSpans":[{"spans":[{"spanId":"root","traceId":"trace","name":"Start",
                  "attributes":[{"key":"metadata","value":{"ls_provider":"label","thread_id":"tag"}}]}]},
                {"spans":[{"spanId":"child","traceId":"trace","parentSpanId":"root",
                  "attributes":[{"key":"flag","value":0},{"key":"flag","value":{"boolValue":true}},
                                {"key":"empty"},{"key":123,"value":"ignored"}]}]}]},
              {"scopeSpans":[{},{"spans":[{"spanId":"","traceId":""}]}]}
            ]
        }`,
		Raw: []byte(nil),
	}
	reply, err := httpOtlp(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	if !(reply.Status == 200 && reply.Body == `{"ingested":3,"partialSuccess":{}}`) {
		t.Fatal("assert failed: !(reply.Status == 200 && reply.Body == `{\"ingested\":3,\"partialSuccess\":{}}`)")
	}
	v, err := scalar(db, "SELECT count(*) FROM runs WHERE session_name='otel' AND harness='otel' AND status='success' AND run_type='chain' AND start_time=end_time")
	if err != nil {
		t.Fatal(err)
	}
	if v != 3 {
		t.Fatal("assert failed: v != 3")
	}
	v2, err := scalar(db, "SELECT count(*) FROM runs WHERE id=trace_id AND length(id)=36")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := scalar(db, "SELECT count(*) FROM runs WHERE id='root' AND thread_id='' AND provider=''")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	child, err := tracePrevious(db, "child")
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(child, "trace_id", "") == "trace" && boardDisplay(child, "parent_run_id", "") == "root") {
		t.Fatal("assert failed: !(boardDisplay(child, \"trace_id\", \"\") == \"trace\" && boardDisplay(child, \"parent_run_id\", \"\") == \"root\")")
	}
	if !(boardDisplay(child, "name", "") == "otel.span" && rt.Equal(visualStrings(child, "tags"), []string{"otel"})) {
		t.Fatal("assert failed: !(boardDisplay(child, \"name\", \"\") == \"otel.span\" && rt.Equal(visualStrings(child, \"tags\"), []string{\"otel\"}))")
	}
	v4, _ := child.Get("extra")
	if orderedJSON(v4) != `{"empty":null,"flag":{"boolValue":true}}` {
		t.Fatal("assert failed: orderedJSON(v4) != `{\"empty\":null,\"flag\":{\"boolValue\":true}}`")
	}
	req.Body = `{"resourceSpans":[{"scopeSpans":[{"spans":[{"spanId":"root","name":"Again"}]}]}]}`
	v5, err := httpOtlp(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	if v5.Status != 200 {
		t.Fatal("assert failed: v5.Status != 200")
	}
	v6, err := scalar(db, "SELECT count(*) FROM runs")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 3 {
		t.Fatal("assert failed: v6 != 3")
	}
	v7, err := scalar(db, "SELECT count(*) FROM runs WHERE id='root' AND trace_id='trace' AND name='Start'")
	if err != nil {
		t.Fatal(err)
	}
	if v7 != 1 {
		t.Fatal("assert failed: v7 != 1")
	}
}

func Test_HTTPOtlp_OTLPCountsSubmittedSpansAndResumesAfterAnIndividualStoreRejection(t *testing.T) {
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
	if err := execute(db, "CREATE TRIGGER reject_one BEFORE INSERT ON runs WHEN NEW.id='bad' BEGIN SELECT RAISE(ABORT,'fixture'); END"); err != nil {
		t.Fatal(err)
	}
	server := StudioMcp{
		DB: db,
		Cfg: StudioConfig{
			BindAddr:         "127.0.0.1:8765",
			UseSubscription:  true,
			DefaultHarness:   "auto",
			AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
			HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
			DefaultSandbox:   "worktree",
			MaxIterations:    8,
			MaxRejections:    12,
			StallLimit:       3,
		},
		Logins:        PvLogins{},
		WebhookReplay: HttpWebhookReplay{},
	}
	req := HttpRequest{
		Method: "POST",
		Path:   "/v1/traces",
		Body:   `{"resourceSpans":[{"scopeSpans":[{"spans":[{"spanId":"bad"},{"spanId":"ok"}]}]}]}`,
		Raw:    []byte(nil),
	}
	reply, err := httpOtlp(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	if !(reply.Status == 200 && reply.Body == `{"ingested":2,"partialSuccess":{}}`) {
		t.Fatal("assert failed: !(reply.Status == 200 && reply.Body == `{\"ingested\":2,\"partialSuccess\":{}}`)")
	}
	v, err := scalar(db, "SELECT count(*) FROM runs")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := scalar(db, "SELECT count(*) FROM runs WHERE id='ok' AND trace_id='ok'")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
}

func Test_HTTPOtlp_OTLPRejectsNonPOSTAndInvalidJSONButSkipsUnrelatedJSONShapes(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	server := StudioMcp{
		Cfg: StudioConfig{
			BindAddr:         "127.0.0.1:8765",
			UseSubscription:  true,
			DefaultHarness:   "auto",
			AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
			HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
			DefaultSandbox:   "worktree",
			MaxIterations:    8,
			MaxRejections:    12,
			StallLimit:       3,
		},
		Logins:        PvLogins{},
		WebhookReplay: HttpWebhookReplay{},
	}
	req := HttpRequest{Path: "/v1/traces", Raw: []byte(nil), Method: "GET"}
	v, err := httpOtlp(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != 405 {
		t.Fatal("assert failed: v.Status != 405")
	}
	req.Method = "POST"
	req.Body = "{"
	v2, err := httpOtlp(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	if v2.Status != 400 {
		t.Fatal("assert failed: v2.Status != 400")
	}
	for _, raw := range []string{"null", `{"resourceSpans":[null,{},{"scopeSpans":[{"spans":123}]}]}`} {
		req.Body = raw
		reply, err := httpOtlp(h, server, req)
		if err != nil {
			t.Fatal(err)
		}
		if !(reply.Status == 200 && reply.Body == `{"ingested":0,"partialSuccess":{}}`) {
			t.Fatal("assert failed: !(reply.Status == 200 && reply.Body == `{\"ingested\":0,\"partialSuccess\":{}}`)")
		}
	}
}
