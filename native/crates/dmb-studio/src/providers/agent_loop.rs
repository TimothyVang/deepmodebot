use crate::providers::omp_store::{Pool, ResolvedCredential};
use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};
use std::future::Future;
use std::path::{Path, PathBuf};
use std::pin::Pin;
use std::sync::Arc;
use std::time::Duration;
use tokio::process::Command;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ToolCall {
    pub id: String,
    pub name: String,
    pub arguments: Map<String, Value>,
}

pub type ToolFenceFn = Arc<dyn Fn(&str, &Map<String, Value>) -> (bool, String) + Send + Sync>;
pub type OnAgentEventFn = Arc<dyn Fn(AgentEvent) + Send + Sync>;
pub type ExternalToolFn = Arc<
    dyn Fn(String, Map<String, Value>) -> Pin<Box<dyn Future<Output = Result<String, String>> + Send>>
        + Send
        + Sync,
>;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct AgentEvent {
    pub kind: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub text: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tool_name: String,
    #[serde(default, skip_serializing_if = "Value::is_null")]
    pub tool_input: Value,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub command: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub file_path: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub exit_code: Option<i32>,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub tokens_in: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub tokens_out: i64,
}

fn is_zero_i64(v: &i64) -> bool {
    *v == 0
}

#[derive(Default)]
pub struct AgentLoopRequest {
    pub model: String,
    pub system_prompt: String,
    pub prompt: String,
    pub work_dir: String,
    pub max_steps: usize,
    pub fence: Option<ToolFenceFn>,
    pub external_tools: Vec<Value>,
    pub external_tool_call: Option<ExternalToolFn>,
    pub on_event: Option<OnAgentEventFn>,
}

#[derive(Debug, Clone, Default)]
pub struct AgentLoopResult {
    pub provider: String,
    pub model: String,
    pub final_text: String,
    pub events: Vec<AgentEvent>,
    pub prompt_tokens: i64,
    pub completion_tokens: i64,
    pub total_tokens: i64,
    pub steps: usize,
}

pub fn built_in_tool_specs() -> Vec<Value> {
    vec![
        json!({
            "name": "read_file",
            "description": "Read a text file inside the workspace.",
            "parameters": {
                "type": "object",
                "required": ["path"],
                "properties": {
                    "path": {"type": "string", "description": "Workspace-relative or absolute path"},
                    "start_line": {"type": "integer"},
                    "end_line": {"type": "integer"}
                }
            }
        }),
        json!({
            "name": "write_file",
            "description": "Create or overwrite a file inside the workspace.",
            "parameters": {
                "type": "object",
                "required": ["path", "content"],
                "properties": {
                    "path": {"type": "string"},
                    "content": {"type": "string"}
                }
            }
        }),
        json!({
            "name": "edit_file",
            "description": "Replace an exact target string in an existing workspace file.",
            "parameters": {
                "type": "object",
                "required": ["path", "target", "replacement"],
                "properties": {
                    "path": {"type": "string"},
                    "target": {"type": "string"},
                    "replacement": {"type": "string"}
                }
            }
        }),
        json!({
            "name": "glob",
            "description": "List files in the workspace matching a substring or extension pattern.",
            "parameters": {
                "type": "object",
                "properties": {
                    "pattern": {"type": "string"}
                }
            }
        }),
        json!({
            "name": "grep",
            "description": "Search text files in the workspace for a literal substring.",
            "parameters": {
                "type": "object",
                "required": ["query"],
                "properties": {
                    "query": {"type": "string"}
                }
            }
        }),
        json!({
            "name": "execute",
            "description": "Run a shell command inside the workspace and return exit code and output.",
            "parameters": {
                "type": "object",
                "required": ["command"],
                "properties": {
                    "command": {"type": "string"}
                }
            }
        }),
    ]
}

struct MsgTurn {
    role: String,
    content: String,
    tool_calls: Vec<ToolCall>,
    tool_call_id: String,
    tool_name: String,
}

impl Pool {
    pub async fn run_agent_loop(&self, req: AgentLoopRequest) -> Result<AgentLoopResult, String> {
        let (provider_id, mut model_id) = self.parse_model_spec(&req.model);
        let (base_url, dialect, def_model) = self.registry.default_base_url_and_api(&provider_id);
        if model_id.is_empty() {
            model_id = def_model;
        }
        crate::providers::gateway::validate_model_id(&model_id)?;
        let cred = self.acquire(&provider_id).await?;
        if base_url.is_empty() {
            return Err(format!(
                "provider \"{provider_id}\" has no base URL configured"
            ));
        }
        let max_steps = if req.max_steps == 0 { 12 } else { req.max_steps };
        let sys = if req.system_prompt.is_empty() {
            "You are a Deepmode coding agent running inside an isolated workspace. Use tools when inspecting or editing files or running tests; answer directly for pure questions.".to_string()
        } else {
            req.system_prompt.clone()
        };

        let mut history = vec![
            MsgTurn {
                role: "system".to_string(),
                content: sys.clone(),
                tool_calls: Vec::new(),
                tool_call_id: String::new(),
                tool_name: String::new(),
            },
            MsgTurn {
                role: "user".to_string(),
                content: req.prompt.clone(),
                tool_calls: Vec::new(),
                tool_call_id: String::new(),
                tool_name: String::new(),
            },
        ];

        let mut out = AgentLoopResult {
            provider: provider_id.clone(),
            model: model_id.clone(),
            ..Default::default()
        };

        let mut tools = built_in_tool_specs();
        tools.extend(req.external_tools.clone());

        let use_anthropic = dialect == "anthropic-messages" || provider_id == "anthropic";
        let use_gemini = dialect == "google-generative-ai"
            || provider_id == "google"
            || provider_id.contains("gemini");
        let use_responses = dialect == "openai-responses" || dialect == "openai-codex-responses";

        for step in 1..=max_steps {
            out.steps = step;
            let raw_turns: Vec<Value> = history
                .iter()
                .map(|h| {
                    let mut m = json!({"role": h.role, "content": h.content});
                    if !h.tool_calls.is_empty() {
                        let oai_calls: Vec<Value> = h
                            .tool_calls
                            .iter()
                            .map(|tc| {
                                let ab = serde_json::to_string(&tc.arguments)
                                    .unwrap_or_else(|_| "{}".to_string());
                                json!({
                                    "id": tc.id,
                                    "type": "function",
                                    "function": {"name": tc.name, "arguments": ab}
                                })
                            })
                            .collect();
                        m["tool_calls"] = Value::Array(oai_calls);
                    }
                    if !h.tool_call_id.is_empty() {
                        m["tool_call_id"] = json!(h.tool_call_id);
                        m["name"] = json!(h.tool_name);
                    }
                    m
                })
                .collect();

            let (text, calls, in_tok, out_tok) = if use_anthropic {
                self.step_anthropic_tools(&base_url, &model_id, &cred, &sys, &raw_turns, &tools)
                    .await?
            } else if use_gemini {
                self.step_gemini_tools(
                    &provider_id,
                    &base_url,
                    &model_id,
                    &cred,
                    &sys,
                    &raw_turns,
                    &tools,
                )
                .await?
            } else if use_responses {
                self.step_openai_responses_tools(
                    &provider_id,
                    &base_url,
                    &model_id,
                    &cred,
                    &raw_turns,
                    &tools,
                )
                .await?
            } else {
                self.step_openai_chat_tools(
                    &provider_id,
                    &base_url,
                    &model_id,
                    &cred,
                    &raw_turns,
                    &tools,
                )
                .await?
            };

            out.prompt_tokens += in_tok;
            out.completion_tokens += out_tok;
            out.total_tokens += in_tok + out_tok;

            if in_tok > 0 || out_tok > 0 {
                let ev = AgentEvent {
                    kind: "usage".to_string(),
                    tokens_in: in_tok,
                    tokens_out: out_tok,
                    ..Default::default()
                };
                out.events.push(ev.clone());
                if let Some(cb) = &req.on_event {
                    cb(ev);
                }
            }
            if !text.is_empty() {
                let ev = AgentEvent {
                    kind: "text".to_string(),
                    text: text.clone(),
                    ..Default::default()
                };
                out.events.push(ev.clone());
                if let Some(cb) = &req.on_event {
                    cb(ev);
                }
            }

            history.push(MsgTurn {
                role: "assistant".to_string(),
                content: text.clone(),
                tool_calls: calls.clone(),
                tool_call_id: String::new(),
                tool_name: String::new(),
            });

            if calls.is_empty() {
                out.final_text = text;
                return Ok(out);
            }

            for tc in calls {
                let cmd_str = tc
                    .arguments
                    .get("command")
                    .and_then(|v| v.as_str())
                    .unwrap_or("")
                    .to_string();
                let fp_str = tc
                    .arguments
                    .get("path")
                    .and_then(|v| v.as_str())
                    .unwrap_or("")
                    .to_string();
                let ev_call = AgentEvent {
                    kind: "tool_call".to_string(),
                    tool_name: tc.name.clone(),
                    tool_input: Value::Object(tc.arguments.clone()),
                    command: cmd_str,
                    file_path: fp_str,
                    ..Default::default()
                };
                out.events.push(ev_call.clone());
                if let Some(cb) = &req.on_event {
                    cb(ev_call);
                }

                let mut result_text = String::new();
                let mut exit_code: Option<i32> = None;

                if let Some(fence) = &req.fence {
                    let (allowed, reason) = fence(&tc.name, &tc.arguments);
                    if !allowed {
                        result_text = format!("BLOCKED by Deepmode guard: {reason}");
                    }
                }

                if result_text.is_empty() {
                    if tc.name.starts_with("mcp__") {
                        if let Some(ext) = &req.external_tool_call {
                            match ext(tc.name.clone(), tc.arguments.clone()).await {
                                Ok(s) => result_text = s,
                                Err(e) => result_text = format!("ERROR: {e}"),
                            }
                        } else {
                            let (res, code) =
                                exec_workspace_tool(&req.work_dir, &tc.name, &tc.arguments).await;
                            result_text = res;
                            exit_code = code;
                        }
                    } else {
                        let (res, code) =
                            exec_workspace_tool(&req.work_dir, &tc.name, &tc.arguments).await;
                        result_text = res;
                        exit_code = code;
                    }
                }

                let ev_res = AgentEvent {
                    kind: "tool_result".to_string(),
                    tool_name: tc.name.clone(),
                    text: result_text.clone(),
                    exit_code,
                    ..Default::default()
                };
                out.events.push(ev_res.clone());
                if let Some(cb) = &req.on_event {
                    cb(ev_res);
                }

                history.push(MsgTurn {
                    role: "tool".to_string(),
                    content: result_text,
                    tool_calls: Vec::new(),
                    tool_call_id: tc.id,
                    tool_name: tc.name,
                });
            }
        }

        out.final_text = format!("Agent loop reached max_steps ({max_steps}).");
        Ok(out)
    }

    async fn step_openai_chat_tools(
        &self,
        provider_id: &str,
        base_url: &str,
        model_id: &str,
        cred: &ResolvedCredential,
        turns: &[Value],
        tools: &[Value],
    ) -> Result<(String, Vec<ToolCall>, i64, i64), String> {
        let oai_tools: Vec<Value> = tools
            .iter()
            .map(|t| json!({"type": "function", "function": t}))
            .collect();
        let payload = json!({
            "model": model_id,
            "messages": turns,
            "tools": oai_tools,
        });
        let endpoint = format!("{}/chat/completions", base_url.trim_end_matches('/'));
        let mut req = self
            .http_client
            .post(&endpoint)
            .header("Content-Type", "application/json")
            .json(&payload);
        let token = cred.bearer_token();
        if !token.is_empty() {
            req = req.header("Authorization", format!("Bearer {token}"));
        }
        if let Some(custom) = self.registry.get_custom(provider_id) {
            for (k, v) in custom.headers {
                req = req.header(k, v);
            }
        }
        let resp = req.send().await.map_err(|e| e.to_string())?;
        let status = resp.status();
        let raw = resp.bytes().await.unwrap_or_default();
        if status.as_u16() == 429 {
            self.mark_blocked(cred, Duration::from_secs(60));
        }
        if !status.is_success() {
            return Err(format!(
                "{provider_id} chat tools {}: {}",
                status.as_u16(),
                String::from_utf8_lossy(&raw).trim()
            ));
        }
        let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
        let in_tok = parsed
            .pointer("/usage/prompt_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let out_tok = parsed
            .pointer("/usage/completion_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let Some(msg) = parsed.pointer("/choices/0/message") else {
            return Ok((String::new(), Vec::new(), in_tok, out_tok));
        };
        let text = msg
            .get("content")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string();
        let mut calls = Vec::new();
        if let Some(tcs) = msg.get("tool_calls").and_then(|v| v.as_array()) {
            for tc in tcs {
                let id = tc.get("id").and_then(|v| v.as_str()).unwrap_or("").to_string();
                let name = tc
                    .pointer("/function/name")
                    .and_then(|v| v.as_str())
                    .unwrap_or("")
                    .to_string();
                let args_str = tc
                    .pointer("/function/arguments")
                    .and_then(|v| v.as_str())
                    .unwrap_or("{}");
                let arguments: Map<String, Value> =
                    serde_json::from_str(args_str).unwrap_or_default();
                calls.push(ToolCall {
                    id,
                    name,
                    arguments,
                });
            }
        }
        Ok((text, calls, in_tok, out_tok))
    }

    async fn step_openai_responses_tools(
        &self,
        provider_id: &str,
        base_url: &str,
        model_id: &str,
        cred: &ResolvedCredential,
        turns: &[Value],
        tools: &[Value],
    ) -> Result<(String, Vec<ToolCall>, i64, i64), String> {
        let resp_tools: Vec<Value> = tools
            .iter()
            .map(|t| {
                json!({
                    "type": "function",
                    "name": t.get("name"),
                    "description": t.get("description"),
                    "parameters": t.get("parameters"),
                })
            })
            .collect();
        let mut input_items = Vec::new();
        for turn in turns {
            let role = turn.get("role").and_then(|v| v.as_str()).unwrap_or("");
            if role == "tool" {
                input_items.push(json!({
                    "type": "function_call_output",
                    "call_id": turn.get("tool_call_id"),
                    "output": turn.get("content"),
                }));
                continue;
            }
            if let Some(tcs) = turn.get("tool_calls").and_then(|v| v.as_array()) {
                if !tcs.is_empty() {
                    if let Some(c) = turn.get("content").and_then(|v| v.as_str()) {
                        if !c.is_empty() {
                            input_items.push(json!({"role": "assistant", "content": c}));
                        }
                    }
                    for tc in tcs {
                        input_items.push(json!({
                            "type": "function_call",
                            "call_id": tc.get("id"),
                            "name": tc.pointer("/function/name"),
                            "arguments": tc.pointer("/function/arguments"),
                        }));
                    }
                    continue;
                }
            }
            input_items.push(json!({"role": role, "content": turn.get("content")}));
        }
        let payload = json!({
            "model": model_id,
            "input": input_items,
            "tools": resp_tools,
        });
        let endpoint = format!("{}/responses", base_url.trim_end_matches('/'));
        let mut req = self
            .http_client
            .post(&endpoint)
            .header("Content-Type", "application/json")
            .json(&payload);
        let token = cred.bearer_token();
        if !token.is_empty() {
            req = req.header("Authorization", format!("Bearer {token}"));
        }
        if let Some(custom) = self.registry.get_custom(provider_id) {
            for (k, v) in custom.headers {
                req = req.header(k, v);
            }
        }
        let resp = req.send().await.map_err(|e| e.to_string())?;
        let status = resp.status();
        let raw = resp.bytes().await.unwrap_or_default();
        if status.as_u16() == 429 {
            self.mark_blocked(cred, Duration::from_secs(60));
        }
        if !status.is_success() {
            return Err(format!(
                "{provider_id} responses tools {}: {}",
                status.as_u16(),
                String::from_utf8_lossy(&raw).trim()
            ));
        }
        let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
        let mut text = String::new();
        let mut calls = Vec::new();
        if let Some(outs) = parsed.get("output").and_then(|v| v.as_array()) {
            for o in outs {
                if o.get("type").and_then(|v| v.as_str()) == Some("function_call") {
                    let cid = o
                        .get("call_id")
                        .or_else(|| o.get("id"))
                        .and_then(|v| v.as_str())
                        .unwrap_or("")
                        .to_string();
                    let name = o.get("name").and_then(|v| v.as_str()).unwrap_or("").to_string();
                    let args_str = o.get("arguments").and_then(|v| v.as_str()).unwrap_or("{}");
                    let arguments: Map<String, Value> =
                        serde_json::from_str(args_str).unwrap_or_default();
                    calls.push(ToolCall {
                        id: cid,
                        name,
                        arguments,
                    });
                } else if let Some(cs) = o.get("content").and_then(|v| v.as_array()) {
                    for c in cs {
                        if let Some(t) = c.get("text").and_then(|v| v.as_str()) {
                            text.push_str(t);
                        }
                    }
                }
            }
        }
        if text.is_empty() {
            text = parsed
                .get("output_text")
                .and_then(|v| v.as_str())
                .unwrap_or("")
                .to_string();
        }
        let in_tok = parsed
            .pointer("/usage/input_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let out_tok = parsed
            .pointer("/usage/output_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        Ok((text, calls, in_tok, out_tok))
    }

    async fn step_anthropic_tools(
        &self,
        base_url: &str,
        model_id: &str,
        cred: &ResolvedCredential,
        sys: &str,
        turns: &[Value],
        tools: &[Value],
    ) -> Result<(String, Vec<ToolCall>, i64, i64), String> {
        let ant_tools: Vec<Value> = tools
            .iter()
            .map(|t| {
                json!({
                    "name": t.get("name"),
                    "description": t.get("description"),
                    "input_schema": t.get("parameters"),
                })
            })
            .collect();
        let mut msgs: Vec<Value> = Vec::new();
        for turn in turns {
            let role = turn.get("role").and_then(|v| v.as_str()).unwrap_or("");
            if role == "system" {
                continue;
            }
            if role == "tool" {
                let block = json!({
                    "type": "tool_result",
                    "tool_use_id": turn.get("tool_call_id"),
                    "content": turn.get("content"),
                });
                let appended = if let Some(last) = msgs.last_mut() {
                    if last.get("role").and_then(|v| v.as_str()) == Some("user") {
                        if let Some(arr) = last.get_mut("content").and_then(|v| v.as_array_mut()) {
                            arr.push(block.clone());
                            true
                        } else {
                            false
                        }
                    } else {
                        false
                    }
                } else {
                    false
                };
                if !appended {
                    msgs.push(json!({"role": "user", "content": [block]}));
                }
                continue;
            }
            if let Some(tcs) = turn.get("tool_calls").and_then(|v| v.as_array()) {
                if !tcs.is_empty() {
                    let mut blocks = Vec::new();
                    if let Some(c) = turn.get("content").and_then(|v| v.as_str()) {
                        if !c.is_empty() {
                            blocks.push(json!({"type": "text", "text": c}));
                        }
                    }
                    for tc in tcs {
                        let args_str = tc
                            .pointer("/function/arguments")
                            .and_then(|v| v.as_str())
                            .unwrap_or("{}");
                        let input: Value = serde_json::from_str(args_str).unwrap_or(json!({}));
                        blocks.push(json!({
                            "type": "tool_use",
                            "id": tc.get("id"),
                            "name": tc.pointer("/function/name"),
                            "input": input,
                        }));
                    }
                    msgs.push(json!({"role": "assistant", "content": blocks}));
                    continue;
                }
            }
            msgs.push(json!({"role": role, "content": turn.get("content")}));
        }
        let payload = json!({
            "model": model_id,
            "max_tokens": 4096,
            "system": sys,
            "messages": msgs,
            "tools": ant_tools,
        });
        let endpoint = format!("{}/v1/messages", base_url.trim_end_matches('/'));
        let mut req = self
            .http_client
            .post(&endpoint)
            .header("Content-Type", "application/json")
            .header("anthropic-version", "2023-06-01")
            .json(&payload);
        if cred.credential_type == "oauth" {
            req = req
                .header("Authorization", format!("Bearer {}", cred.bearer_token()))
                .header("anthropic-beta", "oauth-2025-04-20");
        } else {
            req = req.header("x-api-key", cred.bearer_token());
        }
        let resp = req.send().await.map_err(|e| e.to_string())?;
        let status = resp.status();
        let raw = resp.bytes().await.unwrap_or_default();
        if status.as_u16() == 429 {
            self.mark_blocked(cred, Duration::from_secs(60));
        }
        if !status.is_success() {
            return Err(format!(
                "anthropic tools {}: {}",
                status.as_u16(),
                String::from_utf8_lossy(&raw).trim()
            ));
        }
        let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
        let mut text = String::new();
        let mut calls = Vec::new();
        if let Some(arr) = parsed.get("content").and_then(|v| v.as_array()) {
            for blk in arr {
                match blk.get("type").and_then(|v| v.as_str()) {
                    Some("text") => {
                        if let Some(t) = blk.get("text").and_then(|v| v.as_str()) {
                            text.push_str(t);
                        }
                    }
                    Some("tool_use") => {
                        let id = blk.get("id").and_then(|v| v.as_str()).unwrap_or("").to_string();
                        let name = blk.get("name").and_then(|v| v.as_str()).unwrap_or("").to_string();
                        let arguments = blk
                            .get("input")
                            .and_then(|v| v.as_object())
                            .cloned()
                            .unwrap_or_default();
                        calls.push(ToolCall {
                            id,
                            name,
                            arguments,
                        });
                    }
                    _ => {}
                }
            }
        }
        let in_tok = parsed
            .pointer("/usage/input_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let out_tok = parsed
            .pointer("/usage/output_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        Ok((text, calls, in_tok, out_tok))
    }

    async fn step_gemini_tools(
        &self,
        provider_id: &str,
        base_url: &str,
        model_id: &str,
        cred: &ResolvedCredential,
        sys: &str,
        turns: &[Value],
        tools: &[Value],
    ) -> Result<(String, Vec<ToolCall>, i64, i64), String> {
        let mut contents: Vec<Value> = Vec::new();
        for turn in turns {
            let role = turn.get("role").and_then(|v| v.as_str()).unwrap_or("");
            if role == "system" {
                continue;
            }
            if role == "tool" {
                let part = json!({
                    "functionResponse": {
                        "name": turn.get("name"),
                        "response": {"result": turn.get("content")}
                    }
                });
                let appended = if let Some(last) = contents.last_mut() {
                    if last.get("role").and_then(|v| v.as_str()) == Some("user") {
                        if let Some(parts) = last.get_mut("parts").and_then(|v| v.as_array_mut()) {
                            if parts
                                .first()
                                .and_then(|p| p.get("functionResponse"))
                                .is_some()
                            {
                                parts.push(part.clone());
                                true
                            } else {
                                false
                            }
                        } else {
                            false
                        }
                    } else {
                        false
                    }
                } else {
                    false
                };
                if !appended {
                    contents.push(json!({"role": "user", "parts": [part]}));
                }
                continue;
            }
            let g_role = if role == "assistant" { "model" } else { "user" };
            let mut parts = Vec::new();
            if let Some(c) = turn.get("content").and_then(|v| v.as_str()) {
                if !c.is_empty() {
                    parts.push(json!({"text": c}));
                }
            }
            if let Some(tcs) = turn.get("tool_calls").and_then(|v| v.as_array()) {
                for tc in tcs {
                    let args_str = tc
                        .pointer("/function/arguments")
                        .and_then(|v| v.as_str())
                        .unwrap_or("{}");
                    let args: Value = serde_json::from_str(args_str).unwrap_or(json!({}));
                    parts.push(json!({
                        "functionCall": {
                            "name": tc.pointer("/function/name"),
                            "args": args
                        }
                    }));
                }
            }
            contents.push(json!({"role": g_role, "parts": parts}));
        }
        let payload = json!({
            "contents": contents,
            "systemInstruction": {"parts": [{"text": sys}]},
            "tools": [{"functionDeclarations": tools}],
        });
        crate::providers::gateway::validate_model_id(model_id)?;
        let endpoint = format!(
            "{}/models/{}:generateContent",
            base_url.trim_end_matches('/'),
            model_id
        );
        let mut req = self
            .http_client
            .post(&endpoint)
            .header("Content-Type", "application/json")
            .json(&payload);
        let token = cred.bearer_token();
        let custom_opt = self.registry.get_custom(provider_id);
        if !token.is_empty() {
            if custom_opt.as_ref().map(|c| c.auth_header).unwrap_or(false) {
                req = req.header("Authorization", format!("Bearer {token}"));
            } else {
                req = req.header("x-goog-api-key", token);
            }
        }
        if let Some(custom) = custom_opt {
            for (k, v) in custom.headers {
                req = req.header(k, v);
            }
        }
        let resp = req.send().await.map_err(|e| e.to_string())?;
        let status = resp.status();
        let raw = resp.bytes().await.unwrap_or_default();
        if status.as_u16() == 429 {
            self.mark_blocked(cred, Duration::from_secs(60));
        }
        if !status.is_success() {
            return Err(format!(
                "{provider_id} gemini tools {}: {}",
                status.as_u16(),
                String::from_utf8_lossy(&raw).trim()
            ));
        }
        let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
        let mut text = String::new();
        let mut calls = Vec::new();
        if let Some(parts) = parsed
            .pointer("/candidates/0/content/parts")
            .and_then(|v| v.as_array())
        {
            for (idx, pt) in parts.iter().enumerate() {
                if let Some(t) = pt.get("text").and_then(|v| v.as_str()) {
                    text.push_str(t);
                }
                if let Some(fc) = pt.get("functionCall") {
                    let name = fc.get("name").and_then(|v| v.as_str()).unwrap_or("").to_string();
                    let arguments = fc
                        .get("args")
                        .and_then(|v| v.as_object())
                        .cloned()
                        .unwrap_or_default();
                    calls.push(ToolCall {
                        id: format!("gem-{idx}"),
                        name,
                        arguments,
                    });
                }
            }
        }
        let in_tok = parsed
            .pointer("/usageMetadata/promptTokenCount")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let out_tok = parsed
            .pointer("/usageMetadata/candidatesTokenCount")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        Ok((text, calls, in_tok, out_tok))
    }
}

pub fn resolve_safe_path(work_dir: &str, target: &str) -> Result<PathBuf, String> {
    if work_dir.is_empty() {
        return Err("no workspace directory attached".to_string());
    }
    crate::config::resolve_contained_fs_path(Path::new(work_dir), Path::new(target))
        .map_err(|e| format!("path \"{target}\" rejected: {e}"))
}

async fn exec_workspace_tool(
    work_dir: &str,
    name: &str,
    args: &Map<String, Value>,
) -> (String, Option<i32>) {
    let get_str = |k: &str| -> String {
        args.get(k)
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string()
    };

    match name {
        "read_file" => {
            let p = match resolve_safe_path(work_dir, &get_str("path")) {
                Ok(p) => p,
                Err(e) => return (format!("ERROR: {e}"), None),
            };
            let raw = match std::fs::read_to_string(&p) {
                Ok(s) => s,
                Err(e) => return (format!("ERROR: {e}"), None),
            };
            let lines: Vec<&str> = raw.split('\n').collect();
            let mut start: usize = 1;
            let mut end: usize = lines.len();
            if let Some(v) = args.get("start_line").and_then(|v| v.as_u64()) {
                if v >= 1 {
                    start = v as usize;
                }
            }
            if let Some(v) = args.get("end_line").and_then(|v| v.as_u64()) {
                let v = v as usize;
                if v >= start && v <= lines.len() {
                    end = v;
                }
            }
            if start > lines.len() {
                return (String::new(), None);
            }
            let mut out = lines[start - 1..end].join("\n");
            if out.len() > 32768 {
                let mut cut = 32768;
                while cut > 0 && !out.is_char_boundary(cut) {
                    cut -= 1;
                }
                out.truncate(cut);
                out.push_str("\n...[truncated]");
            }
            (out, None)
        }
        "write_file" => {
            let rel = get_str("path");
            let p = match resolve_safe_path(work_dir, &rel) {
                Ok(p) => p,
                Err(e) => return (format!("ERROR: {e}"), None),
            };
            if let Some(parent) = p.parent() {
                let _ = std::fs::create_dir_all(parent);
            }
            if let Err(e) = std::fs::write(&p, get_str("content")) {
                return (format!("ERROR: {e}"), None);
            }
            (format!("OK: wrote {rel}"), None)
        }
        "edit_file" => {
            let rel = get_str("path");
            let p = match resolve_safe_path(work_dir, &rel) {
                Ok(p) => p,
                Err(e) => return (format!("ERROR: {e}"), None),
            };
            let raw = match std::fs::read_to_string(&p) {
                Ok(s) => s,
                Err(e) => return (format!("ERROR: {e}"), None),
            };
            let target = get_str("target");
            if !raw.contains(&target) {
                return (format!("ERROR: target text not found in {rel}"), None);
            }
            let updated = raw.replacen(&target, &get_str("replacement"), 1);
            if let Err(e) = std::fs::write(&p, updated) {
                return (format!("ERROR: {e}"), None);
            }
            (format!("OK: edited {rel}"), None)
        }
        "glob" => {
            if work_dir.is_empty() {
                return ("ERROR: no workspace attached".to_string(), None);
            }
            let pat = get_str("pattern").to_lowercase();
            let needle = pat.trim_matches('*').to_string();
            let mut matches = Vec::new();
            walk_files(Path::new(work_dir), Path::new(work_dir), &mut |rel, _full| {
                if needle.is_empty() || rel.to_lowercase().contains(&needle) {
                    matches.push(rel.to_string());
                    if matches.len() >= 200 {
                        return false;
                    }
                }
                true
            });
            (matches.join("\n"), None)
        }
        "grep" => {
            if work_dir.is_empty() {
                return ("ERROR: no workspace attached".to_string(), None);
            }
            let q = get_str("query");
            let mut hits = Vec::new();
            walk_files(Path::new(work_dir), Path::new(work_dir), &mut |rel, _full| {
                let Ok(safe_path) = resolve_safe_path(work_dir, rel) else {
                    return true;
                };
                let Ok(meta) = std::fs::metadata(&safe_path) else {
                    return true;
                };
                if !meta.is_file() || meta.len() > 512 * 1024 {
                    return true;
                }
                if let Ok(content) = std::fs::read_to_string(&safe_path) {
                    for (idx, ln) in content.lines().enumerate() {
                        if ln.contains(&q) {
                            hits.push(format!("{rel}:{}:{}", idx + 1, ln.trim()));
                            if hits.len() >= 100 {
                                return false;
                            }
                        }
                    }
                }
                true
            });
            (hits.join("\n"), None)
        }
        "execute" => {
            let cmdline = get_str("command");
            #[cfg(windows)]
            let mut cmd = {
                let mut c = Command::new("cmd");
                c.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
                c.args(["/D", "/S", "/C"]).raw_arg(format!("\"{cmdline}\""));
                c
            };
            #[cfg(not(windows))]
            let mut cmd = {
                let mut c = Command::new("sh");
                c.args(["-c", &cmdline]);
                c
            };
            cmd.kill_on_drop(true);
            #[cfg(unix)]
            cmd.process_group(0);
            cmd.stdout(std::process::Stdio::piped()).stderr(std::process::Stdio::piped());
            cmd.env_clear();
            cmd.envs(
                crate::config::scrubbed_child_env(true)
                    .into_iter()
                    .filter(|(k, _)| !k.eq_ignore_ascii_case("OPENROUTER_API_KEY")),
            );
            if !work_dir.is_empty() {
                cmd.current_dir(work_dir);
            }
            let res = tokio::time::timeout(Duration::from_secs(90), async {
                let child = cmd.spawn().map_err(|e| e.to_string())?;
                struct ProcessTree(Option<u32>);
                impl Drop for ProcessTree {
                    fn drop(&mut self) {
                        if let Some(pid) = self.0 {
                            dmb_core::process::kill_process_tree(pid);
                        }
                    }
                }
                let _tree = ProcessTree(child.id());
                let job = dmb_core::windows_job::JobGuard::new_kill_on_close()
                    .map_err(|e| e.to_string())?;
                if let Some(pid) = child.id() {
                    job.assign_pid(pid).map_err(|e| e.to_string())?;
                }
                child.wait_with_output().await.map_err(|e| e.to_string())
            }).await;
            match res {
                Ok(Ok(output)) => {
                    let code = output.status.code().unwrap_or(1);
                    let mut combined = String::from_utf8_lossy(&output.stdout).to_string();
                    combined.push_str(&String::from_utf8_lossy(&output.stderr));
                    if combined.len() > 16384 {
                        let mut start = combined.len() - 16384;
                        while start < combined.len() && !combined.is_char_boundary(start) {
                            start += 1;
                        }
                        combined = combined[start..].to_string();
                    }
                    (
                        format!(
                            "{}\n[Command finished with exit code {code}]",
                            combined.trim()
                        ),
                        Some(code),
                    )
                }
                Ok(Err(e)) => (format!("ERROR: {e}\n[Command finished with exit code 1]"), Some(1)),
                Err(_) => ("ERROR: command timed out\n[Command finished with exit code 124]".to_string(), Some(124)),
            }
        }
        _ => (format!("ERROR: unknown tool {name}"), None),
    }
}

const MAX_WALK_DEPTH: usize = 32;

fn walk_files<F>(root: &Path, dir: &Path, cb: &mut F) -> bool
where
    F: FnMut(&str, &Path) -> bool,
{
    walk_files_depth(root, dir, 0, cb)
}

fn walk_files_depth<F>(root: &Path, dir: &Path, depth: usize, cb: &mut F) -> bool
where
    F: FnMut(&str, &Path) -> bool,
{
    if depth >= MAX_WALK_DEPTH {
        return true;
    }
    let Ok(entries) = std::fs::read_dir(dir) else {
        return true;
    };
    for ent in entries.flatten() {
        let Ok(ft) = ent.file_type() else {
            continue;
        };
        let path = ent.path();
        if ft.is_symlink() || std::fs::read_link(&path).is_ok() {
            continue;
        }
        let name = ent.file_name();
        let name_str = name.to_string_lossy();
        if ft.is_dir() {
            if name_str == ".git" || name_str == "node_modules" || name_str == ".venv" {
                continue;
            }
            if !walk_files_depth(root, &path, depth + 1, cb) {
                return false;
            }
        } else if ft.is_file() {
            let rel = path
                .strip_prefix(root)
                .unwrap_or(&path)
                .to_string_lossy()
                .replace('\\', "/");
            if !cb(&rel, &path) {
                return false;
            }
        }
    }
    true
}

#[cfg(test)]
mod tests {
    use super::*;

    #[cfg(unix)]
    #[tokio::test]
    async fn autonomy_arena_cancelled_direct_tool_kills_descendants() {
        let dir = std::env::temp_dir().join(format!("dmb-direct-cancel-{}", dmb_core::crypto::random_hex(6)));
        std::fs::create_dir_all(&dir).unwrap();
        let mut args = Map::new();
        args.insert("command".to_string(), Value::String("(sleep 1; echo survived > marker) & wait".to_string()));
        let start = std::time::Instant::now();
        let result = tokio::time::timeout(
            Duration::from_millis(100),
            exec_workspace_tool(dir.to_str().unwrap(), "execute", &args),
        ).await;
        assert!(result.is_err());
        assert!(start.elapsed() < Duration::from_secs(3));
        tokio::time::sleep(Duration::from_millis(1300)).await;
        assert!(!dir.join("marker").exists(), "cancelled subprocess survived");
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn walk_files_skips_symlinks_and_caps_recursion_depth() {
        let base = std::env::temp_dir().join(format!(
            "dmb-walk-{}",
            dmb_core::crypto::random_hex(6)
        ));
        let ws = base.join("ws");
        let outside = base.join("outside");
        std::fs::create_dir_all(&ws).unwrap();
        std::fs::create_dir_all(&outside).unwrap();
        std::fs::write(ws.join("inside.txt"), "hello inside").unwrap();
        std::fs::write(outside.join("secret.txt"), "TOP_SECRET_OUTSIDE").unwrap();

        // Create a symlink / junction pointing outside AND a cyclic symlink back to ws
        let out_link = ws.join("escape_dir");
        let cycle_link = ws.join("cycle_self");
        #[cfg(unix)]
        {
            let _ = std::os::unix::fs::symlink(&outside, &out_link);
            let _ = std::os::unix::fs::symlink(&ws, &cycle_link);
        }
        #[cfg(windows)]
        {
            let _ = std::process::Command::new("cmd")
                .args(["/D", "/C", "mklink", "/J"])
                .arg(&out_link)
                .arg(&outside)
                .output();
            let _ = std::process::Command::new("cmd")
                .args(["/D", "/C", "mklink", "/J"])
                .arg(&cycle_link)
                .arg(&ws)
                .output();
        }

        // Create a directory chain deeper than MAX_WALK_DEPTH
        let mut deep = ws.clone();
        for i in 0..=MAX_WALK_DEPTH + 2 {
            deep = deep.join(format!("d{i}"));
        }
        std::fs::create_dir_all(&deep).unwrap();
        std::fs::write(deep.join("too_deep.txt"), "deep").unwrap();

        let mut seen = Vec::new();
        walk_files(&ws, &ws, &mut |rel, _| {
            seen.push(rel.to_string());
            true
        });
        assert!(seen.iter().any(|p| p == "inside.txt"), "seen={seen:?}");
        assert!(!seen.iter().any(|p| p.contains("secret.txt")), "symlink escape in {seen:?}");
        assert!(!seen.iter().any(|p| p.contains("too_deep.txt")), "depth cap bypassed in {seen:?}");

        let _ = std::fs::remove_dir_all(&base);
    }
}
