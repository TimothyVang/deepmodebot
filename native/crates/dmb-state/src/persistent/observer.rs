use super::config::ObserverSettings;
use super::library::{check_git_facts, Library, MemoryBasis, MemoryKind, MemoryState, MemoryStore};
use chrono::{DateTime, Utc};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::LazyLock;

const CHARS_PER_TOKEN: f64 = 2.3;
const MAX_SPAN_CHARS: usize = 120_000;
const MAX_MEMORY_LINES: usize = 200;
const SPEND_DAYS_KEPT: usize = 31;

pub const OBSERVER_SYSTEM_PROMPT: &str = "\
You are the dedicated background note-taker for a persistent Red Citadel / Deepmodebot agent.
Read the compact transcript span and return STRICT JSON (no markdown fences) with this schema:
{
  \"sessionTitle\": \"short title\",
  \"summary\": \"concise 2-4 sentence summary of session progress\",
  \"observations\": [{\"priority\": \"high|normal|low\", \"text\": \"dated observation\"}],
  \"openThreads\": [\"open question, blocker, or pending check\"],
  \"activeWork\": [{\"item\": \"task in flight\", \"status\": \"in-progress|blocked|verifying\", \"checkout\": \"branch or path\", \"sha\": \"optional commit sha\", \"evidence\": \"verified command or output\", \"nextGate\": \"next verification step\"}],
  \"decisions\": [{\"statement\": \"decision made\", \"reason\": \"why\", \"entryId\": \"source entry id\"}],
  \"memoryCandidates\": [{\"kind\": \"decision|lesson|finding|ioc|ttp|context|goal|preference|rejected\", \"statement\": \"durable fact\", \"reason\": \"why it matters\", \"quote\": \"short verbatim owner quote\", \"entryId\": \"source entry id\", \"about\": [\"[[topic]]\"]}],
  \"awareness\": [{\"kind\": \"Working|Confirmed|Blocked\", \"text\": \"short safe status <=160 chars using vocabulary from the cited entry\", \"entryId\": \"source entry id\"}]
}
Rules:
- Never include secrets, tokens, passwords, private keys, or raw credentials.
- Do not duplicate existing memories shown to you.
- Prefer exact file paths, commit SHAs, test commands, and error messages over vague prose.
- Every memory candidate stays in state 'candidate' until the owner confirms it.";

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ObservationItem {
    #[serde(default = "default_priority")]
    pub priority: String,
    pub text: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ActiveWorkItem {
    pub item: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub checkout: String,
    #[serde(default)]
    pub sha: String,
    #[serde(default)]
    pub evidence: String,
    #[serde(default)]
    pub next_gate: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DecisionItem {
    pub statement: String,
    #[serde(default)]
    pub reason: String,
    #[serde(default)]
    pub entry_id: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct MemoryCandidateItem {
    #[serde(default = "default_kind")]
    pub kind: String,
    pub statement: String,
    #[serde(default)]
    pub reason: String,
    #[serde(default)]
    pub quote: Option<String>,
    #[serde(default)]
    pub entry_id: String,
    #[serde(default)]
    pub about: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AwarenessItem {
    pub kind: String,
    pub text: String,
    pub entry_id: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ObserverOutput {
    #[serde(default)]
    pub session_title: Option<String>,
    #[serde(default)]
    pub summary: Option<String>,
    #[serde(default)]
    pub observations: Vec<ObservationItem>,
    #[serde(default)]
    pub open_threads: Vec<String>,
    #[serde(default)]
    pub active_work: Vec<ActiveWorkItem>,
    #[serde(default)]
    pub decisions: Vec<DecisionItem>,
    #[serde(default)]
    pub memory_candidates: Vec<MemoryCandidateItem>,
    #[serde(default)]
    pub awareness: Vec<AwarenessItem>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ObserverRunReport {
    pub ran: bool,
    pub reason: Option<String>,
    pub cost_usd: f64,
    pub wrote: Vec<String>,
    pub candidates: usize,
    pub awareness: Option<String>,
    pub last_entry_id: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct SessionCursor {
    last_entry_id: String,
    at: String,
    #[serde(default)]
    title: Option<String>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
struct ObserverState {
    v: u32,
    sessions: BTreeMap<String, SessionCursor>,
    spend: BTreeMap<String, f64>,
}

#[derive(Debug, Clone)]
pub struct SerializedSpan {
    pub text: String,
    pub chars: usize,
    pub first_id: Option<String>,
    pub last_id: Option<String>,
    pub ids: Vec<String>,
}

/// Pluggable cheap-model caller (`@smol` / Haiku / Luna via subscription CLI, or fake in tests).
pub trait ObserverCaller {
    fn complete(&self, system: &str, user: &str) -> Result<(String, f64), String>;
}

/// Subscription-only OMP CLI caller (`omp --no-session --model <model>` with API keys stripped).
#[derive(Debug, Clone)]
pub struct OmpSubprocessCaller {
    pub model: String,
    pub bin: String,
}

impl OmpSubprocessCaller {
    pub fn new(model: impl Into<String>) -> Self {
        Self {
            model: model.into(),
            bin: "omp".to_string(),
        }
    }
}

impl ObserverCaller for OmpSubprocessCaller {
    fn complete(&self, system: &str, user: &str) -> Result<(String, f64), String> {
        let prompt = format!("{system}\n\n---\n\n{user}");
        let mut cmd = Command::new(&self.bin);
        cmd.args(["--no-session", "-p", &prompt]);
        if !self.model.trim().is_empty() && self.model != "@smol" {
            cmd.args(["--model", &self.model]);
        }
        // Subscription-only invariant: strip direct provider API keys in child process.
        for key in [
            "ANTHROPIC_API_KEY",
            "OPENAI_API_KEY",
            "GEMINI_API_KEY",
            "GOOGLE_API_KEY",
            "OPENROUTER_API_KEY",
        ] {
            cmd.env_remove(key);
        }
        let out = cmd
            .output()
            .map_err(|e| format!("spawn observer {}: {e}", self.bin))?;
        if !out.status.success() {
            let err = String::from_utf8_lossy(&out.stderr);
            return Err(format!("observer exited {}: {}", out.status, err.trim()));
        }
        let text = String::from_utf8_lossy(&out.stdout).trim().to_string();
        if text.is_empty() {
            return Err("observer returned empty response".to_string());
        }
        // Approximate nominal cost record for Haiku/Luna tracking (~$0.002/run).
        Ok((text, 0.002))
    }
}

pub struct Observer<'a> {
    pub lib: &'a Library,
    pub bot_folder: String,
    pub state_file: PathBuf,
    pub settings: ObserverSettings,
}

impl<'a> Observer<'a> {
    pub fn new(
        lib: &'a Library,
        bot_folder: impl Into<String>,
        state_file: PathBuf,
        settings: ObserverSettings,
    ) -> Self {
        Self {
            lib,
            bot_folder: bot_folder.into(),
            state_file,
            settings,
        }
    }

    fn load_state(&self) -> ObserverState {
        fs::read_to_string(&self.state_file)
            .ok()
            .and_then(|s| serde_json::from_str::<ObserverState>(&s).ok())
            .unwrap_or(ObserverState {
                v: 1,
                sessions: BTreeMap::new(),
                spend: BTreeMap::new(),
            })
    }

    fn save_state(&self, mut state: ObserverState) -> Result<(), String> {
        let keys: Vec<String> = state.spend.keys().cloned().collect();
        if keys.len() > SPEND_DAYS_KEPT {
            for old in &keys[..keys.len() - SPEND_DAYS_KEPT] {
                state.spend.remove(old);
            }
        }
        if let Some(parent) = self.state_file.parent() {
            fs::create_dir_all(parent)
                .map_err(|e| format!("mkdir {}: {e}", parent.display()))?;
        }
        let tmp = self
            .state_file
            .with_extension(format!("json.{}.tmp", std::process::id()));
        let raw = serde_json::to_string_pretty(&state)
            .map_err(|e| format!("serialize observer state: {e}"))?;
        fs::write(&tmp, format!("{raw}\n"))
            .map_err(|e| format!("write {}: {e}", tmp.display()))?;
        fs::rename(&tmp, &self.state_file)
            .map_err(|e| format!("rename {}: {e}", self.state_file.display()))?;
        Ok(())
    }

    pub fn pending_chars(&self, session_id: &str, entries: &[Value]) -> usize {
        let state = self.load_state();
        let from = state
            .sessions
            .get(session_id)
            .map(|s| s.last_entry_id.as_str());
        serialize_span(entries, from, MAX_SPAN_CHARS).chars
    }

    /// True when note-taker is due: >= 4x minNewTokens while busy, OR >= 1x minNewTokens and idle >= idleMinutes.
    pub fn is_due(
        &self,
        session_id: &str,
        entries: &[Value],
        last_activity_ms: f64,
        now_ms: f64,
    ) -> bool {
        if !self.settings.enabled {
            return false;
        }
        let threshold = (self.settings.min_new_tokens as f64 * CHARS_PER_TOKEN) as usize;
        let pending = self.pending_chars(session_id, entries);
        if pending >= threshold.saturating_mul(4) {
            return true;
        }
        let idle_ms = (self.settings.idle_minutes as f64) * 60_000.0;
        pending >= threshold && (now_ms - last_activity_ms) >= idle_ms
    }

    pub fn run(
        &self,
        caller: &dyn ObserverCaller,
        session_id: &str,
        entries: &[Value],
        project: Option<&str>,
        repo_root: Option<&Path>,
        now: DateTime<Utc>,
    ) -> ObserverRunReport {
        let idle = |reason: &str| ObserverRunReport {
            ran: false,
            reason: Some(reason.to_string()),
            cost_usd: 0.0,
            wrote: Vec::new(),
            candidates: 0,
            awareness: None,
            last_entry_id: None,
        };
        if !self.settings.enabled {
            return idle("note-taker disabled");
        }
        let state = self.load_state();
        let from_id = state
            .sessions
            .get(session_id)
            .map(|s| s.last_entry_id.as_str());
        let span = serialize_span(entries, from_id, MAX_SPAN_CHARS);
        if span.chars == 0 {
            return idle("nothing new to observe");
        }

        let mem_store = MemoryStore::new(self.lib, &self.bot_folder);
        let existing_memories: Vec<String> = mem_store
            .list(Some(&[MemoryState::Active, MemoryState::Candidate]), project)
            .into_iter()
            .take(MAX_MEMORY_LINES)
            .map(|m| m.body.lines().next().unwrap_or("").trim().to_string())
            .filter(|s| !s.is_empty())
            .collect();

        let aw_rel = Library::active_work_rel(&self.bot_folder, project);
        let ot_rel = Library::open_threads_rel(&self.bot_folder, project);
        let prev_active = self.lib.read_doc(&aw_rel).map(|d| d.body);
        let prev_threads = self.lib.read_doc(&ot_rel).map(|d| d.body);
        let git_facts = prev_active
            .as_deref()
            .map(|aw| check_git_facts(aw, repo_root, now).text);

        let day = now.format("%Y-%m-%d").to_string();
        let prompt_ctx = ObserverPromptContext {
            bot_name: &self.bot_folder,
            project,
            today: &day,
            active_work: prev_active.as_deref(),
            git_facts: git_facts.as_deref(),
            open_threads: prev_threads.as_deref(),
            memories: &existing_memories,
            span: &span.text,
        };
        let user_msg = build_observer_user_message(&prompt_ctx);

        let (raw_reply, cost_usd) = match caller.complete(OBSERVER_SYSTEM_PROMPT, &user_msg) {
            Ok(v) => v,
            Err(e) => return idle(&format!("model call failed: {e}")),
        };

        let mut next_state = self.load_state();
        *next_state.spend.entry(day.clone()).or_insert(0.0) += cost_usd;

        let parsed = match parse_observer_output(&raw_reply) {
            Ok(v) => v,
            Err(e) => {
                let _ = self.save_state(next_state);
                return ObserverRunReport {
                    ran: true,
                    reason: Some(format!("unusable answer: {e}")),
                    cost_usd,
                    wrote: Vec::new(),
                    candidates: 0,
                    awareness: None,
                    last_entry_id: None,
                };
            }
        };

        if next_state.sessions.get(session_id).map(|s| s.last_entry_id.as_str()) != from_id {
            let _ = self.save_state(next_state);
            return ObserverRunReport {
                ran: true,
                reason: Some("session already advanced concurrently".to_string()),
                cost_usd,
                wrote: Vec::new(),
                candidates: 0,
                awareness: None,
                last_entry_id: None,
            };
        }

        let awareness = build_safe_awareness(&parsed, entries, &span.ids);
        let fallback_title = next_state
            .sessions
            .get(session_id)
            .and_then(|s| s.title.clone());
        let (title, wrote, candidates) = self.apply_observation_writes(
            &mem_store,
            &parsed,
            session_id,
            project,
            &day,
            fallback_title,
            awareness.as_deref(),
            &existing_memories,
            &now,
        );

        if let Some(last_id) = &span.last_id {
            next_state.sessions.insert(
                session_id.to_string(),
                SessionCursor {
                    last_entry_id: last_id.clone(),
                    at: now.to_rfc3339(),
                    title: Some(title),
                },
            );
        }
        let _ = self.save_state(next_state);

        ObserverRunReport {
            ran: true,
            reason: None,
            cost_usd,
            wrote,
            candidates,
            awareness,
            last_entry_id: span.last_id,
        }
    }

    fn apply_observation_writes(
        &self,
        mem_store: &MemoryStore<'_>,
        parsed: &ObserverOutput,
        session_id: &str,
        project: Option<&str>,
        day: &str,
        fallback_title: Option<String>,
        awareness: Option<&str>,
        existing_memories: &[String],
        now: &DateTime<Utc>,
    ) -> (String, Vec<String>, usize) {
        let mut wrote = Vec::new();
        let aw_rel = Library::active_work_rel(&self.bot_folder, project);
        let ot_rel = Library::open_threads_rel(&self.bot_folder, project);

        if !parsed.active_work.is_empty()
            && self
                .lib
                .write_agent_file(&aw_rel, &render_active_work(&parsed.active_work, now), false)
                .is_ok()
        {
            wrote.push(aw_rel);
        }
        if !parsed.open_threads.is_empty()
            && self
                .lib
                .write_agent_file(&ot_rel, &render_open_threads(&parsed.open_threads, now), false)
                .is_ok()
        {
            wrote.push(ot_rel);
        }
        if !parsed.observations.is_empty() || !parsed.decisions.is_empty() {
            let log_rel = Library::daily_log_rel(&self.bot_folder, project, day);
            let existing = self
                .lib
                .read_doc(&log_rel)
                .map(|d| d.body)
                .unwrap_or_else(|| format!("# Daily Log {day}\n"));
            if self
                .lib
                .write_agent_file(&log_rel, &append_daily_log(&existing, parsed, now), false)
                .is_ok()
            {
                wrote.push(log_rel);
            }
        }
        let title = parsed
            .session_title
            .clone()
            .or(fallback_title)
            .unwrap_or_else(|| format!("session-{}", &session_id[..session_id.len().min(8)]));
        let sess_rel = Library::session_note_rel(&self.bot_folder, day, &title, session_id);
        let sess_body = render_session_note(&title, session_id, parsed, awareness, now);
        if self.lib.write_agent_file(&sess_rel, &sess_body, false).is_ok() {
            wrote.push(sess_rel);
        }

        let candidates = self.write_candidate_memories(
            mem_store,
            &parsed.memory_candidates,
            session_id,
            project,
            existing_memories,
            &mut wrote,
        );
        (title, wrote, candidates)
    }

    fn write_candidate_memories(
        &self,
        mem_store: &MemoryStore<'_>,
        candidates: &[MemoryCandidateItem],
        session_id: &str,
        project: Option<&str>,
        existing_memories: &[String],
        wrote: &mut Vec<String>,
    ) -> usize {
        let existing_norm: BTreeSet<String> = existing_memories
            .iter()
            .map(|s| s.to_ascii_lowercase())
            .collect();
        let scope = project
            .map(|p| format!("project:{p}"))
            .unwrap_or_else(|| "all".to_string());
        let mut count = 0usize;
        for cand in candidates {
            let stmt = redact_secrets(cand.statement.trim());
            if stmt.is_empty() || existing_norm.contains(&stmt.to_ascii_lowercase()) {
                continue;
            }
            let kind = MemoryKind::parse(&cand.kind).unwrap_or(MemoryKind::Context);
            let src = if cand.entry_id.trim().is_empty() {
                format!("session:{session_id}")
            } else {
                format!("session:{session_id}/{}", cand.entry_id.trim())
            };
            let quote = cand
                .quote
                .as_deref()
                .map(|q| redact_secrets(q.trim()))
                .filter(|q| !q.is_empty());
            if let Ok(note) = mem_store.create(
                &stmt,
                Some(&redact_secrets(&cand.reason)),
                kind,
                MemoryBasis::Observed,
                &scope,
                vec![src],
                cand.about.clone(),
                quote,
                Vec::new(),
            ) {
                wrote.push(note.rel_path);
                count += 1;
            }
        }
        count
    }
}

pub fn serialize_span(
    entries: &[Value],
    from_entry_id: Option<&str>,
    max_chars: usize,
) -> SerializedSpan {
    let start_idx = match from_entry_id {
        Some(id) => entries
            .iter()
            .position(|e| e.get("id").and_then(Value::as_str) == Some(id))
            .map(|i| i + 1)
            .unwrap_or(0),
        None => 0,
    };

    let mut lines: Vec<String> = Vec::new();
    let mut ids: Vec<String> = Vec::new();
    for e in &entries[start_idx..] {
        if e.get("type").and_then(Value::as_str) != Some("message") {
            continue;
        }
        let Some(msg) = e.get("message") else {
            continue;
        };
        let id = e
            .get("id")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        let role = msg.get("role").and_then(Value::as_str).unwrap_or("");
        let line = match role {
            "user" => {
                if msg.get("synthetic").and_then(Value::as_bool).unwrap_or(false) {
                    continue;
                }
                let text = redact_secrets(&extract_msg_text(msg));
                if text.trim().is_empty() {
                    continue;
                }
                format!("[{id}] OWNER: {}", clip_chars(&text, 2_000))
            }
            "assistant" => {
                let mut parts = Vec::new();
                let text = redact_secrets(&extract_msg_text(msg));
                if !text.trim().is_empty() {
                    parts.push(clip_chars(&text, 2_000));
                }
                let tools = extract_tool_names(msg);
                if !tools.is_empty() {
                    parts.push(format!("(tools: {})", tools.join(", ")));
                }
                if parts.is_empty() {
                    continue;
                }
                format!("[{id}] AGENT: {}", parts.join(" "))
            }
            "toolResult" => {
                let tool = msg.get("toolName").and_then(Value::as_str).unwrap_or("tool");
                let text = redact_secrets(&extract_msg_text(msg));
                format!("[{id}] TOOL({tool}): {}", clip_chars(&text, 400))
            }
            _ => continue,
        };
        if !id.is_empty() {
            ids.push(id);
        }
        lines.push(line);
    }

    let mut joined = lines.join("\n");
    if joined.chars().count() > max_chars {
        let total = joined.chars().count();
        let skip = total - max_chars;
        joined = joined.chars().skip(skip).collect();
    }
    let chars = joined.chars().count();
    SerializedSpan {
        text: joined,
        chars,
        first_id: ids.first().cloned(),
        last_id: ids.last().cloned(),
        ids,
    }
}

pub fn parse_observer_output(raw: &str) -> Result<ObserverOutput, String> {
    let trimmed = raw.trim();
    let candidate = if let Some(stripped) = trimmed
        .strip_prefix("```json")
        .or_else(|| trimmed.strip_prefix("```"))
    {
        stripped.trim().trim_end_matches("```").trim()
    } else if let (Some(start), Some(end)) = (trimmed.find('{'), trimmed.rfind('}')) {
        &trimmed[start..=end]
    } else {
        trimmed
    };
    serde_json::from_str::<ObserverOutput>(candidate).map_err(|e| format!("invalid JSON: {e}"))
}

/// Redact common credentials, bearer tokens, private keys, and URL basic-auth passwords.
pub fn redact_secrets(text: &str) -> String {
    static PATTERNS: LazyLock<Vec<Regex>> = LazyLock::new(|| {
        vec![
            Regex::new(r"(?i)\b(?:sk-[A-Za-z0-9_-]{16,}|ghp_[A-Za-z0-9]{20,}|gho_[A-Za-z0-9]{20,}|glpat-[A-Za-z0-9_-]{16,}|AKIA[0-9A-Z]{16})\b").expect("valid secret regex"),
            Regex::new(r"(?i)(Bearer\s+)[A-Za-z0-9._~+/-]{12,}=*").expect("valid bearer regex"),
            Regex::new(r"(?i)(://[^/\s:@]+:)[^/\s@]+(@)").expect("valid url secret regex"),
            Regex::new(r"-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----").expect("valid pem regex"),
            Regex::new(r"\$\$SEC\d+\$\$").expect("valid sec placeholder regex"),
        ]
    });
    let mut out = text.to_string();
    for (idx, re) in PATTERNS.iter().enumerate() {
        out = match idx {
            1 => re.replace_all(&out, "${1}[REDACTED]").into_owned(),
            2 => re.replace_all(&out, "${1}[REDACTED]${2}").into_owned(),
            _ => re.replace_all(&out, "[REDACTED]").into_owned(),
        };
    }
    out
}

/// Grounded awareness digest: every awareness line must cite a real owner/assistant entry in the
/// observed span, pass secret redaction, and reuse vocabulary from that cited entry.
fn build_safe_awareness(
    output: &ObserverOutput,
    entries: &[Value],
    span_ids: &[String],
) -> Option<String> {
    if output.awareness.is_empty() {
        return None;
    }
    static SENSITIVE_RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"(?i)[<>$`/\\;:=]|\b(?:password|secret|token|credential|api[-_ ]?key|bearer|private key)\b")
            .expect("valid sensitive regex")
    });
    let span_set: BTreeSet<&str> = span_ids.iter().map(String::as_str).collect();
    let mut by_kind: BTreeMap<String, String> = BTreeMap::new();

    for item in &output.awareness {
        if by_kind.contains_key(&item.kind) || item.text.len() > 180 {
            continue;
        }
        if !span_set.contains(item.entry_id.as_str()) {
            continue;
        }
        if redact_secrets(&item.text) != item.text || SENSITIVE_RE.is_match(&item.text) {
            continue;
        }
        let Some(entry) = entries
            .iter()
            .find(|e| e.get("id").and_then(Value::as_str) == Some(item.entry_id.as_str()))
        else {
            continue;
        };
        let Some(msg) = entry.get("message") else {
            continue;
        };
        let role = msg.get("role").and_then(Value::as_str).unwrap_or("");
        if role != "user" && role != "assistant" {
            continue;
        }
        let src_text = extract_msg_text(msg);
        let vocab: BTreeSet<String> = word_tokens(&src_text).into_iter().collect();
        let terms = word_tokens(&item.text);
        if terms.is_empty() || !terms.iter().all(|t| vocab.contains(t)) {
            continue;
        }
        by_kind.insert(item.kind.clone(), format!("{}: {}", item.kind, item.text.trim()));
    }
    if by_kind.is_empty() {
        None
    } else {
        Some(by_kind.into_values().collect::<Vec<_>>().join("; "))
    }
}

fn word_tokens(text: &str) -> Vec<String> {
    static W_RE: LazyLock<Regex> =
        LazyLock::new(|| Regex::new(r"[A-Za-z0-9]+").expect("valid word regex"));
    W_RE.find_iter(text)
        .map(|m| m.as_str().to_ascii_lowercase())
        .collect()
}

struct ObserverPromptContext<'a> {
    bot_name: &'a str,
    project: Option<&'a str>,
    today: &'a str,
    active_work: Option<&'a str>,
    git_facts: Option<&'a str>,
    open_threads: Option<&'a str>,
    memories: &'a [String],
    span: &'a str,
}

fn build_observer_user_message(ctx: &ObserverPromptContext<'_>) -> String {
    let mut parts = vec![format!(
        "Agent: {} | Project: {} | Date: {}",
        ctx.bot_name,
        ctx.project.unwrap_or("default"),
        ctx.today
    )];
    if !ctx.memories.is_empty() {
        parts.push(format!(
            "## Existing memories (do not duplicate)\n{}",
            ctx.memories
                .iter()
                .map(|m| format!("- {m}"))
                .collect::<Vec<_>>()
                .join("\n")
        ));
    }
    if let Some(aw) = ctx.active_work {
        parts.push(format!("## Previous Active work (notes from conversation)\n{aw}"));
    }
    if let Some(gf) = ctx.git_facts {
        parts.push(format!("## Live Git facts\n{gf}"));
    }
    if let Some(ot) = ctx.open_threads {
        parts.push(format!("## Previous Open threads\n{ot}"));
    }
    parts.push(format!("## New conversation span\n{}", ctx.span));
    parts.join("\n\n")
}

fn render_active_work(items: &[ActiveWorkItem], now: &DateTime<Utc>) -> String {
    let mut lines = vec![
        "# Active Work".to_string(),
        String::new(),
        format!("Updated: {}", now.format("%Y-%m-%d %H:%M UTC")),
        String::new(),
    ];
    for item in items {
        lines.push(format!("## {}", redact_secrets(&item.item)));
        if !item.status.trim().is_empty() {
            lines.push(format!("- Status: {}", redact_secrets(&item.status)));
        }
        if !item.checkout.trim().is_empty() {
            lines.push(format!("- Checkout: {}", redact_secrets(&item.checkout)));
        }
        if !item.sha.trim().is_empty() {
            lines.push(format!("- Last SHA: {}", redact_secrets(&item.sha)));
        }
        if !item.evidence.trim().is_empty() {
            lines.push(format!("- Evidence: {}", redact_secrets(&item.evidence)));
        }
        if !item.next_gate.trim().is_empty() {
            lines.push(format!("- Next gate: {}", redact_secrets(&item.next_gate)));
        }
        lines.push(String::new());
    }
    lines.join("\n")
}

fn render_open_threads(threads: &[String], now: &DateTime<Utc>) -> String {
    let mut lines = vec![
        "# Open Threads".to_string(),
        String::new(),
        format!("Updated: {}", now.format("%Y-%m-%d %H:%M UTC")),
        String::new(),
    ];
    for t in threads {
        let clean = redact_secrets(t.trim());
        if !clean.is_empty() {
            lines.push(format!("- [ ] {clean}"));
        }
    }
    lines.push(String::new());
    lines.join("\n")
}

fn append_daily_log(existing: &str, out: &ObserverOutput, now: &DateTime<Utc>) -> String {
    let mut lines = vec![existing.trim_end().to_string(), String::new()];
    lines.push(format!("## {}", now.format("%H:%M UTC")));
    for obs in &out.observations {
        lines.push(format!(
            "- [{}] {}",
            obs.priority,
            redact_secrets(obs.text.trim())
        ));
    }
    for dec in &out.decisions {
        lines.push(format!(
            "- [decision] {} — {}",
            redact_secrets(dec.statement.trim()),
            redact_secrets(dec.reason.trim())
        ));
    }
    lines.push(String::new());
    lines.join("\n")
}

fn render_session_note(
    title: &str,
    session_id: &str,
    out: &ObserverOutput,
    awareness: Option<&str>,
    now: &DateTime<Utc>,
) -> String {
    let mut lines = vec![
        "---".to_string(),
        format!("session_id: \"{session_id}\""),
        format!("updated: \"{}\"", now.format("%Y-%m-%dT%H:%M:%SZ")),
        "---".to_string(),
        format!("# {title}"),
        String::new(),
    ];
    if let Some(sum) = &out.summary {
        lines.push(redact_secrets(sum.trim()));
        lines.push(String::new());
    }
    if let Some(aw) = awareness {
        lines.push(format!("Awareness: {aw}"));
        lines.push(String::new());
    }
    if !out.decisions.is_empty() {
        lines.push("## Decisions".to_string());
        for d in &out.decisions {
            lines.push(format!(
                "- {} ({})",
                redact_secrets(&d.statement),
                redact_secrets(&d.reason)
            ));
        }
        lines.push(String::new());
    }
    lines.join("\n")
}

fn extract_msg_text(msg: &Value) -> String {
    if let Some(s) = msg.get("content").and_then(Value::as_str) {
        return s.to_string();
    }
    let Some(arr) = msg.get("content").and_then(Value::as_array) else {
        return String::new();
    };
    arr.iter()
        .filter(|b| b.get("type").and_then(Value::as_str) == Some("text"))
        .filter_map(|b| b.get("text").and_then(Value::as_str))
        .collect::<Vec<_>>()
        .join("\n")
}

fn extract_tool_names(msg: &Value) -> Vec<String> {
    let Some(arr) = msg.get("content").and_then(Value::as_array) else {
        return Vec::new();
    };
    arr.iter()
        .filter(|b| b.get("type").and_then(Value::as_str) == Some("toolCall"))
        .filter_map(|b| b.get("name").and_then(Value::as_str).map(str::to_string))
        .collect()
}

fn clip_chars(s: &str, max: usize) -> String {
    let count = s.chars().count();
    if count <= max {
        s.to_string()
    } else {
        let head: String = s.chars().take(max).collect();
        format!("{head}…")
    }
}

fn default_priority() -> String {
    "normal".to_string()
}

fn default_kind() -> String {
    "context".to_string()
}
