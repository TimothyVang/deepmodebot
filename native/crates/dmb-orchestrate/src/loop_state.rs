//! Crash-safe progress of one goal loop. `run-state.json` exists only while a run is unfinished, so
//! finding one without a live lock means that run was interrupted and can continue.

use crate::cli::atomic_write_text_contained;
use dmb_core::time::now_iso8601;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::BTreeMap;
use std::fs::{self, File, TryLockError};
use std::path::{Path, PathBuf};
use std::thread;
use std::time::Duration;

const STATE_FILE: &str = "run-state.json";
const LOCK_FILE: &str = "run.lock";
const QUOTA_POLL_MINUTES: f64 = 15.0;
const MAX_RETRY_BACKOFF_SECONDS: f64 = 600.0;

/// What must still match for an interrupted run to continue instead of starting over.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct RunIdentity {
    pub frontmatter_sha256: String,
    pub harness: String,
    pub active_sprint: Option<i64>,
    pub is_improve: bool,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct RunState {
    pub identity: RunIdentity,
    pub run_id: String,
    /// `dmb loop` arguments that continue this run from any directory.
    pub args: Vec<String>,
    pub pid: u32,
    pub phase: String,
    pub updated_at: String,
    /// Last iteration whose harness was launched. An interrupted launch still counts, so a loop that
    /// keeps dying can never launch more than `max_iterations` times.
    pub iteration: usize,
    pub limit: usize,
    pub spent_usd: f64,
    pub guard_digest: String,
    pub escalated: bool,
    pub on_fallback: bool,
    pub consecutive_failures: usize,
    pub harness_failures: usize,
    pub unchanged: usize,
    pub quota_waited_minutes: f64,
}

/// Claims the goal for this process and continues its interrupted run, or starts `new`. Keep the
/// returned file open for the whole run: it holds the lock, which the OS releases when the process
/// dies, however it dies. The error carries the exit code.
pub fn begin(log_dir: &Path, new: RunState, fresh: bool) -> Result<(File, RunState), (String, u8)> {
    let lock = lock(log_dir).map_err(|e| (e, 1))?;
    let mut state = RunState::resume_or(new, log_dir, fresh).map_err(|e| (e, 4))?;
    state.save(log_dir, "checking");
    Ok((lock, state))
}

fn lock(log_dir: &Path) -> Result<File, String> {
    let file = File::options()
        .create(true)
        .truncate(false)
        .write(true)
        .open(log_dir.join(LOCK_FILE))
        .map_err(|e| format!("cannot open the loop lock: {e}"))?;
    // `loop status` takes the lock for an instant to see whether a run is alive.
    for _ in 0..10 {
        match file.try_lock() {
            Ok(()) => return Ok(file),
            Err(TryLockError::WouldBlock) => thread::sleep(Duration::from_millis(50)),
            Err(TryLockError::Error(e)) => return Err(format!("cannot lock the loop: {e}")),
        }
    }
    let owner = RunState::load(log_dir).map(|s| format!(" (pid {}, iteration {})", s.pid, s.iteration));
    Err(format!("another `dmb loop` is already running this goal{}", owner.unwrap_or_default()))
}

pub fn is_running(log_dir: &Path) -> bool {
    File::options()
        .write(true)
        .open(log_dir.join(LOCK_FILE))
        .is_ok_and(|f| matches!(f.try_lock(), Err(TryLockError::WouldBlock)))
}

/// `run-state.json` files left by runs that are no longer alive, with their log directories.
pub fn interrupted(root: &Path) -> Vec<(PathBuf, RunState)> {
    let mut found: Vec<_> = fs::read_dir(root.join(".scratch/loop"))
        .into_iter()
        .flatten()
        .flatten()
        .map(|entry| entry.path())
        .filter(|dir| !is_running(dir))
        .filter_map(|dir| RunState::load(&dir).map(|state| (dir, state)))
        .collect();
    found.sort_by(|a, b| a.0.cmp(&b.0));
    found
}

impl RunState {
    pub fn load(log_dir: &Path) -> Option<Self> {
        serde_json::from_str(&fs::read_to_string(log_dir.join(STATE_FILE)).ok()?).ok()
    }

    /// Continues the interrupted run in `log_dir`, or returns `new` when there is none to continue.
    /// Fails when protected files changed since the interruption: the baseline that proves the agent
    /// left them alone is gone, so the run must not silently adopt the changed files.
    fn resume_or(new: Self, log_dir: &Path, fresh: bool) -> Result<Self, String> {
        let prior = if fresh { None } else { Self::load(log_dir) };
        let Some(prior) = prior.filter(|p| p.identity == new.identity) else {
            return Ok(new);
        };
        if prior.guard_digest != new.guard_digest {
            return Err("protected files or guardrail configs changed while this loop was interrupted; \
                 restore them, or rerun with --fresh to accept them and start over"
                .to_string());
        }
        eprintln!(
            "continuing interrupted run {}: {} of {} iterations used, ${:.4} spent",
            prior.run_id, prior.iteration, new.limit, prior.spent_usd
        );
        Ok(Self { args: new.args, pid: new.pid, limit: new.limit, ..prior })
    }

    pub fn save(&mut self, log_dir: &Path, phase: &str) {
        self.phase = phase.to_string();
        self.updated_at = now_iso8601();
        let text = serde_json::to_string_pretty(self).expect("plain data serializes");
        if let Err(e) = atomic_write_text_contained(&log_dir.join(STATE_FILE), &text, log_dir) {
            eprintln!("warning: this loop cannot be resumed if it is interrupted: {e}");
        }
    }

    pub fn clear(log_dir: &Path) {
        let _ = fs::remove_file(log_dir.join(STATE_FILE));
    }

    pub fn harness_args<'a>(&self, fields: &'a BTreeMap<String, String>) -> &'a str {
        let key = match (self.on_fallback, self.escalated) {
            (true, _) => "fallback_harness_args",
            (false, true) => "escalate_harness_args",
            (false, false) => "harness_args",
        };
        fields.get(key).map(String::as_str).unwrap_or("")
    }

    /// Switches to the fallback harness arguments once; `false` when there are none left to try.
    pub fn use_fallback(&mut self, fields: &BTreeMap<String, String>) -> bool {
        let switched = !self.on_fallback && fields.contains_key("fallback_harness_args");
        self.on_fallback |= switched;
        switched
    }

    /// Records how the harness ended (`None` is a timeout). Returns how long to wait before the next
    /// iteration, or the stop reason once it has failed more than `harness_retries` times in a row.
    pub fn after_harness(
        &mut self,
        exit: Option<i32>,
        fields: &BTreeMap<String, String>,
    ) -> Result<Duration, &'static str> {
        if exit == Some(0) {
            self.harness_failures = 0;
            self.quota_waited_minutes = 0.0;
            return Ok(Duration::ZERO);
        }
        self.harness_failures += 1;
        let retries = number(fields, "harness_retries", 2.0) as usize;
        let base = number(fields, "harness_retry_backoff_seconds", 10.0);
        if self.harness_failures > retries {
            return Err(if exit.is_none() { "harness_timeout" } else { "harness_failure" });
        }
        let delay = base * 2f64.powi(self.harness_failures.min(16) as i32 - 1);
        Ok(Duration::from_secs_f64(delay.min(MAX_RETRY_BACKOFF_SECONDS)))
    }

    /// Sleeps until the next quota probe. `false` once this outage used up `quota_wait_minutes`.
    pub fn wait_for_quota(&mut self, log_dir: &Path, fields: &BTreeMap<String, String>) -> bool {
        let left = number(fields, "quota_wait_minutes", 0.0) - self.quota_waited_minutes;
        if left <= 0.0 {
            return false;
        }
        let nap = left.min(QUOTA_POLL_MINUTES);
        eprintln!("iteration {}: usage limit reached; trying again in {nap:.0} min", self.iteration);
        self.save(log_dir, "waiting_quota");
        thread::sleep(Duration::from_secs_f64(nap * 60.0));
        self.quota_waited_minutes += nap;
        self.on_fallback = false;
        true
    }

    pub fn guidance(&self, status_command: &str, running: bool) -> Value {
        let used = format!("{} of {} iterations used, ${:.4} spent", self.iteration, self.limit, self.spent_usd);
        if running {
            return json!({
                "state": "running",
                "next_action": format!("Process {} is running it ({}; {used}). Check again with `{status_command}`.", self.pid, self.phase),
                "resume_command": status_command,
            });
        }
        json!({
            "state": "interrupted",
            "next_action": format!("The run stopped without finishing ({used}). Continue it with `dmb loop resume`."),
            "resume_command": "dmb loop resume",
        })
    }
}

fn number(fields: &BTreeMap<String, String>, key: &str, default: f64) -> f64 {
    fields.get(key).and_then(|v| v.parse().ok()).unwrap_or(default)
}

pub fn validate_fields(fields: &BTreeMap<String, String>, goal_label: &str) -> Result<(), String> {
    if fields.get("harness_retries").is_some_and(|v| v.parse::<u32>().is_err()) {
        return Err(format!("{goal_label}: harness_retries must be a non-negative integer"));
    }
    for key in ["harness_retry_backoff_seconds", "quota_wait_minutes"] {
        let value = fields.get(key).map_or(Ok(0.0), |v| v.parse::<f64>());
        // A week is longer than any subscription window and keeps the sleep in range.
        if !value.is_ok_and(|v| (0.0..=10_080.0).contains(&v)) {
            return Err(format!("{goal_label}: {key} must be a number from 0 to 10080"));
        }
    }
    Ok(())
}
