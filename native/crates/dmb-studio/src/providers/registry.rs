use base64::Engine as _;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::collections::{HashMap, HashSet};
use std::path::Path;
use std::process::{Command, Stdio};
use std::sync::{Mutex, RwLock};
use std::time::{Duration, Instant};

pub const EMBEDDED_CATALOG_JSON: &str = include_str!("../../data/catalog.json");

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct Catalog {
    #[serde(default)]
    pub version: Value,
    #[serde(default)]
    pub source: String,
    #[serde(default)]
    pub auth: AuthCatalog,
    #[serde(default)]
    pub providers: HashMap<String, ProviderConfig>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct AuthCatalog {
    #[serde(default)]
    pub providers: Vec<AuthProviderRule>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ResolvedString {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub value: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub encoding: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub env: Vec<String>,
}

impl ResolvedString {
    pub fn resolve(&self) -> String {
        for k in &self.env {
            if let Ok(v) = std::env::var(k) {
                let t = v.trim();
                if !t.is_empty() {
                    return t.to_string();
                }
            }
        }
        if self.encoding == "base64" && !self.value.is_empty() {
            if let Ok(dec) = base64::engine::general_purpose::STANDARD.decode(&self.value) {
                if let Ok(s) = String::from_utf8(dec) {
                    return s;
                }
            }
        }
        self.value.clone()
    }
}

pub fn resolve_opt_str(r: Option<&ResolvedString>) -> String {
    r.map(ResolvedString::resolve).unwrap_or_default()
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CallbackSpec {
    #[serde(default)]
    pub port: u16,
    #[serde(default)]
    pub path: String,
    #[serde(default)]
    pub hostname: String,
    #[serde(default, rename = "portFallback")]
    pub port_fallback: Option<bool>,
    #[serde(default, rename = "manualOnly")]
    pub manual_only: bool,
    #[serde(default, rename = "redirectUri")]
    pub redirect_uri: Option<ResolvedString>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct TokenRequestSpec {
    #[serde(default)]
    pub url: Option<ResolvedString>,
    #[serde(default)]
    pub body: String,
    #[serde(default, rename = "timeoutMs")]
    pub timeout_ms: u64,
    #[serde(default)]
    pub params: HashMap<String, String>,
    #[serde(default)]
    pub headers: HashMap<String, String>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct FieldSelector {
    #[serde(default)]
    pub path: String,
    #[serde(default)]
    pub literal: String,
    #[serde(default)]
    pub claim: Vec<String>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ExpiresMapping {
    #[serde(default)]
    pub mode: String,
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub path: String,
    #[serde(default, rename = "skewMs")]
    pub skew_ms: i64,
    #[serde(default, rename = "fallbackMs")]
    pub fallback_ms: i64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CredentialMapping {
    #[serde(default)]
    pub access: Option<FieldSelector>,
    #[serde(default)]
    pub refresh: Option<FieldSelector>,
    #[serde(default, rename = "accountId")]
    pub account_id: Option<FieldSelector>,
    #[serde(default)]
    pub email: Option<FieldSelector>,
    #[serde(default, rename = "orgId")]
    pub org_id: Option<FieldSelector>,
    #[serde(default, rename = "orgName")]
    pub org_name: Option<FieldSelector>,
    #[serde(default, rename = "enterpriseUrl")]
    pub enterprise_url: Option<FieldSelector>,
    #[serde(default)]
    pub expires: Option<ExpiresMapping>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct DeviceRespSpec {
    #[serde(default, rename = "userCode")]
    pub user_code: String,
    #[serde(default, rename = "deviceCode")]
    pub device_code: String,
    #[serde(default, rename = "verificationUri")]
    pub verification_uri: String,
    #[serde(default, rename = "verificationUriComplete")]
    pub verification_uri_complete: String,
    #[serde(default)]
    pub interval: String,
    #[serde(default, rename = "expiresIn")]
    pub expires_in: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct UserinfoSpec {
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub email: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct LoginRule {
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub hook: String,
    #[serde(default)]
    pub scopes: Vec<String>,
    #[serde(default, rename = "scopeSeparator")]
    pub scope_separator: String,
    #[serde(default)]
    pub pkce: bool,
    #[serde(default)]
    pub state: String,
    #[serde(default, rename = "authorizeParams")]
    pub authorize_params: HashMap<String, String>,
    #[serde(default, rename = "clientId")]
    pub client_id: Option<ResolvedString>,
    #[serde(default, rename = "clientSecret")]
    pub client_secret: Option<ResolvedString>,
    #[serde(default, rename = "authorizeUrl")]
    pub authorize_url: Option<ResolvedString>,
    #[serde(default, rename = "baseUrl")]
    pub base_url: Option<ResolvedString>,
    #[serde(default)]
    pub instructions: String,
    #[serde(default)]
    pub callback: Option<CallbackSpec>,
    #[serde(default)]
    pub device: Option<TokenRequestSpec>,
    #[serde(default)]
    pub token: Option<TokenRequestSpec>,
    #[serde(default)]
    pub credential: Option<CredentialMapping>,
    #[serde(default)]
    pub response: Option<DeviceRespSpec>,
    #[serde(default)]
    pub userinfo: Option<UserinfoSpec>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct RefreshRule {
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub hook: String,
    #[serde(default)]
    pub require: Vec<String>,
    #[serde(default)]
    pub token: Option<TokenRequestSpec>,
    #[serde(default)]
    pub credential: Option<CredentialMapping>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct EnvRule {
    #[serde(default)]
    pub vars: Vec<String>,
    #[serde(default)]
    pub hook: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct AuthProviderRule {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default, rename = "apiKeyFormat")]
    pub api_key_format: String,
    #[serde(default)]
    pub disabled: String,
    #[serde(default, rename = "loginWarning")]
    pub login_warning: String,
    #[serde(default, rename = "storeCredentialsAs")]
    pub store_credentials_as: String,
    #[serde(default, rename = "orgScopedIdentity")]
    pub org_scoped_identity: bool,
    #[serde(default)]
    pub env: Option<EnvRule>,
    #[serde(default)]
    pub login: Option<LoginRule>,
    #[serde(default)]
    pub refresh: Option<RefreshRule>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SeedConfig {
    #[serde(default)]
    pub models: Vec<SeedModel>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ProviderConfig {
    #[serde(default)]
    pub id: String,
    #[serde(default, rename = "defaultModel")]
    pub default_model: String,
    #[serde(default, rename = "envVars")]
    pub env_vars: Vec<String>,
    #[serde(default)]
    pub seed: Option<SeedConfig>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SeedModel {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub api: String,
    #[serde(default)]
    pub provider: String,
    #[serde(default, rename = "baseUrl")]
    pub base_url: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CustomModelDef {
    #[serde(default)]
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub name: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CustomProviderEntry {
    #[serde(default, alias = "baseUrl")]
    pub base_url: String,
    #[serde(default)]
    pub api: String,
    #[serde(default, alias = "apiKey", skip_serializing)]
    pub api_key: String,
    #[serde(default, alias = "authHeader")]
    pub auth_header: bool,
    #[serde(default, skip_serializing_if = "HashMap::is_empty")]
    pub headers: HashMap<String, String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub models: Vec<CustomModelDef>,
}

#[derive(Debug, Default, Deserialize)]
struct ModelsYamlFile {
    #[serde(default)]
    providers: HashMap<String, CustomProviderEntry>,
}

#[derive(Debug, Clone)]
struct CachedApiKey {
    val: String,
    expires: Instant,
}

pub struct Registry {
    pub catalog: Catalog,
    pub by_id: RwLock<HashMap<String, AuthProviderRule>>,
    pub custom: RwLock<HashMap<String, CustomProviderEntry>>,
    pub omp_dir: String,
    key_cache: Mutex<HashMap<String, CachedApiKey>>,
    key_ttl: Duration,
}

impl Registry {
    pub fn load(omp_agent_dir: &str) -> Result<Self, String> {
        let catalog: Catalog = serde_json::from_str(EMBEDDED_CATALOG_JSON)
            .map_err(|e| format!("parse embedded catalog: {e}"))?;
        let mut by_id = HashMap::with_capacity(catalog.auth.providers.len());
        for p in &catalog.auth.providers {
            by_id.insert(p.id.clone(), p.clone());
        }
        let reg = Self {
            catalog,
            by_id: RwLock::new(by_id),
            custom: RwLock::new(HashMap::new()),
            omp_dir: omp_agent_dir.to_string(),
            key_cache: Mutex::new(HashMap::new()),
            key_ttl: Duration::from_secs(60),
        };
        if !omp_agent_dir.is_empty() {
            reg.load_models_yaml(&Path::new(omp_agent_dir).join("models.yml"));
        }
        Ok(reg)
    }

    fn load_models_yaml(&self, path: &Path) {
        let Ok(raw) = std::fs::read(path) else {
            return;
        };
        let Ok(mf) = serde_yaml::from_slice::<ModelsYamlFile>(&raw) else {
            return;
        };
        let mut custom = self.custom.write().unwrap_or_else(|e| e.into_inner());
        let mut by_id = self.by_id.write().unwrap_or_else(|e| e.into_inner());
        for (id, entry) in mf.providers {
            custom.insert(id.clone(), entry);
            by_id.entry(id.clone()).or_insert_with(|| AuthProviderRule {
                id: id.clone(),
                name: format!("{id} (omp models.yml)"),
                api_key_format: "bearer".to_string(),
                login: Some(LoginRule {
                    kind: "api-key".to_string(),
                    ..Default::default()
                }),
                ..Default::default()
            });
        }
    }

    pub fn register_custom(&self, id: &str, name: &str, entry: CustomProviderEntry) {
        self.custom.write().unwrap_or_else(|e| e.into_inner()).insert(id.to_string(), entry);
        self.by_id.write().unwrap_or_else(|e| e.into_inner()).insert(
            id.to_string(),
            AuthProviderRule {
                id: id.to_string(),
                name: name.to_string(),
                api_key_format: "bearer".to_string(),
                login: Some(LoginRule {
                    kind: "api-key".to_string(),
                    ..Default::default()
                }),
                ..Default::default()
            },
        );
    }

    pub fn get_rule(&self, id: &str) -> Option<AuthProviderRule> {
        self.by_id.read().unwrap_or_else(|e| e.into_inner()).get(id).cloned()
    }

    pub fn has_provider(&self, id: &str) -> bool {
        self.by_id.read().unwrap_or_else(|e| e.into_inner()).contains_key(id)
    }

    pub fn provider_count(&self) -> usize {
        self.by_id.read().unwrap_or_else(|e| e.into_inner()).len()
    }

    pub fn get_custom(&self, id: &str) -> Option<CustomProviderEntry> {
        self.custom.read().unwrap_or_else(|e| e.into_inner()).get(id).cloned()
    }

    pub fn all_custom(&self) -> HashMap<String, CustomProviderEntry> {
        self.custom.read().unwrap_or_else(|e| e.into_inner()).clone()
    }

    pub fn default_base_url_and_api(&self, provider_id: &str) -> (String, String, String) {
        if let Some(custom) = self.get_custom(provider_id) {
            let model = custom
                .models
                .first()
                .map(|m| m.id.clone())
                .unwrap_or_default();
            return (
                custom.base_url.trim_end_matches('/').to_string(),
                custom.api,
                model,
            );
        }
        let mut base_url = String::new();
        let mut api_dialect = String::new();
        let mut default_model = String::new();
        if let Some(pc) = self.catalog.providers.get(provider_id) {
            default_model = pc.default_model.clone();
            if let Some(seed) = &pc.seed {
                if let Some(first) = seed.models.first() {
                    base_url = first.base_url.trim_end_matches('/').to_string();
                    api_dialect = first.api.clone();
                    if default_model.is_empty() {
                        default_model = first.id.clone();
                    }
                }
            }
        }
        match provider_id {
            "anthropic" => {
                if base_url.is_empty() {
                    base_url = "https://api.anthropic.com".to_string();
                }
                api_dialect = "anthropic-messages".to_string();
            }
            "openai" => {
                if base_url.is_empty() {
                    base_url = "https://api.openai.com/v1".to_string();
                }
                if api_dialect.is_empty() {
                    api_dialect = "openai-responses".to_string();
                }
            }
            "openai-codex" => {
                if base_url.is_empty() {
                    base_url = "https://chatgpt.com/backend-api/codex".to_string();
                }
                api_dialect = "openai-codex-responses".to_string();
            }
            "openrouter" => {
                if base_url.is_empty() {
                    base_url = "https://openrouter.ai/api/v1".to_string();
                }
                if api_dialect.is_empty() {
                    api_dialect = "openai-completions".to_string();
                }
            }
            "google" => {
                if base_url.is_empty() {
                    base_url = "https://generativelanguage.googleapis.com/v1beta".to_string();
                }
                if api_dialect.is_empty() {
                    api_dialect = "google-generative-ai".to_string();
                }
            }
            _ => {}
        }
        (base_url, api_dialect, default_model)
    }

    pub fn resolve_custom_api_key(&self, raw: &str) -> Result<String, String> {
        let spec = raw.trim();
        if spec.is_empty() {
            return Ok(String::new());
        }
        if let Some(rest) = spec.strip_prefix('!') {
            {
                let cache = self.key_cache.lock().unwrap_or_else(|e| e.into_inner());
                if let Some(hit) = cache.get(spec) {
                    if Instant::now() < hit.expires {
                        return Ok(hit.val.clone());
                    }
                }
            }
            let cmdline = rest.trim();
            let cwd = if !self.omp_dir.is_empty() && Path::new(&self.omp_dir).is_dir() {
                Some(Path::new(&self.omp_dir))
            } else {
                None
            };
            let val = run_custom_key_command(cmdline, cwd, Duration::from_secs(10))?;
            if !val.is_empty() {
                let mut cache = self.key_cache.lock().unwrap_or_else(|e| e.into_inner());
                cache.insert(
                    spec.to_string(),
                    CachedApiKey {
                        val: val.clone(),
                        expires: Instant::now() + self.key_ttl,
                    },
                );
            }
            return Ok(val);
        }
        if let Ok(v) = std::env::var(spec) {
            let t = v.trim();
            if !t.is_empty() {
                return Ok(t.to_string());
            }
        }
        if is_env_var_name(spec) {
            return Ok(String::new());
        }
        Ok(spec.to_string())
    }

    pub fn env_vars_for_provider(&self, provider_id: &str) -> Vec<String> {
        let mut seen = HashSet::new();
        let mut out = Vec::new();
        let mut add = |list: &[String]| {
            for v in list {
                if !v.is_empty() && seen.insert(v.clone()) {
                    out.push(v.clone());
                }
            }
        };
        if let Some(p) = self.get_rule(provider_id) {
            if let Some(env) = &p.env {
                add(&env.vars);
            }
        }
        if let Some(pc) = self.catalog.providers.get(provider_id) {
            add(&pc.env_vars);
        }
        if let Some(custom) = self.get_custom(provider_id) {
            if is_env_var_name(&custom.api_key) {
                add(&[custom.api_key]);
            }
        }
        out
    }

    pub fn all_provider_ids(&self) -> Vec<String> {
        let mut ids: Vec<String> = self.by_id.read().unwrap_or_else(|e| e.into_inner()).keys().cloned().collect();
        ids.sort();
        ids
    }
}

pub fn is_env_var_name(s: &str) -> bool {
    if s.is_empty() {
        return false;
    }
    for (i, ch) in s.chars().enumerate() {
        if ch == '_' || ch.is_ascii_uppercase() || (i > 0 && ch.is_ascii_digit()) {
            continue;
        }
        return false;
    }
    true
}

fn run_custom_key_command(
    cmdline: &str,
    cwd: Option<&Path>,
    timeout: Duration,
) -> Result<String, String> {
    #[cfg(windows)]
    let mut cmd = {
        use std::os::windows::process::CommandExt;
        let mut c = Command::new("cmd");
        c.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
        c.args(["/D", "/S", "/C"]).raw_arg(format!("\"{cmdline}\""));
        c
    };
    #[cfg(not(windows))]
    let mut cmd = {
        let mut c = Command::new("sh");
        c.args(["-c", cmdline]);
        c
    };
    cmd.stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    if let Some(dir) = cwd {
        cmd.current_dir(dir);
    }
    let mut child = cmd
        .spawn()
        .map_err(|e| format!("resolve custom apiKey command: {e}"))?;
    let out_reader = child.stdout.take().map(|mut s| {
        std::thread::spawn(move || {
            use std::io::Read;
            let mut buf = Vec::new();
            let _ = s.by_ref().take(64 * 1024).read_to_end(&mut buf);
            buf
        })
    });
    let err_reader = child.stderr.take().map(|mut s| {
        std::thread::spawn(move || {
            use std::io::Read;
            let mut buf = Vec::new();
            let _ = s.by_ref().take(64 * 1024).read_to_end(&mut buf);
            buf
        })
    });
    let deadline = Instant::now() + timeout;
    let status = loop {
        match child.try_wait() {
            Ok(Some(st)) => break st,
            Ok(None) => {
                if Instant::now() >= deadline {
                    let pid = child.id();
                    let _ = child.kill();
                    dmb_core::process::kill_process_tree(pid);
                    let _ = child.wait();
                    return Err(format!(
                        "resolve custom apiKey command timed out after {}s",
                        timeout.as_secs()
                    ));
                }
                std::thread::sleep(Duration::from_millis(20));
            }
            Err(e) => {
                let _ = child.kill();
                let _ = child.wait();
                return Err(format!("wait custom apiKey command: {e}"));
            }
        }
    };
    let stdout_bytes = out_reader.and_then(|h| h.join().ok()).unwrap_or_default();
    let _stderr_bytes = err_reader.and_then(|h| h.join().ok()).unwrap_or_default();
    if !status.success() {
        return Err(format!("resolve custom apiKey command exited with {status}"));
    }
    Ok(String::from_utf8_lossy(&stdout_bytes).trim().to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn custom_key_command_respects_timeout_and_returns_stdout() {
        let ok = run_custom_key_command("echo secret-key-42", None, Duration::from_secs(5))
            .expect("fast command succeeds");
        assert_eq!(ok, "secret-key-42");

        let slow_cmd = if cfg!(windows) {
            "ping -n 6 127.0.0.1 >nul"
        } else {
            "sleep 5"
        };
        let start = Instant::now();
        let err = run_custom_key_command(slow_cmd, None, Duration::from_millis(300))
            .expect_err("slow command must time out");
        assert!(err.contains("timed out"), "got: {err}");
        assert!(start.elapsed() < Duration::from_secs(4));
    }
}
