use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};
use std::collections::HashMap;
use std::path::PathBuf;
use std::process::Stdio;
use std::sync::Mutex;
use std::time::Duration;
use tokio::io::BufReader;
use tokio::process::Command;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ServerConfig {
    pub name: String,
    pub command: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub args: Vec<String>,
    #[serde(default, skip_serializing)]
    pub env: HashMap<String, String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub url: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct RemoteTool {
    pub server: String,
    pub name: String,
    pub full_name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub description: String,
    #[serde(default, skip_serializing_if = "Value::is_null")]
    pub input_schema: Value,
}

pub struct Bridge {
    servers: Mutex<HashMap<String, ServerConfig>>,
}

#[derive(Debug, Default, Deserialize)]
struct McpConfigDoc {
    #[serde(default, rename = "mcpServers")]
    mcp_servers: HashMap<String, McpEntryRaw>,
}

#[derive(Debug, Default, Deserialize)]
struct McpEntryRaw {
    #[serde(default)]
    command: String,
    #[serde(default)]
    args: Vec<String>,
    #[serde(default)]
    env: HashMap<String, String>,
    #[serde(default)]
    url: String,
}

impl Bridge {
    pub fn new() -> Self {
        let b = Self {
            servers: Mutex::new(HashMap::new()),
        };
        b.discover_configs();
        b
    }

    pub fn discover_configs(&self) {
        let home = dmb_core::paths::home_dir();
        let paths: [(&str, PathBuf); 3] = [
            ("agy", home.join(".gemini").join("config").join("mcp_config.json")),
            ("omp", home.join(".omp").join("agent").join("mcp.json")),
            ("claude", home.join(".claude.json")),
        ];
        let mut guard = self.servers.lock().unwrap_or_else(|e| e.into_inner());
        for (src, path) in paths {
            let Ok(raw) = std::fs::read(&path) else {
                continue;
            };
            let Ok(doc) = serde_json::from_slice::<McpConfigDoc>(&raw) else {
                continue;
            };
            for (name, cfg) in doc.mcp_servers {
                if name == "deepmode-studio"
                    || cfg.command.to_lowercase().contains("dmb-studio")
                    || cfg.command.is_empty()
                {
                    continue;
                }
                guard.entry(name.clone()).or_insert_with(|| ServerConfig {
                    name,
                    command: cfg.command,
                    args: cfg.args,
                    env: cfg.env,
                    url: cfg.url,
                    source: src.to_string(),
                });
            }
        }
    }

    pub fn list_servers(&self) -> Vec<ServerConfig> {
        let guard = self.servers.lock().unwrap_or_else(|e| e.into_inner());
        guard.values().cloned().collect()
    }

    pub fn register_server(&self, cfg: ServerConfig) {
        self.servers.lock().unwrap_or_else(|e| e.into_inner()).insert(cfg.name.clone(), cfg);
    }

    pub async fn list_server_tools(&self, server_name: &str) -> Result<Vec<RemoteTool>, String> {
        let cfg = {
            let guard = self.servers.lock().unwrap_or_else(|e| e.into_inner());
            guard
                .get(server_name)
                .cloned()
                .ok_or_else(|| format!("mcp server \"{server_name}\" not configured"))?
        };
        let resp = stdio_call(&cfg, "tools/list", json!({})).await?;
        let mut out = Vec::new();
        if let Some(arr) = resp.get("tools").and_then(|v| v.as_array()) {
            for t in arr {
                let name = t.get("name").and_then(|v| v.as_str()).unwrap_or("").to_string();
                let desc = t
                    .get("description")
                    .and_then(|v| v.as_str())
                    .unwrap_or("")
                    .to_string();
                let schema = t
                    .get("inputSchema")
                    .cloned()
                    .filter(|v| !v.is_null())
                    .unwrap_or_else(|| json!({"type": "object", "properties": {}}));
                out.push(RemoteTool {
                    server: server_name.to_string(),
                    full_name: format!("mcp__{server_name}__{name}"),
                    name,
                    description: desc,
                    input_schema: schema,
                });
            }
        }
        Ok(out)
    }

    pub async fn call_tool(
        &self,
        server_name: &str,
        tool_name: &str,
        args: Map<String, Value>,
    ) -> Result<String, String> {
        let cfg = {
            let guard = self.servers.lock().unwrap_or_else(|e| e.into_inner());
            guard
                .get(server_name)
                .cloned()
                .ok_or_else(|| format!("mcp server \"{server_name}\" not configured"))?
        };
        let res = stdio_call(
            &cfg,
            "tools/call",
            json!({"name": tool_name, "arguments": Value::Object(args)}),
        )
        .await?;
        Ok(serde_json::to_string_pretty(&res).unwrap_or_else(|_| res.to_string()))
    }
}

impl Default for Bridge {
    fn default() -> Self {
        Self::new()
    }
}

async fn stdio_call(cfg: &ServerConfig, method: &str, params: Value) -> Result<Value, String> {
    let mut cmd = Command::new(&cfg.command);
    #[cfg(windows)]
    cmd.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
    cmd.kill_on_drop(true)
        .args(&cfg.args)
        .env_clear()
        .envs(crate::config::scrubbed_child_env(false))
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    for (k, v) in &cfg.env {
        cmd.env(k, v);
    }
    let mut child = cmd
        .spawn()
        .map_err(|e| format!("start mcp {}: {e}", cfg.name))?;
    let job_guard = match dmb_core::windows_job::JobGuard::new_kill_on_close() {
        Ok(job) => {
            if let Some(pid) = child.id() {
                let _ = job.assign_pid(pid);
            }
            Some(job)
        }
        Err(_) => None,
    };
    let mut stdin = child
        .stdin
        .take()
        .ok_or_else(|| format!("mcp {} missing stdin", cfg.name))?;
    let stdout = child
        .stdout
        .take()
        .ok_or_else(|| format!("mcp {} missing stdout", cfg.name))?;

    let init_req = json!({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "initialize",
        "params": {
            "protocolVersion": "2025-11-25",
            "clientInfo": {"name": "deepmode-studio", "version": dmb_core::VERSION},
            "capabilities": {}
        }
    });
    if let Err(e) = crate::api::sandbox_mcp::write_stdio_frame(
        &mut stdin,
        &init_req,
        crate::api::sandbox_mcp::StdioFraming::Ndjson,
    )
    .await
    {
        let _ = child.kill().await;
        return Err(e.to_string());
    }

    let mut reader = BufReader::new(stdout);
    let fut = async {
        let mut initialized = false;
        loop {
            let frame = crate::api::sandbox_mcp::read_stdio_frame(
                &mut reader,
                crate::api::sandbox_mcp::MAX_STDIO_FRAME_BYTES,
            )
            .await
            .map_err(|e| format!("mcp {} frame read error: {e}", cfg.name))?;
            let Some((raw_frame, framing)) = frame else {
                break;
            };
            let Ok(msg) = serde_json::from_slice::<Value>(&raw_frame) else {
                continue;
            };
            let id_str = msg
                .get("id")
                .map(|v| match v {
                    Value::Number(n) => n.to_string(),
                    Value::String(s) => s.clone(),
                    _ => String::new(),
                })
                .unwrap_or_default();

            if !initialized && id_str == "1" {
                if let Some(err) = msg.get("error") {
                    let emsg = err
                        .get("message")
                        .and_then(|v| v.as_str())
                        .unwrap_or("unknown");
                    return Err(format!("mcp {} initialize error: {emsg}", cfg.name));
                }
                initialized = true;
                let notif = json!({
                    "jsonrpc": "2.0",
                    "method": "notifications/initialized",
                    "params": {}
                });
                let _ =
                    crate::api::sandbox_mcp::write_stdio_frame(&mut stdin, &notif, framing).await;
                let call_req = json!({
                    "jsonrpc": "2.0",
                    "id": 2,
                    "method": method,
                    "params": params
                });
                crate::api::sandbox_mcp::write_stdio_frame(&mut stdin, &call_req, framing)
                    .await
                    .map_err(|e| e.to_string())?;
                continue;
            }
            if id_str == "2" {
                if let Some(err) = msg.get("error") {
                    let emsg = err
                        .get("message")
                        .and_then(|v| v.as_str())
                        .unwrap_or("unknown");
                    return Err(format!("mcp {} error: {emsg}", cfg.name));
                }
                return Ok(msg.get("result").cloned().unwrap_or(Value::Null));
            }
        }
        Err(format!("mcp {} closed before responding to {method}", cfg.name))
    };

    let res = match tokio::time::timeout(Duration::from_secs(20), fut).await {
        Ok(r) => r,
        Err(_) => Err(format!("mcp {} timed out waiting for {method}", cfg.name)),
    };
    drop(stdin);
    if let Some(ref job) = job_guard {
        job.terminate(1);
    }
    let _ = child.kill().await;
    let _ = tokio::time::timeout(Duration::from_secs(2), child.wait()).await;
    drop(job_guard);
    res
}
