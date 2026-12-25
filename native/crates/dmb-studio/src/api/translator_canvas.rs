use crate::api::{json_resp, json_ser, Server};
use crate::store::{RunFilter, VisualCanvasRecord, VisualNodeRecord};
use axum::body::{to_bytes, Body};
use axum::extract::{Path as AxumPath, State};
use axum::http::{HeaderMap, Method, StatusCode};
use axum::response::Response;
use base64::Engine as _;
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{inside, real_path};
use dmb_orchestrate::translator::{
    assess_context_rot, build_fresh_handoff_packet, create_pre_parallel_git_checkpoint,
    list_git_checkpoints, rollback_git_checkpoint, translate_prompt, ContextRotInput,
    PinnedVisualRef, SpecSignature, TranslateRequest,
};
use dmb_state::scope_contract::{
    clear_scope_contract, load_scope_contract, save_scope_contract, ScopeContract,
};
use serde::Deserialize;
use serde_json::{json, Value};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::Arc;

const MAX_MEDIA_UPLOAD_BYTES: usize = 32 * 1024 * 1024;
const ALLOWED_MEDIA_EXTS: &[&str] = &["png", "jpg", "jpeg", "webp", "gif", "mp4", "webm", "mov"];

fn configured_repo_root(srv: &Server) -> String {
    srv.cfg
        .read()
        .unwrap_or_else(|e| e.into_inner())
        .repo_root
        .trim()
        .to_string()
}

fn sanitize_slug(raw: &str) -> String {
    raw.chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '-' || *c == '_' || *c == '.')
        .collect()
}

fn media_mime_for_ext(ext: &str) -> Option<&'static str> {
    match ext.to_ascii_lowercase().as_str() {
        "png" => Some("image/png"),
        "jpg" | "jpeg" => Some("image/jpeg"),
        "webp" => Some("image/webp"),
        "gif" => Some("image/gif"),
        "mp4" => Some("video/mp4"),
        "webm" => Some("video/webm"),
        "mov" => Some("video/quicktime"),
        _ => None,
    }
}

fn canonical_media_url(media_url: &str) -> String {
    if media_url.starts_with("/api/studio/canvas-media/") {
        media_url.split('?').next().unwrap_or(media_url).to_string()
    } else {
        media_url.to_string()
    }
}

fn attach_scoped_media_url(srv: &Server, media_url: &str) -> String {
    if !media_url.starts_with("/api/studio/canvas-media/") {
        return media_url.to_string();
    }
    let base = canonical_media_url(media_url);
    let auth_token = srv
        .cfg
        .read()
        .map(|c| c.auth_token.clone())
        .unwrap_or_default();
    match super::sign_scoped_media_token(&auth_token, &base, 3600) {
        Some(mtok) => format!("{base}?mtok={mtok}"),
        None => base,
    }
}

fn node_to_pinned_ref(n: &VisualNodeRecord) -> PinnedVisualRef {
    PinnedVisualRef {
        id: n.id.clone(),
        label: n.label.clone(),
        media_kind: n.media_kind.clone(),
        path_or_url: if !n.media_path.is_empty() {
            n.media_path.clone()
        } else {
            n.media_url.clone()
        },
        status: n.status.clone(),
        timestamp_sec: n.timestamp_sec,
        notes: n.notes.clone(),
        parent_id: n.parent_id.clone(),
        wins: n.wins.clone(),
        losses: n.losses.clone(),
        improvements: n.improvements.clone(),
    }
}

fn would_create_cycle(nodes: &[VisualNodeRecord], node_id: &str, proposed_parent: &str) -> bool {
    if proposed_parent.is_empty() {
        return false;
    }
    if node_id == proposed_parent {
        return true;
    }
    let parent_map: HashMap<&str, &str> = nodes
        .iter()
        .map(|n| (n.id.as_str(), n.parent_id.as_str()))
        .collect();
    let mut cursor = proposed_parent;
    let mut seen: HashSet<&str> = HashSet::new();
    while !cursor.is_empty() && seen.insert(cursor) {
        if cursor == node_id {
            return true;
        }
        cursor = parent_map.get(cursor).copied().unwrap_or("");
    }
    false
}

fn compute_canvas_summary(nodes: &[VisualNodeRecord]) -> Value {
    let mut anchors = 0usize;
    let mut wins = 0usize;
    let mut improved = 0usize;
    let mut losses = 0usize;
    let mut exploring = 0usize;
    let mut pinned = 0usize;
    let mut total_win_notes = 0usize;
    let mut total_loss_notes = 0usize;
    let mut total_improvement_notes = 0usize;
    for n in nodes {
        match n.status.as_str() {
            "anchor" => anchors += 1,
            "win" => wins += 1,
            "improved" => improved += 1,
            "loss" => losses += 1,
            _ => exploring += 1,
        }
        if n.pinned {
            pinned += 1;
        }
        total_win_notes += n.wins.len();
        total_loss_notes += n.losses.len();
        total_improvement_notes += n.improvements.len();
    }
    let judged = wins + improved + losses;
    let win_rate_pct = if judged > 0 {
        (((wins + improved) as f64 / judged as f64) * 100.0).round()
    } else {
        0.0
    };
    json!({
        "total_nodes": nodes.len(),
        "anchors": anchors,
        "wins": wins,
        "improved": improved,
        "losses": losses,
        "exploring": exploring,
        "pinned": pinned,
        "win_rate_pct": win_rate_pct,
        "total_win_notes": total_win_notes,
        "total_loss_notes": total_loss_notes,
        "total_improvement_notes": total_improvement_notes,
    })
}

#[derive(Debug, Deserialize)]
struct ApiTranslateReq {
    pub prompt: String,
    #[serde(default)]
    pub harness: Option<String>,
    #[serde(default)]
    pub adapter: Option<String>,
    #[serde(default)]
    pub signature_string: Option<String>,
    #[serde(default)]
    pub signature_override: Option<SpecSignature>,
    #[serde(default)]
    pub canvas_id: Option<String>,
    #[serde(default)]
    pub pinned_entry_ids: Vec<String>,
    #[serde(default)]
    pub pinned_refs: Vec<PinnedVisualRef>,
    #[serde(default)]
    pub scope_override: Option<ScopeContract>,
    #[serde(default)]
    pub persist_catalog: Option<bool>,
}

pub async fn handle_translator_translate(
    State(srv): State<Arc<Server>>,
    body: Body,
) -> Response<Body> {
    let raw = match to_bytes(body, 4 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let req: ApiTranslateReq = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };

    let mut pinned_refs = req.pinned_refs;
    if let Some(cid) = req.canvas_id.as_deref().filter(|s| !s.trim().is_empty()) {
        if let Ok(nodes) = srv.store.list_visual_nodes(cid) {
            for n in nodes.iter().filter(|n| n.pinned || n.status == "anchor") {
                if !pinned_refs.iter().any(|r| r.id == n.id) {
                    pinned_refs.push(node_to_pinned_ref(n));
                }
            }
        }
    }

    let repo_root = configured_repo_root(&srv);
    let root_opt = (!repo_root.is_empty()).then(|| PathBuf::from(&repo_root));
    let translate_req = TranslateRequest {
        prompt: req.prompt,
        root: root_opt,
        harness: req.harness,
        adapter: req.adapter,
        signature_override: req.signature_override,
        signature_string: req.signature_string,
        pinned_refs,
        pinned_entry_ids: req.pinned_entry_ids,
        scope_override: req.scope_override,
        persist_catalog: req.persist_catalog.unwrap_or(true),
    };

    match translate_prompt(&translate_req) {
        Ok(res) => {
            if let Some(cid) = req.canvas_id.as_deref().filter(|s| !s.trim().is_empty()) {
                if let Ok(Some(mut canvas)) = srv.store.get_visual_canvas(cid) {
                    canvas.vague_prompt = res.raw_prompt.clone();
                    canvas.domain = res.domain_catalog.primary_domain.clone();
                    canvas.signature = res.signature.dump_state();
                    let _ = srv.store.upsert_visual_canvas(&mut canvas);
                }
            }
            json_ser(StatusCode::OK, &res)
        }
        Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    }
}

pub async fn handle_canvas_root(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    match method {
        Method::GET => match srv.store.list_visual_canvases() {
            Ok(list) => json_resp(StatusCode::OK, json!({"canvases": list})),
            Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
        },
        Method::POST => {
            let raw = match to_bytes(body, 2 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            let mut rec: VisualCanvasRecord = match serde_json::from_slice(&raw) {
                Ok(r) => r,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            if rec.name.trim().is_empty() {
                rec.name = "Visual Reference Tree".to_string();
            }
            if rec.repo_root.trim().is_empty() {
                rec.repo_root = configured_repo_root(&srv);
            }
            match srv.store.upsert_visual_canvas(&mut rec) {
                Ok(()) => json_ser(StatusCode::CREATED, &rec),
                Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
            }
        }
        _ => json_resp(StatusCode::METHOD_NOT_ALLOWED, json!({"error": "GET or POST required"})),
    }
}

pub async fn handle_canvas_by_id(
    State(srv): State<Arc<Server>>,
    AxumPath(canvas_id): AxumPath<String>,
    method: Method,
    body: Body,
) -> Response<Body> {
    match method {
        Method::GET => {
            let Ok(Some(canvas)) = srv.store.get_visual_canvas(&canvas_id) else {
                return json_resp(StatusCode::NOT_FOUND, json!({"error": "canvas not found"}));
            };
            let mut nodes = srv.store.list_visual_nodes(&canvas_id).unwrap_or_default();
            for n in &mut nodes {
                n.media_url = attach_scoped_media_url(&srv, &n.media_url);
            }
            let edges: Vec<Value> = nodes
                .iter()
                .filter(|n| !n.parent_id.is_empty())
                .map(|n| json!({"from": n.parent_id, "to": n.id}))
                .collect();
            let summary = compute_canvas_summary(&nodes);
            json_resp(
                StatusCode::OK,
                json!({
                    "canvas": canvas,
                    "nodes": nodes,
                    "edges": edges,
                    "summary": summary,
                }),
            )
        }
        Method::PATCH | Method::PUT => {
            let Ok(Some(mut existing)) = srv.store.get_visual_canvas(&canvas_id) else {
                return json_resp(StatusCode::NOT_FOUND, json!({"error": "canvas not found"}));
            };
            let raw = match to_bytes(body, 2 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            let patch: Value = match serde_json::from_slice(&raw) {
                Ok(v) => v,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            if let Some(v) = patch.get("name").and_then(Value::as_str) {
                existing.name = v.to_string();
            }
            if let Some(v) = patch.get("description").and_then(Value::as_str) {
                existing.description = v.to_string();
            }
            if let Some(v) = patch.get("domain").and_then(Value::as_str) {
                existing.domain = v.to_string();
            }
            if let Some(v) = patch.get("vague_prompt").and_then(Value::as_str) {
                existing.vague_prompt = v.to_string();
            }
            if let Some(v) = patch.get("signature") {
                existing.signature = v.clone();
            }
            if let Some(v) = patch.get("scope") {
                existing.scope = v.clone();
            }
            match srv.store.upsert_visual_canvas(&mut existing) {
                Ok(()) => json_ser(StatusCode::OK, &existing),
                Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
            }
        }
        Method::DELETE => match srv.store.delete_visual_canvas(&canvas_id) {
            Ok(true) => json_resp(StatusCode::OK, json!({"ok": true, "deleted": canvas_id})),
            Ok(false) => json_resp(StatusCode::NOT_FOUND, json!({"error": "canvas not found"})),
            Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
        },
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET, PATCH, or DELETE required"}),
        ),
    }
}

pub async fn handle_canvas_nodes_root(
    State(srv): State<Arc<Server>>,
    AxumPath(canvas_id): AxumPath<String>,
    method: Method,
    body: Body,
) -> Response<Body> {
    let Ok(Some(_)) = srv.store.get_visual_canvas(&canvas_id) else {
        return json_resp(StatusCode::NOT_FOUND, json!({"error": "canvas not found"}));
    };
    match method {
        Method::GET => match srv.store.list_visual_nodes(&canvas_id) {
            Ok(nodes) => json_resp(StatusCode::OK, json!({"nodes": nodes})),
            Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
        },
        Method::POST => {
            let raw = match to_bytes(body, 2 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            let mut node: VisualNodeRecord = match serde_json::from_slice(&raw) {
                Ok(n) => n,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            node.canvas_id = canvas_id.clone();
            node.media_url = canonical_media_url(&node.media_url);
            if node.label.trim().is_empty() {
                node.label = "Reference Node".to_string();
            }
            let existing_nodes = srv.store.list_visual_nodes(&canvas_id).unwrap_or_default();
            if !node.parent_id.is_empty()
                && !existing_nodes.iter().any(|n| n.id == node.parent_id)
            {
                return json_resp(
                    StatusCode::BAD_REQUEST,
                    json!({"error": "parent_id does not exist in canvas"}),
                );
            }
            if !node.id.is_empty() && would_create_cycle(&existing_nodes, &node.id, &node.parent_id)
            {
                return json_resp(
                    StatusCode::BAD_REQUEST,
                    json!({"error": "parent assignment would create a cycle in reference tree"}),
                );
            }
            match srv.store.upsert_visual_node(&mut node) {
                Ok(()) => json_ser(StatusCode::CREATED, &node),
                Err(e) => {
                    let st = if e.contains("cycle") || e.contains("not found") || e.contains("belongs to another canvas") {
                        StatusCode::BAD_REQUEST
                    } else {
                        StatusCode::INTERNAL_SERVER_ERROR
                    };
                    json_resp(st, json!({"error": e}))
                }
            }
        }
        _ => json_resp(StatusCode::METHOD_NOT_ALLOWED, json!({"error": "GET or POST required"})),
    }
}

#[derive(Debug, Default, Deserialize)]
struct VisualNodePatch {
    parent_id: Option<String>,
    label: Option<String>,
    media_kind: Option<String>,
    media_path: Option<String>,
    media_url: Option<String>,
    timestamp_sec: Option<Option<u32>>,
    status: Option<String>,
    x: Option<f64>,
    y: Option<f64>,
    notes: Option<String>,
    delta_summary: Option<String>,
    wins: Option<Vec<String>>,
    losses: Option<Vec<String>>,
    improvements: Option<Vec<String>>,
    pinned: Option<bool>,
    signature_rev: Option<String>,
    git_checkpoint: Option<String>,
}

fn apply_node_patch(node: &mut VisualNodeRecord, p: VisualNodePatch) {
    if let Some(v) = p.label { node.label = v; }
    if let Some(v) = p.media_kind { node.media_kind = v; }
    if let Some(v) = p.media_path { node.media_path = v; }
    if let Some(v) = p.media_url { node.media_url = v; }
    if let Some(v) = p.timestamp_sec { node.timestamp_sec = v; }
    if let Some(v) = p.status { node.status = v; }
    if let Some(v) = p.x { node.x = v; }
    if let Some(v) = p.y { node.y = v; }
    if let Some(v) = p.notes { node.notes = v; }
    if let Some(v) = p.delta_summary { node.delta_summary = v; }
    if let Some(v) = p.wins { node.wins = v; }
    if let Some(v) = p.losses { node.losses = v; }
    if let Some(v) = p.improvements { node.improvements = v; }
    if let Some(v) = p.pinned { node.pinned = v; }
    if let Some(v) = p.signature_rev { node.signature_rev = v; }
    if let Some(v) = p.git_checkpoint { node.git_checkpoint = v; }
}

async fn patch_canvas_node(
    srv: &Server,
    canvas_id: &str,
    node_id: &str,
    body: Body,
) -> Response<Body> {
    let Ok(Some(mut existing)) = srv.store.get_visual_node(canvas_id, node_id) else {
        return json_resp(StatusCode::NOT_FOUND, json!({"error": "node not found"}));
    };
    let raw = match to_bytes(body, 2 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let patch: VisualNodePatch = match serde_json::from_slice(&raw) {
        Ok(v) => v,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    if let Some(pid) = &patch.parent_id {
        let nodes = srv.store.list_visual_nodes(canvas_id).unwrap_or_default();
        if would_create_cycle(&nodes, node_id, pid) {
            return json_resp(
                StatusCode::BAD_REQUEST,
                json!({"error": "parent assignment would create a cycle in reference tree"}),
            );
        }
        existing.parent_id = pid.clone();
    }
    apply_node_patch(&mut existing, patch);
    existing.media_url = canonical_media_url(&existing.media_url);
    match srv.store.upsert_visual_node(&mut existing) {
        Ok(()) => json_ser(StatusCode::OK, &existing),
        Err(e) => {
            let st = if e.contains("cycle") || e.contains("not found") || e.contains("belongs to another canvas") {
                StatusCode::BAD_REQUEST
            } else {
                StatusCode::INTERNAL_SERVER_ERROR
            };
            json_resp(st, json!({"error": e}))
        }
    }
}

pub async fn handle_canvas_node_by_id(
    State(srv): State<Arc<Server>>,
    AxumPath((canvas_id, node_id)): AxumPath<(String, String)>,
    method: Method,
    body: Body,
) -> Response<Body> {
    match method {
        Method::PATCH | Method::PUT => patch_canvas_node(&srv, &canvas_id, &node_id, body).await,
        Method::DELETE => match srv.store.delete_visual_node(&canvas_id, &node_id) {
            Ok(true) => json_resp(StatusCode::OK, json!({"ok": true, "deleted": node_id})),
            Ok(false) => json_resp(StatusCode::NOT_FOUND, json!({"error": "node not found"})),
            Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
        },
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "PATCH or DELETE required"}),
        ),
    }
}

#[derive(Debug, Deserialize)]
struct UploadMediaReq {
    pub filename: String,
    pub data_base64: String,
}

fn ensure_no_symlink_in_path(root: &Path, rel_parts: &[&str]) -> Result<PathBuf, String> {
    let base = real_path(root);
    let mut cur = base.clone();
    for part in rel_parts {
        cur = cur.join(part);
        if let Ok(meta) = fs::symlink_metadata(&cur) {
            if meta.file_type().is_symlink() {
                return Err("symlink path segment is forbidden inside canvas media store".to_string());
            }
        }
    }
    if !inside(&cur, &base) {
        return Err("resolved media path escapes workspace root".to_string());
    }
    Ok(cur)
}

fn parse_http_byte_range(spec: &str, total: usize) -> Result<Option<(usize, usize)>, ()> {
    let raw = spec.trim();
    if raw.contains(',') || !raw.contains('-') {
        return Ok(None);
    }
    let (lhs, rhs) = raw.split_once('-').unwrap_or(("", ""));
    if total == 0 {
        return Err(());
    }
    if lhs.is_empty() {
        let Ok(suffix) = rhs.parse::<usize>() else { return Ok(None); };
        if suffix == 0 {
            return Err(());
        }
        let start = total.saturating_sub(suffix);
        return Ok(Some((start, total - 1)));
    }
    let Ok(start) = lhs.parse::<usize>() else { return Ok(None); };
    if start >= total {
        return Err(());
    }
    let end = if rhs.is_empty() {
        total - 1
    } else {
        let Ok(e) = rhs.parse::<usize>() else { return Ok(None); };
        if e < start {
            return Err(());
        }
        e.min(total - 1)
    };
    Ok(Some((start, end)))
}

pub async fn handle_canvas_upload(
    State(srv): State<Arc<Server>>,
    AxumPath(canvas_id): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    let safe_cid = sanitize_slug(&canvas_id);
    if safe_cid.is_empty() || safe_cid != canvas_id || safe_cid.contains("..") {
        return json_resp(StatusCode::BAD_REQUEST, json!({"error": "invalid canvas_id"}));
    }
    if !matches!(srv.store.get_visual_canvas(&safe_cid), Ok(Some(_))) {
        return json_resp(StatusCode::NOT_FOUND, json!({"error": "canvas not found"}));
    }
    let repo_root = configured_repo_root(&srv);
    if repo_root.is_empty() {
        return json_resp(StatusCode::BAD_REQUEST, json!({"error": "no workspace root configured"}));
    }
    let max_encoded_body = (MAX_MEDIA_UPLOAD_BYTES * 4 / 3) + (4 << 20);
    let raw = match to_bytes(body, max_encoded_body).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let req: UploadMediaReq = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };

    let ext = Path::new(&req.filename)
        .extension()
        .and_then(|e| e.to_str())
        .map(str::to_ascii_lowercase)
        .unwrap_or_default();
    if !ALLOWED_MEDIA_EXTS.contains(&ext.as_str()) {
        return json_resp(
            StatusCode::BAD_REQUEST,
            json!({"error": format!("unsupported media extension `.{ext}` (allowed: {})", ALLOWED_MEDIA_EXTS.join(", "))}),
        );
    }

    let b64_payload = req
        .data_base64
        .split_once(',')
        .map(|(_, rhs)| rhs)
        .unwrap_or(&req.data_base64)
        .trim();
    let decoded = match base64::engine::general_purpose::STANDARD.decode(b64_payload) {
        Ok(bytes) => bytes,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": format!("invalid base64: {e}")})),
    };
    if decoded.is_empty() || decoded.len() > MAX_MEDIA_UPLOAD_BYTES {
        return json_resp(
            StatusCode::BAD_REQUEST,
            json!({"error": "uploaded media must be between 1 byte and 32 MiB"}),
        );
    }

    let digest = sha256_hex(&decoded);
    let stem = sanitize_slug(
        Path::new(&req.filename)
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("ref"),
    );
    let safe_stem: String = if stem.is_empty() {
        "ref".to_string()
    } else {
        stem.chars().take(36).collect()
    };
    let stored_name = format!("{}-{}.{ext}", &digest[..12], safe_stem);
    let media_dir = match ensure_no_symlink_in_path(
        Path::new(&repo_root),
        &[".scratch", "canvas-media", &safe_cid],
    ) {
        Ok(p) => p,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    if let Err(e) = fs::create_dir_all(&media_dir) {
        return json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": format!("mkdir media dir: {e}")}));
    }
    let full_path = match ensure_no_symlink_in_path(
        Path::new(&repo_root),
        &[".scratch", "canvas-media", &safe_cid, &stored_name],
    ) {
        Ok(p) => p,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    if let Err(e) = dmb_core::paths::atomic_write_bytes(&full_path, &decoded) {
        return json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": format!("write media: {e}")}));
    }

    let media_kind = if matches!(ext.as_str(), "mp4" | "webm" | "mov") {
        "video"
    } else {
        "image"
    };
    let rel_path = format!(".scratch/canvas-media/{safe_cid}/{stored_name}");
    let base_url = format!("/api/studio/canvas-media/{safe_cid}/{stored_name}");
    let media_url = attach_scoped_media_url(&srv, &base_url);
    json_resp(
        StatusCode::CREATED,
        json!({
            "ok": true,
            "media_kind": media_kind,
            "media_path": rel_path,
            "media_url": media_url,
            "bytes": decoded.len(),
        }),
    )
}

pub async fn handle_canvas_media(
    State(srv): State<Arc<Server>>,
    AxumPath((canvas_id, filename)): AxumPath<(String, String)>,
    headers: HeaderMap,
) -> Response<Body> {
    let safe_cid = sanitize_slug(&canvas_id);
    let safe_file = sanitize_slug(&filename);
    if safe_cid != canvas_id
        || safe_file != filename
        || safe_cid.contains("..")
        || safe_file.contains("..")
    {
        return json_resp(StatusCode::BAD_REQUEST, json!({"error": "invalid media path"}));
    }
    let ext = Path::new(&safe_file)
        .extension()
        .and_then(|e| e.to_str())
        .unwrap_or("");
    let Some(mime) = media_mime_for_ext(ext) else {
        return json_resp(StatusCode::FORBIDDEN, json!({"error": "disallowed media type"}));
    };
    let repo_root = configured_repo_root(&srv);
    if repo_root.is_empty() {
        return json_resp(StatusCode::NOT_FOUND, json!({"error": "no workspace root"}));
    }
    let candidate = match ensure_no_symlink_in_path(
        Path::new(&repo_root),
        &[".scratch", "canvas-media", &safe_cid, &safe_file],
    ) {
        Ok(p) => p,
        Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
    };
    let workspace_root = real_path(Path::new(&repo_root));
    let Ok(canon) = fs::canonicalize(&candidate).map(|p| dmb_core::paths::strip_win_namespace(&p)) else {
        return json_resp(StatusCode::NOT_FOUND, json!({"error": "media file not found"}));
    };
    if !inside(&canon, &workspace_root.join(".scratch").join("canvas-media")) {
        return json_resp(StatusCode::FORBIDDEN, json!({"error": "media escapes containment"}));
    }
    use std::io::{Read, Seek, SeekFrom};
    let Ok(mut file) = fs::File::open(&canon) else {
        return json_resp(StatusCode::NOT_FOUND, json!({"error": "cannot read media"}));
    };
    if fs::symlink_metadata(&candidate).is_ok_and(|m| m.file_type().is_symlink()) {
        return json_resp(StatusCode::FORBIDDEN, json!({"error": "symlink media target rejected"}));
    }
    let total = file.metadata().map(|m| m.len() as usize).unwrap_or(0);

    if let Some(range_val) = headers.get("range").and_then(|v| v.to_str().ok()) {
        if let Some(spec) = range_val.strip_prefix("bytes=") {
            match parse_http_byte_range(spec, total) {
                Ok(Some((start, end))) => {
                    let len = end - start + 1;
                    let mut slice = vec![0u8; len];
                    if file.seek(SeekFrom::Start(start as u64)).is_ok()
                        && file.read_exact(&mut slice).is_ok()
                    {
                        return Response::builder()
                            .status(StatusCode::PARTIAL_CONTENT)
                            .header("Content-Type", mime)
                            .header("Accept-Ranges", "bytes")
                            .header("Content-Range", format!("bytes {start}-{end}/{total}"))
                            .header("X-Content-Type-Options", "nosniff")
                            .body(Body::from(slice))
                            .expect("valid partial response");
                    }
                }
                Err(()) => {
                    return Response::builder()
                        .status(StatusCode::RANGE_NOT_SATISFIABLE)
                        .header("Content-Range", format!("bytes */{total}"))
                        .body(Body::empty())
                        .expect("valid 416 response");
                }
                Ok(None) => {}
            }
        }
    }

    let mut bytes = Vec::with_capacity(total.min(MAX_MEDIA_UPLOAD_BYTES));
    if file.read_to_end(&mut bytes).is_err() {
        return json_resp(StatusCode::NOT_FOUND, json!({"error": "cannot read media"}));
    }
    Response::builder()
        .status(StatusCode::OK)
        .header("Content-Type", mime)
        .header("Accept-Ranges", "bytes")
        .header("X-Content-Type-Options", "nosniff")
        .body(Body::from(bytes))
        .expect("valid media response")
}

pub async fn handle_studio_scope(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    let repo_root = configured_repo_root(&srv);
    if repo_root.is_empty() {
        return json_resp(StatusCode::BAD_REQUEST, json!({"error": "no workspace root configured"}));
    }
    let root = Path::new(&repo_root);
    match method {
        Method::GET => match dmb_state::scope_contract::load_scope_contract_checked(root) {
            Ok(Some(contract)) => json_ser(StatusCode::OK, &contract),
            Ok(None) => json_ser(StatusCode::OK, &ScopeContract::default()),
            Err(e) => json_resp(
                StatusCode::UNPROCESSABLE_ENTITY,
                json!({"error": e, "malformed": true}),
            ),
        },
        Method::POST | Method::PUT => {
            let raw = match to_bytes(body, 1 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            let mut contract: ScopeContract = match serde_json::from_slice(&raw) {
                Ok(c) => c,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            contract.updated_at = chrono::Utc::now().to_rfc3339();
            match save_scope_contract(root, &contract) {
                Ok(path) => json_resp(
                    StatusCode::OK,
                    json!({"ok": true, "path": path.to_string_lossy(), "contract": contract}),
                ),
                Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
            }
        }
        Method::DELETE => match clear_scope_contract(root) {
            Ok(removed) => json_resp(StatusCode::OK, json!({"ok": true, "removed": removed})),
            Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
        },
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET, POST, or DELETE required"}),
        ),
    }
}

fn compute_thread_rot_input(srv: &Server, thread_id: &str, canvas_id: Option<&str>) -> Result<ContextRotInput, String> {
    let Some(thread) = srv.store.get_thread(thread_id)? else {
        return Err("thread not found".to_string());
    };
    let turn_count = thread
        .values
        .get("messages")
        .and_then(Value::as_array)
        .map(Vec::len)
        .unwrap_or(0);
    let runs = srv
        .store
        .list_runs(RunFilter {
            thread_id: thread_id.to_string(),
            limit: 100,
            ..Default::default()
        })
        .unwrap_or_default();
    let total_tokens: usize = runs.iter().map(|r| r.total_tokens.max(0) as usize).sum();
    let failed_runs = runs.iter().filter(|r| r.status == "error" || !r.error.is_empty()).count();
    let mut consecutive_failures = 0usize;
    for r in &runs {
        if r.status == "error" || !r.error.is_empty() {
            consecutive_failures += 1;
        } else {
            break;
        }
    }
    let verdicts = srv.store.list_gate_verdicts(thread_id, 50).unwrap_or_default();
    let scope_violations = verdicts
        .iter()
        .filter(|v| !v.ok && (v.gate_name.contains("scope") || v.output.contains("scope-contract")))
        .count();
    let loss_nodes = canvas_id
        .and_then(|cid| srv.store.list_visual_nodes(cid).ok())
        .map(|nodes| nodes.iter().filter(|n| n.status == "loss").count())
        .unwrap_or(0);

    Ok(ContextRotInput {
        turn_count,
        total_tokens,
        failed_runs,
        consecutive_failures,
        scope_violations,
        loss_nodes,
    })
}

pub async fn handle_thread_rot(
    State(srv): State<Arc<Server>>,
    AxumPath(thread_id): AxumPath<String>,
) -> Response<Body> {
    match compute_thread_rot_input(&srv, &thread_id, None) {
        Ok(input) => {
            let report = assess_context_rot(&input);
            json_resp(StatusCode::OK, json!({"thread_id": thread_id, "input": input, "report": report}))
        }
        Err(e) => json_resp(StatusCode::NOT_FOUND, json!({"error": e})),
    }
}

#[derive(Debug, Default, Deserialize)]
struct NukeContextReq {
    #[serde(default)]
    pub canvas_id: Option<String>,
    #[serde(default)]
    pub next_delta: String,
    #[serde(default)]
    pub harness: Option<String>,
    #[serde(default)]
    pub model: Option<String>,
}

fn load_nuke_canvas_context(
    srv: &Server,
    canvas_id: Option<&str>,
) -> (Option<SpecSignature>, Vec<PinnedVisualRef>) {
    let Some(cid) = canvas_id.filter(|s| !s.trim().is_empty()) else {
        return (None, Vec::new());
    };
    let sig_opt = srv
        .store
        .get_visual_canvas(cid)
        .ok()
        .flatten()
        .and_then(|c| SpecSignature::load_state(&c.signature).ok());
    let pinned_refs = srv
        .store
        .list_visual_nodes(cid)
        .unwrap_or_default()
        .iter()
        .filter(|n| n.pinned || matches!(n.status.as_str(), "anchor" | "win" | "loss"))
        .map(node_to_pinned_ref)
        .collect();
    (sig_opt, pinned_refs)
}

fn resolve_nuke_sandbox_tier(old_thread: &crate::store::ThreadRecord, repo_root: &str) -> String {
    old_thread
        .metadata
        .get("sandbox_tier")
        .and_then(Value::as_str)
        .filter(|s| !s.trim().is_empty())
        .map(String::from)
        .unwrap_or_else(|| {
            if !old_thread.worktree_path.is_empty() && old_thread.worktree_path != repo_root {
                "worktree".to_string()
            } else {
                "none".to_string()
            }
        })
}

async fn nuke_thread_context_core(
    srv: &Server,
    thread_id: &str,
    canvas_id: Option<&str>,
    next_delta: &str,
    harness_override: Option<String>,
    model_override: Option<String>,
) -> Result<Value, (StatusCode, String)> {
    let _ = srv.orchestrator.cancel_thread_runs(thread_id);
    let tlock = srv.orchestrator.thread_lock(thread_id);
    let _thread_guard = tlock.lock().await;
    let mut old_thread = srv
        .store
        .get_thread(thread_id)
        .map_err(|e| (StatusCode::INTERNAL_SERVER_ERROR, e))?
        .ok_or_else(|| (StatusCode::NOT_FOUND, "thread not found".to_string()))?;
    if old_thread.status == "busy" {
        return Err((
            StatusCode::CONFLICT,
            format!("thread `{thread_id}` has an active run; wait for cancellation before nuking context"),
        ));
    }
    let rot_input = compute_thread_rot_input(srv, thread_id, canvas_id).unwrap_or_default();
    let rot_report = assess_context_rot(&rot_input);

    let active_workspace = if !old_thread.worktree_path.is_empty() {
        old_thread.worktree_path.clone()
    } else if !old_thread.repo_root.is_empty() {
        old_thread.repo_root.clone()
    } else {
        configured_repo_root(srv)
    };
    let repo_root = if !old_thread.repo_root.is_empty() {
        old_thread.repo_root.clone()
    } else {
        active_workspace.clone()
    };

    let is_git_ws = !active_workspace.is_empty()
        && std::process::Command::new("git")
            .args(["rev-parse", "--is-inside-work-tree"])
            .current_dir(&active_workspace)
            .output()
            .is_ok_and(|o| o.status.success());
    let checkpoint = if is_git_ws {
        let cp = create_pre_parallel_git_checkpoint(
            Path::new(&active_workspace),
            &format!("nuke-{}", &thread_id.chars().take(8).collect::<String>()),
        )
        .map_err(|e| (StatusCode::INTERNAL_SERVER_ERROR, format!("pre-nuke git checkpoint failed: {e}")))?;
        let _ = srv.store.record_git_checkpoint(&cp, thread_id);
        Some(cp)
    } else {
        None
    };
    let (cp_ref, cp_sha) = checkpoint
        .as_ref()
        .map(|c| (c.ref_name.as_str(), c.commit_sha.as_str()))
        .unwrap_or(("", ""));

    let (sig_opt, pinned_refs) = load_nuke_canvas_context(srv, canvas_id);
    let scope_opt = (!active_workspace.is_empty())
        .then(|| load_scope_contract(Path::new(&active_workspace)))
        .flatten();

    let packet = build_fresh_handoff_packet(
        thread_id,
        rot_report,
        sig_opt.as_ref(),
        scope_opt.as_ref(),
        &pinned_refs,
        cp_ref,
        cp_sha,
        next_delta,
    );

    let harness = harness_override
        .filter(|s| !s.trim().is_empty())
        .unwrap_or_else(|| old_thread.harness.clone());
    let model = model_override
        .filter(|s| !s.trim().is_empty())
        .unwrap_or_else(|| old_thread.model.clone());
    let sandbox_tier = resolve_nuke_sandbox_tier(&old_thread, &repo_root);
    let meta = json!({
        "nuked_from_thread_id": thread_id,
        "handoff_id": packet.handoff_id,
        "pending_handoff_prompt": packet.handoff_prompt,
        "git_checkpoint_ref": packet.git_checkpoint_ref,
        "git_checkpoint_sha": packet.git_checkpoint_sha,
    });
    let mut fresh = srv
        .orchestrator
        .create_thread("deepmode-worker", &harness, &model, &repo_root, &sandbox_tier, meta)
        .await
        .map_err(|e| (StatusCode::INTERNAL_SERVER_ERROR, e))?;
    if !fresh.worktree_path.is_empty() && fresh.worktree_path != active_workspace {
        if cp_ref.is_empty() {
            return Err((
                StatusCode::INTERNAL_SERVER_ERROR,
                "cannot carry workspace files into separate successor worktree without a git checkpoint".to_string(),
            ));
        }
        if let Err(e) = rollback_git_checkpoint(Path::new(&fresh.worktree_path), cp_ref) {
            return Err((
                StatusCode::INTERNAL_SERVER_ERROR,
                format!("hydrate successor worktree from checkpoint `{cp_ref}` failed: {e}"),
            ));
        }
    }
    fresh.values = json!({
        "messages": [{
            "role": "system",
            "content": packet.handoff_prompt,
            "handoff_id": packet.handoff_id,
        }]
    });
    let _ = srv.store.update_thread(&mut fresh);

    old_thread.status = "nuked".to_string();
    let _ = srv.store.update_thread(&mut old_thread);

    Ok(json!({
        "ok": true,
        "old_thread_id": thread_id,
        "nuked_thread_id": thread_id,
        "fresh_thread": fresh,
        "handoff": packet,
        "git_checkpoint": checkpoint,
    }))
}

pub async fn handle_thread_nuke_context(
    State(srv): State<Arc<Server>>,
    AxumPath(thread_id): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    let raw = to_bytes(body, 1 << 20).await.unwrap_or_default();
    let req: NukeContextReq = if raw.is_empty() {
        NukeContextReq::default()
    } else {
        match serde_json::from_slice(&raw) {
            Ok(r) => r,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        }
    };
    match nuke_thread_context_core(
        &srv,
        &thread_id,
        req.canvas_id.as_deref(),
        &req.next_delta,
        req.harness,
        req.model,
    )
    .await
    {
        Ok(val) => json_resp(StatusCode::CREATED, val),
        Err((st, e)) => json_resp(st, json!({"error": e})),
    }
}

pub async fn handle_studio_checkpoints(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    let repo_root = configured_repo_root(&srv);
    if repo_root.is_empty() {
        return json_resp(StatusCode::BAD_REQUEST, json!({"error": "no workspace root configured"}));
    }
    let root = Path::new(&repo_root);
    match method {
        Method::GET => {
            let live = list_git_checkpoints(root).unwrap_or_default();
            let recorded = srv.store.list_recorded_git_checkpoints(64).unwrap_or_default();
            json_resp(
                StatusCode::OK,
                json!({"checkpoints": live, "recorded": recorded}),
            )
        }
        Method::POST => {
            let raw = to_bytes(body, 256 << 10).await.unwrap_or_default();
            let val: Value = serde_json::from_slice(&raw).unwrap_or_else(|_| json!({}));
            let label = val
                .get("label")
                .and_then(Value::as_str)
                .filter(|s| !s.trim().is_empty())
                .unwrap_or("pre-parallel");
            match create_pre_parallel_git_checkpoint(root, label) {
                Ok(cp) => {
                    let _ = srv.store.record_git_checkpoint(&cp, "");
                    json_ser(StatusCode::CREATED, &cp)
                }
                Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
            }
        }
        _ => json_resp(StatusCode::METHOD_NOT_ALLOWED, json!({"error": "GET or POST required"})),
    }
}

pub async fn handle_studio_checkpoint_rollback(
    State(srv): State<Arc<Server>>,
    body: Body,
) -> Response<Body> {
    let repo_root = configured_repo_root(&srv);
    if repo_root.is_empty() {
        return json_resp(StatusCode::BAD_REQUEST, json!({"error": "no workspace root configured"}));
    }
    let raw = match to_bytes(body, 256 << 10).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let val: Value = match serde_json::from_slice(&raw) {
        Ok(v) => v,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let ref_name = val.get("ref_name").and_then(Value::as_str).unwrap_or("");
    match rollback_git_checkpoint(Path::new(&repo_root), ref_name) {
        Ok(sha) => json_resp(
            StatusCode::OK,
            json!({"ok": true, "ref_name": ref_name, "restored_sha": sha}),
        ),
        Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    }
}

pub async fn dispatch_translator_mcp_tool(
    srv: &Arc<Server>,
    name: &str,
    args: &serde_json::Map<String, Value>,
) -> Option<Result<Value, String>> {
    match name {
        "translator_translate" => Some(mcp_translator_translate(srv, args)),
        "canvas_inspect" => Some(mcp_canvas_inspect(srv, args)),
        "canvas_pin_node" => Some(mcp_canvas_pin_node(srv, args)),
        "scope_contract" => Some(mcp_scope_contract(srv, args)),
        "thread_nuke_context" => Some(mcp_thread_nuke_context(srv, args).await),
        "git_checkpoint" => Some(mcp_git_checkpoint(srv, args)),
        _ => None,
    }
}

fn mcp_str(args: &serde_json::Map<String, Value>, key: &str) -> String {
    args.get(key)
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string()
}

fn load_pinned_refs_for_canvas(srv: &Server, canvas_id: &str) -> Vec<PinnedVisualRef> {
    if canvas_id.is_empty() {
        return Vec::new();
    }
    srv.store
        .list_visual_nodes(canvas_id)
        .unwrap_or_default()
        .iter()
        .filter(|n| n.pinned || n.status == "anchor")
        .map(node_to_pinned_ref)
        .collect()
}

fn mcp_translator_translate(
    srv: &Server,
    args: &serde_json::Map<String, Value>,
) -> Result<Value, String> {
    let prompt = mcp_str(args, "prompt");
    let canvas_id = mcp_str(args, "canvas_id");
    let pinned_refs = load_pinned_refs_for_canvas(srv, &canvas_id);
    let repo_root = configured_repo_root(srv);
    let req = TranslateRequest {
        prompt,
        root: (!repo_root.is_empty()).then(|| PathBuf::from(&repo_root)),
        harness: Some(mcp_str(args, "harness")).filter(|s| !s.is_empty()),
        adapter: Some(mcp_str(args, "adapter")).filter(|s| !s.is_empty()),
        signature_string: Some(mcp_str(args, "signature_string")).filter(|s| !s.is_empty()),
        pinned_refs,
        persist_catalog: true,
        ..Default::default()
    };
    let res = translate_prompt(&req)?;
    serde_json::to_value(res).map_err(|e| e.to_string())
}

fn mcp_canvas_inspect(
    srv: &Server,
    args: &serde_json::Map<String, Value>,
) -> Result<Value, String> {
    let canvas_id = mcp_str(args, "canvas_id");
    if canvas_id.is_empty() {
        let canvases = srv.store.list_visual_canvases()?;
        return Ok(json!({"canvases": canvases}));
    }
    let Some(canvas) = srv.store.get_visual_canvas(&canvas_id)? else {
        return Err(format!("canvas not found: {canvas_id}"));
    };
    let nodes = srv.store.list_visual_nodes(&canvas_id)?;
    let summary = compute_canvas_summary(&nodes);
    Ok(json!({"canvas": canvas, "nodes": nodes, "summary": summary}))
}

fn mcp_canvas_pin_node(
    srv: &Server,
    args: &serde_json::Map<String, Value>,
) -> Result<Value, String> {
    let canvas_id = mcp_str(args, "canvas_id");
    if canvas_id.is_empty() {
        return Err("canvas_id is required".to_string());
    }
    let mut node: VisualNodeRecord = serde_json::from_value(Value::Object(args.clone()))
        .map_err(|e| format!("invalid node payload: {e}"))?;
    node.canvas_id = canvas_id.clone();
    if node.label.trim().is_empty() {
        node.label = "Pinned Ref".to_string();
    }
    if !node.parent_id.is_empty() && !node.id.is_empty() {
        let nodes = srv.store.list_visual_nodes(&canvas_id).unwrap_or_default();
        if would_create_cycle(&nodes, &node.id, &node.parent_id) {
            return Err("parent assignment would create a cycle in reference tree".to_string());
        }
    }
    srv.store.upsert_visual_node(&mut node)?;
    serde_json::to_value(node).map_err(|e| e.to_string())
}

fn mcp_scope_contract(
    srv: &Server,
    args: &serde_json::Map<String, Value>,
) -> Result<Value, String> {
    let repo_root = configured_repo_root(srv);
    if repo_root.is_empty() {
        return Err("repo_root not configured".to_string());
    }
    let action = mcp_str(args, "action");
    match action.as_str() {
        "" | "get" | "show" => {
            let loaded = load_scope_contract(Path::new(&repo_root)).unwrap_or_default();
            serde_json::to_value(loaded).map_err(|e| e.to_string())
        }
        "clear" => {
            let removed = clear_scope_contract(Path::new(&repo_root))?;
            Ok(json!({"ok": true, "removed": removed}))
        }
        "set" => {
            let mut contract: ScopeContract = args
                .get("contract")
                .cloned()
                .map(serde_json::from_value)
                .transpose()
                .map_err(|e| format!("invalid contract: {e}"))?
                .unwrap_or_default();
            contract.active = true;
            contract.updated_at = chrono::Utc::now().to_rfc3339();
            let path = save_scope_contract(Path::new(&repo_root), &contract)?;
            Ok(json!({"ok": true, "path": path.to_string_lossy(), "contract": contract}))
        }
        other => Err(format!("unknown scope_contract action: {other}")),
    }
}

async fn mcp_thread_nuke_context(
    srv: &Server,
    args: &serde_json::Map<String, Value>,
) -> Result<Value, String> {
    let thread_id = mcp_str(args, "thread_id");
    let canvas_id = mcp_str(args, "canvas_id");
    let next_delta = mcp_str(args, "next_delta");
    nuke_thread_context_core(
        srv,
        &thread_id,
        (!canvas_id.is_empty()).then_some(canvas_id.as_str()),
        &next_delta,
        None,
        None,
    )
    .await
    .map_err(|(_, e)| e)
}

fn mcp_git_checkpoint(
    srv: &Server,
    args: &serde_json::Map<String, Value>,
) -> Result<Value, String> {
    let repo_root = configured_repo_root(srv);
    if repo_root.is_empty() {
        return Err("repo_root not configured".to_string());
    }
    let action = mcp_str(args, "action");
    match action.as_str() {
        "" | "list" => {
            let git_refs = list_git_checkpoints(Path::new(&repo_root)).unwrap_or_default();
            let recorded = srv.store.list_recorded_git_checkpoints(50).unwrap_or_default();
            Ok(json!({"checkpoints": git_refs, "recorded": recorded}))
        }
        "create" => {
            let label = mcp_str(args, "label");
            let rec = create_pre_parallel_git_checkpoint(
                Path::new(&repo_root),
                if label.is_empty() { "mcp-pre-parallel" } else { &label },
            )?;
            let _ = srv.store.record_git_checkpoint(&rec, "mcp");
            serde_json::to_value(rec).map_err(|e| e.to_string())
        }
        "rollback" => {
            let ref_name = mcp_str(args, "ref_name");
            if ref_name.is_empty() {
                return Err("ref_name is required for rollback".to_string());
            }
            let sha = rollback_git_checkpoint(Path::new(&repo_root), &ref_name)?;
            Ok(json!({"ok": true, "ref_name": ref_name, "restored_sha": sha}))
        }
        other => Err(format!("unknown git_checkpoint action: {other}")),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::store::ThreadRecord;
    use std::process::Command;

    fn git_ok(dir: &Path, args: &[&str]) -> bool {
        Command::new("git")
            .args(args)
            .current_dir(dir)
            .status()
            .is_ok_and(|s| s.success())
    }

    struct TestHttp {
        base_url: String,
        client: reqwest::Client,
        _handle: tokio::task::JoinHandle<()>,
    }

    impl Drop for TestHttp {
        fn drop(&mut self) {
            self._handle.abort();
        }
    }

    impl TestHttp {
        async fn start(app: axum::Router) -> Self {
            let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
            let addr = listener.local_addr().unwrap();
            let handle = tokio::spawn(async move {
                let _ = axum::serve(listener, app).await;
            });
            Self {
                base_url: format!("http://127.0.0.1:{}", addr.port()),
                client: reqwest::Client::new(),
                _handle: handle,
            }
        }

        async fn call(&self, method: &str, path: &str, body: Option<Value>, range: Option<&str>) -> (StatusCode, Vec<u8>) {
            let url = format!("{}{path}", self.base_url);
            let m = reqwest::Method::from_bytes(method.as_bytes()).unwrap();
            let mut req = self.client.request(m, url);
            if let Some(b) = body {
                req = req.header("Content-Type", "application/json").body(b.to_string());
            }
            if let Some(r) = range {
                req = req.header("Range", r);
            }
            let resp = req.send().await.unwrap();
            let status = StatusCode::from_u16(resp.status().as_u16()).unwrap();
            let bytes = resp.bytes().await.unwrap().to_vec();
            (status, bytes)
        }
    }

    fn parse_json(bytes: &[u8]) -> Value {
        serde_json::from_slice(bytes).unwrap()
    }

    fn boot_isolated_server(repo: &Path) -> Arc<Server> {
        let mut cfg = crate::config::RuntimeConfig::default_for(&repo.to_string_lossy());
        cfg.db_path = repo.join(".scratch").join("test-studio.db").to_string_lossy().to_string();
        cfg.worktrees_dir = repo.join(".scratch").join("worktrees").to_string_lossy().to_string();
        cfg.omp_agent_dir = repo.join(".scratch").join("omp-agent").to_string_lossy().to_string();
        let _ = fs::create_dir_all(&cfg.omp_agent_dir);
        crate::boot_with_config(cfg).unwrap()
    }

    fn init_temp_git_repo(tag: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "dmb-studio-{tag}-{}-{}",
            std::process::id(),
            chrono::Utc::now().timestamp_nanos_opt().unwrap_or(0)
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        assert!(git_ok(&dir, &["init"]));
        assert!(git_ok(&dir, &["config", "user.email", "studio@local"]));
        assert!(git_ok(&dir, &["config", "user.name", "studio"]));
        fs::write(dir.join("scene.txt"), "anchor-v1\n").unwrap();
        assert!(git_ok(&dir, &["add", "scene.txt"]));
        assert!(git_ok(&dir, &["commit", "-m", "init"]));
        dir
    }

    #[tokio::test]
    async fn translator_canvas_end_to_end_api_flow() {
        let repo = init_temp_git_repo("canvas");
        let srv = boot_isolated_server(&repo);
        let http = TestHttp::start(srv.clone().router()).await;

        let (st, bytes) = http
            .call("POST", "/api/studio/canvas", Some(json!({"name": "Boss Sprite Ref Tree"})), None)
            .await;
        assert_eq!(st, StatusCode::CREATED);
        let canvas_id = parse_json(&bytes)["id"].as_str().unwrap().to_string();

        let png_b64 = base64::engine::general_purpose::STANDARD.encode(b"\x89PNG\r\n\x1a\nfake");
        let (st, bytes) = http
            .call(
                "POST",
                &format!("/api/studio/canvas/{canvas_id}/upload"),
                Some(json!({"filename": "king-turnaround.png", "data_base64": png_b64})),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::CREATED);
        let up = parse_json(&bytes);
        let media_url = up["media_url"].as_str().unwrap().to_string();
        let media_path = up["media_path"].as_str().unwrap().to_string();

        let (st, bytes) = http.call("GET", &media_url, None, Some("bytes=0-3")).await;
        assert_eq!(st, StatusCode::PARTIAL_CONTENT);
        assert_eq!(&bytes, b"\x89PNG");

        let (st, bytes) = http.call("GET", &media_url, None, Some("bytes=-4")).await;
        assert_eq!(st, StatusCode::PARTIAL_CONTENT);
        assert_eq!(&bytes, b"fake");

        let (st, _) = http.call("GET", &media_url, None, Some("bytes=9999-10000")).await;
        assert_eq!(st, StatusCode::RANGE_NOT_SATISFIABLE);

        let (st, bytes) = http
            .call(
                "POST",
                &format!("/api/studio/canvas/{canvas_id}/nodes"),
                Some(json!({
                    "label": "king · 8-dir anchor",
                    "media_kind": "image",
                    "media_path": media_path,
                    "media_url": media_url,
                    "status": "anchor",
                    "pinned": true,
                    "x": 100.0,
                    "y": 100.0,
                    "notes": "Lock silhouette and crimson cape",
                    "wins": ["Crisp readable silhouette"]
                })),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::CREATED);
        let root_node_id = parse_json(&bytes)["id"].as_str().unwrap().to_string();

        let (st, bytes) = http
            .call(
                "POST",
                &format!("/api/studio/canvas/{canvas_id}/nodes"),
                Some(json!({
                    "parent_id": root_node_id,
                    "label": "king · try A (slam video)",
                    "media_kind": "video",
                    "media_url": "/refs/king-slam.mp4",
                    "timestamp_sec": 3,
                    "status": "improved",
                    "pinned": true,
                    "x": 420.0,
                    "y": 160.0,
                    "wins": ["Strong anticipation smear"],
                    "losses": ["Green chroma fringe on cape"],
                    "improvements": ["Add 2 settle frames after impact"]
                })),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::CREATED);
        let child_id = parse_json(&bytes)["id"].as_str().unwrap().to_string();

        let (st, _) = http
            .call(
                "PATCH",
                &format!("/api/studio/canvas/{canvas_id}/nodes/{root_node_id}"),
                Some(json!({"parent_id": child_id})),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::BAD_REQUEST);

        let (st, _) = http
            .call(
                "POST",
                "/api/studio/scope",
                Some(json!({
                    "active": true,
                    "name": "boss-sprite-delta",
                    "delta_objective": "Fix green chroma fringe on try B",
                    "anchors": [{"path": "scene.txt", "kind": "code", "reason": "Immutable anchor", "read_only": true}],
                    "allow_paths": ["sprites/**"],
                    "forbid_paths": ["engine/**"],
                    "max_files": 4,
                    "max_changed_lines": 120
                })),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::OK);

        let (st, bytes) = http
            .call(
                "POST",
                "/api/studio/translator/translate",
                Some(json!({
                    "prompt": "make boss slam attack feel heavier",
                    "harness": "omp",
                    "adapter": "harness",
                    "canvas_id": canvas_id
                })),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::OK);
        let tr = parse_json(&bytes);
        assert_eq!(tr["domain_catalog"]["total_entries"], json!(500));
        assert_eq!(tr["domain_catalog"]["unique_terms"], json!(500));
        assert_eq!(tr["pinned_refs"].as_array().unwrap().len(), 2);
        assert!(tr["translated_prompt"]
            .as_str()
            .unwrap()
            .contains("boss-sprite-delta"));

        let mut th = ThreadRecord {
            harness: "omp".into(),
            repo_root: repo.to_string_lossy().to_string(),
            values: json!({"messages": [1,2,3,4,5,6,7,8,9,10]}),
            ..Default::default()
        };
        srv.store.create_thread(&mut th).unwrap();
        let (st, bytes) = http
            .call(
                "POST",
                &format!("/api/studio/threads/{}/nuke-context", th.thread_id),
                Some(json!({"canvas_id": canvas_id, "next_delta": "Ship clean try B"})),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::CREATED);
        let nuked = parse_json(&bytes);
        assert_eq!(nuked["ok"], json!(true));
        assert_ne!(nuked["fresh_thread"]["thread_id"], json!(th.thread_id));
        assert!(nuked["fresh_thread"]["metadata"]["pending_handoff_prompt"]
            .as_str()
            .unwrap_or("")
            .contains("ZERO-ROT FRESH CONTEXT HANDOFF"));
        assert_eq!(srv.store.get_thread(&th.thread_id).unwrap().unwrap().status, "nuked");

        let _ = fs::remove_dir_all(&repo);
    }

    #[tokio::test]
    async fn pre_parallel_checkpoint_created_and_rolled_back() {
        let repo = init_temp_git_repo("parallel-cp");
        let srv = boot_isolated_server(&repo);
        let http = TestHttp::start(srv.clone().router()).await;

        fs::write(repo.join("scene.txt"), "wip-before-parallel\n").unwrap();
        let (st, bytes) = http
            .call("POST", "/api/studio/checkpoints", Some(json!({"label": "pre-arena"})), None)
            .await;
        assert_eq!(st, StatusCode::CREATED);
        let cp = parse_json(&bytes);
        let ref_name = cp["ref_name"].as_str().unwrap().to_string();
        assert!(cp["dirty_snapshot"].as_bool().unwrap());

        fs::write(repo.join("scene.txt"), "corrupted-by-parallel\n").unwrap();
        let (st, _) = http
            .call(
                "POST",
                "/api/studio/checkpoints/rollback",
                Some(json!({"ref_name": ref_name})),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::OK);
        assert_eq!(fs::read_to_string(repo.join("scene.txt")).unwrap().trim(), "wip-before-parallel");
        let _ = fs::remove_dir_all(&repo);
    }

    #[tokio::test]
    async fn translator_mcp_tools_end_to_end() {
        let repo = init_temp_git_repo("mcp-tr");
        let srv = boot_isolated_server(&repo);
        let http = TestHttp::start(srv.clone().router()).await;

        let (st, bytes) = http
            .call(
                "POST",
                "/mcp",
                Some(json!({"jsonrpc": "2.0", "id": 1, "method": "tools/list"})),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::OK);
        let list = parse_json(&bytes);
        let names: Vec<&str> = list["result"]["tools"]
            .as_array()
            .unwrap()
            .iter()
            .filter_map(|t| t["name"].as_str())
            .collect();
        for expected in [
            "translator_translate",
            "canvas_inspect",
            "canvas_pin_node",
            "scope_contract",
            "thread_nuke_context",
            "git_checkpoint",
        ] {
            assert!(names.contains(&expected), "missing MCP tool {expected} in {names:?}");
        }

        let (st, bytes) = http
            .call(
                "POST",
                "/mcp",
                Some(json!({
                    "jsonrpc": "2.0",
                    "id": 2,
                    "method": "tools/call",
                    "params": {
                        "name": "translator_translate",
                        "arguments": {
                            "prompt": "make the boss attack look better",
                            "harness": "omp",
                            "adapter": "xml"
                        }
                    }
                })),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::OK);
        let call_resp = parse_json(&bytes);
        let text = call_resp["result"]["content"][0]["text"].as_str().unwrap();
        let tr: Value = serde_json::from_str(text).unwrap();
        assert_eq!(tr["domain_catalog"]["unique_terms"], json!(500));
        assert!(tr["translated_prompt"].as_str().unwrap().contains("<task_schema"));

        let (st, bytes) = http
            .call(
                "POST",
                "/mcp",
                Some(json!({
                    "jsonrpc": "2.0",
                    "id": 3,
                    "method": "tools/call",
                    "params": {
                        "name": "git_checkpoint",
                        "arguments": {"action": "create", "label": "mcp-cp"}
                    }
                })),
                None,
            )
            .await;
        assert_eq!(st, StatusCode::OK);
        let cp_resp = parse_json(&bytes);
        let cp_val: Value =
            serde_json::from_str(cp_resp["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
        assert!(cp_val["ref_name"]
            .as_str()
            .unwrap()
            .starts_with("refs/deepmodebot/checkpoints/mcp-cp-"));

        let _ = fs::remove_dir_all(&repo);
    }
}
