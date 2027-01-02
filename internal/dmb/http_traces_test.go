package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPTraces_HTTPTracesPersistSDKMetadataSessionsPatchesAndRefreshedFullText(t *testing.T) {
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
		Path:   "/runs",
		Body:   `{"id":"r","start_time":1700000000,"session_name":"sdk","name":"root","inputs":{"prompt":"question"},"extra":{"metadata":{"thread_id":"t","ls_provider":"p","ls_model_name":"m"}}}`,
		Raw:    []byte(nil),
	}
	v, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found := v
	if found == nil {
		found = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	post := *found
	if !(post.Status == 202 && strings.Contains(post.Body, "\"outputs\":null")) {
		t.Fatal("assert failed: !(post.Status == 202 && strings.Contains(post.Body, \"\\\"outputs\\\":null\"))")
	}
	if !strings.Contains(post.Body, "2023-11-14T22:13:20.000000000Z") {
		t.Fatal("assert failed: !strings.Contains(post.Body, \"2023-11-14T22:13:20.000000000Z\")")
	}
	req.Path = "/runs/r"
	req.Method = "PATCH"
	req.Body = `{"id":"ignored","end_time":1700000000250,"outputs":{"answer":"sunflower"}}`
	v2, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found2 := v2
	if found2 == nil {
		found2 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	patch := *found2
	if !(patch.Status == 202 && strings.Contains(patch.Body, "\"latency_ms\":250")) {
		t.Fatal("assert failed: !(patch.Status == 202 && strings.Contains(patch.Body, \"\\\"latency_ms\\\":250\"))")
	}
	if !(strings.Contains(patch.Body, `"status":"success"`) && strings.Contains(patch.Body, "question")) {
		t.Fatal("assert failed: !(strings.Contains(patch.Body, `\"status\":\"success\"`) && strings.Contains(patch.Body, \"question\"))")
	}
	v3, err := scalar(db, "SELECT count(*) FROM runs WHERE id='r' AND thread_id='t' AND model='m' AND provider='p' AND session_name='sdk'")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	req.Method = "GET"
	v4, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found3 := v4
	if found3 == nil {
		found3 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	detail := *found3
	if !(strings.Contains(detail.Body, "\"feedback\":[]") && strings.Contains(detail.Body, "\"trace_runs\":[{")) {
		t.Fatal("assert failed: !(strings.Contains(detail.Body, \"\\\"feedback\\\":[]\") && strings.Contains(detail.Body, \"\\\"trace_runs\\\":[{\"))")
	}
	req.Path = "/sessions"
	v5, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found4 := v5
	if found4 == nil {
		found4 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if !strings.Contains(found4.Body, `"name":"sdk"`) {
		t.Fatal("assert failed: !strings.Contains(found4.Body, `\"name\":\"sdk\"`)")
	}
	req.Path = "/runs/query"
	req.Method = "POST"
	req.Body = `{"query":"sunflower","thread_id":"t","is_root":true}`
	v6, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found5 := v6
	if found5 == nil {
		found5 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if !strings.Contains(found5.Body, "question") {
		t.Fatal("assert failed: !strings.Contains(found5.Body, \"question\")")
	}
	req.Body = `{"query":"sunflower","thread_id":"other"}`
	v7, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found6 := v7
	if found6 == nil {
		found6 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if found6.Body != "{\"runs\":[]}" {
		t.Fatal("assert failed: found6.Body != \"{\\\"runs\\\":[]}\"")
	}
}

func Test_HTTPTraces_HTTPTracesValidateAnEntireBatchBeforeWritesAndFilterChildRuns(t *testing.T) {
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
	req := HttpRequest{Method: "POST", Path: "/runs/batch", Body: `{"post":[{"id":"partial"},{"tags":[42]}]}`, Raw: []byte(nil)}
	v, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found := v
	if found == nil {
		found = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if found.Status != 400 {
		t.Fatal("assert failed: found.Status != 400")
	}
	v2, err := scalar(db, "SELECT count(*) FROM runs")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
	req.Body = `{"post":[{"id":"a"},{"id":"b","trace_id":"a","parent_run_id":"a"}],"patch":[{"id":"b","error":"failed"}]}`
	v3, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found2 := v3
	if found2 == nil {
		found2 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if found2.Body != "{\"accepted\":3}" {
		t.Fatal("assert failed: found2.Body != \"{\\\"accepted\\\":3}\"")
	}
	req.Method = "GET"
	req.Path = "/runs"
	req.Query.Insert("trace_id", "a")
	req.Query.Insert("status", "error")
	v4, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found3 := v4
	if found3 == nil {
		found3 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if !strings.Contains(found3.Body, "failed") {
		t.Fatal("assert failed: !strings.Contains(found3.Body, \"failed\")")
	}
	req.Query.Insert("root_only", "1")
	v5, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found4 := v5
	if found4 == nil {
		found4 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if found4.Body != "{\"runs\":[]}" {
		t.Fatal("assert failed: found4.Body != \"{\\\"runs\\\":[]}\"")
	}
	req.Path = "/runs/missing"
	v6, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	found5 := v6
	if found5 == nil {
		found5 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if found5.Status != 404 {
		t.Fatal("assert failed: found5.Status != 404")
	}
	req.Path = "/other"
	v7, err := httpTraces(h, server, req)
	if err != nil {
		t.Fatal(err)
	}
	if v7 != nil {
		t.Fatal("assert failed: v7 != nil")
	}
}
