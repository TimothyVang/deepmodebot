use crate::config::RuntimeConfig;
use crate::harness::look_path;
use axum::body::{to_bytes, Body};
use axum::http::{HeaderName, HeaderValue, Request, Response, StatusCode};
use axum::routing::any;
use axum::Router;
use chrono::{SecondsFormat, Utc};
use dmb_core::process::new_command;
use regex::Regex;
use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::net::{IpAddr, SocketAddr};
use std::path::Path;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, OnceLock, RwLock};
use std::time::Duration;
use tokio::sync::oneshot;
use url::Url;
use uuid::Uuid;

fn valid_sandbox_name_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$").expect("valid regex"))
}

fn valid_ssh_host_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"^(?:[A-Za-z0-9._-]+@)?[A-Za-z0-9][A-Za-z0-9.-]{0,252}$").expect("valid regex")
    })
}

fn valid_commit_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[0-9a-fA-F]{7,64}$").expect("valid regex"))
}

pub fn validate_name(name: &str) -> Result<(), String> {
    if !valid_sandbox_name_re().is_match(name) || name.contains("..") {
        return Err(format!("invalid sandbox name \"{name}\""));
    }
    Ok(())
}

pub fn validate_ssh_host(host: &str) -> Result<(), String> {
    if host.starts_with('-') || !valid_ssh_host_re().is_match(host) {
        return Err(format!("invalid ssh host \"{host}\""));
    }
    Ok(())
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct Sandbox {
    pub id: String,
    pub name: String,
    pub tier: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub thread_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub repo_root: String,
    pub root_path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub ssh_host: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub base_commit: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub container_id: String,
    pub status: String,
    #[serde(default, skip_serializing_if = "is_zero_u16")]
    pub proxy_port: u16,
    pub created_at: String,
    #[serde(skip)]
    pub proxy_token: String,
}

fn is_zero_u16(v: &u16) -> bool {
    *v == 0
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ExecResult {
    pub exit_code: i32,
    pub stdout: String,
    pub stderr: String,
    pub success: bool,
}

struct LiveSandbox {
    sandbox: Sandbox,
    proxy_shutdown: Option<oneshot::Sender<()>>,
}

pub struct Manager {
    pub worktrees_dir: String,
    cfg: Option<Arc<RwLock<RuntimeConfig>>>,
    allow_ssh_override: AtomicBool,
    boxes: Mutex<HashMap<String, LiveSandbox>>,
}

impl Manager {
    pub fn new(worktrees_dir: &str) -> Self {
        Self {
            worktrees_dir: worktrees_dir.to_string(),
            cfg: None,
            allow_ssh_override: AtomicBool::new(false),
            boxes: Mutex::new(HashMap::new()),
        }
    }

    pub fn with_config(worktrees_dir: &str, cfg: Arc<RwLock<RuntimeConfig>>) -> Self {
        Self {
            worktrees_dir: worktrees_dir.to_string(),
            cfg: Some(cfg),
            allow_ssh_override: AtomicBool::new(false),
            boxes: Mutex::new(HashMap::new()),
        }
    }

    pub fn set_allow_ssh(&self, allow: bool) {
        self.allow_ssh_override.store(allow, Ordering::Relaxed);
    }

    pub fn is_ssh_allowed(&self) -> bool {
        if self.allow_ssh_override.load(Ordering::Relaxed) {
            return true;
        }
        if let Some(ref cfg_lock) = self.cfg {
            if cfg_lock.read().unwrap_or_else(|e| e.into_inner()).allow_ssh_sandbox {
                return true;
            }
        }
        if let Ok(v) = std::env::var("DEEPMODE_STUDIO_ALLOW_SSH") {
            let t = v.trim();
            return t == "1" || t.eq_ignore_ascii_case("true") || t.eq_ignore_ascii_case("yes");
        }
        false
    }
    pub fn list(&self) -> Vec<Sandbox> {
        self.boxes
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .values()
            .map(|b| b.sandbox.clone())
            .collect()
    }

    pub fn get(&self, name: &str) -> Option<Sandbox> {
        self.boxes
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .get(name)
            .map(|b| b.sandbox.clone())
    }

    pub async fn create(
        &self,
        name_in: &str,
        tier_in: &str,
        repo_root: &str,
        thread_id: &str,
        proxy_rules: Option<HashMap<String, HashMap<String, String>>>,
    ) -> Result<Sandbox, String> {
        let name = if name_in.is_empty() {
            format!("dmb-{}", &Uuid::new_v4().to_string()[..8])
        } else {
            name_in.to_string()
        };
        validate_name(&name)?;
        let tier = if tier_in.is_empty() {
            "worktree"
        } else {
            tier_in
        };
        if !matches!(tier, "worktree" | "local" | "docker" | "ssh") {
            return Err(format!("unsupported sandbox tier \"{tier}\""));
        }
        let effective_repo_root = if tier == "ssh" {
            if !self.is_ssh_allowed() {
                return Err(
                    "ssh sandbox tier is disabled; set DEEPMODE_STUDIO_ALLOW_SSH=1 or allow_ssh_sandbox=true to opt in"
                        .to_string(),
                );
            }
            repo_root.trim().to_string()
        } else {
            if repo_root.trim().starts_with('-') {
                return Err(format!("invalid repo_root \"{repo_root}\""));
            }
            if let Some(ref cfg_lock) = self.cfg {
                let base_root = cfg_lock
                    .read()
                    .unwrap_or_else(|e| e.into_inner())
                    .repo_root
                    .clone();
                crate::config::resolve_contained_repo_root(&base_root, repo_root)?
            } else {
                repo_root.trim().to_string()
            }
        };
        if let Some(existing) = self.get(&name) {
            if existing.tier != tier
                || (!effective_repo_root.is_empty()
                    && !existing.repo_root.is_empty()
                    && existing.repo_root != effective_repo_root)
            {
                return Err(format!(
                    "sandbox \"{name}\" already exists with different configuration"
                ));
            }
            return Ok(existing);
        }

        let mut sb = Sandbox {
            id: Uuid::new_v4().to_string(),
            name: name.clone(),
            tier: tier.to_string(),
            thread_id: thread_id.to_string(),
            repo_root: effective_repo_root.clone(),
            status: "running".to_string(),
            created_at: Utc::now().to_rfc3339_opts(SecondsFormat::Secs, true),
            ..Default::default()
        };
        let mut proxy_shutdown: Option<oneshot::Sender<()>> = None;
        let repo_root = effective_repo_root.as_str();

        match tier {
            "worktree" => {
                if !repo_root.is_empty() && is_git_repo(repo_root) {
                    let wt_dir = Path::new(&self.worktrees_dir).join(&name);
                    if let Some(parent) = wt_dir.parent() {
                        std::fs::create_dir_all(parent)
                            .map_err(|e| format!("mkdir worktrees dir: {e}"))?;
                    }
                    sb.base_commit = git_head(repo_root);
                    if !wt_dir.exists() {
                        let mut git_cmd = tokio::process::Command::from(new_command("git"));
                        git_cmd.kill_on_drop(true);
                        let out = git_cmd
                            .args([
                                "-C",
                                repo_root,
                                "worktree",
                                "add",
                                "--detach",
                                &wt_dir.to_string_lossy(),
                                "HEAD",
                            ])
                            .output()
                            .await
                            .map_err(|e| format!("git worktree add failed: {e}"))?;
                        if !out.status.success() {
                            let msg = format!(
                                "{}{}",
                                String::from_utf8_lossy(&out.stdout),
                                String::from_utf8_lossy(&out.stderr)
                            );
                            return Err(format!("git worktree add failed: {}", msg.trim()));
                        }
                    }
                    sb.root_path = wt_dir.to_string_lossy().to_string();
                } else {
                    let dir = Path::new(&self.worktrees_dir).join(&name);
                    std::fs::create_dir_all(&dir)
                        .map_err(|e| format!("mkdir sandbox dir: {e}"))?;
                    sb.root_path = dir.to_string_lossy().to_string();
                }
            }
            "docker" => {
                if look_path("docker").is_none() {
                    return Err("docker not found on PATH for Tier-2 sandbox".to_string());
                }
                let ws_dir = Path::new(&self.worktrees_dir).join(&name);
                let _ = std::fs::create_dir_all(&ws_dir);
                let ws_str = ws_dir.to_string_lossy().to_string();
                sb.root_path = ws_str.clone();
                let mut proxy_cfg: Option<(u16, String)> = None;
                if let Some(rules) = proxy_rules.as_ref().filter(|m| !m.is_empty()) {
                    if let Ok((port, tok, shut)) = start_secret_proxy(rules.clone()).await {
                        sb.proxy_port = port;
                        sb.proxy_token = tok.clone();
                        proxy_shutdown = Some(shut);
                        proxy_cfg = Some((port, tok));
                    }
                }
                let args = build_docker_run_args(
                    &name,
                    &ws_str,
                    proxy_cfg.as_ref().map(|(p, t)| (*p, t.as_str())),
                );
                let out = tokio::process::Command::new("docker")
                    .args(&args)
                    .output()
                    .await
                    .map_err(|e| format!("docker run failed: {e}"))?;
                if !out.status.success() {
                    if let Some(tx) = proxy_shutdown.take() {
                        let _ = tx.send(());
                    }
                    let msg = format!(
                        "{}{}",
                        String::from_utf8_lossy(&out.stdout),
                        String::from_utf8_lossy(&out.stderr)
                    );
                    return Err(format!("docker run failed: {}", msg.trim()));
                }
                sb.container_id = String::from_utf8_lossy(&out.stdout).trim().to_string();
            }
            "ssh" => {
                let mut host = repo_root.trim().to_string();
                let mut remote_dir = format!("/tmp/dmb-sandboxes/{name}");
                if host.is_empty() {
                    host = std::env::var("DMB_SSH_SANDBOX_HOST")
                        .unwrap_or_default()
                        .trim()
                        .to_string();
                }
                if host.is_empty() {
                    return Err("ssh tier requires repo_root/ssh_host (e.g. spark-10686.tail48ade4.ts.net or user@host:/dir)".to_string());
                }
                if let Some(idx) = host.find(':') {
                    if idx > 0 {
                        remote_dir = host[idx + 1..].to_string();
                        host.truncate(idx);
                    }
                }
                validate_ssh_host(&host)?;
                if remote_dir.is_empty()
                    || remote_dir.contains('\n')
                    || remote_dir.contains('\r')
                    || remote_dir.contains('\0')
                {
                    return Err("invalid remote ssh directory".to_string());
                }
                sb.ssh_host = host.clone();
                sb.root_path = remote_dir.clone();
                let mut ssh_cmd = tokio::process::Command::new("ssh");
                ssh_cmd.kill_on_drop(true);
                let _ = tokio::time::timeout(
                    Duration::from_secs(3),
                    ssh_cmd
                        .args([
                            "-o",
                            "BatchMode=yes",
                            "-o",
                            "ConnectTimeout=2",
                            "-o",
                            "StrictHostKeyChecking=yes",
                            "-o",
                            "ForwardAgent=no",
                            "-o",
                            "ClearAllForwardings=yes",
                            "--",
                            &host,
                            &format!("mkdir -p {}", shell_quote(&remote_dir)),
                        ])
                        .output(),
                )
                .await;
            }
            "local" => {
                if !repo_root.is_empty() {
                    sb.root_path = repo_root.to_string();
                    sb.base_commit = git_head(repo_root);
                } else {
                    let dir = Path::new(&self.worktrees_dir).join(&name);
                    let _ = std::fs::create_dir_all(&dir);
                    sb.root_path = dir.to_string_lossy().to_string();
                }
            }
            other => {
                return Err(format!("unsupported sandbox tier \"{other}\""));
            }
        }

        if proxy_shutdown.is_none() {
            if let Some(rules) = proxy_rules.filter(|m| !m.is_empty()) {
                if let Ok((port, tok, shut)) = start_secret_proxy(rules).await {
                    sb.proxy_port = port;
                    sb.proxy_token = tok;
                    proxy_shutdown = Some(shut);
                }
            }
        }

        let ret = sb.clone();
        self.boxes.lock().unwrap_or_else(|e| e.into_inner()).insert(
            name,
            LiveSandbox {
                sandbox: sb,
                proxy_shutdown,
            },
        );
        Ok(ret)
    }

    pub async fn execute(
        &self,
        name: &str,
        command: &str,
        timeout: Duration,
    ) -> Result<ExecResult, String> {
        let verdict = crate::guard::check_command(command);
        if !verdict.allowed {
            return Err(format!(
                "command blocked by guard: {}",
                verdict.reasons.join("; ")
            ));
        }
        let sb = self
            .get(name)
            .ok_or_else(|| format!("sandbox \"{name}\" not found"))?;
        let dur = if timeout.is_zero() {
            Duration::from_secs(120)
        } else {
            timeout
        };

        let mut cmd = if sb.tier == "ssh" && !sb.ssh_host.is_empty() {
            if !self.is_ssh_allowed() {
                return Err("ssh sandbox tier is disabled".to_string());
            }
            validate_ssh_host(&sb.ssh_host)?;
            let remote_cmd = format!(
                "mkdir -p {} && cd {} && sh -c {}",
                shell_quote(&sb.root_path),
                shell_quote(&sb.root_path),
                shell_quote(command)
            );
            let mut c = tokio::process::Command::new("ssh");
            c.args([
                "-o",
                "BatchMode=yes",
                "-o",
                "ConnectTimeout=10",
                "-o",
                "StrictHostKeyChecking=yes",
                "-o",
                "ForwardAgent=no",
                "-o",
                "ClearAllForwardings=yes",
                "--",
                &sb.ssh_host,
                &remote_cmd,
            ]);
            c
        } else if sb.tier == "docker" && !sb.container_id.is_empty() {
            let mut c = tokio::process::Command::new("docker");
            c.args(["exec", &sb.container_id, "sh", "-c", command]);
            c
        } else {
            #[cfg(windows)]
            let mut c = {
                let mut c = tokio::process::Command::new("cmd");
                c.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
                c.args(["/D", "/S", "/C"]).raw_arg(format!("\"{command}\""));
                c
            };
            #[cfg(not(windows))]
            let mut c = {
                let mut c = tokio::process::Command::new("sh");
                c.args(["-c", command]);
                c
            };
            if !sb.root_path.is_empty() {
                c.current_dir(&sb.root_path);
            }
            c
        };

        cmd.kill_on_drop(true);
        cmd.env_clear();
        cmd.envs(crate::config::scrubbed_child_env(true));
        if sb.proxy_port > 0 {
            cmd.env(
                "DMB_SECRET_PROXY",
                format!("http://127.0.0.1:{}", sb.proxy_port),
            );
            cmd.env("DMB_SECRET_PROXY_TOKEN", &sb.proxy_token);
        }
        match tokio::time::timeout(dur, cmd.output()).await {
            Ok(Ok(out)) => {
                let code = out.status.code().unwrap_or(1);
                Ok(ExecResult {
                    exit_code: code,
                    stdout: String::from_utf8_lossy(&out.stdout).to_string(),
                    stderr: String::from_utf8_lossy(&out.stderr).to_string(),
                    success: code == 0,
                })
            }
            Ok(Err(e)) => Ok(ExecResult {
                exit_code: 1,
                stdout: String::new(),
                stderr: e.to_string(),
                success: false,
            }),
            Err(_) => Ok(ExecResult {
                exit_code: 124,
                stdout: String::new(),
                stderr: "command timed out".to_string(),
                success: false,
            }),
        }
    }

    pub fn checkpoint_commit(&self, root_path: &str, message: &str) -> String {
        if root_path.is_empty() || !is_git_repo(root_path) {
            return String::new();
        }
        let _ = new_command("git")
            .args(["-C", root_path, "add", "-A"])
            .output();
        let _ = new_command("git")
            .args([
                "-C",
                root_path,
                "-c",
                "user.name=deepmode-studio",
                "-c",
                "user.email=studio@localhost",
                "commit",
                "-m",
                message,
                "--allow-empty",
            ])
            .output();
        git_head(root_path)
    }

    pub fn diff(&self, root_path: &str, base_commit: &str) -> String {
        if root_path.is_empty() || root_path.starts_with('-') || !is_git_repo(root_path) {
            return String::new();
        }
        let mut args = vec!["-C", root_path, "diff"];
        if !base_commit.is_empty() && valid_commit_re().is_match(base_commit) {
            args.push(base_commit);
        }
        args.push("--");
        match new_command("git").args(&args).output() {
            Ok(out) => {
                let mut s = String::from_utf8_lossy(&out.stdout).to_string();
                if s.is_empty() {
                    s = String::from_utf8_lossy(&out.stderr).to_string();
                }
                s
            }
            Err(_) => String::new(),
        }
    }

    pub async fn delete(&self, name: &str) -> Result<(), String> {
        let removed = self.boxes.lock().unwrap_or_else(|e| e.into_inner()).remove(name);
        let Some(mut live) = removed else {
            return Ok(());
        };
        if let Some(tx) = live.proxy_shutdown.take() {
            let _ = tx.send(());
        }
        let sb = live.sandbox;
        if sb.tier == "docker" && !sb.container_id.is_empty() {
            let _ = tokio::process::Command::new("docker")
                .args(["rm", "-f", &sb.container_id])
                .output()
                .await;
        }
        if sb.tier == "worktree"
            && !sb.repo_root.is_empty()
            && !sb.root_path.is_empty()
            && sb.root_path != sb.repo_root
        {
            let _ = tokio::process::Command::from(new_command("git"))
                .args([
                    "-C",
                    &sb.repo_root,
                    "worktree",
                    "remove",
                    "--force",
                    &sb.root_path,
                ])
                .output()
                .await;
        }
        Ok(())
    }

    pub async fn delete_for_thread(&self, thread_id: &str) -> Result<usize, String> {
        let names: Vec<String> = self
            .boxes
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .iter()
            .filter(|(_, live)| live.sandbox.thread_id == thread_id)
            .map(|(name, _)| name.clone())
            .collect();
        let count = names.len();
        for name in names {
            let _ = self.delete(&name).await;
        }
        Ok(count)
    }
}

pub fn is_blocked_proxy_ip(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(v4) => {
            let oct = v4.octets();
            let is_this_network = oct[0] == 0;
            let is_cgnat = oct[0] == 100 && (oct[1] & 0xc0) == 64;
            let is_benchmark = oct[0] == 198 && (oct[1] == 18 || oct[1] == 19);
            is_this_network
                || v4.is_loopback()
                || v4.is_private()
                || v4.is_link_local()
                || v4.is_multicast()
                || v4.is_unspecified()
                || v4.is_broadcast()
                || is_cgnat
                || is_benchmark
        }
        IpAddr::V6(v6) => {
            if let Some(v4) = v6.to_ipv4() {
                return is_blocked_proxy_ip(IpAddr::V4(v4));
            }
            let segs = v6.segments();
            let seg0 = segs[0];
            let is_unique_local = (seg0 & 0xfe00) == 0xfc00;
            let is_link_local = (seg0 & 0xffc0) == 0xfe80;
            let is_site_local = (seg0 & 0xffc0) == 0xfec0;
            let is_6to4 = seg0 == 0x2002;
            let is_teredo = seg0 == 0x2001 && segs[1] == 0x0000;
            let is_nat64 = seg0 == 0x0064 && segs[1] == 0xff9b;
            v6.is_loopback()
                || v6.is_multicast()
                || v6.is_unspecified()
                || is_unique_local
                || is_link_local
                || is_site_local
                || is_6to4
                || is_teredo
                || is_nat64
        }
    }
}

const MAX_PROXY_RESP_BYTES: usize = 16 * 1024 * 1024;

fn is_hop_by_hop_header(name: &str) -> bool {
    matches!(
        name.to_ascii_lowercase().as_str(),
        "connection"
            | "transfer-encoding"
            | "keep-alive"
            | "proxy-authenticate"
            | "proxy-authorization"
            | "te"
            | "trailers"
            | "upgrade"
    )
}

fn build_proxy_outbound_headers(
    req_headers: &axum::http::HeaderMap,
    injected: &HashMap<String, String>,
) -> reqwest::header::HeaderMap {
    let mut conn_tokens: Vec<String> = Vec::new();
    for v in req_headers.get_all("connection") {
        if let Ok(s) = v.to_str() {
            for tok in s.split(',').map(str::trim).filter(|t| !t.is_empty()) {
                conn_tokens.push(tok.to_ascii_lowercase());
            }
        }
    }
    let mut out = reqwest::header::HeaderMap::new();
    for (k, v) in req_headers {
        let name = k.as_str();
        if name.eq_ignore_ascii_case("x-dmb-target-url")
            || name.eq_ignore_ascii_case("x-dmb-proxy-token")
            || name.eq_ignore_ascii_case("host")
            || is_hop_by_hop_header(name)
            || conn_tokens.iter().any(|t| t.eq_ignore_ascii_case(name))
        {
            continue;
        }
        if let (Ok(hn), Ok(hv)) = (
            reqwest::header::HeaderName::from_bytes(name.as_bytes()),
            reqwest::header::HeaderValue::from_bytes(v.as_bytes()),
        ) {
            out.append(hn, hv);
        }
    }
    for (hk, hv) in injected {
        if let (Ok(hn), Ok(hval)) = (
            reqwest::header::HeaderName::from_bytes(hk.as_bytes()),
            reqwest::header::HeaderValue::from_str(hv),
        ) {
            out.insert(hn, hval);
        }
    }
    out
}

#[derive(Clone)]
struct ProxyState {
    token: String,
    allowed_hosts: Arc<HashMap<String, HashMap<String, String>>>,
}

async fn start_secret_proxy(
    host_headers: HashMap<String, HashMap<String, String>>,
) -> Result<(u16, String, oneshot::Sender<()>), String> {
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0")
        .await
        .map_err(|e| format!("bind secret proxy: {e}"))?;
    let port = listener
        .local_addr()
        .map_err(|e| format!("proxy local_addr: {e}"))?
        .port();
    let token = dmb_core::crypto::random_hex(24);
    let mut allowed_hosts = HashMap::with_capacity(host_headers.len());
    for (h, hdrs) in host_headers {
        allowed_hosts.insert(h.trim().to_lowercase(), hdrs);
    }

    let state = ProxyState {
        token: token.clone(),
        allowed_hosts: Arc::new(allowed_hosts),
    };

    let app = Router::new()
        .fallback(any(move |req: Request<Body>| {
            let st = state.clone();
            async move { handle_proxy_req(st, req).await }
        }));

    let (tx, rx) = oneshot::channel::<()>();
    tokio::spawn(async move {
        let _ = axum::serve(listener, app)
            .with_graceful_shutdown(async {
                let _ = rx.await;
            })
            .await;
    });

    Ok((port, token, tx))
}

async fn handle_proxy_req(state: ProxyState, req: Request<Body>) -> Response<Body> {
    let got = req
        .headers()
        .get("X-DMB-Proxy-Token")
        .and_then(|v| v.to_str().ok())
        .map(|s| s.to_string())
        .or_else(|| {
            req.headers()
                .get("Proxy-Authorization")
                .and_then(|v| v.to_str().ok())
                .map(|s| s.strip_prefix("Bearer ").unwrap_or(s).to_string())
        })
        .unwrap_or_default();

    if !dmb_core::crypto::constant_time_eq(got.as_bytes(), state.token.as_bytes()) {
        return text_resp(
            StatusCode::PROXY_AUTHENTICATION_REQUIRED,
            "unauthorized secret proxy request",
        );
    }

    let target = req
        .headers()
        .get("X-DMB-Target-URL")
        .and_then(|v| v.to_str().ok())
        .map(|s| s.to_string())
        .or_else(|| {
            let u = req.uri().to_string();
            if u.starts_with("http://") || u.starts_with("https://") {
                Some(u)
            } else {
                None
            }
        })
        .unwrap_or_default();

    if target.is_empty() {
        return text_resp(StatusCode::BAD_REQUEST, "missing target URL");
    }

    let Ok(parsed) = Url::parse(&target) else {
        return text_resp(StatusCode::FORBIDDEN, "invalid target URL");
    };
    if !parsed.scheme().eq_ignore_ascii_case("https") {
        return text_resp(
            StatusCode::FORBIDDEN,
            "secret proxy only permits https:// targets",
        );
    }
    if !parsed.username().is_empty() || parsed.password().is_some() {
        return text_resp(
            StatusCode::FORBIDDEN,
            "secret proxy forbids embedded URL credentials",
        );
    }
    let host = parsed.host_str().unwrap_or("").to_lowercase();
    let Some(hdrs) = state.allowed_hosts.get(&host) else {
        return text_resp(
            StatusCode::FORBIDDEN,
            &format!("host \"{host}\" not in secret proxy allowlist"),
        );
    };

    let target_port = parsed.port_or_known_default().unwrap_or(443);
    let addrs: Vec<SocketAddr> = match parsed.host() {
        Some(url::Host::Ipv4(v4)) => vec![SocketAddr::new(IpAddr::V4(v4), target_port)],
        Some(url::Host::Ipv6(v6)) => vec![SocketAddr::new(IpAddr::V6(v6), target_port)],
        Some(url::Host::Domain(domain)) => {
            let Ok(resolved) = tokio::net::lookup_host((domain, target_port)).await else {
                return text_resp(
                    StatusCode::BAD_GATEWAY,
                    &format!("dns lookup failed for \"{host}\""),
                );
            };
            resolved.collect()
        }
        None => {
            return text_resp(StatusCode::FORBIDDEN, "missing target host");
        }
    };
    if addrs.is_empty() {
        return text_resp(
            StatusCode::BAD_GATEWAY,
            &format!("dns lookup failed for \"{host}\""),
        );
    }
    for addr in &addrs {
        if is_blocked_proxy_ip(addr.ip()) {
            return text_resp(
                StatusCode::FORBIDDEN,
                &format!("blocked private/loopback target IP {}", addr.ip()),
            );
        }
    }

    let method = req.method().clone();
    let req_headers = req.headers().clone();
    let body_bytes = match to_bytes(req.into_body(), MAX_PROXY_RESP_BYTES).await {
        Ok(b) => b,
        Err(e) => return text_resp(StatusCode::BAD_REQUEST, &e.to_string()),
    };

    let Ok(rmethod) = reqwest::Method::from_bytes(method.as_str().as_bytes()) else {
        return text_resp(StatusCode::BAD_REQUEST, "invalid method");
    };

    let mut client_builder = reqwest::Client::builder()
        .timeout(Duration::from_secs(60))
        .redirect(reqwest::redirect::Policy::none());
    if matches!(parsed.host(), Some(url::Host::Domain(_))) {
        client_builder = client_builder.resolve_to_addrs(&host, &addrs);
    }
    let pinned_client = match client_builder.build() {
        Ok(c) => c,
        Err(e) => return text_resp(StatusCode::BAD_GATEWAY, &format!("proxy client error: {e}")),
    };

    let out_headers = build_proxy_outbound_headers(&req_headers, hdrs);
    let out_req = pinned_client
        .request(rmethod, target)
        .headers(out_headers)
        .body(body_bytes);

    let mut resp = match out_req.send().await {
        Ok(r) => r,
        Err(e) => return text_resp(StatusCode::BAD_GATEWAY, &e.to_string()),
    };
    if resp
        .content_length()
        .is_some_and(|n| n > MAX_PROXY_RESP_BYTES as u64)
    {
        return text_resp(
            StatusCode::BAD_GATEWAY,
            "upstream response exceeds 16 MiB limit",
        );
    }
    let status = StatusCode::from_u16(resp.status().as_u16()).unwrap_or(StatusCode::BAD_GATEWAY);
    let mut builder = Response::builder().status(status);
    for (k, v) in resp.headers() {
        if is_hop_by_hop_header(k.as_str()) {
            continue;
        }
        if let (Ok(hn), Ok(hv)) = (
            HeaderName::from_bytes(k.as_str().as_bytes()),
            HeaderValue::from_bytes(v.as_bytes()),
        ) {
            builder = builder.header(hn, hv);
        }
    }
    let mut out_body = Vec::new();
    loop {
        match resp.chunk().await {
            Ok(Some(chunk)) => {
                if out_body.len().saturating_add(chunk.len()) > MAX_PROXY_RESP_BYTES {
                    return text_resp(
                        StatusCode::BAD_GATEWAY,
                        "upstream response exceeds 16 MiB limit",
                    );
                }
                out_body.extend_from_slice(&chunk);
            }
            Ok(None) => break,
            Err(e) => {
                return text_resp(
                    StatusCode::BAD_GATEWAY,
                    &format!("upstream read error: {e}"),
                );
            }
        }
    }
    builder
        .body(Body::from(out_body))
        .unwrap_or_else(|_| text_resp(StatusCode::INTERNAL_SERVER_ERROR, "response build error"))
}

fn text_resp(status: StatusCode, msg: &str) -> Response<Body> {
    Response::builder()
        .status(status)
        .header("Content-Type", "text/plain; charset=utf-8")
        .body(Body::from(msg.to_string()))
        .expect("valid http response")
}

pub fn is_git_repo(dir: &str) -> bool {
    if dir.is_empty() {
        return false;
    }
    match new_command("git")
        .args(["-C", dir, "rev-parse", "--is-inside-work-tree"])
        .output()
    {
        Ok(out) => out.status.success() && String::from_utf8_lossy(&out.stdout).trim() == "true",
        Err(_) => false,
    }
}

pub fn git_head(dir: &str) -> String {
    match new_command("git")
        .args(["-C", dir, "rev-parse", "--verify", "HEAD"])
        .output()
    {
        Ok(out) if out.status.success() => String::from_utf8_lossy(&out.stdout).trim().to_string(),
        _ => String::new(),
    }
}

fn build_docker_run_args(name: &str, ws_str: &str, proxy: Option<(u16, &str)>) -> Vec<String> {
    let mut args = vec![
        "run".to_string(),
        "-d".to_string(),
        "--rm".to_string(),
        "--cap-drop=ALL".to_string(),
        "--security-opt=no-new-privileges:true".to_string(),
        "--pids-limit=256".to_string(),
        "--memory=2g".to_string(),
        "--name".to_string(),
        format!("dmb-sb-{name}"),
        "-v".to_string(),
        format!("{ws_str}:/workspace"),
        "-w".to_string(),
        "/workspace".to_string(),
    ];
    if let Some((port, tok)) = proxy {
        args.push("-e".to_string());
        args.push(format!("HTTP_PROXY=http://host.docker.internal:{port}"));
        args.push("-e".to_string());
        args.push(format!("DMB_SECRET_PROXY_TOKEN={tok}"));
    }
    args.push("python:3.12-slim".to_string());
    args.push("sleep".to_string());
    args.push("3600".to_string());
    args
}

fn shell_quote(s: &str) -> String {
    format!("'{}'", s.replace('\'', "'\"'\"'"))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::net::{Ipv4Addr, Ipv6Addr};

    #[test]
    fn validate_sandbox_names_hosts_and_ssrf_ips() {
        assert!(validate_name("box-1.ok_2").is_ok());
        assert!(validate_name("../escape").is_err());
        assert!(validate_name("-bad").is_err());
        assert!(validate_ssh_host("user@spark.tail.ts.net").is_ok());
        assert!(validate_ssh_host("-oProxyCommand=id").is_err());
        assert!(is_blocked_proxy_ip(IpAddr::V4(Ipv4Addr::new(127, 0, 0, 1))));
        assert!(is_blocked_proxy_ip(IpAddr::V4(Ipv4Addr::new(10, 0, 0, 5))));
        assert!(is_blocked_proxy_ip(IpAddr::V4(Ipv4Addr::new(169, 254, 169, 254))));
        assert!(is_blocked_proxy_ip(IpAddr::V6(Ipv6Addr::LOCALHOST)));
        assert!(!is_blocked_proxy_ip(IpAddr::V4(Ipv4Addr::new(93, 184, 216, 34))));
    }

    #[test]
    fn docker_tier2_run_args_are_hardened() {
        let args = build_docker_run_args("sb1", "/tmp/ws", Some((8123, "tok-xyz")));
        let image_pos = args
            .iter()
            .position(|a| a == "python:3.12-slim")
            .expect("image arg present");
        for flag in [
            "--cap-drop=ALL",
            "--security-opt=no-new-privileges:true",
            "--pids-limit=256",
            "--memory=2g",
        ] {
            let pos = args
                .iter()
                .position(|a| a == flag)
                .unwrap_or_else(|| panic!("missing docker hardening flag {flag}"));
            assert!(pos < image_pos, "{flag} must precede container image");
        }
    }

    #[test]
    fn ssrf_ip_blocker_covers_ipv4_zero_and_ipv6_tunnels() {
        assert!(is_blocked_proxy_ip(IpAddr::V4(Ipv4Addr::new(0, 0, 0, 1))));
        assert!(is_blocked_proxy_ip(IpAddr::V4(Ipv4Addr::new(0, 10, 20, 30))));
        assert!(is_blocked_proxy_ip("::127.0.0.1".parse().unwrap()));
        assert!(is_blocked_proxy_ip("::10.0.0.1".parse().unwrap()));
        assert!(is_blocked_proxy_ip("::ffff:127.0.0.1".parse().unwrap()));
        assert!(is_blocked_proxy_ip("::ffff:169.254.169.254".parse().unwrap()));
        assert!(is_blocked_proxy_ip("2002:7f00:0001::1".parse().unwrap()));
        assert!(is_blocked_proxy_ip("2001:0::1".parse().unwrap()));
        assert!(is_blocked_proxy_ip("fec0::1".parse().unwrap()));
        assert!(is_blocked_proxy_ip("feff::1".parse().unwrap()));
        assert!(!is_blocked_proxy_ip("::ffff:93.184.216.34".parse().unwrap()));
        assert!(!is_blocked_proxy_ip("2606:2800:220:1::1".parse().unwrap()));
    }

    #[test]
    fn proxy_headers_strip_hop_by_hop_and_replace_injected_secrets() {
        let mut req_headers = axum::http::HeaderMap::new();
        req_headers.insert("authorization", HeaderValue::from_static("Bearer attacker"));
        req_headers.insert("connection", HeaderValue::from_static("keep-alive, x-custom-hop"));
        req_headers.insert("keep-alive", HeaderValue::from_static("timeout=5"));
        req_headers.insert("transfer-encoding", HeaderValue::from_static("chunked"));
        req_headers.insert("proxy-authorization", HeaderValue::from_static("Bearer tok"));
        req_headers.insert("te", HeaderValue::from_static("trailers"));
        req_headers.insert("trailers", HeaderValue::from_static("x-trailer"));
        req_headers.insert("upgrade", HeaderValue::from_static("websocket"));
        req_headers.insert("x-custom-hop", HeaderValue::from_static("drop-me"));
        req_headers.insert("x-safe", HeaderValue::from_static("keep-me"));

        let mut injected = HashMap::new();
        injected.insert("Authorization".to_string(), "Bearer real-host-secret".to_string());

        let out = build_proxy_outbound_headers(&req_headers, &injected);
        let auth_vals: Vec<&str> = out
            .get_all("authorization")
            .iter()
            .filter_map(|v| v.to_str().ok())
            .collect();
        assert_eq!(auth_vals, vec!["Bearer real-host-secret"]);
        assert_eq!(out.get("x-safe").and_then(|v| v.to_str().ok()), Some("keep-me"));
        for dropped in [
            "connection",
            "keep-alive",
            "transfer-encoding",
            "proxy-authorization",
            "te",
            "trailers",
            "upgrade",
            "x-custom-hop",
        ] {
            assert!(out.get(dropped).is_none(), "hop-by-hop header {dropped} leaked");
        }
    }

    #[tokio::test]
    async fn secret_proxy_rejects_embedded_url_credentials() {
        let mut allowed = HashMap::new();
        allowed.insert("api.example.com".to_string(), HashMap::new());
        let state = ProxyState {
            token: "tok-123".to_string(),
            allowed_hosts: Arc::new(allowed),
        };
        let req = Request::builder()
            .method("GET")
            .uri("/")
            .header("X-DMB-Proxy-Token", "tok-123")
            .header("X-DMB-Target-URL", "https://user:pass@api.example.com/v1")
            .body(Body::empty())
            .unwrap();
        let resp = handle_proxy_req(state, req).await;
        assert_eq!(resp.status(), StatusCode::FORBIDDEN);
    }
}
