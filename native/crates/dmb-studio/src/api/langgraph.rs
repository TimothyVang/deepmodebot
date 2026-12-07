use crate::api::{json_resp, json_ser, Server};
use crate::orchestrator::RunInput;
use crate::providers::{ChatMessage, CompletionRequest};
use crate::store::{now_iso, RunFilter, RunRecord, ScheduleRecord};
use axum::body::{to_bytes, Body};
use axum::extract::{Path as AxumPath, Query, State};
use axum::http::{Method, StatusCode};
use axum::response::sse::{Event, Sse};
use axum::response::{IntoResponse, Response};
use chrono::{SecondsFormat, Utc};
use serde::Deserialize;
use serde_json::{json, Value};
use std::collections::HashMap;
use std::convert::Infallible;
use std::sync::Arc;
use std::time::{Duration, Instant};
use tokio::sync::mpsc;
use tokio_stream::wrappers::ReceiverStream;
use uuid::Uuid;

pub async fn handle_assistants_search(State(srv): State<Arc<Server>>) -> Response<Body> {
    let now = now_iso();
    let (default_harness, use_sub) = {
        let cfg = srv.cfg.read().unwrap_or_else(|e| e.into_inner());
        (cfg.default_harness.clone(), cfg.use_subscription)
    };
    json_resp(
        StatusCode::OK,
        json!([{
            "assistant_id": "deepmode-worker",
            "graph_id": "deepmode-worker",
            "name": "Deepmode Worker (Guarded Multi-Harness)",
            "config": {"configurable": {"default_harness": default_harness}},
            "metadata": {"self_hosted": true, "subscription_first": use_sub},
            "created_at": now,
            "updated_at": now
        }]),
    )
}

pub async fn handle_threads_search(State(srv): State<Arc<Server>>) -> Response<Body> {
    match srv.store.list_threads(100) {
        Ok(threads) => json_ser(StatusCode::OK, &threads),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_threads_root(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    match method {
        Method::GET => handle_threads_search(State(srv)).await,
        Method::POST => {
            let raw = match to_bytes(body, 4 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            #[derive(Default, Deserialize)]
            struct CreateThreadReq {
                #[serde(default)]
                assistant_id: String,
                #[serde(default)]
                harness: String,
                #[serde(default)]
                model: String,
                #[serde(default)]
                repo_root: String,
                #[serde(default)]
                sandbox_tier: String,
                #[serde(default)]
                metadata: Value,
            }
            let req: CreateThreadReq = if raw.is_empty() {
                CreateThreadReq::default()
            } else {
                match serde_json::from_slice(&raw) {
                    Ok(r) => r,
                    Err(e) => {
                        return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()}))
                    }
                }
            };
            let mut repo_root = req.repo_root;
            if req.sandbox_tier != "ssh" && !repo_root.is_empty() {
                match srv.resolve_repo_root(&repo_root) {
                    Ok(r) => repo_root = r,
                    Err(e) => return json_resp(StatusCode::FORBIDDEN, json!({"error": e})),
                }
            }
            match srv
                .orchestrator
                .create_thread(
                    &req.assistant_id,
                    &req.harness,
                    &req.model,
                    &repo_root,
                    &req.sandbox_tier,
                    req.metadata,
                )
                .await
            {
                Ok(t) => json_ser(StatusCode::OK, &t),
                Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
            }
        }
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET or POST required"}),
        ),
    }
}

pub async fn handle_thread_by_id(
    State(srv): State<Arc<Server>>,
    method: Method,
    AxumPath(tid): AxumPath<String>,
) -> Response<Body> {
    match method {
        Method::GET => match srv.store.get_thread(&tid) {
            Ok(Some(t)) => json_ser(StatusCode::OK, &t),
            _ => json_resp(StatusCode::NOT_FOUND, json!({"error": "thread not found"})),
        },
        Method::DELETE => {
            let _ = srv.orchestrator.delete_thread(&tid).await;
            json_resp(StatusCode::OK, json!({"deleted": tid}))
        }
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET or DELETE required"}),
        ),
    }
}

pub async fn handle_thread_state(
    State(srv): State<Arc<Server>>,
    AxumPath(tid): AxumPath<String>,
) -> Response<Body> {
    let t = match srv.store.get_thread(&tid) {
        Ok(Some(t)) => t,
        _ => return json_resp(StatusCode::NOT_FOUND, json!({"error": "thread not found"})),
    };
    let cp_id = srv
        .store
        .latest_checkpoint_meta(&tid)
        .ok()
        .flatten()
        .map(|c| c.checkpoint_id)
        .unwrap_or_default();
    json_resp(
        StatusCode::OK,
        json!({
            "values": t.values,
            "next": [],
            "checkpoint": {"thread_id": tid, "checkpoint_id": cp_id},
            "metadata": t.metadata,
            "created_at": t.updated_at
        }),
    )
}

pub async fn handle_thread_history(
    State(srv): State<Arc<Server>>,
    AxumPath(tid): AxumPath<String>,
) -> Response<Body> {
    match srv.store.list_checkpoints(&tid) {
        Ok(cps) => json_ser(StatusCode::OK, &cps),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_thread_copy(
    State(srv): State<Arc<Server>>,
    AxumPath(tid): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    let raw = to_bytes(body, 2 << 20).await.unwrap_or_default();
    #[derive(Default, Deserialize)]
    struct CopyReq {
        #[serde(default)]
        checkpoint_id: String,
        #[serde(default)]
        harness: String,
        #[serde(default)]
        model: String,
    }
    let req: CopyReq = serde_json::from_slice(&raw).unwrap_or_default();
    match srv
        .orchestrator
        .fork_thread(&tid, &req.checkpoint_id, &req.harness, &req.model)
        .await
    {
        Ok(child) => json_ser(StatusCode::OK, &child),
        Err(e) => json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    }
}

pub async fn handle_thread_runs(
    State(srv): State<Arc<Server>>,
    method: Method,
    AxumPath(tid): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    if method == Method::GET {
        let runs = srv
            .store
            .list_runs(RunFilter {
                thread_id: tid,
                root_only: true,
                limit: 100,
                ..Default::default()
            })
            .unwrap_or_default();
        return json_ser(StatusCode::OK, &runs);
    }
    if method == Method::POST {
        let mut input = match parse_run_input(body).await {
            Ok(i) => i,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
        };
        let run_id = Uuid::new_v4().to_string();
        input.run_id = run_id.clone();
        let orch = srv.orchestrator.clone();
        let tid_bg = tid.clone();
        tokio::spawn(async move {
            let _ = tokio::time::timeout(
                Duration::from_secs(30 * 60),
                orch.execute_run(&tid_bg, input),
            )
            .await;
        });
        return json_resp(
            StatusCode::ACCEPTED,
            json!({
                "run_id": run_id,
                "thread_id": tid,
                "status": "pending",
                "created_at": now_iso()
            }),
        );
    }
    json_resp(
        StatusCode::METHOD_NOT_ALLOWED,
        json!({"error": "GET or POST required"}),
    )
}

pub async fn handle_thread_runs_wait(
    State(srv): State<Arc<Server>>,
    AxumPath(tid): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    let input = match parse_run_input(body).await {
        Ok(i) => i,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    };
    match srv.orchestrator.execute_run(&tid, input).await {
        Ok(run) => json_ser(StatusCode::OK, &run),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_thread_runs_stream(
    State(srv): State<Arc<Server>>,
    AxumPath(tid): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    let input = match parse_run_input(body).await {
        Ok(i) => i,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e})),
    };
    let mut sub = srv.orchestrator.subscribe(&tid);
    let (tx, rx) = mpsc::channel::<Result<Event, Infallible>>(64);
    let orch = srv.orchestrator.clone();
    let tid_run = tid.clone();

    tokio::spawn(async move {
        let mut run_handle = tokio::spawn(async move { orch.execute_run(&tid_run, input).await });
        let mut terminated = false;
        loop {
            tokio::select! {
                ev_opt = sub.rx.recv() => {
                    let Some(ev) = ev_opt else { break; };
                    let is_end = ev.event == "end" || ev.event == "error";
                    let data_str = serde_json::to_string(&ev.data).unwrap_or_else(|_| "{}".to_string());
                    if tx.send(Ok(Event::default().event(ev.event.as_str()).data(data_str))).await.is_err() {
                        break;
                    }
                    if is_end {
                        break;
                    }
                }
                res = &mut run_handle => {
                    // Drain remaining buffered events
                    while let Ok(ev) = sub.rx.try_recv() {
                        let is_end = ev.event == "end" || ev.event == "error";
                        let data_str = serde_json::to_string(&ev.data).unwrap_or_else(|_| "{}".to_string());
                        if tx.send(Ok(Event::default().event(ev.event.as_str()).data(data_str))).await.is_err() {
                            terminated = true;
                            break;
                        }
                        if is_end {
                            terminated = true;
                        }
                    }
                    if !terminated {
                        if let Ok(Err(e)) = res {
                            let _ = tx.send(Ok(Event::default().event("error").data(json!({"error": e}).to_string()))).await;
                        }
                    }
                    break;
                }
            }
        }
    });

    Sse::new(ReceiverStream::new(rx))
        .keep_alive(axum::response::sse::KeepAlive::new())
        .into_response()
}

pub async fn handle_thread_run_cancel(
    State(srv): State<Arc<Server>>,
    AxumPath((_tid, run_id)): AxumPath<(String, String)>,
) -> Response<Body> {
    let ok = srv.orchestrator.cancel_run(&run_id);
    json_resp(StatusCode::OK, json!({"cancelled": ok, "run_id": run_id}))
}

async fn parse_run_input(body: Body) -> Result<RunInput, String> {
    let raw = to_bytes(body, 8 << 20).await.map_err(|e| e.to_string())?;
    let val: Value = if raw.is_empty() {
        json!({})
    } else {
        serde_json::from_slice(&raw).map_err(|e| e.to_string())?
    };
    let mut prompt = val
        .get("prompt")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string();
    if prompt.is_empty() {
        if let Some(in_obj) = val.get("input").and_then(|v| v.as_object()) {
            if let Some(p) = in_obj.get("prompt").and_then(|v| v.as_str()) {
                prompt = p.to_string();
            } else if let Some(q) = in_obj.get("query").and_then(|v| v.as_str()) {
                prompt = q.to_string();
            } else if let Some(msgs) = in_obj.get("messages").and_then(|v| v.as_array()) {
                if let Some(last) = msgs.last() {
                    if let Some(c) = last.get("content").and_then(|v| v.as_str()) {
                        prompt = c.to_string();
                    }
                }
            }
        }
    }
    let mut harness = val
        .get("harness")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string();
    if harness.is_empty() {
        if let Some(h) = val
            .pointer("/config/configurable/harness")
            .and_then(|v| v.as_str())
        {
            harness = h.to_string();
        }
    }
    let mut model = val
        .get("model")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string();
    if model.is_empty() {
        if let Some(m) = val
            .pointer("/config/configurable/model")
            .and_then(|v| v.as_str())
        {
            model = m.to_string();
        }
    }
    let force_code_gates = val
        .get("force_code_gates")
        .and_then(|v| v.as_bool())
        .unwrap_or(false);

    Ok(RunInput {
        prompt,
        harness,
        model,
        force_code_gates,
        ..Default::default()
    })
}

pub async fn handle_store_items(
    State(srv): State<Arc<Server>>,
    method: Method,
    Query(q): Query<HashMap<String, String>>,
    body: Body,
) -> Response<Body> {
    match method {
        Method::PUT | Method::POST => {
            let raw = match to_bytes(body, 8 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            #[derive(Deserialize)]
            struct PutItem {
                #[serde(default)]
                namespace: Vec<String>,
                #[serde(default)]
                key: String,
                #[serde(default)]
                value: Value,
            }
            let item: PutItem = match serde_json::from_slice(&raw) {
                Ok(i) => i,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            let ns = item.namespace.join("/");
            if let Err(e) = srv.store.put_store_item(&ns, &item.key, &item.value) {
                return json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e}));
            }
            json_resp(StatusCode::OK, json!({"ok": true}))
        }
        Method::GET => {
            let ns = q.get("namespace").cloned().unwrap_or_default();
            let key = q.get("key").cloned().unwrap_or_default();
            match srv.store.get_store_item(&ns, &key) {
                Ok(Some(val)) => {
                    let ns_parts: Vec<&str> = ns.split('/').collect();
                    json_resp(
                        StatusCode::OK,
                        json!({"namespace": ns_parts, "key": key, "value": val}),
                    )
                }
                Ok(None) => json_resp(StatusCode::NOT_FOUND, json!({"error": "item not found"})),
                Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
            }
        }
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET/PUT/POST required"}),
        ),
    }
}

pub async fn handle_crons(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    if method == Method::POST {
        let raw = match to_bytes(body, 2 << 20).await {
            Ok(b) => b,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        };
        let mut sc: ScheduleRecord = match serde_json::from_slice(&raw) {
            Ok(s) => s,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        };
        sc.enabled = true;
        if let Err(e) = srv.store.save_schedule(&mut sc) {
            return json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e}));
        }
        return json_ser(StatusCode::OK, &sc);
    }
    match srv.store.list_schedules() {
        Ok(list) => json_ser(StatusCode::OK, &list),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_openai_models(State(srv): State<Arc<Server>>) -> Response<Body> {
    let summaries = srv.providers.list_summaries(true);
    let now = Utc::now().timestamp();
    let mut data = Vec::new();
    for ps in summaries {
        let models = if !ps.models.is_empty() {
            ps.models
        } else if !ps.default_model.is_empty() {
            vec![ps.default_model]
        } else {
            Vec::new()
        };
        for mid in models {
            data.push(json!({
                "id": format!("{}/{mid}", ps.id),
                "object": "model",
                "created": now,
                "owned_by": ps.id
            }));
        }
    }
    json_resp(StatusCode::OK, json!({"object": "list", "data": data}))
}

pub async fn handle_openai_chat(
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
    let raw = match to_bytes(body, 16 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let req: CompletionRequest = match serde_json::from_slice(&raw) {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let start_instant = Instant::now();
    let start_iso = Utc::now().to_rfc3339_opts(SecondsFormat::Nanos, true);
    let res = match srv.providers.complete(req.clone()).await {
        Ok(r) => r,
        Err(e) => {
            return json_resp(StatusCode::BAD_GATEWAY, json!({"error": {"message": e}}));
        }
    };

    let mut run = RunRecord {
        id: Uuid::new_v4().to_string(),
        session_name: "provider-gateway".to_string(),
        name: format!("gateway:{}/{}", res.provider, res.model),
        run_type: "llm".to_string(),
        status: "success".to_string(),
        harness: "provider-gateway".to_string(),
        provider: res.provider.clone(),
        model: res.model.clone(),
        start_time: start_iso,
        end_time: now_iso(),
        latency_ms: start_instant.elapsed().as_millis() as i64,
        prompt_tokens: res.prompt_tokens,
        completion_tokens: res.completion_tokens,
        total_tokens: res.total_tokens,
        inputs: serde_json::to_value(&req).unwrap_or(json!({})),
        outputs: json!({"text": res.text}),
        tags: vec!["gateway".to_string(), res.provider.clone()],
        ..Default::default()
    };
    let _ = srv.store.upsert_run(&mut run);

    let cid = format!("chatcmpl-{}", &Uuid::new_v4().to_string()[..12]);
    let mdl = format!("{}/{}", res.provider, res.model);
    let now = Utc::now().timestamp();

    if req.stream {
        let chunk1 = json!({
            "id": cid,
            "object": "chat.completion.chunk",
            "created": now,
            "model": mdl,
            "choices": [{"index": 0, "delta": {"role": "assistant", "content": res.text}, "finish_reason": null}]
        });
        let chunk2 = json!({
            "id": cid,
            "object": "chat.completion.chunk",
            "created": now,
            "model": mdl,
            "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]
        });
        let sse_body = format!("data: {chunk1}\n\ndata: {chunk2}\n\ndata: [DONE]\n\n");
        return Response::builder()
            .status(StatusCode::OK)
            .header("Content-Type", "text/event-stream")
            .header("Cache-Control", "no-cache")
            .header("Connection", "keep-alive")
            .body(Body::from(sse_body))
            .expect("valid http response");
    }

    json_resp(
        StatusCode::OK,
        json!({
            "id": cid,
            "object": "chat.completion",
            "created": now,
            "model": mdl,
            "choices": [{
                "index": 0,
                "finish_reason": "stop",
                "message": {"role": "assistant", "content": res.text}
            }],
            "usage": {
                "prompt_tokens": res.prompt_tokens,
                "completion_tokens": res.completion_tokens,
                "total_tokens": res.total_tokens
            }
        }),
    )
}

pub async fn handle_openai_responses(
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
    let raw = match to_bytes(body, 16 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let parsed: Value = match serde_json::from_slice(&raw) {
        Ok(v) => v,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let model = parsed
        .get("model")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string();
    let mut msgs = Vec::new();
    match parsed.get("input") {
        Some(Value::String(s)) => {
            msgs.push(ChatMessage {
                role: "user".to_string(),
                content: s.clone(),
            });
        }
        Some(Value::Array(arr)) => {
            for item in arr {
                if let Some(m) = item.as_object() {
                    let role = m
                        .get("role")
                        .and_then(|v| v.as_str())
                        .filter(|s| !s.is_empty())
                        .unwrap_or("user")
                        .to_string();
                    let content = m
                        .get("content")
                        .and_then(|v| v.as_str())
                        .unwrap_or("")
                        .to_string();
                    msgs.push(ChatMessage { role, content });
                }
            }
        }
        _ => {}
    }
    let res = match srv
        .providers
        .complete(CompletionRequest {
            model,
            messages: msgs,
            ..Default::default()
        })
        .await
    {
        Ok(r) => r,
        Err(e) => return json_resp(StatusCode::BAD_GATEWAY, json!({"error": {"message": e}})),
    };
    json_resp(
        StatusCode::OK,
        json!({
            "id": format!("resp_{}", &Uuid::new_v4().to_string()[..12]),
            "object": "response",
            "model": format!("{}/{}", res.provider, res.model),
            "output_text": res.text,
            "output": [{
                "type": "message",
                "role": "assistant",
                "content": [{"type": "output_text", "text": res.text}]
            }],
            "usage": {
                "input_tokens": res.prompt_tokens,
                "output_tokens": res.completion_tokens,
                "total_tokens": res.total_tokens
            }
        }),
    )
}
