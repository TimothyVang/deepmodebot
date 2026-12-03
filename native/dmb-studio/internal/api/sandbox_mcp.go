package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"deepmodebot/dmb-studio/internal/config"
	"deepmodebot/dmb-studio/internal/evals"
	"deepmodebot/dmb-studio/internal/orchestrator"
	"deepmodebot/dmb-studio/internal/store"
)

// --- LangSmith Sandbox v2 API (/api/v2/sandboxes/boxes...) ---

func (s *Server) handleSandboxesRoot(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"sandboxes": s.Sandbox.List()})
	case http.MethodPost:
		var body struct {
			Name       string                       `json:"name"`
			Tier       string                       `json:"tier"`
			RepoRoot   string                       `json:"repo_root"`
			ThreadID   string                       `json:"thread_id"`
			ProxyRules map[string]map[string]string `json:"proxy_rules"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if body.Tier != "ssh" {
			resolved, rErr := s.resolveRepoRoot(body.RepoRoot)
			if rErr != nil {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": rErr.Error()})
				return
			}
			body.RepoRoot = resolved
		}
		sb, err := s.Sandbox.Create(r.Context(), body.Name, body.Tier, body.RepoRoot, body.ThreadID, body.ProxyRules)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, sb)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "GET or POST required"})
	}
}

func (s *Server) handleSandboxSubroutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v2/sandboxes/boxes/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing sandbox name"})
		return
	}
	name := parts[0]
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			sb, ok := s.Sandbox.Get(name)
			if !ok {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": "sandbox not found"})
				return
			}
			writeJSON(w, http.StatusOK, sb)
		case http.MethodDelete:
			_ = s.Sandbox.Delete(r.Context(), name)
			writeJSON(w, http.StatusOK, map[string]any{"deleted": name})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "GET or DELETE required"})
		}
		return
	}
	if parts[1] == "execute" && r.Method == http.MethodPost {
		var body struct {
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		res, err := s.Sandbox.Execute(r.Context(), name, body.Command, time.Duration(body.Timeout)*time.Second)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown sandbox subroute"})
}

// --- Streamable HTTP /mcp & stdio MCP JSON-RPC 2.0 Server ---

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func (s *Server) handleMCPHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusOK, map[string]any{
			"name":     "deepmodebot-studio",
			"protocol": "mcp-streamable-http",
			"tools":    mcpToolDefinitions(),
		})
		return
	}
	var req rpcRequest
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	resp := s.dispatchMCP(r.Context(), req)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) runMCPStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
			continue
		}
		resp := s.dispatchMCP(ctx, req)
		b, _ := json.Marshal(resp)
		_, _ = fmt.Fprintln(out, string(b))
	}
	return scanner.Err()
}

func mcpToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "thread_create",
			"description": "Create a durable Deepmode Studio thread with optional isolated git worktree sandbox.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
				"harness":      map[string]any{"type": "string", "description": "auto|agy|claude|codex|omp|direct"},
				"model":        map[string]any{"type": "string"},
				"repo_root":    map[string]any{"type": "string"},
				"sandbox_tier": map[string]any{"type": "string", "description": "worktree|docker|none"},
			}},
		},
		{
			"name":        "thread_run",
			"description": "Run a guarded turn on a durable thread using user subscription CLIs or omp OAuth/Maven providers.",
			"inputSchema": map[string]any{"type": "object", "required": []string{"thread_id", "prompt"}, "properties": map[string]any{
				"thread_id":        map[string]any{"type": "string"},
				"prompt":           map[string]any{"type": "string"},
				"harness":          map[string]any{"type": "string"},
				"model":            map[string]any{"type": "string"},
				"force_code_gates": map[string]any{"type": "boolean"},
			}},
		},
		{
			"name":        "thread_fork",
			"description": "Time-travel fork an existing thread (optionally switching harness or model).",
			"inputSchema": map[string]any{"type": "object", "required": []string{"thread_id"}, "properties": map[string]any{
				"thread_id":     map[string]any{"type": "string"},
				"checkpoint_id": map[string]any{"type": "string"},
				"harness":       map[string]any{"type": "string"},
				"model":         map[string]any{"type": "string"},
			}},
		},
		{
			"name":        "trace_query",
			"description": "Query local LangSmith/Deepmode Studio traces with optional FTS5 full-text search.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
				"query":     map[string]any{"type": "string"},
				"thread_id": map[string]any{"type": "string"},
				"harness":   map[string]any{"type": "string"},
				"limit":     map[string]any{"type": "integer"},
			}},
		},
		{
			"name":        "providers_list",
			"description": "List connected omp OAuth, custom models.yml (Maven/Spark/Qwen), and local Deepmode Studio providers (secrets redacted).",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
				"connected_only": map[string]any{"type": "boolean"},
			}},
		},
		{
			"name":        "sandbox_exec",
			"description": "Run a shell command inside a named local Deepmode sandbox.",
			"inputSchema": map[string]any{"type": "object", "required": []string{"name", "command"}, "properties": map[string]any{
				"name":    map[string]any{"type": "string"},
				"command": map[string]any{"type": "string"},
			}},
		},
	}
}

func (s *Server) dispatchMCP(ctx context.Context, req rpcRequest) map[string]any {
	ok := func(res any) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": res}
	}
	fail := func(code int, msg string) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": code, "message": msg}}
	}
	switch req.Method {
	case "initialize":
		return ok(map[string]any{
			"protocolVersion": "2025-11-25",
			"serverInfo":      map[string]any{"name": "deepmodebot-studio", "version": "0.12.0"},
			"capabilities":    map[string]any{"tools": map[string]any{}},
		})
	case "tools/list":
		return ok(map[string]any{"tools": mcpToolDefinitions()})
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return fail(-32602, err.Error())
		}
		res, err := s.callMCPTool(ctx, p.Name, p.Arguments)
		if err != nil {
			return ok(map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": err.Error()}}})
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		return ok(map[string]any{"content": []map[string]any{{"type": "text", "text": string(b)}}})
	default:
		return fail(-32601, "method not found: "+req.Method)
	}
}

func (s *Server) callMCPTool(ctx context.Context, name string, args map[string]any) (any, error) {
	str := func(k string) string { v, _ := args[k].(string); return v }
	switch name {
	case "thread_create":
		return s.Orchestrator.CreateThread(ctx, "deepmode-worker", str("harness"), str("model"), str("repo_root"), str("sandbox_tier"), nil)
	case "thread_run":
		force, _ := args["force_code_gates"].(bool)
		return s.Orchestrator.ExecuteRun(ctx, str("thread_id"), orchestrator.RunInput{
			Prompt: str("prompt"), Harness: str("harness"), Model: str("model"), ForceCodeGates: force,
		})
	case "thread_fork":
		return s.Orchestrator.ForkThread(ctx, str("thread_id"), str("checkpoint_id"), str("harness"), str("model"))
	case "trace_query":
		lim := 50
		if f, ok := args["limit"].(float64); ok && f > 0 {
			lim = int(f)
		}
		return s.Store.ListRuns(ctx, store.RunFilter{Query: str("query"), ThreadID: str("thread_id"), Harness: str("harness"), Limit: lim})
	case "providers_list":
		connOnly, _ := args["connected_only"].(bool)
		return s.Providers.ListSummaries(ctx, connOnly), nil
	case "sandbox_exec":
		return s.Sandbox.Execute(ctx, str("name"), str("command"), 120*time.Second)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

// --- Deepmode Studio Control Plane API (/api/studio/*) ---

func (s *Server) handleStudioStats(w http.ResponseWriter, r *http.Request) {
	st, _ := s.Store.Stats(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"stats":               st,
		"bind_addr":           s.Cfg.BindAddr,
		"db_path":             s.Cfg.DBPath,
		"omp_agent_dir":       s.Cfg.OmpAgentDir,
		"omp_db_connected":    s.Providers.OmpDBPath != "",
		"ca_bundle":           s.Cfg.CABundle,
		"use_subscription":    s.Cfg.UseSubscription,
		"connected_providers": len(s.Providers.ListSummaries(r.Context(), true)),
		"total_providers":     len(s.Providers.Registry.ByID),
	})
}

func (s *Server) handleStudioProviders(w http.ResponseWriter, r *http.Request) {
	connectedOnly := r.URL.Query().Get("connected") == "true" || r.URL.Query().Get("connected") == "1"
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	all := s.Providers.ListSummaries(r.Context(), connectedOnly)
	if q != "" {
		filtered := all[:0]
		for _, p := range all {
			if strings.Contains(strings.ToLower(p.ID), q) || strings.Contains(strings.ToLower(p.Name), q) {
				filtered = append(filtered, p)
			}
		}
		all = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": all, "total": len(all)})
}

func (s *Server) handleStudioProviderLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "POST required"})
		return
	}
	var body struct {
		Provider string `json:"provider"`
	}
	if err := decodeBody(r, &body); err != nil || body.Provider == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "provider required"})
		return
	}
	sess, err := s.OAuth.StartLogin(r.Context(), body.Provider)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleStudioProviderLoginStatus(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("session_id")
	sess, ok := s.OAuth.Get(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleStudioProviderLoginCode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
		Code      string `json:"code"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.OAuth.CompleteManualCode(r.Context(), body.SessionID, body.Code); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "complete"})
}

func (s *Server) handleStudioProviderAPIKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string `json:"provider"`
		APIKey   string `json:"api_key"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.OAuth.SaveAPIKey(r.Context(), body.Provider, body.APIKey); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "provider": body.Provider})
}

func (s *Server) handleStudioHarnesses(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"harnesses": s.Harness.DetectAll(r.Context()),
		"priority":  s.Cfg.HarnessPriority,
		"allowed":   s.Cfg.AllowedHarnesses,
	})
}

func (s *Server) handleStudioConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		var patch struct {
			AllowedHarnesses   []string `json:"allowed_harnesses"`
			HarnessPriority    []string `json:"harness_priority"`
			DefaultHarness     string   `json:"default_harness"`
			DefaultSandbox     string   `json:"default_sandbox"`
			UseSubscription    *bool    `json:"use_subscription"`
			EnableMutate       *bool    `json:"enable_mutate"`
			EnableBlindedJudge *bool    `json:"enable_blinded_judge"`
			RevertOnFail       *bool    `json:"revert_on_fail"`
		}
		if err := decodeBody(r, &patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if len(patch.AllowedHarnesses) > 0 {
			s.Cfg.AllowedHarnesses = patch.AllowedHarnesses
		}
		if len(patch.HarnessPriority) > 0 {
			s.Cfg.HarnessPriority = patch.HarnessPriority
		}
		if patch.DefaultHarness != "" {
			s.Cfg.DefaultHarness = patch.DefaultHarness
		}
		if patch.DefaultSandbox != "" {
			s.Cfg.DefaultSandbox = patch.DefaultSandbox
		}
		if patch.UseSubscription != nil {
			s.Cfg.UseSubscription = *patch.UseSubscription
		}
		if patch.EnableMutate != nil {
			s.Cfg.EnableMutate = *patch.EnableMutate
			if s.Guard != nil {
				s.Guard.EnableMutate = *patch.EnableMutate
			}
		}
		if patch.EnableBlindedJudge != nil {
			s.Cfg.EnableBlindedJudge = *patch.EnableBlindedJudge
			if s.Guard != nil {
				s.Guard.EnableBlindedJudge = *patch.EnableBlindedJudge
			}
		}
		if patch.RevertOnFail != nil {
			s.Cfg.RevertOnFail = *patch.RevertOnFail
			if s.Guard != nil {
				s.Guard.RevertOnFail = *patch.RevertOnFail
			}
		}
		_ = config.SaveUserConfig(s.Cfg)
	}
	writeJSON(w, http.StatusOK, s.Cfg)
}

func (s *Server) handleStudioGates(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListGateVerdicts(r.Context(), r.URL.Query().Get("thread_id"), 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"verdicts": list})
}

func (s *Server) handleStudioQuotas(w http.ResponseWriter, r *http.Request) {
	list, _ := s.Store.ListQuotaEvents(r.Context(), 100)
	writeJSON(w, http.StatusOK, map[string]any{"events": list})
}

func (s *Server) handleStudioExperiments(w http.ResponseWriter, r *http.Request) {
	list, _ := s.Store.ListExperiments(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"experiments": list})
}

func (s *Server) handleStudioEvalRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "POST required"})
		return
	}
	var spec evals.RunSpec
	if err := decodeBody(r, &spec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	exp, err := s.Evals.RunDataset(r.Context(), spec)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, exp)
}

func (s *Server) handleStudioThreadDiff(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/studio/threads/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) >= 2 && parts[1] == "diff" {
		t, err := s.Store.GetThread(r.Context(), parts[0])
		if err != nil || t == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "thread not found"})
			return
		}
		diff := s.Sandbox.Diff(r.Context(), t.WorktreePath, t.BaseCommit)
		writeJSON(w, http.StatusOK, map[string]any{"thread_id": t.ThreadID, "base_commit": t.BaseCommit, "worktree": t.WorktreePath, "diff": diff})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
}

func (s *Server) handleStudioGlobalSSE(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)
	ch, unsub := s.Orchestrator.Subscribe("*")
	defer unsub()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			raw, _ := json.Marshal(ev)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Event, string(raw))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func (s *Server) handleWebhookIngress(w http.ResponseWriter, r *http.Request) {
	source := strings.TrimPrefix(r.URL.Path, "/webhooks/")
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	_ = s.Store.UpsertRun(r.Context(), &store.RunRecord{
		SessionName: "webhooks",
		Name:        "webhook:" + source,
		RunType:     "chain",
		Status:      "success",
		Harness:     "webhook",
		StartTime:   store.NowISO(),
		EndTime:     store.NowISO(),
		Inputs:      body,
		Tags:        []string{"webhook", source},
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "source": source})
}
