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
    if lock.exists() {
        if let Ok(raw) = fs::read_to_string(&lock) {
            if let Ok(ts) = raw.trim().parse::<i64>() {
                if now.saturating_sub(ts) < 30 * 60 * 1000 {
                    return None;
                }
            }
        }
    }
    let _ = fs::write(&lock, now.to_string());
    let out = f();
    let _ = fs::remove_file(&lock);
    Some(out)
}
