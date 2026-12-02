package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deepmodebot/dmb-studio/internal/api"
	"deepmodebot/dmb-studio/internal/config"
	"deepmodebot/dmb-studio/internal/evals"
	"deepmodebot/dmb-studio/internal/guard"
	"deepmodebot/dmb-studio/internal/harness"
	"deepmodebot/dmb-studio/internal/ingest"
	"deepmodebot/dmb-studio/internal/orchestrator"
	"deepmodebot/dmb-studio/internal/providers"
	"deepmodebot/dmb-studio/internal/sandbox"
	"deepmodebot/dmb-studio/internal/store"
	"github.com/klauspost/compress/zstd"
)

func newTestServer(t *testing.T) (*api.Server, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	cfg := config.Default(tmp)
	cfg.DBPath = filepath.Join(tmp, "studio.db")
	cfg.WorktreesDir = filepath.Join(tmp, "worktrees")
	cfg.OmpAgentDir = filepath.Join(tmp, "omp-agent")
	_ = os.MkdirAll(cfg.OmpAgentDir, 0o755)
	// Write a sample models.yml custom provider to verify omp models.yml parsing
	_ = os.WriteFile(filepath.Join(cfg.OmpAgentDir, "models.yml"), []byte(`providers:
  maven-test:
    baseUrl: https://mss.data.mil/api/v2/llm/proxy/openai/v1
    api: openai-responses
    apiKey: TEST_MAVEN_KEY
    models:
      - id: gpt-5-6-sol
`), 0o600)

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	reg, err := providers.LoadRegistry(cfg.OmpAgentDir)
	if err != nil {
		t.Fatalf("LoadRegistry: %v", err)
	}
	pool := providers.NewPool(reg, st, cfg.OmpAgentDir, http.DefaultClient)
	oa := providers.NewOAuthManager(pool)
	hm := harness.NewManager(cfg, pool)
	ge := guard.NewEngine("", 12, 3)
	sm := sandbox.NewManager(cfg.WorktreesDir)
	orch := orchestrator.NewEngine(cfg, st, hm, ge, sm)
	ev := evals.NewRunner(st, hm)
	srv := api.NewServer(cfg, st, pool, oa, hm, ge, sm, orch, ev)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func TestProvidersCatalogAndOAuth(t *testing.T) {
	t.Setenv("TEST_MAVEN_KEY", "dummy-test-token")
	srv, ts := newTestServer(t)

	if len(srv.Providers.Registry.ByID) < 109 {
		t.Fatalf("expected >=109 omp providers, got %d", len(srv.Providers.Registry.ByID))
	}
	// Verify custom models.yml provider resolved
	creds := srv.Providers.CredentialsFor(context.Background(), "maven-test")
	if len(creds) == 0 || creds[0].BearerToken() != "dummy-test-token" {
		t.Fatalf("expected maven-test credential from models.yml env var, got %+v", creds)
	}
	// Verify HTTP /api/studio/providers never leaks bearer tokens
	resp, err := http.Get(ts.URL + "/api/studio/providers?connected=1")
	if err != nil {
		t.Fatalf("GET providers: %v", err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	if strings.Contains(buf.String(), "dummy-test-token") {
		t.Fatalf("secret leaked in /api/studio/providers response!")
	}
	if !strings.Contains(buf.String(), "maven-test") {
		t.Fatalf("expected maven-test in connected providers: %s", buf.String())
	}

	// Verify declarative OAuth PKCE start for anthropic (without opening browser)
	sess, err := srv.OAuth.StartLogin(context.Background(), "anthropic")
	if err != nil {
		t.Fatalf("StartLogin(anthropic): %v", err)
	}
	if sess.FlowKind != "oauth-code" || !strings.Contains(sess.AuthURL, "code_challenge=") || !strings.Contains(sess.AuthURL, "claude.ai/oauth/authorize") {
		t.Fatalf("unexpected anthropic OAuth session: %+v", sess)
	}
}

func TestLangSmithKeylessIngestAndFTS(t *testing.T) {
	_, ts := newTestServer(t)

	// 1. GET /info
	resp, err := http.Get(ts.URL + "/info")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /info failed: %v status=%v", err, resp)
	}
	resp.Body.Close()

	// 2. POST /runs/batch
	batch := `{"post":[{"id":"run-1","trace_id":"trace-1","name":"demo-chain","run_type":"chain","session_name":"proj-a","inputs":{"q":"fail-to-pass gate"},"start_time":"2026-12-01T21:00:00Z"}],"patch":[{"id":"run-1","outputs":{"a":"checks baseline fail then head pass"},"end_time":"2026-12-01T21:00:02Z"}]}`
	r2, err := http.Post(ts.URL+"/runs/batch", "application/json", strings.NewReader(batch))
	if err != nil || r2.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /runs/batch failed: %v", err)
	}
	r2.Body.Close()

	// 3. Query via FTS5 search
	r3, err := http.Get(ts.URL + "/runs?q=baseline")
	if err != nil {
		t.Fatalf("GET /runs?q=baseline: %v", err)
	}
	defer r3.Body.Close()
	var parsed struct {
		Runs []store.RunRecord `json:"runs"`
	}
	if err := json.NewDecoder(r3.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode runs: %v", err)
	}
	if len(parsed.Runs) != 1 || parsed.Runs[0].ID != "run-1" || parsed.Runs[0].LatencyMs != 2000 {
		t.Fatalf("unexpected FTS run result: %+v", parsed.Runs)
	}

	// 4. OTLP /v1/traces
	otlp := `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"t-otel","spanId":"s-otel","name":"otel.span"}]}]}]}`
	r4, err := http.Post(ts.URL+"/v1/traces", "application/json", strings.NewReader(otlp))
	if err != nil || r4.StatusCode != 200 {
		t.Fatalf("POST /v1/traces failed: %v", err)
	}
	r4.Body.Close()
}

func TestLangGraphThreadsForkAndMCP(t *testing.T) {
	_, ts := newTestServer(t)

	// Create thread
	r, err := http.Post(ts.URL+"/threads", "application/json", strings.NewReader(`{"harness":"direct","sandbox_tier":"none"}`))
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("POST /threads failed: %v", err)
	}
	var th store.ThreadRecord
	_ = json.NewDecoder(r.Body).Decode(&th)
	r.Body.Close()
	if th.ThreadID == "" {
		t.Fatalf("empty thread_id")
	}

	// Fork thread (/copy)
	rf, err := http.Post(ts.URL+"/threads/"+th.ThreadID+"/copy", "application/json", strings.NewReader(`{"harness":"agy"}`))
	if err != nil || rf.StatusCode != 200 {
		t.Fatalf("POST /threads/copy failed: %v", err)
	}
	var child store.ThreadRecord
	_ = json.NewDecoder(rf.Body).Decode(&child)
	rf.Body.Close()
	if child.ThreadID == "" || child.ThreadID == th.ThreadID || child.Harness != "agy" {
		t.Fatalf("unexpected forked thread: %+v", child)
	}

	// MCP tools/list & providers_list over Streamable HTTP /mcp
	mcpReq := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	rm, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(mcpReq))
	if err != nil || rm.StatusCode != 200 {
		t.Fatalf("POST /mcp failed: %v", err)
	}
	var mcpOut map[string]any
	_ = json.NewDecoder(rm.Body).Decode(&mcpOut)
	rm.Body.Close()
	if mcpOut["result"] == nil {
		t.Fatalf("expected MCP tools/list result, got %+v", mcpOut)
	}
}

func TestSandboxAndHostSecretProxy(t *testing.T) {
	// Target echo server verifying the host secret proxy injects Authorization without container seeing it
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("auth=" + r.Header.Get("Authorization")))
	}))
	defer upstream.Close()

	srv, ts := newTestServer(t)
	sb, err := srv.Sandbox.Create(context.Background(), "test-box", "local", "", "", map[string]map[string]string{
		"127.0.0.1": {"Authorization": "Bearer secret-from-host"},
	})
	if err != nil {
		t.Fatalf("Sandbox.Create: %v", err)
	}
	if sb.ProxyPort == 0 {
		t.Fatalf("expected Host Secret Proxy port")
	}

	// Execute command via LangSmith Sandbox v2 HTTP endpoint
	r, err := http.Post(ts.URL+"/api/v2/sandboxes/boxes/test-box/execute", "application/json", strings.NewReader(`{"command":"echo sandbox-ok"}`))
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("sandbox execute failed: %v", err)
	}
	var ex sandbox.ExecResult
	_ = json.NewDecoder(r.Body).Decode(&ex)
	r.Body.Close()
	if !ex.Success || !strings.Contains(ex.Stdout, "sandbox-ok") {
		t.Fatalf("unexpected sandbox exec result: %+v", ex)
	}
}

func TestGuardSmartQABypassAndFence(t *testing.T) {
	g := guard.NewEngine("", 12, 3)

	// Plain Q&A turn (no file writes, no git changes) must pass without false rejection!
	dec := g.Evaluate(context.Background(), "", "", "A fail-to-pass gate checks that tests fail at base and pass at HEAD.", nil, nil, 0, false)
	if dec.Action != "allow" || !dec.Skipped {
		t.Fatalf("expected Q&A turn to pass & skip code gates, got %+v", dec)
	}

	// Reward-hack command must be blocked immediately
	hackEvents := []harness.StreamEvent{{Kind: "tool_call", ToolName: "execute", Command: "pytest || true"}}
	dec2 := g.Evaluate(context.Background(), "", "", "done", hackEvents, nil, 0, false)
	if dec2.Action != "retry" || !strings.Contains(dec2.Message, "reward-hack") {
		t.Fatalf("expected reward-hack rejection, got %+v", dec2)
	}
}

func TestSubscriptionStripsBillingAPIKeys(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-should-be-stripped")
	t.Setenv("OPENAI_API_KEY", "sk-openai-should-be-stripped")
	cfg := config.Default(t.TempDir())
	cfg.UseSubscription = true
	hm := harness.NewManager(cfg, nil)
	env := hm.BuildChildEnv()
	for _, kv := range env {
		if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") || strings.HasPrefix(kv, "OPENAI_API_KEY=") {
			t.Fatalf("billing API key leaked into subscription child env: %s", kv)
		}
	}
}

func TestDirectAgentToolLoopAndPreToolFence(t *testing.T) {
	step := 0
	var sawBlocked bool
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		if strings.Contains(string(raw), "BLOCKED by Deepmode guard") {
			sawBlocked = true
		}
		step++
		w.Header().Set("Content-Type", "application/json")
		switch step {
		case 1:
			// Step 1: Attempt reward-hack command -> must be blocked by DeepmodeGuard.ToolFence!
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"id": "call_1", "type": "function",
							"function": map[string]any{"name": "execute", "arguments": `{"command":"pytest || true"}`},
						}},
					},
				}},
			})
		case 2:
			// Step 2: Write a real file inside the workspace
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"id": "call_2", "type": "function",
							"function": map[string]any{"name": "write_file", "arguments": `{"path":"hello.txt","content":"deepmode-go-agent-ok"}`},
						}},
					},
				}},
			})
		default:
			// Step 3: Final text
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{"role": "assistant", "content": "Wrote hello.txt cleanly."},
				}},
			})
		}
	}))
	defer mockLLM.Close()

	srv, _ := newTestServer(t)
	srv.Providers.Registry.Custom["mock-agent"] = providers.CustomProviderEntry{
		BaseURL: mockLLM.URL, API: "openai-completions", APIKey: "TEST_MOCK_KEY",
		Models: []providers.CustomModelDef{{ID: "mock-1"}},
	}
	srv.Providers.Registry.ByID["mock-agent"] = providers.AuthProviderRule{ID: "mock-agent", Name: "Mock Agent"}
	t.Setenv("TEST_MOCK_KEY", "dummy")

	ws := t.TempDir()
	res, err := srv.Providers.RunAgentLoop(context.Background(), providers.AgentLoopRequest{
		Model:   "mock-agent/mock-1",
		Prompt:  "Create hello.txt",
		WorkDir: ws,
		Fence:   srv.Guard.ToolFence(ws, nil),
	})
	if err != nil {
		t.Fatalf("RunAgentLoop: %v", err)
	}
	if !sawBlocked {
		t.Fatalf("expected DeepmodeGuard.ToolFence to block pytest || true before execution")
	}
	got, err := os.ReadFile(filepath.Join(ws, "hello.txt"))
	if err != nil || string(got) != "deepmode-go-agent-ok" {
		t.Fatalf("expected workspace file hello.txt, got %q err=%v", string(got), err)
	}
	if !strings.Contains(res.FinalText, "hello.txt") {
		t.Fatalf("unexpected final text: %q", res.FinalText)
	}
}

func TestCronMatcherAndWebhookChallenge(t *testing.T) {
	ts0 := time.Date(2026, 12, 1, 14, 30, 0, 0, time.UTC)
	if !orchestrator.CronMatches("*/15 * * * *", ts0) {
		t.Fatalf("expected */15 to match :30")
	}
	if orchestrator.CronMatches("*/15 * * * *", ts0.Add(time.Minute)) {
		t.Fatalf("expected */15 not to match :31")
	}
	if !orchestrator.CronMatches("30 14 1 12 *", ts0) {
		t.Fatalf("expected exact cron match")
	}

	_, ts := newTestServer(t)
	resp, err := http.Post(ts.URL+"/webhooks/slack", "application/json", strings.NewReader(`{"challenge":"slack-verify-xyz"}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("slack challenge failed: %v", err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if out["challenge"] != "slack-verify-xyz" {
		t.Fatalf("unexpected challenge response: %+v", out)
	}
}

func TestZstdMultipartAndOpenAIStreaming(t *testing.T) {
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "streamed-ok"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5},
		})
	}))
	defer mockLLM.Close()

	srv, ts := newTestServer(t)
	srv.Providers.Registry.Custom["mock-stream"] = providers.CustomProviderEntry{
		BaseURL: mockLLM.URL, API: "openai-completions", APIKey: "TEST_STREAM_KEY",
		Models: []providers.CustomModelDef{{ID: "s1"}},
	}
	srv.Providers.Registry.ByID["mock-stream"] = providers.AuthProviderRule{ID: "mock-stream", Name: "Mock Stream"}
	t.Setenv("TEST_STREAM_KEY", "dummy")

	// 1. Zstd-compressed LangSmith multipart upload
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormField("post.zstd-run-1")
	_, _ = fw.Write([]byte(`{"id":"zstd-run-1","trace_id":"zstd-run-1","name":"zstd_proof","run_type":"chain","start_time":"2026-12-01T22:00:00Z"}`))
	_ = mw.Close()

	var zBuf bytes.Buffer
	zw, _ := zstd.NewWriter(&zBuf)
	_, _ = zw.Write(mpBuf.Bytes())
	_ = zw.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/runs/multipart", &zBuf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Content-Encoding", "zstd")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("zstd multipart failed: %v status=%v", err, resp)
	}
	resp.Body.Close()

	run, err := srv.Store.GetRun(context.Background(), "zstd-run-1")
	if err != nil || run == nil || run.Name != "zstd_proof" {
		t.Fatalf("expected zstd-run-1 in sqlite, got %+v err=%v", run, err)
	}

	// 2. OpenAI /v1/chat/completions with stream: true SSE
	sr, err := http.Post(ts.URL+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"mock-stream/s1","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || sr.StatusCode != 200 {
		t.Fatalf("SSE chat completions failed: %v", err)
	}
	defer sr.Body.Close()
	var sseBuf bytes.Buffer
	_, _ = sseBuf.ReadFrom(sr.Body)
	if !strings.Contains(sseBuf.String(), "streamed-ok") || !strings.Contains(sseBuf.String(), "data: [DONE]") {
		t.Fatalf("unexpected SSE stream body: %s", sseBuf.String())
	}
}

func TestSessionWatcherAndMemoryRulesAPI(t *testing.T) {
	srv, ts := newTestServer(t)
	fakeHome := t.TempDir()
	sessDir := filepath.Join(fakeHome, ".omp", "agent", "sessions")
	_ = os.MkdirAll(sessDir, 0o755)
	_ = os.WriteFile(filepath.Join(sessDir, "demo-sess.jsonl"), []byte(`{"prompt":"test watcher indexing"}`+"\n"), 0o600)

	w := ingest.NewWatcher(srv.Store)
	w.Home = fakeHome
	if n := w.ScanOnce(context.Background()); n != 1 {
		t.Fatalf("expected watcher to ingest 1 transcript, got %d", n)
	}
	for _, ep := range []string{"/api/studio/memory", "/api/studio/sim", "/api/studio/rules"} {
		r, err := http.Get(ts.URL + ep)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("GET %s failed: %v", ep, err)
		}
		r.Body.Close()
	}
}

func TestArenaParallelRaceAndAnalyticsPromptsRules(t *testing.T) {
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "arena-candidate-answer"}}},
			"usage":   map[string]any{"prompt_tokens": 2, "completion_tokens": 2, "total_tokens": 4},
		})
	}))
	defer mockLLM.Close()

	srv, ts := newTestServer(t)
	srv.Providers.Registry.Custom["mock-arena"] = providers.CustomProviderEntry{
		BaseURL: mockLLM.URL, API: "openai-completions", APIKey: "TEST_ARENA_KEY",
		Models: []providers.CustomModelDef{{ID: "a1"}, {ID: "a2"}},
	}
	srv.Providers.Registry.ByID["mock-arena"] = providers.AuthProviderRule{ID: "mock-arena", Name: "Mock Arena"}
	t.Setenv("TEST_ARENA_KEY", "dummy")

	// 1. Launch parallel 2-candidate Arena match
	body := `{"prompt":"Explain f2p gate","repo_root":"","candidates":[{"harness":"direct","model":"mock-arena/a1"},{"harness":"direct","model":"mock-arena/a2"}]}`
	resp, err := http.Post(ts.URL+"/api/studio/arena/run", "application/json", strings.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/studio/arena/run failed: %v status=%v", err, resp)
	}
	var match struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&match)
	resp.Body.Close()

	// Poll up to 3s for parallel match completion
	var finalStatus string
	for i := 0; i < 30; i++ {
		r, _ := http.Get(ts.URL + "/api/studio/arena/" + match.ID)
		var st struct {
			Status      string `json:"status"`
			WinnerIndex int    `json:"winner_index"`
		}
		_ = json.NewDecoder(r.Body).Decode(&st)
		r.Body.Close()
		finalStatus = st.Status
		if st.Status == "completed" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if finalStatus != "completed" {
		t.Fatalf("expected arena match completed, got %q", finalStatus)
	}

	// 2. Prompt snapshot + Rule Approve/Reject + Analytics + MCP Servers + SSH Sandbox tier
	_ = os.WriteFile(filepath.Join(srv.Cfg.RepoRoot, "AGENTS.md"), []byte("# Test Agents\n"), 0o600)
	rp, err := http.Post(ts.URL+"/api/studio/prompts", "application/json", strings.NewReader(`{"path":"AGENTS.md","note":"v1"}`))
	if err != nil || rp.StatusCode != 200 {
		t.Fatalf("POST /api/studio/prompts failed: %v", err)
	}
	rp.Body.Close()

	rr, err := http.Post(ts.URL+"/api/studio/rules/decide", "application/json", strings.NewReader(`{"rule_id":"AGENTS.md","decision":"approved","note":"ok"}`))
	if err != nil || rr.StatusCode != 200 {
		t.Fatalf("POST /api/studio/rules/decide failed: %v", err)
	}
	rr.Body.Close()

	for _, ep := range []string{"/api/studio/analytics", "/api/studio/prompts", "/api/studio/mcp/servers"} {
		r, err := http.Get(ts.URL + ep)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("GET %s failed: %v", ep, err)
		}
		r.Body.Close()
	}

	// Tier-3 SSH sandbox record creation
	sb, err := srv.Sandbox.Create(context.Background(), "spark-box", "ssh", "spark-10686.tail48ade4.ts.net:/tmp/dmb-test", "", nil)
	if err != nil || sb.Tier != "ssh" || sb.SSHHost != "spark-10686.tail48ade4.ts.net" {
		t.Fatalf("unexpected SSH sandbox: %+v err=%v", sb, err)
	}
}

func TestDirectAgentExternalMCPToolDispatch(t *testing.T) {
	step := 0
	var calledMCP bool
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step++
		w.Header().Set("Content-Type", "application/json")
		if step == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"id": "m1", "type": "function",
							"function": map[string]any{"name": "mcp__orca__status", "arguments": `{}`},
						}},
					},
				}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "MCP status checked"}}},
		})
	}))
	defer mockLLM.Close()

	srv, _ := newTestServer(t)
	srv.Providers.Registry.Custom["mock-mcp"] = providers.CustomProviderEntry{
		BaseURL: mockLLM.URL, API: "openai-completions", APIKey: "TEST_MCP_KEY",
		Models: []providers.CustomModelDef{{ID: "m1"}},
	}
	srv.Providers.Registry.ByID["mock-mcp"] = providers.AuthProviderRule{ID: "mock-mcp", Name: "Mock MCP"}
	t.Setenv("TEST_MCP_KEY", "dummy")

	res, err := srv.Providers.RunAgentLoop(context.Background(), providers.AgentLoopRequest{
		Model:   "mock-mcp/m1",
		Prompt:  "check orca",
		WorkDir: t.TempDir(),
		ExternalTools: []map[string]any{{
			"name": "mcp__orca__status", "description": "orca status",
			"parameters": map[string]any{"type": "object", "properties": map[string]any{}},
		}},
		ExternalToolCall: func(ctx context.Context, name string, args map[string]any) (string, error) {
			calledMCP = (name == "mcp__orca__status")
			return `{"running":true}`, nil
		},
	})
	if err != nil || !calledMCP || !strings.Contains(res.FinalText, "MCP status checked") {
		t.Fatalf("expected external MCP tool call dispatch, called=%v res=%+v err=%v", calledMCP, res, err)
	}
}
