package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Keep the statements and their ordering aligned with Studio Store::migrate.
// Each statement runs independently so an interrupted migration can resume.
func studioSchema() []string {
	return []string{`CREATE TABLE IF NOT EXISTS sessions (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL UNIQUE,
                description TEXT DEFAULT '',
                created_at TEXT NOT NULL,
                metadata_json TEXT NOT NULL DEFAULT '{}'
            );`, `CREATE TABLE IF NOT EXISTS threads (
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
            );`, `CREATE TABLE IF NOT EXISTS checkpoints (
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
            );`, "CREATE INDEX IF NOT EXISTS idx_checkpoints_thread ON checkpoints(thread_id, turn_index DESC);", `CREATE TABLE IF NOT EXISTS runs (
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
            );`, "CREATE INDEX IF NOT EXISTS idx_runs_trace ON runs(trace_id);", "CREATE INDEX IF NOT EXISTS idx_runs_thread ON runs(thread_id);", "CREATE INDEX IF NOT EXISTS idx_runs_session_time ON runs(session_name, start_time DESC);", "CREATE INDEX IF NOT EXISTS idx_runs_start_time ON runs(start_time DESC);", `CREATE VIRTUAL TABLE IF NOT EXISTS runs_fts USING fts5(
                id UNINDEXED,
                name,
                inputs_json,
                outputs_json,
                error,
                tags_json
            );`, `CREATE TABLE IF NOT EXISTS gate_verdicts (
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
            );`, "CREATE INDEX IF NOT EXISTS idx_gates_thread ON gate_verdicts(thread_id, created_at DESC);", `CREATE TABLE IF NOT EXISTS datasets (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL UNIQUE,
                description TEXT NOT NULL DEFAULT '',
                data_type TEXT NOT NULL DEFAULT 'kv',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
            );`, `CREATE TABLE IF NOT EXISTS examples (
                id TEXT PRIMARY KEY,
                dataset_id TEXT NOT NULL,
                inputs_json TEXT NOT NULL DEFAULT '{}',
                outputs_json TEXT NOT NULL DEFAULT '{}',
                metadata_json TEXT NOT NULL DEFAULT '{}',
                source_run_id TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );`, "CREATE INDEX IF NOT EXISTS idx_examples_dataset ON examples(dataset_id);", `CREATE TABLE IF NOT EXISTS experiments (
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
            );`, `CREATE TABLE IF NOT EXISTS feedback (
                id TEXT PRIMARY KEY,
                run_id TEXT NOT NULL,
                key TEXT NOT NULL,
                score REAL,
                value_json TEXT NOT NULL DEFAULT 'null',
                comment TEXT NOT NULL DEFAULT '',
                source TEXT NOT NULL DEFAULT 'api',
                created_at TEXT NOT NULL
            );`, "CREATE INDEX IF NOT EXISTS idx_feedback_run ON feedback(run_id);", `CREATE TABLE IF NOT EXISTS annotation_queues (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL UNIQUE,
                description TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );`, `CREATE TABLE IF NOT EXISTS annotation_items (
                id TEXT PRIMARY KEY,
                queue_id TEXT NOT NULL,
                run_id TEXT NOT NULL,
                status TEXT NOT NULL DEFAULT 'pending',
                notes TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );`, `CREATE TABLE IF NOT EXISTS store_items (
                namespace TEXT NOT NULL,
                key TEXT NOT NULL,
                value_json TEXT NOT NULL,
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL,
                PRIMARY KEY (namespace, key)
            );`, `CREATE TABLE IF NOT EXISTS schedules (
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
            );`, `CREATE TABLE IF NOT EXISTS quota_events (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                harness TEXT NOT NULL,
                provider TEXT NOT NULL DEFAULT '',
                model TEXT NOT NULL DEFAULT '',
                kind TEXT NOT NULL,
                blocked_until_ms INTEGER NOT NULL DEFAULT 0,
                detail TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );`, `CREATE TABLE IF NOT EXISTS sandboxes (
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
            );`, `CREATE TABLE IF NOT EXISTS local_credentials (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                provider TEXT NOT NULL,
                credential_type TEXT NOT NULL,
                data_json TEXT NOT NULL,
                identity_key TEXT NOT NULL DEFAULT '',
                disabled_cause TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
            );`, "CREATE INDEX IF NOT EXISTS idx_local_creds_provider ON local_credentials(provider);"}
}

// SQLite supplies the random bytes and UTC time on this same connection.
// Its clock has millisecond precision. Pad to Studio's nine fractional digits.
const studioDefaultSession string = "INSERT OR IGNORE INTO sessions(id, name, description, created_at) VALUES (lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' || substr('89ab', (random() & 3) + 1, 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))), 'default', 'Default Deepmode Studio project', strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))"

func migrateStudioDB(db int) error {
	for _, sql := range studioSchema() {
		if err := execute(db, sql); err != nil {
			failure := err.(DbError)
			return DbError{Message: "migrate stmt failed: " + failure.Message + "\nSQL: " + sql}
		}
	}
	// Like the Rust store, tolerate failure to seed an existing custom project.
	_ = execute(db, studioDefaultSession)
	return nil
}

// The Rust store applies these settings on a best-effort basis, including
// when the database is hosted on a filesystem without WAL support.
func studioPragmas(db int, memory bool) {
	var settings string
	if memory {
		settings = "PRAGMA foreign_keys = ON;"
	} else {
		settings = "PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL; PRAGMA foreign_keys = ON;"
	}
	_ = execute(db, settings)
}

func openStudioDB(h *Host, path string) (_ int, err error) {
	memory := path == ":memory:"
	if !memory {
		parent, _ := rt.ParentPathIn(rt.HostFlavor(), path)
		if !(parent == "") {
			if err := h.Fs.MakeDirAll(parent); err != nil {
				return 0, err
			}
		}
	}
	db, err := openDB(path, false)
	if err != nil {
		failure := err.(DbError)
		var context string
		if memory {
			context = "open sqlite memory"
		} else {
			context = "open sqlite"
		}
		return 0, DbError{Message: context + ": " + failure.Message}
	}
	defer func() {
		if err != nil {
			SqliteClose(db)
		}
	}()
	if err := execute(db, "PRAGMA busy_timeout = 5000;"); err != nil {
		failure := err.(DbError)
		return 0, DbError{Message: "busy_timeout: " + failure.Message}
	}
	studioPragmas(db, memory)
	if err := migrateStudioDB(db); err != nil {
		return 0, err
	}
	return db, nil
}
