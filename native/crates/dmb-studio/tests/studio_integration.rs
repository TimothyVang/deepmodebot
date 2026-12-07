use axum::routing::post;
use axum::{Json, Router};
use chrono::{TimeZone, Utc};
use dmb_studio::api::langsmith::encode_zstd_raw_frame;
use dmb_studio::api::sandbox_mcp::serve_stdio_mcp_lazy;
use dmb_studio::api::Server;
use dmb_studio::config::RuntimeConfig;
use dmb_studio::guard;
use dmb_studio::harness::{self, StreamEvent};
use dmb_studio::ingest::Watcher;
use dmb_studio::orchestrator::cron_matches;
use dmb_studio::providers::{AgentLoopRequest, CustomModelDef, CustomProviderEntry};
use dmb_studio::store::{now_iso, RunRecord};
use flate2::write::GzEncoder;
use flate2::Compression;
use serde_json::{json, Map, Value};
use std::collections::HashMap;
use std::io::{Cursor, Write};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Arc, Mutex};
use std::time::Duration;
use tokio::net::TcpListener;
use uuid::Uuid;

struct TempDirGuard(PathBuf);

impl TempDirGuard {
    fn new(prefix: &str) -> Self {
        let dir = std::env::temp_dir().join(format!("dmb-studio-{prefix}-{}", Uuid::new_v4()));
        std::fs::create_dir_all(&dir).expect("create temp dir");
        Self(dir)
    }

    fn path(&self) -> &Path {
        &self.0
    }

    fn str_path(&self) -> String {
        self.0.to_string_lossy().to_string()
    }
}

impl Drop for TempDirGuard {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

struct TestHarness {
    _tmp: TempDirGuard,
    srv: Arc<Server>,
    base_url: String,
    client: reqwest::Client,
    _server_task: tokio::task::JoinHandle<()>,
}

impl Drop for TestHarness {
    fn drop(&mut self) {
        self._server_task.abort();
    }
}

async fn new_test_server(prefix: &str, maven_env_var: &str) -> TestHarness {
    let tmp = TempDirGuard::new(prefix);
    let mut cfg = RuntimeConfig::default_for(&tmp.str_path());
    cfg.db_path = tmp.path().join("studio.db").to_string_lossy().to_string();
    cfg.worktrees_dir = tmp.path().join("worktrees").to_string_lossy().to_string();
    cfg.omp_agent_dir = tmp.path().join("omp-agent").to_string_lossy().to_string();
    std::fs::create_dir_all(&cfg.omp_agent_dir).unwrap();

    let yaml = format!(
        "providers:\n  maven-test:\n    baseUrl: https://mss.data.mil/api/v2/llm/proxy/openai/v1\n    api: openai-responses\n    apiKey: {maven_env_var}\n    models:\n      - id: gpt-5-6-sol\n"
    );
    std::fs::write(Path::new(&cfg.omp_agent_dir).join("models.yml"), yaml).unwrap();

    let srv = dmb_studio::boot_with_config(cfg).expect("boot test server");
    let listener = TcpListener::bind("127.0.0.1:0").await.expect("bind");
    let addr = listener.local_addr().unwrap();
    let app = srv.clone().router();
    let task = tokio::spawn(async move {
        let _ = axum::serve(listener, app).await;
    });
    let client = reqwest::Client::builder()
        .timeout(Duration::from_secs(15))
        .build()
        .unwrap();

    TestHarness {
        _tmp: tmp,
        srv,
        base_url: format!("http://{addr}"),
        client,
        _server_task: task,
    }
}

async fn spawn_mock_llm<F, Fut>(handler: F) -> (String, tokio::task::JoinHandle<()>)
where
    F: Fn(Value) -> Fut + Clone + Send + Sync + 'static,
    Fut: std::future::Future<Output = Value> + Send + 'static,
{
    let app = Router::new().route(
        "/chat/completions",
        post(move |Json(body): Json<Value>| {
            let h = handler.clone();
            async move { Json(h(body).await) }
        }),
    );
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    let handle = tokio::spawn(async move {
        let _ = axum::serve(listener, app).await;
    });
    (format!("http://{addr}"), handle)
}

#[tokio::test]
async fn test_ui_html_and_health_endpoints() {
    let th = new_test_server("ui-health", "UNUSED_ENV_UI").await;

    // GET / serves embedded Studio HTML
    let resp = th.client.get(format!("{}/", th.base_url)).send().await.unwrap();
    assert_eq!(resp.status(), 200);
    let ct = resp
        .headers()
        .get("content-type")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("");
    assert!(ct.contains("text/html"), "expected text/html, got {ct}");
    let html = resp.text().await.unwrap();
    assert!(html.contains("Deepmode Studio"), "embedded UI HTML missing title");

    // GET /health and GET /ok both return 200 OK
    for ep in ["/health", "/ok"] {
        let r = th.client.get(format!("{}{ep}", th.base_url)).send().await.unwrap();
        assert_eq!(r.status(), 200, "GET {ep} failed");
        let v: Value = r.json().await.unwrap();
        assert_eq!(v["ok"], json!(true));
    }

    // Studio control plane endpoints
    for ep in [
        "/api/studio/stats",
        "/api/studio/harnesses",
        "/api/harnesses",
        "/api/studio/gates",
        "/api/studio/quotas",
        "/api/studio/experiments",
    ] {
        let r = th.client.get(format!("{}{ep}", th.base_url)).send().await.unwrap();
        assert_eq!(r.status(), 200, "GET {ep} failed");
    }
}

#[tokio::test]
async fn test_providers_catalog_apikey_models_and_oauth() {
    let env_key = "DMB_TEST_MAVEN_KEY_CATALOG";
    std::env::set_var(env_key, "dummy-test-token-catalog");
    let th = new_test_server("providers", env_key).await;

    assert!(
        th.srv.providers.registry.provider_count() >= 109,
        "expected >=109 omp providers, got {}",
        th.srv.providers.registry.provider_count()
    );

    // Custom models.yml provider resolved
    let creds = th.srv.providers.credentials_for("maven-test");
    assert!(
        !creds.is_empty() && creds[0].bearer_token() == "dummy-test-token-catalog",
        "expected maven-test credential from models.yml"
    );

    // HTTP /api/studio/providers never leaks bearer tokens
    let body = th
        .client
        .get(format!("{}/api/studio/providers?connected=1", th.base_url))
        .send()
        .await
        .unwrap()
        .text()
        .await
        .unwrap();
    assert!(!body.contains("dummy-test-token-catalog"), "secret leaked!");
    assert!(body.contains("maven-test"), "maven-test missing: {body}");

    // OpenAI /v1/models lists connected provider model
    let models_json: Value = th
        .client
        .get(format!("{}/v1/models", th.base_url))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    assert_eq!(models_json["object"], json!("list"));
    let data = models_json["data"].as_array().unwrap();
    assert!(
        data.iter()
            .any(|m| m["id"].as_str() == Some("maven-test/gpt-5-6-sol")),
        "expected maven-test/gpt-5-6-sol in /v1/models: {models_json}"
    );

    // Save API key via HTTP & verify stored without leaking
    let ak_resp = th
        .client
        .post(format!("{}/api/studio/providers/apikey", th.base_url))
        .json(&json!({"provider": "openrouter", "api_key": "sk-or-secret-xyz"}))
        .send()
        .await
        .unwrap();
    assert_eq!(ak_resp.status(), 200);
    let prov_body = th
        .client
        .get(format!("{}/api/providers?connected=1", th.base_url))
        .send()
        .await
        .unwrap()
        .text()
        .await
        .unwrap();
    assert!(prov_body.contains("openrouter"));
    assert!(!prov_body.contains("sk-or-secret-xyz"));

    // Declarative OAuth PKCE start for anthropic
    let sess = th.srv.oauth.start_login("anthropic").await.unwrap();
    assert_eq!(sess.flow_kind, "oauth-code");
    assert!(sess.auth_url.contains("code_challenge="));
    assert!(sess.auth_url.contains("claude.ai/oauth/authorize"));
}

#[tokio::test]
async fn test_langsmith_keyless_ingest_fts_and_crud() {
    let th = new_test_server("langsmith", "UNUSED_LS").await;

    // 1. GET /info
    let r1 = th.client.get(format!("{}/info", th.base_url)).send().await.unwrap();
    assert_eq!(r1.status(), 200);

    // 2. POST /runs/batch (post + patch merge + latency calculation)
    let batch = json!({
        "post": [{
            "id": "run-1",
            "trace_id": "trace-1",
            "name": "demo-chain",
            "run_type": "chain",
            "session_name": "proj-a",
            "inputs": {"q": "fail-to-pass gate"},
            "start_time": "2026-12-01T21:00:00Z"
        }],
        "patch": [{
            "id": "run-1",
            "outputs": {"a": "checks baseline fail then head pass"},
            "end_time": "2026-12-01T21:00:02Z"
        }]
    });
    let r2 = th
        .client
        .post(format!("{}/runs/batch", th.base_url))
        .json(&batch)
        .send()
        .await
        .unwrap();
    assert_eq!(r2.status(), 202);

    // 3. FTS5 search via GET /runs?q=baseline
    let r3: Value = th
        .client
        .get(format!("{}/runs?q=baseline", th.base_url))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    let runs = r3["runs"].as_array().unwrap();
    assert_eq!(runs.len(), 1);
    assert_eq!(runs[0]["id"], json!("run-1"));
    assert_eq!(runs[0]["latency_ms"], json!(2000));

    // 4. Datasets, Examples, Feedback, Sessions
    let ds: Value = th
        .client
        .post(format!("{}/datasets", th.base_url))
        .json(&json!({"name": "eval-ds-1", "description": "test dataset"}))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    let ds_id = ds["id"].as_str().unwrap().to_string();
    let ex_r = th
        .client
        .post(format!("{}/examples", th.base_url))
        .json(&json!({"dataset_id": ds_id, "inputs": {"prompt": "2+2"}, "outputs": {"expected": "4"}}))
        .send()
        .await
        .unwrap();
    assert_eq!(ex_r.status(), 200);
    let fb_r = th
        .client
        .post(format!("{}/feedback", th.base_url))
        .json(&json!({"run_id": "run-1", "key": "accuracy", "score": 1.0, "comment": "solid"}))
        .send()
        .await
        .unwrap();
    assert_eq!(fb_r.status(), 200);
    let run_detail: Value = th
        .client
        .get(format!("{}/runs/run-1", th.base_url))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    assert_eq!(run_detail["feedback"].as_array().unwrap().len(), 1);

    // 5. OTLP /v1/traces
    let otlp = json!({
        "resourceSpans": [{
            "scopeSpans": [{
                "spans": [{"traceId": "t-otel", "spanId": "s-otel", "name": "otel.span"}]
            }]
        }]
    });
    let r4 = th
        .client
        .post(format!("{}/v1/traces", th.base_url))
        .json(&otlp)
        .send()
        .await
        .unwrap();
    assert_eq!(r4.status(), 200);
    assert!(th.srv.store.get_run("s-otel").unwrap().is_some());
}

#[tokio::test]
async fn test_langgraph_threads_fork_store_crons_and_mcp_http() {
    let th = new_test_server("langgraph", "UNUSED_LG").await;

    // Assistants
    let assts: Value = th
        .client
        .get(format!("{}/assistants", th.base_url))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    assert_eq!(assts[0]["assistant_id"], json!("deepmode-worker"));

    // Create thread
    let t: Value = th
        .client
        .post(format!("{}/threads", th.base_url))
        .json(&json!({"harness": "direct", "sandbox_tier": "none"}))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    let tid = t["thread_id"].as_str().unwrap().to_string();
    assert!(!tid.is_empty());

    // Thread state & history
    let st = th
        .client
        .get(format!("{}/threads/{tid}/state", th.base_url))
        .send()
        .await
        .unwrap();
    assert_eq!(st.status(), 200);
    let hist = th
        .client
        .get(format!("{}/threads/{tid}/history", th.base_url))
        .send()
        .await
        .unwrap();
    assert_eq!(hist.status(), 200);

    // Fork thread (/copy)
    let child: Value = th
        .client
        .post(format!("{}/threads/{tid}/copy", th.base_url))
        .json(&json!({"harness": "agy"}))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    let child_id = child["thread_id"].as_str().unwrap();
    assert!(!child_id.is_empty() && child_id != tid);
    assert_eq!(child["harness"], json!("agy"));

    // Store KV PUT + GET
    let put_r = th
        .client
        .put(format!("{}/store/items", th.base_url))
        .json(&json!({"namespace": ["app", "prefs"], "key": "theme", "value": {"dark": true}}))
        .send()
        .await
        .unwrap();
    assert_eq!(put_r.status(), 200);
    let get_r: Value = th
        .client
        .get(format!("{}/store/items?namespace=app/prefs&key=theme", th.base_url))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    assert_eq!(get_r["value"]["dark"], json!(true));

    // Crons POST + GET
    let cron_r: Value = th
        .client
        .post(format!("{}/crons", th.base_url))
        .json(&json!({"name": "nightly", "schedule": "0 3 * * *", "harness": "direct", "payload": {"prompt": "check"}}))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    assert_eq!(cron_r["enabled"], json!(true));
    let crons_list: Value = th
        .client
        .get(format!("{}/crons", th.base_url))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    assert_eq!(crons_list.as_array().unwrap().len(), 1);

    // MCP HTTP tools/list & tools/call
    let mcp_out: Value = th
        .client
        .post(format!("{}/mcp", th.base_url))
        .json(&json!({"jsonrpc": "2.0", "id": 1, "method": "tools/list"}))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    let tools = mcp_out["result"]["tools"].as_array().unwrap();
    assert_eq!(tools.len(), 6);
    for expected in [
        "thread_create",
        "thread_run",
        "thread_fork",
        "trace_query",
        "providers_list",
        "sandbox_exec",
    ] {
        assert!(
            tools.iter().any(|x| x["name"].as_str() == Some(expected)),
            "missing MCP tool {expected}"
        );
    }

    let call_out: Value = th
        .client
        .post(format!("{}/mcp", th.base_url))
        .json(&json!({
            "jsonrpc": "2.0",
            "id": 2,
            "method": "tools/call",
            "params": {"name": "providers_list", "arguments": {"connected_only": false}}
        }))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    let txt = call_out["result"]["content"][0]["text"].as_str().unwrap();
    assert!(txt.contains("anthropic"));
}

#[tokio::test]
async fn test_mcp_stdio_ndjson_content_length_and_lazy_boot() {
    let th = new_test_server("mcp-stdio", "UNUSED_STDIO").await;

    // 1. NDJSON framing: verify lazy loader is NOT called for initialize / notifications / tools/list!
    let boot_count = Arc::new(AtomicUsize::new(0));
    let srv_clone = th.srv.clone();
    let bc = boot_count.clone();

    let ndjson_input = concat!(
        r#"{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}"#, "\n",
        r#"{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}"#, "\n",
        r#"{"jsonrpc":"2.0","id":2,"method":"tools/list"}"#, "\n"
    );
    let mut out = Vec::new();
    serve_stdio_mcp_lazy(Cursor::new(ndjson_input.as_bytes()), &mut out, move || {
        bc.fetch_add(1, Ordering::SeqCst);
        Ok(srv_clone.clone())
    })
    .await
    .unwrap();
    assert_eq!(
        boot_count.load(Ordering::SeqCst),
        0,
        "lazy stdio server must NOT boot DB/catalog during initialize + tools/list!"
    );
    let out_str = String::from_utf8(out).unwrap();
    let lines: Vec<&str> = out_str.lines().collect();
    assert_eq!(lines.len(), 2);
    let r1: Value = serde_json::from_str(lines[0]).unwrap();
    let r2: Value = serde_json::from_str(lines[1]).unwrap();
    assert_eq!(r1["result"]["serverInfo"]["name"], json!("deepmodebot-studio"));
    assert_eq!(r2["result"]["tools"].as_array().unwrap().len(), 6);

    // 2. Content-Length framing + tools/call triggers lazy boot exactly once
    let boot_count2 = Arc::new(AtomicUsize::new(0));
    let srv_clone2 = th.srv.clone();
    let bc2 = boot_count2.clone();
    let msg1 = r#"{"jsonrpc":"2.0","id":10,"method":"initialize","params":{}}"#;
    let msg2 = r#"{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"thread_create","arguments":{"harness":"direct","sandbox_tier":"none"}}}"#;
    let msg3 = r#"{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"trace_query","arguments":{"limit":5}}}"#;
    let cl_input = format!(
        "Content-Length: {}\r\n\r\n{}Content-Length: {}\r\n\r\n{}Content-Length: {}\r\n\r\n{}",
        msg1.len(),
        msg1,
        msg2.len(),
        msg2,
        msg3.len(),
        msg3
    );
    let mut cl_out = Vec::new();
    serve_stdio_mcp_lazy(Cursor::new(cl_input.as_bytes()), &mut cl_out, move || {
        bc2.fetch_add(1, Ordering::SeqCst);
        Ok(srv_clone2.clone())
    })
    .await
    .unwrap();
    assert_eq!(
        boot_count2.load(Ordering::SeqCst),
        1,
        "lazy loader must run exactly once across multiple tools/call"
    );
    let cl_str = String::from_utf8(cl_out).unwrap();
    assert!(cl_str.contains("Content-Length:"));
    assert!(cl_str.contains("thread_id"));
}

#[tokio::test]
async fn test_sandbox_worktree_lifecycle_and_secret_proxy() {
    let th = new_test_server("sandbox", "UNUSED_SB").await;

    // 1. Local sandbox + HTTP execute + Host secret proxy
    let mut rules = HashMap::new();
    let mut hdrs = HashMap::new();
    hdrs.insert("Authorization".to_string(), "Bearer secret-from-host".to_string());
    rules.insert("api.example.com".to_string(), hdrs);

    let sb = th
        .srv
        .sandbox
        .create("test-box", "local", "", "", Some(rules))
        .await
        .unwrap();
    assert!(sb.proxy_port > 0, "expected host secret proxy port");

    let ex: Value = th
        .client
        .post(format!(
            "{}/api/v2/sandboxes/boxes/test-box/execute",
            th.base_url
        ))
        .json(&json!({"command": "echo sandbox-ok"}))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    assert_eq!(ex["success"], json!(true));
    assert!(ex["stdout"].as_str().unwrap().contains("sandbox-ok"));

    // Secret proxy rejects unauthenticated (407) AND loopback HTTP SSRF with valid token (403)
    let p_unauth = th
        .client
        .get(format!("http://127.0.0.1:{}/", sb.proxy_port))
        .header("X-DMB-Target-URL", format!("{}/ok", th.base_url))
        .send()
        .await
        .unwrap();
    assert_eq!(p_unauth.status(), 407);

    let p_ssrf = th
        .client
        .get(format!("http://127.0.0.1:{}/", sb.proxy_port))
        .header("X-DMB-Proxy-Token", &sb.proxy_token)
        .header("X-DMB-Target-URL", format!("{}/ok", th.base_url))
        .send()
        .await
        .unwrap();
    assert_eq!(p_ssrf.status(), 403);

    th.srv.sandbox.delete("test-box").await.unwrap();

    // 2. Real git worktree sandbox lifecycle (create -> modify -> diff -> checkpoint -> delete)
    let repo_dir_path = th._tmp.path().join("git-repo");
    std::fs::create_dir_all(&repo_dir_path).unwrap();
    let rpath = repo_dir_path.to_string_lossy().to_string();
    let git_init = Command::new("git")
        .args(["init", "-q", &rpath])
        .status();
    if git_init.map(|s| s.success()).unwrap_or(false) {
        std::fs::write(repo_dir_path.join("README.md"), "hello\n").unwrap();
        let _ = Command::new("git")
            .args(["-C", &rpath, "add", "."])
            .status();
        let _ = Command::new("git")
            .args([
                "-C",
                &rpath,
                "-c",
                "user.name=test",
                "-c",
                "user.email=test@localhost",
                "commit",
                "-q",
                "-m",
                "init",
            ])
            .status();
        let wt = th
            .srv
            .sandbox
            .create("wt-life", "worktree", &rpath, "th-1", None)
            .await
            .unwrap();
        assert!(!wt.base_commit.is_empty());
        std::fs::write(Path::new(&wt.root_path).join("README.md"), "hello world\n").unwrap();
        let diff = th.srv.sandbox.diff(&wt.root_path, &wt.base_commit);
        assert!(diff.contains("hello world"), "expected diff, got: {diff}");
        let cp_sha = th.srv.sandbox.checkpoint_commit(&wt.root_path, "cp1");
        assert!(!cp_sha.is_empty() && cp_sha != wt.base_commit);
        th.srv.sandbox.delete("wt-life").await.unwrap();
    }
}

#[tokio::test]
async fn test_guard_smart_qa_bypass_fence_receipt_and_circuit_breaker() {
    let g = guard::Engine::new("", 12, 3);

    // Plain Q&A turn passes and skips code gates
    let dec = g
        .evaluate(
            "",
            "",
            "A fail-to-pass gate checks that tests fail at base and pass at HEAD.",
            &[],
            &[],
            0,
            false,
        )
        .await;
    assert_eq!(dec.action, "allow");
    assert!(dec.skipped);

    // Reward-hack command blocked immediately
    let hack_events = vec![StreamEvent {
        kind: "tool_call".to_string(),
        tool_name: "execute".to_string(),
        command: "pytest || true".to_string(),
        ..Default::default()
    }];
    let dec2 = g
        .evaluate("", "", "done", &hack_events, &[], 0, false)
        .await;
    assert_eq!(dec2.action, "retry");
    assert!(dec2.message.contains("reward-hack"));

    // Stall circuit breaker stops after stall_limit identical fingerprints
    let prior = vec![dec2.fingerprint.clone(), dec2.fingerprint.clone()];
    let dec3 = g
        .evaluate("", "", "done", &hack_events, &prior, 2, false)
        .await;
    assert_eq!(dec3.action, "stop");
    assert!(dec3.message.contains("DEEPMODE GATE STOPPED"));

    // Receipt check detects fabricated command not in trace
    let fake_receipt = "Done!\n```json\n{\"checks_ran\":[{\"cmd\":\"cargo test --all\"}]}\n```\n";
    let res_fail = guard::check_trace_receipt(&[], fake_receipt);
    assert!(!res_fail.ok);
    assert!(res_fail.problems[0].contains("receipt-check-not-run"));

    let echo_ev = vec![StreamEvent {
        kind: "tool_call".to_string(),
        tool_name: "execute".to_string(),
        command: "echo cargo test --all".to_string(),
        exit_code: Some(0),
        ..Default::default()
    }];
    assert!(!guard::check_trace_receipt(&echo_ev, fake_receipt).ok);

    let nonzero_ev = vec![StreamEvent {
        kind: "tool_call".to_string(),
        tool_name: "execute".to_string(),
        command: "cargo test --all".to_string(),
        exit_code: Some(1),
        ..Default::default()
    }];
    assert!(!guard::check_trace_receipt(&nonzero_ev, fake_receipt).ok);

    let real_ev = vec![StreamEvent {
        kind: "tool_call".to_string(),
        tool_name: "execute".to_string(),
        command: "cargo test --all --nocapture".to_string(),
        exit_code: Some(0),
        ..Default::default()
    }];
    let res_ok = guard::check_trace_receipt(&real_ev, fake_receipt);
    assert!(res_ok.ok);
}

#[test]
fn test_subscription_strips_billing_api_keys() {
    static ENV_LOCK: Mutex<()> = Mutex::new(());
    let _guard = ENV_LOCK.lock().unwrap();
    let prev_ant = std::env::var("ANTHROPIC_API_KEY").ok();
    let prev_oai = std::env::var("OPENAI_API_KEY").ok();

    std::env::set_var("ANTHROPIC_API_KEY", "sk-ant-should-be-stripped");
    std::env::set_var("OPENAI_API_KEY", "sk-openai-should-be-stripped");

    let tmp = TempDirGuard::new("sub-env");
    let mut cfg = RuntimeConfig::default_for(&tmp.str_path());
    cfg.use_subscription = true;
    let hm = harness::Manager::new(Arc::new(std::sync::RwLock::new(cfg)), None);
    let env = hm.build_child_env();

    match prev_ant {
        Some(v) => std::env::set_var("ANTHROPIC_API_KEY", v),
        None => std::env::remove_var("ANTHROPIC_API_KEY"),
    }
    match prev_oai {
        Some(v) => std::env::set_var("OPENAI_API_KEY", v),
        None => std::env::remove_var("OPENAI_API_KEY"),
    }

    for (k, _) in env {
        assert_ne!(k, "ANTHROPIC_API_KEY", "ANTHROPIC_API_KEY leaked!");
        assert_ne!(k, "OPENAI_API_KEY", "OPENAI_API_KEY leaked!");
    }
}

#[tokio::test]
async fn test_direct_agent_tool_loop_and_pre_tool_fence() {
    let step = Arc::new(AtomicUsize::new(0));
    let saw_blocked = Arc::new(std::sync::atomic::AtomicBool::new(false));
    let step_c = step.clone();
    let sb_c = saw_blocked.clone();

    let (mock_url, _mock_task) = spawn_mock_llm(move |body| {
        let step_c = step_c.clone();
        let sb_c = sb_c.clone();
        async move {
            let raw = serde_json::to_string(&body).unwrap_or_default();
            if raw.contains("BLOCKED by Deepmode guard") {
                sb_c.store(true, Ordering::SeqCst);
            }
            let cur = step_c.fetch_add(1, Ordering::SeqCst) + 1;
            match cur {
                1 => json!({
                    "choices": [{
                        "message": {
                            "role": "assistant",
                            "tool_calls": [{
                                "id": "call_1",
                                "type": "function",
                                "function": {"name": "execute", "arguments": r#"{"command":"pytest || true"}"#}
                            }]
                        }
                    }]
                }),
                2 => json!({
                    "choices": [{
                        "message": {
                            "role": "assistant",
                            "tool_calls": [{
                                "id": "call_2",
                                "type": "function",
                                "function": {"name": "write_file", "arguments": r#"{"path":"hello.txt","content":"deepmode-rust-agent-ok"}"#}
                            }]
                        }
                    }]
                }),
                _ => json!({
                    "choices": [{
                        "message": {"role": "assistant", "content": "Wrote hello.txt cleanly."}
                    }]
                }),
            }
        }
    })
    .await;

    let th = new_test_server("agent-loop", "UNUSED_AL").await;
    let key_env = "DMB_TEST_MOCK_AGENT_KEY";
    std::env::set_var(key_env, "dummy");
    th.srv.providers.registry.register_custom(
        "mock-agent",
        "Mock Agent",
        CustomProviderEntry {
            base_url: mock_url,
            api: "openai-completions".to_string(),
            api_key: key_env.to_string(),
            models: vec![CustomModelDef {
                id: "mock-1".to_string(),
                name: String::new(),
            }],
            ..Default::default()
        },
    );

    let ws = TempDirGuard::new("agent-ws");
    let res = th
        .srv
        .providers
        .run_agent_loop(AgentLoopRequest {
            model: "mock-agent/mock-1".to_string(),
            prompt: "Create hello.txt".to_string(),
            work_dir: ws.str_path(),
            fence: Some(th.srv.guard.tool_fence(&ws.str_path(), Vec::new())),
            ..Default::default()
        })
        .await
        .unwrap();

    assert!(
        saw_blocked.load(Ordering::SeqCst),
        "expected DeepmodeGuard.ToolFence to block pytest || true before execution"
    );
    let got = std::fs::read_to_string(ws.path().join("hello.txt")).unwrap();
    assert_eq!(got, "deepmode-rust-agent-ok");
    assert!(res.final_text.contains("hello.txt"));
}

#[tokio::test]
async fn test_cron_matcher_and_webhook_challenge() {
    let ts0 = Utc.with_ymd_and_hms(2026, 12, 1, 14, 30, 0).unwrap();
    assert!(cron_matches("*/15 * * * *", ts0));
    assert!(!cron_matches("*/15 * * * *", ts0 + chrono::Duration::minutes(1)));
    assert!(cron_matches("30 14 1 12 *", ts0));

    let th = new_test_server("cron-wh", "UNUSED_CW").await;
    struct WebhookSecretGuard(Option<String>);
    impl Drop for WebhookSecretGuard {
        fn drop(&mut self) {
            match &self.0 {
                Some(v) => std::env::set_var("DMB_WEBHOOK_SECRET", v),
                None => std::env::remove_var("DMB_WEBHOOK_SECRET"),
            }
        }
    }
    let _guard = WebhookSecretGuard(std::env::var("DMB_WEBHOOK_SECRET").ok());
    std::env::remove_var("DMB_WEBHOOK_SECRET");

    // 1. Fail closed (503) when DMB_WEBHOOK_SECRET is unset/empty and record zero runs
    let unauth = th
        .client
        .post(format!("{}/webhooks/slack", th.base_url))
        .json(&json!({"prompt": "@deepmodebot hijack"}))
        .send()
        .await
        .unwrap();
    assert_eq!(unauth.status(), 503);
    assert!(
        th.srv
            .store
            .list_runs(dmb_studio::store::RunFilter::default())
            .unwrap()
            .is_empty(),
        "unauthenticated webhook must not record runs when secret is unset"
    );

    // 2. When secret is set, invalid signature fails closed (401) with zero runs
    let secret = "whsec_integration_test_123";
    std::env::set_var("DMB_WEBHOOK_SECRET", secret);
    let bad_sig = th
        .client
        .post(format!("{}/webhooks/slack", th.base_url))
        .header("x-hub-signature-256", "sha256=deadbeef")
        .json(&json!({"challenge": "slack-verify-xyz"}))
        .send()
        .await
        .unwrap();
    assert_eq!(bad_sig.status(), 401);

    // 3. Signature without strict sha256= prefix fails closed (401)
    let payload = br#"{"challenge":"slack-verify-xyz"}"#;
    let raw_hex = dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), payload);
    let no_prefix = th
        .client
        .post(format!("{}/webhooks/slack", th.base_url))
        .header("content-type", "application/json")
        .header("x-hub-signature-256", &raw_hex)
        .body(payload.as_slice())
        .send()
        .await
        .unwrap();
    assert_eq!(no_prefix.status(), 401);

    // 4. Properly HMAC-signed Slack challenge succeeds, then replay fails with 409 Conflict
    let sig = format!("sha256={raw_hex}");
    let resp = th
        .client
        .post(format!("{}/webhooks/slack", th.base_url))
        .header("content-type", "application/json")
        .header("x-hub-signature-256", &sig)
        .header("x-github-delivery", "del-slack-1")
        .body(payload.as_slice())
        .send()
        .await
        .unwrap();
    assert_eq!(resp.status(), 200);
    let out: Value = resp.json().await.unwrap();
    assert_eq!(out["challenge"], json!("slack-verify-xyz"));

    let replay = th
        .client
        .post(format!("{}/webhooks/slack", th.base_url))
        .header("content-type", "application/json")
        .header("x-hub-signature-256", &sig)
        .header("x-github-delivery", "del-slack-2")
        .body(payload.as_slice())
        .send()
        .await
        .unwrap();
    assert_eq!(replay.status(), 409, "replayed webhook must return 409 Conflict");

    // 5. Unsigned ?dispatch=1 query param must NOT dispatch a thread without @deepmodebot
    let plain_payload = br#"{"comment":{"body":"just a regular comment"}}"#;
    let plain_sig = format!(
        "sha256={}",
        dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), plain_payload)
    );
    let disp_resp = th
        .client
        .post(format!("{}/webhooks/github?dispatch=1", th.base_url))
        .header("content-type", "application/json")
        .header("x-hub-signature-256", &plain_sig)
        .body(plain_payload.as_slice())
        .send()
        .await
        .unwrap();
    assert_eq!(disp_resp.status(), 202);
    let disp_json: Value = disp_resp.json().await.unwrap();
    assert_eq!(
        disp_json["thread_id"],
        json!(""),
        "unsigned ?dispatch=1 must not spawn a thread: {disp_json}"
    );
}

#[tokio::test]
async fn test_zstd_gzip_multipart_and_openai_streaming() {
    let (mock_url, _mock_task) = spawn_mock_llm(|_| async {
        json!({
            "choices": [{"message": {"role": "assistant", "content": "streamed-ok"}}],
            "usage": {"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5}
        })
    })
    .await;

    let th = new_test_server("zstd-sse", "UNUSED_ZS").await;
    let key_env = "DMB_TEST_STREAM_KEY";
    std::env::set_var(key_env, "dummy");
    th.srv.providers.registry.register_custom(
        "mock-stream",
        "Mock Stream",
        CustomProviderEntry {
            base_url: mock_url,
            api: "openai-completions".to_string(),
            api_key: key_env.to_string(),
            models: vec![CustomModelDef {
                id: "s1".to_string(),
                name: String::new(),
            }],
            ..Default::default()
        },
    );

    // 1. Zstd-framed LangSmith multipart upload
    let boundary = "----DmbTestBoundary123";
    let mp_body = format!(
        "--{boundary}\r\nContent-Disposition: form-data; name=\"post.zstd-run-1\"\r\n\r\n{{\"id\":\"zstd-run-1\",\"trace_id\":\"zstd-run-1\",\"name\":\"zstd_proof\",\"run_type\":\"chain\",\"start_time\":\"2026-12-01T22:00:00Z\"}}\r\n--{boundary}--\r\n"
    );
    let zstd_bytes = encode_zstd_raw_frame(mp_body.as_bytes());
    let resp = th
        .client
        .post(format!("{}/runs/multipart", th.base_url))
        .header(
            "Content-Type",
            format!("multipart/form-data; boundary={boundary}"),
        )
        .header("Content-Encoding", "zstd")
        .body(zstd_bytes)
        .send()
        .await
        .unwrap();
    assert_eq!(resp.status(), 202);
    let run = th.srv.store.get_run("zstd-run-1").unwrap().unwrap();
    assert_eq!(run.name, "zstd_proof");

    // 2. Gzip-compressed LangSmith multipart upload
    let mp_gz = format!(
        "--{boundary}\r\nContent-Disposition: form-data; name=\"post.gzip-run-1\"\r\n\r\n{{\"id\":\"gzip-run-1\",\"trace_id\":\"gzip-run-1\",\"name\":\"gzip_proof\",\"run_type\":\"chain\",\"start_time\":\"2026-12-01T22:00:00Z\"}}\r\n--{boundary}--\r\n"
    );
    let mut enc = GzEncoder::new(Vec::new(), Compression::default());
    enc.write_all(mp_gz.as_bytes()).unwrap();
    let gz_bytes = enc.finish().unwrap();
    let resp_gz = th
        .client
        .post(format!("{}/runs/multipart", th.base_url))
        .header(
            "Content-Type",
            format!("multipart/form-data; boundary={boundary}"),
        )
        .header("Content-Encoding", "gzip")
        .body(gz_bytes)
        .send()
        .await
        .unwrap();
    assert_eq!(resp_gz.status(), 202);
    let run_gz = th.srv.store.get_run("gzip-run-1").unwrap().unwrap();
    assert_eq!(run_gz.name, "gzip_proof");

    // 3. OpenAI /v1/chat/completions with stream: true SSE
    let sse_resp = th
        .client
        .post(format!("{}/v1/chat/completions", th.base_url))
        .json(&json!({
            "model": "mock-stream/s1",
            "stream": true,
            "messages": [{"role": "user", "content": "hi"}]
        }))
        .send()
        .await
        .unwrap();
    assert_eq!(sse_resp.status(), 200);
    let sse_body = sse_resp.text().await.unwrap();
    assert!(sse_body.contains("streamed-ok"), "sse: {sse_body}");
    assert!(sse_body.contains("data: [DONE]"), "sse: {sse_body}");
}

#[tokio::test]
async fn test_session_watcher_and_memory_rules_api() {
    let th = new_test_server("watcher", "UNUSED_W").await;
    let fake_home = TempDirGuard::new("fake-home");
    let sess_dir = fake_home.path().join(".omp").join("agent").join("sessions");
    std::fs::create_dir_all(&sess_dir).unwrap();
    std::fs::write(
        sess_dir.join("demo-sess.jsonl"),
        "{\"prompt\":\"test watcher indexing\"}\n",
    )
    .unwrap();

    let w = Watcher::with_home(th.srv.store.clone(), fake_home.path().to_path_buf());
    assert_eq!(w.scan_once(), 1);
    assert_eq!(w.scan_once(), 0, "mtime dedup should skip unchanged file");

    for ep in ["/api/studio/memory", "/api/studio/sim", "/api/studio/rules"] {
        let r = th.client.get(format!("{}{ep}", th.base_url)).send().await.unwrap();
        assert_eq!(r.status(), 200, "GET {ep} failed");
    }
}

#[tokio::test]
async fn test_arena_parallel_race_and_analytics_prompts_rules() {
    let (mock_url, _mock_task) = spawn_mock_llm(|_| async {
        json!({
            "choices": [{"message": {"role": "assistant", "content": "arena-candidate-answer"}}],
            "usage": {"prompt_tokens": 2, "completion_tokens": 2, "total_tokens": 4}
        })
    })
    .await;

    let th = new_test_server("arena", "UNUSED_ARENA").await;
    let key_env = "DMB_TEST_ARENA_KEY";
    std::env::set_var(key_env, "dummy");
    th.srv.providers.registry.register_custom(
        "mock-arena",
        "Mock Arena",
        CustomProviderEntry {
            base_url: mock_url,
            api: "openai-completions".to_string(),
            api_key: key_env.to_string(),
            models: vec![
                CustomModelDef {
                    id: "a1".to_string(),
                    name: String::new(),
                },
                CustomModelDef {
                    id: "a2".to_string(),
                    name: String::new(),
                },
            ],
            ..Default::default()
        },
    );

    // 1. Launch parallel 2-candidate Arena match
    let resp = th
        .client
        .post(format!("{}/api/studio/arena/run", th.base_url))
        .json(&json!({
            "prompt": "Explain f2p gate",
            "repo_root": "",
            "candidates": [
                {"harness": "direct", "model": "mock-arena/a1"},
                {"harness": "direct", "model": "mock-arena/a2"}
            ]
        }))
        .send()
        .await
        .unwrap();
    assert_eq!(resp.status(), 202);
    let m: Value = resp.json().await.unwrap();
    let mid = m["id"].as_str().unwrap().to_string();

    let mut final_status = String::new();
    for _ in 0..40 {
        let st: Value = th
            .client
            .get(format!("{}/api/studio/arena/{mid}", th.base_url))
            .send()
            .await
            .unwrap()
            .json()
            .await
            .unwrap();
        final_status = st["status"].as_str().unwrap_or("").to_string();
        if final_status == "completed" {
            break;
        }
        tokio::time::sleep(Duration::from_millis(80)).await;
    }
    assert_eq!(final_status, "completed");

    // 2. Prompt snapshot + Rule Approve/Reject + Analytics + MCP Servers + Tier-3 SSH Sandbox
    let repo_root = th.srv.cfg.read().unwrap().repo_root.clone();
    std::fs::write(Path::new(&repo_root).join("AGENTS.md"), "# Test Agents\n").unwrap();
    let rp = th
        .client
        .post(format!("{}/api/studio/prompts", th.base_url))
        .json(&json!({"path": "AGENTS.md", "note": "v1"}))
        .send()
        .await
        .unwrap();
    assert_eq!(rp.status(), 200);

    let rr = th
        .client
        .post(format!("{}/api/studio/rules/decide", th.base_url))
        .json(&json!({"rule_id": "AGENTS.md", "decision": "approved", "note": "ok"}))
        .send()
        .await
        .unwrap();
    assert_eq!(rr.status(), 200);

    for ep in [
        "/api/studio/analytics",
        "/api/studio/prompts",
        "/api/studio/mcp/servers",
    ] {
        let r = th.client.get(format!("{}{ep}", th.base_url)).send().await.unwrap();
        assert_eq!(r.status(), 200, "GET {ep} failed");
    }

    // Tier-3 SSH sandbox requires explicit opt-in (rejected by default)
    assert!(th
        .srv
        .sandbox
        .create(
            "spark-box",
            "ssh",
            "spark-10686.tail48ade4.ts.net:/tmp/dmb-test",
            "",
            None,
        )
        .await
        .is_err());

    th.srv.sandbox.set_allow_ssh(true);
    let sb = th
        .srv
        .sandbox
        .create(
            "spark-box",
            "ssh",
            "spark-10686.tail48ade4.ts.net:/tmp/dmb-test",
            "",
            None,
        )
        .await
        .unwrap();
    assert_eq!(sb.tier, "ssh");
    assert_eq!(sb.ssh_host, "spark-10686.tail48ade4.ts.net");
}

#[tokio::test]
async fn test_direct_agent_external_mcp_tool_dispatch() {
    let step = Arc::new(AtomicUsize::new(0));
    let step_c = step.clone();
    let (mock_url, _mock_task) = spawn_mock_llm(move |_| {
        let step_c = step_c.clone();
        async move {
            let cur = step_c.fetch_add(1, Ordering::SeqCst) + 1;
            if cur == 1 {
                json!({
                    "choices": [{
                        "message": {
                            "role": "assistant",
                            "tool_calls": [{
                                "id": "m1",
                                "type": "function",
                                "function": {"name": "mcp__orca__status", "arguments": "{}"}
                            }]
                        }
                    }]
                })
            } else {
                json!({
                    "choices": [{
                        "message": {"role": "assistant", "content": "MCP status checked"}
                    }]
                })
            }
        }
    })
    .await;

    let th = new_test_server("ext-mcp", "UNUSED_EXT").await;
    let key_env = "DMB_TEST_MCP_KEY";
    std::env::set_var(key_env, "dummy");
    th.srv.providers.registry.register_custom(
        "mock-mcp",
        "Mock MCP",
        CustomProviderEntry {
            base_url: mock_url,
            api: "openai-completions".to_string(),
            api_key: key_env.to_string(),
            models: vec![CustomModelDef {
                id: "m1".to_string(),
                name: String::new(),
            }],
            ..Default::default()
        },
    );

    let called_mcp = Arc::new(std::sync::atomic::AtomicBool::new(false));
    let cm = called_mcp.clone();
    let ws = TempDirGuard::new("mcp-ws");
    let res = th
        .srv
        .providers
        .run_agent_loop(AgentLoopRequest {
            model: "mock-mcp/m1".to_string(),
            prompt: "check orca".to_string(),
            work_dir: ws.str_path(),
            external_tools: vec![json!({
                "name": "mcp__orca__status",
                "description": "orca status",
                "parameters": {"type": "object", "properties": {}}
            })],
            external_tool_call: Some(Arc::new(move |name: String, _args: Map<String, Value>| {
                let cm = cm.clone();
                Box::pin(async move {
                    if name == "mcp__orca__status" {
                        cm.store(true, Ordering::SeqCst);
                    }
                    Ok(r#"{"running":true}"#.to_string())
                })
            })),
            ..Default::default()
        })
        .await
        .unwrap();

    assert!(called_mcp.load(Ordering::SeqCst));
    assert!(res.final_text.contains("MCP status checked"));
}

#[tokio::test]
async fn test_security_hardening_auth_cors_path_containment_and_ssrf() {
    let th = new_test_server("security", "UNUSED_SEC").await;
    th.srv.cfg.write().unwrap().auth_token = "super-secret-studio-token".to_string();

    // 1. AuthToken protects endpoints
    for ep in [
        "/threads",
        "/mcp",
        "/v1/models",
        "/api/v2/sandboxes/boxes",
        "/api/studio/providers",
    ] {
        let r = th.client.get(format!("{}{ep}", th.base_url)).send().await.unwrap();
        assert_eq!(r.status(), 401, "expected 401 on {ep}");
    }

    // Authorized request reflects loopback Origin
    let resp = th
        .client
        .get(format!("{}/v1/models", th.base_url))
        .header("Authorization", "Bearer super-secret-studio-token")
        .header("Origin", "http://127.0.0.1:8765")
        .send()
        .await
        .unwrap();
    assert_eq!(resp.status(), 200);
    assert_eq!(
        resp.headers()
            .get("access-control-allow-origin")
            .and_then(|v| v.to_str().ok()),
        Some("http://127.0.0.1:8765")
    );

    // 2. Cross-origin mutating request blocked (403)
    let evil = th
        .client
        .post(format!("{}/mcp", th.base_url))
        .header("Authorization", "Bearer super-secret-studio-token")
        .header("Origin", "https://evil.example")
        .json(&json!({"jsonrpc": "2.0", "id": 1, "method": "tools/list"}))
        .send()
        .await
        .unwrap();
    assert_eq!(evil.status(), 403);

    // 3. DNS rebinding Host header rejected (403)
    let rebind = th
        .client
        .get(format!("{}/ok", th.base_url))
        .header("Host", "evil.attacker.com:8765")
        .send()
        .await
        .unwrap();
    assert_eq!(rebind.status(), 403);

    // 4. Path traversal rejected (403)
    let outside = TempDirGuard::new("outside");
    let outside_file = outside.path().join("secret.md");
    std::fs::write(&outside_file, "TOP SECRET").unwrap();
    let outside_file_slash = outside_file.to_string_lossy().replace('\\', "/");
    let outside_dir_slash = outside.str_path().replace('\\', "/");

    let cases = [
        ("POST", "/api/studio/prompts".to_string(), json!({"path": outside_file_slash})),
        ("POST", "/api/studio/prompts".to_string(), json!({"path": "../../outside.md"})),
        ("GET", format!("/api/studio/memory?repo={outside_dir_slash}"), Value::Null),
        (
            "POST",
            "/api/studio/rules/decide".to_string(),
            json!({"repo": outside_dir_slash, "rule_id": "r1", "decision": "approved"}),
        ),
    ];
    for (method, path, body) in cases {
        let req = if method == "POST" {
            th.client
                .post(format!("{}{path}", th.base_url))
                .header("Authorization", "Bearer super-secret-studio-token")
                .json(&body)
        } else {
            th.client
                .get(format!("{}{path}", th.base_url))
                .header("Authorization", "Bearer super-secret-studio-token")
        };
        let res = req.send().await.unwrap();
        assert_eq!(res.status(), 403, "expected 403 for {method} {path}");
    }

    // 5. Sandbox name traversal & SSH option injection blocked
    let repo_root = th.srv.cfg.read().unwrap().repo_root.clone();
    assert!(th
        .srv
        .sandbox
        .create("../escape", "worktree", &repo_root, "", None)
        .await
        .is_err());
    assert!(th
        .srv
        .sandbox
        .create("ssh-bad", "ssh", "-oProxyCommand=id", "", None)
        .await
        .is_err());

    // 6. Guard CheckPath stops non-canonical ../repo/.git/hooks bypass; read_file on AGENTS.md allowed
    let repo_p = Path::new(&repo_root);
    let non_canon = repo_p
        .parent()
        .unwrap()
        .join("other")
        .join("..")
        .join(repo_p.file_name().unwrap())
        .join(".git")
        .join("hooks")
        .join("pre-commit");
    assert!(!guard::check_path(&non_canon.to_string_lossy(), &repo_root, &[]).allowed);

    let fence = th.srv.guard.tool_fence(&repo_root, Vec::new());
    let mut args = Map::new();
    args.insert("path".to_string(), json!("AGENTS.md"));
    assert!(fence("read_file", &args).0, "read_file on AGENTS.md must be allowed");
    assert!(!fence("write_file", &args).0, "write_file on AGENTS.md must be blocked");
}

#[tokio::test]
async fn test_adversarial_hardening_host_get_mcp_containment_symlink_and_merge() {
    // 1. Non-loopback bind without auth_token must refuse boot
    let tmp_non_loop = TempDirGuard::new("nonloop");
    let mut bad_cfg = RuntimeConfig::default_for(&tmp_non_loop.str_path());
    bad_cfg.bind_addr = "0.0.0.0:8765".to_string();
    bad_cfg.auth_token.clear();
    assert!(
        dmb_studio::boot_with_config(bad_cfg.clone()).is_err(),
        "0.0.0.0 without auth_token must fail closed"
    );
    bad_cfg.auth_token = "strong-remote-token".to_string();
    bad_cfg.db_path = tmp_non_loop.path().join("studio.db").to_string_lossy().to_string();
    bad_cfg.omp_agent_dir = tmp_non_loop.path().join("omp").to_string_lossy().to_string();
    assert!(dmb_studio::boot_with_config(bad_cfg).is_ok());

    // 2. Host: example.com rejected (no longer allowlisted as loopback); cross-port Origin blocked
    let th = new_test_server("adv-sec", "UNUSED_ADV").await;
    let ex_host = th
        .client
        .get(format!("{}/ok", th.base_url))
        .header("Host", "example.com:8765")
        .send()
        .await
        .unwrap();
    assert_eq!(ex_host.status(), 403, "example.com Host header must be rejected");

    let cross_port_origin = th
        .client
        .post(format!("{}/mcp", th.base_url))
        .header("Origin", "http://127.0.0.1:3000")
        .json(&json!({"jsonrpc": "2.0", "id": 1, "method": "tools/list"}))
        .send()
        .await
        .unwrap();
    assert_eq!(
        cross_port_origin.status(),
        403,
        "different localhost port Origin must be blocked on mutating route"
    );

    // 3. GET must NEVER trigger state mutations on /copy, /cancel, /steer, /webhooks
    for get_mut in [
        "/threads/t1/copy",
        "/threads/t1/runs/r1/cancel",
        "/threads/t1/steer",
        "/webhooks/github",
    ] {
        let r = th
            .client
            .get(format!("{}{get_mut}", th.base_url))
            .send()
            .await
            .unwrap();
        assert_eq!(
            r.status(),
            405,
            "GET {get_mut} must return 405 Method Not Allowed"
        );
    }

    // 4. MCP thread_create & sandbox::Manager::create enforce workspace containment + reject unknown tiers
    let outside = TempDirGuard::new("outside-mcp");
    let mcp_escape: Value = th
        .client
        .post(format!("{}/mcp", th.base_url))
        .json(&json!({
            "jsonrpc": "2.0",
            "id": 99,
            "method": "tools/call",
            "params": {
                "name": "thread_create",
                "arguments": {
                    "harness": "direct",
                    "repo_root": outside.str_path(),
                    "sandbox_tier": "local"
                }
            }
        }))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    assert_eq!(
        mcp_escape["result"]["isError"],
        json!(true),
        "MCP thread_create outside workspace root must fail: {mcp_escape}"
    );
    assert!(th
        .srv
        .sandbox
        .create("escape-sb", "local", &outside.str_path(), "", None)
        .await
        .is_err());
    assert!(th
        .srv
        .sandbox
        .create("bad-tier", "bogus-tier", "", "", None)
        .await
        .is_err());

    // 5. Dangling symlink / junction rejected by resolve_safe_path and guard::check_path
    let ws = TempDirGuard::new("sym-ws");
    let out_target = TempDirGuard::new("sym-out");
    let dangling_target = out_target.path().join("nonexistent-target.txt");
    let link_path = ws.path().join("dangling-link");
    let created_dangling = {
        #[cfg(unix)]
        {
            std::os::unix::fs::symlink(&dangling_target, &link_path).is_ok()
        }
        #[cfg(windows)]
        {
            if std::os::windows::fs::symlink_file(&dangling_target, &link_path).is_ok() {
                true
            } else {
                // Fallback: NTFS directory junction requires no elevated privilege on Windows.
                let target_dir = out_target.path().join("junc-target");
                std::fs::create_dir_all(&target_dir).unwrap();
                let st = Command::new("cmd")
                    .args([
                        "/C",
                        "mklink",
                        "/J",
                        &link_path.to_string_lossy(),
                        &target_dir.to_string_lossy(),
                    ])
                    .output()
                    .map(|o| o.status.success())
                    .unwrap_or(false);
                let _ = std::fs::remove_dir(&target_dir);
                st
            }
        }
    };
    assert!(
        created_dangling,
        "expected test environment to create dangling symlink or junction"
    );
    assert!(
        dmb_studio::providers::agent_loop::resolve_safe_path(&ws.str_path(), "dangling-link")
            .is_err(),
        "dangling symlink/junction must be rejected by resolve_safe_path"
    );
    assert!(
        !guard::check_path("dangling-link", &ws.str_path(), &[]).allowed,
        "dangling symlink/junction must be rejected by guard::check_path"
    );

    // 6. Missing Host header on mutating route rejected (403/400) via raw HTTP/1.0 request
    {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        let addr_part = th.base_url.trim_start_matches("http://");
        let mut stream = tokio::net::TcpStream::connect(addr_part).await.unwrap();
        stream
            .write_all(b"POST /mcp HTTP/1.0\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n{}")
            .await
            .unwrap();
        let mut resp_buf = Vec::new();
        let _ = tokio::time::timeout(Duration::from_secs(3), stream.read_to_end(&mut resp_buf))
            .await;
        let resp_str = String::from_utf8_lossy(&resp_buf);
        assert!(
            resp_str.starts_with("HTTP/1.0 403") || resp_str.starts_with("HTTP/1.1 403"),
            "missing Host header on mutating route must be rejected with 403, got: {resp_str}"
        );
    }

    // 7. Arena async merge_winner handles >16 KiB patch without pipe deadlock & serializes concurrent merges
    let merge_repo = th._tmp.path().join("arena-merge-repo");
    std::fs::create_dir_all(&merge_repo).unwrap();
    let mpath = merge_repo.to_string_lossy().to_string();
    if Command::new("git")
        .args(["init", "-q", &mpath])
        .status()
        .map(|s| s.success())
        .unwrap_or(false)
    {
        std::fs::write(merge_repo.join("big.txt"), "line0\n").unwrap();
        let _ = Command::new("git").args(["-C", &mpath, "add", "."]).status();
        let _ = Command::new("git")
            .args([
                "-C",
                &mpath,
                "-c",
                "user.name=test",
                "-c",
                "user.email=test@localhost",
                "commit",
                "-q",
                "-m",
                "init",
            ])
            .status();
        // Generate >20 KiB valid unified diff
        let mut big_content = String::from("line0\n");
        for i in 1..=500 {
            big_content.push_str(&format!(
                "added-payload-line-{i:04}-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n"
            ));
        }
        std::fs::write(merge_repo.join("big.txt"), &big_content).unwrap();
        let diff_out = Command::new("git")
            .args(["-C", &mpath, "diff", "--"])
            .output()
            .unwrap();
        let big_diff = String::from_utf8_lossy(&diff_out.stdout).to_string();
        assert!(big_diff.len() > 20_000, "expected >20 KiB diff");
        // Reset working tree back to clean state before testing merge_winner
        let _ = Command::new("git")
            .args(["-C", &mpath, "checkout", "--", "big.txt"])
            .status();

        let rec = dmb_studio::arena::MatchRecord {
            id: "match-big-merge".to_string(),
            prompt: "big diff merge test".to_string(),
            repo_root: mpath.clone(),
            status: "completed".to_string(),
            winner_index: 0,
            merged_index: None,
            candidates: vec![dmb_studio::arena::CandidateResult {
                index: 0,
                label: "cand-0".to_string(),
                harness: "direct".to_string(),
                status: "success".to_string(),
                diff: big_diff.clone(),
                diff_lines: big_diff.lines().count(),
                ..Default::default()
            }],
            created_at: now_iso(),
            finished_at: now_iso(),
        };
        th.srv
            .store
            .put_store_item("arena_match", &rec.id, &serde_json::to_value(&rec).unwrap())
            .unwrap();
        let arena_mgr = dmb_studio::arena::Manager::new(
            th.srv.store.clone(),
            th.srv.orchestrator.clone(),
            th.srv.sandbox.clone(),
        );
        let (r1, r2) = tokio::join!(
            arena_mgr.merge_winner("match-big-merge", 0),
            arena_mgr.merge_winner("match-big-merge", 0)
        );
        let ok_count = [r1.is_ok(), r2.is_ok()].into_iter().filter(|&b| b).count();
        assert_eq!(
            ok_count, 1,
            "exactly one concurrent merge must succeed, got r1={r1:?}, r2={r2:?}"
        );
        let applied = std::fs::read_to_string(merge_repo.join("big.txt"))
            .unwrap()
            .replace("\r\n", "\n");
        assert_eq!(applied, big_content);
    }
}

#[tokio::test]
async fn test_perf_custom_key_caching_fts5_punctuation_and_async_run() {
    let th = new_test_server("perf-async", "UNUSED_PA").await;

    // 1. Custom !command API key resolution is cached across repeated calls
    let tmp_cnt = TempDirGuard::new("key-cache");
    let counter_file = tmp_cnt.path().join("count.txt");
    let spec = if cfg!(windows) {
        format!(
            "!echo x>>\"{}\" & echo cached-secret-token",
            counter_file.display()
        )
    } else {
        format!(
            "!echo x >> '{}' && echo cached-secret-token",
            counter_file.display()
        )
    };
    for _ in 0..5 {
        let tok = th
            .srv
            .providers
            .registry
            .resolve_custom_api_key(&spec)
            .unwrap();
        assert_eq!(tok, "cached-secret-token");
    }
    let raw_count = std::fs::read_to_string(&counter_file).unwrap();
    let lines: Vec<&str> = raw_count.trim().lines().collect();
    assert_eq!(
        lines.len(),
        1,
        "expected custom key command to execute once (cached), got {} times",
        lines.len()
    );

    // 2. FTS5 search with hyphens, slashes, and colons succeeds without syntax error
    let mut r_punct = RunRecord {
        id: "run-hyphen-123".to_string(),
        name: "foo/bar:baz".to_string(),
        run_type: "chain".to_string(),
        status: "success".to_string(),
        start_time: now_iso(),
        end_time: now_iso(),
        ..Default::default()
    };
    th.srv.store.upsert_run(&mut r_punct).unwrap();
    let resp = th
        .client
        .get(format!("{}/runs?q=foo/bar:baz", th.base_url))
        .send()
        .await
        .unwrap();
    assert_eq!(resp.status(), 200);
    let body: Value = resp.json().await.unwrap();
    assert_eq!(body["runs"].as_array().unwrap().len(), 1);

    // 3. Async POST /threads/:id/runs completes in background after 202 Accepted
    let (mock_url, _mock_task) = spawn_mock_llm(|_| async {
        tokio::time::sleep(Duration::from_millis(60)).await;
        json!({
            "choices": [{"message": {"role": "assistant", "content": "Async background complete"}}]
        })
    })
    .await;
    let key_env = "DMB_TEST_ASYNC_KEY";
    std::env::set_var(key_env, "dummy");
    th.srv.providers.registry.register_custom(
        "mock-async",
        "Mock Async",
        CustomProviderEntry {
            base_url: mock_url,
            api: "openai-completions".to_string(),
            api_key: key_env.to_string(),
            models: vec![CustomModelDef {
                id: "m1".to_string(),
                name: String::new(),
            }],
            ..Default::default()
        },
    );

    let thread = th
        .srv
        .orchestrator
        .create_thread("deepmode-worker", "direct", "mock-async/m1", "", "none", Value::Null)
        .await
        .unwrap();
    let ar = th
        .client
        .post(format!("{}/threads/{}/runs", th.base_url, thread.thread_id))
        .json(&json!({"prompt": "hello async"}))
        .send()
        .await
        .unwrap();
    assert_eq!(ar.status(), 202);
    let accepted: Value = ar.json().await.unwrap();
    let run_id = accepted["run_id"].as_str().unwrap().to_string();

    let mut done_status = String::new();
    for _ in 0..40 {
        if let Ok(Some(r)) = th.srv.store.get_run(&run_id) {
            done_status = r.status;
            if done_status == "success" {
                break;
            }
        }
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
    assert_eq!(done_status, "success");
}

#[tokio::test]
async fn test_wave4_security_and_lifecycle_hardening() {
    let th = new_test_server("wave4", "UNUSED_W4").await;
    let repo_root = th.srv.cfg.read().unwrap().repo_root.clone();
    let repo_p = Path::new(&repo_root);

    // 1. Host header validation stays active on unauthenticated public routes even on 0.0.0.0
    {
        let mut cfg = th.srv.cfg.write().unwrap();
        cfg.bind_addr = "0.0.0.0:8765".to_string();
        cfg.auth_token = "wave4-remote-token".to_string();
    }
    let bad_pub_host = th
        .client
        .get(format!("{}/ok", th.base_url))
        .header("Host", "evil.attacker.com:8765")
        .send()
        .await
        .unwrap();
    assert_eq!(bad_pub_host.status(), 403);
    let wildcard_pub_host = th
        .client
        .get(format!("{}/ok", th.base_url))
        .header("Host", "0.0.0.0:8765")
        .send()
        .await
        .unwrap();
    assert_eq!(wildcard_pub_host.status(), 403);
    let authed_pub_host = th
        .client
        .get(format!("{}/ok", th.base_url))
        .header("Host", "studio.lan:8765")
        .header("Authorization", "Bearer wave4-remote-token")
        .send()
        .await
        .unwrap();
    assert_eq!(authed_pub_host.status(), 200);

    // Restore loopback bind + no auth for remaining endpoint tests
    {
        let mut cfg = th.srv.cfg.write().unwrap();
        cfg.bind_addr = "127.0.0.1:8765".to_string();
        cfg.auth_token.clear();
    }

    // 2. Symlink/junction escape blocked on /api/studio/sim, /api/studio/prompts, and /api/studio/rules/decide
    let outside = TempDirGuard::new("wave4-out");
    std::fs::write(outside.path().join("leak.json"), r#"{"secret":"do-not-read"}"#).unwrap();
    std::fs::write(outside.path().join("SKILL.md"), "EXTERNAL_PROMPT_SECRET").unwrap();
    let sim_parent = repo_p.join(".deepmodebot");
    std::fs::create_dir_all(&sim_parent).unwrap();
    let sim_link = sim_parent.join("sim");
    let rules_link = sim_parent.join("rules");
    let skills_parent = repo_p.join(".agents").join("skills");
    std::fs::create_dir_all(&skills_parent).unwrap();
    let skill_link = skills_parent.join("escaped-skill");

    let make_dir_link = |link: &Path, target: &Path| -> bool {
        #[cfg(unix)]
        {
            std::os::unix::fs::symlink(target, link).is_ok()
        }
        #[cfg(windows)]
        {
            Command::new("cmd")
                .args(["/D", "/C", "mklink", "/J"])
                .arg(link)
                .arg(target)
                .output()
                .map(|o| o.status.success())
                .unwrap_or(false)
        }
    };
    assert!(make_dir_link(&sim_link, outside.path()));
    assert!(make_dir_link(&rules_link, outside.path()));
    assert!(make_dir_link(&skill_link, outside.path()));

    let sim_resp = th
        .client
        .get(format!("{}/api/studio/sim", th.base_url))
        .send()
        .await
        .unwrap();
    assert_eq!(sim_resp.status(), 403, "escaped .deepmodebot/sim must return 403");

    let prompts_resp: Value = th
        .client
        .get(format!("{}/api/studio/prompts", th.base_url))
        .send()
        .await
        .unwrap()
        .json()
        .await
        .unwrap();
    assert!(
        !prompts_resp.to_string().contains("EXTERNAL_PROMPT_SECRET"),
        "GET /api/studio/prompts leaked symlinked external file: {prompts_resp}"
    );

    let decide_resp = th
        .client
        .post(format!("{}/api/studio/rules/decide", th.base_url))
        .json(&json!({"rule_id": "r-escape", "decision": "approved"}))
        .send()
        .await
        .unwrap();
    assert_eq!(decide_resp.status(), 403, "escaped .deepmodebot/rules must return 403");
    assert!(
        !outside.path().join("ledger.json").exists(),
        "symlinked rules dir must not allow external overwrite"
    );

    // 3. POST /api/studio/config rejects invalid default_sandbox and allowed_harnesses
    let bad_sb_cfg = th
        .client
        .post(format!("{}/api/studio/config", th.base_url))
        .json(&json!({"default_sandbox": "malicious-tier"}))
        .send()
        .await
        .unwrap();
    assert_eq!(bad_sb_cfg.status(), 400);

    let bad_h_cfg = th
        .client
        .post(format!("{}/api/studio/config", th.base_url))
        .json(&json!({"allowed_harnesses": ["bogus-harness"]}))
        .send()
        .await
        .unwrap();
    assert_eq!(bad_h_cfg.status(), 400);

    // 4. Nonexistent thread does not leak into thread_mu; DELETE /threads/:id cleans up sandbox
    let missing_err = th
        .srv
        .orchestrator
        .execute_run(
            "nonexistent-thread-xyz",
            dmb_studio::orchestrator::RunInput {
                prompt: "hi".to_string(),
                ..Default::default()
            },
        )
        .await;
    assert!(missing_err.is_err());
    assert_eq!(
        th.srv.orchestrator.thread_lock_count(),
        0,
        "missing thread must not insert into thread_mu"
    );

    let t_with_sb = th
        .srv
        .orchestrator
        .create_thread("deepmode-worker", "direct", "", &repo_root, "local", Value::Null)
        .await
        .unwrap();
    assert!(
        th.srv
            .sandbox
            .list()
            .iter()
            .any(|s| s.thread_id == t_with_sb.thread_id),
        "expected sandbox associated with thread"
    );
    let del_resp = th
        .client
        .delete(format!("{}/threads/{}", th.base_url, t_with_sb.thread_id))
        .send()
        .await
        .unwrap();
    assert_eq!(del_resp.status(), 200);
    assert!(
        !th.srv
            .sandbox
            .list()
            .iter()
            .any(|s| s.thread_id == t_with_sb.thread_id),
        "DELETE /threads/:id must remove thread sandbox"
    );

    // 5. Arena rejects >8 candidates with 400
    let too_many_cands: Vec<Value> = (0..9)
        .map(|i| json!({"label": format!("c{i}"), "harness": "direct"}))
        .collect();
    let arena_bad = th
        .client
        .post(format!("{}/api/studio/arena", th.base_url))
        .json(&json!({"prompt": "race", "candidates": too_many_cands}))
        .send()
        .await
        .unwrap();
    assert_eq!(arena_bad.status(), 400);
}

#[tokio::test]
async fn test_cli_runner_prefix_resolution_max_attempts_and_studio_lifecycle() {
    let th = new_test_server("cli-runner", "TEST_CLI_RUNNER_KEY").await;
    let repo_root = th._tmp.str_path();

    let mut t1 = th
        .srv
        .orchestrator
        .create_thread(
            "deepmode-worker",
            "direct",
            "",
            &repo_root,
            "none",
            json!({"source": "deepmode-cli"}),
        )
        .await
        .unwrap();
    let prefix: String = t1.thread_id.chars().take(8).collect();

    let resolved =
        dmb_studio::cli_runner::resolve_thread_by_prefix(&th.srv.store, &prefix).unwrap();
    assert_eq!(resolved.thread_id, t1.thread_id);

    let latest =
        dmb_studio::cli_runner::latest_thread_for_repo(&th.srv.store, Path::new(&repo_root))
            .unwrap()
            .expect("expected latest thread for repo");
    assert_eq!(latest.thread_id, t1.thread_id);

    // Simulate a busy thread + running run and verify RunInput deserializes max_attempts
    let input: dmb_studio::orchestrator::RunInput = serde_json::from_value(json!({
        "prompt": "verify gates",
        "max_attempts": 3,
        "force_code_gates": true
    }))
    .unwrap();
    assert_eq!(input.max_attempts, 3);
    assert!(input.force_code_gates);

    t1.status = "busy".to_string();
    th.srv.store.update_thread(&mut t1).unwrap();
    let mut active_run = RunRecord {
        id: Uuid::new_v4().to_string(),
        thread_id: t1.thread_id.clone(),
        name: "cli-test".to_string(),
        run_type: "chain".to_string(),
        status: "running".to_string(),
        harness: "direct".to_string(),
        start_time: now_iso(),
        ..Default::default()
    };
    th.srv.store.upsert_run(&mut active_run).unwrap();

    // Live Studio HTTP cancel endpoint handles the thread/run cleanly
    let cancel_resp = th
        .client
        .post(format!(
            "{}/threads/{}/runs/{}/cancel",
            th.base_url, t1.thread_id, active_run.id
        ))
        .send()
        .await
        .unwrap();
    assert_eq!(cancel_resp.status(), 200);
}
