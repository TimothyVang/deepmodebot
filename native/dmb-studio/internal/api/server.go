package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"deepmodebot/dmb-studio/internal/config"
	"deepmodebot/dmb-studio/internal/arena"
	"deepmodebot/dmb-studio/internal/evals"
	"deepmodebot/dmb-studio/internal/guard"
	"deepmodebot/dmb-studio/internal/harness"
	"deepmodebot/dmb-studio/internal/mcpclient"
	"deepmodebot/dmb-studio/internal/orchestrator"
	"deepmodebot/dmb-studio/internal/providers"
	"deepmodebot/dmb-studio/internal/sandbox"
	"deepmodebot/dmb-studio/internal/store"
	"deepmodebot/dmb-studio/internal/ui"
)

// Server wires all 4 protocols + Studio UI + Provider Gateway onto one fast Go HTTP server.
type Server struct {
	Cfg          *config.RuntimeConfig
	Store        *store.Store
	Providers    *providers.Pool
	OAuth        *providers.OAuthManager
	Harness      *harness.Manager
	Guard        *guard.Engine
	Sandbox      *sandbox.Manager
	Orchestrator *orchestrator.Engine
	Evals        *evals.Runner
	Arena        *arena.Manager
	MCPBridge    *mcpclient.Bridge
}

func NewServer(cfg *config.RuntimeConfig, st *store.Store, pool *providers.Pool, oa *providers.OAuthManager, hm *harness.Manager, ge *guard.Engine, sm *sandbox.Manager, orch *orchestrator.Engine, ev *evals.Runner) *Server {
	return &Server{
		Cfg:          cfg,
		Store:        st,
		Providers:    pool,
		OAuth:        oa,
		Harness:      hm,
		Guard:        ge,
		Sandbox:      sm,
		Orchestrator: orch,
		Evals:        ev,
		Arena:        arena.NewManager(st, orch, sm),
		MCPBridge:    mcpclient.NewBridge(),
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// 1. LangSmith Observability, Evals & OTLP Wire API (keyless on localhost!)
	mux.HandleFunc("/info", s.handleLangSmithInfo)
	mux.HandleFunc("/api/v1/info", s.handleLangSmithInfo)
	mux.HandleFunc("/runs/batch", s.handleRunsBatch)
	mux.HandleFunc("/api/v1/runs/batch", s.handleRunsBatch)
	mux.HandleFunc("/runs/multipart", s.handleRunsMultipart)
	mux.HandleFunc("/api/v1/runs/multipart", s.handleRunsMultipart)
	mux.HandleFunc("/runs/query", s.handleRunsQuery)
	mux.HandleFunc("/api/v1/runs/query", s.handleRunsQuery)
	mux.HandleFunc("/runs", s.handleRunsRoot)
	mux.HandleFunc("/runs/", s.handleRunByID)
	mux.HandleFunc("/api/v1/runs", s.handleRunsRoot)
	mux.HandleFunc("/api/v1/runs/", s.handleRunByID)
	mux.HandleFunc("/sessions", s.handleSessions)
	mux.HandleFunc("/api/v1/sessions", s.handleSessions)
	mux.HandleFunc("/datasets", s.handleDatasets)
	mux.HandleFunc("/api/v1/datasets", s.handleDatasets)
	mux.HandleFunc("/examples", s.handleExamples)
	mux.HandleFunc("/api/v1/examples", s.handleExamples)
	mux.HandleFunc("/feedback", s.handleFeedback)
	mux.HandleFunc("/api/v1/feedback", s.handleFeedback)
	mux.HandleFunc("/v1/traces", s.handleOTLPTraces)

	// 2. LangGraph Agent Server Wire API (compatible with langgraph-sdk)
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]any{"ok": true}) })
	mux.HandleFunc("/assistants/search", s.handleAssistantsSearch)
	mux.HandleFunc("/assistants", s.handleAssistantsSearch)
	mux.HandleFunc("/threads/search", s.handleThreadsSearch)
	mux.HandleFunc("/threads", s.handleThreadsRoot)
	mux.HandleFunc("/threads/", s.handleThreadSubroutes)
	mux.HandleFunc("/store/items", s.handleStoreItems)
	mux.HandleFunc("/crons", s.handleCrons)

	// 3. LangSmith Sandbox v2 API
	mux.HandleFunc("/api/v2/sandboxes/boxes", s.handleSandboxesRoot)
	mux.HandleFunc("/api/v2/sandboxes/boxes/", s.handleSandboxSubroutes)

	// 4. OpenAI-Compatible Local Provider Gateway (routes to all 109 omp OAuth/custom/Maven providers)
	mux.HandleFunc("/v1/models", s.handleOpenAIModels)
	mux.HandleFunc("/v1/chat/completions", s.handleOpenAIChat)
	mux.HandleFunc("/v1/responses", s.handleOpenAIResponses)

	// 5. Streamable HTTP MCP Endpoint
	mux.HandleFunc("/mcp", s.handleMCPHTTP)

	// 6. Deepmode Studio Control Plane API
	mux.HandleFunc("/api/studio/stats", s.handleStudioStats)
	mux.HandleFunc("/api/studio/providers", s.handleStudioProviders)
	mux.HandleFunc("/api/studio/providers/login", s.handleStudioProviderLogin)
	mux.HandleFunc("/api/studio/providers/login/status", s.handleStudioProviderLoginStatus)
	mux.HandleFunc("/api/studio/providers/login/code", s.handleStudioProviderLoginCode)
	mux.HandleFunc("/api/studio/providers/apikey", s.handleStudioProviderAPIKey)
	mux.HandleFunc("/api/studio/harnesses", s.handleStudioHarnesses)
	mux.HandleFunc("/api/studio/config", s.handleStudioConfig)
	mux.HandleFunc("/api/studio/gates", s.handleStudioGates)
	mux.HandleFunc("/api/studio/quotas", s.handleStudioQuotas)
	mux.HandleFunc("/api/studio/experiments", s.handleStudioExperiments)
	mux.HandleFunc("/api/studio/evals/run", s.handleStudioEvalRun)
	mux.HandleFunc("/api/studio/threads/", s.handleStudioThreadDiff)
	mux.HandleFunc("/api/studio/memory", s.handleStudioMemory)
	mux.HandleFunc("/api/studio/sim", s.handleStudioSIM)
	mux.HandleFunc("/api/studio/rules", s.handleStudioRules)
	mux.HandleFunc("/api/studio/rules/decide", s.handleStudioRulesDecide)
	mux.HandleFunc("/api/studio/prompts", s.handleStudioPrompts)
	mux.HandleFunc("/api/studio/analytics", s.handleStudioAnalytics)
	mux.HandleFunc("/api/studio/arena", s.handleArenaRoot)
	mux.HandleFunc("/api/studio/arena/", s.handleArenaSubroutes)
	mux.HandleFunc("/api/studio/mcp/servers", s.handleStudioMCPServers)
	mux.HandleFunc("/api/studio/mcp/tools", s.handleStudioMCPTools)
	mux.HandleFunc("/api/studio/mcp/call", s.handleStudioMCPCall)
	mux.HandleFunc("/api/studio/events", s.handleStudioGlobalSSE)
	mux.HandleFunc("/webhooks/", s.handleChannelWebhook)
	// 7. Embedded Deepmode Studio Web UI
	mux.Handle("/", ui.FileServer())

	return s.corsAndAuth(mux)
}

func (s *Server) corsAndAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key, x-api-key, x-tenant-id")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if s.Cfg.AuthToken != "" && strings.HasPrefix(r.URL.Path, "/api/") {
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if tok == "" {
				tok = r.Header.Get("X-API-Key")
			}
			if tok != s.Cfg.AuthToken {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func decodeBody(r *http.Request, dst any) error {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func (s *Server) ServeStdioMCP(ctx context.Context, in io.Reader, out io.Writer) error {
	return s.runMCPStdio(ctx, in, out)
}
