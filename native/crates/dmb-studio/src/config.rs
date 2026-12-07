use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::ffi::OsString;
use std::net::IpAddr;
use std::path::{Component, Path, PathBuf};
use std::time::Duration;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct RuntimeConfig {
    #[serde(default = "default_bind_addr")]
    pub bind_addr: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub auth_token: String,
    #[serde(default)]
    pub db_path: String,
    #[serde(default)]
    pub artifacts_dir: String,
    #[serde(default)]
    pub worktrees_dir: String,
    #[serde(default)]
    pub omp_agent_dir: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub ca_bundle: String,
    #[serde(default = "default_true")]
    pub use_subscription: bool,
    #[serde(default = "default_harnesses")]
    pub allowed_harnesses: Vec<String>,
    #[serde(default = "default_harnesses")]
    pub harness_priority: Vec<String>,
    #[serde(default = "default_harness")]
    pub default_harness: String,
    #[serde(default = "default_sandbox")]
    pub default_sandbox: String,
    #[serde(default = "default_max_rejections")]
    pub max_rejections: i32,
    #[serde(default = "default_stall_limit")]
    pub stall_limit: i32,
    #[serde(default = "default_max_iterations")]
    pub max_iterations: i32,
    #[serde(default, skip_serializing_if = "HashMap::is_empty")]
    pub extra_env: HashMap<String, String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub deepmode_root: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub repo_root: String,
    #[serde(default = "default_true")]
    pub enable_omp_read_sync: bool,
    #[serde(default)]
    pub allow_ssh_sandbox: bool,
}

fn default_bind_addr() -> String {
    "127.0.0.1:8765".to_string()
}
fn default_true() -> bool {
    true
}
fn default_harnesses() -> Vec<String> {
    vec![
        "agy".into(),
        "claude".into(),
        "codex".into(),
        "omp".into(),
        "direct".into(),
    ]
}
fn default_harness() -> String {
    "auto".to_string()
}
fn default_sandbox() -> String {
    "worktree".to_string()
}
fn default_max_rejections() -> i32 {
    12
}
fn default_stall_limit() -> i32 {
    3
}
fn default_max_iterations() -> i32 {
    8
}

pub fn home_dir() -> PathBuf {
    dmb_core::paths::home_dir()
}

pub const ALWAYS_SCRUBBED_CHILD_ENV_VARS: &[&str] = &[
    "DMB_STUDIO_TOKEN",
    "DMB_WEBHOOK_SECRET",
    "GITHUB_TOKEN",
    "GH_TOKEN",
];

pub const SUPPORTED_SANDBOX_TIERS: &[&str] = &["none", "worktree", "local", "docker", "ssh"];
pub const SUPPORTED_HARNESSES: &[&str] = &["agy", "claude", "codex", "omp", "direct"];

pub fn is_scrubbed_child_env_var(key: &str, strip_api_keys: bool) -> bool {
    if ALWAYS_SCRUBBED_CHILD_ENV_VARS
        .iter()
        .any(|s| s.eq_ignore_ascii_case(key))
    {
        return true;
    }
    if strip_api_keys
        && dmb_core::env::STRIPPED_API_KEYS
            .iter()
            .any(|s| s.eq_ignore_ascii_case(key))
    {
        return true;
    }
    false
}

pub fn scrubbed_child_env(strip_api_keys: bool) -> Vec<(String, String)> {
    std::env::vars()
        .filter(|(k, _)| !is_scrubbed_child_env_var(k, strip_api_keys))
        .collect()
}

pub fn read_file_capped(path: &Path, max_bytes: usize) -> Result<Vec<u8>, String> {
    use std::io::Read;
    let file = std::fs::File::open(path).map_err(|e| format!("open file: {e}"))?;
    let meta = file
        .metadata()
        .map_err(|e| format!("stat file: {e}"))?;
    if !meta.is_file() {
        return Err("target path is not a regular file".to_string());
    }
    if meta.len() > max_bytes as u64 {
        return Err(format!("file exceeds {max_bytes} byte limit"));
    }
    let mut buf = Vec::with_capacity((meta.len() as usize).min(max_bytes));
    let limit = (max_bytes as u64).saturating_add(1);
    file.take(limit)
        .read_to_end(&mut buf)
        .map_err(|e| format!("read file: {e}"))?;
    if buf.len() > max_bytes {
        return Err(format!("file exceeds {max_bytes} byte limit"));
    }
    Ok(buf)
}

pub fn detect_ca_bundle() -> String {
    let mut candidates = Vec::new();
    for env_key in ["DMB_CA_BUNDLE", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS"] {
        if let Ok(v) = std::env::var(env_key) {
            if !v.trim().is_empty() {
                candidates.push(PathBuf::from(v));
            }
        }
    }
    candidates.push(home_dir().join(".omp").join("certs").join("dod-pke-ca-chain.pem"));
    for c in candidates {
        if let Ok(meta) = std::fs::metadata(&c) {
            if meta.is_file() {
                return c.to_string_lossy().to_string();
            }
        }
    }
    String::new()
}

#[derive(Debug, Default, Deserialize)]
struct PartialRuntimeConfig {
    bind_addr: Option<String>,
    auth_token: Option<String>,
    db_path: Option<String>,
    artifacts_dir: Option<String>,
    worktrees_dir: Option<String>,
    omp_agent_dir: Option<String>,
    ca_bundle: Option<String>,
    use_subscription: Option<bool>,
    allowed_harnesses: Option<Vec<String>>,
    harness_priority: Option<Vec<String>>,
    default_harness: Option<String>,
    default_sandbox: Option<String>,
    max_rejections: Option<i32>,
    stall_limit: Option<i32>,
    max_iterations: Option<i32>,
    extra_env: Option<HashMap<String, String>>,
    deepmode_root: Option<String>,
    repo_root: Option<String>,
    enable_omp_read_sync: Option<bool>,
    allow_ssh_sandbox: Option<bool>,
}

#[derive(Debug, Default, Deserialize)]
struct RepoConfigFile {
    studio: Option<PartialRuntimeConfig>,
}

impl RuntimeConfig {
    pub fn default_for(repo_root: &str) -> Self {
        let home = home_dir();
        let mut base = home.join(".deepmodebot");
        if !repo_root.is_empty() {
            let git_path = Path::new(repo_root).join(".git");
            if let Ok(meta) = std::fs::metadata(&git_path) {
                if meta.is_dir() || meta.is_file() {
                    base = Path::new(repo_root).join(".deepmodebot");
                }
            }
        }
        Self {
            bind_addr: default_bind_addr(),
            auth_token: String::new(),
            db_path: base.join("studio.db").to_string_lossy().to_string(),
            artifacts_dir: base.join("artifacts").to_string_lossy().to_string(),
            worktrees_dir: base.join("worktrees").to_string_lossy().to_string(),
            omp_agent_dir: home
                .join(".omp")
                .join("agent")
                .to_string_lossy()
                .to_string(),
            ca_bundle: detect_ca_bundle(),
            use_subscription: true,
            allowed_harnesses: default_harnesses(),
            harness_priority: default_harnesses(),
            default_harness: default_harness(),
            default_sandbox: default_sandbox(),
            max_rejections: 12,
            stall_limit: 3,
            max_iterations: 8,
            extra_env: HashMap::new(),
            deepmode_root: String::new(),
            repo_root: repo_root.to_string(),
            enable_omp_read_sync: true,
            allow_ssh_sandbox: false,
        }
    }

    pub fn load(repo_root: &str) -> Self {
        let mut cfg = Self::default_for(repo_root);
        let home = home_dir();
        merge_json_file(&home.join(".deepmodebot").join("runtime.json"), &mut cfg);
        if !repo_root.is_empty() {
            merge_repo_config(&Path::new(repo_root).join(".deepmodebot.json"), &mut cfg);
        }
        if let Ok(v) = std::env::var("DMB_STUDIO_ADDR") {
            if !v.is_empty() {
                cfg.bind_addr = v;
            }
        }
        if let Ok(v) = std::env::var("DMB_STUDIO_DB") {
            if !v.is_empty() {
                cfg.db_path = v;
            }
        }
        if let Ok(v) = std::env::var("DMB_STUDIO_TOKEN") {
            if !v.is_empty() {
                cfg.auth_token = v;
            }
        }
        if let Ok(v) = std::env::var("DMB_DEEPMODE_ROOT") {
            if !v.is_empty() {
                cfg.deepmode_root = v;
            }
        }
        if let Ok(v) = std::env::var("DEEPMODE_STUDIO_ALLOW_SSH") {
            let t = v.trim();
            if t == "1" || t.eq_ignore_ascii_case("true") || t.eq_ignore_ascii_case("yes") {
                cfg.allow_ssh_sandbox = true;
            }
        }
        if cfg.ca_bundle.is_empty() {
            cfg.ca_bundle = detect_ca_bundle();
        }
        cfg
    }

    pub fn is_harness_allowed(&self, id: &str) -> bool {
        if self.allowed_harnesses.is_empty() {
            return true;
        }
        self.allowed_harnesses.iter().any(|h| h == id || h == "*")
    }

    pub fn http_client(&self, timeout: Duration) -> reqwest::Client {
        let dur = if timeout.is_zero() {
            Duration::from_secs(120)
        } else {
            timeout
        };
        let mut builder = reqwest::Client::builder()
            .connect_timeout(Duration::from_secs(10))
            .timeout(dur)
            .min_tls_version(reqwest::tls::Version::TLS_1_2)
            .redirect(reqwest::redirect::Policy::none());
        if !self.ca_bundle.is_empty() {
            if let Ok(pem_bytes) = std::fs::read(&self.ca_bundle) {
                for cert in parse_pem_certs(&pem_bytes) {
                    builder = builder.add_root_certificate(cert);
                }
            }
        }
        builder.build().unwrap_or_else(|_| reqwest::Client::new())
    }
}

fn parse_pem_certs(pem_bytes: &[u8]) -> Vec<reqwest::Certificate> {
    let text = String::from_utf8_lossy(pem_bytes);
    let mut certs = Vec::new();
    let mut current = String::new();
    let mut in_cert = false;
    for line in text.lines() {
        if line.contains("BEGIN CERTIFICATE") {
            in_cert = true;
            current.clear();
        }
        if in_cert {
            current.push_str(line);
            current.push('\n');
        }
        if line.contains("END CERTIFICATE") && in_cert {
            in_cert = false;
            if let Ok(cert) = reqwest::Certificate::from_pem(current.as_bytes()) {
                certs.push(cert);
            }
        }
    }
    certs
}

fn merge_json_file(path: &Path, cfg: &mut RuntimeConfig) {
    let Ok(raw) = std::fs::read(path) else {
        return;
    };
    let Ok(p) = serde_json::from_slice::<PartialRuntimeConfig>(&raw) else {
        return;
    };
    if let Some(v) = p.bind_addr {
        cfg.bind_addr = v;
    }
    if let Some(v) = p.auth_token {
        cfg.auth_token = v;
    }
    if let Some(v) = p.db_path {
        cfg.db_path = v;
    }
    if let Some(v) = p.artifacts_dir {
        cfg.artifacts_dir = v;
    }
    if let Some(v) = p.worktrees_dir {
        cfg.worktrees_dir = v;
    }
    if let Some(v) = p.omp_agent_dir {
        cfg.omp_agent_dir = v;
    }
    if let Some(v) = p.ca_bundle {
        cfg.ca_bundle = v;
    }
    if let Some(v) = p.use_subscription {
        cfg.use_subscription = v;
    }
    if let Some(v) = p.allowed_harnesses {
        cfg.allowed_harnesses = v;
    }
    if let Some(v) = p.harness_priority {
        cfg.harness_priority = v;
    }
    if let Some(v) = p.default_harness {
        cfg.default_harness = v;
    }
    if let Some(v) = p.default_sandbox {
        cfg.default_sandbox = v;
    }
    if let Some(v) = p.max_rejections {
        cfg.max_rejections = v;
    }
    if let Some(v) = p.stall_limit {
        cfg.stall_limit = v;
    }
    if let Some(v) = p.max_iterations {
        cfg.max_iterations = v;
    }
    if let Some(v) = p.extra_env {
        cfg.extra_env = v;
    }
    if let Some(v) = p.deepmode_root {
        cfg.deepmode_root = v;
    }
    if let Some(v) = p.repo_root {
        cfg.repo_root = v;
    }
    if let Some(v) = p.enable_omp_read_sync {
        cfg.enable_omp_read_sync = v;
    }
    if let Some(v) = p.allow_ssh_sandbox {
        cfg.allow_ssh_sandbox = v;
    }
}

fn merge_repo_config(path: &Path, cfg: &mut RuntimeConfig) {
    let Ok(raw) = std::fs::read(path) else {
        return;
    };
    let Ok(wrapper) = serde_json::from_slice::<RepoConfigFile>(&raw) else {
        return;
    };
    let Some(s) = wrapper.studio else {
        return;
    };
    if let Some(v) = s.default_harness {
        if !v.is_empty() {
            cfg.default_harness = v;
        }
    }
    if let Some(v) = s.default_sandbox {
        if !v.is_empty() {
            cfg.default_sandbox = v;
        }
    }
    if let Some(v) = s.harness_priority {
        if !v.is_empty() {
            cfg.harness_priority = v;
        }
    }
    if let Some(v) = s.max_rejections {
        if v > 0 {
            cfg.max_rejections = v;
        }
    }
    if let Some(v) = s.stall_limit {
        if v > 0 {
            cfg.stall_limit = v;
        }
    }
}

pub fn save_config_to_dir(dir: &Path, cfg: &RuntimeConfig) -> Result<(), String> {
    use std::io::Write;
    std::fs::create_dir_all(dir).map_err(|e| format!("mkdir config dir: {e}"))?;
    let mut raw = serde_json::to_vec_pretty(cfg).map_err(|e| format!("marshal config: {e}"))?;
    raw.push(b'\n');
    let path = dir.join("runtime.json");
    let tmp_path = dir.join(format!(
        ".runtime.json.tmp.{}.{}",
        std::process::id(),
        dmb_core::crypto::random_hex(8)
    ));
    let mut opts = std::fs::OpenOptions::new();
    opts.write(true).create_new(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        opts.mode(0o600);
    }
    let mut file = opts
        .open(&tmp_path)
        .map_err(|e| format!("create temp runtime.json: {e}"))?;
    if let Err(e) = file.write_all(&raw).and_then(|_| file.sync_all()) {
        drop(file);
        let _ = std::fs::remove_file(&tmp_path);
        return Err(format!("write temp runtime.json: {e}"));
    }
    drop(file);
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&tmp_path, std::fs::Permissions::from_mode(0o600));
    }
    if let Err(e) = std::fs::rename(&tmp_path, &path) {
        let _ = std::fs::remove_file(&tmp_path);
        return Err(format!("rename runtime.json: {e}"));
    }
    Ok(())
}

pub fn save_user_config(cfg: &RuntimeConfig) -> Result<(), String> {
    save_config_to_dir(&home_dir().join(".deepmodebot"), cfg)
}

pub fn split_host_port(hostport: &str) -> (String, Option<u16>) {
    let s = hostport.trim();
    if s.is_empty() {
        return (String::new(), None);
    }
    if let Some(rest) = s.strip_prefix('[') {
        if let Some(end) = rest.find(']') {
            let host = rest[..end].trim().to_ascii_lowercase();
            let port = rest[end + 1..]
                .strip_prefix(':')
                .and_then(|p| p.parse::<u16>().ok());
            return (host, port);
        }
    }
    if let Some((h, p)) = s.rsplit_once(':') {
        if !h.contains(':') {
            if let Ok(port) = p.parse::<u16>() {
                return (h.trim().to_ascii_lowercase(), Some(port));
            }
        }
    }
    (
        s.trim_matches(|c| c == '[' || c == ']')
            .to_ascii_lowercase(),
        None,
    )
}

pub fn split_host_only(hostport: &str) -> String {
    split_host_port(hostport).0
}

pub fn is_loopback_bind_addr(addr: &str) -> bool {
    let host = split_host_only(addr);
    if host.is_empty() {
        return false;
    }
    if host == "localhost" {
        return true;
    }
    host.parse::<IpAddr>()
        .map(|ip| ip.is_loopback())
        .unwrap_or(false)
}

pub fn validate_bind_auth(bind_addr: &str, auth_token: &str) -> Result<(), String> {
    if !is_loopback_bind_addr(bind_addr) && auth_token.trim().is_empty() {
        return Err(format!(
            "refusing to bind non-loopback address \"{bind_addr}\" without auth_token; set DMB_STUDIO_TOKEN or auth_token in ~/.deepmodebot/runtime.json"
        ));
    }
    Ok(())
}

fn comp_eq(a: &Component<'_>, b: &Component<'_>) -> bool {
    if dmb_core::paths::CASELESS {
        a.as_os_str()
            .to_string_lossy()
            .eq_ignore_ascii_case(&b.as_os_str().to_string_lossy())
    } else {
        a.as_os_str() == b.as_os_str()
    }
}

fn strip_prefix_components(full: &Path, prefix: &Path) -> Option<Vec<OsString>> {
    let full_comps: Vec<Component<'_>> = full.components().collect();
    let pref_comps: Vec<Component<'_>> = prefix.components().collect();
    if full_comps.len() < pref_comps.len() {
        return None;
    }
    for (a, b) in full_comps.iter().zip(pref_comps.iter()) {
        if !comp_eq(a, b) {
            return None;
        }
    }
    Some(
        full_comps[pref_comps.len()..]
            .iter()
            .map(|c| c.as_os_str().to_os_string())
            .collect(),
    )
}

fn is_symlink_entry(path: &Path, meta: &std::fs::Metadata) -> bool {
    meta.file_type().is_symlink() || std::fs::read_link(path).is_ok()
}

/// Resolve `target` (relative or absolute) strictly within `root`, rejecting
/// traversal, symlink escapes, and dangling symlinks (leaf or intermediate).
pub fn resolve_contained_fs_path(root: &Path, target: &Path) -> Result<PathBuf, String> {
    let root_real = dmb_core::paths::real_path(root);
    let root_lex = dmb_core::paths::lexically_normalize(root);
    let full = if target.is_absolute() {
        target.to_path_buf()
    } else {
        root_real.join(target)
    };
    let full_lex = dmb_core::paths::lexically_normalize(&full);

    let rel_comps = if let Some(rel) = strip_prefix_components(&full_lex, &root_real) {
        rel
    } else if let Some(rel) = strip_prefix_components(&full_lex, &root_lex) {
        rel
    } else {
        // Handle alternate spellings (e.g. Windows 8.3 short paths) only if not a dangling symlink.
        if let Ok(meta) = std::fs::symlink_metadata(&full_lex) {
            if is_symlink_entry(&full_lex, &meta) && std::fs::canonicalize(&full_lex).is_err() {
                return Err("dangling symlink rejected".to_string());
            }
        }
        let rp = dmb_core::paths::real_path(&full_lex);
        if let Some(rel) = strip_prefix_components(&rp, &root_real) {
            rel
        } else {
            return Err("path escapes workspace root".to_string());
        }
    };

    let mut cur = root_real.clone();
    let mut symlink_hops: usize = 0;
    for comp in rel_comps {
        let next = cur.join(&comp);
        match std::fs::symlink_metadata(&next) {
            Ok(meta) => {
                if is_symlink_entry(&next, &meta) {
                    symlink_hops += 1;
                    if symlink_hops > 32 {
                        return Err("too many symlink hops".to_string());
                    }
                    let canon = std::fs::canonicalize(&next)
                        .map_err(|_| "dangling symlink rejected".to_string())?;
                    let target_real = dmb_core::paths::strip_win_namespace(&canon);
                    if !dmb_core::paths::inside(&target_real, &root_real) {
                        return Err("path escapes workspace via symlink".to_string());
                    }
                    cur = target_real;
                } else {
                    cur = next;
                }
            }
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                cur = next;
            }
            Err(e) => {
                return Err(format!("cannot inspect path component: {e}"));
            }
        }
    }

    if let Ok(meta) = std::fs::symlink_metadata(&cur) {
        if is_symlink_entry(&cur, &meta) {
            let canon = std::fs::canonicalize(&cur)
                .map_err(|_| "dangling symlink rejected".to_string())?;
            let target_real = dmb_core::paths::strip_win_namespace(&canon);
            if !dmb_core::paths::inside(&target_real, &root_real) {
                return Err("path escapes workspace via symlink".to_string());
            }
            return Ok(target_real);
        }
    }

    if !dmb_core::paths::inside(&cur, &root_real) {
        return Err("path escapes workspace root".to_string());
    }
    Ok(cur)
}

pub fn resolve_contained_repo_root(base_root: &str, requested: &str) -> Result<String, String> {
    let base = base_root.trim();
    let req = requested.trim();
    if req.is_empty() {
        return Ok(base.to_string());
    }
    if req.starts_with('-') {
        return Err("invalid repo path".to_string());
    }
    if base.is_empty() {
        return Err("no repo_root configured on server".to_string());
    }
    let resolved = resolve_contained_fs_path(Path::new(base), Path::new(req))
        .map_err(|e| format!("repo path outside configured workspace root ({e})"))?;
    Ok(resolved.to_string_lossy().to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn config_defaults_and_allowlist() {
        let mut cfg = RuntimeConfig::default_for("");
        assert_eq!(cfg.bind_addr, "127.0.0.1:8765");
        assert_eq!(cfg.max_rejections, 12);
        assert_eq!(cfg.stall_limit, 3);
        assert!(cfg.is_harness_allowed("agy"));
        cfg.allowed_harnesses = vec!["direct".into()];
        assert!(cfg.is_harness_allowed("direct"));
        assert!(!cfg.is_harness_allowed("claude"));
    }

    #[test]
    fn non_loopback_bind_requires_auth_token() {
        assert!(validate_bind_auth("127.0.0.1:8765", "").is_ok());
        assert!(validate_bind_auth("localhost:8765", "").is_ok());
        assert!(validate_bind_auth("[::1]:8765", "").is_ok());
        assert!(validate_bind_auth("0.0.0.0:8765", "").is_err());
        assert!(validate_bind_auth("[::]:8765", "").is_err());
        assert!(validate_bind_auth("192.168.1.10:8765", "").is_err());
        assert!(validate_bind_auth("example.com:8765", "").is_err());
        assert!(validate_bind_auth("0.0.0.0:8765", "strong-secret-token").is_ok());
        assert!(validate_bind_auth("192.168.1.10:8765", "strong-secret-token").is_ok());
    }

    #[test]
    fn child_env_scrubber_strips_studio_and_api_keys_case_insensitively() {
        assert!(is_scrubbed_child_env_var("DMB_STUDIO_TOKEN", false));
        assert!(is_scrubbed_child_env_var("dmb_studio_token", false));
        assert!(is_scrubbed_child_env_var("DMB_WEBHOOK_SECRET", false));
        assert!(is_scrubbed_child_env_var("github_token", false));
        assert!(is_scrubbed_child_env_var("Gh_Token", false));
        assert!(!is_scrubbed_child_env_var("OPENAI_API_KEY", false));
        assert!(is_scrubbed_child_env_var("OPENAI_API_KEY", true));
        assert!(is_scrubbed_child_env_var("openai_api_key", true));
        assert!(is_scrubbed_child_env_var("Anthropic_Api_Key", true));
        assert!(!is_scrubbed_child_env_var("PATH", true));
    }

    #[test]
    fn save_config_to_dir_writes_atomically_and_caps_reads() {
        let dir = std::env::temp_dir().join(format!(
            "dmb-studio-cfg-{}",
            dmb_core::crypto::random_hex(6)
        ));
        let mut cfg = RuntimeConfig::default_for("");
        cfg.auth_token = "secret-token-123".to_string();
        save_config_to_dir(&dir, &cfg).expect("atomic save");
        let path = dir.join("runtime.json");
        assert!(path.is_file());
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = std::fs::metadata(&path).unwrap().permissions().mode() & 0o777;
            assert_eq!(mode, 0o600);
        }
        let bytes = read_file_capped(&path, 1 << 20).expect("read within cap");
        assert!(String::from_utf8_lossy(&bytes).contains("secret-token-123"));
        assert!(read_file_capped(&path, 4).is_err());
        let _ = std::fs::remove_dir_all(&dir);
    }
}
