use super::config::{validate_id, PersistentConfig};
use super::observer::redact_secrets;
use chrono::Utc;
use dmb_core::crypto::sha256_hex;
use regex::Regex;
use rusqlite::{params, Connection, OpenFlags};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::LazyLock;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum SpaceMode {
    Curated,
    Automatic,
    Approval,
}

impl SpaceMode {
    pub fn parse(raw: &str) -> Option<Self> {
        match raw.trim().to_ascii_lowercase().as_str() {
            "curated" => Some(Self::Curated),
            "automatic" => Some(Self::Automatic),
            "approval" => Some(Self::Approval),
            _ => None,
        }
    }

    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Curated => "curated",
            Self::Automatic => "automatic",
            Self::Approval => "approval",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum PublicationKind {
    Activity,
    Finding,
    Summary,
    Excerpt,
}

impl PublicationKind {
    pub fn parse(raw: &str) -> Option<Self> {
        match raw.trim().to_ascii_lowercase().as_str() {
            "activity" => Some(Self::Activity),
            "finding" => Some(Self::Finding),
            "summary" => Some(Self::Summary),
            "excerpt" => Some(Self::Excerpt),
            _ => None,
        }
    }

    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Activity => "activity",
            Self::Finding => "finding",
            Self::Summary => "summary",
            Self::Excerpt => "excerpt",
        }
    }

    /// 1 = Awareness, 2 = Knowledge, 3 = DeepRecall
    pub fn required_level(&self) -> u8 {
        match self {
            Self::Activity => 1,
            Self::Finding | Self::Summary => 2,
            Self::Excerpt => 3,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SpaceMember {
    pub read: u8,
    pub contribute: u8,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub mode: Option<SpaceMode>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SpaceRecord {
    pub id: String,
    pub name: String,
    pub mode: SpaceMode,
    pub members: BTreeMap<String, SpaceMember>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Publication {
    pub id: String,
    pub space: String,
    pub agent: String,
    pub session_id: String,
    pub kind: String,
    pub level: u8,
    pub text: String,
    pub source: String,
    pub at: String,
    pub status: String,
    pub revision: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FindingHistoryRow {
    pub at: String,
    pub status: String,
    pub text: String,
    pub revision: String,
}

const SPACES_SCHEMA: &str = "
PRAGMA journal_mode=WAL;
PRAGMA busy_timeout=3000;
PRAGMA foreign_keys=ON;

CREATE TABLE IF NOT EXISTS spaces (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    mode TEXT NOT NULL CHECK(mode IN ('curated','automatic','approval'))
);

CREATE TABLE IF NOT EXISTS members (
    space TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    agent TEXT NOT NULL,
    read INTEGER NOT NULL CHECK(read BETWEEN 0 AND 3),
    contribute INTEGER NOT NULL CHECK(contribute BETWEEN 0 AND 3),
    mode TEXT CHECK(mode IN ('curated','automatic','approval')),
    PRIMARY KEY(space, agent)
);

CREATE TABLE IF NOT EXISTS items (
    id TEXT PRIMARY KEY,
    space TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    agent TEXT NOT NULL,
    session_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('activity','finding','summary','excerpt')),
    level INTEGER NOT NULL CHECK(level BETWEEN 1 AND 3),
    text TEXT NOT NULL,
    source TEXT NOT NULL,
    at TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('pending','published','rejected','retracted')),
    revision TEXT NOT NULL,
    UNIQUE(space, agent, session_id, kind, source)
);
CREATE INDEX IF NOT EXISTS idx_items_space ON items(space, status, at);

CREATE TABLE IF NOT EXISTS finding_history (
    id TEXT PRIMARY KEY,
    space TEXT NOT NULL,
    agent TEXT NOT NULL,
    session_id TEXT NOT NULL,
    source TEXT NOT NULL,
    revision TEXT NOT NULL,
    at TEXT NOT NULL,
    status TEXT NOT NULL,
    text TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_finding_history ON finding_history(space, agent, session_id, source);

CREATE TABLE IF NOT EXISTS discovery (
    agent TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('bot','project')),
    target TEXT NOT NULL,
    PRIMARY KEY(agent, kind, target)
);
";

pub struct PublishRequest<'a> {
    pub space: &'a str,
    pub agent: &'a str,
    pub session_id: &'a str,
    pub kind: PublicationKind,
    pub text: &'a str,
    pub source: &'a str,
    pub withheld_secrets: &'a [String],
    pub edit_revision: Option<&'a str>,
}

pub struct SpacesStore {
    pub db_path: PathBuf,
}

impl SpacesStore {
    pub fn new(state_root: &Path) -> Self {
        Self {
            db_path: state_root.join("spaces.sqlite"),
        }
    }

    fn connect(&self) -> Result<Connection, String> {
        if let Some(parent) = self.db_path.parent() {
            fs::create_dir_all(parent)
                .map_err(|e| format!("mkdir {}: {e}", parent.display()))?;
        }
        let conn = Connection::open_with_flags(
            &self.db_path,
            OpenFlags::SQLITE_OPEN_READ_WRITE | OpenFlags::SQLITE_OPEN_CREATE,
        )
        .map_err(|e| format!("open spaces db {}: {e}", self.db_path.display()))?;
        conn.execute_batch(SPACES_SCHEMA)
            .map_err(|e| format!("init spaces schema: {e}"))?;
        Ok(conn)
    }

    pub fn create_space(&self, id: &str, name: &str, mode: SpaceMode) -> Result<(), String> {
        validate_id(id)?;
        let clean_name = name.trim();
        if clean_name.is_empty()
            || clean_name.len() > 120
            || clean_name.chars().any(|c| c.is_control())
        {
            return Err("space name must be 1..=120 printable characters".to_string());
        }
        let conn = self.connect()?;
        conn.execute(
            "INSERT INTO spaces(id, name, mode) VALUES (?1, ?2, ?3)",
            params![id, clean_name, mode.as_str()],
        )
        .map_err(|e| format!("create space '{id}': {e}"))?;
        Ok(())
    }

    pub fn ensure_space(&self, id: &str, name: &str, mode: SpaceMode) -> Result<(), String> {
        validate_id(id)?;
        let conn = self.connect()?;
        conn.execute(
            "INSERT OR IGNORE INTO spaces(id, name, mode) VALUES (?1, ?2, ?3)",
            params![id, name.trim(), mode.as_str()],
        )
        .map_err(|e| format!("ensure space '{id}': {e}"))?;
        Ok(())
    }

    pub fn set_mode(&self, space: &str, mode: SpaceMode) -> Result<(), String> {
        let conn = self.connect()?;
        let changed = conn
            .execute(
                "UPDATE spaces SET mode = ?1 WHERE id = ?2",
                params![mode.as_str(), space],
            )
            .map_err(|e| format!("set space mode: {e}"))?;
        if changed == 0 {
            return Err(format!("unknown space '{space}'"));
        }
        Ok(())
    }

    pub fn set_member(
        &self,
        space: &str,
        agent: &str,
        member: Option<SpaceMember>,
    ) -> Result<(), String> {
        validate_id(agent)?;
        let mut conn = self.connect()?;
        let tx = conn
            .transaction()
            .map_err(|e| format!("begin member tx: {e}"))?;
        let new_contrib = match &member {
            Some(m) => {
                if m.read > 3 || m.contribute > 3 {
                    return Err("member read/contribute levels must be 0..=3".to_string());
                }
                tx.execute(
                    "INSERT INTO members(space, agent, read, contribute, mode) VALUES (?1, ?2, ?3, ?4, ?5)
                     ON CONFLICT(space, agent) DO UPDATE SET read=excluded.read, contribute=excluded.contribute, mode=excluded.mode",
                    params![
                        space,
                        agent,
                        m.read as i64,
                        m.contribute as i64,
                        m.mode.map(|x| x.as_str())
                    ],
                )
                .map_err(|e| format!("upsert member: {e}"))?;
                m.contribute as i64
            }
            None => {
                tx.execute(
                    "DELETE FROM members WHERE space = ?1 AND agent = ?2",
                    params![space, agent],
                )
                .map_err(|e| format!("delete member: {e}"))?;
                0
            }
        };
        // Lowering or removing contribute ceiling retracts active items above the ceiling.
        tx.execute(
            "UPDATE items SET status = 'retracted' WHERE space = ?1 AND agent = ?2 AND level > ?3 AND status IN ('pending','published')",
            params![space, agent, new_contrib],
        )
        .map_err(|e| format!("retract above ceiling: {e}"))?;
        tx.commit().map_err(|e| format!("commit member tx: {e}"))?;
        Ok(())
    }

    pub fn list_spaces(&self) -> Result<Vec<SpaceRecord>, String> {
        let conn = self.connect()?;
        let mut stmt = conn
            .prepare("SELECT id, name, mode FROM spaces ORDER BY name, id")
            .map_err(|e| format!("list spaces: {e}"))?;
        let base_rows: Vec<(String, String, String)> = stmt
            .query_map([], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)))
            .map_err(|e| format!("query spaces: {e}"))?
            .filter_map(Result::ok)
            .collect();

        let mut out = Vec::with_capacity(base_rows.len());
        let mut mstmt = conn
            .prepare("SELECT agent, read, contribute, mode FROM members WHERE space = ?1 ORDER BY agent")
            .map_err(|e| format!("prepare members: {e}"))?;
        for (id, name, mode_s) in base_rows {
            let mut members = BTreeMap::new();
            let mrows = mstmt
                .query_map(params![id], |r| {
                    Ok((
                        r.get::<_, String>(0)?,
                        r.get::<_, i64>(1)?,
                        r.get::<_, i64>(2)?,
                        r.get::<_, Option<String>>(3)?,
                    ))
                })
                .map_err(|e| format!("query members: {e}"))?;
            for (agent, read, contribute, mmode) in mrows.filter_map(Result::ok) {
                members.insert(
                    agent,
                    SpaceMember {
                        read: read.clamp(0, 3) as u8,
                        contribute: contribute.clamp(0, 3) as u8,
                        mode: mmode.as_deref().and_then(SpaceMode::parse),
                    },
                );
            }
            out.push(SpaceRecord {
                id,
                name,
                mode: SpaceMode::parse(&mode_s).unwrap_or(SpaceMode::Curated),
                members,
            });
        }
        Ok(out)
    }

    /// Publish a finding, summary, activity, or excerpt into a shared space.
    pub fn publish(&self, req: &PublishRequest<'_>) -> Result<Publication, String> {
        let space = req.space;
        let agent = req.agent;
        let session_id = req.session_id;
        let kind = req.kind;
        let text = req.text;
        let source = req.source;
        let withheld_secrets = req.withheld_secrets;
        let edit_revision = req.edit_revision;
        validate_source_id(source)?;
        if !is_share_eligible(text, withheld_secrets) {
            return Err("withheld: text is empty, too long, or failed OPSEC sensitivity filter".to_string());
        }
        let level = kind.required_level();
        let mut conn = self.connect()?;
        let tx = conn
            .transaction()
            .map_err(|e| format!("begin publish tx: {e}"))?;

        let (contribute, effective_mode): (i64, String) = tx
            .query_row(
                "SELECT m.contribute, COALESCE(m.mode, s.mode)
                 FROM members m JOIN spaces s ON s.id = m.space
                 WHERE m.space = ?1 AND m.agent = ?2",
                params![space, agent],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
            .map_err(|_| format!("agent '{agent}' is not a member of space '{space}'"))?;

        if contribute < level as i64 {
            return Err(format!(
                "agent '{agent}' contribute level ({contribute}) is below required level ({level}) for '{}'",
                kind.as_str()
            ));
        }

        let mode = SpaceMode::parse(&effective_mode).unwrap_or(SpaceMode::Curated);
        let status = match mode {
            SpaceMode::Approval => "pending",
            SpaceMode::Curated | SpaceMode::Automatic => "published",
        };
        let now = Utc::now().format("%Y-%m-%dT%H:%M:%SZ").to_string();
        let rev = sha256_hex(format!("{space}|{agent}|{session_id}|{source}|{text}|{now}").as_bytes())[..12].to_string();

        let existing: Option<Publication> = tx
            .query_row(
                "SELECT id, space, agent, session_id, kind, level, text, source, at, status, revision
                 FROM items WHERE space=?1 AND agent=?2 AND session_id=?3 AND kind=?4 AND source=?5",
                params![space, agent, session_id, kind.as_str(), source],
                row_to_publication,
            )
            .ok();

        let item = if let Some(prev) = existing {
            if prev.text == text && edit_revision.is_none() {
                tx.commit().map_err(|e| format!("commit noop publish: {e}"))?;
                return Ok(prev);
            }
            if kind == PublicationKind::Finding {
                let Some(expected_rev) = edit_revision else {
                    return Err("source already used; supply --revision to edit existing finding".to_string());
                };
                if prev.revision != expected_rev
                    || (prev.status != "pending" && prev.status != "published")
                {
                    return Err("finding changed concurrently; refresh and retry".to_string());
                }
                let hist_id = format!("h-{}-{}", prev.id, prev.revision);
                tx.execute(
                    "INSERT OR IGNORE INTO finding_history(id, space, agent, session_id, source, revision, at, status, text)
                     VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)",
                    params![
                        hist_id,
                        prev.space,
                        prev.agent,
                        prev.session_id,
                        prev.source,
                        prev.revision,
                        prev.at,
                        prev.status,
                        prev.text
                    ],
                )
                .map_err(|e| format!("record finding history: {e}"))?;
            }
            let new_id = format!(
                "pub-{}",
                &sha256_hex(format!("{space}|{agent}|{source}|{rev}").as_bytes())[..12]
            );
            tx.execute("DELETE FROM items WHERE id = ?1", params![prev.id])
                .map_err(|e| format!("replace item: {e}"))?;
            tx.execute(
                "INSERT INTO items(id, space, agent, session_id, kind, level, text, source, at, status, revision)
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)",
                params![
                    new_id,
                    space,
                    agent,
                    session_id,
                    kind.as_str(),
                    level as i64,
                    text.trim(),
                    source,
                    now,
                    status,
                    rev
                ],
            )
            .map_err(|e| format!("insert updated item: {e}"))?;
            Publication {
                id: new_id,
                space: space.to_string(),
                agent: agent.to_string(),
                session_id: session_id.to_string(),
                kind: kind.as_str().to_string(),
                level,
                text: text.trim().to_string(),
                source: source.to_string(),
                at: now,
                status: status.to_string(),
                revision: rev,
            }
        } else {
            let new_id = format!(
                "pub-{}",
                &sha256_hex(format!("{space}|{agent}|{session_id}|{source}|{rev}").as_bytes())[..12]
            );
            tx.execute(
                "INSERT INTO items(id, space, agent, session_id, kind, level, text, source, at, status, revision)
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)",
                params![
                    new_id,
                    space,
                    agent,
                    session_id,
                    kind.as_str(),
                    level as i64,
                    text.trim(),
                    source,
                    now,
                    status,
                    rev
                ],
            )
            .map_err(|e| format!("insert item: {e}"))?;
            Publication {
                id: new_id,
                space: space.to_string(),
                agent: agent.to_string(),
                session_id: session_id.to_string(),
                kind: kind.as_str().to_string(),
                level,
                text: text.trim().to_string(),
                source: source.to_string(),
                at: now,
                status: status.to_string(),
                revision: rev,
            }
        };

        tx.commit().map_err(|e| format!("commit publish tx: {e}"))?;
        Ok(item)
    }

    pub fn review(&self, item_id: &str, decision: &str) -> Result<Publication, String> {
        let new_status = match decision.trim().to_ascii_lowercase().as_str() {
            "approve" | "published" => "published",
            "reject" | "rejected" => "rejected",
            "retract" | "retracted" => "retracted",
            _ => return Err("decision must be approve, reject, or retract".to_string()),
        };
        let conn = self.connect()?;
        let changed = conn
            .execute(
                "UPDATE items SET status = ?1 WHERE id = ?2",
                params![new_status, item_id],
            )
            .map_err(|e| format!("review item: {e}"))?;
        if changed == 0 {
            return Err(format!("publication '{item_id}' not found"));
        }
        conn.query_row(
            "SELECT id, space, agent, session_id, kind, level, text, source, at, status, revision FROM items WHERE id = ?1",
            params![item_id],
            row_to_publication,
        )
        .map_err(|e| format!("load reviewed item: {e}"))
    }

    /// Owner inspection of all items (including pending/rejected/retracted).
    pub fn list_publications(&self, space: &str) -> Result<Vec<Publication>, String> {
        let conn = self.connect()?;
        let mut stmt = conn
            .prepare(
                "SELECT id, space, agent, session_id, kind, level, text, source, at, status, revision
                 FROM items WHERE space = ?1 ORDER BY at DESC, rowid DESC",
            )
            .map_err(|e| format!("prepare list publications: {e}"))?;
        let rows = stmt
            .query_map(params![space], row_to_publication)
            .map_err(|e| format!("query publications: {e}"))?;
        Ok(rows.filter_map(Result::ok).collect())
    }

    pub fn finding_history(&self, item: &Publication) -> Result<Vec<FindingHistoryRow>, String> {
        let conn = self.connect()?;
        let mut stmt = conn
            .prepare(
                "SELECT at, status, text, revision FROM finding_history
                 WHERE space=?1 AND agent=?2 AND session_id=?3 AND source=?4 ORDER BY rowid DESC",
            )
            .map_err(|e| format!("prepare finding history: {e}"))?;
        let rows = stmt
            .query_map(
                params![item.space, item.agent, item.session_id, item.source],
                |r| {
                    Ok(FindingHistoryRow {
                        at: r.get(0)?,
                        status: r.get(1)?,
                        text: r.get(2)?,
                        revision: r.get(3)?,
                    })
                },
            )
            .map_err(|e| format!("query finding history: {e}"))?;
        Ok(rows.filter_map(Result::ok).collect())
    }

    /// Agent-facing permissioned retrieval: enforces `min(writer.contribute, reader.read) >= item.level`
    /// and `status = 'published'`, plus active non-archived bots in `cfg`.
    pub fn visible(
        &self,
        cfg: &PersistentConfig,
        space: &str,
        reader_agent: &str,
        peers_only: bool,
    ) -> Result<Vec<Publication>, String> {
        if space.is_empty() || space == "private" {
            return Ok(Vec::new());
        }
        if cfg
            .bots
            .get(reader_agent)
            .is_some_and(|b| b.archived)
        {
            return Ok(Vec::new());
        }
        let conn = self.connect()?;
        let mut stmt = conn
            .prepare(
                "SELECT i.id, i.space, i.agent, i.session_id, i.kind, i.level, i.text, i.source, i.at, i.status, i.revision
                 FROM items i
                 JOIN spaces s ON s.id = i.space
                 JOIN members writer ON writer.space = i.space AND writer.agent = i.agent AND writer.contribute >= i.level
                 JOIN members reader ON reader.space = i.space AND reader.agent = ?1 AND reader.read >= i.level
                 WHERE i.space = ?2 AND (?3 = 0 OR i.agent <> reader.agent) AND i.status = 'published'
                 ORDER BY i.at DESC, i.rowid DESC",
            )
            .map_err(|e| format!("prepare visible: {e}"))?;
        let rows = stmt
            .query_map(
                params![reader_agent, space, if peers_only { 1i64 } else { 0i64 }],
                row_to_publication,
            )
            .map_err(|e| format!("query visible: {e}"))?;
        let out = rows
            .filter_map(Result::ok)
            .filter(|pub_item| {
                !cfg.bots
                    .get(&pub_item.agent)
                    .is_some_and(|b| b.archived)
            })
            .collect();
        Ok(out)
    }

    pub fn recall_by_id(
        &self,
        cfg: &PersistentConfig,
        space: &str,
        reader_agent: &str,
        pub_id: &str,
    ) -> Result<Option<Publication>, String> {
        let items = self.visible(cfg, space, reader_agent, false)?;
        Ok(items.into_iter().find(|p| p.id == pub_id))
    }

    pub fn set_discovery(
        &self,
        agent: &str,
        kind: &str,
        target: &str,
        enabled: bool,
    ) -> Result<(), String> {
        validate_id(agent)?;
        if kind != "bot" && kind != "project" {
            return Err("discovery kind must be 'bot' or 'project'".to_string());
        }
        let conn = self.connect()?;
        if enabled {
            conn.execute(
                "INSERT OR IGNORE INTO discovery(agent, kind, target) VALUES (?1, ?2, ?3)",
                params![agent, kind, target.trim()],
            )
            .map_err(|e| format!("insert discovery: {e}"))?;
        } else {
            conn.execute(
                "DELETE FROM discovery WHERE agent=?1 AND kind=?2 AND target=?3",
                params![agent, kind, target.trim()],
            )
            .map_err(|e| format!("delete discovery: {e}"))?;
        }
        Ok(())
    }

    pub fn list_discovery(&self, agent: &str) -> Result<Vec<(String, String)>, String> {
        let conn = self.connect()?;
        let mut stmt = conn
            .prepare("SELECT kind, target FROM discovery WHERE agent = ?1 ORDER BY kind, target")
            .map_err(|e| format!("prepare discovery: {e}"))?;
        let rows = stmt
            .query_map(params![agent], |r| Ok((r.get(0)?, r.get(1)?)))
            .map_err(|e| format!("query discovery: {e}"))?;
        Ok(rows.filter_map(Result::ok).collect())
    }
}

fn row_to_publication(r: &rusqlite::Row<'_>) -> rusqlite::Result<Publication> {
    Ok(Publication {
        id: r.get(0)?,
        space: r.get(1)?,
        agent: r.get(2)?,
        session_id: r.get(3)?,
        kind: r.get(4)?,
        level: r.get::<_, i64>(5)?.clamp(1, 3) as u8,
        text: r.get(6)?,
        source: r.get(7)?,
        at: r.get(8)?,
        status: r.get(9)?,
        revision: r.get(10)?,
    })
}

fn validate_source_id(source: &str) -> Result<(), String> {
    if source.is_empty() || source.len() > 128 {
        return Err("source id must be 1..=128 characters".to_string());
    }
    if !source
        .chars()
        .all(|c| c.is_ascii_alphanumeric() || matches!(c, '.' | '_' | ':' | '-'))
    {
        return Err("source id contains invalid characters".to_string());
    }
    Ok(())
}

/// OPSEC sensitivity gate for shared spaces: rejects secrets, credentials, system-prompt
/// references, control chars, withheld SOUL/env fragments, and arbitrary key=val assignments
/// while permitting statistical notation like `n=1000, p=0.05`.
pub fn is_share_eligible(text: &str, withheld: &[String]) -> bool {
    let trimmed = text.trim();
    if trimmed.is_empty() || trimmed.len() > 4096 {
        return false;
    }
    if trimmed
        .chars()
        .any(|c| c.is_control() && c != '\n' && c != '\r' && c != '\t')
    {
        return false;
    }
    static SENSITIVE_RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"(?i)\b(?:password|passwd|secret|credentials?|authorization|bearer|api[ _-]?key|private[ _-]?key|access[ _-]?token|system prompt|hidden prompt|private memory|SOUL\.md|MEMORY\.md)\b|\b(?:token|key|pwd)\s*[:=]|:\/\/[^\s/]+:[^\s/]+@|<\/?(?:system|developer|tool|thinking|context|environment|internal)\b|\$\$SEC\d+\$\$")
            .expect("valid space sensitive regex")
    });
    if SENSITIVE_RE.is_match(trimmed) {
        return false;
    }
    if redact_secrets(trimmed) != trimmed {
        return false;
    }
    if has_non_stat_assignment(trimmed) {
        return false;
    }
    if !crate::memory::screen_memory_content(trimmed).is_empty() {
        return false;
    }
    for secret in withheld {
        if secret.len() >= 8 && trimmed.contains(secret.as_str()) {
            return false;
        }
    }
    true
}

fn has_non_stat_assignment(text: &str) -> bool {
    if !text.contains('=') {
        return false;
    }
    static STAT_RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"(?i)\b(?:[a-z]|mean|median|sd|se|df|ci|rmse|mae|auc)\s*=\s*[+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:e[+-]?\d+)?%?(?:$|\s|[,;:)\]]|\.(?:\s|$))")
            .expect("valid stat regex")
    });
    static ASSIGN_RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"(?i)\b[a-z_][a-z0-9_]*\s*=").expect("valid assign regex")
    });
    let cleaned = STAT_RE.replace_all(text, " ");
    ASSIGN_RE.is_match(&cleaned)
}

pub fn format_shared_context(items: &[Publication], budget_bytes: usize) -> String {
    if items.is_empty() {
        return String::new();
    }
    let mut lines = vec![
        "<deepmode-shared-space untrusted=\"true\">".to_string(),
        "Authorized shared space findings from colleagues (verify before acting):".to_string(),
    ];
    let mut used = 120usize;
    for item in items {
        let line = format!(
            "- [share:{} | {} | {} | {}] {}",
            item.id,
            item.agent,
            item.kind,
            &item.at[..item.at.len().min(10)],
            item.text.replace('\n', " ")
        );
        if lines.len() > 2 && used + line.len() > budget_bytes {
            break;
        }
        used += line.len();
        lines.push(line);
    }
    lines.push("</deepmode-shared-space>".to_string());
    lines.join("\n")
}
