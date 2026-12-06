use crate::api::{json_resp, json_ser, Server};
use crate::config;
use crate::evals;
use crate::orchestrator::RunInput;
use crate::store::RunFilter;
use axum::body::{to_bytes, Body};
use axum::extract::{Path as AxumPath, Query, State};
use axum::http::{Method, StatusCode};
use axum::response::sse::{Event, Sse};
use axum::response::{IntoResponse, Response};
use serde::Deserialize;
use serde_json::{json, Map, Value};
use std::collections::HashMap;
use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;
use tokio::io::{AsyncBufRead, AsyncBufReadExt, AsyncReadExt, AsyncWrite, AsyncWriteExt};
use tokio::sync::mpsc;
use tokio_stream::wrappers::ReceiverStream;

// --- LangSmith Sandbox v2 API ---

pub async fn handle_sandboxes_root(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    match method {
        Method::GET => json_resp(StatusCode::OK, json!({"sandboxes": srv.sandbox.list()})),
        Method::POST => {
            let raw = match to_bytes(body, 2 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            #[derive(Default, Deserialize)]
            struct CreateSb {
                #[serde(default)]
                name: String,
                #[serde(default)]
                tier: String,
                #[serde(default)]
                repo_root: String,
                #[serde(default)]
                thread_id: String,
                #[serde(default)]
                proxy_rules: Option<HashMap<String, HashMap<String, String>>>,
            }
            let mut req: CreateSb = match serde_json::from_slice(&raw) {
                Ok(r) => r,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            if req.tier != "ssh" {
                match srv.resolve_repo_root(&req.repo_root) {
                    Ok(r) => req.repo_root = r,
                    Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
                }
            }
            match srv
                .sandbox
                .create(
                    &req.name,
                    &req.tier,
                    &req.repo_root,
                    &req.thread_id,
                    req.proxy_rules,
                )
                .await
            {
                Ok(sb) => json_ser(StatusCode::CREATED, &sb),
                Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
            }
        }
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET or POST required"}),
        ),
    }
}

pub async fn handle_sandbox_by_name(
    State(srv): State<Arc<Server>>,
    method: Method,
    AxumPath(name): AxumPath<String>,
) -> Response<Body> {
    match method {
        Method::GET => match srv.sandbox.get(&name) {
            Some(sb) => json_ser(StatusCode::OK, &sb),
            None => json_resp(StatusCode::NOT_FOUND, json!({"error": "sandbox not found"})),
        },
        Method::DELETE => {
            let _ = srv.sandbox.delete(&name).await;
            json_resp(StatusCode::OK, json!({"deleted": name}))
        }
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET or DELETE required"}),
        ),
    }
}

pub async fn handle_sandbox_execute(
    State(srv): State<Arc<Server>>,
    AxumPath(name): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    let raw = match to_bytes(body, 2 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    #[derive(Default, Deserialize)]
    struct ExecReq {
        #[serde(default)]
        command: String,
        #[serde(default)]
        timeout: u64,
    }
    let req: ExecReq = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    match srv
        .sandbox
        .execute(&name, &req.command, Duration::from_secs(req.timeout))
        .await
    {
        Ok(res) => json_ser(StatusCode::OK, &res),
        Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    }
}

// --- Streamable HTTP /mcp & Ultra-Low-RAM Stdio MCP JSON-RPC 2.0 ---

#[derive(Debug, Default, Deserialize)]
pub struct RpcRequest {
    #[serde(default)]
    pub jsonrpc: String,
    #[serde(default)]
    pub id: Option<Value>,
    #[serde(default)]
    pub method: String,
    #[serde(default)]
    pub params: Value,
}

pub fn mcp_tool_definitions() -> Value {
    json!([
        {
            "name": "thread_create",
            "description": "Create a durable Deepmode Studio thread with optional isolated git worktree sandbox.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "harness": {"type": "string", "description": "auto|agy|claude|codex|omp|direct"},
                    "model": {"type": "string"},
                    "repo_root": {"type": "string"},
                    "sandbox_tier": {"type": "string", "description": "worktree|docker|none"}
                }
            }
        },
        {
            "name": "thread_run",
            "description": "Run a guarded turn on a durable thread using user subscription CLIs or omp OAuth/Maven providers.",
            "inputSchema": {
                "type": "object",
                "required": ["thread_id", "prompt"],
                "properties": {
                    "thread_id": {"type": "string"},
                    "prompt": {"type": "string"},
                    "harness": {"type": "string"},
                    "model": {"type": "string"},
                    "force_code_gates": {"type": "boolean"}
                }
            }
        },
        {
            "name": "thread_fork",
            "description": "Time-travel fork an existing thread (optionally switching harness or model).",
            "inputSchema": {
                "type": "object",
                "required": ["thread_id"],
                "properties": {
                    "thread_id": {"type": "string"},
                    "checkpoint_id": {"type": "string"},
                    "harness": {"type": "string"},
                    "model": {"type": "string"}
                }
            }
        },
        {
            "name": "trace_query",
            "description": "Query local LangSmith/Deepmode Studio traces with optional FTS5 full-text search.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "query": {"type": "string"},
                    "thread_id": {"type": "string"},
                    "harness": {"type": "string"},
                    "limit": {"type": "integer"}
                }
            }
        },
        {
            "name": "providers_list",
            "description": "List connected omp OAuth, custom models.yml (Maven/Spark/Qwen), and local Deepmode Studio providers (secrets redacted).",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "connected_only": {"type": "boolean"}
                }
            }
        },
        {
            "name": "sandbox_exec",
            "description": "Run a shell command inside a named local Deepmode sandbox.",
            "inputSchema": {
                "type": "object",
                "required": ["name", "command"],
                "properties": {
                    "name": {"type": "string"},
                    "command": {"type": "string"}
                }
            }
        }
    ])
}

pub async fn handle_mcp_http(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    if method != Method::POST {
        return json_resp(
            StatusCode::OK,
            json!({
                "name": "deepmodebot-studio",
                "protocol": "mcp-streamable-http",
                "tools": mcp_tool_definitions()
            }),
        );
    }
    let raw = match to_bytes(body, 8 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let req: RpcRequest = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    if req.id.is_none() && req.method.starts_with("notifications/") {
        return Response::builder()
            .status(StatusCode::ACCEPTED)
            .body(Body::empty())
            .expect("valid http response");
    }
    let resp = dispatch_mcp_with_loader(req, || Ok(srv.clone())).await;
    json_resp(StatusCode::OK, resp)
}

pub const MAX_STDIO_FRAME_BYTES: usize = 16 << 20;
const MAX_STDIO_HEADERS: usize = 64;

#[derive(Debug, Copy, Clone, Eq, PartialEq)]
enum StdioFraming {
    Ndjson,
    ContentLength,
}

fn parse_content_length_header(line: &str) -> Option<Result<usize, std::num::ParseIntError>> {
    const PREFIX: &[u8] = b"content-length:";
    let bytes = line.as_bytes();
    if bytes.len() >= PREFIX.len() && bytes[..PREFIX.len()].eq_ignore_ascii_case(PREFIX) {
        Some(line[PREFIX.len()..].trim().parse::<usize>())
    } else {
        None
    }
}

async fn read_bounded_line<R: AsyncBufRead + Unpin>(
    reader: &mut R,
    buf: &mut Vec<u8>,
    max_bytes: usize,
) -> std::io::Result<usize> {
    buf.clear();
    loop {
        let available = reader.fill_buf().await?;
        if available.is_empty() {
            return Ok(buf.len());
        }
        if let Some(pos) = available.iter().position(|&b| b == b'\n') {
            let take = pos + 1;
            if buf.len().saturating_add(take) > max_bytes {
                reader.consume(take);
                return Err(std::io::Error::new(
                    std::io::ErrorKind::InvalidData,
                    format!("stdio line exceeds {max_bytes} byte limit"),
                ));
            }
            buf.extend_from_slice(&available[..take]);
            reader.consume(take);
            return Ok(buf.len());
        }
        let avail_len = available.len();
        if buf.len().saturating_add(avail_len) > max_bytes {
            reader.consume(avail_len);
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidData,
                format!("stdio line exceeds {max_bytes} byte limit"),
            ));
        }
        buf.extend_from_slice(available);
        reader.consume(avail_len);
    }
}

async fn read_stdio_frame<R: AsyncBufRead + Unpin>(
    reader: &mut R,
    max_bytes: usize,
) -> std::io::Result<Option<(Vec<u8>, StdioFraming)>> {
    let mut line_buf = Vec::new();
    loop {
        let n = read_bounded_line(reader, &mut line_buf, max_bytes).await?;
        if n == 0 {
            return Ok(None);
        }
        let line_str = std::str::from_utf8(&line_buf)
            .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
        let trimmed = line_str.trim();
        if trimmed.is_empty() {
            continue;
        }
        // Check Content-Length header framing (LSP / MCP Content-Length)
        if let Some(parsed_len) = parse_content_length_header(trimmed) {
            let mut content_len = parsed_len.map_err(|_| {
                std::io::Error::new(std::io::ErrorKind::InvalidData, "invalid Content-Length header")
            })?;
            let mut header_count = 1usize;
            // Read remaining headers until blank line
            loop {
                let hn = read_bounded_line(reader, &mut line_buf, max_bytes).await?;
                if hn == 0 {
                    return Ok(None);
                }
                let hstr = std::str::from_utf8(&line_buf)
                    .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
                let htrim = hstr.trim();
                if htrim.is_empty() {
                    break;
                }
                header_count += 1;
                if header_count > MAX_STDIO_HEADERS {
                    return Err(std::io::Error::new(
                        std::io::ErrorKind::InvalidData,
                        "too many stdio frame headers",
                    ));
                }
                if let Some(next_len) = parse_content_length_header(htrim) {
                    content_len = next_len.map_err(|_| {
                        std::io::Error::new(
                            std::io::ErrorKind::InvalidData,
                            "invalid Content-Length header",
                        )
                    })?;
                }
            }
            if content_len == 0 {
                continue;
            }
            if content_len > max_bytes {
                return Err(std::io::Error::new(
                    std::io::ErrorKind::InvalidData,
                    format!("stdio Content-Length {content_len} exceeds {max_bytes} byte limit"),
                ));
            }
            let mut buf = vec![0u8; content_len];
            reader.read_exact(&mut buf).await?;
            return Ok(Some((buf, StdioFraming::ContentLength)));
        }
        // Otherwise NDJSON single-line framing
        return Ok(Some((trimmed.as_bytes().to_vec(), StdioFraming::Ndjson)));
    }
}

async fn write_stdio_frame<W: AsyncWrite + Unpin>(
    writer: &mut W,
    payload: &Value,
    framing: StdioFraming,
) -> std::io::Result<()> {
    let bytes = serde_json::to_vec(payload).unwrap_or_else(|_| b"{}".to_vec());
    match framing {
        StdioFraming::ContentLength => {
            let header = format!("Content-Length: {}\r\n\r\n", bytes.len());
            writer.write_all(header.as_bytes()).await?;
            writer.write_all(&bytes).await?;
        }
        StdioFraming::Ndjson => {
            writer.write_all(&bytes).await?;
            writer.write_all(b"\n").await?;
        }
    }
    writer.flush().await
}

/// Ultra-low-RAM stdio MCP loop: answers `initialize`, `ping`, and `tools/list` without
/// opening SQLite, parsing `catalog.json`, or creating HTTP clients. `loader` runs lazily
/// on the first `tools/call`! Supports BOTH NDJSON and Content-Length framing automatically.
pub async fn serve_stdio_mcp_lazy<R, W, F>(
    mut reader: R,
    mut writer: W,
    mut loader: F,
) -> Result<(), String>
where
    R: AsyncBufRead + Unpin,
    W: AsyncWrite + Unpin,
    F: FnMut() -> Result<Arc<Server>, String>,
{
    let mut cached_srv: Option<Arc<Server>> = None;
    loop {
        let frame = read_stdio_frame(&mut reader, MAX_STDIO_FRAME_BYTES)
            .await
            .map_err(|e| format!("stdio read: {e}"))?;
        let Some((raw, framing)) = frame else {
            break;
        };
        let Ok(req) = serde_json::from_slice::<RpcRequest>(&raw) else {
            continue;
        };
        if req.id.is_none() && req.method.starts_with("notifications/") {
            continue;
        }
        let resp = dispatch_mcp_with_loader(req, || {
            if let Some(s) = &cached_srv {
                return Ok(s.clone());
            }
            let s = loader()?;
            cached_srv = Some(s.clone());
            Ok(s)
        })
        .await;
        write_stdio_frame(&mut writer, &resp, framing)
            .await
            .map_err(|e| format!("stdio write: {e}"))?;
    }
    Ok(())
}

impl Server {
    pub async fn serve_stdio_mcp<R, W>(
        self: &Arc<Self>,
        reader: R,
        writer: W,
    ) -> Result<(), String>
    where
        R: AsyncBufRead + Unpin,
        W: AsyncWrite + Unpin,
    {
        let srv = self.clone();
        serve_stdio_mcp_lazy(reader, writer, move || Ok(srv.clone())).await
    }
}

async fn dispatch_mcp_with_loader<F>(req: RpcRequest, mut load_srv: F) -> Value
where
    F: FnMut() -> Result<Arc<Server>, String>,
{
    let id = req.id.clone().unwrap_or(Value::Null);
    let ok = |res: Value| json!({"jsonrpc": "2.0", "id": id, "result": res});
    let fail = |code: i32, msg: &str| {
        json!({"jsonrpc": "2.0", "id": id, "error": {"code": code, "message": msg}})
    };

    match req.method.as_str() {
        "initialize" => ok(json!({
            "protocolVersion": "2025-11-25",
            "serverInfo": {"name": "deepmodebot-studio", "version": dmb_core::VERSION},
            "capabilities": {"tools": {}}
        })),
        "ping" => ok(json!({})),
        "tools/list" => ok(json!({"tools": mcp_tool_definitions()})),
        "tools/call" => {
            let name = req
                .params
                .get("name")
                .and_then(|v| v.as_str())
                .unwrap_or("");
            if name.is_empty() {
                return fail(-32602, "missing tool name");
            }
            let args = req
                .params
                .get("arguments")
                .and_then(|v| v.as_object())
                .cloned()
                .unwrap_or_default();
            let srv = match load_srv() {
                Ok(s) => s,
                Err(e) => {
                    return ok(json!({
                        "isError": true,
                        "content": [{"type": "text", "text": e}]
                    }));
                }
            };
            match call_mcp_tool(&srv, name, &args).await {
                Ok(val) => {
                    let pretty =
                        serde_json::to_string_pretty(&val).unwrap_or_else(|_| val.to_string());
                    ok(json!({"content": [{"type": "text", "text": pretty}]}))
                }
                Err(e) => ok(json!({
                    "isError": true,
                    "content": [{"type": "text", "text": e}]
                })),
            }
        }
        other => fail(-32601, &format!("method not found: {other}")),
    }
}

async fn call_mcp_tool(
    srv: &Arc<Server>,
    name: &str,
    args: &Map<String, Value>,
) -> Result<Value, String> {
    let get_str = |k: &str| -> String {
        args.get(k)
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string()
    };
    match name {
        "thread_create" => {
            let tier = get_str("sandbox_tier");
            let requested_repo = get_str("repo_root");
            let repo_root = if tier == "ssh" {
                requested_repo
            } else {
                srv.resolve_repo_root(&requested_repo)?
            };
            let t = srv
                .orchestrator
                .create_thread(
                    "deepmode-worker",
                    &get_str("harness"),
                    &get_str("model"),
                    &repo_root,
                    &tier,
                    Value::Null,
                )
                .await?;
            serde_json::to_value(t).map_err(|e| e.to_string())
        }
        "thread_run" => {
            let force = args
                .get("force_code_gates")
                .and_then(|v| v.as_bool())
                .unwrap_or(false);
            let run = srv
                .orchestrator
                .execute_run(
                    &get_str("thread_id"),
                    RunInput {
                        prompt: get_str("prompt"),
                        harness: get_str("harness"),
                        model: get_str("model"),
                        force_code_gates: force,
                        ..Default::default()
                    },
                )
                .await?;
            serde_json::to_value(run).map_err(|e| e.to_string())
        }
        "thread_fork" => {
            let child = srv
                .orchestrator
                .fork_thread(
                    &get_str("thread_id"),
                    &get_str("checkpoint_id"),
                    &get_str("harness"),
                    &get_str("model"),
                )
                .await?;
            serde_json::to_value(child).map_err(|e| e.to_string())
        }
        "trace_query" => {
            let limit = args
                .get("limit")
                .and_then(|v| v.as_i64())
                .filter(|&n| n > 0)
                .unwrap_or(50) as i32;
            let runs = srv.store.list_runs(RunFilter {
                query: get_str("query"),
                thread_id: get_str("thread_id"),
                harness: get_str("harness"),
                limit,
                ..Default::default()
            })?;
            serde_json::to_value(runs).map_err(|e| e.to_string())
        }
        "providers_list" => {
            let conn_only = args
                .get("connected_only")
                .and_then(|v| v.as_bool())
                .unwrap_or(false);
            let list = srv.providers.list_summaries(conn_only);
            serde_json::to_value(list).map_err(|e| e.to_string())
        }
        "sandbox_exec" => {
            let res = srv
                .sandbox
                .execute(&get_str("name"), &get_str("command"), Duration::from_secs(120))
                .await?;
            serde_json::to_value(res).map_err(|e| e.to_string())
        }
        other => Err(format!("unknown tool \"{other}\"")),
    }
}

// --- Deepmode Studio Control Plane API (/api/studio/*) ---

pub async fn handle_studio_stats(State(srv): State<Arc<Server>>) -> Response<Body> {
    let st = srv.store.stats().unwrap_or_default();
    let cfg = srv.cfg.read().unwrap_or_else(|e| e.into_inner()).clone();
    json_resp(
        StatusCode::OK,
        json!({
            "stats": st,
            "bind_addr": cfg.bind_addr,
            "db_path": cfg.db_path,
            "omp_agent_dir": cfg.omp_agent_dir,
            "omp_db_connected": !srv.providers.omp_db_path.is_empty(),
            "ca_bundle": cfg.ca_bundle,
            "use_subscription": cfg.use_subscription,
            "connected_providers": srv.providers.list_summaries(true).len(),
            "total_providers": srv.providers.registry.provider_count(),
        }),
    )
}

pub async fn handle_studio_providers(
    State(srv): State<Arc<Server>>,
    Query(q): Query<HashMap<String, String>>,
) -> Response<Body> {
    let connected_only = matches!(
        q.get("connected").map(String::as_str),
        Some("true") | Some("1")
    );
    let needle = q
        .get("q")
        .map(|s| s.trim().to_lowercase())
        .unwrap_or_default();
    let mut all = srv.providers.list_summaries(connected_only);
    if !needle.is_empty() {
        all.retain(|p| {
            p.id.to_lowercase().contains(&needle) || p.name.to_lowercase().contains(&needle)
        });
    }
    let total = all.len();
    json_resp(StatusCode::OK, json!({"providers": all, "total": total}))
}

pub async fn handle_studio_provider_login(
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
    let raw = match to_bytes(body, 1 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    #[derive(Deserialize)]
    struct LoginReq {
        #[serde(default)]
        provider: String,
    }
    let req: LoginReq = match serde_json::from_slice::<LoginReq>(&raw) {
        Ok(r) if !r.provider.is_empty() => r,
        _ => return json_resp(StatusCode::BAD_REQUEST, json!({"error": "provider required"})),
    };
    match srv.oauth.start_login(&req.provider).await {
        Ok(sess) => json_ser(StatusCode::OK, &sess),
        Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    }
}

pub async fn handle_studio_provider_login_status(
    State(srv): State<Arc<Server>>,
    Query(q): Query<HashMap<String, String>>,
) -> Response<Body> {
    let id = q.get("session_id").cloned().unwrap_or_default();
    match srv.oauth.get(&id) {
        Some(sess) => json_ser(StatusCode::OK, &sess),
        None => json_resp(StatusCode::NOT_FOUND, json!({"error": "session not found"})),
    }
}

pub async fn handle_studio_provider_login_code(
    State(srv): State<Arc<Server>>,
    body: Body,
) -> Response<Body> {
    let raw = match to_bytes(body, 1 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    #[derive(Deserialize)]
    struct CodeReq {
        #[serde(default)]
        session_id: String,
        #[serde(default)]
        code: String,
    }
    let req: CodeReq = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    match srv
        .oauth
        .complete_manual_code(&req.session_id, &req.code)
        .await
    {
        Ok(()) => json_resp(StatusCode::OK, json!({"status": "complete"})),
        Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    }
}

pub async fn handle_studio_provider_apikey(
    State(srv): State<Arc<Server>>,
    body: Body,
) -> Response<Body> {
    let raw = match to_bytes(body, 1 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    #[derive(Deserialize)]
    struct KeyReq {
        #[serde(default)]
        provider: String,
        #[serde(default)]
        api_key: String,
    }
    let req: KeyReq = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    match srv.oauth.save_api_key(&req.provider, &req.api_key) {
        Ok(()) => json_resp(StatusCode::OK, json!({"ok": true, "provider": req.provider})),
        Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    }
}

pub async fn handle_studio_harnesses(State(srv): State<Arc<Server>>) -> Response<Body> {
    let cfg = srv.cfg.read().unwrap_or_else(|e| e.into_inner()).clone();
    json_resp(
        StatusCode::OK,
        json!({
            "harnesses": srv.harness.detect_all(),
            "priority": cfg.harness_priority,
            "allowed": cfg.allowed_harnesses,
        }),
    )
}

pub async fn handle_studio_config(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    if method == Method::POST || method == Method::PUT {
        let raw = match to_bytes(body, 1 << 20).await {
            Ok(b) => b,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        };
        #[derive(Deserialize)]
        struct ConfigPatch {
            #[serde(default)]
            allowed_harnesses: Vec<String>,
            #[serde(default)]
            harness_priority: Vec<String>,
            #[serde(default)]
            default_harness: String,
            #[serde(default)]
            default_sandbox: String,
            #[serde(default)]
            use_subscription: Option<bool>,
        }
        let patch: ConfigPatch = match serde_json::from_slice(&raw) {
            Ok(p) => p,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        };
        let snap = {
            let mut cfg = srv.cfg.write().unwrap_or_else(|e| e.into_inner());
            if !patch.allowed_harnesses.is_empty() {
                cfg.allowed_harnesses = patch.allowed_harnesses;
            }
            if !patch.harness_priority.is_empty() {
                cfg.harness_priority = patch.harness_priority;
            }
            if !patch.default_harness.is_empty() {
                cfg.default_harness = patch.default_harness;
            }
            if !patch.default_sandbox.is_empty() {
                cfg.default_sandbox = patch.default_sandbox;
            }
            if let Some(us) = patch.use_subscription {
                cfg.use_subscription = us;
            }
            cfg.clone()
        };
        let _ = config::save_user_config(&snap);
    }
    let mut cur = srv.cfg.read().unwrap_or_else(|e| e.into_inner()).clone();
    if !cur.auth_token.is_empty() {
        cur.auth_token = "[REDACTED]".to_string();
    }
    for v in cur.extra_env.values_mut() {
        *v = "[REDACTED]".to_string();
    }
    json_ser(StatusCode::OK, &cur)
}

pub async fn handle_studio_gates(
    State(srv): State<Arc<Server>>,
    Query(q): Query<HashMap<String, String>>,
) -> Response<Body> {
    let tid = q.get("thread_id").cloned().unwrap_or_default();
    match srv.store.list_gate_verdicts(&tid, 100) {
        Ok(list) => json_resp(StatusCode::OK, json!({"verdicts": list})),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_studio_quotas(State(srv): State<Arc<Server>>) -> Response<Body> {
    let list = srv.store.list_quota_events(100).unwrap_or_default();
    json_resp(StatusCode::OK, json!({"events": list}))
}

pub async fn handle_studio_experiments(State(srv): State<Arc<Server>>) -> Response<Body> {
    let list = srv.store.list_experiments().unwrap_or_default();
    json_resp(StatusCode::OK, json!({"experiments": list}))
}

pub async fn handle_studio_eval_run(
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
    let spec: evals::RunSpec = match serde_json::from_slice(&raw) {
        Ok(s) => s,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    match srv.evals.run_dataset(spec).await {
        Ok(exp) => json_ser(StatusCode::OK, &exp),
        Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    }
}

pub async fn handle_studio_thread_diff(
    State(srv): State<Arc<Server>>,
    AxumPath(tid): AxumPath<String>,
) -> Response<Body> {
    let t = match srv.store.get_thread(&tid) {
        Ok(Some(t)) => t,
        _ => return json_resp(StatusCode::NOT_FOUND, json!({"error": "thread not found"})),
    };
    let diff = srv.sandbox.diff(&t.worktree_path, &t.base_commit);
    json_resp(
        StatusCode::OK,
        json!({
            "thread_id": t.thread_id,
            "base_commit": t.base_commit,
            "worktree": t.worktree_path,
            "diff": diff
        }),
    )
}

pub async fn handle_studio_global_sse(State(srv): State<Arc<Server>>) -> Response<Body> {
    let mut sub = srv.orchestrator.subscribe("*");
    let (tx, rx) = mpsc::channel::<Result<Event, Infallible>>(64);
    tokio::spawn(async move {
        while let Some(ev) = sub.rx.recv().await {
            let raw = serde_json::to_string(ev.as_ref()).unwrap_or_else(|_| "{}".to_string());
            if tx
                .send(Ok(Event::default().event(ev.event.as_str()).data(raw)))
                .await
                .is_err()
            {
                break;
            }
        }
    });
    Sse::new(ReceiverStream::new(rx))
        .keep_alive(axum::response::sse::KeepAlive::new())
        .into_response()
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Cursor;
    use tokio::io::BufReader;

    #[tokio::test]
    async fn stdio_bounded_reader_rejects_oversized_lines_and_headers() {
        let oversized_line = format!("{}\n", "x".repeat(256));
        let mut cursor = Cursor::new(oversized_line.as_bytes());
        let err = read_stdio_frame(&mut cursor, 128)
            .await
            .expect_err("oversized NDJSON line must fail closed");
        assert_eq!(err.kind(), std::io::ErrorKind::InvalidData);

        let oversized_cl = "Content-Length: 512\r\n\r\nhello";
        let mut cursor_cl = Cursor::new(oversized_cl.as_bytes());
        let err_cl = read_stdio_frame(&mut cursor_cl, 128)
            .await
            .expect_err("oversized Content-Length frame must fail closed");
        assert_eq!(err_cl.kind(), std::io::ErrorKind::InvalidData);
    }

    #[test]
    fn stdio_loop_does_not_block_current_thread_runtime() {
        let rt = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .unwrap();
        rt.block_on(async {
            let (mut client_in, server_in) = tokio::io::duplex(4096);
            let (server_out, _client_out) = tokio::io::duplex(4096);

            let srv_task = tokio::spawn(async move {
                serve_stdio_mcp_lazy(BufReader::new(server_in), server_out, || {
                    Err("lazy boot should not run".to_string())
                })
                .await
            });

            // While serve_stdio_mcp_lazy is parked awaiting stdin on this single-threaded runtime,
            // another async task MUST still be scheduled and finish immediately.
            let (tx, rx) = tokio::sync::oneshot::channel();
            tokio::spawn(async move {
                tokio::task::yield_now().await;
                let _ = tx.send(42u32);
            });
            let val = tokio::time::timeout(Duration::from_secs(2), rx)
                .await
                .expect("single-threaded runtime must not stall while waiting on stdio")
                .unwrap();
            assert_eq!(val, 42);

            client_in
                .write_all(b"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n")
                .await
                .unwrap();
            drop(client_in);
            srv_task.await.unwrap().unwrap();
        });
    }
}
