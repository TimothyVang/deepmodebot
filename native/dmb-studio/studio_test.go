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
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"deepmodebot/dmb-studio/internal/api"
	"deepmodebot/dmb-studio/internal/arena"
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

func TestSecurityHardeningAuthCORSPathContainmentAndSSRF(t *testing.T) {
	srv, ts := newTestServer(t)
	srv.Cfg.AuthToken = "super-secret-studio-token"

	// 1. AuthToken protects /threads, /mcp, /v1/models, /api/v2/sandboxes/boxes, /api/studio/providers
	for _, ep := range []string{"/threads", "/mcp", "/v1/models", "/api/v2/sandboxes/boxes", "/api/studio/providers"} {
		resp, err := http.Get(ts.URL + ep)
		if err != nil {
			t.Fatalf("GET %s error: %v", ep, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 on %s without token, got %d", ep, resp.StatusCode)
		}
	}

	// Authorized request succeeds and never sends wildcard ACAO
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer super-secret-studio-token")
	req.Header.Set("Origin", "http://127.0.0.1:8765")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("expected 200 with bearer token, got %v %v", resp, err)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:8765" {
		t.Fatalf("expected reflected loopback ACAO, got %q", got)
	}
	resp.Body.Close()

	// 2. Cross-origin mutating request from evil site blocked (403)
	evilReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	evilReq.Header.Set("Authorization", "Bearer super-secret-studio-token")
	evilReq.Header.Set("Origin", "https://evil.example")
	evilResp, err := http.DefaultClient.Do(evilReq)
	if err != nil || evilResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST, got %v %v", evilResp, err)
	}
	evilResp.Body.Close()

	// 3. DNS rebinding Host header rejected (403)
	rebindReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/ok", nil)
	rebindReq.Host = "evil.attacker.com:8765"
	rebindResp, err := http.DefaultClient.Do(rebindReq)
	if err != nil || rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for DNS rebinding Host header, got %v %v", rebindResp, err)
	}
	rebindResp.Body.Close()

	// 4. Path traversal / arbitrary file read & write rejected (403)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.md")
	_ = os.WriteFile(outsideFile, []byte("TOP SECRET"), 0o600)

	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodPost, "/api/studio/prompts", `{"path":"` + filepath.ToSlash(outsideFile) + `"}`},
		{http.MethodPost, "/api/studio/prompts", `{"path":"../../outside.md"}`},
		{http.MethodGet, "/api/studio/memory?repo=" + filepath.ToSlash(outsideDir), ""},
		{http.MethodPost, "/api/studio/rules/decide", `{"repo":"` + filepath.ToSlash(outsideDir) + `","rule_id":"r1","decision":"approved"}`},
	} {
		r, _ := http.NewRequest(tc.method, ts.URL+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer super-secret-studio-token")
		r.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatalf("%s %s err: %v", tc.method, tc.path, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for %s %s, got %d", tc.method, tc.path, res.StatusCode)
		}
	}

	// 5. Sandbox name traversal & SSH option injection blocked
	if _, err := srv.Sandbox.Create(context.Background(), "../escape", "worktree", srv.Cfg.RepoRoot, "", nil); err == nil {
		t.Fatal("expected sandbox name traversal to be rejected")
	}
	if _, err := srv.Sandbox.Create(context.Background(), "ssh-bad", "ssh", "-oProxyCommand=id", "", nil); err == nil {
		t.Fatal("expected SSH option injection host to be rejected")
	}

	// 6. Secret proxy blocks unauthenticated and loopback/HTTP SSRF
	sb, err := srv.Sandbox.Create(context.Background(), "proxy-sec-test", "local", srv.Cfg.RepoRoot, "", map[string]map[string]string{
		"api.example.com": {"Authorization": "Bearer host-secret"},
	})
	if err != nil || sb.ProxyPort == 0 {
		t.Fatalf("create proxy sandbox failed: %v", err)
	}
	defer srv.Sandbox.Delete(context.Background(), "proxy-sec-test")
	pReq, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(sb.ProxyPort)+"/", nil)
	pReq.Header.Set("X-DMB-Target-URL", ts.URL+"/ok")
	pResp, err := http.DefaultClient.Do(pReq)
	if err != nil || pResp.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("expected 407 from secret proxy without token, got %v %v", pResp, err)
	}
	pResp.Body.Close()

	// 7. Guard CheckPath stops non-canonical ../repo/.git/hooks bypass; read_file on AGENTS.md allowed
	repo := srv.Cfg.RepoRoot
	nonCanon := filepath.Join(filepath.Dir(repo), "other", "..", filepath.Base(repo), ".git", "hooks", "pre-commit")
	if v := guard.CheckPath(nonCanon, repo, nil); v.Allowed {
		t.Fatalf("expected non-canonical .git/hooks path to be blocked")
	}
	fence := srv.Guard.ToolFence(repo, nil)
	if ok, _ := fence("read_file", map[string]any{"path": "AGENTS.md"}); !ok {
		t.Fatalf("expected read_file on AGENTS.md to be allowed")
	}
	if ok, _ := fence("write_file", map[string]any{"path": "AGENTS.md"}); ok {
		t.Fatalf("expected write_file on AGENTS.md to be blocked")
	}
}

func TestPerfCustomKeyCachingFTS5PunctuationAndAsyncRun(t *testing.T) {
	srv, ts := newTestServer(t)

	// 1. Custom !command API key resolution is cached across repeated calls
	counterFile := filepath.Join(t.TempDir(), "count.txt")
	var spec string
	if runtime.GOOS == "windows" {
		spec = `!echo x>>"` + counterFile + `" & echo cached-secret-token`
	} else {
		spec = `!echo x >> '` + counterFile + `' && echo cached-secret-token`
	}
	for i := 0; i < 5; i++ {
		tok, err := srv.Providers.Registry.ResolveCustomAPIKey(context.Background(), spec)
		if err != nil || tok != "cached-secret-token" {
			t.Fatalf("call %d unexpected key=%q err=%v", i, tok, err)
		}
	}
	rawCount, _ := os.ReadFile(counterFile)
	lines := strings.Split(strings.TrimSpace(string(rawCount)), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected custom key command to execute once (cached), executed %d times", len(lines))
	}

	// 2. FTS5 search with hyphens, slashes, and colons succeeds without syntax error
	_ = srv.Store.UpsertRun(context.Background(), &store.RunRecord{
		ID: "run-hyphen-123", Name: "foo/bar:baz", RunType: "chain", Status: "success",
		StartTime: store.NowISO(), EndTime: store.NowISO(),
	})
	r, err := http.Get(ts.URL + "/runs?q=foo/bar:baz")
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("expected 200 for punctuated FTS5 query, got %v %v", r, err)
	}
	r.Body.Close()

	// 3. Async POST /threads/{id}/runs completes in background after 202 Accepted using returned run_id
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(80 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "Async background complete"}}},
		})
	}))
	defer mockLLM.Close()
	srv.Providers.Registry.Custom["mock-async"] = providers.CustomProviderEntry{
		BaseURL: mockLLM.URL, API: "openai-completions", APIKey: "ASYNC_KEY",
		Models: []providers.CustomModelDef{{ID: "m1"}},
	}
	srv.Providers.Registry.ByID["mock-async"] = providers.AuthProviderRule{ID: "mock-async", Name: "Mock Async"}
	t.Setenv("ASYNC_KEY", "dummy")

	th, err := srv.Orchestrator.CreateThread(context.Background(), "deepmode-worker", "direct", "mock-async/m1", "", "none", nil)
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	ar, err := http.Post(ts.URL+"/threads/"+th.ThreadID+"/runs", "application/json", strings.NewReader(`{"prompt":"hello async"}`))
	if err != nil || ar.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /threads/{id}/runs failed: %v %v", ar, err)
	}
	var accepted struct {
		RunID string `json:"run_id"`
	}
	_ = json.NewDecoder(ar.Body).Decode(&accepted)
	ar.Body.Close()

	var doneRun *store.RunRecord
	for i := 0; i < 30; i++ {
		doneRun, _ = srv.Store.GetRun(context.Background(), accepted.RunID)
		if doneRun != nil && doneRun.Status == "success" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if doneRun == nil || doneRun.Status != "success" {
		t.Fatalf("expected async run %s to finish with status=success after 202, got %+v", accepted.RunID, doneRun)
	}
}

func TestStudioParityFixes(t *testing.T) {
	// 1. example.com Host header must be rejected (DNS-rebinding defense)
	srv, ts := newTestServer(t)
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/studio/config", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Host = "example.com"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do(example.com): %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Host: example.com, got %d", resp.StatusCode)
	}

	// 2. Guard toggles wire through config Load (env + repo config) and POST /api/studio/config -> live Guard
	t.Setenv("DMB_STUDIO_ENABLE_MUTATE", "1")
	t.Setenv("DMB_STUDIO_ENABLE_BLINDED_JUDGE", "true")
	t.Setenv("DMB_STUDIO_REVERT_ON_FAIL", "1")
	loaded := config.Load(t.TempDir())
	if !loaded.EnableMutate || !loaded.EnableBlindedJudge || !loaded.RevertOnFail {
		t.Fatalf("expected env guard toggles true, got %+v", loaded)
	}

	body := `{"enable_mutate":true,"enable_blinded_judge":true,"revert_on_fail":true}`
	cfgResp, err := http.Post(ts.URL+"/api/studio/config", "application/json", strings.NewReader(body))
	if err != nil || cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/studio/config failed: %v %v", cfgResp, err)
	}
	cfgResp.Body.Close()
	if !srv.Cfg.EnableMutate || !srv.Guard.EnableMutate || !srv.Guard.EnableBlindedJudge || !srv.Guard.RevertOnFail {
		t.Fatalf("expected live Guard toggles synced, cfg=%+v guard=%+v", srv.Cfg, srv.Guard)
	}

	// 3. LatestAttemptVerdicts counts only the final attempt per run, not earlier failed retries
	verdicts := []store.GateVerdictRecord{
		{RunID: "r1", Attempt: 1, GateName: "slop", OK: false},
		{RunID: "r1", Attempt: 1, GateName: "f2p", OK: false},
		{RunID: "r1", Attempt: 2, GateName: "slop", OK: true},
		{RunID: "r1", Attempt: 2, GateName: "f2p", OK: true},
		{RunID: "r0", Attempt: 3, GateName: "slop", OK: false},
	}
	latest := arena.LatestAttemptVerdicts(verdicts, "r1")
	if len(latest) != 2 || !latest[0].OK || !latest[1].OK {
		t.Fatalf("expected 2 passing verdicts from attempt 2 of r1, got %+v", latest)
	}
}
