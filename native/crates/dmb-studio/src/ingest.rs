use crate::store::{RunRecord, Store};
use chrono::{DateTime, SecondsFormat, Utc};
use serde_json::{json, Value};
use std::collections::HashMap;
use std::fs::File;
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

pub struct Watcher {
    pub store: Arc<Store>,
    pub home: PathBuf,
    seen: Mutex<HashMap<PathBuf, i128>>,
}

impl Watcher {
    pub fn new(store: Arc<Store>) -> Self {
        Self {
            store,
            home: dmb_core::paths::home_dir(),
            seen: Mutex::new(HashMap::new()),
        }
    }

    pub fn with_home(store: Arc<Store>, home: PathBuf) -> Self {
        Self {
            store,
            home,
            seen: Mutex::new(HashMap::new()),
        }
    }

    pub fn start(self: Arc<Self>) -> tokio::task::JoinHandle<()> {
        tokio::spawn(async move {
            let _ = self.scan_once();
            let mut interval = tokio::time::interval(Duration::from_secs(45));
            interval.tick().await;
            loop {
                interval.tick().await;
                let _ = self.scan_once();
            }
        })
    }

    pub fn scan_once(&self) -> usize {
        if self.home.as_os_str().is_empty() {
            return 0;
        }
        let cutoff = SystemTime::now()
            .checked_sub(Duration::from_secs(72 * 3600))
            .unwrap_or(UNIX_EPOCH);

        let mut candidates: Vec<(&str, PathBuf)> = Vec::new();
        // 1. agy: ~/.gemini/antigravity-cli/brain/*/.system_generated/logs/transcript.jsonl
        let agy_brain = self.home.join(".gemini").join("antigravity-cli").join("brain");
        if let Ok(entries) = std::fs::read_dir(&agy_brain) {
            for ent in entries.flatten() {
                let p = ent
                    .path()
                    .join(".system_generated")
                    .join("logs")
                    .join("transcript.jsonl");
                if p.is_file() {
                    candidates.push(("agy", p));
                }
            }
        }
        // 2. claude: ~/.claude/projects/*/*.jsonl
        let claude_proj = self.home.join(".claude").join("projects");
        if let Ok(dirs) = std::fs::read_dir(&claude_proj) {
            for dir in dirs.flatten() {
                if let Ok(files) = std::fs::read_dir(dir.path()) {
                    for f in files.flatten() {
                        let p = f.path();
                        if p.is_file() && p.extension().and_then(|e| e.to_str()) == Some("jsonl") {
                            candidates.push(("claude", p));
                        }
                    }
                }
            }
        }
        // 3. omp: ~/.omp/agent/sessions/*.jsonl
        let omp_sess = self.home.join(".omp").join("agent").join("sessions");
        if let Ok(files) = std::fs::read_dir(&omp_sess) {
            for f in files.flatten() {
                let p = f.path();
                if p.is_file() && p.extension().and_then(|e| e.to_str()) == Some("jsonl") {
                    candidates.push(("omp", p));
                }
            }
        }

        let mut ingested = 0;
        for (harness_id, path) in candidates {
            let Ok(meta) = std::fs::metadata(&path) else {
                continue;
            };
            if meta.is_dir() {
                continue;
            }
            let Ok(mtime) = meta.modified() else {
                continue;
            };
            if mtime < cutoff {
                continue;
            }
            let mtime_nanos = mtime
                .duration_since(UNIX_EPOCH)
                .map(|d| d.as_nanos() as i128)
                .unwrap_or(0);
            {
                let mut seen = self.seen.lock().unwrap_or_else(|e| e.into_inner());
                if seen.get(&path).copied() == Some(mtime_nanos) {
                    continue;
                }
                seen.insert(path.clone(), mtime_nanos);
            }
            if self.ingest_transcript(harness_id, &path, &meta, mtime) {
                ingested += 1;
            }
        }
        ingested
    }

    fn ingest_transcript(
        &self,
        harness_id: &str,
        path: &Path,
        meta: &std::fs::Metadata,
        mtime: SystemTime,
    ) -> bool {
        let Ok(file) = File::open(path) else {
            return false;
        };
        let reader = BufReader::new(file);
        let mut first_prompt = String::new();
        let mut line_count = 0usize;

        for line_res in reader.lines() {
            let Ok(line) = line_res else {
                break;
            };
            line_count += 1;
            if first_prompt.is_empty() && line_count <= 40 {
                if let Ok(Value::Object(obj)) = serde_json::from_str::<Value>(&line) {
                    for k in ["prompt", "text", "content", "user_input"] {
                        if let Some(s) = obj.get(k).and_then(|v| v.as_str()) {
                            let t = s.trim();
                            if t.len() > 4 {
                                first_prompt = if t.len() > 220 {
                                    let mut cut = 220;
                                    while cut > 0 && !t.is_char_boundary(cut) {
                                        cut -= 1;
                                    }
                                    format!("{}...", &t[..cut])
                                } else {
                                    t.to_string()
                                };
                                break;
                            }
                        }
                    }
                }
            }
            if line_count > 5000 {
                break;
            }
        }
        if line_count == 0 {
            return false;
        }

        let clean = dmb_core::paths::lexically_normalize(path);
        let key_str = format!("{harness_id}:{}", clean.to_string_lossy());
        let sum = dmb_core::crypto::sha256_hex(key_str.as_bytes());
        let id = format!("cli-{}", &sum[..16]);

        let file_name = path
            .file_name()
            .map(|s| s.to_string_lossy().to_string())
            .unwrap_or_default();
        let parent_name = path
            .parent()
            .and_then(|p| p.file_name())
            .map(|s| s.to_string_lossy().to_string())
            .unwrap_or_default();

        let name = if harness_id == "omp" {
            format!("omp-session:{}", file_name.trim_end_matches(".jsonl"))
        } else {
            format!("{harness_id}-session:{parent_name}")
        };

        let ts: DateTime<Utc> = mtime.into();
        let ts_iso = ts.to_rfc3339_opts(SecondsFormat::Nanos, true);

        let mut rec = RunRecord {
            id: id.clone(),
            trace_id: id,
            session_name: "cli-sessions".to_string(),
            name,
            run_type: "chain".to_string(),
            status: "success".to_string(),
            harness: harness_id.to_string(),
            start_time: ts_iso.clone(),
            end_time: ts_iso,
            inputs: json!({
                "source_file": file_name,
                "prompt": first_prompt,
                "events": line_count,
            }),
            outputs: json!({
                "size_bytes": meta.len(),
                "events": line_count,
            }),
            tags: vec!["auto-ingested".to_string(), harness_id.to_string()],
            ..Default::default()
        };
        self.store.upsert_run(&mut rec).is_ok()
    }
}
