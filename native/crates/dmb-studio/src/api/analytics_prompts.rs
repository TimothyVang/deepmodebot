use crate::api::{json_resp, json_ser, resolve_contained_path, Server};
use crate::arena;
use crate::store::now_iso;
use axum::body::{to_bytes, Body};
use axum::extract::{Path as AxumPath, Query, State};
use axum::http::{Method, StatusCode};
use axum::response::Response;
use chrono::{DateTime, SecondsFormat, Utc};
use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};
use std::collections::{HashMap, HashSet};
use std::path::Path;
use std::sync::Arc;

pub async fn handle_arena_root(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    match method {
        Method::GET => json_resp(StatusCode::OK, json!({"matches": srv.arena.list()})),
        Method::POST => {
            let raw = match to_bytes(body, 4 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            let mut req: arena::RunRequest = match serde_json::from_slice(&raw) {
                Ok(r) => r,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            if !req.repo_root.is_empty() {
                match srv.resolve_repo_root(&req.repo_root) {
                    Ok(r) => req.repo_root = r,
                    Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
                }
            }
            match srv.arena.start_match(req) {
                Ok(m) => json_ser(StatusCode::ACCEPTED, &m),
                Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
            }
        }
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET or POST required"}),
        ),
    }
}

pub async fn handle_arena_get(
    State(srv): State<Arc<Server>>,
    AxumPath(match_id): AxumPath<String>,
) -> Response<Body> {
    match srv.arena.get(&match_id) {
        Some(m) => json_ser(StatusCode::OK, &m),
        None => json_resp(StatusCode::NOT_FOUND, json!({"error": "arena match not found"})),
    }
}

pub async fn handle_arena_merge(
    State(srv): State<Arc<Server>>,
    AxumPath(match_id): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    let raw = match to_bytes(body, 1 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    #[derive(Deserialize)]
    struct MergeReq {
        #[serde(default)]
        candidate_index: usize,
    }
    let req: MergeReq = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    match srv.arena.merge_winner(&match_id, req.candidate_index).await {
        Ok(msg) => json_resp(StatusCode::OK, json!({"ok": true, "message": msg})),
        Err(e) => json_resp(StatusCode::CONFLICT, json!({"error": e})),
    }
}

#[derive(Serialize)]
struct PerfRow {
    model_key: String,
    samples: f64,
    output_tokens: f64,
    gen_ms: f64,
    tok_per_sec: f64,
    avg_ttft_ms: f64,
}

#[derive(Serialize)]
struct QuotaRow {
    provider: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    email: String,
    label: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    window_label: String,
    used_fraction: f64,
    #[serde(skip_serializing_if = "String::is_empty")]
    status: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    resets_at: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    recorded_at: String,
}

fn ts_to_iso(ts: i64) -> String {
    if ts > 1_000_000_000_000 {
        DateTime::from_timestamp_millis(ts)
            .map(|dt| dt.to_rfc3339_opts(SecondsFormat::Secs, true))
            .unwrap_or_default()
    } else if ts > 0 {
        DateTime::from_timestamp(ts, 0)
            .map(|dt| dt.to_rfc3339_opts(SecondsFormat::Secs, true))
            .unwrap_or_default()
    } else {
        String::new()
    }
}

pub async fn handle_studio_analytics(State(srv): State<Arc<Server>>) -> Response<Body> {
    let mut perf: Vec<PerfRow> = Vec::new();
    let mut quotas: Vec<QuotaRow> = Vec::new();

    if !srv.providers.omp_db_path.is_empty() {
        if let Ok(conn) = dmb_core::db::open_sqlite_readonly(Path::new(&srv.providers.omp_db_path))
        {
            if let Ok(mut stmt) = conn.prepare(
                "SELECT model_key, samples, output_tokens, gen_ms, ttft_samples, ttft_ms
                 FROM model_perf WHERE samples > 0 ORDER BY output_tokens DESC LIMIT 40",
            ) {
                if let Ok(rows) = stmt.query_map([], |r| {
                    Ok((
                        r.get::<_, String>(0)?,
                        r.get::<_, f64>(1)?,
                        r.get::<_, f64>(2)?,
                        r.get::<_, f64>(3)?,
                        r.get::<_, f64>(4)?,
                        r.get::<_, f64>(5)?,
                    ))
                }) {
                    for (model_key, samples, output_tokens, gen_ms, ttft_samples, ttft_ms) in
                        rows.flatten()
                    {
                        let tok_per_sec = if gen_ms > 0.0 {
                            (output_tokens / gen_ms) * 1000.0
                        } else {
                            0.0
                        };
                        let avg_ttft_ms = if ttft_samples > 0.0 {
                            ttft_ms / ttft_samples
                        } else {
                            0.0
                        };
                        perf.push(PerfRow {
                            model_key,
                            samples,
                            output_tokens,
                            gen_ms,
                            tok_per_sec,
                            avg_ttft_ms,
                        });
                    }
                }
            }
            if let Ok(mut stmt) = conn.prepare(
                "SELECT provider, COALESCE(email,''), label, COALESCE(window_label,''), COALESCE(used_fraction,0), COALESCE(status,''), COALESCE(resets_at,0), recorded_at
                 FROM usage_history
                 WHERE id IN (SELECT MAX(id) FROM usage_history GROUP BY provider, account_key, limit_id)
                 ORDER BY recorded_at DESC LIMIT 40",
            ) {
                if let Ok(rows) = stmt.query_map([], |r| {
                    Ok((
                        r.get::<_, String>(0)?,
                        r.get::<_, String>(1)?,
                        r.get::<_, String>(2)?,
                        r.get::<_, String>(3)?,
                        r.get::<_, f64>(4)?,
                        r.get::<_, String>(5)?,
                        r.get::<_, i64>(6)?,
                        r.get::<_, i64>(7)?,
                    ))
                }) {
                    for (provider, email, label, window_label, used_fraction, status, resets_at, rec_at) in
                        rows.flatten()
                    {
                        quotas.push(QuotaRow {
                            provider,
                            email,
                            label,
                            window_label,
                            used_fraction,
                            status,
                            resets_at: ts_to_iso(resets_at),
                            recorded_at: ts_to_iso(rec_at),
                        });
                    }
                }
            }
        }
    }

    json_resp(
        StatusCode::OK,
        json!({
            "omp_db_connected": !srv.providers.omp_db_path.is_empty(),
            "model_perf": perf,
            "quota_windows": quotas
        }),
    )
}

#[derive(Serialize)]
struct PromptFileEntry {
    path: String,
    sha256: String,
    size_bytes: usize,
    preview: String,
    updated_at: String,
}

fn is_allowed_prompt_ext(p: &str) -> bool {
    let ext = Path::new(p)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| format!(".{}", s.to_lowercase()))
        .unwrap_or_default();
    matches!(
        ext.as_str(),
        ".md" | ".txt" | ".xml" | ".yml" | ".yaml" | ".json"
    )
}

pub async fn handle_studio_prompts(
    State(srv): State<Arc<Server>>,
    method: Method,
    Query(q): Query<HashMap<String, String>>,
    body: Body,
) -> Response<Body> {
    let repo = match srv.resolve_repo_root(q.get("repo").map(String::as_str).unwrap_or("")) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };

    if method == Method::POST {
        let raw = match to_bytes(body, 2 << 20).await {
            Ok(b) => b,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        };
        #[derive(Deserialize)]
        struct SnapReq {
            #[serde(default)]
            path: String,
            #[serde(default)]
            note: String,
        }
        let req: SnapReq = match serde_json::from_slice::<SnapReq>(&raw) {
            Ok(r) if !r.path.is_empty() => r,
            _ => return json_resp(StatusCode::BAD_REQUEST, json!({"error": "path required"})),
        };
        if !is_allowed_prompt_ext(&req.path) {
            return json_resp(
                StatusCode::FORBIDDEN,
                json!({"error": "only prompt/instruction files (.md/.txt/.xml/.yml/.yaml/.json) may be snapshotted"}),
            );
        }
        let full = match resolve_contained_path(&repo, &req.path) {
            Ok(p) => p,
            Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
        };
        let meta = match std::fs::metadata(&full) {
            Ok(m) if m.is_file() => m,
            _ => return json_resp(StatusCode::NOT_FOUND, json!({"error": "prompt file not found"})),
        };
        if meta.len() > (1 << 20) {
            return json_resp(
                StatusCode::PAYLOAD_TOO_LARGE,
                json!({"error": "prompt file exceeds 1 MiB snapshot limit"}),
            );
        }
        let content_bytes = match crate::config::read_file_capped(&full, 1 << 20) {
            Ok(b) => b,
            Err(e) if e.contains("limit") => {
                return json_resp(StatusCode::PAYLOAD_TOO_LARGE, json!({"error": e}));
            }
            Err(e) => return json_resp(StatusCode::NOT_FOUND, json!({"error": e})),
        };
        let hash = dmb_core::crypto::sha256_hex(&content_bytes)[..16].to_string();
        let snap = json!({
            "path": req.path,
            "sha256": hash,
            "note": req.note,
            "content": String::from_utf8_lossy(&content_bytes),
            "created_at": now_iso()
        });
        let _ = srv
            .store
            .put_store_item("prompt_snapshots", &format!("{}@{hash}", req.path), &snap);
        return json_resp(
            StatusCode::OK,
            json!({"ok": true, "path": req.path, "sha256": hash}),
        );
    }

    const MAX_PROMPT_FILE_BYTES: usize = 1 << 20;
    let mut candidates = vec![
        "AGENTS.md".to_string(),
        "CLAUDE.md".to_string(),
        "instructions.md".to_string(),
    ];
    if !repo.is_empty() {
        let repo_p = Path::new(&repo);
        let repo_real = dmb_core::paths::real_path(repo_p);
        // plugins/*/skills/*/SKILL.md
        if let Ok(plugins_dir) =
            crate::config::resolve_contained_fs_path(repo_p, Path::new("plugins"))
        {
            if let Ok(plugins) = std::fs::read_dir(&plugins_dir) {
                for p_ent in plugins.flatten() {
                    let Ok(skills_dir) = crate::config::resolve_contained_fs_path(
                        repo_p,
                        &p_ent.path().join("skills"),
                    ) else {
                        continue;
                    };
                    if let Ok(skills) = std::fs::read_dir(&skills_dir) {
                        for s_ent in skills.flatten() {
                            let f = s_ent.path().join("SKILL.md");
                            let Ok(resolved) =
                                crate::config::resolve_contained_fs_path(repo_p, &f)
                            else {
                                continue;
                            };
                            if resolved.is_file() {
                                if let Ok(rel) = f.strip_prefix(&repo_real).or_else(|_| f.strip_prefix(repo_p)) {
                                    candidates.push(rel.to_string_lossy().replace('\\', "/"));
                                }
                            }
                        }
                    }
                }
            }
        }
        // integrations/*/instructions.md
        if let Ok(ints_dir) =
            crate::config::resolve_contained_fs_path(repo_p, Path::new("integrations"))
        {
            if let Ok(ints) = std::fs::read_dir(&ints_dir) {
                for ent in ints.flatten() {
                    let f = ent.path().join("instructions.md");
                    let Ok(resolved) = crate::config::resolve_contained_fs_path(repo_p, &f) else {
                        continue;
                    };
                    if resolved.is_file() {
                        if let Ok(rel) = f.strip_prefix(&repo_real).or_else(|_| f.strip_prefix(repo_p)) {
                            candidates.push(rel.to_string_lossy().replace('\\', "/"));
                        }
                    }
                }
            }
        }
        // .agents/skills/*/SKILL.md
        if let Ok(skills_dir) =
            crate::config::resolve_contained_fs_path(repo_p, Path::new(".agents/skills"))
        {
            if let Ok(skills) = std::fs::read_dir(&skills_dir) {
                for ent in skills.flatten() {
                    let f = ent.path().join("SKILL.md");
                    let Ok(resolved) = crate::config::resolve_contained_fs_path(repo_p, &f) else {
                        continue;
                    };
                    if resolved.is_file() {
                        if let Ok(rel) = f.strip_prefix(&repo_real).or_else(|_| f.strip_prefix(repo_p)) {
                            candidates.push(rel.to_string_lossy().replace('\\', "/"));
                        }
                    }
                }
            }
        }
    }

    let mut seen = HashSet::new();
    let mut entries = Vec::new();
    let repo_p = Path::new(&repo);
    for rel in candidates {
        if repo.is_empty() || !seen.insert(rel.clone()) {
            continue;
        }
        let Ok(full) = crate::config::resolve_contained_fs_path(repo_p, Path::new(&rel)) else {
            continue;
        };
        let Ok(meta) = std::fs::metadata(&full) else {
            continue;
        };
        if !meta.is_file() || meta.len() > MAX_PROMPT_FILE_BYTES as u64 {
            continue;
        }
        let Ok(raw) = crate::config::read_file_capped(&full, MAX_PROMPT_FILE_BYTES) else {
            continue;
        };
        let hash = dmb_core::crypto::sha256_hex(&raw)[..16].to_string();
        let text = String::from_utf8_lossy(&raw).to_string();
        let preview = if text.len() > 400 {
            let mut cut = 400;
            while cut > 0 && !text.is_char_boundary(cut) {
                cut -= 1;
            }
            format!("{}\n...", &text[..cut])
        } else {
            text
        };
        let updated_at = meta
            .modified()
            .ok()
            .map(|t| {
                let dt: DateTime<Utc> = t.into();
                dt.to_rfc3339_opts(SecondsFormat::Secs, true)
            })
            .unwrap_or_default();
        entries.push(PromptFileEntry {
            path: rel,
            sha256: hash,
            size_bytes: raw.len(),
            preview,
            updated_at,
        });
    }
    json_resp(StatusCode::OK, json!({"repo": repo, "prompts": entries}))
}

pub async fn handle_studio_rules_decide(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    if method != Method::POST {
        return json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "POST required"}),
        );
    }
    let raw = match to_bytes(body, 2 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    #[derive(Deserialize)]
    struct DecideReq {
        #[serde(default)]
        repo: String,
        #[serde(default)]
        rule_id: String,
        #[serde(default)]
        decision: String,
        #[serde(default)]
        note: String,
    }
    let req: DecideReq = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(_) => {
            return json_resp(
                StatusCode::BAD_REQUEST,
                json!({"error": "valid rule_id and decision required"}),
            )
        }
    };
    if req.rule_id.trim().is_empty()
        || req.rule_id.contains("..")
        || req.rule_id.contains('\n')
        || req.rule_id.contains('\r')
        || req.rule_id.contains('\0')
    {
        return json_resp(
            StatusCode::BAD_REQUEST,
            json!({"error": "valid rule_id and decision required"}),
        );
    }
    if req.decision != "approved" && req.decision != "rejected" {
        return json_resp(
            StatusCode::BAD_REQUEST,
            json!({"error": "decision must be approved or rejected"}),
        );
    }
    let repo = match srv.resolve_repo_root(&req.repo) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    const MAX_LEDGER_BYTES: usize = 1 << 20;
    let repo_p = Path::new(&repo);
    let ledger_rel = Path::new(".deepmodebot").join("rules").join("ledger.json");
    let ledger_path = match crate::config::resolve_contained_fs_path(repo_p, &ledger_rel) {
        Ok(p) => p,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    let mut doc: Value = if std::fs::symlink_metadata(&ledger_path).is_ok() {
        match crate::config::read_file_capped(&ledger_path, MAX_LEDGER_BYTES) {
            Ok(b) => serde_json::from_slice(&b)
                .unwrap_or_else(|_| json!({"schema_version": 1, "entries": {}, "history": []})),
            Err(e) if e.contains("limit") => {
                return json_resp(StatusCode::PAYLOAD_TOO_LARGE, json!({"error": e}));
            }
            Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
        }
    } else {
        json!({"schema_version": 1, "entries": {}, "history": []})
    };

    if !doc.is_object() {
        doc = json!({"schema_version": 1, "entries": {}, "history": []});
    }
    let obj = doc.as_object_mut().expect("checked invariant");
    if !obj.get("entries").map(|v| v.is_object()).unwrap_or(false) {
        obj.insert("entries".to_string(), json!({}));
    }
    let entries = obj
        .get_mut("entries")
        .expect("checked invariant")
        .as_object_mut()
        .expect("checked invariant");
    let mut entry = entries
        .get(&req.rule_id)
        .and_then(|v| v.as_object())
        .cloned()
        .unwrap_or_else(|| {
            let mut m = Map::new();
            m.insert("id".to_string(), json!(req.rule_id));
            m
        });
    entry.insert("status".to_string(), json!(req.decision));
    entry.insert("decided_at".to_string(), json!(now_iso()));
    entry.insert("decided_via".to_string(), json!("deepmode-studio"));
    if !req.note.is_empty() {
        entry.insert("note".to_string(), json!(req.note));
    }
    entries.insert(req.rule_id.clone(), Value::Object(entry));

    if let Some(parent) = ledger_path.parent() {
        if let Err(e) = std::fs::create_dir_all(parent) {
            return json_resp(
                StatusCode::INTERNAL_SERVER_ERROR,
                json!({"error": e.to_string()}),
            );
        }
    }
    let write_path = match crate::config::resolve_contained_fs_path(repo_p, &ledger_rel) {
        Ok(p) => p,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    if let Ok(meta) = std::fs::metadata(&write_path) {
        if !meta.is_file() {
            return json_resp(
                StatusCode::FORBIDDEN,
                json!({"error": "ledger path is not a regular file"}),
            );
        }
    }
    let mut out = serde_json::to_vec_pretty(&doc).unwrap_or_default();
    out.push(b'\n');
    if let Err(e) = std::fs::write(&write_path, &out) {
        return json_resp(
            StatusCode::INTERNAL_SERVER_ERROR,
            json!({"error": e.to_string()}),
        );
    }
    json_resp(
        StatusCode::OK,
        json!({"ok": true, "rule_id": req.rule_id, "decision": req.decision}),
    )
}

pub async fn handle_studio_mcp_servers(State(srv): State<Arc<Server>>) -> Response<Body> {
    json_resp(
        StatusCode::OK,
        json!({"servers": srv.mcp_bridge.list_servers()}),
    )
}

pub async fn handle_studio_mcp_tools(
    State(srv): State<Arc<Server>>,
    Query(q): Query<HashMap<String, String>>,
) -> Response<Body> {
    let srv_name = q.get("server").cloned().unwrap_or_default();
    if srv_name.is_empty() {
        return json_resp(
            StatusCode::BAD_REQUEST,
            json!({"error": "server query param required"}),
        );
    }
    match srv.mcp_bridge.list_server_tools(&srv_name).await {
        Ok(tools) => json_resp(StatusCode::OK, json!({"server": srv_name, "tools": tools})),
        Err(e) => json_resp(StatusCode::BAD_GATEWAY, json!({"error": e})),
    }
}

pub async fn handle_studio_mcp_call(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    if method != Method::POST {
        return json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "POST required"}),
        );
    }
    let raw = match to_bytes(body, 4 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    #[derive(Deserialize)]
    struct CallReq {
        #[serde(default)]
        server: String,
        #[serde(default)]
        tool: String,
        #[serde(default)]
        arguments: Map<String, Value>,
    }
    let req: CallReq = match serde_json::from_slice::<CallReq>(&raw) {
        Ok(r) if !r.server.is_empty() && !r.tool.is_empty() => r,
        _ => {
            return json_resp(
                StatusCode::BAD_REQUEST,
                json!({"error": "server and tool required"}),
            )
        }
    };
    match srv
        .mcp_bridge
        .call_tool(&req.server, &req.tool, req.arguments)
        .await
    {
        Ok(out) => json_resp(StatusCode::OK, json!({"ok": true, "output": out})),
        Err(e) => json_resp(StatusCode::BAD_GATEWAY, json!({"error": e})),
    }
}
