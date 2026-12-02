package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

// Store wraps the SQLite WAL + FTS5 control-plane database.
type Store struct {
	db   *sql.DB
	path string
}

// Open initializes or migrates the SQLite database in WAL mode.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir db dir: %w", err)
		}
	}
	dsn := path
	if path != ":memory:" {
		dsn = path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Path() string { return s.path }
func (s *Store) DB() *sql.DB  { return s.db }

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			description TEXT DEFAULT '',
			created_at TEXT NOT NULL,
			metadata_json TEXT NOT NULL DEFAULT '{}'
		);`,
		`CREATE TABLE IF NOT EXISTS threads (
			thread_id TEXT PRIMARY KEY,
			assistant_id TEXT NOT NULL DEFAULT 'deepmode-worker',
			status TEXT NOT NULL DEFAULT 'idle',
			harness TEXT NOT NULL DEFAULT 'auto',
			model TEXT NOT NULL DEFAULT '',
			repo_root TEXT NOT NULL DEFAULT '',
			worktree_path TEXT NOT NULL DEFAULT '',
			base_commit TEXT NOT NULL DEFAULT '',
			native_session_id TEXT NOT NULL DEFAULT '',
			metadata_json TEXT NOT NULL DEFAULT '{}',
			values_json TEXT NOT NULL DEFAULT '{"messages":[]}',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS checkpoints (
			checkpoint_id TEXT PRIMARY KEY,
			thread_id TEXT NOT NULL,
			parent_checkpoint_id TEXT NOT NULL DEFAULT '',
			turn_index INTEGER NOT NULL DEFAULT 0,
			git_commit TEXT NOT NULL DEFAULT '',
			harness TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			values_json TEXT NOT NULL DEFAULT '{}',
			metadata_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_checkpoints_thread ON checkpoints(thread_id, turn_index DESC);`,
		`CREATE TABLE IF NOT EXISTS runs (
			id TEXT PRIMARY KEY,
			trace_id TEXT NOT NULL,
			parent_run_id TEXT NOT NULL DEFAULT '',
			thread_id TEXT NOT NULL DEFAULT '',
			session_name TEXT NOT NULL DEFAULT 'default',
			name TEXT NOT NULL,
			run_type TEXT NOT NULL DEFAULT 'chain',
			status TEXT NOT NULL DEFAULT 'running',
			harness TEXT NOT NULL DEFAULT '',
			provider TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			dotted_order TEXT NOT NULL DEFAULT '',
			start_time TEXT NOT NULL,
			end_time TEXT NOT NULL DEFAULT '',
			latency_ms INTEGER NOT NULL DEFAULT 0,
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			inputs_json TEXT NOT NULL DEFAULT '{}',
			outputs_json TEXT NOT NULL DEFAULT '{}',
			extra_json TEXT NOT NULL DEFAULT '{}',
			tags_json TEXT NOT NULL DEFAULT '[]',
			error TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_runs_trace ON runs(trace_id);`,
		`CREATE INDEX IF NOT EXISTS idx_runs_thread ON runs(thread_id);`,
		`CREATE INDEX IF NOT EXISTS idx_runs_session_time ON runs(session_name, start_time DESC);`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS runs_fts USING fts5(
			id UNINDEXED,
			name,
			inputs_json,
			outputs_json,
			error,
			tags_json
		);`,
		`CREATE TABLE IF NOT EXISTS gate_verdicts (
			id TEXT PRIMARY KEY,
			run_id TEXT NOT NULL,
			thread_id TEXT NOT NULL,
			attempt INTEGER NOT NULL DEFAULT 1,
			gate_name TEXT NOT NULL,
			ok INTEGER NOT NULL,
			exit_code INTEGER NOT NULL DEFAULT 0,
			fingerprint TEXT NOT NULL DEFAULT '',
			problems_json TEXT NOT NULL DEFAULT '[]',
			output TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_gates_thread ON gate_verdicts(thread_id, created_at DESC);`,
		`CREATE TABLE IF NOT EXISTS datasets (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			description TEXT NOT NULL DEFAULT '',
			data_type TEXT NOT NULL DEFAULT 'kv',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS examples (
			id TEXT PRIMARY KEY,
			dataset_id TEXT NOT NULL,
			inputs_json TEXT NOT NULL DEFAULT '{}',
			outputs_json TEXT NOT NULL DEFAULT '{}',
			metadata_json TEXT NOT NULL DEFAULT '{}',
			source_run_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_examples_dataset ON examples(dataset_id);`,
		`CREATE TABLE IF NOT EXISTS experiments (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			dataset_id TEXT NOT NULL,
			harness TEXT NOT NULL DEFAULT '',
			provider TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'running',
			summary_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE TABLE IF NOT EXISTS feedback (
			id TEXT PRIMARY KEY,
			run_id TEXT NOT NULL,
			key TEXT NOT NULL,
			score REAL,
			value_json TEXT NOT NULL DEFAULT 'null',
			comment TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'api',
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_feedback_run ON feedback(run_id);`,
		`CREATE TABLE IF NOT EXISTS annotation_queues (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			description TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS annotation_items (
			id TEXT PRIMARY KEY,
			queue_id TEXT NOT NULL,
			run_id TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			notes TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS store_items (
			namespace TEXT NOT NULL,
			key TEXT NOT NULL,
			value_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (namespace, key)
		);`,
		`CREATE TABLE IF NOT EXISTS schedules (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			cron_expr TEXT NOT NULL,
			assistant_id TEXT NOT NULL DEFAULT 'deepmode-worker',
			thread_id TEXT NOT NULL DEFAULT '',
			harness TEXT NOT NULL DEFAULT 'auto',
			payload_json TEXT NOT NULL DEFAULT '{}',
			enabled INTEGER NOT NULL DEFAULT 1,
			last_run_at TEXT NOT NULL DEFAULT '',
			next_run_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS quota_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			harness TEXT NOT NULL,
			provider TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL,
			blocked_until_ms INTEGER NOT NULL DEFAULT 0,
			detail TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS sandboxes (
			name TEXT PRIMARY KEY,
			id TEXT NOT NULL,
			tier TEXT NOT NULL DEFAULT 'worktree',
			thread_id TEXT NOT NULL DEFAULT '',
			root_path TEXT NOT NULL DEFAULT '',
			container_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'running',
			proxy_port INTEGER NOT NULL DEFAULT 0,
			metadata_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS local_credentials (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			provider TEXT NOT NULL,
			credential_type TEXT NOT NULL,
			data_json TEXT NOT NULL,
			identity_key TEXT NOT NULL DEFAULT '',
			disabled_cause TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_local_creds_provider ON local_credentials(provider);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate stmt failed: %w\nSQL: %s", err, stmt)
		}
	}
	now := NowISO()
	_, _ = s.db.Exec(`INSERT OR IGNORE INTO sessions(id, name, description, created_at) VALUES (?, 'default', 'Default Deepmode Studio project', ?)`, uuid.NewString(), now)
	return nil
}

func NowISO() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// RunRecord represents a LangSmith-compatible run/span.
type RunRecord struct {
	ID               string          `json:"id"`
	TraceID          string          `json:"trace_id"`
	ParentRunID      string          `json:"parent_run_id,omitempty"`
	ThreadID         string          `json:"thread_id,omitempty"`
	SessionName      string          `json:"session_name"`
	Name             string          `json:"name"`
	RunType          string          `json:"run_type"`
	Status           string          `json:"status"`
	Harness          string          `json:"harness,omitempty"`
	Provider         string          `json:"provider,omitempty"`
	Model            string          `json:"model,omitempty"`
	DottedOrder      string          `json:"dotted_order,omitempty"`
	StartTime        string          `json:"start_time"`
	EndTime          string          `json:"end_time,omitempty"`
	LatencyMs        int64           `json:"latency_ms"`
	PromptTokens     int64           `json:"prompt_tokens"`
	CompletionTokens int64           `json:"completion_tokens"`
	TotalTokens      int64           `json:"total_tokens"`
	Inputs           json.RawMessage `json:"inputs"`
	Outputs          json.RawMessage `json:"outputs"`
	Extra            json.RawMessage `json:"extra"`
	Tags             []string        `json:"tags"`
	Error            string          `json:"error,omitempty"`
}

func ensureJSON(raw json.RawMessage, fallback string) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return fallback
	}
	return s
}

// UpsertRun inserts or merges a run/span (supports LangSmith post + patch semantics).
func (s *Store) UpsertRun(ctx context.Context, r *RunRecord) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var ex RunRecord
	var exTags string
	var exIn, exOut, exExtra string
	row := tx.QueryRowContext(ctx, `SELECT id, trace_id, parent_run_id, thread_id, session_name, name, run_type, status,
		harness, provider, model, dotted_order, start_time, end_time, latency_ms,
		prompt_tokens, completion_tokens, total_tokens, inputs_json, outputs_json, extra_json, tags_json, error
		FROM runs WHERE id = ?`, r.ID)
	hasExisting := row.Scan(
		&ex.ID, &ex.TraceID, &ex.ParentRunID, &ex.ThreadID, &ex.SessionName, &ex.Name, &ex.RunType, &ex.Status,
		&ex.Harness, &ex.Provider, &ex.Model, &ex.DottedOrder, &ex.StartTime, &ex.EndTime, &ex.LatencyMs,
		&ex.PromptTokens, &ex.CompletionTokens, &ex.TotalTokens, &exIn, &exOut, &exExtra, &exTags, &ex.Error,
	) == nil
	if hasExisting {
		ex.Inputs = json.RawMessage(exIn)
		ex.Outputs = json.RawMessage(exOut)
		ex.Extra = json.RawMessage(exExtra)
		_ = json.Unmarshal([]byte(exTags), &ex.Tags)
		if r.TraceID == "" || r.TraceID == r.ID {
			r.TraceID = ex.TraceID
		}
		if r.ParentRunID == "" {
			r.ParentRunID = ex.ParentRunID
		}
		if r.ThreadID == "" {
			r.ThreadID = ex.ThreadID
		}
		if r.SessionName == "" || r.SessionName == "default" {
			r.SessionName = ex.SessionName
		}
		if r.Name == "" {
			r.Name = ex.Name
		}
		if r.RunType == "" {
			r.RunType = ex.RunType
		}
		if r.Harness == "" || r.Harness == "langsmith-sdk" {
			if ex.Harness != "" {
				r.Harness = ex.Harness
			}
		}
		if r.Provider == "" {
			r.Provider = ex.Provider
		}
		if r.Model == "" {
			r.Model = ex.Model
		}
		if r.StartTime == "" {
			r.StartTime = ex.StartTime
		}
		if r.EndTime == "" {
			r.EndTime = ex.EndTime
		}
		if ensureJSON(r.Inputs, "{}") == "{}" {
			r.Inputs = ex.Inputs
		}
		if ensureJSON(r.Outputs, "{}") == "{}" {
			r.Outputs = ex.Outputs
		}
		if ensureJSON(r.Extra, "{}") == "{}" {
			r.Extra = ex.Extra
		}
		if len(r.Tags) == 0 {
			r.Tags = ex.Tags
		}
		if r.Error == "" {
			r.Error = ex.Error
		}
		if r.Status == "" && r.Error == "" && r.EndTime == "" && ex.Status != "" {
			r.Status = ex.Status
		}
	}
	if r.TraceID == "" {
		r.TraceID = r.ID
	}
	if r.SessionName == "" {
		r.SessionName = "default"
	}
	if r.RunType == "" {
		r.RunType = "chain"
	}
	if r.StartTime == "" {
		r.StartTime = NowISO()
	}
	if r.Status == "" {
		if r.Error != "" {
			r.Status = "error"
		} else if r.EndTime != "" {
			r.Status = "success"
		} else {
			r.Status = "running"
		}
	}
	if r.LatencyMs == 0 && r.StartTime != "" && r.EndTime != "" {
		if t1, err1 := time.Parse(time.RFC3339Nano, r.StartTime); err1 == nil {
			if t2, err2 := time.Parse(time.RFC3339Nano, r.EndTime); err2 == nil {
				r.LatencyMs = t2.Sub(t1).Milliseconds()
			}
		}
	}
	tagsBytes, _ := json.Marshal(r.Tags)
	if len(r.Tags) == 0 {
		tagsBytes = []byte("[]")
	}
	inputsStr := ensureJSON(r.Inputs, "{}")
	outputsStr := ensureJSON(r.Outputs, "{}")
	extraStr := ensureJSON(r.Extra, "{}")
	_, _ = tx.ExecContext(ctx, `INSERT OR IGNORE INTO sessions(id, name, created_at) VALUES (?, ?, ?)`, uuid.NewString(), r.SessionName, NowISO())

	_, err = tx.ExecContext(ctx, `
		INSERT INTO runs(
			id, trace_id, parent_run_id, thread_id, session_name, name, run_type, status,
			harness, provider, model, dotted_order, start_time, end_time, latency_ms,
			prompt_tokens, completion_tokens, total_tokens, inputs_json, outputs_json, extra_json, tags_json, error
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			status = CASE WHEN excluded.status != '' THEN excluded.status ELSE runs.status END,
			harness = CASE WHEN excluded.harness != '' THEN excluded.harness ELSE runs.harness END,
			provider = CASE WHEN excluded.provider != '' THEN excluded.provider ELSE runs.provider END,
			model = CASE WHEN excluded.model != '' THEN excluded.model ELSE runs.model END,
			end_time = CASE WHEN excluded.end_time != '' THEN excluded.end_time ELSE runs.end_time END,
			latency_ms = CASE WHEN excluded.latency_ms > 0 THEN excluded.latency_ms ELSE runs.latency_ms END,
			prompt_tokens = CASE WHEN excluded.prompt_tokens > 0 THEN excluded.prompt_tokens ELSE runs.prompt_tokens END,
			completion_tokens = CASE WHEN excluded.completion_tokens > 0 THEN excluded.completion_tokens ELSE runs.completion_tokens END,
			total_tokens = CASE WHEN excluded.total_tokens > 0 THEN excluded.total_tokens ELSE runs.total_tokens END,
			outputs_json = CASE WHEN excluded.outputs_json != '{}' THEN excluded.outputs_json ELSE runs.outputs_json END,
			extra_json = CASE WHEN excluded.extra_json != '{}' THEN excluded.extra_json ELSE runs.extra_json END,
			error = CASE WHEN excluded.error != '' THEN excluded.error ELSE runs.error END
	`, r.ID, r.TraceID, r.ParentRunID, r.ThreadID, r.SessionName, r.Name, r.RunType, r.Status,
		r.Harness, r.Provider, r.Model, r.DottedOrder, r.StartTime, r.EndTime, r.LatencyMs,
		r.PromptTokens, r.CompletionTokens, r.TotalTokens, inputsStr, outputsStr, extraStr, string(tagsBytes), r.Error)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM runs_fts WHERE id = ?`, r.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO runs_fts(id, name, inputs_json, outputs_json, error, tags_json) VALUES (?,?,?,?,?,?)`,
		r.ID, r.Name, inputsStr, outputsStr, r.Error, string(tagsBytes)); err != nil {
		return err
	}
	return tx.Commit()
}

func sanitizeFTS5Query(q string) string {
	fields := strings.Fields(strings.TrimSpace(q))
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, tok := range fields {
		escaped := strings.ReplaceAll(tok, `"`, `""`)
		parts = append(parts, `"`+escaped+`"`)
	}
	return strings.Join(parts, " ")
}

// RunFilter queries runs with optional FTS search and trace/thread/session filtering.
type RunFilter struct {
	SessionName string
	TraceID     string
	ThreadID    string
	Harness     string
	RunType     string
	Status      string
	RootOnly    bool
	Query       string
	Limit       int
	Offset      int
}

func (s *Store) ListRuns(ctx context.Context, f RunFilter) ([]RunRecord, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	var where []string
	var args []any
	if f.SessionName != "" {
		where = append(where, "r.session_name = ?")
		args = append(args, f.SessionName)
	}
	if f.TraceID != "" {
		where = append(where, "r.trace_id = ?")
		args = append(args, f.TraceID)
	}
	if f.ThreadID != "" {
		where = append(where, "r.thread_id = ?")
		args = append(args, f.ThreadID)
	}
	if f.Harness != "" {
		where = append(where, "r.harness = ?")
		args = append(args, f.Harness)
	}
	if f.RunType != "" {
		where = append(where, "r.run_type = ?")
		args = append(args, f.RunType)
	}
	if f.Status != "" {
		where = append(where, "r.status = ?")
		args = append(args, f.Status)
	}
	if f.RootOnly {
		where = append(where, "r.parent_run_id = ''")
	}
	join := ""
	if q := sanitizeFTS5Query(f.Query); q != "" {
		join = " JOIN runs_fts f ON f.id = r.id"
		where = append(where, "runs_fts MATCH ?")
		args = append(args, q)
	}
	q := `SELECT r.id, r.trace_id, r.parent_run_id, r.thread_id, r.session_name, r.name, r.run_type, r.status,
		r.harness, r.provider, r.model, r.dotted_order, r.start_time, r.end_time, r.latency_ms,
		r.prompt_tokens, r.completion_tokens, r.total_tokens, r.inputs_json, r.outputs_json, r.extra_json, r.tags_json, r.error
		FROM runs r` + join
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY r.start_time DESC LIMIT ? OFFSET ?"
	args = append(args, f.Limit, f.Offset)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RunRecord, 0)
	for rows.Next() {
		rec, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) GetRun(ctx context.Context, id string) (*RunRecord, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, trace_id, parent_run_id, thread_id, session_name, name, run_type, status,
		harness, provider, model, dotted_order, start_time, end_time, latency_ms,
		prompt_tokens, completion_tokens, total_tokens, inputs_json, outputs_json, extra_json, tags_json, error
		FROM runs WHERE id = ?`, id)
	rec, err := scanRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &rec, err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRun(sc scanner) (RunRecord, error) {
	var r RunRecord
	var inStr, outStr, exStr, tagsStr string
	err := sc.Scan(&r.ID, &r.TraceID, &r.ParentRunID, &r.ThreadID, &r.SessionName, &r.Name, &r.RunType, &r.Status,
		&r.Harness, &r.Provider, &r.Model, &r.DottedOrder, &r.StartTime, &r.EndTime, &r.LatencyMs,
		&r.PromptTokens, &r.CompletionTokens, &r.TotalTokens, &inStr, &outStr, &exStr, &tagsStr, &r.Error)
	if err != nil {
		return r, err
	}
	r.Inputs = json.RawMessage(inStr)
	r.Outputs = json.RawMessage(outStr)
	r.Extra = json.RawMessage(exStr)
	_ = json.Unmarshal([]byte(tagsStr), &r.Tags)
	if r.Tags == nil {
		r.Tags = []string{}
	}
	return r, nil
}

// ThreadRecord models a LangGraph-compatible durable thread.
type ThreadRecord struct {
	ThreadID        string          `json:"thread_id"`
	AssistantID     string          `json:"assistant_id"`
	Status          string          `json:"status"`
	Harness         string          `json:"harness"`
	Model           string          `json:"model"`
	RepoRoot        string          `json:"repo_root"`
	WorktreePath    string          `json:"worktree_path"`
	BaseCommit      string          `json:"base_commit"`
	NativeSessionID string          `json:"native_session_id,omitempty"`
	Metadata        json.RawMessage `json:"metadata"`
	Values          json.RawMessage `json:"values"`
	CreatedAt       string          `json:"created_at"`
	UpdatedAt       string          `json:"updated_at"`
}

func (s *Store) CreateThread(ctx context.Context, t *ThreadRecord) error {
	if t.ThreadID == "" {
		t.ThreadID = uuid.NewString()
	}
	if t.AssistantID == "" {
		t.AssistantID = "deepmode-worker"
	}
	if t.Status == "" {
		t.Status = "idle"
	}
	if t.Harness == "" {
		t.Harness = "auto"
	}
	now := NowISO()
	if t.CreatedAt == "" {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	metaStr := ensureJSON(t.Metadata, "{}")
	valStr := ensureJSON(t.Values, `{"messages":[]}`)
	t.Metadata = json.RawMessage(metaStr)
	t.Values = json.RawMessage(valStr)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO threads(thread_id, assistant_id, status, harness, model, repo_root, worktree_path, base_commit, native_session_id, metadata_json, values_json, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
	`, t.ThreadID, t.AssistantID, t.Status, t.Harness, t.Model, t.RepoRoot, t.WorktreePath, t.BaseCommit, t.NativeSessionID, metaStr, valStr, t.CreatedAt, t.UpdatedAt)
	return err
}

func (s *Store) UpdateThread(ctx context.Context, t *ThreadRecord) error {
	t.UpdatedAt = NowISO()
	metaStr := ensureJSON(t.Metadata, "{}")
	valStr := ensureJSON(t.Values, `{"messages":[]}`)
	_, err := s.db.ExecContext(ctx, `
		UPDATE threads SET status=?, harness=?, model=?, repo_root=?, worktree_path=?, base_commit=?, native_session_id=?, metadata_json=?, values_json=?, updated_at=?
		WHERE thread_id=?
	`, t.Status, t.Harness, t.Model, t.RepoRoot, t.WorktreePath, t.BaseCommit, t.NativeSessionID, metaStr, valStr, t.UpdatedAt, t.ThreadID)
	return err
}

func (s *Store) GetThread(ctx context.Context, id string) (*ThreadRecord, error) {
	row := s.db.QueryRowContext(ctx, `SELECT thread_id, assistant_id, status, harness, model, repo_root, worktree_path, base_commit, native_session_id, metadata_json, values_json, created_at, updated_at FROM threads WHERE thread_id=?`, id)
	var t ThreadRecord
	var mStr, vStr string
	err := row.Scan(&t.ThreadID, &t.AssistantID, &t.Status, &t.Harness, &t.Model, &t.RepoRoot, &t.WorktreePath, &t.BaseCommit, &t.NativeSessionID, &mStr, &vStr, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.Metadata = json.RawMessage(mStr)
	t.Values = json.RawMessage(vStr)
	return &t, nil
}

func (s *Store) ListThreads(ctx context.Context, limit int) ([]ThreadRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT thread_id, assistant_id, status, harness, model, repo_root, worktree_path, base_commit, native_session_id, metadata_json, values_json, created_at, updated_at FROM threads ORDER BY updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ThreadRecord, 0)
	for rows.Next() {
		var t ThreadRecord
		var mStr, vStr string
		if err := rows.Scan(&t.ThreadID, &t.AssistantID, &t.Status, &t.Harness, &t.Model, &t.RepoRoot, &t.WorktreePath, &t.BaseCommit, &t.NativeSessionID, &mStr, &vStr, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		t.Metadata = json.RawMessage(mStr)
		t.Values = json.RawMessage(vStr)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteThread(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM threads WHERE thread_id=?`, id)
	return err
}

// CheckpointRecord stores a point-in-time thread + git snapshot for time-travel & forking.
type CheckpointRecord struct {
	CheckpointID       string          `json:"checkpoint_id"`
	ThreadID           string          `json:"thread_id"`
	ParentCheckpointID string          `json:"parent_checkpoint_id,omitempty"`
	TurnIndex          int             `json:"turn_index"`
	GitCommit          string          `json:"git_commit,omitempty"`
	Harness            string          `json:"harness,omitempty"`
	Model              string          `json:"model,omitempty"`
	Values             json.RawMessage `json:"values"`
	Metadata           json.RawMessage `json:"metadata"`
	CreatedAt          string          `json:"created_at"`
}

func (s *Store) SaveCheckpoint(ctx context.Context, cp *CheckpointRecord) error {
	if cp.CheckpointID == "" {
		cp.CheckpointID = uuid.NewString()
	}
	if cp.CreatedAt == "" {
		cp.CreatedAt = NowISO()
	}
	valStr := ensureJSON(cp.Values, "{}")
	metaStr := ensureJSON(cp.Metadata, "{}")
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO checkpoints(checkpoint_id, thread_id, parent_checkpoint_id, turn_index, git_commit, harness, model, values_json, metadata_json, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)
	`, cp.CheckpointID, cp.ThreadID, cp.ParentCheckpointID, cp.TurnIndex, cp.GitCommit, cp.Harness, cp.Model, valStr, metaStr, cp.CreatedAt)
	return err
}

func (s *Store) ListCheckpoints(ctx context.Context, threadID string) ([]CheckpointRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT checkpoint_id, thread_id, parent_checkpoint_id, turn_index, git_commit, harness, model, values_json, metadata_json, created_at FROM checkpoints WHERE thread_id=? ORDER BY turn_index DESC, created_at DESC`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CheckpointRecord, 0)
	for rows.Next() {
		var cp CheckpointRecord
		var vStr, mStr string
		if err := rows.Scan(&cp.CheckpointID, &cp.ThreadID, &cp.ParentCheckpointID, &cp.TurnIndex, &cp.GitCommit, &cp.Harness, &cp.Model, &vStr, &mStr, &cp.CreatedAt); err != nil {
			return nil, err
		}
		cp.Values = json.RawMessage(vStr)
		cp.Metadata = json.RawMessage(mStr)
		out = append(out, cp)
	}
	return out, rows.Err()
}

// GateVerdictRecord persists each DeepmodeGuard verification result.
type GateVerdictRecord struct {
	ID          string   `json:"id"`
	RunID       string   `json:"run_id"`
	ThreadID    string   `json:"thread_id"`
	Attempt     int      `json:"attempt"`
	GateName    string   `json:"gate_name"`
	OK          bool     `json:"ok"`
	ExitCode    int      `json:"exit_code"`
	Fingerprint string   `json:"fingerprint"`
	Problems    []string `json:"problems"`
	Output      string   `json:"output"`
	CreatedAt   string   `json:"created_at"`
}

func (s *Store) RecordGateVerdict(ctx context.Context, v *GateVerdictRecord) error {
	if v.ID == "" {
		v.ID = uuid.NewString()
	}
	if v.CreatedAt == "" {
		v.CreatedAt = NowISO()
	}
	probs, _ := json.Marshal(v.Problems)
	if len(v.Problems) == 0 {
		probs = []byte("[]")
	}
	okInt := 0
	if v.OK {
		okInt = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO gate_verdicts(id, run_id, thread_id, attempt, gate_name, ok, exit_code, fingerprint, problems_json, output, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)
	`, v.ID, v.RunID, v.ThreadID, v.Attempt, v.GateName, okInt, v.ExitCode, v.Fingerprint, string(probs), v.Output, v.CreatedAt)
	return err
}

func (s *Store) ListGateVerdicts(ctx context.Context, threadID string, limit int) ([]GateVerdictRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	q := `SELECT id, run_id, thread_id, attempt, gate_name, ok, exit_code, fingerprint, problems_json, output, created_at FROM gate_verdicts`
	var args []any
	if threadID != "" {
		q += " WHERE thread_id = ?"
		args = append(args, threadID)
	}
	q += " ORDER BY created_at DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]GateVerdictRecord, 0)
	for rows.Next() {
		var v GateVerdictRecord
		var okInt int
		var pStr string
		if err := rows.Scan(&v.ID, &v.RunID, &v.ThreadID, &v.Attempt, &v.GateName, &okInt, &v.ExitCode, &v.Fingerprint, &pStr, &v.Output, &v.CreatedAt); err != nil {
			return nil, err
		}
		v.OK = okInt != 0
		_ = json.Unmarshal([]byte(pStr), &v.Problems)
		out = append(out, v)
	}
	return out, rows.Err()
}

// Dataset, Example, Feedback, Experiment, Schedule, Sandbox, KV Store helpers.
type DatasetRecord struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	DataType    string `json:"data_type"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func (s *Store) CreateDataset(ctx context.Context, d *DatasetRecord) error {
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	if d.DataType == "" {
		d.DataType = "kv"
	}
	now := NowISO()
	d.CreatedAt = now
	d.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `INSERT INTO datasets(id, name, description, data_type, created_at, updated_at) VALUES (?,?,?,?,?,?)`,
		d.ID, d.Name, d.Description, d.DataType, d.CreatedAt, d.UpdatedAt)
	return err
}

func (s *Store) ListDatasets(ctx context.Context) ([]DatasetRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, description, data_type, created_at, updated_at FROM datasets ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DatasetRecord, 0)
	for rows.Next() {
		var d DatasetRecord
		if err := rows.Scan(&d.ID, &d.Name, &d.Description, &d.DataType, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

type ExampleRecord struct {
	ID          string          `json:"id"`
	DatasetID   string          `json:"dataset_id"`
	Inputs      json.RawMessage `json:"inputs"`
	Outputs     json.RawMessage `json:"outputs"`
	Metadata    json.RawMessage `json:"metadata"`
	SourceRunID string          `json:"source_run_id,omitempty"`
	CreatedAt   string          `json:"created_at"`
}

func (s *Store) CreateExample(ctx context.Context, e *ExampleRecord) error {
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	if e.CreatedAt == "" {
		e.CreatedAt = NowISO()
	}
	inStr := ensureJSON(e.Inputs, "{}")
	outStr := ensureJSON(e.Outputs, "{}")
	metaStr := ensureJSON(e.Metadata, "{}")
	_, err := s.db.ExecContext(ctx, `INSERT INTO examples(id, dataset_id, inputs_json, outputs_json, metadata_json, source_run_id, created_at) VALUES (?,?,?,?,?,?,?)`,
		e.ID, e.DatasetID, inStr, outStr, metaStr, e.SourceRunID, e.CreatedAt)
	return err
}

func (s *Store) ListExamples(ctx context.Context, datasetID string) ([]ExampleRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, dataset_id, inputs_json, outputs_json, metadata_json, source_run_id, created_at FROM examples WHERE dataset_id=? ORDER BY created_at ASC`, datasetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ExampleRecord, 0)
	for rows.Next() {
		var e ExampleRecord
		var iS, oS, mS string
		if err := rows.Scan(&e.ID, &e.DatasetID, &iS, &oS, &mS, &e.SourceRunID, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Inputs = json.RawMessage(iS)
		e.Outputs = json.RawMessage(oS)
		e.Metadata = json.RawMessage(mS)
		out = append(out, e)
	}
	return out, rows.Err()
}

type FeedbackRecord struct {
	ID        string          `json:"id"`
	RunID     string          `json:"run_id"`
	Key       string          `json:"key"`
	Score     *float64        `json:"score,omitempty"`
	Value     json.RawMessage `json:"value,omitempty"`
	Comment   string          `json:"comment,omitempty"`
	Source    string          `json:"source,omitempty"`
	CreatedAt string          `json:"created_at"`
}

func (s *Store) CreateFeedback(ctx context.Context, fb *FeedbackRecord) error {
	if fb.ID == "" {
		fb.ID = uuid.NewString()
	}
	if fb.CreatedAt == "" {
		fb.CreatedAt = NowISO()
	}
	if fb.Source == "" {
		fb.Source = "api"
	}
	valStr := ensureJSON(fb.Value, "null")
	_, err := s.db.ExecContext(ctx, `INSERT INTO feedback(id, run_id, key, score, value_json, comment, source, created_at) VALUES (?,?,?,?,?,?,?,?)`,
		fb.ID, fb.RunID, fb.Key, fb.Score, valStr, fb.Comment, fb.Source, fb.CreatedAt)
	return err
}

func (s *Store) ListFeedback(ctx context.Context, runID string) ([]FeedbackRecord, error) {
	q := `SELECT id, run_id, key, score, value_json, comment, source, created_at FROM feedback`
	var args []any
	if runID != "" {
		q += " WHERE run_id = ?"
		args = append(args, runID)
	}
	q += " ORDER BY created_at DESC LIMIT 200"
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FeedbackRecord, 0)
	for rows.Next() {
		var fb FeedbackRecord
		var score sql.NullFloat64
		var vStr string
		if err := rows.Scan(&fb.ID, &fb.RunID, &fb.Key, &score, &vStr, &fb.Comment, &fb.Source, &fb.CreatedAt); err != nil {
			return nil, err
		}
		if score.Valid {
			v := score.Float64
			fb.Score = &v
		}
		fb.Value = json.RawMessage(vStr)
		out = append(out, fb)
	}
	return out, rows.Err()
}

type ExperimentRecord struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	DatasetID  string          `json:"dataset_id"`
	Harness    string          `json:"harness"`
	Provider   string          `json:"provider"`
	Model      string          `json:"model"`
	Status     string          `json:"status"`
	Summary    json.RawMessage `json:"summary"`
	CreatedAt  string          `json:"created_at"`
	FinishedAt string          `json:"finished_at,omitempty"`
}

func (s *Store) SaveExperiment(ctx context.Context, e *ExperimentRecord) error {
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	if e.CreatedAt == "" {
		e.CreatedAt = NowISO()
	}
	sumStr := ensureJSON(e.Summary, "{}")
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO experiments(id, name, dataset_id, harness, provider, model, status, summary_json, created_at, finished_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET status=excluded.status, summary_json=excluded.summary_json, finished_at=excluded.finished_at
	`, e.ID, e.Name, e.DatasetID, e.Harness, e.Provider, e.Model, e.Status, sumStr, e.CreatedAt, e.FinishedAt)
	return err
}

func (s *Store) ListExperiments(ctx context.Context) ([]ExperimentRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, dataset_id, harness, provider, model, status, summary_json, created_at, finished_at FROM experiments ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ExperimentRecord, 0)
	for rows.Next() {
		var e ExperimentRecord
		var sum string
		if err := rows.Scan(&e.ID, &e.Name, &e.DatasetID, &e.Harness, &e.Provider, &e.Model, &e.Status, &sum, &e.CreatedAt, &e.FinishedAt); err != nil {
			return nil, err
		}
		e.Summary = json.RawMessage(sum)
		out = append(out, e)
	}
	return out, rows.Err()
}

type SessionRecord struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	CreatedAt   string          `json:"created_at"`
	Metadata    json.RawMessage `json:"metadata"`
}

func (s *Store) ListSessions(ctx context.Context) ([]SessionRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, description, created_at, metadata_json FROM sessions ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SessionRecord, 0)
	for rows.Next() {
		var sr SessionRecord
		var m string
		if err := rows.Scan(&sr.ID, &sr.Name, &sr.Description, &sr.CreatedAt, &m); err != nil {
			return nil, err
		}
		sr.Metadata = json.RawMessage(m)
		out = append(out, sr)
	}
	return out, rows.Err()
}

// KV Store (LangGraph /store/items)
func (s *Store) PutStoreItem(ctx context.Context, namespace, key string, value json.RawMessage) error {
	now := NowISO()
	v := ensureJSON(value, "{}")
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO store_items(namespace, key, value_json, created_at, updated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(namespace, key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at
	`, namespace, key, v, now, now)
	return err
}

func (s *Store) GetStoreItem(ctx context.Context, namespace, key string) (json.RawMessage, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM store_items WHERE namespace=? AND key=?`, namespace, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(v), true, nil
}

type StoreItem struct {
	Namespace string          `json:"namespace"`
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt string          `json:"updated_at"`
}

func (s *Store) ListStoreItems(ctx context.Context, namespace string) ([]StoreItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT namespace, key, value_json, updated_at FROM store_items WHERE namespace = ? ORDER BY updated_at DESC`, namespace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoreItem
	for rows.Next() {
		var it StoreItem
		var valStr string
		if err := rows.Scan(&it.Namespace, &it.Key, &valStr, &it.UpdatedAt); err != nil {
			return nil, err
		}
		it.Value = json.RawMessage(valStr)
		out = append(out, it)
	}
	return out, rows.Err()
}

// Schedules (LangGraph /crons)
type ScheduleRecord struct {
	ID          string          `json:"cron_id"`
	Name        string          `json:"name"`
	CronExpr    string          `json:"schedule"`
	AssistantID string          `json:"assistant_id"`
	ThreadID    string          `json:"thread_id,omitempty"`
	Harness     string          `json:"harness"`
	Payload     json.RawMessage `json:"payload"`
	Enabled     bool            `json:"enabled"`
	LastRunAt   string          `json:"last_run_at,omitempty"`
	NextRunAt   string          `json:"next_run_at,omitempty"`
	CreatedAt   string          `json:"created_at"`
}

func (s *Store) SaveSchedule(ctx context.Context, sc *ScheduleRecord) error {
	if sc.ID == "" {
		sc.ID = uuid.NewString()
	}
	if sc.CreatedAt == "" {
		sc.CreatedAt = NowISO()
	}
	en := 0
	if sc.Enabled {
		en = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO schedules(id, name, cron_expr, assistant_id, thread_id, harness, payload_json, enabled, last_run_at, next_run_at, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET enabled=excluded.enabled, last_run_at=excluded.last_run_at, next_run_at=excluded.next_run_at
	`, sc.ID, sc.Name, sc.CronExpr, sc.AssistantID, sc.ThreadID, sc.Harness, ensureJSON(sc.Payload, "{}"), en, sc.LastRunAt, sc.NextRunAt, sc.CreatedAt)
	return err
}

func (s *Store) ListSchedules(ctx context.Context) ([]ScheduleRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, cron_expr, assistant_id, thread_id, harness, payload_json, enabled, last_run_at, next_run_at, created_at FROM schedules ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ScheduleRecord, 0)
	for rows.Next() {
		var sc ScheduleRecord
		var p string
		var en int
		if err := rows.Scan(&sc.ID, &sc.Name, &sc.CronExpr, &sc.AssistantID, &sc.ThreadID, &sc.Harness, &p, &en, &sc.LastRunAt, &sc.NextRunAt, &sc.CreatedAt); err != nil {
			return nil, err
		}
		sc.Payload = json.RawMessage(p)
		sc.Enabled = en != 0
		out = append(out, sc)
	}
	return out, rows.Err()
}

// QuotaEvent logs rate-limit and cooldown windows per harness/provider.
type QuotaEvent struct {
	ID             int64  `json:"id"`
	Harness        string `json:"harness"`
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	Kind           string `json:"kind"`
	BlockedUntilMs int64  `json:"blocked_until_ms"`
	Detail         string `json:"detail"`
	CreatedAt      string `json:"created_at"`
}

func (s *Store) RecordQuotaEvent(ctx context.Context, ev QuotaEvent) error {
	if ev.CreatedAt == "" {
		ev.CreatedAt = NowISO()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO quota_events(harness, provider, model, kind, blocked_until_ms, detail, created_at) VALUES (?,?,?,?,?,?,?)`,
		ev.Harness, ev.Provider, ev.Model, ev.Kind, ev.BlockedUntilMs, ev.Detail, ev.CreatedAt)
	return err
}

func (s *Store) ListQuotaEvents(ctx context.Context, limit int) ([]QuotaEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, harness, provider, model, kind, blocked_until_ms, detail, created_at FROM quota_events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]QuotaEvent, 0)
	for rows.Next() {
		var ev QuotaEvent
		if err := rows.Scan(&ev.ID, &ev.Harness, &ev.Provider, &ev.Model, &ev.Kind, &ev.BlockedUntilMs, &ev.Detail, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// LocalCredential stores credentials created directly via dmb-studio OAuth/API login.
type LocalCredential struct {
	ID             int64           `json:"id"`
	Provider       string          `json:"provider"`
	CredentialType string          `json:"credential_type"`
	Data           json.RawMessage `json:"data"`
	IdentityKey    string          `json:"identity_key"`
	DisabledCause  string          `json:"disabled_cause"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
}

func (s *Store) SaveLocalCredential(ctx context.Context, c *LocalCredential) error {
	now := NowISO()
	if c.CreatedAt == "" {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	dataStr := ensureJSON(c.Data, "{}")
	if c.ID > 0 {
		_, err := s.db.ExecContext(ctx, `UPDATE local_credentials SET credential_type=?, data_json=?, identity_key=?, disabled_cause=?, updated_at=? WHERE id=?`,
			c.CredentialType, dataStr, c.IdentityKey, c.DisabledCause, c.UpdatedAt, c.ID)
		return err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO local_credentials(provider, credential_type, data_json, identity_key, disabled_cause, created_at, updated_at) VALUES (?,?,?,?,?,?,?)`,
		c.Provider, c.CredentialType, dataStr, c.IdentityKey, c.DisabledCause, c.CreatedAt, c.UpdatedAt)
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) ListLocalCredentials(ctx context.Context, provider string) ([]LocalCredential, error) {
	q := `SELECT id, provider, credential_type, data_json, identity_key, disabled_cause, created_at, updated_at FROM local_credentials`
	var args []any
	if provider != "" {
		q += " WHERE provider = ?"
		args = append(args, provider)
	}
	q += " ORDER BY id ASC"
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]LocalCredential, 0)
	for rows.Next() {
		var c LocalCredential
		var d string
		if err := rows.Scan(&c.ID, &c.Provider, &c.CredentialType, &d, &c.IdentityKey, &c.DisabledCause, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.Data = json.RawMessage(d)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Stats returns quick Studio dashboard KPIs.
type DashboardStats struct {
	TotalRuns      int64 `json:"total_runs"`
	TotalThreads   int64 `json:"total_threads"`
	TotalDatasets  int64 `json:"total_datasets"`
	TotalGates     int64 `json:"total_gates"`
	PassedGates    int64 `json:"passed_gates"`
	FailedRuns     int64 `json:"failed_runs"`
	TotalTokens    int64 `json:"total_tokens"`
}

func (s *Store) Stats(ctx context.Context) (DashboardStats, error) {
	var st DashboardStats
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN status='error' THEN 1 ELSE 0 END),0), COALESCE(SUM(total_tokens),0) FROM runs`).Scan(&st.TotalRuns, &st.FailedRuns, &st.TotalTokens)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM threads`).Scan(&st.TotalThreads)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM datasets`).Scan(&st.TotalDatasets)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN ok=1 THEN 1 ELSE 0 END),0) FROM gate_verdicts`).Scan(&st.TotalGates, &st.PassedGates)
	return st, nil
}
