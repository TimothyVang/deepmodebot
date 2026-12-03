package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"deepmodebot/dmb-studio/internal/orchestrator"
	"deepmodebot/dmb-studio/internal/providers"
	"deepmodebot/dmb-studio/internal/store"
	"github.com/google/uuid"
)

func (s *Server) handleAssistantsSearch(w http.ResponseWriter, r *http.Request) {
	now := store.NowISO()
	writeJSON(w, http.StatusOK, []map[string]any{
		{
			"assistant_id": "deepmode-worker",
			"graph_id":     "deepmode-worker",
			"name":         "Deepmode Worker (Guarded Multi-Harness)",
			"config":       map[string]any{"configurable": map[string]any{"default_harness": s.Cfg.DefaultHarness}},
			"metadata":     map[string]any{"self_hosted": true, "subscription_first": s.Cfg.UseSubscription},
			"created_at":   now,
			"updated_at":   now,
		},
	})
}

func (s *Server) handleThreadsSearch(w http.ResponseWriter, r *http.Request) {
	threads, err := s.Store.ListThreads(r.Context(), 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, threads)
}

func (s *Server) handleThreadsRoot(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleThreadsSearch(w, r)
	case http.MethodPost:
		var body struct {
			AssistantID string          `json:"assistant_id"`
			Harness     string          `json:"harness"`
			Model       string          `json:"model"`
			RepoRoot    string          `json:"repo_root"`
			SandboxTier string          `json:"sandbox_tier"`
			Metadata    json.RawMessage `json:"metadata"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		repoRoot := body.RepoRoot
		if body.SandboxTier != "ssh" && repoRoot != "" {
			resolved, rErr := s.resolveRepoRoot(repoRoot)
			if rErr != nil {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": rErr.Error()})
				return
			}
			repoRoot = resolved
		}
		t, err := s.Orchestrator.CreateThread(r.Context(), body.AssistantID, body.Harness, body.Model, repoRoot, body.SandboxTier, body.Metadata)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, t)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "GET or POST required"})
	}
}

func (s *Server) handleThreadSubroutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/threads/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing thread_id"})
		return
	}
	tid := parts[0]

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			t, err := s.Store.GetThread(r.Context(), tid)
			if err != nil || t == nil {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": "thread not found"})
				return
			}
			writeJSON(w, http.StatusOK, t)
		case http.MethodDelete:
			_ = s.Store.DeleteThread(r.Context(), tid)
			writeJSON(w, http.StatusOK, map[string]any{"deleted": tid})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "GET or DELETE required"})
		}
		return
	}

	switch parts[1] {
	case "state":
		t, err := s.Store.GetThread(r.Context(), tid)
		if err != nil || t == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "thread not found"})
			return
		}
		cps, _ := s.Store.ListCheckpoints(r.Context(), tid)
		cpID := ""
		if len(cps) > 0 {
			cpID = cps[0].CheckpointID
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"values":     t.Values,
			"next":       []string{},
			"checkpoint": map[string]any{"thread_id": tid, "checkpoint_id": cpID},
			"metadata":   t.Metadata,
			"created_at": t.UpdatedAt,
		})
	case "history":
		cps, err := s.Store.ListCheckpoints(r.Context(), tid)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, cps)
	case "copy":
		var body struct {
			CheckpointID string `json:"checkpoint_id"`
			Harness      string `json:"harness"`
			Model        string `json:"model"`
		}
		_ = decodeBody(r, &body)
		child, err := s.Orchestrator.ForkThread(r.Context(), tid, body.CheckpointID, body.Harness, body.Model)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, child)
	case "runs":
		s.handleThreadRuns(w, r, tid, parts[2:])
	case "steer":
		s.handleThreadSteer(w, r, tid)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown thread subroute"})
	}
}

func (s *Server) handleThreadRuns(w http.ResponseWriter, r *http.Request, tid string, sub []string) {
	if len(sub) == 0 {
		if r.Method == http.MethodGet {
			runs, _ := s.Store.ListRuns(r.Context(), store.RunFilter{ThreadID: tid, RootOnly: true, Limit: 100})
			writeJSON(w, http.StatusOK, runs)
			return
		}
		if r.Method == http.MethodPost {
			in, err := parseRunInput(r)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			runID := uuid.NewString()
			in.RunID = runID
			go func() {
				bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				defer cancel()
				_, _ = s.Orchestrator.ExecuteRun(bgCtx, tid, in)
			}()
			writeJSON(w, http.StatusAccepted, map[string]any{
				"run_id":     runID,
				"thread_id":  tid,
				"status":     "pending",
				"created_at": store.NowISO(),
			})
			return
		}
	}
	if len(sub) == 1 && sub[0] == "wait" && r.Method == http.MethodPost {
		in, err := parseRunInput(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		run, err := s.Orchestrator.ExecuteRun(r.Context(), tid, in)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "run": run})
			return
		}
		writeJSON(w, http.StatusOK, run)
		return
	}
	if len(sub) == 1 && sub[0] == "stream" && r.Method == http.MethodPost {
		in, err := parseRunInput(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, _ := w.(http.Flusher)

		ch, unsub := s.Orchestrator.Subscribe(tid)
		defer unsub()

		done := make(chan error, 1)
		go func() {
			_, runErr := s.Orchestrator.ExecuteRun(r.Context(), tid, in)
			done <- runErr
			close(done)
		}()

		emitEvent := func(ev orchestrator.ThreadEvent) bool {
			raw, _ := json.Marshal(ev.Data)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Event, string(raw))
			if flusher != nil {
				flusher.Flush()
			}
			return ev.Event == "end" || ev.Event == "error"
		}

		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-ch:
				if emitEvent(ev) {
					return
				}
			case runErr := <-done:
				// Drain any remaining buffered events before returning
				terminated := false
				for {
					select {
					case ev := <-ch:
						if emitEvent(ev) {
							terminated = true
						}
					default:
						goto drained
					}
				}
			drained:
				if !terminated && runErr != nil {
					raw, _ := json.Marshal(map[string]any{"error": runErr.Error()})
					_, _ = fmt.Fprintf(w, "event: error\ndata: %s\n\n", string(raw))
					if flusher != nil {
						flusher.Flush()
					}
				}
				return
			}
		}
	}
	if len(sub) == 2 && sub[1] == "cancel" {
		ok := s.Orchestrator.CancelRun(sub[0])
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": ok, "run_id": sub[0]})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "unsupported thread runs route"})
}

func parseRunInput(r *http.Request) (orchestrator.RunInput, error) {
	var raw struct {
		Prompt         string          `json:"prompt"`
		Harness        string          `json:"harness"`
		Model          string          `json:"model"`
		ForceCodeGates bool            `json:"force_code_gates"`
		Input          json.RawMessage `json:"input"`
		Config         struct {
			Configurable map[string]any `json:"configurable"`
		} `json:"config"`
	}
	if err := decodeBody(r, &raw); err != nil {
		return orchestrator.RunInput{}, err
	}
	prompt := raw.Prompt
	if prompt == "" && len(raw.Input) > 0 {
		var m map[string]any
		if json.Unmarshal(raw.Input, &m) == nil {
			if p, ok := m["prompt"].(string); ok {
				prompt = p
			} else if q, ok := m["query"].(string); ok {
				prompt = q
			} else if msgs, ok := m["messages"].([]any); ok && len(msgs) > 0 {
				if last, ok := msgs[len(msgs)-1].(map[string]any); ok {
					if c, ok := last["content"].(string); ok {
						prompt = c
					}
				}
			}
		}
	}
	h := raw.Harness
	if h == "" && raw.Config.Configurable != nil {
		if v, ok := raw.Config.Configurable["harness"].(string); ok {
			h = v
		}
	}
	mdl := raw.Model
	if mdl == "" && raw.Config.Configurable != nil {
		if v, ok := raw.Config.Configurable["model"].(string); ok {
			mdl = v
		}
	}
	return orchestrator.RunInput{
		Prompt:         prompt,
		Harness:        h,
		Model:          mdl,
		ForceCodeGates: raw.ForceCodeGates,
	}, nil
}

func (s *Server) handleStoreItems(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPut, http.MethodPost:
		var body struct {
			Namespace []string        `json:"namespace"`
			Key       string          `json:"key"`
			Value     json.RawMessage `json:"value"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		ns := strings.Join(body.Namespace, "/")
		if err := s.Store.PutStoreItem(r.Context(), ns, body.Key, body.Value); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case http.MethodGet:
		ns := r.URL.Query().Get("namespace")
		key := r.URL.Query().Get("key")
		val, found, err := s.Store.GetStoreItem(r.Context(), ns, key)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "item not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"namespace": strings.Split(ns, "/"), "key": key, "value": val})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "GET/PUT/POST required"})
	}
}

func (s *Server) handleCrons(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var sc store.ScheduleRecord
		if err := decodeBody(r, &sc); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		sc.Enabled = true
		if err := s.Store.SaveSchedule(r.Context(), &sc); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, sc)
	default:
		list, err := s.Store.ListSchedules(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, list)
	}
}

// --- OpenAI-Compatible Local Provider Gateway (/v1/models, /v1/chat/completions, /v1/responses) ---

func (s *Server) handleOpenAIModels(w http.ResponseWriter, r *http.Request) {
	summaries := s.Providers.ListSummaries(r.Context(), true)
	var data []map[string]any
	now := time.Now().Unix()
	for _, ps := range summaries {
		models := ps.Models
		if len(models) == 0 && ps.DefaultModel != "" {
			models = []string{ps.DefaultModel}
		}
		for _, mid := range models {
			data = append(data, map[string]any{
				"id":       ps.ID + "/" + mid,
				"object":   "model",
				"created":  now,
				"owned_by": ps.ID,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (s *Server) handleOpenAIChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "POST required"})
		return
	}
	var req providers.CompletionRequest
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	start := time.Now()
	res, err := s.Providers.Complete(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}
	// Automatically trace every gateway call in Studio SQLite!
	inRaw, _ := json.Marshal(req)
	outRaw, _ := json.Marshal(map[string]any{"text": res.Text})
	_ = s.Store.UpsertRun(r.Context(), &store.RunRecord{
		ID:               uuid.NewString(),
		SessionName:      "provider-gateway",
		Name:             "gateway:" + res.Provider + "/" + res.Model,
		RunType:          "llm",
		Status:           "success",
		Harness:          "provider-gateway",
		Provider:         res.Provider,
		Model:            res.Model,
		StartTime:        start.UTC().Format(time.RFC3339Nano),
		EndTime:          store.NowISO(),
		LatencyMs:        time.Since(start).Milliseconds(),
		PromptTokens:     res.PromptTokens,
		CompletionTokens: res.CompletionTokens,
		TotalTokens:      res.TotalTokens,
		Inputs:           inRaw,
		Outputs:          outRaw,
		Tags:             []string{"gateway", res.Provider},
	})
	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, _ := w.(http.Flusher)
		cid := "chatcmpl-" + uuid.NewString()[:12]
		mdl := res.Provider + "/" + res.Model
		now := time.Now().Unix()
		chunk1, _ := json.Marshal(map[string]any{
			"id": cid, "object": "chat.completion.chunk", "created": now, "model": mdl,
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{"role": "assistant", "content": res.Text}, "finish_reason": nil}},
		})
		chunk2, _ := json.Marshal(map[string]any{
			"id": cid, "object": "chat.completion.chunk", "created": now, "model": mdl,
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n", string(chunk1), string(chunk2))
		if flusher != nil {
			flusher.Flush()
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      "chatcmpl-" + uuid.NewString()[:12],
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   res.Provider + "/" + res.Model,
		"choices": []map[string]any{{
			"index":         0,
			"finish_reason": "stop",
			"message":       map[string]any{"role": "assistant", "content": res.Text},
		}},
		"usage": map[string]any{
			"prompt_tokens":     res.PromptTokens,
			"completion_tokens": res.CompletionTokens,
			"total_tokens":      res.TotalTokens,
		},
	})
}

func (s *Server) handleOpenAIResponses(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "POST required"})
		return
	}
	var raw struct {
		Model string `json:"model"`
		Input any    `json:"input"`
	}
	if err := decodeBody(r, &raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	var msgs []providers.ChatMessage
	switch v := raw.Input.(type) {
	case string:
		msgs = append(msgs, providers.ChatMessage{Role: "user", Content: v})
	case []any:
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				role, _ := m["role"].(string)
				if role == "" {
					role = "user"
				}
				content, _ := m["content"].(string)
				msgs = append(msgs, providers.ChatMessage{Role: role, Content: content})
			}
		}
	}
	res, err := s.Providers.Complete(r.Context(), providers.CompletionRequest{Model: raw.Model, Messages: msgs})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          "resp_" + uuid.NewString()[:12],
		"object":      "response",
		"model":       res.Provider + "/" + res.Model,
		"output_text": res.Text,
		"output": []map[string]any{{
			"type":    "message",
			"role":    "assistant",
			"content": []map[string]any{{"type": "output_text", "text": res.Text}},
		}},
		"usage": map[string]any{
			"input_tokens":  res.PromptTokens,
			"output_tokens": res.CompletionTokens,
			"total_tokens":  res.TotalTokens,
		},
	})
}
