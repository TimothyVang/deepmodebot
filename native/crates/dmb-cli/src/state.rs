use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::time::Duration;
use std::path::{Path, PathBuf};

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct InstallState {
    #[serde(default)]
    pub clients: Vec<String>,
    #[serde(rename = "autoUpdate", default)]
    pub auto_update: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    #[serde(rename = "lastResult", default, skip_serializing_if = "Option::is_none")]
    pub last_result: Option<Value>,
    #[serde(rename = "lastUpdate", default, skip_serializing_if = "Option::is_none")]
    pub last_update: Option<String>,
    #[serde(rename = "pkgRoot", default, skip_serializing_if = "Option::is_none")]
    pub pkg_root: Option<String>,
    #[serde(rename = "executableSha256", default, skip_serializing_if = "Option::is_none")]
    pub executable_sha256: Option<String>,
    #[serde(rename = "runtimeSha256", default, skip_serializing_if = "Option::is_none")]
    pub runtime_sha256: Option<String>,
}

pub fn state_dir() -> PathBuf {
    dmb_core::paths::deepmodebot_home()
}

fn state_path() -> PathBuf {
    state_dir().join("state.json")
}

fn log_path() -> PathBuf {
    state_dir().join("update.log")
}

pub fn read_state() -> InstallState {
    fs::read_to_string(state_path())
        .ok()
        .and_then(|s| serde_json::from_str(&s).ok())
        .unwrap_or_default()
}

pub fn write_state(state: &InstallState) -> Result<(), String> {
    fs::create_dir_all(state_dir()).map_err(|e| e.to_string())?;
    let body = format!("{}\n", dmb_core::json::to_pretty(state));
    dmb_core::paths::atomic_write_text(&state_path(), &body).map_err(|e| e.to_string())
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BinaryBackup {
    pub destination: PathBuf,
    pub backup: Option<PathBuf>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct UpgradeJournal {
    pub previous: InstallState,
    pub binaries: Vec<BinaryBackup>,
}

pub fn read_journal() -> Result<Option<UpgradeJournal>, String> {
    let path = state_dir().join("upgrade-journal.json");
    match fs::read_to_string(path) {
        Ok(body) => serde_json::from_str(&body).map(Some).map_err(|e| e.to_string()),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(e) => Err(e.to_string()),
    }
}

pub fn write_journal(journal: &UpgradeJournal) -> Result<(), String> {
    fs::create_dir_all(state_dir()).map_err(|e| e.to_string())?;
    let body = format!("{}\n", dmb_core::json::to_pretty(journal));
    dmb_core::paths::atomic_write_text(&state_dir().join("upgrade-journal.json"), &body)
        .map_err(|e| e.to_string())
}

pub fn clear_journal() -> Result<(), String> {
    match fs::remove_file(state_dir().join("upgrade-journal.json")) {
        Ok(()) => Ok(()),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(()),
        Err(e) => Err(e.to_string()),
    }
}

pub fn clear_state() {
    let _ = fs::remove_file(state_path());
}

pub fn log(message: &str) {
    let _ = fs::create_dir_all(state_dir());
    let lp = log_path();
    let line = format!("[{}] {message}\n", dmb_core::time::now_iso8601_ms());
    if let Ok(mut f) = OpenOptions::new().create(true).append(true).open(&lp) {
        let _ = f.write_all(line.as_bytes());
    }
    if let Ok(content) = fs::read_to_string(&lp) {
        let lines: Vec<&str> = content.split('\n').collect();
        if lines.len() > 600 {
            let kept = lines[lines.len() - 500..].join("\n");
            let _ = fs::write(&lp, kept);
        }
    }
}

const LOCK_STALE_MS: i64 = 30 * 60 * 1000;

struct LockFileGuard {
    path: PathBuf,
}

impl Drop for LockFileGuard {
    fn drop(&mut self) {
        let _ = fs::remove_file(&self.path);
    }
}

struct UpgradeLock {
    file: fs::File,
}

impl Drop for UpgradeLock {
    fn drop(&mut self) {
        let _ = self.file.unlock();
    }
}

fn lock_is_stale(lock: &Path, now_ms: i64) -> bool {
    if let Some(ts) = fs::read_to_string(lock)
        .ok()
        .and_then(|raw| raw.trim().parse::<i64>().ok())
    {
        return now_ms.saturating_sub(ts) >= LOCK_STALE_MS;
    }
    fs::metadata(lock)
        .ok()
        .and_then(|m| m.modified().ok())
        .and_then(|mtime| mtime.elapsed().ok())
        .map(|age| age >= Duration::from_millis(LOCK_STALE_MS as u64))
        .unwrap_or(false)
}

fn with_lock_in<T, F: FnOnce() -> T>(lock_dir: &Path, f: F) -> Option<T> {
    fs::create_dir_all(lock_dir).ok()?;
    let file = OpenOptions::new().read(true).write(true).create(true).truncate(false)
        .open(lock_dir.join("upgrade.guard")).ok()?;
    file.try_lock().ok()?;
    let _upgrade = UpgradeLock { file };
    let lock = lock_dir.join("update.lock");
    let now = dmb_core::time::now_unix_ms();
    for attempt in 0..2 {
        match OpenOptions::new().write(true).create_new(true).open(&lock) {
            Ok(mut file) => {
                let _ = write!(file, "{now}");
                drop(file);
                let _guard = LockFileGuard { path: lock };
                return Some(f());
            }
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => {
                if lock_is_stale(&lock, now) && attempt == 0 {
                    let _ = fs::remove_file(&lock);
                    continue;
                }
                return None;
            }
            Err(_) => return None,
        }
    }
    None
}

pub fn with_lock<T, F: FnOnce() -> T>(f: F) -> Option<T> {
    with_lock_in(&state_dir(), f)
}

#[cfg(test)]
mod tests {
    use super::*;
    use dmb_core::crypto::random_hex;

    #[test]
    fn autonomy_install_preserves_fresh_empty_lock_reclaims_stale_and_drops_on_panic() {
        let dir = std::env::temp_dir().join(format!("dmb-cli-lock-{}", random_hex(6)));
        fs::create_dir_all(&dir).unwrap();
        let lock = dir.join("update.lock");

        // Fresh empty lock file (e.g. concurrent writer not yet flushed) must NOT be stolen.
        fs::write(&lock, "").unwrap();
        let stolen = with_lock_in(&dir, || 1usize);
        assert_eq!(stolen, None);
        assert!(lock.exists());

        // Stale timestamp (>= 30m old) IS reclaimed and released cleanly afterward.
        let old_ts = dmb_core::time::now_unix_ms() - LOCK_STALE_MS - 60_000;
        fs::write(&lock, format!("{old_ts}")).unwrap();
        assert_eq!(with_lock_in(&dir, || 42usize), Some(42));
        assert!(!lock.exists());

        let nested = with_lock_in(&dir, || {
            fs::write(&lock, format!("{old_ts}")).unwrap();
            with_lock_in(&dir, || 42usize)
        });
        assert_eq!(nested, Some(None));
        assert!(!lock.exists());
        let panicked = std::panic::catch_unwind(|| {
            with_lock_in(&dir, || -> () {
                panic!("boom");
            });
        });
        assert!(panicked.is_err());
        assert!(!lock.exists());

        let _ = fs::remove_dir_all(&dir);
    }
}
