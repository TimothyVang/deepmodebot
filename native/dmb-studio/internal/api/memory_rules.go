package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"deepmodebot/dmb-studio/internal/orchestrator"
	"deepmodebot/dmb-studio/internal/store"
	_ "modernc.org/sqlite"
)

// handleStudioMemory queries .scratch/deepmode-memory.db (FTS5 + recent records + transmissible-hack audit).
func (s *Server) handleStudioMemory(w http.ResponseWriter, r *http.Request) {
	repo, err := s.resolveRepoRoot(r.URL.Query().Get("repo"))
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	dbPath := filepath.Join(repo, ".scratch", "deepmode-memory.db")
	if _, err := os.Stat(dbPath); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"exists": false, "db_path": dbPath, "records": []any{}, "audits": []any{}})
		return
	}
	dsnURL := url.URL{Scheme: "file", Path: filepath.ToSlash(dbPath), RawQuery: "mode=ro&_pragma=busy_timeout(2000)"}
	db, err := sql.Open("sqlite", dsnURL.String())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer db.Close()

	var records []map[string]any
	query := `SELECT id, key, kind, content, priority, COALESCE(tags,''), COALESCE(source,''), updated_at FROM memories`
	var args []any
	if q != "" {
		query += ` WHERE content LIKE ? OR key LIKE ? OR tags LIKE ?`
		pat := "%" + q + "%"
		args = append(args, pat, pat, pat)
	}
	query += ` ORDER BY updated_at DESC LIMIT 80`
	if rows, err := db.QueryContext(r.Context(), query, args...); err == nil {
		for rows.Next() {
			var id, prio int
			var key, kind, content, tags, src, upd string
			if rows.Scan(&id, &key, &kind, &content, &prio, &tags, &src, &upd) == nil {
				records = append(records, map[string]any{
					"id": id, "key": key, "kind": kind, "content": content,
					"priority": prio, "tags": tags, "source": src, "updated_at": upd,
				})
			}
		}
		rows.Close()
	}
	var audits []map[string]any
	if rows, err := db.QueryContext(r.Context(), `SELECT key, categories, created_at FROM memory_audit ORDER BY created_at DESC LIMIT 40`); err == nil {
		for rows.Next() {
			var k, cat, ts string
			if rows.Scan(&k, &cat, &ts) == nil {
				audits = append(audits, map[string]any{"key": k, "categories": cat, "created_at": ts})
			}
		}
		rows.Close()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"exists":  true,
		"db_path": dbPath,
		"records": records,
		"audits":  audits,
	})
}

// handleStudioSIM reads .deepmodebot/sim/ Self-Improvement Memory ledger & proposals.
func (s *Server) handleStudioSIM(w http.ResponseWriter, r *http.Request) {
	repo, err := s.resolveRepoRoot(r.URL.Query().Get("repo"))
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}
	simDir := filepath.Join(repo, ".deepmodebot", "sim")
	entries, err := os.ReadDir(simDir)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"exists": false, "dir": simDir, "files": []any{}})
		return
	}
	var files []map[string]any
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		raw, _ := os.ReadFile(filepath.Join(simDir, ent.Name()))
		var parsed any
		if json.Unmarshal(raw, &parsed) != nil {
			parsed = string(raw)
		}
		files = append(files, map[string]any{"name": ent.Name(), "content": parsed})
	}
	writeJSON(w, http.StatusOK, map[string]any{"exists": true, "dir": simDir, "files": files})
}

// handleStudioRules reads .deepmodebot/rules/ledger.json for the Human-in-the-Loop Approvals Inbox.
func (s *Server) handleStudioRules(w http.ResponseWriter, r *http.Request) {
	repo, err := s.resolveRepoRoot(r.URL.Query().Get("repo"))
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}
	ledgerPath := filepath.Join(repo, ".deepmodebot", "rules", "ledger.json")
	raw, err := os.ReadFile(ledgerPath)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"exists": false, "path": ledgerPath, "ledger": nil})
		return
	}
	var parsed any
	_ = json.Unmarshal(raw, &parsed)
	writeJSON(w, http.StatusOK, map[string]any{"exists": true, "path": ledgerPath, "ledger": parsed})
}

// handleThreadSteer injects a mid-run steering message or cancels an active run on a thread.
func (s *Server) handleThreadSteer(w http.ResponseWriter, r *http.Request, tid string) {
	var body struct {
		Action  string `json:"action"` // "steer" | "cancel"
		RunID   string `json:"run_id"`
		Message string `json:"message"`
		Harness string `json:"harness"`
		Model   string `json:"model"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	cancelled := false
	if body.RunID != "" {
		cancelled = s.Orchestrator.CancelRun(body.RunID)
	}
	if body.Action == "cancel" {
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": cancelled, "thread_id": tid})
		return
	}
	if strings.TrimSpace(body.Message) != "" {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			_, _ = s.Orchestrator.ExecuteRun(bgCtx, tid, orchestrator.RunInput{
				Prompt:  "[Live Steering Override] " + body.Message,
				Harness: body.Harness,
				Model:   body.Model,
			})
		}()
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"steered": true, "cancelled": cancelled, "thread_id": tid})
}

// verifyWebhookSignature validates GitHub X-Hub-Signature-256 when DMB_WEBHOOK_SECRET is configured.
func verifyWebhookSignature(secret string, body []byte, sigHeader string) bool {
	if secret == "" {
		return true
	}
	sig := strings.TrimPrefix(strings.TrimSpace(sigHeader), "sha256=")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(sig), []byte(expected))
}

// handleChannelWebhook upgrades /webhooks/{source} to optionally spawn a durable guarded thread for GitHub/Slack/Linear events.
func (s *Server) handleChannelWebhook(w http.ResponseWriter, r *http.Request) {
	source := strings.TrimPrefix(r.URL.Path, "/webhooks/")
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	webhookSecret := strings.TrimSpace(os.Getenv("DMB_WEBHOOK_SECRET"))
	if !verifyWebhookSignature(webhookSecret, body, r.Header.Get("X-Hub-Signature-256")) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid webhook signature"})
		return
	}
	var obj map[string]any
	_ = json.Unmarshal(body, &obj)

	// Handle Slack URL verification challenge automatically
	if ch, ok := obj["challenge"].(string); ok && ch != "" {
		writeJSON(w, http.StatusOK, map[string]any{"challenge": ch})
		return
	}

	prompt := extractChannelPrompt(source, obj)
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
	triggeredThread := ""
	if prompt != "" && webhookSecret != "" && (r.URL.Query().Get("dispatch") == "1" || strings.Contains(strings.ToLower(prompt), "@deepmodebot")) {
		if t, err := s.Orchestrator.CreateThread(r.Context(), "deepmode-worker", s.Cfg.DefaultHarness, "", s.Cfg.RepoRoot, "worktree", json.RawMessage(`{"source":"webhook"}`)); err == nil {
			triggeredThread = t.ThreadID
			go func() {
				bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				defer cancel()
				_, _ = s.Orchestrator.ExecuteRun(bgCtx, t.ThreadID, orchestrator.RunInput{Prompt: prompt})
			}()
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "source": source, "thread_id": triggeredThread})
}

func extractChannelPrompt(source string, obj map[string]any) string {
	if obj == nil {
		return ""
	}
	if p, ok := obj["prompt"].(string); ok && p != "" {
		return p
	}
	// GitHub issue_comment / pull_request
	if c, ok := obj["comment"].(map[string]any); ok {
		if b, ok := c["body"].(string); ok {
			return b
		}
	}
	// Slack event callback
	if ev, ok := obj["event"].(map[string]any); ok {
		if txt, ok := ev["text"].(string); ok {
			return txt
		}
	}
	return ""
}
