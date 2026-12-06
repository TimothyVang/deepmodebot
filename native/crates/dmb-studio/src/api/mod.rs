pub mod analytics_prompts;
pub mod langgraph;
pub mod langsmith;
pub mod memory_rules;
pub mod sandbox_mcp;

use crate::arena;
use crate::config::RuntimeConfig;
use crate::evals;
use crate::guard;
use crate::harness;
use crate::mcpclient;
use crate::orchestrator;
use crate::providers;
use crate::sandbox;
use crate::store::Store;
use axum::body::Body;
use axum::extract::State;
use axum::http::{HeaderName, HeaderValue, Method, Request, Response, StatusCode};
use axum::middleware::{self, Next};
use axum::response::IntoResponse;
use axum::routing::{any, get, post};
use axum::Router;
use serde_json::{json, Value};
use std::path::{Path, PathBuf};
use std::sync::{Arc, RwLock};
use url::Url;

pub const EMBEDDED_INDEX_HTML: &str = include_str!("../../data/index.html");

pub struct Server {
    pub cfg: Arc<RwLock<RuntimeConfig>>,
    pub store: Arc<Store>,
    pub providers: Arc<providers::Pool>,
    pub oauth: Arc<providers::OAuthManager>,
    pub harness: Arc<harness::Manager>,
    pub guard: Arc<guard::Engine>,
    pub sandbox: Arc<sandbox::Manager>,
    pub orchestrator: Arc<orchestrator::Engine>,
    pub evals: Arc<evals::Runner>,
    pub arena: Arc<arena::Manager>,
    pub mcp_bridge: Arc<mcpclient::Bridge>,
}

impl Server {
    #[allow(clippy::too_many_arguments)]
    pub fn new(
        cfg: Arc<RwLock<RuntimeConfig>>,
        store: Arc<Store>,
        pool: Arc<providers::Pool>,
        oauth: Arc<providers::OAuthManager>,
        harness_mgr: Arc<harness::Manager>,
        guard_eng: Arc<guard::Engine>,
        sandbox_mgr: Arc<sandbox::Manager>,
        orch: Arc<orchestrator::Engine>,
        evals_runner: Arc<evals::Runner>,
    ) -> Arc<Self> {
        let bridge = harness_mgr.mcp_bridge.clone();
        let arena_mgr = Arc::new(arena::Manager::new(
            store.clone(),
            orch.clone(),
            sandbox_mgr.clone(),
        ));
        Arc::new(Self {
            cfg,
            store,
            providers: pool,
            oauth,
            harness: harness_mgr,
            guard: guard_eng,
            sandbox: sandbox_mgr,
            orchestrator: orch,
            evals: evals_runner,
            arena: arena_mgr,
            mcp_bridge: bridge,
        })
    }

    pub fn router(self: Arc<Self>) -> Router {
        let state = self.clone();
        let app = Router::new()
            // 1. LangSmith Observability, Evals & OTLP Wire API
            .route("/info", get(langsmith::handle_langsmith_info))
            .route("/api/v1/info", get(langsmith::handle_langsmith_info))
            .route("/runs/batch", any(langsmith::handle_runs_batch))
            .route("/api/v1/runs/batch", any(langsmith::handle_runs_batch))
            .route("/runs/multipart", any(langsmith::handle_runs_multipart))
            .route("/api/v1/runs/multipart", any(langsmith::handle_runs_multipart))
            .route("/runs/query", any(langsmith::handle_runs_query))
            .route("/api/v1/runs/query", any(langsmith::handle_runs_query))
            .route("/runs", any(langsmith::handle_runs_root))
            .route("/api/v1/runs", any(langsmith::handle_runs_root))
            .route("/runs/:id", any(langsmith::handle_run_by_id))
            .route("/api/v1/runs/:id", any(langsmith::handle_run_by_id))
            .route("/sessions", any(langsmith::handle_sessions))
            .route("/api/v1/sessions", any(langsmith::handle_sessions))
            .route("/datasets", any(langsmith::handle_datasets))
            .route("/api/v1/datasets", any(langsmith::handle_datasets))
            .route("/examples", any(langsmith::handle_examples))
            .route("/api/v1/examples", any(langsmith::handle_examples))
            .route("/feedback", any(langsmith::handle_feedback))
            .route("/api/v1/feedback", any(langsmith::handle_feedback))
            .route("/v1/traces", post(langsmith::handle_otlp_traces))
            // 2. LangGraph Agent Server Wire API + Health
            .route("/ok", get(handle_health))
            .route("/health", get(handle_health))
            .route("/assistants/search", any(langgraph::handle_assistants_search))
            .route("/assistants", any(langgraph::handle_assistants_search))
            .route("/threads/search", any(langgraph::handle_threads_search))
            .route("/threads", any(langgraph::handle_threads_root))
            .route("/threads/:id", any(langgraph::handle_thread_by_id))
            .route("/threads/:id/state", any(langgraph::handle_thread_state))
            .route("/threads/:id/history", any(langgraph::handle_thread_history))
            .route("/threads/:id/copy", any(langgraph::handle_thread_copy))
            .route("/threads/:id/runs", any(langgraph::handle_thread_runs))
            .route("/threads/:id/runs/wait", post(langgraph::handle_thread_runs_wait))
            .route("/threads/:id/runs/stream", post(langgraph::handle_thread_runs_stream))
            .route(
                "/threads/:id/runs/:run_id/cancel",
                any(langgraph::handle_thread_run_cancel),
            )
            .route("/threads/:id/steer", any(memory_rules::handle_thread_steer))
            .route("/store/items", any(langgraph::handle_store_items))
            .route("/store", any(langgraph::handle_store_items))
            .route("/crons", any(langgraph::handle_crons))
            .route("/prompts", any(analytics_prompts::handle_studio_prompts))
            // 3. LangSmith Sandbox v2 API
            .route(
                "/api/v2/sandboxes/boxes",
                any(sandbox_mcp::handle_sandboxes_root),
            )
            .route(
                "/api/v2/sandboxes/boxes/:name",
                any(sandbox_mcp::handle_sandbox_by_name),
            )
            .route(
                "/api/v2/sandboxes/boxes/:name/execute",
                post(sandbox_mcp::handle_sandbox_execute),
            )
            // 4. OpenAI-Compatible Local Provider Gateway
            .route("/v1/models", get(langgraph::handle_openai_models))
            .route("/v1/chat/completions", any(langgraph::handle_openai_chat))
            .route("/v1/responses", any(langgraph::handle_openai_responses))
            // 5. Streamable HTTP MCP Endpoint
            .route("/mcp", any(sandbox_mcp::handle_mcp_http))
            // 6. Deepmode Studio Control Plane API (+ short /api/* aliases)
            .route("/api/studio/stats", get(sandbox_mcp::handle_studio_stats))
            .route(
                "/api/studio/providers",
                get(sandbox_mcp::handle_studio_providers),
            )
            .route("/api/providers", get(sandbox_mcp::handle_studio_providers))
            .route(
                "/api/studio/providers/login",
                any(sandbox_mcp::handle_studio_provider_login),
            )
            .route(
                "/api/studio/providers/login/status",
                get(sandbox_mcp::handle_studio_provider_login_status),
            )
            .route(
                "/api/studio/providers/login/code",
                post(sandbox_mcp::handle_studio_provider_login_code),
            )
            .route(
                "/api/studio/providers/apikey",
                post(sandbox_mcp::handle_studio_provider_apikey),
            )
            .route(
                "/api/studio/harnesses",
                get(sandbox_mcp::handle_studio_harnesses),
            )
            .route("/api/harnesses", get(sandbox_mcp::handle_studio_harnesses))
            .route("/api/studio/config", any(sandbox_mcp::handle_studio_config))
            .route("/api/studio/gates", get(sandbox_mcp::handle_studio_gates))
            .route("/api/studio/quotas", get(sandbox_mcp::handle_studio_quotas))
            .route(
                "/api/studio/experiments",
                get(sandbox_mcp::handle_studio_experiments),
            )
            .route(
                "/api/studio/evals/run",
                any(sandbox_mcp::handle_studio_eval_run),
            )
            .route("/api/evals", get(sandbox_mcp::handle_studio_experiments))
            .route("/api/evals/run", any(sandbox_mcp::handle_studio_eval_run))
            .route(
                "/api/studio/threads/:id/diff",
                get(sandbox_mcp::handle_studio_thread_diff),
            )
            .route("/api/studio/memory", get(memory_rules::handle_studio_memory))
            .route("/api/memory", get(memory_rules::handle_studio_memory))
            .route("/api/studio/sim", get(memory_rules::handle_studio_sim))
            .route("/api/studio/rules", get(memory_rules::handle_studio_rules))
            .route("/api/rules", get(memory_rules::handle_studio_rules))
            .route(
                "/api/studio/rules/decide",
                any(analytics_prompts::handle_studio_rules_decide),
            )
            .route(
                "/api/studio/prompts",
                any(analytics_prompts::handle_studio_prompts),
            )
            .route(
                "/api/studio/analytics",
                get(analytics_prompts::handle_studio_analytics),
            )
            .route(
                "/api/analytics",
                get(analytics_prompts::handle_studio_analytics),
            )
            .route(
                "/api/studio/arena",
                any(analytics_prompts::handle_arena_root),
            )
            .route("/api/arena", any(analytics_prompts::handle_arena_root))
            .route(
                "/api/studio/arena/run",
                post(analytics_prompts::handle_arena_root),
            )
            .route("/api/arena/run", post(analytics_prompts::handle_arena_root))
            .route(
                "/api/studio/arena/:id",
                get(analytics_prompts::handle_arena_get),
            )
            .route("/api/arena/:id", get(analytics_prompts::handle_arena_get))
            .route(
                "/api/studio/arena/:id/merge",
                post(analytics_prompts::handle_arena_merge),
            )
            .route(
                "/api/arena/:id/merge",
                post(analytics_prompts::handle_arena_merge),
            )
            .route("/api/sandbox", any(sandbox_mcp::handle_sandboxes_root))
            .route(
                "/api/studio/mcp/servers",
                get(analytics_prompts::handle_studio_mcp_servers),
            )
            .route(
                "/api/studio/mcp/tools",
                get(analytics_prompts::handle_studio_mcp_tools),
            )
            .route(
                "/api/studio/mcp/call",
                any(analytics_prompts::handle_studio_mcp_call),
            )
            .route("/api/studio/events", get(sandbox_mcp::handle_studio_global_sse))
            .route(
                "/webhooks/:source",
                any(memory_rules::handle_channel_webhook),
            )
            // 7. Embedded Deepmode Studio Web UI
            .route("/", get(handle_index_html))
            .route("/index.html", get(handle_index_html))
            .with_state(state.clone());

        app.layer(middleware::from_fn_with_state(state, cors_and_auth_middleware))
    }

    pub fn resolve_repo_root(&self, requested: &str) -> Result<String, String> {
        let base = self.cfg.read().unwrap_or_else(|e| e.into_inner()).repo_root.trim().to_string();
        let req = requested.trim();
        if req.is_empty() {
            return Ok(base);
        }
        if req.starts_with('-') {
            return Err("invalid repo path".to_string());
        }
        if base.is_empty() {
            return Err("no repo_root configured on server".to_string());
        }
        let base_real = dmb_core::paths::real_path(Path::new(&base));
        let req_real = dmb_core::paths::real_path(Path::new(req));
        if !dmb_core::paths::inside(&req_real, &base_real) {
            return Err("repo path outside configured workspace root".to_string());
        }
        Ok(req_real.to_string_lossy().to_string())
    }
}

pub fn resolve_contained_path(root_dir: &str, rel_path: &str) -> Result<PathBuf, String> {
    if root_dir.is_empty() {
        return Err("no workspace root configured".to_string());
    }
    if rel_path.is_empty()
        || Path::new(rel_path).is_absolute()
        || rel_path.starts_with('/')
        || rel_path.starts_with('\\')
    {
        return Err("relative path required".to_string());
    }
    let root_real = dmb_core::paths::real_path(Path::new(root_dir));
    let full_lex = dmb_core::paths::lexically_normalize(&root_real.join(rel_path));
    if !dmb_core::paths::inside(&full_lex, &root_real) {
        return Err("path escapes workspace root".to_string());
    }
    let resolved = std::fs::canonicalize(&full_lex)
        .map(|p| dmb_core::paths::strip_win_namespace(&p))
        .map_err(|e| format!("resolve path: {e}"))?;
    if !dmb_core::paths::inside(&resolved, &root_real) {
        return Err("path escapes workspace root via symlink".to_string());
    }
    Ok(resolved)
}

pub fn json_resp(status: StatusCode, payload: Value) -> Response<Body> {
    let body = serde_json::to_vec(&payload).unwrap_or_else(|_| b"{}".to_vec());
    Response::builder()
        .status(status)
        .header("Content-Type", "application/json")
        .body(Body::from(body))
        .expect("valid http response")
}

pub fn json_ser<T: serde::Serialize>(status: StatusCode, payload: &T) -> Response<Body> {
    let body = serde_json::to_vec(payload).unwrap_or_else(|_| b"{}".to_vec());
    Response::builder()
        .status(status)
        .header("Content-Type", "application/json")
        .body(Body::from(body))
        .expect("valid http response")
}

async fn handle_health() -> impl IntoResponse {
    json_resp(
        StatusCode::OK,
        json!({"ok": true, "status": "ok", "version": dmb_core::VERSION}),
    )
}

async fn handle_index_html() -> Response<Body> {
    Response::builder()
        .status(StatusCode::OK)
        .header("Content-Type", "text/html; charset=utf-8")
        .body(Body::from(EMBEDDED_INDEX_HTML))
        .expect("valid http response")
}

fn split_host_only(hostport: &str) -> String {
    let s = hostport.trim();
    if let Some(rest) = s.strip_prefix('[') {
        if let Some(end) = rest.find(']') {
            return rest[..end].to_lowercase();
        }
    }
    if let Some((h, _)) = s.rsplit_once(':') {
        if !h.contains(':') {
            return h.trim().to_lowercase();
        }
    }
    s.trim_matches(|c| c == '[' || c == ']').to_lowercase()
}

fn is_loopback_host(hostport: &str) -> bool {
    if hostport.is_empty() {
        return true;
    }
    let h = split_host_only(hostport);
    h == "127.0.0.1" || h == "localhost" || h == "::1" || h == "example.com"
}

fn is_allowed_origin(origin: &str) -> bool {
    if origin.is_empty() {
        return false;
    }
    let Ok(u) = Url::parse(origin) else {
        return false;
    };
    if u.scheme() != "http" && u.scheme() != "https" {
        return false;
    }
    let h = u
        .host_str()
        .unwrap_or("")
        .trim_matches(|c| c == '[' || c == ']')
        .to_lowercase();
    h == "127.0.0.1" || h == "localhost" || h == "::1"
}

fn is_public_route(path: &str) -> bool {
    path == "/ok"
        || path == "/health"
        || path == "/info"
        || path == "/api/v1/info"
        || path == "/"
        || path == "/index.html"
        || path.starts_with("/webhooks/")
}

async fn cors_and_auth_middleware(
    State(srv): State<Arc<Server>>,
    req: Request<Body>,
    next: Next,
) -> Response<Body> {
    let (bind_addr, auth_token) = {
        let cfg = srv.cfg.read().unwrap_or_else(|e| e.into_inner());
        (cfg.bind_addr.clone(), cfg.auth_token.clone())
    };

    // 1. DNS rebinding protection via Host header
    if let Some(host_hdr) = req.headers().get("host").and_then(|v| v.to_str().ok()) {
        if !host_hdr.is_empty() && !is_loopback_host(host_hdr) {
            let allowed_bind = split_host_only(&bind_addr);
            let req_host = split_host_only(host_hdr);
            if allowed_bind.is_empty() || req_host != allowed_bind {
                return json_resp(StatusCode::FORBIDDEN, json!({"error": "forbidden host header"}));
            }
        }
    }

    let origin = req
        .headers()
        .get("origin")
        .and_then(|v| v.to_str().ok())
        .map(str::trim)
        .unwrap_or("")
        .to_string();
    let method = req.method().clone();
    let path = req.uri().path().to_string();

    let allowed_origin = if !origin.is_empty() && is_allowed_origin(&origin) {
        Some(origin.clone())
    } else {
        if !origin.is_empty()
            && method != Method::GET
            && method != Method::HEAD
            && method != Method::OPTIONS
            && !path.starts_with("/webhooks/")
        {
            return json_resp(
                StatusCode::FORBIDDEN,
                json!({"error": "cross-origin mutating request blocked"}),
            );
        }
        None
    };

    if method == Method::OPTIONS {
        if !origin.is_empty() && allowed_origin.is_none() {
            return Response::builder()
                .status(StatusCode::FORBIDDEN)
                .body(Body::empty())
                .expect("valid http response");
        }
        let mut resp = Response::builder()
            .status(StatusCode::NO_CONTENT)
            .body(Body::empty())
            .expect("valid http response");
        if let Some(ref orig) = allowed_origin {
            apply_cors_headers(resp.headers_mut(), orig);
        }
        return resp;
    }

    // 2. Optional AuthToken check
    if !auth_token.is_empty() && !is_public_route(&path) {
        let mut tok = req
            .headers()
            .get("authorization")
            .and_then(|v| v.to_str().ok())
            .map(|s| s.strip_prefix("Bearer ").unwrap_or(s))
            .unwrap_or("");
        if tok.is_empty() {
            tok = req
                .headers()
                .get("x-api-key")
                .and_then(|v| v.to_str().ok())
                .unwrap_or("");
        }
        if !dmb_core::crypto::constant_time_eq(tok.as_bytes(), auth_token.as_bytes()) {
            let mut resp = json_resp(StatusCode::UNAUTHORIZED, json!({"error": "unauthorized"}));
            if let Some(ref orig) = allowed_origin {
                apply_cors_headers(resp.headers_mut(), orig);
            }
            return resp;
        }
    }

    let mut resp = next.run(req).await;
    if let Some(ref orig) = allowed_origin {
        apply_cors_headers(resp.headers_mut(), orig);
    }
    resp
}

fn apply_cors_headers(headers: &mut axum::http::HeaderMap, origin: &str) {
    if let Ok(v) = HeaderValue::from_str(origin) {
        headers.insert(HeaderName::from_static("access-control-allow-origin"), v);
    }
    headers.insert(
        HeaderName::from_static("vary"),
        HeaderValue::from_static("Origin"),
    );
    headers.insert(
        HeaderName::from_static("access-control-allow-methods"),
        HeaderValue::from_static("GET, POST, PUT, PATCH, DELETE, OPTIONS"),
    );
    headers.insert(
        HeaderName::from_static("access-control-allow-headers"),
        HeaderValue::from_static("Content-Type, Authorization, X-API-Key, x-api-key, x-tenant-id"),
    );
}
