use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::Arc;
use std::time::Duration;

use axum::extract::{Query, State};
use axum::http::StatusCode;
use axum::response::Html;
use axum::routing::get;
use axum::Router;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use base64::Engine;
use chrono::{DateTime, Utc};
use dmb_core::crypto::random_hex;
use dmb_core::paths::atomic_write_text;
use dmb_core::process::{run_cmd, run_cmd_full, which};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tokio::sync::{Mutex, Notify};

use super::{config_dir, load_brand, validate_repo_slug, Brand};

pub const API_BASE: &str = "https://api.github.com";

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct AppConfig {
    pub app_id: u64,
    pub client_id: String,
    pub slug: String,
    pub html_url: String,
    pub owner: String,
    pub app_owner: String,
    pub private_key_path: String,
}

#[derive(Debug, Clone)]
pub struct RateLimited {
    pub retry_at: f64,
    pub reason: String,
}

impl std::fmt::Display for RateLimited {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        let ts = DateTime::from_timestamp(self.retry_at as i64, 0)
            .map(|dt| dt.format("%Y-%m-%dT%H:%M:%SZ").to_string())
            .unwrap_or_else(|| self.retry_at.to_string());
        write!(f, "{}; discovery paused until {ts}", self.reason)
    }
}

pub fn default_permissions() -> Value {
    json!({
        "contents": "write",
        "pull_requests": "write",
        "issues": "write",
        "checks": "read",
        "statuses": "read",
        "actions": "read",
        "metadata": "read",
    })
}

pub fn b64url(data: &[u8]) -> String {
    URL_SAFE_NO_PAD.encode(data)
}

pub fn config_path(brand: &Brand) -> PathBuf {
    config_dir(brand).join("github-app.json")
}

pub fn token_cache_path(brand: &Brand) -> PathBuf {
    config_dir(brand).join("token-cache.json")
}

pub fn load_config(brand: &Brand) -> Result<AppConfig, String> {
    let p = config_path(brand);
    if !p.is_file() {
        return Err(format!(
            "no app configured at {}; run `dmb github-app setup` first",
            p.display()
        ));
    }
    let raw = fs::read_to_string(&p)
        .map_err(|e| format!("failed reading {}: {e}", p.display()))?;
    serde_json::from_str(&raw).map_err(|e| format!("invalid {}: {e}", p.display()))
}

pub fn find_openssl() -> Option<PathBuf> {
    if let Some(p) = which("openssl") {
        return Some(p);
    }
    #[cfg(windows)]
    {
        for cand in [
            r"C:\Program Files\Git\usr\bin\openssl.exe",
            r"C:\Program Files (x86)\Git\usr\bin\openssl.exe",
        ] {
            let p = PathBuf::from(cand);
            if p.is_file() {
                return Some(p);
            }
        }
    }
    None
}

pub fn write_private_atomic(path: &Path, text: &str) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent)
            .map_err(|e| format!("failed creating {}: {e}", parent.display()))?;
    }
    let name = path.file_name().and_then(|n| n.to_str()).unwrap_or("secret");
    let tmp = path.with_file_name(format!(".{name}.{}.tmp", random_hex(6)));
    #[cfg(unix)]
    {
        use std::io::Write;
        use std::os::unix::fs::OpenOptionsExt;
        let mut f = fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(&tmp)
            .map_err(|e| format!("failed creating {}: {e}", tmp.display()))?;
        f.write_all(text.as_bytes())
            .map_err(|e| format!("failed writing {}: {e}", tmp.display()))?;
        let _ = f.sync_all();
    }
    #[cfg(not(unix))]
    {
        fs::write(&tmp, text.as_bytes())
            .map_err(|e| format!("failed writing {}: {e}", tmp.display()))?;
    }
    if let Err(e) = fs::rename(&tmp, path) {
        if cfg!(windows) {
            let _ = fs::remove_file(path);
            if fs::rename(&tmp, path).is_ok() {
                return Ok(());
            }
        }
        let _ = fs::remove_file(&tmp);
        return Err(format!("failed moving {} -> {}: {e}", tmp.display(), path.display()));
    }
    Ok(())
}

pub fn app_jwt(config: &AppConfig) -> Result<String, String> {
    let now = dmb_core::time::now_unix_secs();
    let header = b64url(
        serde_json::to_string(&json!({"alg": "RS256", "typ": "JWT"}))
            .expect("valid json")
            .as_bytes(),
    );
    let payload = b64url(
        serde_json::to_string(&json!({
            "iat": now - 60,
            "exp": now + 540,
            "iss": config.client_id,
        }))
        .expect("checked invariant")
        .as_bytes(),
    );
    let signing_input = format!("{header}.{payload}");
    let openssl = find_openssl()
        .map(|p| p.to_string_lossy().into_owned())
        .unwrap_or_else(|| "openssl".to_string());
    let mut cmd = dmb_core::process::new_command(&openssl);
    cmd.args(["dgst", "-sha256", "-sign", &config.private_key_path])
        .stdin(std::process::Stdio::piped())
        .stdout(std::process::Stdio::piped())
        .stderr(std::process::Stdio::piped());
    let mut child = cmd
        .spawn()
        .map_err(|e| format!("failed invoking openssl ({openssl}): {e}"))?;
    if let Some(mut sin) = child.stdin.take() {
        use std::io::Write;
        sin.write_all(signing_input.as_bytes())
            .map_err(|e| format!("failed writing JWT payload to openssl: {e}"))?;
    }
    let out = child
        .wait_with_output()
        .map_err(|e| format!("openssl signing failed: {e}"))?;
    if !out.status.success() {
        return Err(format!(
            "openssl dgst failed: {}",
            String::from_utf8_lossy(&out.stderr).trim()
        ));
    }
    Ok(format!("{signing_input}.{}", b64url(&out.stdout)))
}

pub fn parse_expires_at(expires_at: &str) -> Result<f64, String> {
    let dt = DateTime::parse_from_rfc3339(expires_at)
        .map_err(|e| format!("invalid ISO-8601 timestamp {expires_at:?}: {e}"))?;
    Ok(dt.with_timezone(&Utc).timestamp() as f64)
}

pub fn parse_rate_limit(headers: &BTreeMap<String, String>, detail: &str) -> RateLimited {
    let now = dmb_core::time::now_unix_secs() as f64;
    let mut deadlines: Vec<f64> = Vec::new();
    let mut reasons: Vec<&str> = Vec::new();

    let get_ci = |k: &str| {
        headers
            .iter()
            .find(|(hk, _)| hk.eq_ignore_ascii_case(k))
            .map(|(_, v)| v.as_str())
    };
    if get_ci("x-ratelimit-remaining") == Some("0") {
        if let Some(reset) = get_ci("x-ratelimit-reset").and_then(|v| v.parse::<f64>().ok()) {
            deadlines.push(reset);
            reasons.push("GitHub primary rate limit exhausted");
        } else {
            deadlines.push(now + 60.0);
            reasons.push("GitHub primary rate limit exhausted");
        }
    }
    if let Some(ra) = get_ci("retry-after") {
        if let Ok(secs) = ra.trim().parse::<f64>() {
            deadlines.push(now + secs.max(1.0));
            reasons.push("GitHub Retry-After");
        }
    }
    if deadlines.is_empty() {
        deadlines.push(now + 60.0);
        reasons.push(if detail.is_empty() {
            "GitHub rate limit"
        } else {
            "GitHub secondary rate limit"
        });
    }
    let retry_at = deadlines.into_iter().fold(now + 1.0, f64::max);
    RateLimited {
        retry_at,
        reason: reasons.join("; "),
    }
}

pub fn bot_login(config: &AppConfig) -> String {
    format!("{}[bot]", config.slug)
}

pub fn validate_github_url(raw: &str) -> Result<url::Url, String> {
    let parsed = url::Url::parse(raw).map_err(|e| format!("invalid GitHub API URL {raw:?}: {e}"))?;
    let allow_local = std::env::var("DMB_ALLOW_LOCAL_API_BASE").as_deref() == Ok("1");
    let host = parsed
        .host_str()
        .ok_or_else(|| format!("GitHub API URL missing host: {raw:?}"))?
        .to_ascii_lowercase();
    let is_loopback = matches!(host.as_str(), "127.0.0.1" | "localhost" | "::1" | "[::1]");
    let is_allowed_host = matches!(host.as_str(), "api.github.com" | "uploads.github.com");
    match parsed.scheme() {
        "https" if is_allowed_host || (allow_local && is_loopback) => Ok(parsed),
        "http" if allow_local && is_loopback => Ok(parsed),
        scheme => Err(format!(
            "refusing GitHub API request to disallowed URL scheme/host ({scheme}://{host}); require https://api.github.com (or set DMB_ALLOW_LOCAL_API_BASE=1 for loopback)"
        )),
    }
}

fn build_github_client(validated: &url::Url) -> Result<reqwest::blocking::Client, String> {
    let initial_host = validated.host_str().unwrap_or("").to_ascii_lowercase();
    let redirect_policy = reqwest::redirect::Policy::custom(move |attempt| {
        if attempt.previous().len() >= 5 {
            return attempt.error("too many redirects");
        }
        match validate_github_url(attempt.url().as_str()) {
            Ok(parsed) if parsed.host_str().unwrap_or("").eq_ignore_ascii_case(&initial_host) => {
                attempt.follow()
            }
            Ok(_) => attempt.error("refusing cross-host redirect with GitHub credentials"),
            Err(reason) => attempt.error(reason),
        }
    });
    reqwest::blocking::Client::builder()
        .timeout(Duration::from_secs(30))
        .redirect(redirect_policy)
        .build()
        .map_err(|e| format!("http client error: {e}"))
}

pub fn github_request(
    method: &str,
    path: &str,
    token: Option<&str>,
    body: Option<&Value>,
    bearer: bool,
) -> Result<Value, String> {
    let raw_url = if path.starts_with("http://") || path.starts_with("https://") {
        path.to_string()
    } else {
        format!("{API_BASE}{path}")
    };
    let validated = validate_github_url(&raw_url)?;
    let client = build_github_client(&validated)?;
    let req_method = reqwest::Method::from_bytes(method.as_bytes())
        .map_err(|e| format!("invalid method {method}: {e}"))?;
    let mut req = client
        .request(req_method, validated.as_str())
        .header("Accept", "application/vnd.github+json")
        .header("X-GitHub-Api-Version", "2022-11-28")
        .header("User-Agent", format!("deepmodebot-dmb-tools/{}", dmb_core::VERSION));
    if let Some(tok) = token {
        let prefix = if bearer { "Bearer" } else { "token" };
        req = req.header("Authorization", format!("{prefix} {tok}"));
    }
    if let Some(b) = body {
        req = req.json(b);
    }
    let resp = req
        .send()
        .map_err(|e| format!("{method} {path} failed: {e}"))?;
    let status = resp.status();
    let mut hdrs = BTreeMap::new();
    for (k, v) in resp.headers() {
        if let Ok(s) = v.to_str() {
            hdrs.insert(k.as_str().to_string(), s.to_string());
        }
    }
    let text = resp.text().unwrap_or_default();
    if status.as_u16() == 403 || status.as_u16() == 429 {
        let low = text.to_ascii_lowercase();
        if hdrs
            .iter()
            .any(|(k, v)| k.eq_ignore_ascii_case("x-ratelimit-remaining") && v == "0")
            || hdrs.keys().any(|k| k.eq_ignore_ascii_case("retry-after"))
            || low.contains("rate limit")
            || low.contains("abuse")
        {
            return Err(parse_rate_limit(&hdrs, &text).to_string());
        }
    }
    if !status.is_success() {
        let snippet: String = text.chars().take(400).collect();
        return Err(format!("{method} {path} -> {}: {snippet}", status.as_u16()));
    }
    if text.trim().is_empty() {
        Ok(Value::Null)
    } else {
        serde_json::from_str(&text).map_err(|e| format!("invalid JSON from {path}: {e}"))
    }
}

pub fn installations(config: &AppConfig) -> Result<Vec<Value>, String> {
    let token = app_jwt(config)?;
    let mut rows = Vec::new();
    let mut page = 1usize;
    loop {
        let batch = github_request(
            "GET",
            &format!("/app/installations?per_page=100&page={page}"),
            Some(&token),
            None,
            true,
        )?;
        let items = batch.as_array().cloned().unwrap_or_default();
        let len = items.len();
        rows.extend(items);
        if len < 100 {
            return Ok(rows);
        }
        page += 1;
    }
}

pub fn installation_for(config: &AppConfig, repo: &str) -> Result<u64, String> {
    validate_repo_slug(repo)?;
    let token = app_jwt(config)?;
    let reply = github_request(
        "GET",
        &format!("/repos/{repo}/installation"),
        Some(&token),
        None,
        true,
    )?;
    reply
        .get("id")
        .and_then(Value::as_u64)
        .ok_or_else(|| format!("missing installation id for {repo}"))
}

pub fn installation_token(brand: &Brand, config: &AppConfig, installation_id: u64) -> Result<String, String> {
    let cache_p = token_cache_path(brand);
    let mut cache: BTreeMap<String, Value> = fs::read_to_string(&cache_p)
        .ok()
        .and_then(|s| serde_json::from_str(&s).ok())
        .unwrap_or_default();
    let key = installation_id.to_string();
    let now = dmb_core::time::now_unix_secs() as f64;
    if let Some(hit) = cache.get(&key).and_then(Value::as_object) {
        if let (Some(exp), Some(tok)) = (
            hit.get("expires").and_then(Value::as_f64),
            hit.get("token").and_then(Value::as_str),
        ) {
            if exp - now > 600.0 {
                return Ok(tok.to_string());
            }
        }
    }
    let jwt = app_jwt(config)?;
    let reply = github_request(
        "POST",
        &format!("/app/installations/{installation_id}/access_tokens"),
        Some(&jwt),
        Some(&json!({})),
        true,
    )?;
    let tok = reply
        .get("token")
        .and_then(Value::as_str)
        .ok_or_else(|| "missing token in access_tokens response".to_string())?
        .to_string();
    let expires_at = reply
        .get("expires_at")
        .and_then(Value::as_str)
        .ok_or_else(|| "missing expires_at in access_tokens response".to_string())?;
    let expires = parse_expires_at(expires_at)?;
    cache.insert(key, json!({"token": tok, "expires": expires}));
    write_private_atomic(&cache_p, &serde_json::to_string(&cache).expect("valid json"))?;
    Ok(tok)
}

pub fn installation_repos(brand: &Brand, config: &AppConfig, installation_id: u64) -> Result<Vec<String>, String> {
    let tok = installation_token(brand, config, installation_id)?;
    let mut names = Vec::new();
    let mut page = 1usize;
    loop {
        let reply = github_request(
            "GET",
            &format!("/installation/repositories?per_page=100&page={page}"),
            Some(&tok),
            None,
            false,
        )?;
        let total = reply
            .get("total_count")
            .and_then(Value::as_u64)
            .unwrap_or(0) as usize;
        let repos = reply
            .get("repositories")
            .and_then(Value::as_array)
            .cloned()
            .unwrap_or_default();
        if repos.is_empty() {
            return Ok(names);
        }
        for r in repos {
            if let Some(n) = r.get("full_name").and_then(Value::as_str) {
                names.push(n.to_string());
            }
        }
        if names.len() >= total {
            return Ok(names);
        }
        page += 1;
    }
}

pub fn html_escape(s: &str) -> String {
    s.replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;")
        .replace('"', "&quot;")
        .replace('\'', "&#x27;")
}
fn pct_encode(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for b in s.bytes() {
        if b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'~') {
            out.push(b as char);
        } else {
            out.push_str(&format!("%{b:02X}"));
        }
    }
    out
}

fn valid_github_login(s: &str) -> bool {
    !s.is_empty()
        && s.len() <= 39
        && s.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'-')
        && !s.starts_with('-')
        && !s.ends_with('-')
}

pub fn manifest_form_html(brand: &Brand, app_name: &str, org: Option<&str>, port: u16, state: &str) -> String {
    let manifest = json!({
        "name": app_name,
        "url": brand.homepage,
        "description": brand.description,
        "redirect_url": format!("http://127.0.0.1:{port}/callback"),
        "public": false,
        "default_permissions": default_permissions(),
        "default_events": [],
        "hook_attributes": {"url": "https://example.com/polls-instead", "active": false},
    });
    let encoded_state = pct_encode(state);
    let target = match org {
        Some(o) if valid_github_login(o) => format!(
            "https://github.com/organizations/{}/settings/apps/new?state={encoded_state}",
            pct_encode(o)
        ),
        _ => format!("https://github.com/settings/apps/new?state={encoded_state}"),
    };
    let safe_target = html_escape(&target);
    let manifest_json = serde_json::to_string(&manifest).expect("valid json");
    format!(
        "<!doctype html><title>{} app</title>\n\
<form id=f action=\"{safe_target}\" method=post>\n\
<input type=hidden name=manifest value=\"{}\">\n\
<button>Create the {} GitHub App</button></form>\n\
<script>document.getElementById('f').submit()</script>",
        html_escape(&brand.name),
        html_escape(&manifest_json),
        html_escape(app_name)
    )
}

#[derive(Clone)]
struct SetupState {
    brand: Brand,
    app_name: String,
    org: Option<String>,
    port: u16,
    state_tok: String,
    result: Arc<Mutex<Option<Result<Value, String>>>>,
    done: Arc<Notify>,
}

async fn setup_start(State(st): State<SetupState>) -> Html<String> {
    Html(manifest_form_html(
        &st.brand,
        &st.app_name,
        st.org.as_deref(),
        st.port,
        &st.state_tok,
    ))
}

#[derive(Deserialize)]
struct CallbackQuery {
    state: Option<String>,
    code: Option<String>,
}

async fn setup_callback(
    State(st): State<SetupState>,
    Query(q): Query<CallbackQuery>,
) -> (StatusCode, Html<String>) {
    if q.state.as_deref() != Some(st.state_tok.as_str()) {
        return (StatusCode::BAD_REQUEST, Html("state mismatch".to_string()));
    }
    let Some(code) = q.code.filter(|c| {
        (1..=128).contains(&c.len())
            && c.bytes()
                .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
    }) else {
        return (StatusCode::BAD_REQUEST, Html("invalid or missing code".to_string()));
    };
    let res = tokio::task::spawn_blocking(move || {
        github_request("POST", &format!("/app-manifests/{code}/conversions"), None, None, true)
    })
    .await
    .unwrap_or_else(|e| Err(format!("join error: {e}")));

    match res {
        Ok(val) => {
            let url = format!(
                "{}/installations/new",
                val.get("html_url").and_then(Value::as_str).unwrap_or("")
            );
            let safe = html_escape(&url);
            *st.result.lock().await = Some(Ok(val));
            st.done.notify_one();
            (
                StatusCode::OK,
                Html(format!("<p>Created. Now install it: <a href='{safe}'>{safe}</a></p>")),
            )
        }
        Err(err) => {
            let safe = html_escape(&err);
            *st.result.lock().await = Some(Err(err));
            st.done.notify_one();
            (StatusCode::INTERNAL_SERVER_ERROR, Html(safe))
        }
    }
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let brand = load_brand();
    let Some(cmd) = args.first().map(String::as_str) else {
        eprintln!("ghapp: specify setup | token | whoami");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match cmd {
        "token" => {
            let mut repo = String::new();
            let mut i = 0;
            while i < rest.len() {
                if rest[i] == "--repo" && i + 1 < rest.len() {
                    repo = rest[i + 1].clone();
                    i += 2;
                } else {
                    i += 1;
                }
            }
            if repo.is_empty() {
                eprintln!("ghapp token: --repo OWNER/REPO is required");
                return ExitCode::from(2);
            }
            if let Err(e) = validate_repo_slug(&repo) {
                eprintln!("ghapp token: {e}");
                return ExitCode::from(2);
            }
            let cfg = match load_config(&brand) {
                Ok(c) => c,
                Err(e) => {
                    eprintln!("ghapp: {e}");
                    return ExitCode::FAILURE;
                }
            };
            match installation_for(&cfg, &repo)
                .and_then(|id| installation_token(&brand, &cfg, id))
            {
                Ok(tok) => {
                    use std::io::Write;
                    let _ = std::io::stdout().write_all(format!("{tok}\n").as_bytes());
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("ghapp token: {e}");
                    ExitCode::FAILURE
                }
            }
        }
        "whoami" => {
            let cfg = match load_config(&brand) {
                Ok(c) => c,
                Err(e) => {
                    eprintln!("ghapp: {e}");
                    return ExitCode::FAILURE;
                }
            };
            match installations(&cfg) {
                Ok(insts) => {
                    let rows: Vec<Value> = insts
                        .iter()
                        .map(|i| {
                            json!({
                                "id": i.get("id"),
                                "account": i.get("account").and_then(|a| a.get("login")),
                                "selection": i.get("repository_selection"),
                            })
                        })
                        .collect();
                    println!(
                        "{}",
                        dmb_core::json::to_pretty(&json!({
                            "slug": cfg.slug,
                            "bot": bot_login(&cfg),
                            "installations": rows,
                        }))
                    );
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("ghapp whoami: {e}");
                    ExitCode::FAILURE
                }
            }
        }
        "setup" => {
            let mut name_arg: Option<String> = None;
            let mut org: Option<String> = None;
            let mut port: u16 = 0;
            let mut timeout_s: u64 = 900;
            let mut force = false;
            let mut i = 0;
            while i < rest.len() {
                match rest[i].as_str() {
                    "--name" if i + 1 < rest.len() => {
                        name_arg = Some(rest[i + 1].clone());
                        i += 2;
                    }
                    "--org" if i + 1 < rest.len() => {
                        org = Some(rest[i + 1].clone());
                        i += 2;
                    }
                    "--port" if i + 1 < rest.len() => {
                        port = rest[i + 1].parse().unwrap_or(0);
                        i += 2;
                    }
                    "--timeout" if i + 1 < rest.len() => {
                        timeout_s = rest[i + 1].parse().unwrap_or(900);
                        i += 2;
                    }
                    "--force" => {
                        force = true;
                        i += 1;
                    }
                    "--no-browser" => i += 1,
                    _ => i += 1,
                }
            }
            if let Some(ref o) = org {
                if !valid_github_login(o) {
                    eprintln!("ghapp setup: invalid --org login {o:?}");
                    return ExitCode::from(2);
                }
            }
            let cfg_p = config_path(&brand);
            if cfg_p.is_file() && !force {
                eprintln!(
                    "{} exists; pass --force to create another app",
                    cfg_p.display()
                );
                return ExitCode::FAILURE;
            }
            let login = run_cmd("gh", &["api", "user", "-q", ".login"])
                .stdout
                .trim()
                .to_string();
            let app_name: String = name_arg
                .unwrap_or_else(|| format!("{}-{}", brand.name, login.to_ascii_lowercase()))
                .chars()
                .take(34)
                .collect();
            let state_tok = random_hex(16);
            let rt = match tokio::runtime::Builder::new_multi_thread()
                .worker_threads(2)
                .enable_all()
                .build()
            {
                Ok(r) => r,
                Err(e) => {
                    eprintln!("ghapp setup: runtime error: {e}");
                    return ExitCode::FAILURE;
                }
            };
            rt.block_on(async move {
                let listener = match tokio::net::TcpListener::bind(("127.0.0.1", port)).await {
                    Ok(l) => l,
                    Err(e) => {
                        eprintln!("ghapp setup: bind error: {e}");
                        return ExitCode::FAILURE;
                    }
                };
                let actual_port = listener.local_addr().map(|a| a.port()).unwrap_or(port);
                let result_slot = Arc::new(Mutex::new(None));
                let done = Arc::new(Notify::new());
                let st = SetupState {
                    brand: brand.clone(),
                    app_name,
                    org,
                    port: actual_port,
                    state_tok,
                    result: Arc::clone(&result_slot),
                    done: Arc::clone(&done),
                };
                let app = Router::new()
                    .route("/", get(setup_start))
                    .route("/start", get(setup_start))
                    .route("/callback", get(setup_callback))
                    .with_state(st);
                let shutdown = Arc::new(Notify::new());
                let shutdown_srv = Arc::clone(&shutdown);
                let srv = tokio::spawn(async move {
                    let _ = axum::serve(listener, app)
                        .with_graceful_shutdown(async move {
                            shutdown_srv.notified().await;
                        })
                        .await;
                });
                println!(
                    "open http://127.0.0.1:{actual_port}/start and click 'Create GitHub App'"
                );
                let waited = tokio::time::timeout(Duration::from_secs(timeout_s), done.notified()).await;
                shutdown.notify_one();
                let _ = tokio::time::timeout(Duration::from_secs(2), srv).await;
                if waited.is_err() {
                    eprintln!("timed out waiting for GitHub's redirect");
                    return ExitCode::FAILURE;
                }
                let outcome = result_slot.lock().await.take();
                let val = match outcome {
                    Some(Ok(v)) => v,
                    Some(Err(e)) => {
                        eprintln!("ghapp setup: {e}");
                        return ExitCode::FAILURE;
                    }
                    None => {
                        eprintln!("ghapp setup: no conversion result");
                        return ExitCode::FAILURE;
                    }
                };
                let slug = val.get("slug").and_then(Value::as_str).unwrap_or("app");
                let pem = val.get("pem").and_then(Value::as_str).unwrap_or("");
                let key_path = config_dir(&brand).join(format!("{slug}.private-key.pem"));
                if let Err(e) = write_private_atomic(&key_path, pem) {
                    eprintln!("ghapp setup: {e}");
                    return ExitCode::FAILURE;
                }
                let cfg = AppConfig {
                    app_id: val.get("id").and_then(Value::as_u64).unwrap_or(0),
                    client_id: val
                        .get("client_id")
                        .and_then(Value::as_str)
                        .unwrap_or("")
                        .to_string(),
                    slug: slug.to_string(),
                    html_url: val
                        .get("html_url")
                        .and_then(Value::as_str)
                        .unwrap_or("")
                        .to_string(),
                    owner: login,
                    app_owner: val
                        .get("owner")
                        .and_then(|o| o.get("login"))
                        .and_then(Value::as_str)
                        .unwrap_or("")
                        .to_string(),
                    private_key_path: key_path.to_string_lossy().into_owned(),
                };
                let _ = run_cmd_full("git", &["--version"], None, None, None);
                if let Err(e) = atomic_write_text(&cfg_p, &dmb_core::json::to_pretty(&cfg)) {
                    eprintln!("ghapp setup: {e}");
                    return ExitCode::FAILURE;
                }
                println!(
                    "{}",
                    serde_json::to_string(&json!({
                        "slug": cfg.slug,
                        "bot": bot_login(&cfg),
                        "install": format!("{}/installations/new", cfg.html_url),
                        "config": cfg_p.to_string_lossy(),
                    }))
                    .expect("checked invariant")
                );
                ExitCode::SUCCESS
            })
        }
        _ => {
            eprintln!("ghapp: unknown command {cmd:?}");
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_b64url_expires_and_rate_limit() {
        assert_eq!(b64url(b"hello"), "aGVsbG8");
        let ts = parse_expires_at("2026-11-11T12:00:00Z").unwrap();
        assert_eq!(ts as i64, 1794398400);

        let mut hdrs = BTreeMap::new();
        hdrs.insert("X-RateLimit-Remaining".into(), "0".into());
        hdrs.insert("X-RateLimit-Reset".into(), "1900000000".into());
        let rl = parse_rate_limit(&hdrs, "");
        assert_eq!(rl.retry_at as i64, 1900000000);
        assert!(rl.reason.contains("primary rate limit"));

        let brand = load_brand();
        let html = manifest_form_html(&brand, "deepmodebot-alice", Some("myorg"), 9001, "abc");
        assert!(html.contains("organizations/myorg/settings/apps/new?state=abc"));
        assert!(html.contains("http://127.0.0.1:9001/callback"));
    }
}
