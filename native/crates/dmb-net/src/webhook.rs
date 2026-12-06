use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use axum::body::{to_bytes, Body};
use axum::extract::{DefaultBodyLimit, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::IntoResponse;
use axum::routing::{get, post};
use axum::{Json, Router};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tokio::sync::Semaphore;

use crate::flags::parse_flags;

pub const DEFAULT_ADDR: &str = "127.0.0.1:8787";
pub const DEFAULT_SECRET_ENV: &str = "DMB_WEBHOOK_SECRET";
pub const MAX_WEBHOOK_PAYLOAD: usize = 1 << 20;
const DELIVERY_REPLAY_TTL: Duration = Duration::from_secs(600);
const MAX_SEEN_DELIVERIES: usize = 10_000;
const MAX_CONCURRENT_CALLBACKS: usize = 16;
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
    seen_deliveries: Arc<Mutex<HashMap<String, Instant>>>,
    callback_sem: Arc<Semaphore>,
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
    if got_bytes.len() != 32 {
        return false;
    }
    let expected_hex = dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), body);
    let Ok(expected_bytes) = hex::decode(&expected_hex) else {
        return false;
    };
    dmb_core::crypto::constant_time_eq(&got_bytes, &expected_bytes)
}

fn record_delivery_if_new(seen: &Mutex<HashMap<String, Instant>>, delivery: &str) -> bool {
    if delivery.is_empty() {
        return true;
    }
    let now = Instant::now();
    let mut map = seen.lock().unwrap_or_else(|e| e.into_inner());
    map.retain(|_, ts| now.saturating_duration_since(*ts) < DELIVERY_REPLAY_TTL);
    if map.contains_key(delivery) {
        return false;
    }
    if map.len() >= MAX_SEEN_DELIVERIES {
        if let Some(oldest_key) = map
            .iter()
            .min_by_key(|(_, ts)| *ts)
            .map(|(k, _)| k.clone())
        {
            map.remove(&oldest_key);
        }
    }
    map.insert(delivery.to_string(), now);
    true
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
    body: Body,
) -> impl IntoResponse {
    let body = match to_bytes(body, MAX_WEBHOOK_PAYLOAD).await {
        Ok(b) => b,
        Err(_) => {
            return (StatusCode::PAYLOAD_TOO_LARGE, "payload too large").into_response();
        }
    };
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

    if !record_delivery_if_new(&state.seen_deliveries, &delivery) {
        return (
            StatusCode::CONFLICT,
            Json(json!({"error": "duplicate webhook delivery"})),
        )
            .into_response();
    }

    if let Some(cb) = state.on_event.clone() {
        let Ok(permit) = state.callback_sem.clone().try_acquire_owned() else {
            return (
                StatusCode::SERVICE_UNAVAILABLE,
                Json(json!({"error": "webhook worker queue full"})),
            )
                .into_response();
        };
        let raw = body.to_vec();
        let event = WebhookEvent {
            event: event_name,
            delivery,
            bytes: raw.len(),
            payload: serde_json::from_slice::<Value>(&raw).ok(),
        };
        tokio::task::spawn_blocking(move || {
            let _permit = permit;
            cb(event, raw);
        });
    }

    (StatusCode::ACCEPTED, Json(json!({"accepted": true}))).into_response()
}

pub fn webhook_router(secret: impl Into<String>, on_event: Option<EventCallback>) -> Router {
    let state = WebhookState {
        secret: Arc::new(secret.into()),
        on_event,
        seen_deliveries: Arc::new(Mutex::new(HashMap::new())),
        callback_sem: Arc::new(Semaphore::new(MAX_CONCURRENT_CALLBACKS)),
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
