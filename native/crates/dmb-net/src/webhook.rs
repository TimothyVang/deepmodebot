use std::sync::Arc;

use axum::body::Bytes;
use axum::extract::{DefaultBodyLimit, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::IntoResponse;
use axum::routing::{get, post};
use axum::{Json, Router};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use crate::flags::parse_flags;

pub const DEFAULT_ADDR: &str = "127.0.0.1:8787";
pub const DEFAULT_SECRET_ENV: &str = "DMB_WEBHOOK_SECRET";
pub const MAX_WEBHOOK_PAYLOAD: usize = 1 << 20;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct WebhookEvent {
    pub event: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub delivery: String,
    pub bytes: usize,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub payload: Option<Value>,
}

pub type EventCallback = Arc<dyn Fn(WebhookEvent, Vec<u8>) + Send + Sync + 'static>;

#[derive(Clone)]
struct WebhookState {
    secret: Arc<String>,
    on_event: Option<EventCallback>,
}

/// Validates GitHub's `X-Hub-Signature-256` header (`sha256=<hex>`) using
/// HMAC-SHA256 and constant-time comparison from `dmb_core::crypto`.
pub fn verify_github_signature(secret: &str, sig_header: &str, body: &[u8]) -> bool {
    if secret.is_empty() {
        return false;
    }
    let Some(got_hex) = sig_header.strip_prefix("sha256=") else {
        return false;
    };
    let Ok(got_bytes) = hex::decode(got_hex) else {
        return false;
    };
    let expected_hex = dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), body);
    let Ok(expected_bytes) = hex::decode(&expected_hex) else {
        return false;
    };
    dmb_core::crypto::constant_time_eq(&got_bytes, &expected_bytes)
}

async fn health_handler() -> impl IntoResponse {
    (
        StatusCode::OK,
        Json(json!({"ok": true, "engine": "rust-tokio"})),
    )
}

async fn webhook_handler(
    State(state): State<WebhookState>,
    headers: HeaderMap,
    body: Bytes,
) -> impl IntoResponse {
    if body.len() > MAX_WEBHOOK_PAYLOAD {
        return (StatusCode::PAYLOAD_TOO_LARGE, "payload too large").into_response();
    }

    let sig_header = headers
        .get("X-Hub-Signature-256")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("");

    if !verify_github_signature(&state.secret, sig_header, &body) {
        return (StatusCode::UNAUTHORIZED, "invalid signature").into_response();
    }

    let event_name = headers
        .get("X-GitHub-Event")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("")
        .to_string();
    let delivery = headers
        .get("X-GitHub-Delivery")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("")
        .to_string();

    if let Some(cb) = state.on_event.clone() {
        let raw = body.to_vec();
        let event = WebhookEvent {
            event: event_name,
            delivery,
            bytes: raw.len(),
            payload: serde_json::from_slice::<Value>(&raw).ok(),
        };
        tokio::spawn(async move {
            cb(event, raw);
        });
    }

    (StatusCode::ACCEPTED, Json(json!({"accepted": true}))).into_response()
}

pub fn webhook_router(secret: impl Into<String>, on_event: Option<EventCallback>) -> Router {
    let state = WebhookState {
        secret: Arc::new(secret.into()),
        on_event,
    };
    Router::new()
        .route("/health", get(health_handler))
        .route("/healthz", get(health_handler))
        .route("/webhook", post(webhook_handler))
        .layer(DefaultBodyLimit::max(MAX_WEBHOOK_PAYLOAD))
        .with_state(state)
}

async fn shutdown_signal() {
    let ctrl_c = async {
        let _ = tokio::signal::ctrl_c().await;
    };

    #[cfg(unix)]
    let terminate = async {
        if let Ok(mut sig) =
            tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
        {
            sig.recv().await;
        }
    };

    #[cfg(not(unix))]
    let terminate = std::future::pending::<()>();

    tokio::select! {
        _ = ctrl_c => {}
        _ = terminate => {}
    }
}

pub async fn run_webhook(args: &[String]) -> Result<(), String> {
    let parsed = parse_flags(args, &["addr", "secret-env"], &[])?;
    if parsed.help_requested {
        println!(
            "Usage: dmb-net webhook [--addr 127.0.0.1:8787] [--secret-env DMB_WEBHOOK_SECRET]"
        );
        return Ok(());
    }

    let addr = parsed.get_str("addr", DEFAULT_ADDR);
    let secret_env = parsed.get_str("secret-env", DEFAULT_SECRET_ENV);
    let secret = std::env::var(secret_env).unwrap_or_default();
    if secret.is_empty() {
        return Err(format!(
            "missing webhook secret in env {secret_env} (fail-closed)"
        ));
    }

    let listener = tokio::net::TcpListener::bind(addr)
        .await
        .map_err(|e| format!("failed to bind {addr}: {e}"))?;

    let on_event: EventCallback = Arc::new(|ev, _body| {
        if let Ok(line) = serde_json::to_string(&ev) {
            println!("{line}");
        }
    });
    let app = webhook_router(secret, Some(on_event));

    println!("dmb-net webhook listening on {addr}");
    axum::serve(listener, app)
        .with_graceful_shutdown(shutdown_signal())
        .await
        .map_err(|e| format!("webhook server error: {e}"))
}
