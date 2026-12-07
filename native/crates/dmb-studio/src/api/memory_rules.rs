use crate::api::{json_resp, Server};
use crate::orchestrator::RunInput;
use crate::store::{now_iso, RunRecord};
use axum::body::{to_bytes, Body};
use axum::extract::{Path as AxumPath, Query, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::Response;
use rusqlite::params;
use serde::Deserialize;
use serde_json::{json, Value};
use std::collections::HashMap;
use std::path::Path;
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

const MAX_STUDIO_FILE_BYTES: usize = 1 << 20;
const WEBHOOK_REPLAY_TTL: Duration = Duration::from_secs(600);
const WEBHOOK_REPLAY_MAX_ENTRIES: usize = 4096;

pub struct WebhookReplayCache {
    seen: Mutex<HashMap<String, Instant>>,
    ttl: Duration,
    max_entries: usize,
}

impl Default for WebhookReplayCache {
    fn default() -> Self {
        Self::new()
    }
}

impl WebhookReplayCache {
    pub fn new() -> Self {
        Self::with_limits(WEBHOOK_REPLAY_TTL, WEBHOOK_REPLAY_MAX_ENTRIES)
    }

    pub fn with_limits(ttl: Duration, max_entries: usize) -> Self {
        Self {
            seen: Mutex::new(HashMap::new()),
            ttl,
            max_entries: max_entries.max(2),
        }
    }

    pub fn check_and_record(&self, source: &str, delivery_id: &str, body_sha256: &str) -> bool {
        self.check_and_record_at(source, delivery_id, body_sha256, Instant::now())
    }

    fn check_and_record_at(
        &self,
        source: &str,
        delivery_id: &str,
        body_sha256: &str,
        now: Instant,
    ) -> bool {
        let mut map = self.seen.lock().unwrap_or_else(|e| e.into_inner());
        map.retain(|_, ts| now.saturating_duration_since(*ts) < self.ttl);

        let body_key = format!("body:{source}:{body_sha256}");
        let id_key = if delivery_id.is_empty() {
            None
        } else {
            Some(format!("id:{source}:{delivery_id}"))
        };
        if map.contains_key(&body_key)
            || id_key.as_ref().is_some_and(|k| map.contains_key(k))
        {
            return false;
        }
        let needed = if id_key.is_some() { 2 } else { 1 };
        while map.len().saturating_add(needed) > self.max_entries {
            let oldest = map
                .iter()
                .min_by_key(|(_, ts)| *ts)
                .map(|(k, _)| k.clone());
            if let Some(k) = oldest {
                map.remove(&k);
            } else {
                break;
            }
        }
        map.insert(body_key, now);
        if let Some(k) = id_key {
            map.insert(k, now);
        }
        true
    }
}

pub async fn handle_studio_memory(
    State(srv): State<Arc<Server>>,
    Query(q): Query<HashMap<String, String>>,
) -> Response<Body> {
    let repo = match srv.resolve_repo_root(q.get("repo").map(String::as_str).unwrap_or("")) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    let search = q.get("q").map(|s| s.trim()).unwrap_or("");
    let db_path = Path::new(&repo).join(".scratch").join("deepmode-memory.db");
    let db_path_str = db_path.to_string_lossy().to_string();
    if !db_path.is_file() {
        return json_resp(
            StatusCode::OK,
            json!({"exists": false, "db_path": db_path_str, "records": [], "audits": []}),
        );
    }
    let conn = match dmb_core::db::open_sqlite_readonly(&db_path) {
        Ok(c) => c,
        Err(e) => {
            return json_resp(
                StatusCode::INTERNAL_SERVER_ERROR,
                json!({"error": e.to_string()}),
            )
        }
    };

    let mut records = Vec::new();
    let map_rec = |row: &rusqlite::Row<'_>| -> rusqlite::Result<Value> {
        Ok(json!({
            "id": row.get::<_, i64>(0)?,
            "key": row.get::<_, String>(1)?,
            "kind": row.get::<_, String>(2)?,
            "content": row.get::<_, String>(3)?,
            "priority": row.get::<_, i64>(4)?,
            "tags": row.get::<_, String>(5)?,
            "source": row.get::<_, String>(6)?,
            "updated_at": row.get::<_, String>(7)?,
        }))
    };

    if search.is_empty() {
        if let Ok(mut stmt) = conn.prepare(
            "SELECT id, key, kind, content, priority, COALESCE(tags,''), COALESCE(source,''), updated_at FROM memories ORDER BY updated_at DESC LIMIT 80",
        ) {
            if let Ok(rows) = stmt.query_map([], map_rec) {
                records.extend(rows.flatten());
            }
        }
    } else {
        let pat = format!("%{search}%");
        if let Ok(mut stmt) = conn.prepare(
            "SELECT id, key, kind, content, priority, COALESCE(tags,''), COALESCE(source,''), updated_at FROM memories WHERE content LIKE ?1 OR key LIKE ?2 OR tags LIKE ?3 ORDER BY updated_at DESC LIMIT 80",
        ) {
            if let Ok(rows) = stmt.query_map(params![pat, pat, pat], map_rec) {
                records.extend(rows.flatten());
            }
        }
    }

    let mut audits = Vec::new();
    if let Ok(mut stmt) = conn.prepare(
        "SELECT key, categories, created_at FROM memory_audit ORDER BY created_at DESC LIMIT 40",
    ) {
        if let Ok(rows) = stmt.query_map([], |row| {
            Ok(json!({
                "key": row.get::<_, String>(0)?,
                "categories": row.get::<_, String>(1)?,
                "created_at": row.get::<_, String>(2)?,
            }))
        }) {
            audits.extend(rows.flatten());
        }
    }

    json_resp(
        StatusCode::OK,
        json!({
            "exists": true,
            "db_path": db_path_str,
            "records": records,
            "audits": audits
        }),
    )
}

pub async fn handle_studio_sim(
    State(srv): State<Arc<Server>>,
    Query(q): Query<HashMap<String, String>>,
) -> Response<Body> {
    let repo = match srv.resolve_repo_root(q.get("repo").map(String::as_str).unwrap_or("")) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    let repo_p = Path::new(&repo);
    let sim_dir = match crate::config::resolve_contained_fs_path(
        repo_p,
        Path::new(".deepmodebot/sim"),
    ) {
        Ok(d) => d,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    let sim_dir_str = sim_dir.to_string_lossy().to_string();
    let Ok(entries) = std::fs::read_dir(&sim_dir) else {
        return json_resp(
            StatusCode::OK,
            json!({"exists": false, "dir": sim_dir_str, "files": []}),
        );
    };
    let mut files = Vec::new();
    for ent in entries.flatten() {
        let p = ent.path();
        let Ok(resolved) = crate::config::resolve_contained_fs_path(repo_p, &p) else {
            continue;
        };
        let Ok(meta) = std::fs::metadata(&resolved) else {
            continue;
        };
        if !meta.is_file() || meta.len() > MAX_STUDIO_FILE_BYTES as u64 {
            continue;
        }
        let Ok(raw) = crate::config::read_file_capped(&resolved, MAX_STUDIO_FILE_BYTES) else {
            continue;
        };
        let parsed: Value = serde_json::from_slice(&raw)
            .unwrap_or_else(|_| Value::String(String::from_utf8_lossy(&raw).to_string()));
        files.push(json!({
            "name": ent.file_name().to_string_lossy().to_string(),
            "content": parsed
        }));
    }
    json_resp(
        StatusCode::OK,
        json!({"exists": true, "dir": sim_dir_str, "files": files}),
    )
}

pub async fn handle_studio_rules(
    State(srv): State<Arc<Server>>,
    Query(q): Query<HashMap<String, String>>,
) -> Response<Body> {
    let repo = match srv.resolve_repo_root(q.get("repo").map(String::as_str).unwrap_or("")) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    let repo_p = Path::new(&repo);
    let ledger_path = match crate::config::resolve_contained_fs_path(
        repo_p,
        Path::new(".deepmodebot/rules/ledger.json"),
    ) {
        Ok(p) => p,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    let ledger_str = ledger_path.to_string_lossy().to_string();
    let Ok(raw) = crate::config::read_file_capped(&ledger_path, MAX_STUDIO_FILE_BYTES) else {
        return json_resp(
            StatusCode::OK,
            json!({"exists": false, "path": ledger_str, "ledger": null}),
        );
    };
    let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
    json_resp(
        StatusCode::OK,
        json!({"exists": true, "path": ledger_str, "ledger": parsed}),
    )
}

pub async fn handle_thread_steer(
    State(srv): State<Arc<Server>>,
    AxumPath(tid): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    let raw = match to_bytes(body, 2 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    #[derive(Default, Deserialize)]
    struct SteerReq {
        #[serde(default)]
        action: String,
        #[serde(default)]
        run_id: String,
        #[serde(default)]
        message: String,
        #[serde(default)]
        harness: String,
        #[serde(default)]
        model: String,
    }
    let req: SteerReq = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let cancelled = if !req.run_id.is_empty() {
        srv.orchestrator.cancel_run(&req.run_id)
    } else {
        false
    };
    if req.action == "cancel" {
        return json_resp(
            StatusCode::OK,
            json!({"cancelled": cancelled, "thread_id": tid}),
        );
    }
    if !req.message.trim().is_empty() {
        let orch = srv.orchestrator.clone();
        let tid_bg = tid.clone();
        tokio::spawn(async move {
            let _ = tokio::time::timeout(
                Duration::from_secs(30 * 60),
                orch.execute_run(
                    &tid_bg,
                    RunInput {
                        prompt: format!("[Live Steering Override] {}", req.message),
                        harness: req.harness,
                        model: req.model,
                        ..Default::default()
                    },
                ),
            )
            .await;
        });
    }
    json_resp(
        StatusCode::ACCEPTED,
        json!({"steered": true, "cancelled": cancelled, "thread_id": tid}),
    )
}

pub fn verify_webhook_signature(secret: &str, body: &[u8], sig_header: &str) -> bool {
    if secret.is_empty() {
        return false;
    }
    let Some(sig) = sig_header.trim().strip_prefix("sha256=") else {
        return false;
    };
    let Ok(got_bytes) = hex::decode(sig) else {
        return false;
    };
    let expected = dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), body);
    let Ok(expected_bytes) = hex::decode(&expected) else {
        return false;
    };
    dmb_core::crypto::constant_time_eq(&got_bytes, &expected_bytes)
}

pub async fn handle_channel_webhook(
    State(srv): State<Arc<Server>>,
    AxumPath(source): AxumPath<String>,
    headers: HeaderMap,
    body: Body,
) -> Response<Body> {
    let webhook_secret = std::env::var("DMB_WEBHOOK_SECRET")
        .unwrap_or_default()
        .trim()
        .to_string();
    if webhook_secret.is_empty() {
        return json_resp(
            StatusCode::SERVICE_UNAVAILABLE,
            json!({"error": "webhook endpoint disabled: DMB_WEBHOOK_SECRET is not configured"}),
        );
    }
    let raw = match to_bytes(body, 4 << 20).await {
        Ok(b) => b,
        Err(_) => {
            return json_resp(
                StatusCode::PAYLOAD_TOO_LARGE,
                json!({"error": "webhook payload too large"}),
            );
        }
    };
    let sig_hdr = headers
        .get("x-hub-signature-256")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("");
    if !verify_webhook_signature(&webhook_secret, &raw, sig_hdr) {
        return json_resp(
            StatusCode::UNAUTHORIZED,
            json!({"error": "invalid webhook signature"}),
        );
    }
    let delivery_id = headers
        .get("x-github-delivery")
        .or_else(|| headers.get("x-delivery-id"))
        .or_else(|| headers.get("x-webhook-id"))
        .and_then(|v| v.to_str().ok())
        .map(str::trim)
        .unwrap_or("");
    let body_hash = dmb_core::crypto::sha256_hex(&raw);
    if !srv
        .webhook_replay
        .check_and_record(&source, delivery_id, &body_hash)
    {
        return json_resp(
            StatusCode::CONFLICT,
            json!({"error": "duplicate or replayed webhook"}),
        );
    }
    let obj: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
    if let Some(ch) = obj.get("challenge").and_then(|v| v.as_str()) {
        if !ch.is_empty() {
            return json_resp(StatusCode::OK, json!({"challenge": ch}));
        }
    }
    let prompt = extract_channel_prompt(&obj);
    let now = now_iso();
    let mut rec = RunRecord {
        session_name: "webhooks".to_string(),
        name: format!("webhook:{source}"),
        run_type: "chain".to_string(),
        status: "success".to_string(),
        harness: "webhook".to_string(),
        start_time: now.clone(),
        end_time: now,
        inputs: obj,
        tags: vec!["webhook".to_string(), source.clone()],
        ..Default::default()
    };
    let _ = srv.store.upsert_run(&mut rec);

    let mut triggered_thread = String::new();
    if !prompt.is_empty()
        && !webhook_secret.is_empty()
        && prompt.to_lowercase().contains("@deepmodebot")
    {
        let (def_harness, repo_root) = {
            let cfg = srv.cfg.read().unwrap_or_else(|e| e.into_inner());
            (cfg.default_harness.clone(), cfg.repo_root.clone())
        };
        if let Ok(t) = srv
            .orchestrator
            .create_thread(
                "deepmode-worker",
                &def_harness,
                "",
                &repo_root,
                "worktree",
                json!({"source": "webhook"}),
            )
            .await
        {
            triggered_thread = t.thread_id.clone();
            let orch = srv.orchestrator.clone();
            tokio::spawn(async move {
                let _ = tokio::time::timeout(
                    Duration::from_secs(30 * 60),
                    orch.execute_run(
                        &t.thread_id,
                        RunInput {
                            prompt,
                            ..Default::default()
                        },
                    ),
                )
                .await;
            });
        }
    }
    json_resp(
        StatusCode::ACCEPTED,
        json!({"accepted": true, "source": source, "thread_id": triggered_thread}),
    )
}

fn extract_channel_prompt(obj: &Value) -> String {
    if let Some(p) = obj.get("prompt").and_then(|v| v.as_str()) {
        if !p.is_empty() {
            return p.to_string();
        }
    }
    if let Some(b) = obj.pointer("/comment/body").and_then(|v| v.as_str()) {
        return b.to_string();
    }
    if let Some(txt) = obj.pointer("/event/text").and_then(|v| v.as_str()) {
        return txt.to_string();
    }
    String::new()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn hmac_webhook_verification() {
        let secret = "whsec_test_123";
        let payload = br#"{"comment":{"body":"@deepmodebot run"}}"#;
        let sig = format!(
            "sha256={}",
            dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), payload)
        );
        assert!(verify_webhook_signature(secret, payload, &sig));
        assert!(!verify_webhook_signature(secret, payload, "sha256=deadbeef"));
        assert!(!verify_webhook_signature("", payload, ""));
        assert!(!verify_webhook_signature("", payload, &sig));
    }

    #[test]
    fn webhook_signature_requires_strict_sha256_prefix() {
        let secret = "whsec_test_123";
        let payload = br#"{"comment":{"body":"hello"}}"#;
        let raw_hex = dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), payload);
        assert!(!verify_webhook_signature(secret, payload, &raw_hex));
        assert!(!verify_webhook_signature(secret, payload, &format!("sha1={raw_hex}")));
        assert!(verify_webhook_signature(secret, payload, &format!("sha256={raw_hex}")));
    }

    #[test]
    fn webhook_replay_cache_dedups_expires_and_bounds_size() {
        let cache = WebhookReplayCache::with_limits(Duration::from_secs(60), 4);
        let t0 = Instant::now();
        assert!(cache.check_and_record_at("github", "del-1", "hash-a", t0));
        // Same body with different delivery id is still rejected as replay
        assert!(!cache.check_and_record_at("github", "del-2", "hash-a", t0));
        // Same delivery id with different body is also rejected
        assert!(!cache.check_and_record_at("github", "del-1", "hash-b", t0));
        // After TTL expires, allowed again
        let t1 = t0 + Duration::from_secs(61);
        assert!(cache.check_and_record_at("github", "del-1", "hash-a", t1));
        // Bounded eviction prevents unbounded growth
        assert!(cache.check_and_record_at("github", "del-3", "hash-c", t1 + Duration::from_secs(1)));
        assert!(cache.check_and_record_at("github", "del-4", "hash-d", t1 + Duration::from_secs(2)));
        assert!(cache.seen.lock().unwrap().len() <= 4);
    }
}
