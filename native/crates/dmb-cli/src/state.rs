use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::PathBuf;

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

pub fn write_state(state: &InstallState) {
    let _ = fs::create_dir_all(state_dir());
    let body = format!("{}\n", dmb_core::json::to_pretty(state));
    let _ = dmb_core::paths::atomic_write_text(&state_path(), &body);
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

pub fn with_lock<T, F: FnOnce() -> T>(f: F) -> Option<T> {
    let _ = fs::create_dir_all(state_dir());
    let lock = state_dir().join("update.lock");
    let now = dmb_core::time::now_unix_ms();
    for attempt in 0..2 {
        match OpenOptions::new().write(true).create_new(true).open(&lock) {
            Ok(mut file) => {
                let _ = write!(file, "{now}");
                drop(file);
                let out = f();
                let _ = fs::remove_file(&lock);
                return Some(out);
            }
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => {
                let stale = fs::read_to_string(&lock)
                    .ok()
                    .and_then(|raw| raw.trim().parse::<i64>().ok())
                    .map(|ts| now.saturating_sub(ts) >= 30 * 60 * 1000)
                    .unwrap_or(true);
                if stale && attempt == 0 {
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
