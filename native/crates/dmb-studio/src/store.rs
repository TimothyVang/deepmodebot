use chrono::{DateTime, SecondsFormat, Utc};
use rusqlite::{params, Connection, OptionalExtension, Row, TransactionBehavior};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::path::Path;
use std::sync::Mutex;
use uuid::Uuid;

pub struct Store {
    conn: Mutex<Connection>,
    path: String,
}

pub fn now_iso() -> String {
    Utc::now().to_rfc3339_opts(SecondsFormat::Nanos, true)
}

fn ensure_json_str(v: &Value, fallback: &str) -> String {
    if v.is_null() {
        return fallback.to_string();
    }
    let s = serde_json::to_string(v).unwrap_or_else(|_| fallback.to_string());
    let t = s.trim();
    if t.is_empty() || t == "null" {
        fallback.to_string()
    } else {
        s
    }
}

fn parse_json_or(raw: &str, fallback: Value) -> Value {
    serde_json::from_str(raw).unwrap_or(fallback)
}

impl Store {
    #[cfg(test)]
    pub(crate) fn execute_test_sql(&self, sql: &str) {
        self.conn.lock().unwrap().execute_batch(sql).unwrap();
    }

    pub fn open(path: &str) -> Result<Self, String> {
        let conn = if path == ":memory:" {
            Connection::open_in_memory().map_err(|e| format!("open sqlite memory: {e}"))?
        } else {
            let p = Path::new(path);
            if let Some(parent) = p.parent() {
                if !parent.as_os_str().is_empty() {
                    std::fs::create_dir_all(parent)
                        .map_err(|e| format!("mkdir db dir: {e}"))?;
                }
            }
            Connection::open(p).map_err(|e| format!("open sqlite: {e}"))?
        };
        conn.busy_timeout(std::time::Duration::from_millis(5000))
            .map_err(|e| format!("busy_timeout: {e}"))?;
        if path != ":memory:" {
            let _ = conn.execute_batch(
                "PRAGMA journal_mode = WAL;
                 PRAGMA synchronous = NORMAL;
                 PRAGMA foreign_keys = ON;",
            );
        } else {
            let _ = conn.execute_batch("PRAGMA foreign_keys = ON;");
        }
        let store = Self {
            conn: Mutex::new(conn),
            path: path.to_string(),
        };
        store.migrate()?;
        Ok(store)
    }

    pub fn path(&self) -> &str {
        &self.path
    }

    fn migrate(&self) -> Result<(), String> {
        let stmts: &[&str] = &[
            r#"CREATE TABLE IF NOT EXISTS sessions (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL UNIQUE,
                description TEXT DEFAULT '',
                created_at TEXT NOT NULL,
                metadata_json TEXT NOT NULL DEFAULT '{}'
            );"#,
            r#"CREATE TABLE IF NOT EXISTS threads (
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
            );"#,
            r#"CREATE TABLE IF NOT EXISTS checkpoints (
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
            );"#,
            r#"CREATE INDEX IF NOT EXISTS idx_checkpoints_thread ON checkpoints(thread_id, turn_index DESC);"#,
            r#"CREATE TABLE IF NOT EXISTS runs (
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
            );"#,
            r#"CREATE INDEX IF NOT EXISTS idx_runs_trace ON runs(trace_id);"#,
            r#"CREATE INDEX IF NOT EXISTS idx_runs_thread ON runs(thread_id);"#,
            r#"CREATE INDEX IF NOT EXISTS idx_runs_session_time ON runs(session_name, start_time DESC);"#,
            r#"CREATE INDEX IF NOT EXISTS idx_runs_start_time ON runs(start_time DESC);"#,
            r#"CREATE VIRTUAL TABLE IF NOT EXISTS runs_fts USING fts5(
                id UNINDEXED,
                name,
                inputs_json,
                outputs_json,
                error,
                tags_json
            );"#,
            r#"CREATE TABLE IF NOT EXISTS gate_verdicts (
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
            );"#,
            r#"CREATE INDEX IF NOT EXISTS idx_gates_thread ON gate_verdicts(thread_id, created_at DESC);"#,
            r#"CREATE TABLE IF NOT EXISTS datasets (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL UNIQUE,
                description TEXT NOT NULL DEFAULT '',
                data_type TEXT NOT NULL DEFAULT 'kv',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
            );"#,
            r#"CREATE TABLE IF NOT EXISTS examples (
                id TEXT PRIMARY KEY,
                dataset_id TEXT NOT NULL,
                inputs_json TEXT NOT NULL DEFAULT '{}',
                outputs_json TEXT NOT NULL DEFAULT '{}',
                metadata_json TEXT NOT NULL DEFAULT '{}',
                source_run_id TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );"#,
            r#"CREATE INDEX IF NOT EXISTS idx_examples_dataset ON examples(dataset_id);"#,
            r#"CREATE TABLE IF NOT EXISTS experiments (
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
            );"#,
            r#"CREATE TABLE IF NOT EXISTS feedback (
                id TEXT PRIMARY KEY,
                run_id TEXT NOT NULL,
                key TEXT NOT NULL,
                score REAL,
                value_json TEXT NOT NULL DEFAULT 'null',
                comment TEXT NOT NULL DEFAULT '',
                source TEXT NOT NULL DEFAULT 'api',
                created_at TEXT NOT NULL
            );"#,
            r#"CREATE INDEX IF NOT EXISTS idx_feedback_run ON feedback(run_id);"#,
            r#"CREATE TABLE IF NOT EXISTS annotation_queues (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL UNIQUE,
                description TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );"#,
            r#"CREATE TABLE IF NOT EXISTS annotation_items (
                id TEXT PRIMARY KEY,
                queue_id TEXT NOT NULL,
                run_id TEXT NOT NULL,
                status TEXT NOT NULL DEFAULT 'pending',
                notes TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );"#,
            r#"CREATE TABLE IF NOT EXISTS store_items (
                namespace TEXT NOT NULL,
                key TEXT NOT NULL,
                value_json TEXT NOT NULL,
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL,
                PRIMARY KEY (namespace, key)
            );"#,
            r#"CREATE TABLE IF NOT EXISTS schedules (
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
            );"#,
            r#"CREATE TABLE IF NOT EXISTS quota_events (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                harness TEXT NOT NULL,
                provider TEXT NOT NULL DEFAULT '',
                model TEXT NOT NULL DEFAULT '',
                kind TEXT NOT NULL,
                blocked_until_ms INTEGER NOT NULL DEFAULT 0,
                detail TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );"#,
            r#"CREATE TABLE IF NOT EXISTS sandboxes (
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
            );"#,
            r#"CREATE TABLE IF NOT EXISTS local_credentials (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                provider TEXT NOT NULL,
                credential_type TEXT NOT NULL,
                data_json TEXT NOT NULL,
                identity_key TEXT NOT NULL DEFAULT '',
                disabled_cause TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
            );"#,
            r#"CREATE INDEX IF NOT EXISTS idx_local_creds_provider ON local_credentials(provider);"#,
            r#"CREATE TABLE IF NOT EXISTS visual_canvases (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL,
                description TEXT NOT NULL DEFAULT '',
                repo_root TEXT NOT NULL DEFAULT '',
                domain TEXT NOT NULL DEFAULT '',
                vague_prompt TEXT NOT NULL DEFAULT '',
                signature_json TEXT NOT NULL DEFAULT '{}',
                scope_json TEXT NOT NULL DEFAULT '{}',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
            );"#,
            r#"CREATE TABLE IF NOT EXISTS visual_nodes (
                id TEXT PRIMARY KEY,
                canvas_id TEXT NOT NULL,
                parent_id TEXT NOT NULL DEFAULT '',
                label TEXT NOT NULL,
                media_kind TEXT NOT NULL DEFAULT 'image',
                media_path TEXT NOT NULL DEFAULT '',
                media_url TEXT NOT NULL DEFAULT '',
                timestamp_sec INTEGER,
                status TEXT NOT NULL DEFAULT 'exploring',
                x REAL NOT NULL DEFAULT 80.0,
                y REAL NOT NULL DEFAULT 80.0,
                notes TEXT NOT NULL DEFAULT '',
                delta_summary TEXT NOT NULL DEFAULT '',
                wins_json TEXT NOT NULL DEFAULT '[]',
                losses_json TEXT NOT NULL DEFAULT '[]',
                improvements_json TEXT NOT NULL DEFAULT '[]',
                pinned INTEGER NOT NULL DEFAULT 0,
                signature_rev TEXT NOT NULL DEFAULT '',
                git_checkpoint TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL,
                FOREIGN KEY(canvas_id) REFERENCES visual_canvases(id) ON DELETE CASCADE
            );"#,
            r#"CREATE INDEX IF NOT EXISTS idx_visual_nodes_canvas ON visual_nodes(canvas_id, created_at ASC);"#,
            r#"CREATE TABLE IF NOT EXISTS git_checkpoints (
                id TEXT PRIMARY KEY,
                repo_root TEXT NOT NULL,
                ref_name TEXT NOT NULL,
                commit_sha TEXT NOT NULL,
                base_head TEXT NOT NULL,
                dirty_snapshot INTEGER NOT NULL DEFAULT 0,
                label TEXT NOT NULL DEFAULT '',
                match_id TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );"#,
            r#"CREATE INDEX IF NOT EXISTS idx_git_checkpoints_time ON git_checkpoints(created_at DESC);"#,
        ];

        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        for stmt in stmts {
            conn.execute_batch(stmt)
                .map_err(|e| format!("migrate stmt failed: {e}\nSQL: {stmt}"))?;
        }
        let now = now_iso();
        let _ = conn.execute(
            "INSERT OR IGNORE INTO sessions(id, name, description, created_at) VALUES (?1, 'default', 'Default Deepmode Studio project', ?2)",
            params![Uuid::new_v4().to_string(), now],
        );
        Ok(())
    }

    pub fn upsert_run(&self, r: &mut RunRecord) -> Result<(), String> {
        if r.id.is_empty() {
            r.id = Uuid::new_v4().to_string();
        }
        let mut conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let tx = conn
            .transaction_with_behavior(TransactionBehavior::Immediate)
            .map_err(|e| format!("begin immediate tx: {e}"))?;

        let existing: Option<RunRecord> = tx
            .query_row(
                "SELECT id, trace_id, parent_run_id, thread_id, session_name, name, run_type, status,
                    harness, provider, model, dotted_order, start_time, end_time, latency_ms,
                    prompt_tokens, completion_tokens, total_tokens, inputs_json, outputs_json, extra_json, tags_json, error
                 FROM runs WHERE id = ?1",
                params![r.id],
                scan_run,
            )
            .optional()
            .map_err(|e| format!("select run: {e}"))?;

        let is_existing = existing.is_some();
        if let Some(ex) = existing {
            if r.trace_id.is_empty() || r.trace_id == r.id {
                r.trace_id = ex.trace_id;
            }
            if r.parent_run_id.is_empty() {
                r.parent_run_id = ex.parent_run_id;
            }
            if r.thread_id.is_empty() {
                r.thread_id = ex.thread_id;
            }
            if r.session_name.is_empty() || r.session_name == "default" {
                r.session_name = ex.session_name;
            }
            if r.name.is_empty() {
                r.name = ex.name;
            }
            if r.run_type.is_empty() {
                r.run_type = ex.run_type;
            }
            if (r.harness.is_empty() || r.harness == "langsmith-sdk") && !ex.harness.is_empty() {
                r.harness = ex.harness;
            }
            if r.provider.is_empty() {
                r.provider = ex.provider;
            }
            if r.model.is_empty() {
                r.model = ex.model;
            }
            if r.start_time.is_empty() {
                r.start_time = ex.start_time;
            }
            if r.end_time.is_empty() {
                r.end_time = ex.end_time;
            }
            if ensure_json_str(&r.inputs, "{}") == "{}" {
                r.inputs = ex.inputs;
            }
            if ensure_json_str(&r.outputs, "{}") == "{}" {
                r.outputs = ex.outputs;
            }
            if ensure_json_str(&r.extra, "{}") == "{}" {
                r.extra = ex.extra;
            }
            if r.tags.is_empty() {
                r.tags = ex.tags;
            }
            if r.error.is_empty() {
                r.error = ex.error;
            }
            if r.status.is_empty() && r.error.is_empty() && r.end_time.is_empty() && !ex.status.is_empty() {
                r.status = ex.status;
            }
        }

        if r.trace_id.is_empty() {
            r.trace_id = r.id.clone();
        }
        if r.session_name.is_empty() {
            r.session_name = "default".to_string();
        }
        if r.run_type.is_empty() {
            r.run_type = "chain".to_string();
        }
        if r.start_time.is_empty() {
            r.start_time = now_iso();
        }
        if r.status.is_empty() {
            if !r.error.is_empty() {
                r.status = "error".to_string();
            } else if !r.end_time.is_empty() {
                r.status = "success".to_string();
            } else {
                r.status = "running".to_string();
            }
        }
        if r.latency_ms == 0 && !r.start_time.is_empty() && !r.end_time.is_empty() {
            if let (Ok(t1), Ok(t2)) = (
                DateTime::parse_from_rfc3339(&r.start_time),
                DateTime::parse_from_rfc3339(&r.end_time),
            ) {
                r.latency_ms = t2.signed_duration_since(t1).num_milliseconds();
            }
        }

        let tags_str = if r.tags.is_empty() {
            "[]".to_string()
        } else {
            serde_json::to_string(&r.tags).unwrap_or_else(|_| "[]".to_string())
        };
        let inputs_str = ensure_json_str(&r.inputs, "{}");
        let outputs_str = ensure_json_str(&r.outputs, "{}");
        let extra_str = ensure_json_str(&r.extra, "{}");

        let _ = tx.execute(
            "INSERT OR IGNORE INTO sessions(id, name, created_at) VALUES (?1, ?2, ?3)",
            params![Uuid::new_v4().to_string(), r.session_name, now_iso()],
        );

        tx.execute(
            r#"INSERT INTO runs(
                id, trace_id, parent_run_id, thread_id, session_name, name, run_type, status,
                harness, provider, model, dotted_order, start_time, end_time, latency_ms,
                prompt_tokens, completion_tokens, total_tokens, inputs_json, outputs_json, extra_json, tags_json, error
            ) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15,?16,?17,?18,?19,?20,?21,?22,?23)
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
                error = CASE WHEN excluded.error != '' THEN excluded.error ELSE runs.error END"#,
            params![
                r.id,
                r.trace_id,
                r.parent_run_id,
                r.thread_id,
                r.session_name,
                r.name,
                r.run_type,
                r.status,
                r.harness,
                r.provider,
                r.model,
                r.dotted_order,
                r.start_time,
                r.end_time,
                r.latency_ms,
                r.prompt_tokens,
                r.completion_tokens,
                r.total_tokens,
                inputs_str,
                outputs_str,
                extra_str,
                tags_str,
                r.error,
            ],
        )
        .map_err(|e| format!("upsert run: {e}"))?;

        let run_rowid: i64 = tx
            .query_row("SELECT rowid FROM runs WHERE id = ?1", params![r.id], |row| {
                row.get(0)
            })
            .map_err(|e| format!("select run rowid: {e}"))?;
        if is_existing {
            let deleted = tx
                .execute(
                    "DELETE FROM runs_fts WHERE rowid = (SELECT rowid FROM runs WHERE id = ?1)",
                    params![r.id],
                )
                .map_err(|e| format!("delete runs_fts: {e}"))?;
            if deleted == 0 {
                tx.execute("DELETE FROM runs_fts WHERE id = ?1", params![r.id])
                    .map_err(|e| format!("delete legacy runs_fts: {e}"))?;
            }
        }
        tx.execute(
            "INSERT INTO runs_fts(rowid, id, name, inputs_json, outputs_json, error, tags_json) VALUES (?1,?2,?3,?4,?5,?6,?7)",
            params![run_rowid, r.id, r.name, inputs_str, outputs_str, r.error, tags_str],
        )
        .map_err(|e| format!("insert runs_fts: {e}"))?;

        tx.commit().map_err(|e| format!("commit upsert_run: {e}"))?;
        Ok(())
    }

    pub fn list_runs(&self, mut f: RunFilter) -> Result<Vec<RunRecord>, String> {
        if f.limit <= 0 || f.limit > 500 {
            f.limit = 100;
        }
        if f.offset < 0 {
            f.offset = 0;
        }
        let mut where_clauses: Vec<String> = Vec::new();
        let mut bind_vals: Vec<rusqlite::types::Value> = Vec::new();

        if !f.session_name.is_empty() {
            where_clauses.push("r.session_name = ?".into());
            bind_vals.push(f.session_name.into());
        }
        if !f.trace_id.is_empty() {
            where_clauses.push("r.trace_id = ?".into());
            bind_vals.push(f.trace_id.into());
        }
        if !f.thread_id.is_empty() {
            where_clauses.push("r.thread_id = ?".into());
            bind_vals.push(f.thread_id.into());
        }
        if !f.harness.is_empty() {
            where_clauses.push("r.harness = ?".into());
            bind_vals.push(f.harness.into());
        }
        if !f.run_type.is_empty() {
            where_clauses.push("r.run_type = ?".into());
            bind_vals.push(f.run_type.into());
        }
        if !f.status.is_empty() {
            where_clauses.push("r.status = ?".into());
            bind_vals.push(f.status.into());
        }
        if f.root_only {
            where_clauses.push("r.parent_run_id = ''".into());
        }
        let mut join = "";
        let fts_q = sanitize_fts5_query(&f.query);
        if !fts_q.is_empty() {
            join = " JOIN runs_fts f ON f.id = r.id";
            where_clauses.push("runs_fts MATCH ?".into());
            bind_vals.push(fts_q.into());
        }

        let mut sql = format!(
            "SELECT r.id, r.trace_id, r.parent_run_id, r.thread_id, r.session_name, r.name, r.run_type, r.status,
                r.harness, r.provider, r.model, r.dotted_order, r.start_time, r.end_time, r.latency_ms,
                r.prompt_tokens, r.completion_tokens, r.total_tokens, r.inputs_json, r.outputs_json, r.extra_json, r.tags_json, r.error
             FROM runs r{join}"
        );
        if !where_clauses.is_empty() {
            sql.push_str(" WHERE ");
            sql.push_str(&where_clauses.join(" AND "));
        }
        sql.push_str(" ORDER BY r.start_time DESC LIMIT ? OFFSET ?");
        bind_vals.push((f.limit as i64).into());
        bind_vals.push((f.offset as i64).into());

        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn.prepare(&sql).map_err(|e| format!("prepare list_runs: {e}"))?;
        let rows = stmt
            .query_map(rusqlite::params_from_iter(bind_vals), scan_run)
            .map_err(|e| format!("query list_runs: {e}"))?;
        let mut out = Vec::new();
        for row in rows {
            out.push(row.map_err(|e| format!("scan run: {e}"))?);
        }
        Ok(out)
    }

    pub fn get_run(&self, id: &str) -> Result<Option<RunRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.query_row(
            "SELECT id, trace_id, parent_run_id, thread_id, session_name, name, run_type, status,
                harness, provider, model, dotted_order, start_time, end_time, latency_ms,
                prompt_tokens, completion_tokens, total_tokens, inputs_json, outputs_json, extra_json, tags_json, error
             FROM runs WHERE id = ?1",
            params![id],
            scan_run,
        )
        .optional()
        .map_err(|e| format!("get_run: {e}"))
    }

    pub fn create_thread(&self, t: &mut ThreadRecord) -> Result<(), String> {
        if t.thread_id.is_empty() {
            t.thread_id = Uuid::new_v4().to_string();
        }
        if t.assistant_id.is_empty() {
            t.assistant_id = "deepmode-worker".to_string();
        }
        if t.status.is_empty() {
            t.status = "idle".to_string();
        }
        if t.harness.is_empty() {
            t.harness = "auto".to_string();
        }
        let now = now_iso();
        if t.created_at.is_empty() {
            t.created_at = now.clone();
        }
        t.updated_at = now;
        let meta_str = ensure_json_str(&t.metadata, "{}");
        let val_str = ensure_json_str(&t.values, r#"{"messages":[]}"#);
        t.metadata = parse_json_or(&meta_str, json!({}));
        t.values = parse_json_or(&val_str, json!({"messages": []}));

        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT INTO threads(thread_id, assistant_id, status, harness, model, repo_root, worktree_path, base_commit, native_session_id, metadata_json, values_json, created_at, updated_at)
             VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13)",
            params![
                t.thread_id,
                t.assistant_id,
                t.status,
                t.harness,
                t.model,
                t.repo_root,
                t.worktree_path,
                t.base_commit,
                t.native_session_id,
                meta_str,
                val_str,
                t.created_at,
                t.updated_at,
            ],
        )
        .map_err(|e| format!("create_thread: {e}"))?;
        Ok(())
    }

    pub fn update_thread(&self, t: &mut ThreadRecord) -> Result<(), String> {
        t.updated_at = now_iso();
        let meta_str = ensure_json_str(&t.metadata, "{}");
        let val_str = ensure_json_str(&t.values, r#"{"messages":[]}"#);
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "UPDATE threads SET status=?1, harness=?2, model=?3, repo_root=?4, worktree_path=?5, base_commit=?6, native_session_id=?7, metadata_json=?8, values_json=?9, updated_at=?10
             WHERE thread_id=?11",
            params![
                t.status,
                t.harness,
                t.model,
                t.repo_root,
                t.worktree_path,
                t.base_commit,
                t.native_session_id,
                meta_str,
                val_str,
                t.updated_at,
                t.thread_id,
            ],
        )
        .map_err(|e| format!("update_thread: {e}"))?;
        Ok(())
    }

    pub fn get_thread(&self, id: &str) -> Result<Option<ThreadRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.query_row(
            "SELECT thread_id, assistant_id, status, harness, model, repo_root, worktree_path, base_commit, native_session_id, metadata_json, values_json, created_at, updated_at
             FROM threads WHERE thread_id=?1",
            params![id],
            scan_thread,
        )
        .optional()
        .map_err(|e| format!("get_thread: {e}"))
    }

    pub fn list_threads(&self, mut limit: i32) -> Result<Vec<ThreadRecord>, String> {
        if limit <= 0 || limit > 200 {
            limit = 50;
        }
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare(
                "SELECT thread_id, assistant_id, status, harness, model, repo_root, worktree_path, base_commit, native_session_id, metadata_json, values_json, created_at, updated_at
                 FROM threads ORDER BY updated_at DESC LIMIT ?1",
            )
            .map_err(|e| format!("prepare list_threads: {e}"))?;
        let rows = stmt
            .query_map(params![limit], scan_thread)
            .map_err(|e| format!("query list_threads: {e}"))?;
        let mut out = Vec::new();
        for row in rows {
            out.push(row.map_err(|e| format!("scan thread: {e}"))?);
        }
        Ok(out)
    }

    pub fn delete_thread(&self, id: &str) -> Result<(), String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute("DELETE FROM threads WHERE thread_id=?1", params![id])
            .map_err(|e| format!("delete_thread: {e}"))?;
        Ok(())
    }

    pub fn save_checkpoint(&self, cp: &mut CheckpointRecord) -> Result<(), String> {
        if cp.checkpoint_id.is_empty() {
            cp.checkpoint_id = Uuid::new_v4().to_string();
        }
        if cp.created_at.is_empty() {
            cp.created_at = now_iso();
        }
        let val_str = ensure_json_str(&cp.values, "{}");
        let meta_str = ensure_json_str(&cp.metadata, "{}");
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT INTO checkpoints(checkpoint_id, thread_id, parent_checkpoint_id, turn_index, git_commit, harness, model, values_json, metadata_json, created_at)
             VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)",
            params![
                cp.checkpoint_id,
                cp.thread_id,
                cp.parent_checkpoint_id,
                cp.turn_index,
                cp.git_commit,
                cp.harness,
                cp.model,
                val_str,
                meta_str,
                cp.created_at,
            ],
        )
        .map_err(|e| format!("save_checkpoint: {e}"))?;
        Ok(())
    }

    pub fn list_checkpoints(&self, thread_id: &str) -> Result<Vec<CheckpointRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare(
                "SELECT checkpoint_id, thread_id, parent_checkpoint_id, turn_index, git_commit, harness, model, values_json, metadata_json, created_at
                 FROM checkpoints WHERE thread_id=?1 ORDER BY turn_index DESC, created_at DESC",
            )
            .map_err(|e| format!("prepare list_checkpoints: {e}"))?;
        let rows = stmt
            .query_map(params![thread_id], |row| {
                let v_str: String = row.get(7)?;
                let m_str: String = row.get(8)?;
                Ok(CheckpointRecord {
                    checkpoint_id: row.get(0)?,
                    thread_id: row.get(1)?,
                    parent_checkpoint_id: row.get(2)?,
                    turn_index: row.get(3)?,
                    git_commit: row.get(4)?,
                    harness: row.get(5)?,
                    model: row.get(6)?,
                    values: parse_json_or(&v_str, json!({})),
                    metadata: parse_json_or(&m_str, json!({})),
                    created_at: row.get(9)?,
                })
            })
            .map_err(|e| format!("query list_checkpoints: {e}"))?;
        let mut out = Vec::new();
        for row in rows {
            out.push(row.map_err(|e| format!("scan cp: {e}"))?);
        }
        Ok(out)
    }

    pub fn latest_checkpoint_meta(&self, thread_id: &str) -> Result<Option<CheckpointMeta>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.query_row(
            "SELECT checkpoint_id, turn_index
             FROM checkpoints WHERE thread_id=?1
             ORDER BY turn_index DESC, created_at DESC LIMIT 1",
            params![thread_id],
            |row| {
                Ok(CheckpointMeta {
                    checkpoint_id: row.get(0)?,
                    turn_index: row.get(1)?,
                })
            },
        )
        .optional()
        .map_err(|e| format!("latest_checkpoint_meta: {e}"))
    }

    pub fn record_gate_verdict(&self, v: &mut GateVerdictRecord) -> Result<(), String> {
        if v.id.is_empty() {
            v.id = Uuid::new_v4().to_string();
        }
        if v.created_at.is_empty() {
            v.created_at = now_iso();
        }
        let probs = if v.problems.is_empty() {
            "[]".to_string()
        } else {
            serde_json::to_string(&v.problems).unwrap_or_else(|_| "[]".to_string())
        };
        let ok_int = if v.ok { 1 } else { 0 };
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT INTO gate_verdicts(id, run_id, thread_id, attempt, gate_name, ok, exit_code, fingerprint, problems_json, output, created_at)
             VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11)",
            params![
                v.id,
                v.run_id,
                v.thread_id,
                v.attempt,
                v.gate_name,
                ok_int,
                v.exit_code,
                v.fingerprint,
                probs,
                v.output,
                v.created_at,
            ],
        )
        .map_err(|e| format!("record_gate_verdict: {e}"))?;
        Ok(())
    }

    pub fn list_gate_verdicts(&self, thread_id: &str, mut limit: i32) -> Result<Vec<GateVerdictRecord>, String> {
        if limit <= 0 {
            limit = 100;
        }
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut out = Vec::new();
        if thread_id.is_empty() {
            let mut stmt = conn
                .prepare("SELECT id, run_id, thread_id, attempt, gate_name, ok, exit_code, fingerprint, problems_json, output, created_at FROM gate_verdicts ORDER BY created_at DESC LIMIT ?1")
                .map_err(|e| format!("prepare gates: {e}"))?;
            let rows = stmt
                .query_map(params![limit], scan_gate_verdict)
                .map_err(|e| format!("query gates: {e}"))?;
            for r in rows {
                out.push(r.map_err(|e| format!("scan gate: {e}"))?);
            }
        } else {
            let mut stmt = conn
                .prepare("SELECT id, run_id, thread_id, attempt, gate_name, ok, exit_code, fingerprint, problems_json, output, created_at FROM gate_verdicts WHERE thread_id = ?1 ORDER BY created_at DESC LIMIT ?2")
                .map_err(|e| format!("prepare gates: {e}"))?;
            let rows = stmt
                .query_map(params![thread_id, limit], scan_gate_verdict)
                .map_err(|e| format!("query gates: {e}"))?;
            for r in rows {
                out.push(r.map_err(|e| format!("scan gate: {e}"))?);
            }
        }
        Ok(out)
    }

    pub fn create_dataset(&self, d: &mut DatasetRecord) -> Result<(), String> {
        if d.id.is_empty() {
            d.id = Uuid::new_v4().to_string();
        }
        if d.data_type.is_empty() {
            d.data_type = "kv".to_string();
        }
        let now = now_iso();
        d.created_at = now.clone();
        d.updated_at = now;
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT INTO datasets(id, name, description, data_type, created_at, updated_at) VALUES (?1,?2,?3,?4,?5,?6)",
            params![d.id, d.name, d.description, d.data_type, d.created_at, d.updated_at],
        )
        .map_err(|e| format!("create_dataset: {e}"))?;
        Ok(())
    }

    pub fn list_datasets(&self) -> Result<Vec<DatasetRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare("SELECT id, name, description, data_type, created_at, updated_at FROM datasets ORDER BY created_at DESC")
            .map_err(|e| format!("prepare datasets: {e}"))?;
        let rows = stmt
            .query_map([], |row| {
                Ok(DatasetRecord {
                    id: row.get(0)?,
                    name: row.get(1)?,
                    description: row.get(2)?,
                    data_type: row.get(3)?,
                    created_at: row.get(4)?,
                    updated_at: row.get(5)?,
                })
            })
            .map_err(|e| format!("query datasets: {e}"))?;
        let mut out = Vec::new();
        for r in rows {
            out.push(r.map_err(|e| format!("scan dataset: {e}"))?);
        }
        Ok(out)
    }

    pub fn create_example(&self, e: &mut ExampleRecord) -> Result<(), String> {
        if e.id.is_empty() {
            e.id = Uuid::new_v4().to_string();
        }
        if e.created_at.is_empty() {
            e.created_at = now_iso();
        }
        let in_str = ensure_json_str(&e.inputs, "{}");
        let out_str = ensure_json_str(&e.outputs, "{}");
        let meta_str = ensure_json_str(&e.metadata, "{}");
        let conn = self.conn.lock().map_err(|err| format!("db lock: {err}"))?;
        conn.execute(
            "INSERT INTO examples(id, dataset_id, inputs_json, outputs_json, metadata_json, source_run_id, created_at) VALUES (?1,?2,?3,?4,?5,?6,?7)",
            params![e.id, e.dataset_id, in_str, out_str, meta_str, e.source_run_id, e.created_at],
        )
        .map_err(|err| format!("create_example: {err}"))?;
        Ok(())
    }

    pub fn list_examples(&self, dataset_id: &str) -> Result<Vec<ExampleRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare("SELECT id, dataset_id, inputs_json, outputs_json, metadata_json, source_run_id, created_at FROM examples WHERE dataset_id=?1 ORDER BY created_at ASC")
            .map_err(|e| format!("prepare examples: {e}"))?;
        let rows = stmt
            .query_map(params![dataset_id], |row| {
                let i_s: String = row.get(2)?;
                let o_s: String = row.get(3)?;
                let m_s: String = row.get(4)?;
                Ok(ExampleRecord {
                    id: row.get(0)?,
                    dataset_id: row.get(1)?,
                    inputs: parse_json_or(&i_s, json!({})),
                    outputs: parse_json_or(&o_s, json!({})),
                    metadata: parse_json_or(&m_s, json!({})),
                    source_run_id: row.get(5)?,
                    created_at: row.get(6)?,
                })
            })
            .map_err(|e| format!("query examples: {e}"))?;
        let mut out = Vec::new();
        for r in rows {
            out.push(r.map_err(|e| format!("scan example: {e}"))?);
        }
        Ok(out)
    }

    pub fn create_feedback(&self, fb: &mut FeedbackRecord) -> Result<(), String> {
        if fb.id.is_empty() {
            fb.id = Uuid::new_v4().to_string();
        }
        if fb.created_at.is_empty() {
            fb.created_at = now_iso();
        }
        if fb.source.is_empty() {
            fb.source = "api".to_string();
        }
        let val_str = ensure_json_str(&fb.value, "null");
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT INTO feedback(id, run_id, key, score, value_json, comment, source, created_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8)",
            params![fb.id, fb.run_id, fb.key, fb.score, val_str, fb.comment, fb.source, fb.created_at],
        )
        .map_err(|e| format!("create_feedback: {e}"))?;
        Ok(())
    }

    pub fn list_feedback(&self, run_id: &str) -> Result<Vec<FeedbackRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut out = Vec::new();
        if run_id.is_empty() {
            let mut stmt = conn
                .prepare("SELECT id, run_id, key, score, value_json, comment, source, created_at FROM feedback ORDER BY created_at DESC LIMIT 200")
                .map_err(|e| format!("prepare feedback: {e}"))?;
            let rows = stmt
                .query_map([], scan_feedback)
                .map_err(|e| format!("query feedback: {e}"))?;
            for r in rows {
                out.push(r.map_err(|e| format!("scan feedback: {e}"))?);
            }
        } else {
            let mut stmt = conn
                .prepare("SELECT id, run_id, key, score, value_json, comment, source, created_at FROM feedback WHERE run_id = ?1 ORDER BY created_at DESC LIMIT 200")
                .map_err(|e| format!("prepare feedback: {e}"))?;
            let rows = stmt
                .query_map(params![run_id], scan_feedback)
                .map_err(|e| format!("query feedback: {e}"))?;
            for r in rows {
                out.push(r.map_err(|e| format!("scan feedback: {e}"))?);
            }
        }
        Ok(out)
    }

    pub fn save_experiment(&self, e: &mut ExperimentRecord) -> Result<(), String> {
        if e.id.is_empty() {
            e.id = Uuid::new_v4().to_string();
        }
        if e.created_at.is_empty() {
            e.created_at = now_iso();
        }
        let sum_str = ensure_json_str(&e.summary, "{}");
        let conn = self.conn.lock().map_err(|err| format!("db lock: {err}"))?;
        conn.execute(
            "INSERT INTO experiments(id, name, dataset_id, harness, provider, model, status, summary_json, created_at, finished_at)
             VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)
             ON CONFLICT(id) DO UPDATE SET status=excluded.status, summary_json=excluded.summary_json, finished_at=excluded.finished_at",
            params![e.id, e.name, e.dataset_id, e.harness, e.provider, e.model, e.status, sum_str, e.created_at, e.finished_at],
        )
        .map_err(|err| format!("save_experiment: {err}"))?;
        Ok(())
    }

    pub fn list_experiments(&self) -> Result<Vec<ExperimentRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare("SELECT id, name, dataset_id, harness, provider, model, status, summary_json, created_at, finished_at FROM experiments ORDER BY created_at DESC LIMIT 100")
            .map_err(|e| format!("prepare experiments: {e}"))?;
        let rows = stmt
            .query_map([], |row| {
                let sum: String = row.get(7)?;
                Ok(ExperimentRecord {
                    id: row.get(0)?,
                    name: row.get(1)?,
                    dataset_id: row.get(2)?,
                    harness: row.get(3)?,
                    provider: row.get(4)?,
                    model: row.get(5)?,
                    status: row.get(6)?,
                    summary: parse_json_or(&sum, json!({})),
                    created_at: row.get(8)?,
                    finished_at: row.get(9)?,
                })
            })
            .map_err(|e| format!("query experiments: {e}"))?;
        let mut out = Vec::new();
        for r in rows {
            out.push(r.map_err(|e| format!("scan exp: {e}"))?);
        }
        Ok(out)
    }

    pub fn list_sessions(&self) -> Result<Vec<SessionRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare("SELECT id, name, description, created_at, metadata_json FROM sessions ORDER BY created_at DESC")
            .map_err(|e| format!("prepare sessions: {e}"))?;
        let rows = stmt
            .query_map([], |row| {
                let m: String = row.get(4)?;
                Ok(SessionRecord {
                    id: row.get(0)?,
                    name: row.get(1)?,
                    description: row.get(2)?,
                    created_at: row.get(3)?,
                    metadata: parse_json_or(&m, json!({})),
                })
            })
            .map_err(|e| format!("query sessions: {e}"))?;
        let mut out = Vec::new();
        for r in rows {
            out.push(r.map_err(|e| format!("scan session: {e}"))?);
        }
        Ok(out)
    }

    pub fn put_store_item(&self, namespace: &str, key: &str, value: &Value) -> Result<(), String> {
        let now = now_iso();
        let v = ensure_json_str(value, "{}");
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT INTO store_items(namespace, key, value_json, created_at, updated_at) VALUES (?1,?2,?3,?4,?5)
             ON CONFLICT(namespace, key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at",
            params![namespace, key, v, now, now],
        )
        .map_err(|e| format!("put_store_item: {e}"))?;
        Ok(())
    }

    pub fn get_store_item(&self, namespace: &str, key: &str) -> Result<Option<Value>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let raw: Option<String> = conn
            .query_row(
                "SELECT value_json FROM store_items WHERE namespace=?1 AND key=?2",
                params![namespace, key],
                |row| row.get(0),
            )
            .optional()
            .map_err(|e| format!("get_store_item: {e}"))?;
        Ok(raw.map(|s| parse_json_or(&s, json!({}))))
    }

    pub fn list_store_items(&self, namespace: &str) -> Result<Vec<StoreItem>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare("SELECT namespace, key, value_json, updated_at FROM store_items WHERE namespace = ?1 ORDER BY updated_at DESC")
            .map_err(|e| format!("prepare store_items: {e}"))?;
        let rows = stmt
            .query_map(params![namespace], |row| {
                let val_str: String = row.get(2)?;
                Ok(StoreItem {
                    namespace: row.get(0)?,
                    key: row.get(1)?,
                    value: parse_json_or(&val_str, json!({})),
                    updated_at: row.get(3)?,
                })
            })
            .map_err(|e| format!("query store_items: {e}"))?;
        let mut out = Vec::new();
        for r in rows {
            out.push(r.map_err(|e| format!("scan store_item: {e}"))?);
        }
        Ok(out)
    }

    pub fn save_schedule(&self, sc: &mut ScheduleRecord) -> Result<(), String> {
        if sc.id.is_empty() {
            sc.id = Uuid::new_v4().to_string();
        }
        if sc.created_at.is_empty() {
            sc.created_at = now_iso();
        }
        let en = if sc.enabled { 1 } else { 0 };
        let payload_str = ensure_json_str(&sc.payload, "{}");
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT INTO schedules(id, name, cron_expr, assistant_id, thread_id, harness, payload_json, enabled, last_run_at, next_run_at, created_at)
             VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11)
             ON CONFLICT(id) DO UPDATE SET enabled=excluded.enabled, last_run_at=excluded.last_run_at, next_run_at=excluded.next_run_at",
            params![
                sc.id,
                sc.name,
                sc.cron_expr,
                sc.assistant_id,
                sc.thread_id,
                sc.harness,
                payload_str,
                en,
                sc.last_run_at,
                sc.next_run_at,
                sc.created_at,
            ],
        )
        .map_err(|e| format!("save_schedule: {e}"))?;
        Ok(())
    }

    pub fn list_schedules(&self) -> Result<Vec<ScheduleRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare("SELECT id, name, cron_expr, assistant_id, thread_id, harness, payload_json, enabled, last_run_at, next_run_at, created_at FROM schedules ORDER BY created_at DESC")
            .map_err(|e| format!("prepare schedules: {e}"))?;
        let rows = stmt
            .query_map([], |row| {
                let p: String = row.get(6)?;
                let en: i32 = row.get(7)?;
                Ok(ScheduleRecord {
                    id: row.get(0)?,
                    name: row.get(1)?,
                    cron_expr: row.get(2)?,
                    assistant_id: row.get(3)?,
                    thread_id: row.get(4)?,
                    harness: row.get(5)?,
                    payload: parse_json_or(&p, json!({})),
                    enabled: en != 0,
                    last_run_at: row.get(8)?,
                    next_run_at: row.get(9)?,
                    created_at: row.get(10)?,
                })
            })
            .map_err(|e| format!("query schedules: {e}"))?;
        let mut out = Vec::new();
        for r in rows {
            out.push(r.map_err(|e| format!("scan schedule: {e}"))?);
        }
        Ok(out)
    }

    pub fn record_quota_event(&self, mut ev: QuotaEvent) -> Result<(), String> {
        if ev.created_at.is_empty() {
            ev.created_at = now_iso();
        }
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT INTO quota_events(harness, provider, model, kind, blocked_until_ms, detail, created_at) VALUES (?1,?2,?3,?4,?5,?6,?7)",
            params![
                ev.harness,
                ev.provider,
                ev.model,
                ev.kind,
                ev.blocked_until_ms,
                ev.detail,
                ev.created_at,
            ],
        )
        .map_err(|e| format!("record_quota_event: {e}"))?;
        Ok(())
    }

    pub fn list_quota_events(&self, mut limit: i32) -> Result<Vec<QuotaEvent>, String> {
        if limit <= 0 {
            limit = 50;
        }
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare("SELECT id, harness, provider, model, kind, blocked_until_ms, detail, created_at FROM quota_events ORDER BY id DESC LIMIT ?1")
            .map_err(|e| format!("prepare quota_events: {e}"))?;
        let rows = stmt
            .query_map(params![limit], |row| {
                Ok(QuotaEvent {
                    id: row.get(0)?,
                    harness: row.get(1)?,
                    provider: row.get(2)?,
                    model: row.get(3)?,
                    kind: row.get(4)?,
                    blocked_until_ms: row.get(5)?,
                    detail: row.get(6)?,
                    created_at: row.get(7)?,
                })
            })
            .map_err(|e| format!("query quota_events: {e}"))?;
        let mut out = Vec::new();
        for r in rows {
            out.push(r.map_err(|e| format!("scan quota: {e}"))?);
        }
        Ok(out)
    }

    pub fn save_local_credential(&self, c: &mut LocalCredential) -> Result<(), String> {
        let now = now_iso();
        if c.created_at.is_empty() {
            c.created_at = now.clone();
        }
        c.updated_at = now;
        let data_str = ensure_json_str(&c.data, "{}");
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        if c.id > 0 {
            conn.execute(
                "UPDATE local_credentials SET credential_type=?1, data_json=?2, identity_key=?3, disabled_cause=?4, updated_at=?5 WHERE id=?6",
                params![c.credential_type, data_str, c.identity_key, c.disabled_cause, c.updated_at, c.id],
            )
            .map_err(|e| format!("update local_credential: {e}"))?;
            return Ok(());
        }
        conn.execute(
            "INSERT INTO local_credentials(provider, credential_type, data_json, identity_key, disabled_cause, created_at, updated_at) VALUES (?1,?2,?3,?4,?5,?6,?7)",
            params![c.provider, c.credential_type, data_str, c.identity_key, c.disabled_cause, c.created_at, c.updated_at],
        )
        .map_err(|e| format!("insert local_credential: {e}"))?;
        c.id = conn.last_insert_rowid();
        Ok(())
    }

    pub fn list_local_credentials(&self, provider: &str) -> Result<Vec<LocalCredential>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut out = Vec::new();
        if provider.is_empty() {
            let mut stmt = conn
                .prepare("SELECT id, provider, credential_type, data_json, identity_key, disabled_cause, created_at, updated_at FROM local_credentials ORDER BY id ASC")
                .map_err(|e| format!("prepare creds: {e}"))?;
            let rows = stmt
                .query_map([], scan_local_cred)
                .map_err(|e| format!("query creds: {e}"))?;
            for r in rows {
                out.push(r.map_err(|e| format!("scan cred: {e}"))?);
            }
        } else {
            let mut stmt = conn
                .prepare("SELECT id, provider, credential_type, data_json, identity_key, disabled_cause, created_at, updated_at FROM local_credentials WHERE provider = ?1 ORDER BY id ASC")
                .map_err(|e| format!("prepare creds: {e}"))?;
            let rows = stmt
                .query_map(params![provider], scan_local_cred)
                .map_err(|e| format!("query creds: {e}"))?;
            for r in rows {
                out.push(r.map_err(|e| format!("scan cred: {e}"))?);
            }
        }
        Ok(out)
    }

    pub fn stats(&self) -> Result<DashboardStats, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut st = DashboardStats::default();
        if let Ok((tr, fr, tt)) = conn.query_row(
            "SELECT COUNT(*), COALESCE(SUM(CASE WHEN status='error' THEN 1 ELSE 0 END),0), COALESCE(SUM(total_tokens),0) FROM runs",
            [],
            |r| Ok((r.get::<_, i64>(0)?, r.get::<_, i64>(1)?, r.get::<_, i64>(2)?)),
        ) {
            st.total_runs = tr;
            st.failed_runs = fr;
            st.total_tokens = tt;
        }
        if let Ok(n) = conn.query_row("SELECT COUNT(*) FROM threads", [], |r| r.get::<_, i64>(0)) {
            st.total_threads = n;
        }
        if let Ok(n) = conn.query_row("SELECT COUNT(*) FROM datasets", [], |r| r.get::<_, i64>(0)) {
            st.total_datasets = n;
        }
        if let Ok((tg, pg)) = conn.query_row(
            "SELECT COUNT(*), COALESCE(SUM(CASE WHEN ok=1 THEN 1 ELSE 0 END),0) FROM gate_verdicts",
            [],
            |r| Ok((r.get::<_, i64>(0)?, r.get::<_, i64>(1)?)),
        ) {
            st.total_gates = tg;
            st.passed_gates = pg;
        }
        Ok(st)
    }
}

pub fn sanitize_fts5_query(q: &str) -> String {
    let parts: Vec<String> = q
        .split_whitespace()
        .map(|tok| format!("\"{}\"", tok.replace('"', "\"\"")))
        .collect();
    parts.join(" ")
}

fn scan_run(row: &Row<'_>) -> rusqlite::Result<RunRecord> {
    let in_str: String = row.get(18)?;
    let out_str: String = row.get(19)?;
    let ex_str: String = row.get(20)?;
    let tags_str: String = row.get(21)?;
    let tags: Vec<String> = serde_json::from_str(&tags_str).unwrap_or_default();
    Ok(RunRecord {
        id: row.get(0)?,
        trace_id: row.get(1)?,
        parent_run_id: row.get(2)?,
        thread_id: row.get(3)?,
        session_name: row.get(4)?,
        name: row.get(5)?,
        run_type: row.get(6)?,
        status: row.get(7)?,
        harness: row.get(8)?,
        provider: row.get(9)?,
        model: row.get(10)?,
        dotted_order: row.get(11)?,
        start_time: row.get(12)?,
        end_time: row.get(13)?,
        latency_ms: row.get(14)?,
        prompt_tokens: row.get(15)?,
        completion_tokens: row.get(16)?,
        total_tokens: row.get(17)?,
        inputs: parse_json_or(&in_str, json!({})),
        outputs: parse_json_or(&out_str, json!({})),
        extra: parse_json_or(&ex_str, json!({})),
        tags,
        error: row.get(22)?,
    })
}

fn scan_thread(row: &Row<'_>) -> rusqlite::Result<ThreadRecord> {
    let m_str: String = row.get(9)?;
    let v_str: String = row.get(10)?;
    Ok(ThreadRecord {
        thread_id: row.get(0)?,
        assistant_id: row.get(1)?,
        status: row.get(2)?,
        harness: row.get(3)?,
        model: row.get(4)?,
        repo_root: row.get(5)?,
        worktree_path: row.get(6)?,
        base_commit: row.get(7)?,
        native_session_id: row.get(8)?,
        metadata: parse_json_or(&m_str, json!({})),
        values: parse_json_or(&v_str, json!({"messages": []})),
        created_at: row.get(11)?,
        updated_at: row.get(12)?,
    })
}

fn scan_gate_verdict(row: &Row<'_>) -> rusqlite::Result<GateVerdictRecord> {
    let ok_int: i32 = row.get(5)?;
    let p_str: String = row.get(8)?;
    let problems: Vec<String> = serde_json::from_str(&p_str).unwrap_or_default();
    Ok(GateVerdictRecord {
        id: row.get(0)?,
        run_id: row.get(1)?,
        thread_id: row.get(2)?,
        attempt: row.get(3)?,
        gate_name: row.get(4)?,
        ok: ok_int != 0,
        exit_code: row.get(6)?,
        fingerprint: row.get(7)?,
        problems,
        output: row.get(9)?,
        created_at: row.get(10)?,
    })
}

fn scan_feedback(row: &Row<'_>) -> rusqlite::Result<FeedbackRecord> {
    let v_str: String = row.get(4)?;
    Ok(FeedbackRecord {
        id: row.get(0)?,
        run_id: row.get(1)?,
        key: row.get(2)?,
        score: row.get(3)?,
        value: parse_json_or(&v_str, Value::Null),
        comment: row.get(5)?,
        source: row.get(6)?,
        created_at: row.get(7)?,
    })
}

fn scan_local_cred(row: &Row<'_>) -> rusqlite::Result<LocalCredential> {
    let d: String = row.get(3)?;
    Ok(LocalCredential {
        id: row.get(0)?,
        provider: row.get(1)?,
        credential_type: row.get(2)?,
        data: parse_json_or(&d, json!({})),
        identity_key: row.get(4)?,
        disabled_cause: row.get(5)?,
        created_at: row.get(6)?,
        updated_at: row.get(7)?,
    })
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct RunRecord {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub trace_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub parent_run_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub thread_id: String,
    #[serde(default)]
    pub session_name: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub run_type: String,
    #[serde(default)]
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub harness: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub provider: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub dotted_order: String,
    #[serde(default)]
    pub start_time: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub end_time: String,
    #[serde(default)]
    pub latency_ms: i64,
    #[serde(default)]
    pub prompt_tokens: i64,
    #[serde(default)]
    pub completion_tokens: i64,
    #[serde(default)]
    pub total_tokens: i64,
    #[serde(default)]
    pub inputs: Value,
    #[serde(default)]
    pub outputs: Value,
    #[serde(default)]
    pub extra: Value,
    #[serde(default)]
    pub tags: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
}

#[derive(Debug, Clone, Default)]
pub struct RunFilter {
    pub session_name: String,
    pub trace_id: String,
    pub thread_id: String,
    pub harness: String,
    pub run_type: String,
    pub status: String,
    pub root_only: bool,
    pub query: String,
    pub limit: i32,
    pub offset: i32,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ThreadRecord {
    #[serde(default)]
    pub thread_id: String,
    #[serde(default)]
    pub assistant_id: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub harness: String,
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub repo_root: String,
    #[serde(default)]
    pub worktree_path: String,
    #[serde(default)]
    pub base_commit: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub native_session_id: String,
    #[serde(default)]
    pub metadata: Value,
    #[serde(default)]
    pub values: Value,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub updated_at: String,
}

#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct CheckpointMeta {
    pub checkpoint_id: String,
    pub turn_index: i32,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CheckpointRecord {
    #[serde(default)]
    pub checkpoint_id: String,
    #[serde(default)]
    pub thread_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub parent_checkpoint_id: String,
    #[serde(default)]
    pub turn_index: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub git_commit: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub harness: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    #[serde(default)]
    pub values: Value,
    #[serde(default)]
    pub metadata: Value,
    #[serde(default)]
    pub created_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct GateVerdictRecord {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub run_id: String,
    #[serde(default)]
    pub thread_id: String,
    #[serde(default)]
    pub attempt: i32,
    #[serde(default)]
    pub gate_name: String,
    #[serde(default)]
    pub ok: bool,
    #[serde(default)]
    pub exit_code: i32,
    #[serde(default)]
    pub fingerprint: String,
    #[serde(default)]
    pub problems: Vec<String>,
    #[serde(default)]
    pub output: String,
    #[serde(default)]
    pub created_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct DatasetRecord {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub description: String,
    #[serde(default)]
    pub data_type: String,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub updated_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ExampleRecord {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub dataset_id: String,
    #[serde(default)]
    pub inputs: Value,
    #[serde(default)]
    pub outputs: Value,
    #[serde(default)]
    pub metadata: Value,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source_run_id: String,
    #[serde(default)]
    pub created_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct FeedbackRecord {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub run_id: String,
    #[serde(default)]
    pub key: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub score: Option<f64>,
    #[serde(default, skip_serializing_if = "Value::is_null")]
    pub value: Value,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub comment: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
    #[serde(default)]
    pub created_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ExperimentRecord {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub dataset_id: String,
    #[serde(default)]
    pub harness: String,
    #[serde(default)]
    pub provider: String,
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub summary: Value,
    #[serde(default)]
    pub created_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub finished_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SessionRecord {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub description: String,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub metadata: Value,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct StoreItem {
    #[serde(default)]
    pub namespace: String,
    #[serde(default)]
    pub key: String,
    #[serde(default)]
    pub value: Value,
    #[serde(default)]
    pub updated_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ScheduleRecord {
    #[serde(default, rename = "cron_id")]
    pub id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default, rename = "schedule")]
    pub cron_expr: String,
    #[serde(default)]
    pub assistant_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub thread_id: String,
    #[serde(default)]
    pub harness: String,
    #[serde(default)]
    pub payload: Value,
    #[serde(default)]
    pub enabled: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_run_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub next_run_at: String,
    #[serde(default)]
    pub created_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct QuotaEvent {
    #[serde(default)]
    pub id: i64,
    #[serde(default)]
    pub harness: String,
    #[serde(default)]
    pub provider: String,
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub blocked_until_ms: i64,
    #[serde(default)]
    pub detail: String,
    #[serde(default)]
    pub created_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct LocalCredential {
    #[serde(default)]
    pub id: i64,
    #[serde(default)]
    pub provider: String,
    #[serde(default)]
    pub credential_type: String,
    #[serde(default)]
    pub data: Value,
    #[serde(default)]
    pub identity_key: String,
    #[serde(default)]
    pub disabled_cause: String,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub updated_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct DashboardStats {
    pub total_runs: i64,
    pub total_threads: i64,
    pub total_datasets: i64,
    pub total_gates: i64,
    pub passed_gates: i64,
    pub failed_runs: i64,
    pub total_tokens: i64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct VisualCanvasRecord {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub description: String,
    #[serde(default)]
    pub repo_root: String,
    #[serde(default)]
    pub domain: String,
    #[serde(default)]
    pub vague_prompt: String,
    #[serde(default)]
    pub signature: Value,
    #[serde(default)]
    pub scope: Value,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub updated_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct VisualNodeRecord {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub canvas_id: String,
    #[serde(default)]
    pub parent_id: String,
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub media_kind: String,
    #[serde(default)]
    pub media_path: String,
    #[serde(default)]
    pub media_url: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub timestamp_sec: Option<u32>,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub x: f64,
    #[serde(default)]
    pub y: f64,
    #[serde(default)]
    pub notes: String,
    #[serde(default)]
    pub delta_summary: String,
    #[serde(default)]
    pub wins: Vec<String>,
    #[serde(default)]
    pub losses: Vec<String>,
    #[serde(default)]
    pub improvements: Vec<String>,
    #[serde(default)]
    pub pinned: bool,
    #[serde(default)]
    pub signature_rev: String,
    #[serde(default)]
    pub git_checkpoint: String,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub updated_at: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct RecordedGitCheckpoint {
    pub id: String,
    pub repo_root: String,
    pub ref_name: String,
    pub commit_sha: String,
    pub base_head: String,
    pub dirty_snapshot: bool,
    pub label: String,
    pub match_id: String,
    pub created_at: String,
}

fn scan_visual_canvas(r: &Row<'_>) -> rusqlite::Result<VisualCanvasRecord> {
    Ok(VisualCanvasRecord {
        id: r.get(0)?,
        name: r.get(1)?,
        description: r.get(2)?,
        repo_root: r.get(3)?,
        domain: r.get(4)?,
        vague_prompt: r.get(5)?,
        signature: parse_json_or(&r.get::<_, String>(6)?, json!({})),
        scope: parse_json_or(&r.get::<_, String>(7)?, json!({})),
        created_at: r.get(8)?,
        updated_at: r.get(9)?,
    })
}

fn validate_visual_node_tx(tx: &rusqlite::Transaction<'_>, n: &VisualNodeRecord) -> Result<(), String> {
    let existing_canvas: Option<String> = tx
        .query_row(
            "SELECT canvas_id FROM visual_nodes WHERE id = ?1",
            params![n.id],
            |r| r.get(0),
        )
        .optional()
        .map_err(|e| format!("check visual_node ownership: {e}"))?;
    if existing_canvas.as_deref().is_some_and(|owner| owner != n.canvas_id) {
        return Err(format!("node `{}` belongs to another canvas", n.id));
    }
    if n.parent_id.is_empty() {
        return Ok(());
    }
    if n.parent_id == n.id {
        return Err("parent assignment would create a cycle in reference tree".to_string());
    }
    let mut cursor = n.parent_id.clone();
    for _ in 0..512 {
        if cursor.is_empty() {
            return Ok(());
        }
        let next: Option<String> = tx
            .query_row(
                "SELECT parent_id FROM visual_nodes WHERE canvas_id = ?1 AND id = ?2",
                params![n.canvas_id, cursor],
                |r| r.get(0),
            )
            .optional()
            .map_err(|e| format!("validate parent_id: {e}"))?;
        let Some(parent_of_cur) = next else {
            return Err(format!("parent node `{cursor}` not found in canvas `{}`", n.canvas_id));
        };
        if parent_of_cur == n.id {
            return Err("parent assignment would create a cycle in reference tree".to_string());
        }
        cursor = parent_of_cur;
    }
    Err("parent assignment would create a cycle in reference tree".to_string())
}

fn scan_visual_node(r: &Row<'_>) -> rusqlite::Result<VisualNodeRecord> {
    let ts: Option<i64> = r.get(7)?;
    let wins_raw: String = r.get(13)?;
    let losses_raw: String = r.get(14)?;
    let imps_raw: String = r.get(15)?;
    Ok(VisualNodeRecord {
        id: r.get(0)?,
        canvas_id: r.get(1)?,
        parent_id: r.get(2)?,
        label: r.get(3)?,
        media_kind: r.get(4)?,
        media_path: r.get(5)?,
        media_url: r.get(6)?,
        timestamp_sec: ts.and_then(|v| u32::try_from(v).ok()),
        status: r.get(8)?,
        x: r.get(9)?,
        y: r.get(10)?,
        notes: r.get(11)?,
        delta_summary: r.get(12)?,
        wins: serde_json::from_str(&wins_raw).unwrap_or_default(),
        losses: serde_json::from_str(&losses_raw).unwrap_or_default(),
        improvements: serde_json::from_str(&imps_raw).unwrap_or_default(),
        pinned: r.get::<_, i64>(16)? != 0,
        signature_rev: r.get(17)?,
        git_checkpoint: r.get(18)?,
        created_at: r.get(19)?,
        updated_at: r.get(20)?,
    })
}

impl Store {
    pub fn upsert_visual_canvas(&self, c: &mut VisualCanvasRecord) -> Result<(), String> {
        let now = now_iso();
        if c.id.is_empty() {
            c.id = Uuid::new_v4().to_string();
        }
        if c.created_at.is_empty() {
            c.created_at = now.clone();
        }
        c.updated_at = now;
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT INTO visual_canvases (id, name, description, repo_root, domain, vague_prompt, signature_json, scope_json, created_at, updated_at)
             VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10)
             ON CONFLICT(id) DO UPDATE SET
               name=excluded.name,
               description=excluded.description,
               repo_root=excluded.repo_root,
               domain=excluded.domain,
               vague_prompt=excluded.vague_prompt,
               signature_json=excluded.signature_json,
               scope_json=excluded.scope_json,
               updated_at=excluded.updated_at",
            params![
                c.id,
                c.name,
                c.description,
                c.repo_root,
                c.domain,
                c.vague_prompt,
                ensure_json_str(&c.signature, "{}"),
                ensure_json_str(&c.scope, "{}"),
                c.created_at,
                c.updated_at,
            ],
        )
        .map_err(|e| format!("upsert visual_canvas: {e}"))?;
        Ok(())
    }

    pub fn list_visual_canvases(&self) -> Result<Vec<VisualCanvasRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare(
                "SELECT id, name, description, repo_root, domain, vague_prompt, signature_json, scope_json, created_at, updated_at
                 FROM visual_canvases ORDER BY updated_at DESC",
            )
            .map_err(|e| format!("prepare list_visual_canvases: {e}"))?;
        let rows = stmt
            .query_map([], scan_visual_canvas)
            .map_err(|e| format!("query list_visual_canvases: {e}"))?;
        Ok(rows.flatten().collect())
    }

    pub fn get_visual_canvas(&self, id: &str) -> Result<Option<VisualCanvasRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.query_row(
            "SELECT id, name, description, repo_root, domain, vague_prompt, signature_json, scope_json, created_at, updated_at
             FROM visual_canvases WHERE id = ?1",
            params![id],
            scan_visual_canvas,
        )
        .optional()
        .map_err(|e| format!("get_visual_canvas: {e}"))
    }

    pub fn delete_visual_canvas(&self, id: &str) -> Result<bool, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let n = conn
            .execute("DELETE FROM visual_canvases WHERE id = ?1", params![id])
            .map_err(|e| format!("delete_visual_canvas: {e}"))?;
        Ok(n > 0)
    }

    pub fn upsert_visual_node(&self, n: &mut VisualNodeRecord) -> Result<(), String> {
        let now = now_iso();
        if n.id.is_empty() {
            n.id = Uuid::new_v4().to_string();
        }
        if n.media_kind.is_empty() {
            n.media_kind = "image".to_string();
        }
        if n.status.is_empty() {
            n.status = "exploring".to_string();
        }
        if n.created_at.is_empty() {
            n.created_at = now.clone();
        }
        n.updated_at = now;
        let mut conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let tx = conn
            .transaction_with_behavior(TransactionBehavior::Immediate)
            .map_err(|e| format!("begin upsert_visual_node tx: {e}"))?;
        validate_visual_node_tx(&tx, n)?;
        tx.execute(
            "INSERT INTO visual_nodes (
                id, canvas_id, parent_id, label, media_kind, media_path, media_url, timestamp_sec,
                status, x, y, notes, delta_summary, wins_json, losses_json, improvements_json,
                pinned, signature_rev, git_checkpoint, created_at, updated_at
             ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18, ?19, ?20, ?21)
             ON CONFLICT(id) DO UPDATE SET
               parent_id=excluded.parent_id,
               label=excluded.label,
               media_kind=excluded.media_kind,
               media_path=excluded.media_path,
               media_url=excluded.media_url,
               timestamp_sec=excluded.timestamp_sec,
               status=excluded.status,
               x=excluded.x,
               y=excluded.y,
               notes=excluded.notes,
               delta_summary=excluded.delta_summary,
               wins_json=excluded.wins_json,
               losses_json=excluded.losses_json,
               improvements_json=excluded.improvements_json,
               pinned=excluded.pinned,
               signature_rev=excluded.signature_rev,
               git_checkpoint=excluded.git_checkpoint,
               updated_at=excluded.updated_at",
            params![
                n.id,
                n.canvas_id,
                n.parent_id,
                n.label,
                n.media_kind,
                n.media_path,
                n.media_url,
                n.timestamp_sec.map(i64::from),
                n.status,
                n.x,
                n.y,
                n.notes,
                n.delta_summary,
                serde_json::to_string(&n.wins).unwrap_or_else(|_| "[]".to_string()),
                serde_json::to_string(&n.losses).unwrap_or_else(|_| "[]".to_string()),
                serde_json::to_string(&n.improvements).unwrap_or_else(|_| "[]".to_string()),
                i64::from(n.pinned),
                n.signature_rev,
                n.git_checkpoint,
                n.created_at,
                n.updated_at,
            ],
        )
        .map_err(|e| format!("upsert visual_node: {e}"))?;
        tx.commit().map_err(|e| format!("commit upsert_visual_node: {e}"))?;
        Ok(())
    }

    pub fn list_visual_nodes(&self, canvas_id: &str) -> Result<Vec<VisualNodeRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare(
                "SELECT id, canvas_id, parent_id, label, media_kind, media_path, media_url, timestamp_sec,
                        status, x, y, notes, delta_summary, wins_json, losses_json, improvements_json,
                        pinned, signature_rev, git_checkpoint, created_at, updated_at
                 FROM visual_nodes WHERE canvas_id = ?1 ORDER BY created_at ASC",
            )
            .map_err(|e| format!("prepare list_visual_nodes: {e}"))?;
        let rows = stmt
            .query_map(params![canvas_id], scan_visual_node)
            .map_err(|e| format!("query list_visual_nodes: {e}"))?;
        Ok(rows.flatten().collect())
    }

    pub fn get_visual_node(&self, canvas_id: &str, node_id: &str) -> Result<Option<VisualNodeRecord>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.query_row(
            "SELECT id, canvas_id, parent_id, label, media_kind, media_path, media_url, timestamp_sec,
                    status, x, y, notes, delta_summary, wins_json, losses_json, improvements_json,
                    pinned, signature_rev, git_checkpoint, created_at, updated_at
             FROM visual_nodes WHERE canvas_id = ?1 AND id = ?2",
            params![canvas_id, node_id],
            scan_visual_node,
        )
        .optional()
        .map_err(|e| format!("get_visual_node: {e}"))
    }

    pub fn delete_visual_node(&self, canvas_id: &str, node_id: &str) -> Result<bool, String> {
        let mut conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let tx = conn
            .transaction_with_behavior(TransactionBehavior::Immediate)
            .map_err(|e| format!("begin delete_visual_node tx: {e}"))?;
        let parent_of_deleted: Option<String> = tx
            .query_row(
                "SELECT parent_id FROM visual_nodes WHERE canvas_id = ?1 AND id = ?2",
                params![canvas_id, node_id],
                |r| r.get(0),
            )
            .optional()
            .map_err(|e| format!("lookup deleted node parent: {e}"))?;
        let Some(reparent_to) = parent_of_deleted else {
            return Ok(false);
        };
        let _ = tx.execute(
            "UPDATE visual_nodes SET parent_id = ?1 WHERE canvas_id = ?2 AND parent_id = ?3",
            params![reparent_to, canvas_id, node_id],
        );
        let n = tx
            .execute(
                "DELETE FROM visual_nodes WHERE canvas_id = ?1 AND id = ?2",
                params![canvas_id, node_id],
            )
            .map_err(|e| format!("delete visual_node: {e}"))?;
        tx.commit().map_err(|e| format!("commit delete_visual_node: {e}"))?;
        Ok(n > 0)
    }

    pub fn record_git_checkpoint(
        &self,
        cp: &dmb_orchestrate::translator::GitCheckpointRecord,
        match_id: &str,
    ) -> Result<(), String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        conn.execute(
            "INSERT OR REPLACE INTO git_checkpoints
             (id, repo_root, ref_name, commit_sha, base_head, dirty_snapshot, label, match_id, created_at)
             VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)",
            params![
                cp.id,
                cp.repo_root,
                cp.ref_name,
                cp.commit_sha,
                cp.base_head,
                i64::from(cp.dirty_snapshot),
                cp.label,
                match_id,
                cp.created_at,
            ],
        )
        .map_err(|e| format!("record_git_checkpoint: {e}"))?;
        Ok(())
    }

    pub fn list_recorded_git_checkpoints(&self, limit: usize) -> Result<Vec<RecordedGitCheckpoint>, String> {
        let conn = self.conn.lock().map_err(|e| format!("db lock: {e}"))?;
        let mut stmt = conn
            .prepare(
                "SELECT id, repo_root, ref_name, commit_sha, base_head, dirty_snapshot, label, match_id, created_at
                 FROM git_checkpoints ORDER BY created_at DESC LIMIT ?1",
            )
            .map_err(|e| format!("prepare list_recorded_git_checkpoints: {e}"))?;
        let rows = stmt
            .query_map(params![limit as i64], |r| {
                Ok(RecordedGitCheckpoint {
                    id: r.get(0)?,
                    repo_root: r.get(1)?,
                    ref_name: r.get(2)?,
                    commit_sha: r.get(3)?,
                    base_head: r.get(4)?,
                    dirty_snapshot: r.get::<_, i64>(5)? != 0,
                    label: r.get(6)?,
                    match_id: r.get(7)?,
                    created_at: r.get(8)?,
                })
            })
            .map_err(|e| format!("query list_recorded_git_checkpoints: {e}"))?;
        Ok(rows.flatten().collect())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn store_crud_and_fts5_sanitization() {
        let st = Store::open(":memory:").unwrap();
        let mut run = RunRecord {
            id: "r1".into(),
            name: "foo/bar:baz".into(),
            inputs: json!({"prompt": "alpha-beta"}),
            start_time: "2026-12-01T10:00:00Z".into(),
            end_time: "2026-12-01T10:00:03Z".into(),
            ..Default::default()
        };
        st.upsert_run(&mut run).unwrap();
        assert_eq!(run.latency_ms, 3000);
        let hits = st
            .list_runs(RunFilter {
                query: "foo/bar:baz".into(),
                ..Default::default()
            })
            .unwrap();
        assert_eq!(hits.len(), 1);
        // Verify repeated updates replace FTS5 entry by rowid without duplicates or stale terms
        let mut patch = RunRecord {
            id: "r1".into(),
            outputs: json!({"result": "updated-needle"}),
            ..Default::default()
        };
        st.upsert_run(&mut patch).unwrap();
        let updated_hits = st
            .list_runs(RunFilter {
                query: "updated-needle".into(),
                ..Default::default()
            })
            .unwrap();
        assert_eq!(updated_hits.len(), 1);
        let mut patch2 = RunRecord {
            id: "r1".into(),
            outputs: json!({"result": "final-needle"}),
            ..Default::default()
        };
        st.upsert_run(&mut patch2).unwrap();
        assert_eq!(
            st.list_runs(RunFilter {
                query: "updated-needle".into(),
                ..Default::default()
            })
            .unwrap()
            .len(),
            0
        );
        assert_eq!(
            st.list_runs(RunFilter {
                query: "final-needle".into(),
                ..Default::default()
            })
            .unwrap()
            .len(),
            1
        );

        let mut t = ThreadRecord {
            harness: "direct".into(),
            ..Default::default()
        };
        st.create_thread(&mut t).unwrap();
        assert!(st.get_thread(&t.thread_id).unwrap().is_some());

        st.put_store_item("ns/a", "k1", &json!({"v": 42})).unwrap();
        assert_eq!(
            st.get_store_item("ns/a", "k1").unwrap(),
            Some(json!({"v": 42}))
        );
        let stats = st.stats().unwrap();
        assert_eq!(stats.total_runs, 1);
        assert_eq!(stats.total_threads, 1);
    }

    #[test]
    fn latest_checkpoint_meta_tracks_latest_without_loading_blobs() {
        let st = Store::open(":memory:").unwrap();
        let mut t = ThreadRecord {
            harness: "direct".into(),
            ..Default::default()
        };
        st.create_thread(&mut t).unwrap();
        assert_eq!(st.latest_checkpoint_meta(&t.thread_id).unwrap(), None);

        let mut cp1 = CheckpointRecord {
            checkpoint_id: "cp-1".into(),
            thread_id: t.thread_id.clone(),
            turn_index: 1,
            values: json!({"messages": [{"content": "turn 1"}]}),
            metadata: json!({"run_id": "r1"}),
            ..Default::default()
        };
        st.save_checkpoint(&mut cp1).unwrap();
        assert_eq!(
            st.latest_checkpoint_meta(&t.thread_id).unwrap(),
            Some(CheckpointMeta {
                checkpoint_id: "cp-1".into(),
                turn_index: 1,
            })
        );

        let mut cp2 = CheckpointRecord {
            checkpoint_id: "cp-2".into(),
            thread_id: t.thread_id.clone(),
            parent_checkpoint_id: "cp-1".into(),
            turn_index: 2,
            values: json!({"messages": [{"content": "turn 1"}, {"content": "turn 2"}]}),
            metadata: json!({"run_id": "r2"}),
            ..Default::default()
        };
        st.save_checkpoint(&mut cp2).unwrap();
        assert_eq!(
            st.latest_checkpoint_meta(&t.thread_id).unwrap(),
            Some(CheckpointMeta {
                checkpoint_id: "cp-2".into(),
                turn_index: 2,
            })
        );
    }
}
