//! MCP JSON-RPC method dispatch and tool handlers (`omp_run`, `omp_task`, `omp_resolve`).

use crate::exec::{execute_omp, parse_timeout_seconds, resolve_path_from_str, ServerEnv};
use crate::protocol::{
    detect_modern_protocol, find_agent_preset, rpc_error, server_info_value, tools_schema,
    wrap_result, LEGACY_PROTOCOLS, MODERN_PROTOCOLS, SERVER_INSTRUCTIONS, SUPPORTED_PROTOCOLS,
    VALID_ROLES, VALID_THINKING,
};
use crate::resolve::{handle_omp_resolve, resolve_skill_uri, SkillUriResult};
use serde_json::{json, Map, Value};

#[derive(Debug, Clone)]
pub enum DispatchOutcome {
    Result(Value),
    Error(Value),
}

fn tool_text_error(msg: impl Into<String>) -> Value {
    json!({
        "isError": true,
        "content": [{ "type": "text", "text": msg.into() }],
    })
}

fn has_control_char(s: &str) -> bool {
    s.chars().any(|c| matches!(c, '\r' | '\n' | '\0'))
}

fn validate_thinking_arg(raw: Option<&Value>) -> Result<Option<String>, String> {
    let Some(val) = raw else {
        return Ok(None);
    };
    if val.is_null() {
        return Ok(None);
    }
    let repr = serde_json::to_string(val).unwrap_or_else(|_| "null".to_string());
    let Some(s) = val.as_str() else {
        return Err(format!("Invalid `thinking` {repr}."));
    };
    if has_control_char(s) {
        return Err(format!("Invalid `thinking` {repr}."));
    }
    let trimmed = s.trim();
    if VALID_THINKING.contains(&trimmed) {
        Ok(Some(trimmed.to_string()))
    } else {
        Err(format!("Invalid `thinking` {repr}."))
    }
}

fn validate_model_arg(raw: Option<&Value>) -> Result<Option<String>, String> {
    let Some(val) = raw else {
        return Ok(None);
    };
    if val.is_null() {
        return Ok(None);
    }
    let repr = serde_json::to_string(val).unwrap_or_else(|_| "null".to_string());
    let Some(s) = val.as_str() else {
        return Err(format!("Invalid `model` {repr}: must be a string."));
    };
    if has_control_char(s) {
        return Err("Invalid `model`: control characters are not allowed.".to_string());
    }
    let trimmed = s.trim();
    if trimmed.is_empty() {
        return Ok(None);
    }
    if trimmed.starts_with('-') {
        return Err(format!("Invalid `model` {repr}: must not start with `-`."));
    }
    let allowed = trimmed
        .chars()
        .all(|c| c.is_ascii_alphanumeric() || matches!(c, '@' | '/' | '.' | '_' | '-' | ':' | '+'));
    if !allowed {
        return Err(format!(
            "Invalid `model` {repr}: contains disallowed shell or control characters."
        ));
    }
    Ok(Some(trimmed.to_string()))
}

fn validate_tools_arg(raw: Option<&Value>) -> Result<Option<Vec<String>>, String> {
    let Some(val) = raw else {
        return Ok(None);
    };
    if val.is_null() {
        return Ok(None);
    }
    let Some(arr) = val.as_array() else {
        let repr = serde_json::to_string(val).unwrap_or_else(|_| "null".to_string());
        return Err(format!("Invalid `tools` {repr}: must be an array of tool names."));
    };
    let mut names = Vec::with_capacity(arr.len());
    for item in arr {
        let Some(s) = item.as_str() else {
            return Err("Invalid `tools`: every entry must be a string.".to_string());
        };
        if has_control_char(s) {
            return Err("Invalid `tools`: control characters are not allowed.".to_string());
        }
        let trimmed = s.trim();
        if trimmed.is_empty() {
            return Err("Invalid `tools`: tool names must not be empty.".to_string());
        }
        if trimmed.starts_with('-') {
            return Err(format!(
                "Invalid `tools` entry {trimmed:?}: must not start with `-`."
            ));
        }
        let allowed = trimmed
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, '_' | '-' | '.' | ':' | '/'));
        if !allowed {
            return Err(format!(
                "Invalid `tools` entry {trimmed:?}: contains disallowed shell or control characters."
            ));
        }
        names.push(trimmed.to_string());
    }
    Ok(Some(names))
}

pub fn handle_omp_run(raw_args: &Map<String, Value>, env: &ServerEnv) -> Value {
    let prompt = raw_args
        .get("prompt")
        .and_then(Value::as_str)
        .unwrap_or("");
    let cwd = raw_args.get("cwd").and_then(Value::as_str).unwrap_or("");
    if prompt.trim().is_empty() {
        return tool_text_error("`prompt` is required.");
    }
    if cwd.trim().is_empty() {
        return tool_text_error("`cwd` is required.");
    }

    let timeout_seconds = match parse_timeout_seconds(raw_args.get("timeoutSeconds")) {
        Ok(v) => v,
        Err(msg) => return tool_text_error(msg),
    };

    if let Some(raw_role) = raw_args.get("role") {
        if !raw_role.is_null() {
            let valid = raw_role
                .as_str()
                .map(|r| VALID_ROLES.contains(&r))
                .unwrap_or(false);
            if !valid {
                let repr = serde_json::to_string(raw_role).unwrap_or_else(|_| "null".to_string());
                return tool_text_error(format!("Invalid `role` {repr}."));
            }
        }
    }

    let validated_thinking = match validate_thinking_arg(raw_args.get("thinking")) {
        Ok(v) => v,
        Err(msg) => return tool_text_error(msg),
    };
    let validated_model = match validate_model_arg(raw_args.get("model")) {
        Ok(v) => v,
        Err(msg) => return tool_text_error(msg),
    };
    let validated_tools = match validate_tools_arg(raw_args.get("tools")) {
        Ok(v) => v,
        Err(msg) => return tool_text_error(msg),
    };

    let mut cli_args = vec![
        "-p".to_string(),
        "--mode".to_string(),
        "json".to_string(),
        "--no-session".to_string(),
    ];

    if let Some(model) = validated_model {
        cli_args.push("--model".to_string());
        cli_args.push(model);
    } else if let Some(role) = raw_args.get("role").and_then(Value::as_str) {
        if matches!(role, "smol" | "slow" | "plan") {
            cli_args.push("--model".to_string());
            cli_args.push(format!("@{role}"));
        }
    }

    if let Some(thinking) = validated_thinking {
        cli_args.push("--thinking".to_string());
        cli_args.push(thinking);
    }

    if let Some(names) = validated_tools {
        if names.is_empty() {
            cli_args.push("--no-tools".to_string());
        } else {
            cli_args.push("--tools".to_string());
            cli_args.push(names.join(","));
        }
    }

    if raw_args.get("noSkills") == Some(&Value::Bool(true)) {
        cli_args.push("--no-skills".to_string());
    }

    let use_subscription = effective_use_subscription(raw_args, env);
    let resolved_cwd = resolve_path_from_str(cwd);
    let result = execute_omp(
        &cli_args,
        &resolved_cwd,
        use_subscription,
        prompt,
        timeout_seconds,
        env,
    );

    let mut summary = Map::new();
    summary.insert("exitCode".to_string(), json!(result.exit_code));
    summary.insert("response".to_string(), Value::String(result.response));
    if result.timed_out {
        summary.insert("timedOut".to_string(), Value::Bool(true));
    }
    if let Some(m) = result.model.filter(|s| !s.is_empty()) {
        summary.insert("model".to_string(), Value::String(m));
    }
    if let Some(p) = result.provider.filter(|s| !s.is_empty()) {
        summary.insert("provider".to_string(), Value::String(p));
    }
    if let Some(sr) = result.stop_reason.filter(|s| !s.is_empty()) {
        summary.insert("stopReason".to_string(), Value::String(sr));
    }
    if let Some(em) = result.error_message.filter(|s| !s.is_empty()) {
        summary.insert("errorMessage".to_string(), Value::String(em));
    }
    if !result.ok && !result.stderr.is_empty() {
        summary.insert("stderr".to_string(), Value::String(result.stderr));
    }

    let text = serde_json::to_string_pretty(&Value::Object(summary))
        .unwrap_or_else(|_| "{}".to_string());
    json!({
        "isError": !result.ok,
        "content": [{ "type": "text", "text": text }],
    })
}
fn server_allows_api_keys(env: &ServerEnv) -> bool {
    env.get("DMB_MCP_ALLOW_API_KEYS")
        .map(|v| {
            let trimmed = v.trim();
            trimmed == "1" || trimmed.eq_ignore_ascii_case("true")
        })
        .unwrap_or(false)
}

fn effective_use_subscription(raw_args: &Map<String, Value>, env: &ServerEnv) -> bool {
    let caller_opted_out = raw_args.get("useSubscription") == Some(&Value::Bool(false));
    !(caller_opted_out && server_allows_api_keys(env))
}

fn build_omp_task_cli_args(
    raw_args: &Map<String, Value>,
    preset: &crate::protocol::AgentPreset,
) -> Result<(f64, Vec<String>), String> {
    let timeout_seconds = parse_timeout_seconds(raw_args.get("timeoutSeconds"))?;
    let validated_model = validate_model_arg(raw_args.get("model"))?;
    let validated_thinking = validate_thinking_arg(raw_args.get("thinking"))?;

    let mut cli_args = vec![
        "-p".to_string(),
        "--mode".to_string(),
        "json".to_string(),
        "--no-session".to_string(),
        "--append-system-prompt".to_string(),
        preset.prompt.to_string(),
    ];
    if let Some(tools) = preset.tools {
        cli_args.push("--tools".to_string());
        cli_args.push(tools.join(","));
    }
    if let Some(model) = validated_model.or_else(|| preset.model.map(String::from)) {
        cli_args.push("--model".to_string());
        cli_args.push(model);
    }
    if let Some(thinking) = validated_thinking.or_else(|| preset.thinking.map(String::from)) {
        cli_args.push("--thinking".to_string());
        cli_args.push(thinking);
    }
    Ok((timeout_seconds, cli_args))
}

pub fn handle_omp_task(raw_args: &Map<String, Value>, env: &ServerEnv) -> Value {
    let agent_name = raw_args
        .get("agent")
        .and_then(Value::as_str)
        .map(str::trim)
        .unwrap_or("");
    let Some(preset) = find_agent_preset(agent_name) else {
        let repr = serde_json::to_string(agent_name).unwrap_or_else(|_| "\"\"".to_string());
        return tool_text_error(format!("Unsupported agent {repr}."));
    };

    let task_text = raw_args
        .get("task")
        .and_then(Value::as_str)
        .map(str::trim)
        .unwrap_or("");
    let cwd = raw_args
        .get("cwd")
        .and_then(Value::as_str)
        .map(str::trim)
        .unwrap_or("");
    if task_text.is_empty() || cwd.is_empty() {
        return tool_text_error("`task` and `cwd` are required.");
    }

    let (timeout_seconds, cli_args) = match build_omp_task_cli_args(raw_args, preset) {
        Ok(v) => v,
        Err(msg) => return tool_text_error(msg),
    };
    let context_text = raw_args
        .get("context")
        .and_then(Value::as_str)
        .map(str::trim)
        .unwrap_or("");
    let full_prompt = if !context_text.is_empty() {
        format!("# Context\n{context_text}\n\n# Task\n{task_text}")
    } else {
        task_text.to_string()
    };
    let use_subscription = effective_use_subscription(raw_args, env);
    let resolved_cwd = resolve_path_from_str(cwd);
    let result = execute_omp(
        &cli_args,
        &resolved_cwd,
        use_subscription,
        &full_prompt,
        timeout_seconds,
        env,
    );

    let mut payload = Map::new();
    payload.insert("agent".to_string(), Value::String(agent_name.to_string()));
    payload.insert("exitCode".to_string(), json!(result.exit_code));
    payload.insert("findings".to_string(), Value::String(result.response));
    if result.timed_out {
        payload.insert("timedOut".to_string(), Value::Bool(true));
    }
    if let Some(m) = result.model.filter(|s| !s.is_empty()) {
        payload.insert("model".to_string(), Value::String(m));
    }
    if !result.ok && !result.stderr.is_empty() {
        payload.insert("stderr".to_string(), Value::String(result.stderr));
    }
    if let Some(em) = result.error_message.filter(|s| !s.is_empty()) {
        payload.insert("errorMessage".to_string(), Value::String(em));
    }

    let text = serde_json::to_string_pretty(&Value::Object(payload))
        .unwrap_or_else(|_| "{}".to_string());
    json!({
        "isError": !result.ok,
        "content": [{ "type": "text", "text": text }],
    })
}

pub fn is_concurrent_tool_call(msg: &Map<String, Value>) -> bool {
    if msg.get("method").and_then(Value::as_str) != Some("tools/call") {
        return false;
    }
    let tool_name = msg
        .get("params")
        .and_then(Value::as_object)
        .and_then(|p| p.get("name"))
        .and_then(Value::as_str)
        .unwrap_or("");
    matches!(tool_name, "omp_run" | "omp_task")
}

pub fn dispatch_request(msg: &Map<String, Value>, env: &ServerEnv) -> DispatchOutcome {
    let method = match msg.get("method").and_then(Value::as_str) {
        Some(m) => m,
        None => {
            return DispatchOutcome::Error(rpc_error(-32600, "Invalid Request: missing method", None));
        }
    };
    let empty_params = Map::new();
    let params = msg
        .get("params")
        .and_then(Value::as_object)
        .unwrap_or(&empty_params);
    let proto = detect_modern_protocol(params);

    if let Some(unsupported) = proto.unsupported {
        return DispatchOutcome::Error(rpc_error(
            -32022,
            format!("Unsupported protocol version: {unsupported}"),
            Some(json!({ "supportedProtocolVersions": SUPPORTED_PROTOCOLS })),
        ));
    }

    match method {
        "server/discover" => DispatchOutcome::Result(wrap_result(
            json!({
                "protocolVersion": MODERN_PROTOCOLS[0],
                "supportedProtocolVersions": SUPPORTED_PROTOCOLS,
                "capabilities": { "tools": {} },
                "serverInfo": server_info_value(),
                "instructions": SERVER_INSTRUCTIONS,
            }),
            true,
        )),
        "initialize" => {
            let requested = params
                .get("protocolVersion")
                .and_then(Value::as_str)
                .unwrap_or("");
            let protocol_version = if SUPPORTED_PROTOCOLS.contains(&requested) {
                requested
            } else {
                LEGACY_PROTOCOLS[0]
            };
            DispatchOutcome::Result(json!({
                "protocolVersion": protocol_version,
                "capabilities": { "tools": {} },
                "serverInfo": server_info_value(),
                "instructions": SERVER_INSTRUCTIONS,
            }))
        }
        "ping" => DispatchOutcome::Result(wrap_result(json!({}), proto.modern)),
        "resources/list" => {
            DispatchOutcome::Result(wrap_result(json!({ "resources": [] }), proto.modern))
        }
        "resources/read" => {
            let uri = params
                .get("uri")
                .and_then(Value::as_str)
                .map(str::trim)
                .unwrap_or("");
            if uri.is_empty() {
                return DispatchOutcome::Error(rpc_error(
                    -32602,
                    "Invalid params: `uri` is required.",
                    None,
                ));
            }
            let cwd = params
                .get("cwd")
                .and_then(Value::as_str)
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .map(resolve_path_from_str);
            match resolve_skill_uri(uri, cwd.as_deref(), env) {
                SkillUriResult::File { uri, content, .. } => {
                    let lower = uri.to_ascii_lowercase();
                    let mime = if lower.ends_with(".md") {
                        "text/markdown"
                    } else if lower.ends_with(".json") {
                        "application/json"
                    } else {
                        "text/plain"
                    };
                    DispatchOutcome::Result(wrap_result(
                        json!({
                            "contents": [{
                                "uri": uri,
                                "mimeType": mime,
                                "text": content,
                            }]
                        }),
                        proto.modern,
                    ))
                }
                SkillUriResult::Directory {
                    uri,
                    source,
                    resolved_path,
                    entries,
                } => {
                    let body = serde_json::to_string_pretty(&json!({
                        "uri": uri,
                        "source": source,
                        "resolvedPath": resolved_path,
                        "entries": entries,
                    }))
                    .unwrap_or_else(|_| "{}".to_string());
                    DispatchOutcome::Result(wrap_result(
                        json!({
                            "contents": [{
                                "uri": uri,
                                "mimeType": "application/json",
                                "text": body,
                            }]
                        }),
                        proto.modern,
                    ))
                }
                SkillUriResult::Error {
                    error,
                    available_skills,
                } => {
                    let code = if error.contains("not found") || error.contains("does not exist") {
                        -32002
                    } else {
                        -32602
                    };
                    let data = available_skills.map(|skills| json!({ "availableSkills": skills }));
                    DispatchOutcome::Error(rpc_error(code, error, data))
                }
            }
        }
        "prompts/list" => {
            DispatchOutcome::Result(wrap_result(json!({ "prompts": [] }), proto.modern))
        }
        "tools/list" => {
            let payload = if proto.modern {
                json!({
                    "tools": tools_schema(),
                    "ttlMs": 300_000,
                    "cacheScope": "global",
                })
            } else {
                json!({ "tools": tools_schema() })
            };
            DispatchOutcome::Result(wrap_result(payload, proto.modern))
        }
        "tools/call" => {
            let tool_name = params
                .get("name")
                .and_then(Value::as_str)
                .unwrap_or("");
            let empty_args = Map::new();
            let tool_args = params
                .get("arguments")
                .and_then(Value::as_object)
                .unwrap_or(&empty_args);
            match tool_name {
                "omp_run" => {
                    DispatchOutcome::Result(wrap_result(handle_omp_run(tool_args, env), proto.modern))
                }
                "omp_task" => DispatchOutcome::Result(wrap_result(
                    handle_omp_task(tool_args, env),
                    proto.modern,
                )),
                "omp_resolve" => DispatchOutcome::Result(wrap_result(
                    handle_omp_resolve(tool_args, env),
                    proto.modern,
                )),
                _ => DispatchOutcome::Error(rpc_error(
                    -32602,
                    format!("Unknown tool: {tool_name}"),
                    None,
                )),
            }
        }
        _ => DispatchOutcome::Error(rpc_error(
            -32601,
            format!("Method not found: {method}"),
            None,
        )),
    }
}
