use std::collections::BTreeMap;
use std::path::{Path, PathBuf};
use std::time::{SystemTime, UNIX_EPOCH};

use rusqlite::{params, Connection, OptionalExtension};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};

use crate::flags::parse_flags;
use crate::research_engine::ResolvedUniversity;

const MAX_PAYLOAD: usize = 2 * 1024 * 1024;
const INSTITUTION_TTL: u64 = 604_800;

pub fn build_cache_key(
    source: &str,
    query: &str,
    limit: usize,
    peer_reviewed: bool,
    since: Option<u32>,
    institution_ids: &[String],
) -> String {
    let mut ids = institution_ids.to_vec();
    ids.sort();
    let data = serde_json::to_vec(&(
        source,
        crate::collapse_spaces(query).to_ascii_lowercase(),
        limit,
        peer_reviewed,
        since,
        ids,
    ))
    .expect("cache key is serializable");
    hex::encode(Sha256::digest(data))
}

pub fn default_cache_path(override_dir: Option<&str>) -> PathBuf {
    if let Some(dir) = override_dir
        .map(str::to_owned)
        .or_else(|| std::env::var("DMB_RESEARCH_CACHE_DIR").ok())
        .filter(|v| !v.is_empty())
    {
        let p = PathBuf::from(dir);
        return if p.extension().is_some_and(|e| e.eq_ignore_ascii_case("db")) {
            p
        } else {
            p.join("research-cache.db")
        };
    }
    if let Ok(cwd) = std::env::current_dir() {
        if cwd.join(".scratch").exists() || cwd.join(".git").exists() {
            let scratch = cwd.join(".scratch");
            if std::fs::create_dir_all(&scratch).is_ok() {
                let ignore = scratch.join(".gitignore");
                let _ = std::fs::OpenOptions::new()
                    .write(true)
                    .create_new(true)
                    .open(ignore)
                    .and_then(|mut f| std::io::Write::write_all(&mut f, b"*\n"));
            }
            return scratch.join("cache").join("research-cache.db");
        }
    }
    if let Some(base) = std::env::var_os("XDG_CACHE_HOME")
        .or_else(|| std::env::var_os("LOCALAPPDATA"))
        .map(PathBuf::from)
        .filter(|p| !p.as_os_str().is_empty())
    {
        return base.join("deepmodebot").join("research-cache.db");
    }
    if let Some(home) = std::env::var_os("HOME")
        .or_else(|| std::env::var_os("USERPROFILE"))
        .map(PathBuf::from)
        .filter(|p| !p.as_os_str().is_empty())
    {
        return home.join(".cache").join("deepmodebot").join("research-cache.db");
    }
    std::env::temp_dir().join("deepmodebot-research-cache.db")
}

fn now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs()
        .min(i64::MAX as u64) as i64
}

fn open(path: &Path) -> Result<Connection, String> {
    if let Some(parent) = path.parent().filter(|p| !p.as_os_str().is_empty()) {
        std::fs::create_dir_all(parent).map_err(|e| e.to_string())?;
    }
    let db = Connection::open(path).map_err(|e| e.to_string())?;
    db.execute_batch("PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA foreign_keys=ON; CREATE TABLE IF NOT EXISTS research_cache(cache_key TEXT PRIMARY KEY, source TEXT NOT NULL, query TEXT NOT NULL, payload_json TEXT NOT NULL, cached_at_epoch INTEGER NOT NULL, expires_at_epoch INTEGER NOT NULL, hit_count INTEGER NOT NULL DEFAULT 0); CREATE INDEX IF NOT EXISTS research_cache_expiry ON research_cache(expires_at_epoch); CREATE INDEX IF NOT EXISTS research_cache_source ON research_cache(source);").map_err(|e| e.to_string())?;
    Ok(db)
}

pub fn get<T: serde::de::DeserializeOwned>(path: &Path, key: &str) -> Result<Option<T>, String> {
    let db = open(path)?;
    let time = now();
    db.execute(
        "DELETE FROM research_cache WHERE cache_key=?1 AND expires_at_epoch<=?2",
        params![key, time],
    )
    .map_err(|e| e.to_string())?;
    let payload: Option<String> = db
        .query_row(
            "SELECT payload_json FROM research_cache WHERE cache_key=?1",
            [key],
            |r| r.get(0),
        )
        .optional()
        .map_err(|e| e.to_string())?;
    match payload {
        Some(payload) => {
            let value = serde_json::from_str(&payload).map_err(|e| e.to_string())?;
            db.execute(
                "UPDATE research_cache SET hit_count=hit_count+1 WHERE cache_key=?1",
                [key],
            )
            .map_err(|e| e.to_string())?;
            Ok(Some(value))
        }
        None => Ok(None),
    }
}

pub fn put<T: Serialize>(
    path: &Path,
    key: &str,
    source: &str,
    query: &str,
    value: &T,
    ttl: u64,
) -> Result<(), String> {
    let payload = serde_json::to_string(value).map_err(|e| e.to_string())?;
    if payload.len() > MAX_PAYLOAD {
        return Ok(());
    }
    let db = open(path)?;
    let time = now();
    let expiry = time.saturating_add(ttl.min(i64::MAX as u64) as i64);
    let _ = db.execute(
        "DELETE FROM research_cache WHERE expires_at_epoch<=?1",
        [time],
    );
    db.execute("INSERT INTO research_cache(cache_key,source,query,payload_json,cached_at_epoch,expires_at_epoch) VALUES(?1,?2,?3,?4,?5,?6) ON CONFLICT(cache_key) DO UPDATE SET source=excluded.source,query=excluded.query,payload_json=excluded.payload_json,cached_at_epoch=excluded.cached_at_epoch,expires_at_epoch=excluded.expires_at_epoch", params![key, source, query, payload, time, expiry]).map_err(|e| e.to_string())?;
    Ok(())
}

pub fn get_institution(path: &Path, name: &str) -> Result<Option<ResolvedUniversity>, String> {
    get(
        path,
        &build_cache_key("institution", name, 0, false, None, &[]),
    )
}
pub fn put_institution(path: &Path, name: &str, value: &ResolvedUniversity) -> Result<(), String> {
    put(
        path,
        &build_cache_key("institution", name, 0, false, None, &[]),
        "institution",
        name,
        value,
        INSTITUTION_TTL,
    )
}

#[derive(Debug, Serialize, Deserialize)]
pub struct CacheStats {
    pub total_entries: u64,
    pub active_entries: u64,
    pub expired_entries: u64,
    pub total_hits: u64,
    pub by_source: BTreeMap<String, u64>,
    pub path: PathBuf,
}
pub fn cache_stats(path: &Path) -> Result<CacheStats, String> {
    let db = open(path)?;
    let (total_entries, active_entries, total_hits): (u64, u64, u64) = db.query_row("SELECT COUNT(*), COALESCE(SUM(expires_at_epoch>?1),0), COALESCE(SUM(hit_count),0) FROM research_cache", [now()], |r| Ok((r.get(0)?,r.get(1)?,r.get(2)?))).map_err(|e| e.to_string())?;
    let mut stmt = db
        .prepare("SELECT source,COUNT(*) FROM research_cache GROUP BY source")
        .map_err(|e| e.to_string())?;
    let by_source = stmt
        .query_map([], |r| Ok((r.get(0)?, r.get(1)?)))
        .map_err(|e| e.to_string())?
        .collect::<Result<BTreeMap<_, _>, _>>()
        .map_err(|e| e.to_string())?;
    Ok(CacheStats {
        total_entries,
        active_entries,
        expired_entries: total_entries - active_entries,
        total_hits,
        by_source,
        path: path.to_path_buf(),
    })
}
pub fn prune_expired(path: &Path) -> Result<usize, String> {
    open(path)?
        .execute(
            "DELETE FROM research_cache WHERE expires_at_epoch<=?1",
            [now()],
        )
        .map_err(|e| e.to_string())
}
pub fn clear_cache(path: &Path) -> Result<usize, String> {
    open(path)?
        .execute("DELETE FROM research_cache", [])
        .map_err(|e| e.to_string())
}
pub fn execute_cache_stats(args: &[String]) -> Result<String, String> {
    let flags = parse_flags(args, &["cache-dir"], &["prune", "clear", "json"])?;
    if flags.help_requested {
        return Ok(
            "Usage: dmb-net cache-stats [--cache-dir PATH] [--prune] [--clear] [--json]\n".into(),
        );
    }
    let path = default_cache_path(
        flags
            .is_explicit("cache-dir")
            .then(|| flags.get_str("cache-dir", "")),
    );
    if flags.get_bool("clear", false) {
        clear_cache(&path)?;
    }
    if flags.get_bool("prune", false) {
        prune_expired(&path)?;
    }
    let stats = cache_stats(&path)?;
    if flags.get_bool("json", false) {
        Ok(format!(
            "{}\n",
            serde_json::to_string_pretty(&stats).map_err(|e| e.to_string())?
        ))
    } else {
        Ok(format!(
            "Cache: {}\nEntries: {} active, {} expired; hits: {}\n",
            path.display(),
            stats.active_entries,
            stats.expired_entries,
            stats.total_hits
        ))
    }
}
pub fn run_cache_stats(args: &[String]) -> Result<(), String> {
    print!("{}", execute_cache_stats(args)?);
    Ok(())
}
