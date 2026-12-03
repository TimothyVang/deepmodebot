package api

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"deepmodebot/dmb-studio/internal/arena"
	"deepmodebot/dmb-studio/internal/store"
	_ "modernc.org/sqlite"
)

// --- 1. Parallel Multi-Agent Arena Endpoints ---

func (s *Server) handleArenaRoot(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"matches": s.Arena.List()})
	case http.MethodPost:
		var req arena.RunRequest
		if err := decodeBody(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if req.RepoRoot != "" {
			resolved, rErr := s.resolveRepoRoot(req.RepoRoot)
			if rErr != nil {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": rErr.Error()})
				return
			}
			req.RepoRoot = resolved
		}
		match, err := s.Arena.StartMatch(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, match)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "GET or POST required"})
	}
}

func (s *Server) handleArenaSubroutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/studio/arena/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		s.handleArenaRoot(w, r)
		return
	}
	if parts[0] == "run" && r.Method == http.MethodPost {
		s.handleArenaRoot(w, r)
		return
	}
	matchID := parts[0]
	if len(parts) == 1 {
		m, ok := s.Arena.Get(matchID)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "arena match not found"})
			return
		}
		writeJSON(w, http.StatusOK, m)
		return
	}
	if parts[1] == "merge" && r.Method == http.MethodPost {
		var body struct {
			CandidateIndex int `json:"candidate_index"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		msg, err := s.Arena.MergeWinner(r.Context(), matchID, body.CandidateIndex)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown arena route"})
}

// --- 2. Live Quota & Speed Analytics (reads ~/.omp/agent/agent.db usage_history + model_perf) ---

func (s *Server) handleStudioAnalytics(w http.ResponseWriter, r *http.Request) {
	type perfRow struct {
		ModelKey     string  `json:"model_key"`
		Samples      float64 `json:"samples"`
		OutputTokens float64 `json:"output_tokens"`
		GenMs        float64 `json:"gen_ms"`
		TokPerSec    float64 `json:"tok_per_sec"`
		AvgTTFTMs    float64 `json:"avg_ttft_ms"`
	}
	type quotaRow struct {
		Provider     string  `json:"provider"`
		Email        string  `json:"email,omitempty"`
		Label        string  `json:"label"`
		WindowLabel  string  `json:"window_label,omitempty"`
		UsedFraction float64 `json:"used_fraction"`
		Status       string  `json:"status,omitempty"`
		ResetsAt     string  `json:"resets_at,omitempty"`
		RecordedAt   string  `json:"recorded_at,omitempty"`
	}

	perf := make([]perfRow, 0)
	quotas := make([]quotaRow, 0)

	if s.Providers.OmpDBPath != "" {
		dsn := "file:" + filepath.ToSlash(s.Providers.OmpDBPath) + "?mode=ro&_pragma=busy_timeout(2000)"
		if db, err := sql.Open("sqlite", dsn); err == nil {
			defer db.Close()
			if rows, err := db.QueryContext(r.Context(), `
				SELECT model_key, samples, output_tokens, gen_ms, ttft_samples, ttft_ms
				FROM model_perf WHERE samples > 0 ORDER BY output_tokens DESC LIMIT 40
			`); err == nil {
				for rows.Next() {
					var pr perfRow
					var ttftSamples, ttftMs float64
					if rows.Scan(&pr.ModelKey, &pr.Samples, &pr.OutputTokens, &pr.GenMs, &ttftSamples, &ttftMs) == nil {
						if pr.GenMs > 0 {
							pr.TokPerSec = (pr.OutputTokens / pr.GenMs) * 1000.0
						}
						if ttftSamples > 0 {
							pr.AvgTTFTMs = ttftMs / ttftSamples
						}
						perf = append(perf, pr)
					}
				}
				rows.Close()
			}
			if rows, err := db.QueryContext(r.Context(), `
				SELECT provider, COALESCE(email,''), label, COALESCE(window_label,''), COALESCE(used_fraction,0), COALESCE(status,''), COALESCE(resets_at,0), recorded_at
				FROM usage_history
				WHERE id IN (SELECT MAX(id) FROM usage_history GROUP BY provider, account_key, limit_id)
				ORDER BY recorded_at DESC LIMIT 40
			`); err == nil {
				for rows.Next() {
					var qr quotaRow
					var resetsAt, recAt int64
					if rows.Scan(&qr.Provider, &qr.Email, &qr.Label, &qr.WindowLabel, &qr.UsedFraction, &qr.Status, &resetsAt, &recAt) == nil {
						if resetsAt > 1e12 {
							qr.ResetsAt = time.UnixMilli(resetsAt).UTC().Format(time.RFC3339)
						} else if resetsAt > 0 {
							qr.ResetsAt = time.Unix(resetsAt, 0).UTC().Format(time.RFC3339)
						}
						if recAt > 1e12 {
							qr.RecordedAt = time.UnixMilli(recAt).UTC().Format(time.RFC3339)
						} else if recAt > 0 {
							qr.RecordedAt = time.Unix(recAt, 0).UTC().Format(time.RFC3339)
						}
						quotas = append(quotas, qr)
					}
				}
				rows.Close()
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"omp_db_connected": s.Providers.OmpDBPath != "",
		"model_perf":       perf,
		"quota_windows":    quotas,
	})
}

// --- 3. Interactive Prompt & Skill Hub ---

type promptFileEntry struct {
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	SizeBytes int    `json:"size_bytes"`
	Preview   string `json:"preview"`
	UpdatedAt string `json:"updated_at"`
}

func isAllowedPromptExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".md", ".txt", ".xml", ".yml", ".yaml", ".json":
		return true
	default:
		return false
	}
}

func (s *Server) handleStudioPrompts(w http.ResponseWriter, r *http.Request) {
	repo, err := s.resolveRepoRoot(r.URL.Query().Get("repo"))
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			Path string `json:"path"`
			Note string `json:"note"`
		}
		if err := decodeBody(r, &body); err != nil || body.Path == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "path required"})
			return
		}
		if !isAllowedPromptExt(body.Path) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "only prompt/instruction files (.md/.txt/.xml/.yml/.yaml/.json) may be snapshotted"})
			return
		}
		full, err := resolveContainedPath(repo, body.Path)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
			return
		}
		fi, err := os.Stat(full)
		if err != nil || fi.IsDir() {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "prompt file not found"})
			return
		}
		if fi.Size() > 1<<20 {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "prompt file exceeds 1 MiB snapshot limit"})
			return
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		sum := sha256.Sum256(raw)
		hash := hex.EncodeToString(sum[:])[:16]
		snap, _ := json.Marshal(map[string]any{
			"path":       body.Path,
			"sha256":     hash,
			"note":       body.Note,
			"content":    string(raw),
			"created_at": store.NowISO(),
		})
		_ = s.Store.PutStoreItem(r.Context(), "prompt_snapshots", body.Path+"@"+hash, snap)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": body.Path, "sha256": hash})
		return
	}

	var entries []promptFileEntry
	candidates := []string{"AGENTS.md", "CLAUDE.md", "instructions.md"}
	if repo != "" {
		// Also include top-level SKILL.md files under plugins/ or skills/
		for _, pat := range []string{
			filepath.Join(repo, "plugins", "*", "skills", "*", "SKILL.md"),
			filepath.Join(repo, "integrations", "*", "instructions.md"),
			filepath.Join(repo, ".agents", "skills", "*", "SKILL.md"),
		} {
			if ms, err := filepath.Glob(pat); err == nil {
				for _, m := range ms {
					if rel, err := filepath.Rel(repo, m); err == nil {
						candidates = append(candidates, filepath.ToSlash(rel))
					}
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, rel := range candidates {
		if seen[rel] || repo == "" {
			continue
		}
		seen[rel] = true
		full := filepath.Join(repo, rel)
		fi, err := os.Stat(full)
		if err != nil || fi.IsDir() {
			continue
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(raw)
		prev := string(raw)
		if len(prev) > 400 {
			prev = prev[:400] + "\n..."
		}
		entries = append(entries, promptFileEntry{
			Path:      rel,
			SHA256:    hex.EncodeToString(sum[:])[:16],
			SizeBytes: len(raw),
			Preview:   prev,
			UpdatedAt: fi.ModTime().UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": repo, "prompts": entries})
}

// --- 4. Interactive Rule Ledger Approve / Reject ---

func (s *Server) handleStudioRulesDecide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "POST required"})
		return
	}
	var body struct {
		Repo     string `json:"repo"`
		RuleID   string `json:"rule_id"`
		Decision string `json:"decision"` // "approved" | "rejected"
		Note     string `json:"note"`
	}
	if err := decodeBody(r, &body); err != nil || strings.TrimSpace(body.RuleID) == "" || strings.Contains(body.RuleID, "..") || strings.ContainsAny(body.RuleID, "\n\r\x00") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "valid rule_id and decision required"})
		return
	}
	if body.Decision != "approved" && body.Decision != "rejected" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "decision must be approved or rejected"})
		return
	}
	repo, err := s.resolveRepoRoot(body.Repo)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}
	ledgerPath := filepath.Join(repo, ".deepmodebot", "rules", "ledger.json")
	var doc map[string]any
	if raw, err := os.ReadFile(ledgerPath); err == nil {
		_ = json.Unmarshal(raw, &doc)
	}
	if doc == nil {
		doc = map[string]any{"schema_version": 1, "entries": map[string]any{}, "history": []any{}}
	}
	entries, _ := doc["entries"].(map[string]any)
	if entries == nil {
		entries = map[string]any{}
		doc["entries"] = entries
	}
	entry, _ := entries[body.RuleID].(map[string]any)
	if entry == nil {
		entry = map[string]any{"id": body.RuleID}
	}
	entry["status"] = body.Decision
	entry["decided_at"] = store.NowISO()
	entry["decided_via"] = "deepmode-studio"
	if body.Note != "" {
		entry["note"] = body.Note
	}
	entries[body.RuleID] = entry

	_ = os.MkdirAll(filepath.Dir(ledgerPath), 0o755)
	out, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.WriteFile(ledgerPath, append(out, '\n'), 0o600); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "rule_id": body.RuleID, "decision": body.Decision})
}

// --- 5. External MCP Client Bridge Endpoints ---

func (s *Server) handleStudioMCPServers(w http.ResponseWriter, r *http.Request) {
	if s.MCPBridge == nil {
		writeJSON(w, http.StatusOK, map[string]any{"servers": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": s.MCPBridge.ListServers()})
}

func (s *Server) handleStudioMCPTools(w http.ResponseWriter, r *http.Request) {
	srvName := r.URL.Query().Get("server")
	if srvName == "" || s.MCPBridge == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "server query param required"})
		return
	}
	tools, err := s.MCPBridge.ListServerTools(r.Context(), srvName)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"server": srvName, "tools": tools})
}

func (s *Server) handleStudioMCPCall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "POST required"})
		return
	}
	var body struct {
		Server    string         `json:"server"`
		Tool      string         `json:"tool"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := decodeBody(r, &body); err != nil || body.Server == "" || body.Tool == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "server and tool required"})
		return
	}
	out, err := s.MCPBridge.CallTool(r.Context(), body.Server, body.Tool, body.Arguments)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}
