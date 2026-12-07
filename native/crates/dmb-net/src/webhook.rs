use std::collections::HashMap;
use std::hash::Hash;
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use axum::body::{to_bytes, Body};
use axum::extract::{DefaultBodyLimit, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::IntoResponse;
use axum::routing::{get, post};
use axum::{Json, Router};
use hmac::{Hmac, Mac};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use tokio::sync::Semaphore;

type HmacSha256 = Hmac<Sha256>;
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

#[derive(Default)]
struct SeenDeliveries {
    by_delivery: HashMap<String, Instant>,
    by_body_hash: HashMap<[u8; 32], Instant>,
}

#[derive(Clone)]
struct WebhookState {
    secret: Arc<String>,
    on_event: Option<EventCallback>,
    seen_deliveries: Arc<Mutex<SeenDeliveries>>,
    callback_sem: Arc<Semaphore>,
}

/// Validates GitHub's `X-Hub-Signature-256` header (`sha256=<hex>`) using
/// HMAC-SHA256 and `hmac::Mac::verify_slice` (constant-time via `subtle`).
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
    let Ok(mut mac) = HmacSha256::new_from_slice(secret.as_bytes()) else {
        return false;
    };
    mac.update(body);
    mac.verify_slice(&got_bytes).is_ok()
}

fn evict_oldest_if_full<K: Eq + Hash + Clone>(map: &mut HashMap<K, Instant>) {
    if map.len() >= MAX_SEEN_DELIVERIES {
        if let Some(oldest_key) = map
            .iter()
            .min_by_key(|(_, ts)| *ts)
            .map(|(k, _)| k.clone())
        {
            map.remove(&oldest_key);
        }
    }
}

fn record_delivery_if_new(seen: &Mutex<SeenDeliveries>, delivery: &str, body: &[u8]) -> bool {
    if delivery.is_empty() {
        return false;
    }
    let body_hash: [u8; 32] = Sha256::digest(body).into();
    let now = Instant::now();
    let mut state = seen.lock().unwrap_or_else(|e| e.into_inner());
    state
        .by_delivery
        .retain(|_, ts| now.saturating_duration_since(*ts) < DELIVERY_REPLAY_TTL);
    state
        .by_body_hash
        .retain(|_, ts| now.saturating_duration_since(*ts) < DELIVERY_REPLAY_TTL);
    if state.by_delivery.contains_key(delivery) || state.by_body_hash.contains_key(&body_hash) {
        return false;
    }
    evict_oldest_if_full(&mut state.by_delivery);
    evict_oldest_if_full(&mut state.by_body_hash);
    state.by_delivery.insert(delivery.to_string(), now);
    state.by_body_hash.insert(body_hash, now);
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
        .map(str::trim)
        .unwrap_or("")
        .to_string();

    if delivery.is_empty() {
        return (
            StatusCode::BAD_REQUEST,
            Json(json!({"error": "missing X-GitHub-Delivery header"})),
        )
            .into_response();
    }

    let permit = if state.on_event.is_some() {
        match state.callback_sem.clone().try_acquire_owned() {
            Ok(permit) => Some(permit),
            Err(_) => {
                return (
                    StatusCode::SERVICE_UNAVAILABLE,
                    Json(json!({"error": "webhook worker queue full"})),
                )
                    .into_response();
            }
        }
    } else {
        None
    };

    if !record_delivery_if_new(&state.seen_deliveries, &delivery, &body) {
        return (
            StatusCode::CONFLICT,
            Json(json!({"error": "duplicate webhook delivery"})),
        )
            .into_response();
    }

    if let Some(cb) = state.on_event.clone() {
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

fn webhook_router_with_concurrency(
    secret: impl Into<String>,
    on_event: Option<EventCallback>,
    max_concurrent: usize,
) -> Router {
    let state = WebhookState {
        secret: Arc::new(secret.into()),
        on_event,
        seen_deliveries: Arc::new(Mutex::new(SeenDeliveries::default())),
        callback_sem: Arc::new(Semaphore::new(max_concurrent)),
    };
    Router::new()
        .route("/health", get(health_handler))
        .route("/healthz", get(health_handler))
        .route("/webhook", post(webhook_handler))
        .layer(DefaultBodyLimit::max(MAX_WEBHOOK_PAYLOAD))
        .with_state(state)
}

pub fn webhook_router(secret: impl Into<String>, on_event: Option<EventCallback>) -> Router {
    webhook_router_with_concurrency(secret, on_event, MAX_CONCURRENT_CALLBACKS)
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
    if secret.trim().is_empty() {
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

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::atomic::{AtomicUsize, Ordering};

    fn sign(secret: &str, body: &[u8]) -> String {
        format!(
            "sha256={}",
            dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), body)
        )
    }

    async fn spawn_router(app: Router) -> (String, tokio::task::JoinHandle<()>) {
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0")
            .await
            .expect("bind ephemeral port");
        let addr = listener.local_addr().expect("local addr");
        let handle = tokio::spawn(async move {
            let _ = axum::serve(listener, app).await;
        });
        (format!("http://{addr}"), handle)
    }

    #[tokio::test]
    async fn test_webhook_rejects_missing_delivery_and_body_replay() {
        let secret = "test-webhook-secret";
        let body = br#"{"action":"opened","number":7}"#;
        let sig = sign(secret, body);
        let (base_url, handle) = spawn_router(webhook_router(secret, None)).await;
        let client = reqwest::Client::builder()
            .no_proxy()
            .build()
            .expect("client");

        // Missing X-GitHub-Delivery -> 400 Bad Request
        let missing = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &sig)
            .header("X-GitHub-Event", "pull_request")
            .body(body.as_slice())
            .send()
            .await
            .expect("missing delivery");
        assert_eq!(missing.status(), reqwest::StatusCode::BAD_REQUEST);

        // Whitespace-only X-GitHub-Delivery -> 400 Bad Request
        let empty = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &sig)
            .header("X-GitHub-Delivery", "   ")
            .body(body.as_slice())
            .send()
            .await
            .expect("empty delivery");
        assert_eq!(empty.status(), reqwest::StatusCode::BAD_REQUEST);

        // First valid delivery -> 202 Accepted
        let ok = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &sig)
            .header("X-GitHub-Delivery", "delivery-a")
            .body(body.as_slice())
            .send()
            .await
            .expect("first valid");
        assert_eq!(ok.status(), reqwest::StatusCode::ACCEPTED);

        // Forged new delivery ID replaying the same signed body -> 409 Conflict
        let forged = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &sig)
            .header("X-GitHub-Delivery", "delivery-forged")
            .body(body.as_slice())
            .send()
            .await
            .expect("forged delivery replay");
        assert_eq!(forged.status(), reqwest::StatusCode::CONFLICT);

        handle.abort();
    }

    #[tokio::test]
    async fn test_webhook_503_does_not_poison_retry_dedup() {
        let secret = "queue-secret";
        let body1 = br#"{"action":"first"}"#;
        let body2 = br#"{"action":"second"}"#;
        let sig1 = sign(secret, body1);
        let sig2 = sign(secret, body2);

        let (started_tx, started_rx) = std::sync::mpsc::channel::<()>();
        let (release_tx, release_rx) = std::sync::mpsc::channel::<()>();
        let (done_tx, done_rx) = std::sync::mpsc::channel::<String>();
        let release_rx = Arc::new(Mutex::new(release_rx));
        let started_tx = Arc::new(Mutex::new(started_tx));
        let done_tx = Arc::new(Mutex::new(done_tx));
        let calls = Arc::new(AtomicUsize::new(0));
        let calls_cb = Arc::clone(&calls);

        let cb: EventCallback = Arc::new(move |ev, _| {
            let n = calls_cb.fetch_add(1, Ordering::SeqCst);
            if n == 0 {
                let _ = started_tx.lock().unwrap().send(());
                let _ = release_rx.lock().unwrap().recv_timeout(Duration::from_secs(5));
            }
            let _ = done_tx.lock().unwrap().send(ev.delivery);
        });

        let (base_url, handle) =
            spawn_router(webhook_router_with_concurrency(secret, Some(cb), 1)).await;
        let client = reqwest::Client::builder()
            .no_proxy()
            .build()
            .expect("client");

        // Request 1 occupies the single callback permit.
        let r1 = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &sig1)
            .header("X-GitHub-Delivery", "d-1")
            .body(body1.as_slice())
            .send()
            .await
            .expect("r1");
        assert_eq!(r1.status(), reqwest::StatusCode::ACCEPTED);
        started_rx
            .recv_timeout(Duration::from_secs(3))
            .expect("callback 1 started");

        // Request 2 hits 503 while queue is full.
        let r2_busy = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &sig2)
            .header("X-GitHub-Delivery", "d-2")
            .body(body2.as_slice())
            .send()
            .await
            .expect("r2 busy");
        assert_eq!(r2_busy.status(), reqwest::StatusCode::SERVICE_UNAVAILABLE);

        // Release callback 1 and wait for it to finish and release its permit.
        release_tx.send(()).expect("release cb1");
        assert_eq!(
            done_rx
                .recv_timeout(Duration::from_secs(3))
                .expect("cb1 finished"),
            "d-1"
        );
        tokio::time::sleep(Duration::from_millis(25)).await;

        // Retrying Request 2 with the same delivery ID and body must succeed (202, not 409).
        let r2_retry = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &sig2)
            .header("X-GitHub-Delivery", "d-2")
            .body(body2.as_slice())
            .send()
            .await
            .expect("r2 retry");
        assert_eq!(r2_retry.status(), reqwest::StatusCode::ACCEPTED);
        assert_eq!(
            done_rx
                .recv_timeout(Duration::from_secs(3))
                .expect("cb2 finished"),
            "d-2"
        );

        handle.abort();
    }
}
