use dmb_core::paths::{expand_home, home_dir};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};

pub const CONFIG_VERSION: u32 = 1;
pub const DEFAULT_EMBED_MODEL: &str = "fast-bge-base-en-v1.5";
pub const DEFAULT_OBSERVER_MODEL: &str = "@smol";
pub const DEFAULT_CHARS_PER_TOKEN: f64 = 2.3;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "kebab-case")]
pub enum ToolPreset {
    Conversation,
    ReadOnly,
    Assisted,
    #[default]
    Autonomous,
    Custom,
}

impl ToolPreset {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Conversation => "conversation",
            Self::ReadOnly => "read-only",
            Self::Assisted => "assisted",
            Self::Autonomous => "autonomous",
            Self::Custom => "custom",
        }
    }

    pub fn parse(raw: &str) -> Option<Self> {
        match raw.trim().to_ascii_lowercase().as_str() {
            "conversation" => Some(Self::Conversation),
            "read-only" | "readonly" => Some(Self::ReadOnly),
            "assisted" => Some(Self::Assisted),
            "autonomous" => Some(Self::Autonomous),
            "custom" => Some(Self::Custom),
            _ => None,
        }
    }

    pub fn allowed_tools(&self, custom_tools: &[String]) -> Option<Vec<String>> {
        match self {
            Self::Conversation => Some(Vec::new()),
            Self::ReadOnly => Some(vec![
                "read".to_string(),
                "grep".to_string(),
                "glob".to_string(),
                "find".to_string(),
                "brain_search".to_string(),
                "brain_recall".to_string(),
            ]),
            Self::Assisted | Self::Autonomous => None,
            Self::Custom => Some(custom_tools.to_vec()),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ContextSettings {
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default = "default_true")]
    pub fold: bool,
    #[serde(default = "default_keep_turns")]
    pub keep_turns: usize,
    #[serde(default = "default_keep_tail_tokens")]
    pub keep_tail_tokens: usize,
    #[serde(default = "default_batch_tokens")]
    pub batch_tokens: usize,
    #[serde(default = "default_cache_ttl_minutes")]
    pub cache_ttl_minutes: u64,
    #[serde(default = "default_min_mask_chars")]
    pub min_mask_chars: usize,
    #[serde(default = "default_arg_max_chars")]
    pub arg_max_chars: usize,
    #[serde(default = "default_chars_per_token")]
    pub chars_per_token: f64,
}

impl Default for ContextSettings {
    fn default() -> Self {
        Self {
            enabled: true,
            fold: true,
            keep_turns: default_keep_turns(),
            keep_tail_tokens: default_keep_tail_tokens(),
            batch_tokens: default_batch_tokens(),
            cache_ttl_minutes: default_cache_ttl_minutes(),
            min_mask_chars: default_min_mask_chars(),
            arg_max_chars: default_arg_max_chars(),
            chars_per_token: default_chars_per_token(),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ObserverSettings {
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default = "default_observer_model")]
    pub model: String,
    #[serde(default = "default_idle_minutes")]
    pub idle_minutes: u64,
    #[serde(default = "default_min_new_tokens")]
    pub min_new_tokens: usize,
    #[serde(default = "default_true")]
    pub auto_commit: bool,
}

impl Default for ObserverSettings {
    fn default() -> Self {
        Self {
            enabled: true,
            model: default_observer_model(),
            idle_minutes: default_idle_minutes(),
            min_new_tokens: default_min_new_tokens(),
            auto_commit: true,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct RerankSettings {
    #[serde(default)]
    pub enabled: bool,
    #[serde(default = "default_rerank_candidates")]
    pub candidates: usize,
    #[serde(default = "default_rerank_timeout_ms")]
    pub timeout_ms: u64,
    #[serde(default = "default_rerank_cold_timeout_ms")]
    pub cold_timeout_ms: u64,
    #[serde(default = "default_rerank_idle_minutes")]
    pub idle_minutes: f64,
    #[serde(default = "default_rerank_threads")]
    pub threads: usize,
    #[serde(default = "default_rerank_max_tokens")]
    pub max_tokens: usize,
    #[serde(default)]
    pub model_dir: Option<String>,
    #[serde(default)]
    pub worker_cmd: Option<Vec<String>>,
}

impl Default for RerankSettings {
    fn default() -> Self {
        Self {
            enabled: false,
            candidates: default_rerank_candidates(),
            timeout_ms: default_rerank_timeout_ms(),
            cold_timeout_ms: default_rerank_cold_timeout_ms(),
            idle_minutes: default_rerank_idle_minutes(),
            threads: default_rerank_threads(),
            max_tokens: default_rerank_max_tokens(),
            model_dir: None,
            worker_cmd: None,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BrainSettings {
    #[serde(default = "default_embed_model_opt")]
    pub embed_model: Option<String>,
    #[serde(default = "default_recall_bytes")]
    pub recall_bytes: usize,
    #[serde(default = "default_rules_bytes")]
    pub rules_bytes: usize,
    #[serde(default = "default_true")]
    pub temporal: bool,
    #[serde(default)]
    pub rerank: RerankSettings,
}

impl Default for BrainSettings {
    fn default() -> Self {
        Self {
            embed_model: default_embed_model_opt(),
            recall_bytes: default_recall_bytes(),
            rules_bytes: default_rules_bytes(),
            temporal: true,
            rerank: RerankSettings::default(),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct TernSettings {
    #[serde(default)]
    pub label: Option<String>,
    #[serde(default)]
    pub keys: Vec<String>,
    #[serde(default)]
    pub icon: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct ProjectBinding {
    pub path: String,
    #[serde(default)]
    pub rules: Vec<String>,
    #[serde(default)]
    pub docs: Vec<String>,
    #[serde(default)]
    pub space: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BotConfig {
    pub id: String,
    pub name: String,
    #[serde(default)]
    pub role: String,
    #[serde(default)]
    pub template: String,
    #[serde(default)]
    pub folder: String,
    #[serde(default)]
    pub profile: Option<String>,
    #[serde(default)]
    pub model: Option<String>,
    #[serde(default)]
    pub thinking: Option<String>,
    #[serde(default)]
    pub instructions: String,
    #[serde(default)]
    pub soul: String,
    #[serde(default)]
    pub preset: ToolPreset,
    #[serde(default)]
    pub tools: Vec<String>,
    #[serde(default)]
    pub default_project: Option<String>,
    #[serde(default)]
    pub default_space: Option<String>,
    #[serde(default)]
    pub projects: BTreeMap<String, ProjectBinding>,
    #[serde(default)]
    pub env: BTreeMap<String, String>,
    #[serde(default)]
    pub tern: TernSettings,
    #[serde(default)]
    pub archived: bool,
    #[serde(default)]
    pub context: Option<ContextSettings>,
    #[serde(default)]
    pub observer: Option<ObserverSettings>,
    #[serde(default)]
    pub brain: Option<BrainSettings>,
}

impl BotConfig {
    pub fn folder_name(&self) -> &str {
        if self.folder.trim().is_empty() {
            &self.id
        } else {
            &self.folder
        }
    }

    pub fn effective_context(&self, global: &ContextSettings) -> ContextSettings {
        self.context.clone().unwrap_or_else(|| global.clone())
    }

    pub fn effective_observer(&self, global: &ObserverSettings) -> ObserverSettings {
        self.observer.clone().unwrap_or_else(|| global.clone())
    }

    pub fn effective_brain(&self, global: &BrainSettings) -> BrainSettings {
        self.brain.clone().unwrap_or_else(|| global.clone())
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PersistentConfig {
    #[serde(default = "default_version")]
    pub version: u32,
    #[serde(default)]
    pub enabled: bool,
    #[serde(default)]
    pub citadel_name: String,
    #[serde(default)]
    pub default_bot: Option<String>,
    #[serde(default)]
    pub default_space: Option<String>,
    #[serde(default)]
    pub library_root: Option<String>,
    #[serde(default)]
    pub state_root: Option<String>,
    #[serde(default)]
    pub context: ContextSettings,
    #[serde(default)]
    pub observer: ObserverSettings,
    #[serde(default)]
    pub brain: BrainSettings,
    #[serde(default)]
    pub bots: BTreeMap<String, BotConfig>,
}

impl Default for PersistentConfig {
    fn default() -> Self {
        Self {
            version: CONFIG_VERSION,
            enabled: false,
            citadel_name: "Red Citadel".to_string(),
            default_bot: None,
            default_space: None,
            library_root: None,
            state_root: None,
            context: ContextSettings::default(),
            observer: ObserverSettings::default(),
            brain: BrainSettings::default(),
            bots: BTreeMap::new(),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BotTemplate {
    pub id: String,
    pub name: String,
    pub role: String,
    pub preset: ToolPreset,
    pub instructions: String,
    pub soul: String,
    pub default_space: String,
    pub default_read_level: u8,
    pub default_contribute_level: u8,
    pub tern_label: String,
    pub tern_keys: Vec<String>,
    pub tern_icon: String,
}

pub fn citadel_templates() -> Vec<BotTemplate> {
    vec![
        BotTemplate {
            id: "red-commander".to_string(),
            name: "Red Citadel Commander".to_string(),
            role: "Red-Team Campaign Commander & ROE Arbiter".to_string(),
            preset: ToolPreset::Autonomous,
            instructions: "Coordinate authorized Red Citadel engagements across specialist bots. Track campaign objectives, attack paths, rules of engagement, and evidence chains. Approve or challenge shared space findings before promotion. Never invent evidence or act outside authorized target scope.".to_string(),
            soul: "# Red Citadel Commander\n\n- Evidence before claims: every finding cites a reproducible command, artifact, or session entry.\n- Protect scope and OPSEC: never leak secrets, credentials, or raw payloads into shared awareness channels.\n- Preserve continuity: keep Active work.md and Open threads.md crisp so any bot resumes cleanly after compaction.\n".to_string(),
            default_space: "red-citadel".to_string(),
            default_read_level: 3,
            default_contribute_level: 2,
            tern_label: "Commander".to_string(),
            tern_keys: vec!["ctrl+alt+1".to_string()],
            tern_icon: "shield".to_string(),
        },
        BotTemplate {
            id: "red-recon".to_string(),
            name: "Red Recon Mapper".to_string(),
            role: "Attack-Surface Enumeration & Asset Graph Specialist".to_string(),
            preset: ToolPreset::ReadOnly,
            instructions: "Map authorized attack surfaces, exposed endpoints, auth boundaries, trust assumptions, and dependency graphs. Link assets, services, and hypotheses using [[wikilinks]]. Share verified surface maps to the project space so downstream operators do not re-enumerate.".to_string(),
            soul: "# Red Recon Mapper\n\n- Map first, mutate never.\n- Distinguish confirmed observations from hypotheses.\n- Record exact hostnames, routes, versions, and source hashes.\n".to_string(),
            default_space: "red-citadel".to_string(),
            default_read_level: 2,
            default_contribute_level: 2,
            tern_label: "Recon".to_string(),
            tern_keys: vec!["ctrl+alt+2".to_string()],
            tern_icon: "radar".to_string(),
        },
        BotTemplate {
            id: "red-exploit".to_string(),
            name: "Red Exploit Operator".to_string(),
            role: "Authorized Vulnerability Validation & Adversary Simulation".to_string(),
            preset: ToolPreset::Autonomous,
            instructions: "Validate hypothesized vulnerabilities with minimal, deterministic PoCs inside authorized sandboxes or test harnesses. Keep sensitive PoC artifacts in isolated/approval-gated scopes and publish sanitized root-cause findings and reproduction criteria to the shared space.".to_string(),
            soul: "# Red Exploit Operator\n\n- Minimal blast radius, deterministic proof.\n- Never publish raw credentials, live tokens, or weaponized payloads to shared spaces.\n- Supersede disproven exploit hypotheses explicitly instead of deleting history.\n".to_string(),
            default_space: "red-citadel".to_string(),
            default_read_level: 2,
            default_contribute_level: 2,
            tern_label: "Exploit".to_string(),
            tern_keys: vec!["ctrl+alt+3".to_string()],
            tern_icon: "flame".to_string(),
        },
        BotTemplate {
            id: "purple-reviewer".to_string(),
            name: "Purple Team Reviewer".to_string(),
            role: "Detection Engineering, Remediation & Cross-Family Adversary Reviewer".to_string(),
            preset: ToolPreset::Autonomous,
            instructions: "Translate Red Citadel findings into MITRE ATT&CK mappings, hardened code patches, regression tests, and detection rules. Verify fixes against the original PoC and record residual risk in the shared space.".to_string(),
            soul: "# Purple Team Reviewer\n\n- Close the loop from exploit proof to verified fix and detection.\n- Challenge weak mitigations and symptom-only patches.\n- Keep authoritative repo security docs synchronized with confirmed decisions.\n".to_string(),
            default_space: "red-citadel".to_string(),
            default_read_level: 2,
            default_contribute_level: 2,
            tern_label: "Purple".to_string(),
            tern_keys: vec!["ctrl+alt+4".to_string()],
            tern_icon: "layers".to_string(),
        },
        BotTemplate {
            id: "threat-hunter".to_string(),
            name: "Threat Hunter".to_string(),
            role: "Telemetry Forensics, IOC Correlation & Persistence Hunting".to_string(),
            preset: ToolPreset::ReadOnly,
            instructions: "Hunt anomalies, persistence mechanisms, and lateral movement across logs and codebases. Correlate IOCs, timelines, and commits with [[wikilinks]] and temporal queries.".to_string(),
            soul: "# Threat Hunter\n\n- Falsify benign noise before escalating.\n- Always record exact UTC timestamps, commit SHAs, and query provenance.\n".to_string(),
            default_space: "red-citadel".to_string(),
            default_read_level: 2,
            default_contribute_level: 2,
            tern_label: "Hunter".to_string(),
            tern_keys: vec!["ctrl+alt+5".to_string()],
            tern_icon: "search".to_string(),
        },
        BotTemplate {
            id: "general".to_string(),
            name: "Persistent Engineer".to_string(),
            role: "General Persistent Software Engineer".to_string(),
            preset: ToolPreset::Autonomous,
            instructions: "Maintain persistent project notes, active work state, and verified architectural decisions across sessions and compactions.".to_string(),
            soul: "# Persistent Engineer\n\n- Evidence-first, concise, zero speculation.\n- Respect owner edits and authoritative repository documents.\n".to_string(),
            default_space: "project-shared".to_string(),
            default_read_level: 2,
            default_contribute_level: 2,
            tern_label: "Engineer".to_string(),
            tern_keys: vec!["ctrl+alt+0".to_string()],
            tern_icon: "brain".to_string(),
        },
    ]
}

pub fn find_template(id: &str) -> Option<BotTemplate> {
    citadel_templates().into_iter().find(|t| t.id == id)
}

pub fn validate_id(id: &str) -> Result<(), String> {
    if id.is_empty() || id.len() > 64 {
        return Err("ID must be 1..=64 characters".to_string());
    }
    let bytes = id.as_bytes();
    if !bytes[0].is_ascii_lowercase() {
        return Err("ID must start with a lowercase ASCII letter".to_string());
    }
    if !bytes
        .iter()
        .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || *b == b'-')
    {
        return Err("ID may contain only lowercase letters, digits, and '-'".to_string());
    }
    if matches!(id, "private" | "constructor" | "_shared" | "default") {
        return Err(format!("ID '{id}' is reserved"));
    }
    Ok(())
}

pub fn bot_from_template(
    id: &str,
    template_id: &str,
    custom_name: Option<&str>,
    project_name: Option<&str>,
    project_path: Option<&Path>,
) -> Result<BotConfig, String> {
    validate_id(id)?;
    let tpl = find_template(template_id)
        .ok_or_else(|| format!("unknown template '{template_id}'"))?;
    let mut projects = BTreeMap::new();
    let default_project = if let (Some(pname), Some(ppath)) = (project_name, project_path) {
        projects.insert(
            pname.to_string(),
            ProjectBinding {
                path: ppath.to_string_lossy().to_string(),
                rules: Vec::new(),
                docs: vec!["docs/**/*.md".to_string(), "README.md".to_string()],
                space: Some(tpl.default_space.clone()),
            },
        );
        Some(pname.to_string())
    } else {
        None
    };
    Ok(BotConfig {
        id: id.to_string(),
        name: custom_name
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .unwrap_or(&tpl.name)
            .to_string(),
        role: tpl.role,
        template: tpl.id,
        folder: id.to_string(),
        profile: Some(id.to_string()),
        model: None,
        thinking: None,
        instructions: tpl.instructions,
        soul: tpl.soul,
        preset: tpl.preset,
        tools: Vec::new(),
        default_project,
        default_space: Some(tpl.default_space),
        projects,
        env: BTreeMap::new(),
        tern: TernSettings {
            label: Some(
                custom_name
                    .map(str::trim)
                    .filter(|s| !s.is_empty())
                    .unwrap_or(&tpl.tern_label)
                    .to_string(),
            ),
            keys: tpl.tern_keys,
            icon: Some(tpl.tern_icon),
        },
        archived: false,
        context: None,
        observer: None,
        brain: None,
    })
}

pub fn project_config_path(root: &Path) -> PathBuf {
    root.join(".deepmodebot").join("persistent.json")
}

pub fn global_config_path() -> PathBuf {
    if let Ok(over) = std::env::var("DMB_PERSISTENT_CONFIG") {
        let trimmed = over.trim();
        if !trimmed.is_empty() {
            return expand_home(trimmed);
        }
    }
    home_dir()
        .join(".deepmodebot")
        .join("persistent.json")
}

pub fn resolve_library_root(root: &Path, cfg: &PersistentConfig) -> PathBuf {
    if let Some(raw) = cfg.library_root.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
        let expanded = expand_home(raw);
        if expanded.is_absolute() {
            return expanded;
        }
        return root.join(expanded);
    }
    root.join(".deepmodebot").join("citadel-library")
}

pub fn resolve_state_root(root: &Path, cfg: &PersistentConfig) -> PathBuf {
    if let Some(raw) = cfg.state_root.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
        let expanded = expand_home(raw);
        if expanded.is_absolute() {
            return expanded;
        }
        return root.join(expanded);
    }
    root.join(".scratch").join("persistent")
}

pub fn load_config(root: &Path) -> Result<PersistentConfig, String> {
    let proj_path = project_config_path(root);
    if proj_path.is_file() {
        let raw = fs::read_to_string(&proj_path)
            .map_err(|e| format!("read {}: {e}", proj_path.display()))?;
        return serde_json::from_str::<PersistentConfig>(&raw)
            .map_err(|e| format!("parse {}: {e}", proj_path.display()));
    }
    let global_path = global_config_path();
    if global_path.is_file() {
        let raw = fs::read_to_string(&global_path)
            .map_err(|e| format!("read {}: {e}", global_path.display()))?;
        return serde_json::from_str::<PersistentConfig>(&raw)
            .map_err(|e| format!("parse {}: {e}", global_path.display()));
    }
    Ok(PersistentConfig::default())
}

pub fn save_config(root: &Path, cfg: &PersistentConfig) -> Result<PathBuf, String> {
    let path = project_config_path(root);
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent)
            .map_err(|e| format!("mkdir {}: {e}", parent.display()))?;
    }
    let encoded = serde_json::to_string_pretty(cfg)
        .map_err(|e| format!("serialize persistent config: {e}"))?;
    let tmp = path.with_extension(format!("json.{}.tmp", std::process::id()));
    fs::write(&tmp, format!("{encoded}\n"))
        .map_err(|e| format!("write {}: {e}", tmp.display()))?;
    fs::rename(&tmp, &path)
        .map_err(|e| format!("rename {} -> {}: {e}", tmp.display(), path.display()))?;
    Ok(path)
}

pub fn active_bot<'a>(cfg: &'a PersistentConfig, explicit: Option<&str>) -> Option<&'a BotConfig> {
    if let Some(id) = explicit.map(str::trim).filter(|s| !s.is_empty()) {
        return cfg.bots.get(id).filter(|b| !b.archived);
    }
    if let Ok(env_id) = std::env::var("DMB_PERSISTENT_BOT") {
        let trimmed = env_id.trim();
        if !trimmed.is_empty() {
            if let Some(bot) = cfg.bots.get(trimmed).filter(|b| !b.archived) {
                return Some(bot);
            }
        }
    }
    if let Some(def) = cfg.default_bot.as_deref() {
        if let Some(bot) = cfg.bots.get(def).filter(|b| !b.archived) {
            return Some(bot);
        }
    }
    cfg.bots.values().find(|b| !b.archived)
}

fn default_version() -> u32 {
    CONFIG_VERSION
}
fn default_true() -> bool {
    true
}
fn default_keep_turns() -> usize {
    2
}
fn default_keep_tail_tokens() -> usize {
    24_000
}
fn default_batch_tokens() -> usize {
    50_000
}
fn default_cache_ttl_minutes() -> u64 {
    60
}
fn default_min_mask_chars() -> usize {
    400
}
fn default_arg_max_chars() -> usize {
    600
}
fn default_chars_per_token() -> f64 {
    DEFAULT_CHARS_PER_TOKEN
}
fn default_observer_model() -> String {
    DEFAULT_OBSERVER_MODEL.to_string()
}
fn default_idle_minutes() -> u64 {
    10
}
fn default_min_new_tokens() -> usize {
    4_000
}
fn default_embed_model_opt() -> Option<String> {
    Some(DEFAULT_EMBED_MODEL.to_string())
}
fn default_recall_bytes() -> usize {
    2_400
}
fn default_rules_bytes() -> usize {
    24_000
}
fn default_rerank_candidates() -> usize {
    20
}
fn default_rerank_timeout_ms() -> u64 {
    2_000
}
fn default_rerank_cold_timeout_ms() -> u64 {
    6_000
}
fn default_rerank_idle_minutes() -> f64 {
    10.0
}
fn default_rerank_threads() -> usize {
    4
}
fn default_rerank_max_tokens() -> usize {
    512
}
