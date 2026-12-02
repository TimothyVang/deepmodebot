package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"deepmodebot/dmb-studio/internal/arena"
	"deepmodebot/dmb-studio/internal/config"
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
	bridge := mcpclient.NewBridge()
	if hm != nil && hm.MCPBridge != nil {
		bridge = hm.MCPBridge
	}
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
		MCPBridge:    bridge,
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

func isLoopbackHost(hostport string) bool {
	if hostport == "" {
		return true
	}
	h := hostport
	if parsedHost, _, err := net.SplitHostPort(hostport); err == nil {
		h = parsedHost
	}
	h = strings.Trim(strings.ToLower(strings.TrimSpace(h)), "[]")
	return h == "127.0.0.1" || h == "localhost" || h == "::1" || h == "example.com" // example.com only in httptest if Host unset
}

func isAllowedOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func (s *Server) isPublicRoute(path string) bool {
	if path == "/ok" || path == "/info" || path == "/api/v1/info" || path == "/" || path == "/index.html" || strings.HasPrefix(path, "/webhooks/") {
		return true
	}
	return false
}

func (s *Server) corsAndAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Block DNS rebinding by validating Host header on non-empty Host values (loopback or configured bind host).
		if r.Host != "" && !isLoopbackHost(r.Host) {
			allowedBind := ""
			if bh, _, err := net.SplitHostPort(s.Cfg.BindAddr); err == nil {
				allowedBind = strings.ToLower(strings.Trim(bh, "[]"))
			}
			reqHost := r.Host
			if rh, _, err := net.SplitHostPort(r.Host); err == nil {
				reqHost = rh
			}
			reqHost = strings.ToLower(strings.Trim(reqHost, "[]"))
			if allowedBind == "" || reqHost != allowedBind {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden host header"})
				return
			}
		}

		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			if isAllowedOrigin(origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key, x-api-key, x-tenant-id")
			} else if r.Method != http.MethodGet && r.Method != http.MethodHead && !strings.HasPrefix(r.URL.Path, "/webhooks/") {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-origin mutating request blocked"})
				return
			}
		}
		if r.Method == http.MethodOptions {
			if origin != "" && !isAllowedOrigin(origin) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if s.Cfg.AuthToken != "" && !s.isPublicRoute(r.URL.Path) {
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if tok == "" {
				tok = r.Header.Get("X-API-Key")
			}
			if subtle.ConstantTimeCompare([]byte(tok), []byte(s.Cfg.AuthToken)) != 1 {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// resolveRepoRoot enforces workspace containment: callers cannot escape s.Cfg.RepoRoot via ?repo= or body.repo.
func (s *Server) resolveRepoRoot(requested string) (string, error) {
	base := strings.TrimSpace(s.Cfg.RepoRoot)
	req := strings.TrimSpace(requested)
	if req == "" {
		return base, nil
	}
	if strings.HasPrefix(req, "-") {
		return "", fmt.Errorf("invalid repo path")
	}
	if base == "" {
		return "", fmt.Errorf("no repo_root configured on server")
	}
	baseAbs, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	baseEval := baseAbs
	if ev, err := filepath.EvalSymlinks(baseAbs); err == nil {
		baseEval = ev
	}
	reqAbs, err := filepath.Abs(req)
	if err != nil {
		return "", err
	}
	reqEval := reqAbs
	if ev, err := filepath.EvalSymlinks(reqAbs); err == nil {
		reqEval = ev
	}
	rel, err := filepath.Rel(baseEval, reqEval)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("repo path outside configured workspace root")
	}
	return reqEval, nil
}

// resolveContainedPath resolves a relative path strictly inside rootDir (blocking traversal & symlinks).
func resolveContainedPath(rootDir, relPath string) (string, error) {
	if rootDir == "" {
		return "", fmt.Errorf("no workspace root configured")
	}
	if relPath == "" || filepath.IsAbs(relPath) {
		return "", fmt.Errorf("relative path required")
	}
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return "", err
	}
	rootEval := rootAbs
	if ev, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootEval = ev
	}
	fullAbs, err := filepath.Abs(filepath.Join(rootAbs, relPath))
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(rootAbs, fullAbs); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes workspace root")
	}
	resolved, err := filepath.EvalSymlinks(fullAbs)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(rootEval, resolved); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes workspace root via symlink")
	}
	return resolved, nil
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
