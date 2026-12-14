use crate::config::RuntimeConfig;
use crate::mcpclient::Bridge;
use crate::providers::{
    AgentLoopRequest, ChatMessage, CompletionRequest, ExternalToolFn, Pool, ToolFenceFn,
};
use chrono::{DateTime, Utc};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};
use std::collections::HashSet;
use std::path::PathBuf;
use std::process::Stdio;
use std::sync::{Arc, Mutex, OnceLock, RwLock};
use std::time::{Duration, Instant};
use tokio::io::{AsyncBufReadExt, AsyncReadExt, AsyncWriteExt, BufReader};
use tokio::process::Command;

pub const BILLING_API_KEY_VARS: &[&str] = dmb_core::env::STRIPPED_API_KEYS;

const ROUTED_EFFORT: &str = "--dmb-routed-effort=";

pub fn route_reasoning_args(extra_args: &[String], effort: &str) -> Vec<String> {
    let mut args = extra_args.to_vec();
    if matches!(effort, "low" | "medium" | "high") {
        args.push(format!("{ROUTED_EFFORT}{effort}"));
    }
    args
}

pub fn apply_reasoning_effort(harness: &str, extra_args: &[String], effort: &str) -> Vec<String> {
    let mut args: Vec<String> = extra_args.iter()
        .filter(|a| !a.starts_with(ROUTED_EFFORT)).cloned().collect();
    let explicit = args.iter().any(|a| {
        matches!(a.as_str(), "--effort" | "--thinking" | "--reasoning-effort"
            | "--external-thinking" | "--preset" | "--config" | "--settings" | "--profile")
            || a.starts_with("--effort=") || a.starts_with("--thinking=")
            || a.starts_with("--reasoning-effort=") || a.contains("model_reasoning_effort")
            || ["--preset=", "--config=", "--settings=", "--profile="].iter().any(|p| a.starts_with(p))
    });
    if explicit || !matches!(effort, "low" | "medium" | "high") { return args; }
    match harness {
        "claude" if std::env::var_os("CLAUDE_CODE_EFFORT_LEVEL").is_none() => {
            args.extend(["--effort".into(), effort.into()]);
        }
        "codex" => {
            args.extend(["-c".into(), format!("model_reasoning_effort=\"{effort}\"")]);
        }
        "omp" => { args.extend(["--thinking".into(), effort.into()]); }
        _ => {}
    }
    args
}

#[cfg(test)]
mod efficiency_intel {
    use super::*;

    #[test]
    fn routed_effort_uses_selected_harness_and_preserves_explicit_values() {
        let routed = route_reasoning_args(&[], "high");
        let effort = routed[0].strip_prefix(ROUTED_EFFORT).unwrap();
        assert_eq!(apply_reasoning_effort("codex", &routed, effort),
            vec!["-c", "model_reasoning_effort=\"high\""]);
        assert_eq!(apply_reasoning_effort("omp", &routed, effort), vec!["--thinking", "high"]);
        assert!(apply_reasoning_effort("agy", &routed, effort).is_empty());
        for explicit in [
            vec!["--thinking=low".to_string()],
            vec!["--effort".to_string(), "low".to_string()],
            vec!["-c".to_string(), "model_reasoning_effort=\"low\"".to_string()],
            vec!["--preset".to_string(), "careful".to_string()],
            vec!["--external-thinking".to_string()],
        ] {
            let routed = route_reasoning_args(&explicit, "high");
            assert_eq!(apply_reasoning_effort("codex", &routed, "high"), explicit);
        }
        assert!(route_reasoning_args(&[], "").is_empty());
    }
}

fn quota_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?i)usage limit|weekly limit|five[- ]hour limit|5[- ]hour limit|session limit|insufficient_quota|quota exceeded|credit balance")
            .expect("valid regex")
    })
}

fn rate_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?i)\b429\b|rate[- ]limit|too many requests|overloaded_error|retry[- ]after")
            .expect("valid regex")
    })
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct HarnessInfo {
    pub id: String,
    pub label: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub binary: String,
    pub installed: bool,
    pub allowed: bool,
    pub mode: String,
    pub supports_fs: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct StreamEvent {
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
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub session_id: String,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub tokens_in: i64,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub tokens_out: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub raw: String,
    pub timestamp: DateTime<Utc>,
}

fn is_zero_i64(v: &i64) -> bool {
    *v == 0
}

impl Default for StreamEvent {
    fn default() -> Self {
        Self {
            kind: String::new(),
            text: String::new(),
            tool_name: String::new(),
            tool_input: Value::Null,
            command: String::new(),
            file_path: String::new(),
            exit_code: None,
            session_id: String::new(),
            tokens_in: 0,
            tokens_out: 0,
            raw: String::new(),
            timestamp: Utc::now(),
        }
    }
}

pub type OnStreamEventFn = Arc<dyn Fn(StreamEvent) + Send + Sync>;

#[derive(Default)]
pub struct RunRequest {
    pub harness: String,
    pub model: String,
    pub prompt: String,
    pub system_prompt: String,
    pub work_dir: String,
    pub native_session_id: String,
    pub extra_args: Vec<String>,
    pub timeout: Duration,
    pub max_agent_steps: usize,
    pub tool_fence: Option<ToolFenceFn>,
    pub on_event: Option<OnStreamEventFn>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct RunResult {
    pub harness: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub provider: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    pub final_text: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub native_session_id: String,
    pub exit_code: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub failure_kind: String,
    pub events: Vec<StreamEvent>,
    pub prompt_tokens: i64,
    pub completion_tokens: i64,
    pub total_tokens: i64,
    pub duration_ms: i64,
}

pub struct Manager {
    pub cfg: Arc<RwLock<RuntimeConfig>>,
    pub pool: Option<Arc<Pool>>,
    pub mcp_bridge: Arc<Bridge>,
}

impl Manager {
    pub fn new(cfg: Arc<RwLock<RuntimeConfig>>, pool: Option<Arc<Pool>>) -> Self {
        Self {
            cfg,
            pool,
            mcp_bridge: Arc::new(Bridge::new()),
        }
    }

    pub fn detect_all(&self) -> Vec<HarnessInfo> {
        let specs = [
            ("agy", "Google Antigravity CLI", "agy", "subscription-cli", true),
            ("claude", "Claude Code CLI", "claude", "subscription-cli", true),
            ("codex", "OpenAI Codex CLI", "codex", "subscription-cli", true),
            ("omp", "oh-my-pi (omp) CLI", "omp", "subscription-cli", true),
            (
                "direct",
                "Direct Provider Agent (Rust Tool Loop over 109 omp OAuth/Maven/Spark providers)",
                "",
                "provider-gateway",
                true,
            ),
        ];
        let cfg = self.cfg.read().unwrap_or_else(|e| e.into_inner()).clone();
        let mut out = Vec::with_capacity(specs.len());
        for (id, label, bin, mode, supports_fs) in specs {
            let mut installed = false;
            let mut bin_path = String::new();
            if !bin.is_empty() {
                if let Some(p) = look_path(bin) {
                    installed = true;
                    bin_path = p.to_string_lossy().to_string();
                }
            } else if let Some(pool) = &self.pool {
                installed = !pool.list_summaries(true).is_empty();
            }
            out.push(HarnessInfo {
                id: id.to_string(),
                label: label.to_string(),
                binary: bin_path,
                installed,
                allowed: cfg.is_harness_allowed(id),
                mode: mode.to_string(),
                supports_fs,
            });
        }
        out
    }

    pub fn select_harness(&self, requested: &str) -> Result<String, String> {
        let req = requested.trim().to_lowercase();
        let cfg = self.cfg.read().unwrap_or_else(|e| e.into_inner()).clone();
        if req.is_empty() || req == "auto" {
            let detected = self.detect_all();
            let installed_map: HashSet<String> = detected
                .iter()
                .filter(|d| d.installed && d.allowed)
                .map(|d| d.id.clone())
                .collect();
            for pref in &cfg.harness_priority {
                if installed_map.contains(pref) {
                    return Ok(pref.clone());
                }
            }
            for d in detected {
                if d.installed && d.allowed {
                    return Ok(d.id);
                }
            }
            return Err(format!(
                "no installed and allowed harness found (allowed={:?})",
                cfg.allowed_harnesses
            ));
        }
        if !cfg.is_harness_allowed(&req) {
            return Err(format!(
                "harness \"{req}\" is not in allowed_harnesses ({:?})",
                cfg.allowed_harnesses
            ));
        }
        Ok(req)
    }

    pub fn build_child_env(&self) -> Vec<(String, String)> {
        let cfg = self.cfg.read().unwrap_or_else(|e| e.into_inner()).clone();
        let mut env_list = crate::config::scrubbed_child_env(cfg.use_subscription);
        if !cfg.ca_bundle.is_empty() {
            env_list.push(("SSL_CERT_FILE".to_string(), cfg.ca_bundle.clone()));
            env_list.push(("NODE_EXTRA_CA_CERTS".to_string(), cfg.ca_bundle.clone()));
        }
        for (k, v) in cfg.extra_env {
            env_list.push((k, v));
        }
        env_list
    }

    pub async fn run(&self, mut req: RunRequest) -> Result<RunResult, String> {
        let chosen = self.select_harness(&req.harness)?;
        req.harness = chosen.clone();
        let timeout = if req.timeout.is_zero() {
            Duration::from_secs(20 * 60)
        } else {
            req.timeout.min(Duration::from_secs(20 * 60))
        };
        req.timeout = timeout;
        if chosen == "direct" {
            tokio::time::timeout(timeout, self.run_direct(req))
                .await
                .map_err(|_| format!("harness timed out after {}ms", timeout.as_millis()))?
        } else {
            self.run_cli(req).await
        }
    }

    async fn run_direct(&self, req: RunRequest) -> Result<RunResult, String> {
        let pool = self
            .pool
            .as_ref()
            .ok_or_else(|| "provider pool unavailable".to_string())?;
        let start = Instant::now();

        if !req.work_dir.is_empty() {
            let events_acc: Arc<Mutex<Vec<StreamEvent>>> = Arc::new(Mutex::new(Vec::new()));
            let mut ext_tools: Vec<Value> = Vec::new();
            let mut ext_call: Option<ExternalToolFn> = None;

            if let Ok(env_servers) = std::env::var("DMB_DIRECT_MCP_SERVERS") {
                let env_servers = env_servers.trim().to_string();
                if !env_servers.is_empty() {
                    for srv_name in env_servers.split(',').map(str::trim).filter(|s| !s.is_empty()) {
                        if let Ok(rtools) = self.mcp_bridge.list_server_tools(srv_name).await {
                            for rt in rtools {
                                ext_tools.push(json!({
                                    "name": rt.full_name,
                                    "description": rt.description,
                                    "parameters": rt.input_schema,
                                }));
                            }
                        }
                    }
                    let bridge = self.mcp_bridge.clone();
                    ext_call = Some(Arc::new(move |full_name: String, args: Map<String, Value>| {
                        let bridge = bridge.clone();
                        Box::pin(async move {
                            let stripped = full_name.strip_prefix("mcp__").unwrap_or(&full_name);
                            let mut parts = stripped.splitn(2, "__");
                            let srv = parts.next().unwrap_or("");
                            let tool = parts.next().unwrap_or("");
                            if srv.is_empty() || tool.is_empty() {
                                return Err(format!("invalid mcp tool name \"{full_name}\""));
                            }
                            bridge.call_tool(srv, tool, args).await
                        })
                    }));
                }
            }

            let events_cb = events_acc.clone();
            let user_cb = req.on_event.clone();
            let on_event = Arc::new(move |aev: crate::providers::AgentEvent| {
                let ev = StreamEvent {
                    kind: aev.kind,
                    text: aev.text,
                    tool_name: aev.tool_name,
                    tool_input: aev.tool_input,
                    command: aev.command,
                    file_path: aev.file_path,
                    exit_code: aev.exit_code,
                    tokens_in: aev.tokens_in,
                    tokens_out: aev.tokens_out,
                    timestamp: Utc::now(),
                    ..Default::default()
                };
                events_cb.lock().unwrap_or_else(|e| e.into_inner()).push(ev.clone());
                if let Some(cb) = &user_cb {
                    cb(ev);
                }
            });

            let loop_res = pool
                .run_agent_loop(AgentLoopRequest {
                    model: req.model.clone(),
                    system_prompt: req.system_prompt,
                    prompt: req.prompt,
                    work_dir: req.work_dir,
                    max_steps: req.max_agent_steps,
                    fence: req.tool_fence,
                    external_tools: ext_tools,
                    external_tool_call: ext_call,
                    on_event: Some(on_event),
                })
                .await;
            let dur = start.elapsed().as_millis() as i64;
            let events = events_acc.lock().unwrap_or_else(|e| e.into_inner()).clone();
            return match loop_res {
                Ok(lr) => Ok(RunResult {
                    harness: "direct".to_string(),
                    provider: lr.provider,
                    model: lr.model,
                    final_text: lr.final_text,
                    exit_code: 0,
                    events,
                    prompt_tokens: lr.prompt_tokens,
                    completion_tokens: lr.completion_tokens,
                    total_tokens: lr.total_tokens,
                    duration_ms: dur,
                    ..Default::default()
                }),
                Err(e) => Err(e),
            };
        }

        let mut msgs = Vec::with_capacity(2);
        if !req.system_prompt.is_empty() {
            msgs.push(ChatMessage {
                role: "system".to_string(),
                content: req.system_prompt,
            });
        }
        msgs.push(ChatMessage {
            role: "user".to_string(),
            content: req.prompt,
        });
        let res = pool
            .complete(CompletionRequest {
                model: req.model,
                messages: msgs,
                ..Default::default()
            })
            .await?;
        let dur = start.elapsed().as_millis() as i64;
        let ev = StreamEvent {
            kind: "text".to_string(),
            text: res.text.clone(),
            tokens_in: res.prompt_tokens,
            tokens_out: res.completion_tokens,
            timestamp: Utc::now(),
            ..Default::default()
        };
        if let Some(cb) = &req.on_event {
            cb(ev.clone());
        }
        Ok(RunResult {
            harness: "direct".to_string(),
            provider: res.provider,
            model: res.model,
            final_text: res.text,
            exit_code: 0,
            events: vec![ev],
            prompt_tokens: res.prompt_tokens,
            completion_tokens: res.completion_tokens,
            total_tokens: res.total_tokens,
            duration_ms: dur,
            ..Default::default()
        })
    }

    fn build_cli_args(&self, req: &RunRequest) -> Result<(String, Vec<String>, bool), String> {
        let effort = req.extra_args.iter().find_map(|a| a.strip_prefix(ROUTED_EFFORT)).unwrap_or("");
        let extra_args = apply_reasoning_effort(&req.harness, &req.extra_args, effort);
        let mut args: Vec<String>;
        match req.harness.as_str() {
            "agy" => {
                args = vec![
                    "-p".into(),
                    "--output-format".into(),
                    "stream-json".into(),
                    "--dangerously-skip-permissions".into(),
                ];
                if !req.native_session_id.is_empty() {
                    args.push("--conversation".into());
                    args.push(req.native_session_id.clone());
                }
                if !req.model.is_empty() {
                    args.push("--model".into());
                    args.push(req.model.clone());
                }
                args.extend(extra_args);
                Ok(("agy".into(), args, true))
            }
            "claude" => {
                args = vec![
                    "-p".into(),
                    "--output-format".into(),
                    "stream-json".into(),
                    "--verbose".into(),
                    "--permission-mode".into(),
                    "acceptEdits".into(),
                ];
                if !req.native_session_id.is_empty() {
                    args.push("--resume".into());
                    args.push(req.native_session_id.clone());
                }
                if !req.model.is_empty() {
                    args.push("--model".into());
                    args.push(req.model.clone());
                }
                args.extend(extra_args);
                Ok(("claude".into(), args, true))
            }
            "codex" => {
                args = vec![
                    "exec".into(),
                    "--json".into(),
                    "--sandbox".into(),
                    "workspace-write".into(),
                ];
                if !req.model.is_empty() {
                    args.push("--model".into());
                    args.push(req.model.clone());
                }
                args.extend(extra_args);
                args.push("-".into());
                Ok(("codex".into(), args, true))
            }
            "omp" => {
                args = vec![
                    "-p".into(),
                    "--mode".into(),
                    "json".into(),
                    "--no-title".into(),
                ];
                if !req.model.is_empty() {
                    args.push("--model".into());
                    args.push(req.model.clone());
                }
                args.extend(extra_args);
                Ok(("omp".into(), args, true))
            }
            other => Err(format!("unsupported CLI harness \"{other}\"")),
        }
    }

    async fn run_cli(&self, req: RunRequest) -> Result<RunResult, String> {
        let (bin, args, use_stdin) = self.build_cli_args(&req)?;
        let timeout = if req.timeout.is_zero() {
            Duration::from_secs(20 * 60)
        } else {
            req.timeout
        };
        let resolved_bin = look_path(&bin)
            .map(|p| p.to_string_lossy().to_string())
            .unwrap_or(bin.clone());

        let mut cmd = Command::new(&resolved_bin);
        #[cfg(windows)]
        cmd.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
        #[cfg(unix)]
        cmd.process_group(0);
        cmd.kill_on_drop(true)
            .args(&args)
            .env_clear()
            .envs(self.build_child_env())
            .stdin(if use_stdin {
                Stdio::piped()
            } else {
                Stdio::null()
            })
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        if !req.work_dir.is_empty() {
            cmd.current_dir(&req.work_dir);
        }

        let start = Instant::now();
        let mut child = cmd
            .spawn()
            .map_err(|e| format!("start {bin}: {e}"))?;
        struct ProcessTreeGuard(Option<u32>);
        impl Drop for ProcessTreeGuard {
            fn drop(&mut self) {
                if let Some(pid) = self.0 {
                    dmb_core::process::kill_process_tree(pid);
                }
            }
        }
        let _tree_guard = ProcessTreeGuard(child.id());
        let job_guard = dmb_core::windows_job::JobGuard::new_kill_on_close()
            .map_err(|e| format!("create process job: {e}"))?;
        if let Some(pid) = child.id() {
            job_guard.assign_pid(pid).map_err(|e| format!("assign process job: {e}"))?;
        }

        struct AbortOnDrop<T>(Option<tokio::task::JoinHandle<T>>);
        impl<T> Drop for AbortOnDrop<T> {
            fn drop(&mut self) {
                if let Some(h) = self.0.take() {
                    h.abort();
                }
            }
        }

        let _stdin_task = if use_stdin {
            child.stdin.take().map(|mut stdin| {
                let full_prompt = if req.system_prompt.is_empty() {
                    req.prompt.clone()
                } else {
                    format!("{}\n\n{}", req.system_prompt, req.prompt)
                };
                AbortOnDrop(Some(tokio::spawn(async move {
                    let _ = stdin.write_all(full_prompt.as_bytes()).await;
                    let _ = stdin.shutdown().await;
                })))
            })
        } else {
            None
        };

        let stdout = child.stdout.take().ok_or("missing stdout")?;
        let mut stderr = child.stderr.take().ok_or("missing stderr")?;

        let mut stderr_guard = AbortOnDrop(Some(tokio::spawn(async move {
            const MAX_RETAIN: usize = 1 << 20;
            let mut retained = Vec::new();
            let mut chunk = [0u8; 8192];
            loop {
                match stderr.read(&mut chunk).await {
                    Ok(0) => break,
                    Ok(n) => {
                        if retained.len() < MAX_RETAIN {
                            let keep = (MAX_RETAIN - retained.len()).min(n);
                            retained.extend_from_slice(&chunk[..keep]);
                        }
                    }
                    Err(_) => break,
                }
            }
            String::from_utf8_lossy(&retained).to_string()
        })));
        let mut res = RunResult {
            harness: req.harness.clone(),
            model: req.model.clone(),
            ..Default::default()
        };

        let mut text_parts: Vec<String> = Vec::new();
        let mut lines = BufReader::new(stdout).lines();

        let read_and_wait = async {
            while let Ok(Some(raw_line)) = lines.next_line().await {
                let line = raw_line.trim();
                if line.is_empty() {
                    continue;
                }
                for ev in parse_stream_line(&req.harness, line) {
                    res.events.push(ev.clone());
                    if !ev.session_id.is_empty() {
                        res.native_session_id = ev.session_id.clone();
                    }
                    if ev.kind == "text" && !ev.text.is_empty() {
                        text_parts.push(ev.text.clone());
                    }
                    if ev.tokens_in > 0 {
                        res.prompt_tokens += ev.tokens_in;
                    }
                    if ev.tokens_out > 0 {
                        res.completion_tokens += ev.tokens_out;
                    }
                    if let Some(cb) = &req.on_event {
                        cb(ev);
                    }
                }
            }
            child.wait().await
        };

        let timed_out;
        let wait_status = match tokio::time::timeout(timeout, read_and_wait).await {
            Ok(st) => {
                timed_out = false;
                st.ok()
            }
            Err(_) => {
                timed_out = true;
                job_guard.terminate(124);
                let _ = child.kill().await;
                let _ = tokio::time::timeout(Duration::from_secs(2), child.wait()).await;
                None
            }
        };

        let stderr_text = if let Some(mut handle) = stderr_guard.0.take() {
            match tokio::time::timeout(Duration::from_secs(2), &mut handle).await {
                Ok(Ok(s)) => s,
                Ok(Err(_)) => String::new(),
                Err(_) => {
                    handle.abort();
                    String::new()
                }
            }
        } else {
            String::new()
        };
        drop(job_guard);
        res.duration_ms = start.elapsed().as_millis() as i64;
        res.total_tokens = res.prompt_tokens + res.completion_tokens;
        res.final_text = text_parts.join("\n").trim().to_string();
        if res.final_text.is_empty() && !stderr_text.is_empty() {
            res.final_text = stderr_text.trim().to_string();
        }

        if timed_out {
            res.exit_code = 124;
            res.failure_kind = "timeout".to_string();
        } else if let Some(st) = wait_status {
            if !st.success() {
                res.exit_code = st.code().unwrap_or(1);
                res.failure_kind = classify_failure(&format!("{stderr_text}\n{}", res.final_text));
            }
        } else {
            res.exit_code = 1;
            res.failure_kind = "error".to_string();
        }
        Ok(res)
    }
}

pub fn classify_failure(text: &str) -> String {
    if quota_re().is_match(text) {
        return "quota".to_string();
    }
    if rate_re().is_match(text) {
        return "rate_limit".to_string();
    }
    "error".to_string()
}

pub fn parse_stream_line(_harness_id: &str, line: &str) -> Vec<StreamEvent> {
    let now = Utc::now();
    let Ok(val) = serde_json::from_str::<Value>(line) else {
        return vec![StreamEvent {
            kind: "text".to_string(),
            text: line.to_string(),
            raw: line.to_string(),
            timestamp: now,
            ..Default::default()
        }];
    };
    let Some(obj) = val.as_object() else {
        return vec![StreamEvent {
            kind: "text".to_string(),
            text: line.to_string(),
            raw: line.to_string(),
            timestamp: now,
            ..Default::default()
        }];
    };
    let mut out = Vec::new();
    let sid = first_str(obj, &["session_id", "conversation_id", "thread_id"]);
    if !sid.is_empty() {
        out.push(StreamEvent {
            kind: "session".to_string(),
            session_id: sid,
            timestamp: now,
            ..Default::default()
        });
    }
    let typ = first_str(obj, &["type", "event"]).to_lowercase();

    let txt = first_str(obj, &["result", "text", "delta", "content"]);
    if !txt.is_empty() && typ != "tool_result" {
        out.push(StreamEvent {
            kind: "text".to_string(),
            text: txt,
            raw: line.to_string(),
            timestamp: now,
            ..Default::default()
        });
    }

    if let Some(msg) = obj.get("message").and_then(|v| v.as_object()) {
        if let Some(content) = msg.get("content").and_then(|v| v.as_array()) {
            for item in content {
                let Some(blk) = item.as_object() else { continue };
                let btype = first_str(blk, &["type"]).to_lowercase();
                match btype.as_str() {
                    "text" => {
                        let t = first_str(blk, &["text"]);
                        if !t.is_empty() {
                            out.push(StreamEvent {
                                kind: "text".to_string(),
                                text: t,
                                timestamp: now,
                                ..Default::default()
                            });
                        }
                    }
                    "thinking" => {
                        let t = first_str(blk, &["thinking", "text"]);
                        if !t.is_empty() {
                            out.push(StreamEvent {
                                kind: "thinking".to_string(),
                                text: t,
                                timestamp: now,
                                ..Default::default()
                            });
                        }
                    }
                    "tool_use" | "tool_call" => {
                        let name = first_str(blk, &["name"]);
                        let input = blk.get("input").cloned().unwrap_or(Value::Null);
                        let mut ev = StreamEvent {
                            kind: "tool_call".to_string(),
                            tool_name: name,
                            tool_input: input.clone(),
                            timestamp: now,
                            ..Default::default()
                        };
                        if let Some(in_map) = input.as_object() {
                            ev.command = first_str(in_map, &["command", "CommandLine", "cmd"]);
                            ev.file_path =
                                first_str(in_map, &["file_path", "path", "Path", "TargetFile"]);
                        }
                        out.push(ev);
                    }
                    _ => {}
                }
            }
        }
        if let Some(usage) = msg.get("usage").and_then(|v| v.as_object()) {
            let in_tok = usage
                .get("input_tokens")
                .and_then(|v| v.as_i64())
                .unwrap_or(0);
            let out_tok = usage
                .get("output_tokens")
                .and_then(|v| v.as_i64())
                .unwrap_or(0);
            if in_tok > 0 || out_tok > 0 {
                out.push(StreamEvent {
                    kind: "usage".to_string(),
                    tokens_in: in_tok,
                    tokens_out: out_tok,
                    timestamp: now,
                    ..Default::default()
                });
            }
        }
    }

    if let Some(item) = obj.get("item").and_then(|v| v.as_object()) {
        let it_type = first_str(item, &["type"]).to_lowercase();
        match it_type.as_str() {
            "agent_message" | "message" => {
                let t = first_str(item, &["text"]);
                if !t.is_empty() {
                    out.push(StreamEvent {
                        kind: "text".to_string(),
                        text: t,
                        timestamp: now,
                        ..Default::default()
                    });
                }
            }
            "command_execution" => {
                let mut ev = StreamEvent {
                    kind: "tool_call".to_string(),
                    tool_name: "execute".to_string(),
                    command: first_str(item, &["command"]),
                    text: first_str(item, &["aggregated_output"]),
                    timestamp: now,
                    ..Default::default()
                };
                if let Some(ec) = item.get("exit_code").and_then(|v| v.as_i64()) {
                    ev.exit_code = Some(ec as i32);
                }
                out.push(ev);
            }
            _ => {}
        }
    }

    if typ == "tool_use" || typ == "tool_call" {
        let name = first_str(obj, &["name", "tool"]);
        let input = obj.get("input").cloned().unwrap_or(Value::Null);
        let mut ev = StreamEvent {
            kind: "tool_call".to_string(),
            tool_name: name,
            tool_input: input.clone(),
            timestamp: now,
            ..Default::default()
        };
        if let Some(in_map) = input.as_object() {
            ev.command = first_str(in_map, &["command", "CommandLine", "cmd"]);
            ev.file_path = first_str(in_map, &["file_path", "path", "Path"]);
        }
        out.push(ev);
    }

    if typ == "tool_result" {
        let mut ev = StreamEvent {
            kind: "tool_result".to_string(),
            tool_name: first_str(obj, &["name", "tool"]),
            text: first_str(obj, &["content", "output"]),
            timestamp: now,
            ..Default::default()
        };
        if let Some(ec) = obj.get("exit_code").and_then(|v| v.as_i64()) {
            ev.exit_code = Some(ec as i32);
        }
        out.push(ev);
    }

    if out.is_empty() {
        out.push(StreamEvent {
            kind: "raw".to_string(),
            raw: line.to_string(),
            timestamp: now,
            ..Default::default()
        });
    }
    out
}

fn first_str(m: &Map<String, Value>, keys: &[&str]) -> String {
    for k in keys {
        if let Some(v) = m.get(*k).and_then(|v| v.as_str()) {
            if !v.is_empty() {
                return v.to_string();
            }
        }
    }
    String::new()
}

pub fn look_path(bin: &str) -> Option<PathBuf> {
    if bin.is_empty() {
        return None;
    }
    let path_var = std::env::var_os("PATH")?;
    let exts: Vec<String> = if cfg!(windows) {
        let pathext = std::env::var("PATHEXT")
            .unwrap_or_else(|_| ".COM;.EXE;.BAT;.CMD".to_string());
        let mut list = vec![String::new()];
        for ext in pathext.split(';') {
            let t = ext.trim();
            if !t.is_empty() {
                list.push(t.to_lowercase());
            }
        }
        list
    } else {
        vec![String::new()]
    };

    for dir in std::env::split_paths(&path_var) {
        for ext in &exts {
            let cand = dir.join(format!("{bin}{ext}"));
            if cand.is_file() {
                return Some(cand);
            }
        }
    }
    None
}
