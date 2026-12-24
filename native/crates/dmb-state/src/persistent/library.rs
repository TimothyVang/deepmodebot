use chrono::{DateTime, Utc};
use dmb_core::crypto::sha256_hex;
use dmb_core::process::run_cmd_with_timeout;
use regex::Regex;
use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::LazyLock;
use std::time::{Duration, Instant};

pub const GIT_FACTS_BUDGET_MS: u64 = 4_000;
pub const GIT_FACTS_MAX_SHAS: usize = 24;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum MemoryKind {
    Preference,
    Routine,
    Goal,
    Context,
    Episode,
    Decision,
    Lesson,
    Rejected,
    Finding,
    Ioc,
    Ttp,
}

impl MemoryKind {
    pub fn parse(raw: &str) -> Option<Self> {
        match raw.trim().to_ascii_lowercase().as_str() {
            "preference" => Some(Self::Preference),
            "routine" => Some(Self::Routine),
            "goal" => Some(Self::Goal),
            "context" => Some(Self::Context),
            "episode" => Some(Self::Episode),
            "decision" => Some(Self::Decision),
            "lesson" => Some(Self::Lesson),
            "rejected" => Some(Self::Rejected),
            "finding" => Some(Self::Finding),
            "ioc" => Some(Self::Ioc),
            "ttp" => Some(Self::Ttp),
            _ => None,
        }
    }

    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Preference => "preference",
            Self::Routine => "routine",
            Self::Goal => "goal",
            Self::Context => "context",
            Self::Episode => "episode",
            Self::Decision => "decision",
            Self::Lesson => "lesson",
            Self::Rejected => "rejected",
            Self::Finding => "finding",
            Self::Ioc => "ioc",
            Self::Ttp => "ttp",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum MemoryBasis {
    OwnerExplicit,
    OwnerConfirmed,
    Observed,
}

impl MemoryBasis {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::OwnerExplicit => "owner-explicit",
            Self::OwnerConfirmed => "owner-confirmed",
            Self::Observed => "observed",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum MemoryState {
    Candidate,
    Active,
    Conflicted,
    Superseded,
    Withdrawn,
    Unsupported,
}

impl MemoryState {
    pub fn parse(raw: &str) -> Option<Self> {
        match raw.trim().to_ascii_lowercase().as_str() {
            "candidate" => Some(Self::Candidate),
            "active" => Some(Self::Active),
            "conflicted" => Some(Self::Conflicted),
            "superseded" => Some(Self::Superseded),
            "withdrawn" => Some(Self::Withdrawn),
            "unsupported" => Some(Self::Unsupported),
            _ => None,
        }
    }

    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Candidate => "candidate",
            Self::Active => "active",
            Self::Conflicted => "conflicted",
            Self::Superseded => "superseded",
            Self::Withdrawn => "withdrawn",
            Self::Unsupported => "unsupported",
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct MemoryFrontMatter {
    pub id: String,
    pub kind: MemoryKind,
    pub basis: MemoryBasis,
    pub state: MemoryState,
    pub scope: String,
    pub created: String,
    pub updated: String,
    #[serde(default)]
    pub supersedes: Vec<String>,
    #[serde(default)]
    pub sources: Vec<String>,
    #[serde(default)]
    pub about: Vec<String>,
    #[serde(default)]
    pub quote: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct MemoryNote {
    pub rel_path: String,
    pub front_matter: MemoryFrontMatter,
    pub body: String,
    pub content_hash: String,
    pub owner_edited: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct MarkdownDoc {
    pub rel_path: String,
    pub front_matter_raw: Option<String>,
    pub body: String,
    pub content_hash: String,
}

#[derive(Debug, Clone)]
pub struct Library {
    pub root: PathBuf,
    pub state_dir: PathBuf,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
struct WriteHashes {
    v: u32,
    files: BTreeMap<String, String>,
}

impl Library {
    pub fn new(root: PathBuf, state_dir: PathBuf) -> Self {
        Self { root, state_dir }
    }

    pub fn ensure_scaffold(
        &self,
        bot_folder: &str,
        bot_name: &str,
        soul: &str,
        projects: &[String],
    ) -> Result<(), String> {
        fs::create_dir_all(&self.root)
            .map_err(|e| format!("mkdir {}: {e}", self.root.display()))?;
        fs::create_dir_all(&self.state_dir)
            .map_err(|e| format!("mkdir {}: {e}", self.state_dir.display()))?;

        let shared_owner = "_shared/Owner.md";
        if !self.abs_path(shared_owner).exists() {
            self.write_raw_if_missing(
                shared_owner,
                "# Owner Preferences\n\nPreferences that apply to every persistent bot in this Citadel.\n",
            )?;
        }
        let gi = self.root.join(".gitignore");
        if !gi.exists() {
            let _ = fs::write(&gi, ".persistent/\n*.sqlite\n*.sqlite-wal\n*.sqlite-shm\n");
        }

        let bot_dir = self.root.join(bot_folder);
        for sub in ["Memory", "Projects", "Sessions"] {
            fs::create_dir_all(bot_dir.join(sub))
                .map_err(|e| format!("mkdir {}/{sub}: {e}", bot_dir.display()))?;
        }
        let soul_rel = format!("{bot_folder}/SOUL.md");
        if !self.abs_path(&soul_rel).exists() {
            let body = if soul.trim().is_empty() {
                format!("# {bot_name}\n\nPersistent bot identity.\n")
            } else {
                soul.to_string()
            };
            self.write_raw_if_missing(&soul_rel, &body)?;
        }
        let inbox_rel = format!("{bot_folder}/Inbox.md");
        if !self.abs_path(&inbox_rel).exists() {
            self.write_raw_if_missing(
                &inbox_rel,
                "# Inbox\n\nDrop quick instructions or targets here; read on the next turn.\n",
            )?;
        }
        for project in projects {
            let pdir = bot_dir.join("Projects").join(sanitize_segment(project));
            fs::create_dir_all(pdir.join("Log"))
                .map_err(|e| format!("mkdir {}: {e}", pdir.display()))?;
            let ov = format!("{bot_folder}/Projects/{}/Overview.md", sanitize_segment(project));
            if !self.abs_path(&ov).exists() {
                self.write_raw_if_missing(
                    &ov,
                    &format!("# {project}\n\nProject overview for {bot_name}.\n"),
                )?;
            }
        }
        Ok(())
    }

    pub fn abs_path(&self, rel: &str) -> PathBuf {
        self.root.join(rel.replace('/', std::path::MAIN_SEPARATOR_STR))
    }

    fn hashes_path(&self) -> PathBuf {
        self.state_dir.join("writer-hashes.json")
    }

    fn load_hashes(&self) -> WriteHashes {
        fs::read_to_string(self.hashes_path())
            .ok()
            .and_then(|s| serde_json::from_str::<WriteHashes>(&s).ok())
            .unwrap_or(WriteHashes {
                v: 1,
                files: BTreeMap::new(),
            })
    }

    fn save_hashes(&self, hashes: &WriteHashes) -> Result<(), String> {
        fs::create_dir_all(&self.state_dir)
            .map_err(|e| format!("mkdir {}: {e}", self.state_dir.display()))?;
        let path = self.hashes_path();
        let tmp = path.with_extension(format!("json.{}.tmp", std::process::id()));
        let raw = serde_json::to_string_pretty(hashes)
            .map_err(|e| format!("serialize hashes: {e}"))?;
        fs::write(&tmp, format!("{raw}\n")).map_err(|e| format!("write {}: {e}", tmp.display()))?;
        fs::rename(&tmp, &path).map_err(|e| format!("rename {}: {e}", path.display()))?;
        Ok(())
    }

    pub fn is_owner_edited(&self, rel: &str) -> bool {
        let abs = self.abs_path(rel);
        let Ok(bytes) = fs::read(&abs) else {
            return false;
        };
        let hashes = self.load_hashes();
        let key = normalize_rel(rel);
        match hashes.files.get(&key) {
            Some(recorded) => sha256_hex(&bytes) != *recorded,
            None => false,
        }
    }

    fn write_raw_if_missing(&self, rel: &str, content: &str) -> Result<(), String> {
        let abs = self.abs_path(rel);
        if abs.exists() {
            return Ok(());
        }
        self.write_agent_file(rel, content, true)
    }

    /// Atomic write respecting owner-edit-wins. Returns Err if owner modified the file since
    /// the last agent write unless `force_owner_override` is true (owner-explicit CLI edit).
    pub fn write_agent_file(
        &self,
        rel: &str,
        content: &str,
        force_owner_override: bool,
    ) -> Result<(), String> {
        let key = normalize_rel(rel);
        if !force_owner_override && self.is_owner_edited(&key) {
            return Err(format!(
                "owner-edited note '{key}' cannot be overwritten by automated writer; owner edits win"
            ));
        }
        let abs = self.abs_path(&key);
        if let Some(parent) = abs.parent() {
            fs::create_dir_all(parent)
                .map_err(|e| format!("mkdir {}: {e}", parent.display()))?;
        }
        let tmp = abs.with_extension(format!("md.{}.tmp", std::process::id()));
        fs::write(&tmp, content.as_bytes())
            .map_err(|e| format!("write {}: {e}", tmp.display()))?;
        fs::rename(&tmp, &abs).map_err(|e| format!("rename {}: {e}", abs.display()))?;
        let digest = sha256_hex(content.as_bytes());
        let mut hashes = self.load_hashes();
        hashes.v = 1;
        hashes.files.insert(key, digest);
        self.save_hashes(&hashes)?;
        Ok(())
    }

    pub fn read_doc(&self, rel: &str) -> Option<MarkdownDoc> {
        let key = normalize_rel(rel);
        let raw = fs::read_to_string(self.abs_path(&key)).ok()?;
        let hash = sha256_hex(raw.as_bytes());
        let (fm, body) = split_front_matter(&raw);
        Some(MarkdownDoc {
            rel_path: key,
            front_matter_raw: fm.map(str::to_string),
            body: body.to_string(),
            content_hash: hash,
        })
    }

    pub fn list_markdown_files(&self, subdir: Option<&str>) -> Vec<String> {
        let start = match subdir {
            Some(s) => self.abs_path(s),
            None => self.root.clone(),
        };
        let mut out = Vec::new();
        collect_md(&self.root, &start, &mut out);
        out.sort();
        out
    }

    pub fn active_work_rel(bot_folder: &str, project: Option<&str>) -> String {
        let p = sanitize_segment(project.unwrap_or("default"));
        format!("{bot_folder}/Projects/{p}/Active work.md")
    }

    pub fn open_threads_rel(bot_folder: &str, project: Option<&str>) -> String {
        let p = sanitize_segment(project.unwrap_or("default"));
        format!("{bot_folder}/Projects/{p}/Open threads.md")
    }

    pub fn daily_log_rel(bot_folder: &str, project: Option<&str>, date: &str) -> String {
        let p = sanitize_segment(project.unwrap_or("default"));
        format!("{bot_folder}/Projects/{p}/Log/{date}.md")
    }

    pub fn session_note_rel(
        bot_folder: &str,
        date: &str,
        title: &str,
        session_id: &str,
    ) -> String {
        let sid8: String = session_id
            .chars()
            .filter(|c| c.is_ascii_alphanumeric() || *c == '-' || *c == '_')
            .take(8)
            .collect();
        let slug = slugify(title);
        let label = if slug.is_empty() { "session".to_string() } else { slug };
        format!("{bot_folder}/Sessions/{date}-{label}-{sid8}.md")
    }
}

pub struct MemoryStore<'a> {
    pub lib: &'a Library,
    pub bot_folder: String,
}

impl<'a> MemoryStore<'a> {
    pub fn new(lib: &'a Library, bot_folder: impl Into<String>) -> Self {
        Self {
            lib,
            bot_folder: bot_folder.into(),
        }
    }

    pub fn create(
        &self,
        statement: &str,
        rationale: Option<&str>,
        kind: MemoryKind,
        basis: MemoryBasis,
        scope: &str,
        sources: Vec<String>,
        about: Vec<String>,
        quote: Option<String>,
        supersedes: Vec<String>,
    ) -> Result<MemoryNote, String> {
        let screened = crate::memory::screen_memory_content(statement);
        if !screened.is_empty() {
            return Err(format!(
                "memory rejected by security screen ({})",
                screened.join(", ")
            ));
        }
        let now = Utc::now().format("%Y-%m-%dT%H:%M:%SZ").to_string();
        let day = now[..10].to_string();
        let short = &sha256_hex(format!("{statement}|{now}|{}", std::process::id()).as_bytes())[..6];
        let id = format!("m-{}-{short}", day.replace('-', ""));
        let state = match basis {
            MemoryBasis::OwnerExplicit | MemoryBasis::OwnerConfirmed => MemoryState::Active,
            MemoryBasis::Observed => MemoryState::Candidate,
        };
        let fm = MemoryFrontMatter {
            id: id.clone(),
            kind,
            basis,
            state,
            scope: if scope.trim().is_empty() {
                "all".to_string()
            } else {
                scope.trim().to_string()
            },
            created: now.clone(),
            updated: now,
            supersedes: supersedes.clone(),
            sources,
            about,
            quote,
        };
        let slug = slugify(statement);
        let slug_short: String = slug.chars().take(48).collect();
        let rel = format!(
            "{}/Memory/{}-{}-{short}.md",
            self.bot_folder,
            day,
            if slug_short.is_empty() { "note" } else { &slug_short }
        );
        let body = match rationale.map(str::trim).filter(|s| !s.is_empty()) {
            Some(why) => format!("{}\n\nWhy: {why}\n", statement.trim()),
            None => format!("{}\n", statement.trim()),
        };
        let rendered = render_memory_note(&fm, &body)?;
        self.lib.write_agent_file(&rel, &rendered, true)?;

        // Supersede any referenced existing memory IDs or slugs without erasing history.
        for sup in &supersedes {
            let target = strip_wikilink(sup);
            if let Some(existing) = self.find_by_id_or_slug(&target) {
                let _ = self.set_state(&existing.front_matter.id, MemoryState::Superseded, false);
            }
        }

        Ok(MemoryNote {
            rel_path: rel,
            front_matter: fm,
            body,
            content_hash: sha256_hex(rendered.as_bytes()),
            owner_edited: false,
        })
    }

    pub fn list(
        &self,
        states: Option<&[MemoryState]>,
        project: Option<&str>,
    ) -> Vec<MemoryNote> {
        let dir = format!("{}/Memory", self.bot_folder);
        let mut out = Vec::new();
        for rel in self.lib.list_markdown_files(Some(&dir)) {
            let Some(note) = self.read_memory(&rel) else {
                continue;
            };
            if let Some(allowed) = states {
                if !allowed.contains(&note.front_matter.state) {
                    continue;
                }
            }
            if let Some(proj) = project {
                let expected = format!("project:{proj}");
                if note.front_matter.scope != "all" && note.front_matter.scope != expected {
                    continue;
                }
            }
            out.push(note);
        }
        out.sort_by(|a, b| b.front_matter.updated.cmp(&a.front_matter.updated));
        out
    }

    pub fn find_by_id_or_slug(&self, needle: &str) -> Option<MemoryNote> {
        let q = needle.trim();
        for note in self.list(None, None) {
            if note.front_matter.id == q {
                return Some(note);
            }
            let stem = Path::new(&note.rel_path)
                .file_stem()
                .and_then(|s| s.to_str())
                .unwrap_or("");
            if stem == q || note.rel_path == q {
                return Some(note);
            }
        }
        None
    }

    pub fn set_state(
        &self,
        id: &str,
        new_state: MemoryState,
        confirm_owner: bool,
    ) -> Result<MemoryNote, String> {
        let mut note = self
            .find_by_id_or_slug(id)
            .ok_or_else(|| format!("memory note '{id}' not found"))?;
        if note.owner_edited && !confirm_owner {
            return Err(format!(
                "memory note '{}' was edited by owner; confirm explicitly to mutate",
                note.rel_path
            ));
        }
        note.front_matter.state = new_state;
        if confirm_owner && new_state == MemoryState::Active {
            note.front_matter.basis = MemoryBasis::OwnerConfirmed;
        }
        note.front_matter.updated = Utc::now().format("%Y-%m-%dT%H:%M:%SZ").to_string();
        let rendered = render_memory_note(&note.front_matter, &note.body)?;
        self.lib
            .write_agent_file(&note.rel_path, &rendered, confirm_owner)?;
        note.content_hash = sha256_hex(rendered.as_bytes());
        note.owner_edited = false;
        Ok(note)
    }

    /// Re-verify every `doc:<path>@sha256:<hex>` source hash against `repo_root`.
    /// Any active memory whose authoritative document changed is marked `unsupported`.
    pub fn check_doc_freshness(&self, repo_root: &Path) -> Vec<String> {
        let mut flagged = Vec::new();
        for note in self.list(Some(&[MemoryState::Active]), None) {
            let stale = note
                .front_matter
                .sources
                .iter()
                .any(|src| is_doc_source_stale(src, repo_root));
            if stale && self.set_state(&note.front_matter.id, MemoryState::Unsupported, false).is_ok() {
                flagged.push(note.front_matter.id);
            }
        }
        flagged
    }

    pub fn read_memory(&self, rel: &str) -> Option<MemoryNote> {
        let doc = self.lib.read_doc(rel)?;
        let fm_raw = doc.front_matter_raw?;
        let fm = parse_memory_front_matter(&fm_raw)?;
        Some(MemoryNote {
            rel_path: doc.rel_path.clone(),
            front_matter: fm,
            body: doc.body,
            content_hash: doc.content_hash,
            owner_edited: self.lib.is_owner_edited(&doc.rel_path),
        })
    }
}

pub fn render_memory_note(fm: &MemoryFrontMatter, body: &str) -> Result<String, String> {
    let mut lines = vec![
        "---".to_string(),
        format!("id: {}", fm.id),
        format!("kind: {}", fm.kind.as_str()),
        format!("basis: {}", fm.basis.as_str()),
        format!("state: {}", fm.state.as_str()),
        format!("scope: {}", yaml_quote(&fm.scope)),
        format!("created: {}", fm.created),
        format!("updated: {}", fm.updated),
    ];
    if !fm.supersedes.is_empty() {
        lines.push(format!("supersedes: {}", yaml_string_array(&fm.supersedes)));
    }
    if !fm.sources.is_empty() {
        lines.push(format!("sources: {}", yaml_string_array(&fm.sources)));
    }
    if !fm.about.is_empty() {
        lines.push(format!("about: {}", yaml_string_array(&fm.about)));
    }
    if let Some(q) = &fm.quote {
        lines.push(format!("quote: {}", yaml_quote(q)));
    }
    lines.push("---".to_string());
    lines.push(body.trim_start_matches('\n').to_string());
    Ok(lines.join("\n"))
}

pub fn split_front_matter(raw: &str) -> (Option<&str>, &str) {
    let normalized = raw.strip_prefix('\u{feff}').unwrap_or(raw);
    let Some(rest) = normalized.strip_prefix("---\n").or_else(|| normalized.strip_prefix("---\r\n")) else {
        return (None, normalized);
    };
    if let Some(idx) = rest.find("\n---\n") {
        return (Some(&rest[..idx]), &rest[idx + 5..]);
    }
    if let Some(idx) = rest.find("\r\n---\r\n") {
        return (Some(&rest[..idx]), &rest[idx + 7..]);
    }
    if let Some(idx) = rest.find("\n---") {
        let after = &rest[idx + 4..];
        if after.trim().is_empty() {
            return (Some(&rest[..idx]), "");
        }
    }
    (None, normalized)
}

pub fn parse_memory_front_matter(raw: &str) -> Option<MemoryFrontMatter> {
    let mut map: BTreeMap<String, String> = BTreeMap::new();
    for line in raw.lines() {
        let trimmed = line.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        if let Some((k, v)) = trimmed.split_once(':') {
            map.insert(k.trim().to_string(), v.trim().to_string());
        }
    }
    let id = unquote(map.get("id")?);
    let kind = MemoryKind::parse(&unquote(map.get("kind")?))?;
    let basis = match unquote(map.get("basis")?).as_str() {
        "owner-explicit" => MemoryBasis::OwnerExplicit,
        "owner-confirmed" => MemoryBasis::OwnerConfirmed,
        "observed" => MemoryBasis::Observed,
        _ => return None,
    };
    let state = MemoryState::parse(&unquote(map.get("state")?))?;
    let scope = map
        .get("scope")
        .map(|s| unquote(s))
        .unwrap_or_else(|| "all".to_string());
    let created = map.get("created").map(|s| unquote(s)).unwrap_or_default();
    let updated = map
        .get("updated")
        .map(|s| unquote(s))
        .unwrap_or_else(|| created.clone());
    Some(MemoryFrontMatter {
        id,
        kind,
        basis,
        state,
        scope,
        created,
        updated,
        supersedes: map
            .get("supersedes")
            .map(|s| parse_yaml_array(s))
            .unwrap_or_default(),
        sources: map
            .get("sources")
            .map(|s| parse_yaml_array(s))
            .unwrap_or_default(),
        about: map
            .get("about")
            .map(|s| parse_yaml_array(s))
            .unwrap_or_default(),
        quote: map.get("quote").map(|s| unquote(s)).filter(|s| !s.is_empty()),
    })
}

fn is_doc_source_stale(src: &str, repo_root: &Path) -> bool {
    let Some(rest) = src.strip_prefix("doc:") else {
        return false;
    };
    let Some((doc_path, expected_hex)) = rest.split_once("@sha256:") else {
        return false;
    };
    let prefix = expected_hex.trim();
    if prefix.is_empty() {
        return false;
    }
    let current = fs::read(repo_root.join(doc_path))
        .ok()
        .map(|b| sha256_hex(&b));
    !current.as_deref().is_some_and(|h| h.starts_with(prefix))
}

pub fn extract_wikilinks(text: &str) -> Vec<String> {
    static RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"\[\[([^\[\]|#]+)(?:[|#][^\[\]]*)?\]\]").expect("valid wikilink regex")
    });
    let re = &*RE;
    let mut seen = BTreeSet::new();
    let mut out = Vec::new();
    for cap in re.captures_iter(text) {
        let target = cap[1].trim().to_string();
        if !target.is_empty() && seen.insert(target.clone()) {
            out.push(target);
        }
    }
    out
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct GitFactsReport {
    pub checked: bool,
    pub text: String,
    pub shas_checked: usize,
    pub contradictions: usize,
}

struct ShaClaim {
    sha: String,
    source_line: String,
    branch_hint: Option<String>,
}

fn collect_sha_claims(active_work: &str) -> Vec<ShaClaim> {
    static SHA_RE: LazyLock<Regex> =
        LazyLock::new(|| Regex::new(r"\b([0-9a-f]{7,40})\b").expect("valid sha regex"));
    static ORIGIN_RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"\borigin/([A-Za-z0-9._/\-]+)\b").expect("valid origin regex")
    });
    let mut claims = Vec::new();
    let mut seen = BTreeSet::new();
    for line in active_work.lines() {
        let branch_hint = ORIGIN_RE
            .captures(line)
            .and_then(|c| c.get(1))
            .map(|m| m.as_str().to_string());
        for cap in SHA_RE.captures_iter(line) {
            let sha = cap[1].to_string();
            if sha.chars().all(|c| c.is_ascii_digit()) || !seen.insert(sha.clone()) {
                continue;
            }
            claims.push(ShaClaim {
                sha,
                source_line: line.to_string(),
                branch_hint: branch_hint.clone(),
            });
            if claims.len() >= GIT_FACTS_MAX_SHAS {
                return claims;
            }
        }
    }
    claims
}

fn run_git_readonly(repo_s: &str, args: &[&str], deadline: Instant) -> Option<dmb_core::process::CmdResult> {
    let rem = deadline
        .checked_duration_since(Instant::now())
        .filter(|d| d.as_millis() >= 20)?;
    let mut full = Vec::with_capacity(args.len() + 4);
    full.extend(["-C", repo_s, "-c", "core.fsmonitor=false"]);
    full.extend_from_slice(args);
    run_cmd_with_timeout("git", &full, rem).ok()
}

fn resolve_origin_tip(
    repo_s: &str,
    tracking: &str,
    deadline: Instant,
    cache: &mut BTreeMap<String, Option<String>>,
) -> Option<String> {
    if let Some(cached) = cache.get(tracking) {
        return cached.clone();
    }
    let resolved = run_git_readonly(repo_s, &["rev-parse", "--verify", "--quiet", tracking], deadline)
        .filter(|r| r.code == 0)
        .map(|r| r.stdout.trim().to_string())
        .filter(|s| !s.is_empty());
    cache.insert(tracking.to_string(), resolved.clone());
    resolved
}

fn verify_origin_claim(
    repo_s: &str,
    full_sha: &str,
    source_line: &str,
    branch: &str,
    deadline: Instant,
    tip_cache: &mut BTreeMap<String, Option<String>>,
) -> (String, bool) {
    let tracking = format!("origin/{branch}");
    let Some(tip_sha) = resolve_origin_tip(repo_s, &tracking, deadline, tip_cache) else {
        return (String::new(), false);
    };
    let is_tip = tip_sha == full_sha;
    let is_anc = is_tip
        || run_git_readonly(repo_s, &["merge-base", "--is-ancestor", full_sha, &tracking], deadline)
            .is_some_and(|r| r.code == 0);
    let relation = if is_tip {
        "at tip"
    } else if is_anc {
        "ancestor"
    } else {
        "not contained"
    };
    let extra = format!("; {tracking} at {} ({relation})", &tip_sha[..tip_sha.len().min(10)]);

    let lower = source_line.to_ascii_lowercase();
    if lower.contains("not the remote") || lower.contains("not pushed") {
        return (extra, false);
    }
    let claims_remote_tip = lower.contains("remote head")
        || lower.contains("mr head")
        || lower.contains("pr head")
        || lower.contains("remote tip");
    let claims_pushed =
        lower.contains("pushed") || lower.contains("contained in") || lower.contains("ancestor of");
    let claims_unpushed = lower.contains("unpushed");
    let contradicted = (claims_remote_tip && !is_tip)
        || (claims_pushed && !is_anc)
        || (claims_unpushed && is_anc);
    (extra, contradicted)
}

fn verify_single_sha(
    repo_s: &str,
    claim: &ShaClaim,
    deadline: Instant,
    tip_cache: &mut BTreeMap<String, Option<String>>,
) -> Option<(String, bool)> {
    let spec = format!("{}^{{commit}}", claim.sha);
    let rev = run_git_readonly(repo_s, &["rev-parse", "--verify", "--quiet", &spec], deadline)?;
    if rev.code != 0 {
        return Some((format!("- {}: not found in clone", claim.sha), false));
    }
    let full_sha = rev.stdout.trim();
    let short = &full_sha[..full_sha.len().min(10)];
    let tips = run_git_readonly(
        repo_s,
        &["branch", "-a", "--points-at", full_sha, "--format=%(refname:short)"],
        deadline,
    )
    .filter(|r| r.code == 0)
    .map(|r| {
        r.stdout
            .lines()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .collect::<Vec<_>>()
            .join(", ")
    })
    .unwrap_or_default();

    let (extra, contradicted) = claim
        .branch_hint
        .as_deref()
        .map(|b| verify_origin_claim(repo_s, full_sha, &claim.source_line, b, deadline, tip_cache))
        .unwrap_or_default();
    let flag = if contradicted { "! " } else { "" };
    let tips_str = if tips.is_empty() {
        "no branch tip".to_string()
    } else {
        format!("tips: {tips}")
    };
    Some((
        format!("- {flag}{short}: present ({tips_str}{extra})"),
        contradicted,
    ))
}

/// Read-only, time-bounded verification of Git commit SHAs and branch claims mentioned in
/// `Active work.md`.
pub fn check_git_facts(active_work: &str, repo_root: Option<&Path>, now: DateTime<Utc>) -> GitFactsReport {
    let Some(repo) = repo_root.filter(|r| r.join(".git").exists()) else {
        return GitFactsReport {
            checked: false,
            text: "Git facts not checked (no git clone configured).".to_string(),
            shas_checked: 0,
            contradictions: 0,
        };
    };
    let claims = collect_sha_claims(active_work);
    if claims.is_empty() {
        return GitFactsReport {
            checked: true,
            text: format!(
                "Git facts: no commit SHAs cited in Active work (checked {}).",
                now.format("%Y-%m-%d %H:%M UTC")
            ),
            shas_checked: 0,
            contradictions: 0,
        };
    }

    let deadline = Instant::now() + Duration::from_millis(GIT_FACTS_BUDGET_MS);
    let repo_s = repo.to_string_lossy().to_string();
    let mut lines = vec!["Git facts (live read-only check):".to_string()];
    let mut checked = 0usize;
    let mut contradictions = 0usize;
    let mut tip_cache = BTreeMap::new();

    for claim in &claims {
        match verify_single_sha(&repo_s, claim, deadline, &mut tip_cache) {
            Some((line, bad)) => {
                checked += 1;
                if bad {
                    contradictions += 1;
                }
                lines.push(line);
            }
            None => {
                lines.push("- budget reached; remaining SHAs not checked.".to_string());
                break;
            }
        }
    }
    lines.push(format!("Checked: {}", now.format("%Y-%m-%d %H:%M UTC")));
    GitFactsReport {
        checked: true,
        text: lines.join("\n"),
        shas_checked: checked,
        contradictions,
    }
}

fn collect_md(root: &Path, dir: &Path, out: &mut Vec<String>) {
    let Ok(entries) = fs::read_dir(dir) else {
        return;
    };
    for entry in entries.flatten() {
        let path = entry.path();
        let Ok(ft) = entry.file_type() else {
            continue;
        };
        if ft.is_symlink() {
            continue;
        }
        if ft.is_dir() {
            if path
                .file_name()
                .and_then(|s| s.to_str())
                .is_some_and(|n| n.starts_with('.'))
            {
                continue;
            }
            collect_md(root, &path, out);
        } else if ft.is_file()
            && path
                .extension()
                .and_then(|e| e.to_str())
                .is_some_and(|e| e.eq_ignore_ascii_case("md"))
        {
            if let Ok(rel) = path.strip_prefix(root) {
                out.push(normalize_rel(&rel.to_string_lossy()));
            }
        }
    }
}

pub fn normalize_rel(rel: &str) -> String {
    rel.replace('\\', "/").trim_start_matches('/').to_string()
}

pub fn sanitize_segment(raw: &str) -> String {
    let cleaned: String = raw
        .trim()
        .chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() || matches!(c, '-' | '_' | '.') {
                c
            } else {
                '-'
            }
        })
        .collect();
    let trimmed = cleaned.trim_matches('-');
    if trimmed.is_empty() {
        "default".to_string()
    } else {
        trimmed.to_string()
    }
}

pub fn slugify(raw: &str) -> String {
    let mut out = String::new();
    let mut last_dash = false;
    for ch in raw.chars() {
        if ch.is_ascii_alphanumeric() {
            out.push(ch.to_ascii_lowercase());
            last_dash = false;
        } else if !last_dash && !out.is_empty() {
            out.push('-');
            last_dash = true;
        }
    }
    out.trim_matches('-').to_string()
}

fn strip_wikilink(s: &str) -> String {
    let trimmed = s.trim();
    if let Some(inner) = trimmed.strip_prefix("[[").and_then(|x| x.strip_suffix("]]")) {
        inner.split('|').next().unwrap_or(inner).trim().to_string()
    } else {
        trimmed.to_string()
    }
}

fn yaml_quote(s: &str) -> String {
    let escaped = s.replace('\\', "\\\\").replace('"', "\\\"");
    format!("\"{escaped}\"")
}

fn yaml_string_array(items: &[String]) -> String {
    let joined: Vec<String> = items.iter().map(|s| yaml_quote(s)).collect();
    format!("[{}]", joined.join(", "))
}

fn unquote(s: &str) -> String {
    let t = s.trim();
    if t.len() >= 2 && ((t.starts_with('"') && t.ends_with('"')) || (t.starts_with('\'') && t.ends_with('\''))) {
        t[1..t.len() - 1].replace("\\\"", "\"").replace("\\\\", "\\")
    } else {
        t.to_string()
    }
}

fn parse_yaml_array(raw: &str) -> Vec<String> {
    let t = raw.trim();
    if let Ok(arr) = serde_json::from_str::<Vec<String>>(t) {
        return arr;
    }
    let inner = t.strip_prefix('[').and_then(|s| s.strip_suffix(']')).unwrap_or(t);
    inner
        .split(',')
        .map(unquote)
        .filter(|s| !s.is_empty())
        .collect()
}
