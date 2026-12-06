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
use std::sync::Arc;
use std::time::Duration;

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
    let sim_dir = Path::new(&repo).join(".deepmodebot").join("sim");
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
        if p.is_dir() {
            continue;
        }
        let raw = std::fs::read(&p).unwrap_or_default();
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
    let ledger_path = Path::new(&repo)
        .join(".deepmodebot")
        .join("rules")
        .join("ledger.json");
    let ledger_str = ledger_path.to_string_lossy().to_string();
    let Ok(raw) = std::fs::read(&ledger_path) else {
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
    let sig = sig_header
        .trim()
        .strip_prefix("sha256=")
        .unwrap_or(sig_header.trim());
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
    Query(q): Query<HashMap<String, String>>,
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
    let dispatch_flag = q.get("dispatch").map(String::as_str) == Some("1");
    if !prompt.is_empty()
        && !webhook_secret.is_empty()
        && (dispatch_flag || prompt.to_lowercase().contains("@deepmodebot"))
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
}
