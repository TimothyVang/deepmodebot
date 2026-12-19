use crate::cli::{
    atomic_write_text_contained, ensure_contained, is_git_root_or_worktree, is_valid_slug,
    next_val, reject_unsafe_root, run_git, shlex_split,
};
use crate::self_grill::compute_tree_digest;
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::real_path;
use dmb_core::time::now_iso8601;
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, HashMap, HashSet, VecDeque};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

pub const FORMATS: &[&str] = &["omp", "claude", "antigravity"];
pub const LOOP_THRESHOLD: usize = 3;
pub const MESSAGE_LIMIT: usize = 200;

const PREFIX_PROGRAMS: &[&str] = &["time", "sudo", "env"];
const NOOP_PROGRAMS: &[&str] = &["echo", "printf", "true", ":", "cat", "type"];
const PY_BENIGN_FLAGS: &[&str] = &["-B", "-u", "-s", "-S", "-E", "-I", "-O", "-OO"];

const OUTER_HARNESS_ENV_KEYS: &[(&str, &[&str])] = &[
    ("teamwork", &["TEAMWORK_RUN_ID", "TEAMWORK_ROLE", "TEAMWORK_ORCHESTRATOR"]),
    ("swarm", &["SWARM_ID", "AGY_SWARM_MEMBER", "SWARM_WORKER"]),
    ("subagent", &["DEEPMODEBOT_SUBAGENT_DEPTH", "DEEPMODEBOT_WORKER_ID", "AGY_PARENT_CONVERSATION_ID"]),
];

struct QuotaRegexes {
    assignment: Regex,
    py_exe: Regex,
    py_ver_flag: Regex,
    ansi: Regex,
    volatile: Regex,
    receipt_fence: Regex,
    omp_exit: Regex,
    claude_exit: Regex,
    antigravity_exit: Regex,
    antigravity_output: Regex,
    uuid: Regex,
    overhead_role: Regex,
    review_or_panel: Regex,
    respawn: Regex,
}

fn rx() -> &'static QuotaRegexes {
    static RE: OnceLock<QuotaRegexes> = OnceLock::new();
    RE.get_or_init(|| QuotaRegexes {
        assignment: Regex::new(r"^[A-Za-z_][A-Za-z0-9_]*=").expect("valid regex"),
        py_exe: Regex::new(r"(?i)^python(?:\d+(?:\.\d+)?)?$").expect("valid regex"),
        py_ver_flag: Regex::new(r"^-3(?:\.\d+)?$").expect("valid regex"),
        ansi: Regex::new(r"\x1b\[[0-9;?]*[ -/]*[@-~]").expect("valid regex"),
        volatile: Regex::new(
            r"\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?|\b\d+(?:\.\d+)?\s?(?:ms|sec|secs|seconds|s)\b|\b0x[0-9a-fA-F]+\b",
        )
        .expect("valid regex"),
        receipt_fence: Regex::new(r"(?ms)^[ \t]*```json[ \t]*\r?\n(.*?)^[ \t]*```[ \t]*\r?$").expect("valid regex"),
        omp_exit: Regex::new(r"exited with code (-?\d+)").expect("valid regex"),
        claude_exit: Regex::new(r"\AExit code (-?\d+)").expect("valid regex"),
        antigravity_exit: Regex::new(r"(?m)^Command exited with code (-?\d+)\.?[ \t]*$").expect("valid regex"),
        antigravity_output: Regex::new(r"(?m)^Command output:[ \t]*\r?\n").expect("valid regex"),
        uuid: Regex::new(r"(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b").expect("valid regex"),
        overhead_role: Regex::new(
            r"(?i)(?:^|[^A-Za-z0-9])(?:orchestrator|explorer|scout|reviewer|challenger|auditor|verifier|judge|sentinel|interviewer|monitor|heartbeat)(?:$|[^A-Za-z0-9])",
        )
        .expect("valid regex"),
        review_or_panel: Regex::new(
            r"(?i)(?:^|[^A-Za-z0-9])(?:reviewer|security-reviewer|verifier|panel|prosecutor|auditor|judge)(?:$|[^A-Za-z0-9])",
        )
        .expect("valid regex"),
        respawn: Regex::new(
            r"(?i)(?:_[rR][2-9](?:$|[^A-Za-z0-9])|(?:^|[^A-Za-z0-9])round\s*[2-9](?:$|[^A-Za-z0-9]))",
        )
        .expect("valid regex"),
    })
}

// ============================================================================
// Trace Audit (omp, claude, antigravity)
// ============================================================================

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CmdMatch {
    pub terminal: bool,
    pub masked: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct TraceEvent {
    pub tool: String,
    pub command: String,
    pub exit_code: Option<i32>,
    pub output_hash: Option<String>,
    pub index: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct LoopRecord {
    pub command: String,
    pub exit_code: i32,
    pub output_hash: Option<String>,
    pub failures: usize,
    pub first_index: usize,
    pub last_index: usize,
    pub resolved: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct ReceiptCheck {
    pub cmd: String,
    pub exit_code: i32,
}

#[derive(Debug, Clone)]
pub struct ParsedTranscript {
    pub format: String,
    pub events: Vec<TraceEvent>,
    pub assistant_texts: Vec<String>,
}

pub fn normalize_command(command: &str) -> String {
    command.split_whitespace().collect::<Vec<_>>().join(" ")
}

pub fn clip(value: &str) -> String {
    let count = value.chars().count();
    if count <= MESSAGE_LIMIT {
        value.to_string()
    } else {
        let prefix: String = value.chars().take(MESSAGE_LIMIT - 3).collect();
        format!("{prefix}...")
    }
}

pub fn output_hash(text: &str) -> String {
    let no_ansi = rx().ansi.replace_all(text, "");
    let scrubbed = rx().volatile.replace_all(&no_ansi, "#");
    let stable = scrubbed.split_whitespace().collect::<Vec<_>>().join(" ");
    sha256_hex(stable.as_bytes())[..16].to_string()
}

pub fn split_segments(command: &str) -> Vec<(String, String)> {
    let chars: Vec<char> = command.chars().collect();
    let size = chars.len();
    let mut segments = Vec::new();
    let mut buf = String::new();
    let mut sep = String::new();
    let mut quote: Option<char> = None;
    let mut i = 0usize;

    let flush = |next_sep: &str,
                 buf: &mut String,
                 sep: &mut String,
                 segments: &mut Vec<(String, String)>| {
        let text = buf.trim().to_string();
        buf.clear();
        if !text.is_empty() {
            segments.push((text, sep.clone()));
        }
        *sep = next_sep.to_string();
    };

    while i < size {
        let ch = chars[i];
        if let Some(q) = quote {
            buf.push(ch);
            if ch == '\\' && q == '"' && i + 1 < size {
                buf.push(chars[i + 1]);
                i += 2;
                continue;
            }
            if ch == q {
                quote = None;
            }
        } else if ch == '\\' && i + 1 < size {
            buf.push(ch);
            buf.push(chars[i + 1]);
            i += 2;
            continue;
        } else if ch == '\'' || ch == '"' {
            quote = Some(ch);
            buf.push(ch);
        } else if ch == '#'
            && (buf.is_empty() || buf.chars().last().map(|c| c.is_whitespace()).unwrap_or(true))
        {
            while i < size && chars[i] != '\n' {
                i += 1;
            }
            continue;
        } else if i + 1 < size && ((ch == '&' && chars[i + 1] == '&') || (ch == '|' && chars[i + 1] == '|')) {
            let s = if ch == '&' { "&&" } else { "||" };
            flush(s, &mut buf, &mut sep, &mut segments);
            i += 2;
            continue;
        } else if matches!(ch, ';' | '|' | '\n') {
            let s = ch.to_string();
            flush(&s, &mut buf, &mut sep, &mut segments);
        } else {
            buf.push(ch);
        }
        i += 1;
    }
    flush("", &mut buf, &mut sep, &mut segments);
    segments
}

fn protect_win_backslashes(text: &str) -> String {
    let chars: Vec<char> = text.chars().collect();
    let mut out = String::with_capacity(text.len());
    for i in 0..chars.len() {
        if chars[i] == '\\' {
            let next = chars.get(i + 1).copied();
            if let Some(n) = next {
                if !matches!(n, '\\' | '"' | '\'' | ' ' | '\t' | '\r' | '\n') {
                    out.push('/');
                    continue;
                }
            }
        }
        out.push(chars[i]);
    }
    out
}

fn canon_tokens(tokens: &[String]) -> Vec<String> {
    if tokens.is_empty() {
        return Vec::new();
    }
    let head_raw = tokens[0]
        .replace('\\', "/")
        .rsplit('/')
        .next()
        .unwrap_or("")
        .to_string();
    let head_low = if head_raw.to_ascii_lowercase().ends_with(".exe") {
        head_raw[..head_raw.len() - 4].to_ascii_lowercase()
    } else {
        head_raw.to_ascii_lowercase()
    };
    let mut rest: Vec<String> = tokens[1..].to_vec();
    let head = if head_low == "py" {
        if !rest.is_empty() && rx().py_ver_flag.is_match(&rest[0]) {
            rest.remove(0);
        }
        "python".to_string()
    } else if rx().py_exe.is_match(&head_low) {
        "python".to_string()
    } else if head_raw.to_ascii_lowercase().ends_with(".exe") {
        head_low
    } else {
        head_raw
    };
    if head == "python" {
        while !rest.is_empty() && PY_BENIGN_FLAGS.contains(&rest[0].as_str()) {
            rest.remove(0);
        }
    }
    let mut out = Vec::with_capacity(rest.len() + 1);
    out.push(head);
    for tok in rest {
        let mut clean = tok.replace('\\', "/");
        while clean.starts_with("./") && clean.len() > 2 {
            clean = clean[2..].to_string();
        }
        out.push(clean);
    }
    out
}

fn segment_tokens(text: &str) -> Vec<String> {
    let Ok(mut tokens) = shlex_split(&protect_win_backslashes(text)) else {
        return Vec::new();
    };
    while !tokens.is_empty() {
        if PREFIX_PROGRAMS.contains(&tokens[0].as_str()) || rx().assignment.is_match(&tokens[0]) {
            tokens.remove(0);
        } else if tokens[0] == "cd" && tokens.len() >= 2 {
            tokens.drain(0..2);
        } else {
            break;
        }
    }
    tokens
}

fn is_masking_tail(toks: &[String], sep: &str) -> bool {
    let Some(first) = toks.first() else {
        return false;
    };
    let head = first
        .replace('\\', "/")
        .rsplit('/')
        .next()
        .unwrap_or("")
        .to_ascii_lowercase();
    let head = head.strip_suffix(".exe").unwrap_or(&head);
    let is_exit_zero = head == "exit" && toks.get(1).map(String::as_str).unwrap_or("0") == "0";
    match sep {
        "||" => matches!(head, "true" | ":" | "echo" | "printf" | "cat" | "type") || is_exit_zero,
        ";" | "\n" => matches!(head, "true" | ":" | "echo" | "printf") || is_exit_zero,
        "|" => matches!(
            head,
            "cat" | "tee" | "head" | "tail" | "true" | ":" | "wc" | "type" | "more" | "less"
        ),
        _ => false,
    }
}

pub fn parse_command(command: &str) -> (Vec<Vec<String>>, bool) {
    let mut parsed: Vec<(Vec<String>, String)> = split_segments(command)
        .into_iter()
        .map(|(text, sep)| (segment_tokens(&text), sep))
        .collect();
    let mut masked = false;
    while parsed.len() > 1 {
        let should_pop = parsed
            .last()
            .map(|(toks, sep)| is_masking_tail(toks, sep))
            .unwrap_or(false);
        if should_pop {
            masked = true;
            parsed.pop();
        } else {
            break;
        }
    }
    let segs = parsed
        .into_iter()
        .map(|(toks, _)| toks)
        .filter(|toks| !toks.is_empty())
        .collect();
    (segs, masked)
}

const NARROWING_NOOP_FLAGS: &[&str] = &[
    "--help",
    "-h",
    "--version",
    "-V",
    "--no-run",
    "--collect-only",
    "--co",
    "--list",
    "-k",
    "--deselect",
    "--skip",
];

fn narrowing_flag_key(tok: &str) -> Option<&'static str> {
    for &flag in NARROWING_NOOP_FLAGS {
        if tok == flag {
            return Some(flag);
        }
        if flag.starts_with("--")
            && tok.starts_with(flag)
            && tok.as_bytes().get(flag.len()) == Some(&b'=')
        {
            return Some(flag);
        }
    }
    if tok.len() > 2 && tok.starts_with("-k") {
        return Some("-k");
    }
    None
}

fn segment_runs(segment: &[String], want: &[String]) -> bool {
    if segment.is_empty() || want.is_empty() {
        return false;
    }
    let head = segment[0]
        .replace('\\', "/")
        .rsplit('/')
        .next()
        .unwrap_or("")
        .to_ascii_lowercase();
    let head_stripped = head.strip_suffix(".exe").unwrap_or(&head);
    if NOOP_PROGRAMS.contains(&head_stripped) {
        return false;
    }
    let canon_seg = canon_tokens(segment);
    let canon_want = canon_tokens(want);
    if canon_want.is_empty()
        || canon_seg.len() < canon_want.len()
        || canon_seg[..canon_want.len()] != canon_want[..]
    {
        return false;
    }
    let has_extra_narrowing = canon_seg[canon_want.len()..].iter().any(|tok| {
        narrowing_flag_key(tok)
            .is_some_and(|flag| !canon_want.iter().any(|w| narrowing_flag_key(w) == Some(flag)))
    });
    !has_extra_narrowing
}

pub fn match_command(claim: &str, command: &str) -> Option<CmdMatch> {
    let (wanted, _) = parse_command(claim);
    let (ran, masked) = parse_command(command);
    if wanted.is_empty() || ran.is_empty() {
        return None;
    }
    if !wanted
        .iter()
        .all(|w| ran.iter().any(|seg| segment_runs(seg, w)))
    {
        return None;
    }
    let terminal = segment_runs(ran.last().expect("checked invariant"), wanted.last().expect("checked invariant"));
    Some(CmdMatch { terminal, masked })
}

pub fn command_matches(claim: &str, command: &str) -> bool {
    match_command(claim, command).is_some()
}

pub fn read_rows(path: &Path) -> Result<Vec<Value>, String> {
    let raw = fs::read(path)
        .map_err(|e| format!("cannot read transcript: {e}"))?;
    let text = std::str::from_utf8(&raw)
        .map_err(|_| "transcript is not valid UTF-8".to_string())?;
    let stripped = text.strip_prefix('\u{feff}').unwrap_or(text);
    let mut rows = Vec::new();
    for (idx, line) in stripped.split('\n').enumerate() {
        if line.trim().is_empty() {
            continue;
        }
        let val: Value = serde_json::from_str(line)
            .map_err(|_| format!("transcript line {} is not valid JSON", idx + 1))?;
        if !val.is_object() {
            return Err(format!("transcript line {} is not a JSON object", idx + 1));
        }
        rows.push(val);
    }
    if rows.is_empty() {
        return Err("transcript is empty".to_string());
    }
    Ok(rows)
}

pub fn detect_format(rows: &[Value]) -> Result<String, String> {
    let mut score: HashMap<&str, usize> = FORMATS.iter().map(|&f| (f, 0)).collect();
    for row in rows {
        let kind = row.get("type").and_then(Value::as_str);
        let has_msg = row.get("message").map(Value::is_object).unwrap_or(false);
        if kind == Some("session") || (kind == Some("message") && has_msg) {
            *score.get_mut("omp").expect("checked invariant") += 1;
        } else if matches!(kind, Some("assistant" | "user")) && has_msg {
            *score.get_mut("claude").expect("checked invariant") += 1;
        }
        if row.get("step_index").is_some()
            || row.get("tool_calls").map(Value::is_array).unwrap_or(false)
        {
            *score.get_mut("antigravity").expect("checked invariant") += 1;
        }
    }
    let mut ranked: Vec<(&str, usize)> = score.into_iter().collect();
    ranked.sort_by(|a, b| b.1.cmp(&a.1).then_with(|| a.0.cmp(b.0)));
    if ranked[0].1 == 0 {
        return Err("unrecognized transcript format".to_string());
    }
    if ranked[0].1 == ranked[1].1 {
        return Err("ambiguous transcript format; pass --format".to_string());
    }
    Ok(ranked[0].0.to_string())
}

fn content_blocks(content: Option<&Value>) -> Vec<Value> {
    match content {
        Some(Value::String(s)) => vec![json!({"type": "text", "text": s})],
        Some(Value::Array(arr)) => arr.iter().filter(|b| b.is_object()).cloned().collect(),
        _ => Vec::new(),
    }
}

fn content_text(content: Option<&Value>) -> String {
    content_blocks(content)
        .into_iter()
        .filter_map(|b| b.get("text").and_then(Value::as_str).map(String::from))
        .collect::<Vec<_>>()
        .join("\n")
}

fn parse_omp(rows: &[Value]) -> (Vec<TraceEvent>, Vec<String>) {
    let mut events: Vec<TraceEvent> = Vec::new();
    let mut texts: Vec<String> = Vec::new();
    let mut pending: HashMap<String, usize> = HashMap::new();
    for (index, row) in rows.iter().enumerate() {
        if row.get("type").and_then(Value::as_str) != Some("message") {
            continue;
        }
        let Some(message) = row.get("message").and_then(Value::as_object) else {
            continue;
        };
        match message.get("role").and_then(Value::as_str) {
            Some("assistant") => {
                for block in content_blocks(message.get("content")) {
                    if block.get("type").and_then(Value::as_str) == Some("text") {
                        if let Some(t) = block.get("text").and_then(Value::as_str) {
                            texts.push(t.to_string());
                        }
                        continue;
                    }
                    if block.get("type").and_then(Value::as_str) == Some("toolCall")
                        && block.get("name").and_then(Value::as_str) == Some("bash")
                    {
                        if let Some(cmd) = block
                            .get("arguments")
                            .and_then(|a| a.get("command"))
                            .and_then(Value::as_str)
                        {
                            let pos = events.len();
                            events.push(TraceEvent {
                                tool: "bash".to_string(),
                                command: cmd.to_string(),
                                exit_code: None,
                                output_hash: None,
                                index,
                            });
                            if let Some(id) = block.get("id").and_then(Value::as_str) {
                                pending.insert(id.to_string(), pos);
                            }
                        }
                    }
                }
            }
            Some("toolResult") => {
                if let Some(tcid) = message.get("toolCallId").and_then(Value::as_str) {
                    if let Some(pos) = pending.remove(tcid) {
                        let text = content_text(message.get("content"));
                        let details = message.get("details").and_then(Value::as_object);
                        events[pos].output_hash = Some(output_hash(&text));
                        if let Some(code) = details
                            .and_then(|d| d.get("exitCode"))
                            .and_then(Value::as_i64)
                        {
                            events[pos].exit_code = Some(code as i32);
                        } else if message.get("isError").and_then(Value::as_bool) == Some(true) {
                            events[pos].exit_code = rx()
                                .omp_exit
                                .captures(&text)
                                .and_then(|c| c[1].parse::<i32>().ok());
                        } else if message.get("isError").and_then(Value::as_bool) == Some(false)
                            && !details
                                .and_then(|d| d.get("async"))
                                .and_then(Value::as_bool)
                                .unwrap_or(false)
                        {
                            events[pos].exit_code = Some(0);
                        }
                    }
                }
            }
            _ => {}
        }
    }
    (events, texts)
}

fn parse_claude(rows: &[Value]) -> (Vec<TraceEvent>, Vec<String>) {
    let mut events: Vec<TraceEvent> = Vec::new();
    let mut texts: Vec<String> = Vec::new();
    let mut pending: HashMap<String, (usize, bool)> = HashMap::new();
    for (index, row) in rows.iter().enumerate() {
        let Some(kind) = row.get("type").and_then(Value::as_str) else {
            continue;
        };
        if !matches!(kind, "assistant" | "user") {
            continue;
        }
        let Some(message) = row.get("message").and_then(Value::as_object) else {
            continue;
        };
        for block in content_blocks(message.get("content")) {
            if kind == "assistant" {
                if block.get("type").and_then(Value::as_str) == Some("text") {
                    if let Some(t) = block.get("text").and_then(Value::as_str) {
                        texts.push(t.to_string());
                    }
                    continue;
                }
                if block.get("type").and_then(Value::as_str) == Some("tool_use") {
                    if let Some(name) = block.get("name").and_then(Value::as_str) {
                        if matches!(name, "Bash" | "PowerShell") {
                            if let Some(args) = block.get("input").and_then(Value::as_object) {
                                if let Some(cmd) = args.get("command").and_then(Value::as_str) {
                                    let bg = args
                                        .get("run_in_background")
                                        .and_then(Value::as_bool)
                                        .unwrap_or(false);
                                    let pos = events.len();
                                    events.push(TraceEvent {
                                        tool: name.to_string(),
                                        command: cmd.to_string(),
                                        exit_code: None,
                                        output_hash: None,
                                        index,
                                    });
                                    if let Some(id) = block.get("id").and_then(Value::as_str) {
                                        pending.insert(id.to_string(), (pos, bg));
                                    }
                                }
                            }
                        }
                    }
                }
            } else if block.get("type").and_then(Value::as_str) == Some("tool_result") {
                if let Some(tuid) = block.get("tool_use_id").and_then(Value::as_str) {
                    if let Some((pos, bg)) = pending.remove(tuid) {
                        let text = content_text(block.get("content"));
                        events[pos].output_hash = Some(output_hash(&text));
                        let interrupted = row
                            .get("toolUseResult")
                            .and_then(|o| o.get("interrupted"))
                            .and_then(Value::as_bool)
                            .unwrap_or(false);
                        if bg || interrupted {
                            continue;
                        }
                        match block.get("is_error").and_then(Value::as_bool) {
                            Some(true) => {
                                events[pos].exit_code = rx()
                                    .claude_exit
                                    .captures(&text)
                                    .and_then(|c| c[1].parse::<i32>().ok());
                            }
                            Some(false) => events[pos].exit_code = Some(0),
                            None => {}
                        }
                    }
                }
            }
        }
    }
    (events, texts)
}

fn is_planner(row: &Value) -> bool {
    row.get("tool_calls").map(Value::is_array).unwrap_or(false)
        || (row.get("source").and_then(Value::as_str) == Some("MODEL")
            && row.get("type").and_then(Value::as_str) == Some("PLANNER_RESPONSE"))
}

fn parse_antigravity(rows: &[Value]) -> (Vec<TraceEvent>, Vec<String>) {
    let mut events: Vec<TraceEvent> = Vec::new();
    let mut texts: Vec<String> = Vec::new();
    let mut index = 0usize;
    while index < rows.len() {
        let row = &rows[index];
        if is_planner(row) {
            if let Some(c) = row.get("content").and_then(Value::as_str) {
                texts.push(c.to_string());
            }
        }
        let calls = row.get("tool_calls").and_then(Value::as_array);
        let call_index = index;
        index += 1;
        let Some(calls) = calls else {
            continue;
        };
        let mut batch_positions = Vec::new();
        for call in calls {
            if call.get("name").and_then(Value::as_str) == Some("run_command") {
                if let Some(cmd) = call
                    .get("args")
                    .and_then(|a| a.get("CommandLine"))
                    .and_then(Value::as_str)
                {
                    let pos = events.len();
                    events.push(TraceEvent {
                        tool: "run_command".to_string(),
                        command: cmd.to_string(),
                        exit_code: None,
                        output_hash: None,
                        index: call_index,
                    });
                    batch_positions.push(pos);
                }
            }
        }
        let mut results: Vec<(i32, String)> = Vec::new();
        while index < rows.len() && !is_planner(&rows[index]) {
            if let Some(content) = rows[index].get("content").and_then(Value::as_str) {
                if let Some(caps) = rx().antigravity_exit.captures(content) {
                    let m = caps.get(0).expect("regex capture group");
                    let exit_code = caps[1].parse::<i32>().unwrap_or(1);
                    let rest = &content[m.end()..];
                    let body_start = rx()
                        .antigravity_output
                        .find(rest)
                        .map(|bm| m.end() + bm.end())
                        .unwrap_or(m.end());
                    results.push((exit_code, output_hash(&content[body_start..])));
                }
            }
            index += 1;
        }
        if !batch_positions.is_empty() && results.len() == batch_positions.len() {
            for (pos, (code, digest)) in batch_positions.into_iter().zip(results) {
                events[pos].exit_code = Some(code);
                events[pos].output_hash = Some(digest);
            }
        }
    }
    (events, texts)
}

pub fn parse_transcript(path: &Path, fmt: &str) -> Result<ParsedTranscript, String> {
    if fmt != "auto" && !FORMATS.contains(&fmt) {
        return Err(format!("unknown transcript format: {fmt}"));
    }
    let rows = read_rows(path)?;
    let resolved = if fmt == "auto" {
        detect_format(&rows)?
    } else {
        fmt.to_string()
    };
    let (events, texts) = match resolved.as_str() {
        "omp" => parse_omp(&rows),
        "claude" => parse_claude(&rows),
        "antigravity" => parse_antigravity(&rows),
        _ => return Err(format!("unknown transcript format: {resolved}")),
    };
    Ok(ParsedTranscript {
        format: resolved,
        events,
        assistant_texts: texts,
    })
}

pub fn find_loops(events: &[TraceEvent], threshold: usize) -> Vec<LoopRecord> {
    let mut streaks: HashMap<(String, Option<String>), usize> = HashMap::new();
    let mut all_streaks: Vec<LoopRecord> = Vec::new();
    let mut loop_indices: Vec<usize> = Vec::new();

    for event in events {
        let Some(code) = event.exit_code else {
            continue;
        };
        let command = normalize_command(&event.command);
        if code == 0 {
            let matching_keys: Vec<(String, Option<String>)> = streaks
                .keys()
                .filter(|k| {
                    match_command(&k.0, &event.command)
                        .map(|m| !m.masked)
                        .unwrap_or(false)
                })
                .cloned()
                .collect();
            for key in matching_keys {
                if let Some(slot) = streaks.remove(&key) {
                    all_streaks[slot].resolved = true;
                }
            }
            continue;
        }
        let key = (command.clone(), event.output_hash.clone());
        let slot = match streaks.get(&key).copied() {
            Some(s) => s,
            None => {
                let s = all_streaks.len();
                all_streaks.push(LoopRecord {
                    command,
                    exit_code: code,
                    output_hash: event.output_hash.clone(),
                    failures: 0,
                    first_index: event.index,
                    last_index: event.index,
                    resolved: false,
                });
                streaks.insert(key, s);
                s
            }
        };
        all_streaks[slot].failures += 1;
        all_streaks[slot].last_index = event.index;
        if all_streaks[slot].failures == threshold {
            loop_indices.push(slot);
        }
    }

    loop_indices
        .into_iter()
        .map(|s| all_streaks[s].clone())
        .collect()
}

pub fn check_claims(events: &[TraceEvent], checks: &[ReceiptCheck]) -> Vec<String> {
    let mut issues = Vec::new();
    for check in checks {
        let claim = normalize_command(&check.cmd);
        let claimed = check.exit_code;
        let hits: Vec<(&TraceEvent, CmdMatch)> = events
            .iter()
            .filter_map(|e| match_command(&check.cmd, &e.command).map(|m| (e, m)))
            .collect();
        if hits.is_empty() {
            issues.push(format!("receipt-check-not-run: {}", clip(&claim)));
            continue;
        }
        let terminal: Vec<(&TraceEvent, CmdMatch)> = hits
            .into_iter()
            .filter(|(_, m)| m.terminal)
            .collect();
        if terminal.is_empty() {
            issues.push(format!(
                "receipt-exit-unverified: {} only ran non-terminally; exit code {claimed} was never directly observed",
                clip(&claim)
            ));
            continue;
        }
        let unmasked: Vec<Option<i32>> = terminal
            .iter()
            .filter(|(_, m)| !m.masked)
            .map(|(e, _)| e.exit_code)
            .collect();
        if unmasked.is_empty() {
            issues.push(format!(
                "receipt-exit-masked: {} claimed {claimed} but every matching run masks exit status",
                clip(&claim)
            ));
            continue;
        }
        if unmasked.iter().any(|c| *c == Some(claimed)) {
            continue;
        }
        let observed: Vec<i32> = unmasked.iter().copied().flatten().collect();
        if let Some(&last) = observed.last() {
            issues.push(format!(
                "receipt-exit-mismatch: {} claimed {claimed} saw {last}",
                clip(&claim)
            ));
        } else {
            issues.push(format!(
                "receipt-exit-unknown: {} claimed {claimed} but matching runs had no recorded exit code",
                clip(&claim)
            ));
        }
    }
    issues
}

pub fn receipt_checks(texts: &[String]) -> Vec<ReceiptCheck> {
    let mut latest = Vec::new();
    for text in texts {
        for caps in rx().receipt_fence.captures_iter(text) {
            let Ok(item) = serde_json::from_str::<Value>(&caps[1]) else {
                continue;
            };
            if let Some(checks) = item.get("checks_ran").and_then(Value::as_array) {
                latest = checks
                    .iter()
                    .filter_map(|c| {
                        let cmd = c.get("cmd").and_then(Value::as_str)?;
                        if cmd.trim().is_empty() {
                            return None;
                        }
                        let exit_code = c.get("exit_code")?.as_i64()?;
                        if c.get("exit_code")?.is_boolean() {
                            return None;
                        }
                        Some(ReceiptCheck {
                            cmd: cmd.to_string(),
                            exit_code: exit_code as i32,
                        })
                    })
                    .collect();
            }
        }
    }
    latest
}

pub fn trace_findings(path: &Path, fmt: &str) -> Result<Value, String> {
    let trace = parse_transcript(path, fmt)?;
    let loops = find_loops(&trace.events, LOOP_THRESHOLD);
    let claims = receipt_checks(&trace.assistant_texts);
    let unresolved = loops.iter().filter(|l| !l.resolved).count();
    let unmatched = check_claims(&trace.events, &claims).len();
    Ok(json!({
        "format": trace.format,
        "events": trace.events.len(),
        "loops": loops.len(),
        "unresolved_loops": unresolved,
        "unmatched_claims": unmatched,
    }))
}

// ============================================================================
// Quota Guard (plan, checkpoint, audit-transcripts + status/check/record/failover)
// ============================================================================

pub fn detect_outer_harness(root: Option<&Path>, explicit: &str) -> String {
    let choice = explicit.trim().to_ascii_lowercase();
    if matches!(choice.as_str(), "teamwork" | "swarm" | "subagent") {
        return choice;
    }
    for (kind, keys) in OUTER_HARNESS_ENV_KEYS {
        for key in *keys {
            if let Ok(val) = std::env::var(key) {
                let t = val.trim();
                if !t.is_empty() && t != "0" {
                    return (*kind).to_string();
                }
            }
        }
    }
    if let Ok(cwd) = std::env::current_dir() {
        let cwd_norm = cwd.to_string_lossy().replace('\\', "/").to_ascii_lowercase();
        if cwd_norm.contains("/.agents/teamwork/") || cwd_norm.contains("/teamwork_worker") {
            return "teamwork".to_string();
        }
    }
    if let Some(r) = root {
        let root_norm = r.to_string_lossy().replace('\\', "/").to_ascii_lowercase();
        if root_norm.contains("/.agents/teamwork/") {
            return "teamwork".to_string();
        }
    }
    "none".to_string()
}

pub(crate) fn is_merge_mode(mode: &str) -> bool {
    matches!(mode, "shipping" | "opening-a-pr" | "pr-conversation" | "work-a-queue")
}

fn is_discovery_mode(mode: &str) -> bool {
    matches!(mode, "question" | "read-only" | "exploration" | "discovery")
        || (crate::autoroute::READ_ONLY_MODES.contains(&mode)
            && !crate::autoroute::FLEXIBLE_SIZE_MODES.contains(&mode))
}

#[derive(Default)]
struct ChangeSummary {
    lines: usize,
    files: usize,
    sensitive: bool,
    unknown_size: bool,
}

impl ChangeSummary {
    fn observe(&mut self, name: &str, lines: Option<usize>) {
        self.files += 1;
        self.sensitive |= crate::self_grill::is_sensitive_path(name)
            || name.starts_with(".deepmodebot/") || name.ends_with("SKILL.md");
        self.unknown_size |= lines.is_none();
        self.lines = self.lines.saturating_add(lines.unwrap_or(0));
    }

    fn size(&self, requested: &str) -> &'static str {
        match requested {
            _ if self.sensitive || self.lines > 250 || self.files > 8 => "L",
            "L" => "L",
            "M" => "M",
            _ if self.unknown_size || self.lines > 30 || self.files > 2 => "M",
            "S" => "S",
            _ if self.lines > 0 || self.files > 0 => "S",
            _ => "M",
        }
    }
}

// Planning only needs counts and paths. Do not hash the entire checkout or read
// untracked files (including symlinks) to decide how many agents to budget.
fn measure_changes(root: &Path, base: Option<&str>) -> Result<ChangeSummary, String> {
    let mut diff = ChangeSummary::default();
    if !is_git_root_or_worktree(root) && base.is_none() {
        return Ok(diff);
    }
    let mut args = vec!["diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--numstat", "-z"];
    if let Some(reference) = base {
        if reference.is_empty() || reference.starts_with('-') {
            return Err("invalid --base".into());
        }
        args.push(reference);
    } else if run_git(root, &["rev-parse", "--verify", "HEAD"]).code == 0 {
        args.push("HEAD");
    } else {
        diff.unknown_size = true;
        args.push("--cached");
    }
    args.push("--");
    let tracked = run_git(root, &args);
    let untracked = run_git(root, &["ls-files", "--others", "--exclude-standard", "-z"]);
    if tracked.code != 0 || untracked.code != 0 {
        return Err("could not measure Git changes, check repository and --base".into());
    }
    for row in tracked.stdout.split_terminator('\0') {
        let mut parts = row.splitn(3, '\t');
        let added = parts.next().and_then(|n| n.parse::<usize>().ok());
        let removed = parts.next().and_then(|n| n.parse::<usize>().ok());
        let name = parts.next().ok_or("invalid Git numstat record")?;
        diff.observe(name, added.zip(removed).map(|(a, b)| a.saturating_add(b)));
    }
    for name in untracked.stdout.split_terminator('\0') {
        diff.observe(name, None);
    }
    Ok(diff)
}

#[derive(Default)]
struct PlanOptions {
    task: String,
    mode: String,
    size: String,
    base: Option<String>,
    lines: usize,
    sensitive: bool,
    outer: String,
    lean: bool,
    merge: bool,
}

impl PlanOptions {
    fn task_size(&self, route: &Value) -> &str {
        if !self.size.is_empty() || self.task.is_empty() {
            return &self.size;
        }
        static QUESTION: OnceLock<Regex> = OnceLock::new();
        let question = QUESTION.get_or_init(|| Regex::new(
            r"(?i)^\s*(?:what|why|where|when|who|how (?:does|do|is|can)|explain|describe|read[- ]only|explore|list|investigate|summarize)\b"
        ).expect("question pattern"));
        if matches!(route["intent"].as_str(), Some("question" | "audit"))
            || (route["intent"] != "execute" && question.is_match(&self.task))
        {
            return "none";
        }
        if crate::autoroute::is_hardcore_system(&self.task) || route["size"] == "L" {
            return "L";
        }
        if crate::autoroute::has_minimal_opt_out(&self.task) || route["size"] == "S" {
            return "S";
        }
        ""
    }

    fn plan(&self, root: &Path) -> Result<Value, String> {
        let route = crate::tournament::classify_prompt(&self.task, false, false);
        let requested = self.task_size(&route);
        let merge = self.merge || is_merge_mode(&self.mode)
            || is_merge_mode(route["mode"].as_str().unwrap_or_default());
        let read_only = !merge && (requested == "none" || is_discovery_mode(&self.mode));
        let base = self.base.clone().or_else(|| {
            if merge { crate::self_grill::auto_merge_base(root) } else { None }
        });
        let mut diff = if read_only && base.is_none() {
            ChangeSummary::default()
        } else {
            measure_changes(root, base.as_deref())?
        };
        diff.lines = diff.lines.max(self.lines);
        diff.sensitive |= self.sensitive || crate::autoroute::is_sensitive_prompt(&self.task);
        let size = if read_only { "none" } else { diff.size(requested) };
        let outer = detect_outer_harness(Some(root), &self.outer);
        let mut budget = compute_quota_plan(size, &self.mode, diff.lines, diff.sensitive, &outer, self.lean, merge);
        budget["measured_size"] = json!(size);
        budget["sensitive"] = json!(diff.sensitive);
        budget["diff_lines"] = json!(diff.lines);
        budget["diff_files"] = json!(diff.files);
        Ok(budget)
    }
}

pub fn auto_plan(root: &Path, task: &str) -> Value {
    let opts = PlanOptions { task: task.to_owned(), ..Default::default() };
    opts.plan(root).unwrap_or_else(|error| {
        let outer = detect_outer_harness(Some(root), "auto");
        let mut plan = compute_quota_plan("L", "feature", 0, true, &outer, false, false);
        plan["measured_size"] = json!("L");
        plan["sensitive"] = json!(true);
        plan["warning"] = json!(error);
        plan
    })
}

pub fn compute_quota_plan(
    size: &str,
    mode: &str,
    diff_lines: usize,
    is_sensitive: bool,
    outer_harness: &str,
    lean_mode: bool,
    is_merge_gate: bool,
) -> Value {
    let read_only = !is_merge_gate && (size == "none" || is_discovery_mode(mode));
    let norm_size = match size {
        _ if read_only => "none",
        _ if is_sensitive || diff_lines > 250 => "L",
        "L" => "L",
        "S" if diff_lines <= 30 && !is_merge_gate => "S",
        _ => "M",
    };
    let nested = matches!(outer_harness, "teamwork" | "swarm" | "subagent");
    let merge_panel_seats = usize::from(is_merge_gate) * 3;
    let subagent_models = json!({
        "scout": "flash_lite",
        "researcher": "flash",
        "comment-sicko": "flash",
        "mechanical": "flash",
        "slice_worker": if norm_size != "L" { "flash" } else { "inherit" },
        "reviewer": "flash",
        "security-reviewer": "flash",
        "panel_verifier": "flash",
    });

    if nested {
        return json!({
            "budget_mode": "nested-single-pass",
            "outer_harness": outer_harness,
            "nested_anti_stacking": true,
            "max_subagents_per_task": 0,
            "max_review_subagents": 0,
            "panel_seats": merge_panel_seats,
            "max_review_rounds": 1,
            "max_parallel_worktrees": 1,
            "review_strategy": "inline-4-lens-plus-deterministic-scripts",
            "rereview_strategy": "delta-only-inline",
            "subagent_models": subagent_models,
            "rationale": format!(
                "Outer orchestrator '{outer_harness}' owns multi-agent verification waves; child keeps max_subagents=0 and reuses the outer wave for merge only when it supplies 3 independent evidence-backed votes at the exact head."
            ),
        });
    }

    if matches!(norm_size, "none" | "S") {
        return json!({
            "budget_mode": "inline-zero-spawn",
            "outer_harness": "none",
            "nested_anti_stacking": false,
            "max_subagents_per_task": 0,
            "max_review_subagents": 0,
            "panel_seats": 0,
            "max_review_rounds": 1,
            "max_parallel_worktrees": 1,
            "review_strategy": "author-inline-checklist",
            "rereview_strategy": "delta-only-inline",
            "subagent_models": subagent_models,
            "rationale": "Size S / discovery tasks run inline with deterministic scripts and zero cold-cache subagent overhead.",
        });
    }

    if norm_size == "M" {
        return json!({
            "budget_mode": "lean-single-bundle",
            "outer_harness": "none",
            "nested_anti_stacking": false,
            "max_subagents_per_task": merge_panel_seats.max(1),
            "max_review_subagents": 1,
            "panel_seats": merge_panel_seats,
            "max_review_rounds": 2,
            "max_parallel_worktrees": if lean_mode { 1 } else { 2 },
            "review_strategy": "single-prosecutor-bundle-all-4-lenses",
            "rereview_strategy": "delta-only-reuse-warm-reviewer",
            "subagent_models": subagent_models,
            "rationale": "Use one reviewer for all lenses, reserve 3 panel seats at the merge gate, and send only changed hunks for follow-up review.",
        });
    }

    let max_rev = if is_sensitive || diff_lines > 800 { 2 } else { 1 };
    json!({
        "budget_mode": "capped-hardcore-l",
        "outer_harness": "none",
        "nested_anti_stacking": false,
        "max_subagents_per_task": if !is_merge_gate { 3 } else { 5 },
        "max_review_subagents": max_rev,
        "panel_seats": merge_panel_seats,
        "max_review_rounds": 2,
        "max_parallel_worktrees": 2,
        "review_strategy": if max_rev == 2 { "bundle-prosecutor-plus-security-split" } else { "single-prosecutor-bundle-all-4-lenses" },
        "rereview_strategy": "delta-only-1-verifier-on-new-hunks",
        "subagent_models": subagent_models,
        "rationale": "Hardcore L cap: scouts pinned to flash_lite, review consolidated into 1-2 bundle passes (never 4 cold diff reads), 3-seat panel reserved strictly for final green merge SHA, Round 2+ restricted to git diff <last_sha>..HEAD, and parallel worktrees capped at 2 to prevent 429 respawn storms.",
    })
}

pub fn save_checkpoint(
    root: &Path,
    slug: &str,
    done_steps: &[String],
    open_findings: &[String],
    anchors: &[String],
    verified_cmds: &[String],
) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    if !is_valid_slug(slug) {
        return Err(format!("invalid slug {slug:?}: use lowercase kebab-case"));
    }
    let out_dir = ensure_contained(&safe_root.join(".scratch").join("quota-guard"), &safe_root)?;
    fs::create_dir_all(&out_dir).map_err(|e| e.to_string())?;
    let ckpt_path = out_dir.join(format!("{slug}-checkpoint.json"));
    let head_sha = if is_git_root_or_worktree(&safe_root) {
        let r = run_git(&safe_root, &["rev-parse", "--short", "HEAD"]);
        if r.code == 0 && !r.stdout.trim().is_empty() {
            Some(r.stdout.trim().to_string())
        } else {
            None
        }
    } else {
        None
    };
    let mut payload = json!({
        "slug": slug,
        "head_sha": head_sha,
        "tree_digest": compute_tree_digest(&safe_root)?,
        "updated_at": now_iso8601(),
        "done_steps": done_steps,
        "open_findings": open_findings,
        "hotspot_anchors": anchors,
        "verified_commands": verified_cmds,
    });
    let text = format!("{}\n", serde_json::to_string_pretty(&payload).unwrap_or_default());
    atomic_write_text_contained(&ckpt_path, &text, &safe_root)?;
    payload["checkpoint_path"] = json!(ckpt_path.to_string_lossy().to_string());
    Ok(payload)
}

pub fn load_checkpoint(root: &Path, slug: &str) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    if !is_valid_slug(slug) {
        return Err(format!("invalid slug {slug:?}: use lowercase kebab-case"));
    }
    let ckpt_path = ensure_contained(
        &safe_root
            .join(".scratch")
            .join("quota-guard")
            .join(format!("{slug}-checkpoint.json")),
        &safe_root,
    )?;
    if !ckpt_path.is_file() {
        return Err(format!("checkpoint not found: {}", ckpt_path.display()));
    }
    let raw = fs::read_to_string(&ckpt_path).map_err(|e| e.to_string())?;
    let mut data: Value = serde_json::from_str(&raw).map_err(|e| e.to_string())?;
    let live_digest = compute_tree_digest(&safe_root)?;
    let stale_tree = data["tree_digest"].as_str() != Some(live_digest.as_str());
    data["stale_tree"] = json!(stale_tree);
    data["live_tree_digest"] = json!(live_digest);
    data["checkpoint_path"] = json!(ckpt_path.to_string_lossy().to_string());
    Ok(data)
}

pub fn audit_transcripts(brain_dir: &Path, root_conv_id: Option<&str>) -> Result<Value, String> {
    let resolved = real_path(brain_dir);
    if !resolved.is_dir() {
        return Err(format!("brain directory not found: {}", resolved.display()));
    }
    let mut target_dirs = Vec::new();
    if let Some(cid) = root_conv_id {
        if resolved.join(cid).is_dir() {
            let mut seen = HashSet::new();
            seen.insert(cid.to_ascii_lowercase());
            let mut queue = VecDeque::new();
            queue.push_back(resolved.join(cid));
            while let Some(cur) = queue.pop_front() {
                let tpath = cur.join(".system_generated").join("logs").join("transcript.jsonl");
                if tpath.is_file() {
                    if let Ok(raw_txt) = fs::read_to_string(&tpath) {
                        for m in rx().uuid.find_iter(&raw_txt) {
                            let id = m.as_str();
                            let low = id.to_ascii_lowercase();
                            if !seen.contains(&low) && resolved.join(id).is_dir() {
                                seen.insert(low);
                                queue.push_back(resolved.join(id));
                            }
                        }
                    }
                }
                target_dirs.push(cur);
            }
        }
    }
    if target_dirs.is_empty() {
        let mut entries: Vec<PathBuf> = fs::read_dir(&resolved)
            .map_err(|e| e.to_string())?
            .flatten()
            .map(|e| e.path())
            .filter(|p| p.is_dir())
            .collect();
        entries.sort();
        target_dirs = entries;
    }

    let mut conv_count = 0usize;
    let mut trace_findings_list: Vec<Value> = Vec::new();
    let mut total_steps = 0usize;
    let mut total_bytes = 0u64;
    let mut subagent_spawns = 0usize;
    let mut inherit_spawns = 0usize;
    let mut light_spawns = 0usize;
    let mut coding_spawns = 0usize;
    let mut overhead_spawns = 0usize;
    let mut respawn_suffix_hits = 0usize;
    let mut heavy_reviewer_spawns = 0usize;

    for d in target_dirs {
        let tfile = d.join(".system_generated").join("logs").join("transcript.jsonl");
        if !tfile.is_file() {
            continue;
        }
        conv_count += 1;
        let Ok(meta) = fs::metadata(&tfile) else {
            continue;
        };
        let Ok(raw) = fs::read_to_string(&tfile) else {
            continue;
        };
        total_bytes += meta.len();
        let lines: Vec<&str> = raw.lines().collect();
        total_steps += lines.len();

        let conv_name = d
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or("")
            .to_string();
        let mut finding = json!({ "conversation": conv_name });
        match trace_findings(&tfile, "antigravity") {
            Ok(tf) => {
                if let (Some(dst), Some(src)) = (finding.as_object_mut(), tf.as_object()) {
                    for (k, v) in src {
                        dst.insert(k.clone(), v.clone());
                    }
                }
            }
            Err(err) => {
                finding["parse_error"] = json!(err);
            }
        }
        trace_findings_list.push(finding);

        for line in lines {
            if !line.contains("\"invoke_subagent\"") {
                continue;
            }
            let Ok(obj) = serde_json::from_str::<Value>(line) else {
                continue;
            };
            let Some(tcs) = obj.get("tool_calls").and_then(Value::as_array) else {
                continue;
            };
            for tc in tcs {
                if tc.get("name").and_then(Value::as_str) != Some("invoke_subagent") {
                    continue;
                }
                subagent_spawns += 1;
                let args = tc.get("args").and_then(Value::as_object);
                let model = args
                    .and_then(|a| a.get("Model"))
                    .and_then(Value::as_str)
                    .unwrap_or("inherit")
                    .trim()
                    .trim_matches('"')
                    .to_ascii_lowercase();
                let model = if model.is_empty() {
                    "inherit".to_string()
                } else {
                    model
                };
                let role = args
                    .and_then(|a| a.get("Role"))
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .trim()
                    .trim_matches('"');
                let tname = args
                    .and_then(|a| a.get("TypeName"))
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .trim()
                    .trim_matches('"')
                    .to_ascii_lowercase();

                if matches!(model.as_str(), "flash" | "flash_lite") {
                    light_spawns += 1;
                } else {
                    inherit_spawns += 1;
                }
                let is_review = rx().review_or_panel.is_match(role)
                    || matches!(tname.as_str(), "reviewer" | "security-reviewer");
                if is_review && !matches!(model.as_str(), "flash" | "flash_lite") {
                    heavy_reviewer_spawns += 1;
                }
                if rx().overhead_role.is_match(role)
                    || matches!(
                        tname.as_str(),
                        "scout" | "reviewer" | "security-reviewer" | "research" | "teamwork"
                    )
                {
                    overhead_spawns += 1;
                } else {
                    coding_spawns += 1;
                }
                if rx().respawn.is_match(role) {
                    respawn_suffix_hits += 1;
                }
            }
        }
    }

    let overhead_pct = if subagent_spawns > 0 {
        ((overhead_spawns as f64 / subagent_spawns as f64) * 1000.0).round() / 10.0
    } else {
        0.0
    };
    let inherit_pct = if subagent_spawns > 0 {
        ((inherit_spawns as f64 / subagent_spawns as f64) * 1000.0).round() / 10.0
    } else {
        0.0
    };
    let mut warnings = Vec::new();
    if subagent_spawns > 12 {
        warnings.push(format!(
            "HIGH_SUBAGENT_MULTIPLIER: {subagent_spawns} subagents spawned; enable lean/single-bundle mode and avoid /teamwork + deepmodebot stacking."
        ));
    }
    if subagent_spawns >= 4 && overhead_pct > 75.0 {
        warnings.push(format!(
            "OVERHEAD_DOMINATED: {overhead_pct}% ({overhead_spawns}/{subagent_spawns}) of spawns are orchestrator/scout/review overhead rather than coding workers."
        ));
    }
    if subagent_spawns >= 3 && inherit_pct > 70.0 {
        warnings.push(format!(
            "HEAVY_MODEL_INHERITANCE: {inherit_pct}% ({inherit_spawns}/{subagent_spawns}) of subagents inherited the primary model; pin scouts, reviewers, and verifiers to flash_lite/flash."
        ));
    }
    if heavy_reviewer_spawns > 0 {
        warnings.push(format!(
            "HEAVY_REVIEWER_BURN: {heavy_reviewer_spawns} reviewer/verifier subagent(s) ran on inherit/pro instead of flash/flash_lite."
        ));
    }
    if respawn_suffix_hits > 0 {
        warnings.push(format!(
            "RESPAWN_TAX: {respawn_suffix_hits} _r2/_r3 retry/recovery spawns detected; write .scratch/quota-guard checkpoints and cap parallel worktrees at <=2."
        ));
    }
    let mb = ((total_bytes as f64 / (1024.0 * 1024.0)) * 100.0).round() / 100.0;

    Ok(json!({
        "conversations_scanned": conv_count,
        "total_steps": total_steps,
        "transcript_mb": mb,
        "subagent_spawns": subagent_spawns,
        "coding_spawns": coding_spawns,
        "overhead_spawns": overhead_spawns,
        "overhead_pct": overhead_pct,
        "inherit_model_spawns": inherit_spawns,
        "light_model_spawns": light_spawns,
        "inherit_pct": inherit_pct,
        "heavy_reviewer_spawns": heavy_reviewer_spawns,
        "respawn_hits": respawn_suffix_hits,
        "warnings": warnings,
        "trace_findings": trace_findings_list,
    }))
}

// Persistent quota ledger for status / check / record / failover subcommands
#[derive(Debug, Clone, Serialize, Deserialize, Default)]
struct ProviderQuota {
    pub provider: String,
    pub requests: u64,
    pub tokens: u64,
    pub cost_usd: f64,
    pub limit_usd: f64,
    pub rate_limited: bool,
    pub last_updated: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
struct QuotaLedger {
    pub active_provider: String,
    pub failover_order: Vec<String>,
    pub providers: BTreeMap<String, ProviderQuota>,
}

fn ledger_path(root: &Path) -> Result<(PathBuf, PathBuf), String> {
    let safe_root = reject_unsafe_root(root)?;
    let dir = ensure_contained(&safe_root.join(".scratch").join("quota-guard"), &safe_root)?;
    fs::create_dir_all(&dir).map_err(|e| e.to_string())?;
    Ok((safe_root, dir.join("ledger.json")))
}

fn load_ledger(root: &Path) -> Result<(PathBuf, PathBuf, QuotaLedger), String> {
    let (safe_root, lp) = ledger_path(root)?;
    let ledger = if lp.is_file() {
        let raw = fs::read_to_string(&lp).map_err(|e| e.to_string())?;
        serde_json::from_str(&raw).unwrap_or_else(|_| default_ledger())
    } else {
        default_ledger()
    };
    Ok((safe_root, lp, ledger))
}

fn default_ledger() -> QuotaLedger {
    QuotaLedger {
        active_provider: "agy".to_string(),
        failover_order: vec!["agy".into(), "claude".into(), "codex".into()],
        providers: BTreeMap::new(),
    }
}

pub fn quota_record(
    root: &Path,
    provider: &str,
    tokens: u64,
    cost_usd: f64,
    limit_usd: Option<f64>,
    rate_limited: bool,
) -> Result<Value, String> {
    if !cost_usd.is_finite() || cost_usd < 0.0 {
        return Err(format!(
            "invalid cost_usd {cost_usd}: must be a finite non-negative number"
        ));
    }
    if let Some(lim) = limit_usd {
        if !lim.is_finite() || lim < 0.0 {
            return Err(format!(
                "invalid limit_usd {lim}: must be a finite non-negative number"
            ));
        }
    }
    let (safe_root, lp, mut ledger) = load_ledger(root)?;
    let entry = ledger
        .providers
        .entry(provider.to_string())
        .or_insert_with(|| ProviderQuota {
            provider: provider.to_string(),
            requests: 0,
            tokens: 0,
            cost_usd: 0.0,
            limit_usd: limit_usd.unwrap_or(50.0),
            rate_limited: false,
            last_updated: String::new(),
        });
    entry.requests += 1;
    entry.tokens += tokens;
    entry.cost_usd += cost_usd;
    if let Some(lim) = limit_usd {
        entry.limit_usd = lim;
    }
    entry.rate_limited = rate_limited;
    entry.last_updated = now_iso8601();
    if ledger.active_provider.is_empty() {
        ledger.active_provider = provider.to_string();
    }
    let text = format!("{}\n", serde_json::to_string_pretty(&ledger).unwrap_or_default());
    atomic_write_text_contained(&lp, &text, &safe_root)?;
    Ok(serde_json::to_value(&ledger).unwrap_or(json!({})))
}

pub fn quota_check(root: &Path, provider: Option<&str>) -> Result<Value, String> {
    let (_, _, ledger) = load_ledger(root)?;
    let target = provider.unwrap_or(&ledger.active_provider);
    let rec = ledger.providers.get(target);
    let exhausted = rec
        .map(|r| {
            r.rate_limited
                || !r.cost_usd.is_finite()
                || !r.limit_usd.is_finite()
                || r.cost_usd < 0.0
                || r.limit_usd < 0.0
                || (r.limit_usd > 0.0 && r.cost_usd >= r.limit_usd)
        })
        .unwrap_or(false);
    Ok(json!({
        "provider": target,
        "ok": !exhausted,
        "exhausted": exhausted,
        "usage": rec,
        "outer_harness": detect_outer_harness(Some(root), "auto"),
    }))
}

pub fn quota_failover(root: &Path, from_provider: Option<&str>) -> Result<Value, String> {
    let (safe_root, lp, mut ledger) = load_ledger(root)?;
    let current = from_provider
        .map(String::from)
        .unwrap_or_else(|| ledger.active_provider.clone());
    if let Some(p) = ledger.providers.get_mut(&current) {
        p.rate_limited = true;
        p.last_updated = now_iso8601();
    } else {
        ledger.providers.insert(
            current.clone(),
            ProviderQuota {
                provider: current.clone(),
                requests: 0,
                tokens: 0,
                cost_usd: 0.0,
                limit_usd: 50.0,
                rate_limited: true,
                last_updated: now_iso8601(),
            },
        );
    }
    let next = ledger
        .failover_order
        .iter()
        .find(|cand| {
            *cand != &current
                && ledger
                    .providers
                    .get(*cand)
                    .map(|p| !p.rate_limited && (p.limit_usd <= 0.0 || p.cost_usd < p.limit_usd))
                    .unwrap_or(true)
        })
        .cloned();
    let switched = next.is_some();
    if let Some(ref n) = next {
        ledger.active_provider = n.clone();
    }
    let text = format!("{}\n", serde_json::to_string_pretty(&ledger).unwrap_or_default());
    atomic_write_text_contained(&lp, &text, &safe_root)?;
    Ok(json!({
        "switched": switched,
        "from": current,
        "to": next,
        "active_provider": ledger.active_provider,
    }))
}

// ============================================================================
// CLI Entry Points
// ============================================================================

pub fn run_trace_audit_cli(args: &[String]) -> ExitCode {
    if args.is_empty() || matches!(args[0].as_str(), "-h" | "--help" | "help") {
        println!("usage: trace-audit <PATH> [--format auto|omp|claude|antigravity]");
        return if args.is_empty() {
            ExitCode::from(2)
        } else {
            ExitCode::SUCCESS
        };
    }
    let mut path: Option<PathBuf> = None;
    let mut fmt = "auto".to_string();
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--format" => match next_val(args, &mut i, "--format") {
                Ok(v) => fmt = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => {}
            other if !other.starts_with("--") && path.is_none() => path = Some(PathBuf::from(other)),
            other => {
                eprintln!("trace-audit: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(path) = path else {
        eprintln!("trace-audit requires a transcript PATH");
        return ExitCode::from(2);
    };
    let result = match trace_findings(&path, &fmt) {
        Ok(mut tf) => {
            tf["ok"] = json!(true);
            tf
        }
        Err(reason) => json!({ "ok": false, "reason": reason }),
    };
    println!("{}", serde_json::to_string(&result).unwrap_or_default());
    if result["ok"].as_bool().unwrap_or(false) {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

pub fn run_quota_cli(args: &[String]) -> ExitCode {
    let Some(cmd) = args.first().map(String::as_str) else {
        eprintln!("usage: quota <plan|checkpoint|audit-transcripts|status|check|record|failover> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match cmd {
        "-h" | "--help" | "help" => {
            println!("quota <plan|checkpoint|audit-transcripts|status|check|record|failover>");
            ExitCode::SUCCESS
        }
        "plan" => cli_quota_plan(rest),
        "checkpoint" => cli_quota_checkpoint(rest),
        "audit-transcripts" => cli_quota_audit_transcripts(rest),
        "status" => cli_quota_status(rest),
        "check" => cli_quota_check(rest),
        "record" => cli_quota_record(rest),
        "failover" => cli_quota_failover(rest),
        other => {
            eprintln!("quota: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

fn cli_quota_plan(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut opts = PlanOptions::default();
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        let flag = args[i].as_str();
        match flag {
            "--sensitive" => opts.sensitive = true,
            "--lean" => opts.lean = true,
            "--merge-gate" => opts.merge = true,
            "--json" => as_json = true,
            "--root" | "--size" | "--mode" | "--task" | "--base" | "--outer-harness" | "--diff-lines" => {
                let Ok(value) = next_val(args, &mut i, flag) else {
                    eprintln!("quota plan: {flag} requires a value");
                    return ExitCode::from(2);
                };
                match flag {
                    "--root" => root = Some(PathBuf::from(value)),
                    "--size" => opts.size = value.to_owned(),
                    "--mode" => opts.mode = value.to_owned(),
                    "--task" => opts.task = value.to_owned(),
                    "--base" => opts.base = Some(value.to_owned()),
                    "--outer-harness" => opts.outer = value.to_owned(),
                    _ => match value.parse() {
                        Ok(n) => opts.lines = n,
                        Err(_) => {
                            eprintln!("invalid --diff-lines");
                            return ExitCode::from(2);
                        }
                    },
                }
            }
            other => {
                eprintln!("quota plan: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let root = root.as_deref().unwrap_or_else(|| Path::new("."));
    let plan = match reject_unsafe_root(root).and_then(|r| opts.plan(&r)) {
        Ok(plan) => plan,
        Err(e) => {
            eprintln!("quota plan: {e}");
            return ExitCode::from(2);
        }
    };
    if as_json {
        println!("{}", serde_json::to_string_pretty(&plan).unwrap_or_default());
    } else {
        println!(
            "quota_plan [{}]: max_subagents={} review={} panel_seats={} worktrees<={}",
            plan["budget_mode"].as_str().unwrap_or(""),
            plan["max_subagents_per_task"],
            plan["review_strategy"].as_str().unwrap_or(""),
            plan["panel_seats"],
            plan["max_parallel_worktrees"],
        );
    }
    ExitCode::SUCCESS
}

fn cli_quota_checkpoint(args: &[String]) -> ExitCode {
    let Some(sub) = args.first().map(String::as_str) else {
        eprintln!("usage: quota checkpoint <save|load> --root <repo> --slug <slug> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut done = Vec::new();
    let mut finding = Vec::new();
    let mut anchor = Vec::new();
    let mut cmd_ok = Vec::new();
    let mut as_json = false;
    let mut i = 0;
    while i < rest.len() {
        match rest[i].as_str() {
            "--root" => match next_val(rest, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--slug" => match next_val(rest, &mut i, "--slug") {
                Ok(v) => slug = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--done" => {
                while i + 1 < rest.len() && !rest[i + 1].starts_with("--") {
                    i += 1;
                    done.push(rest[i].clone());
                }
            }
            "--finding" => {
                while i + 1 < rest.len() && !rest[i + 1].starts_with("--") {
                    i += 1;
                    finding.push(rest[i].clone());
                }
            }
            "--anchor" => {
                while i + 1 < rest.len() && !rest[i + 1].starts_with("--") {
                    i += 1;
                    anchor.push(rest[i].clone());
                }
            }
            "--cmd-ok" => {
                while i + 1 < rest.len() && !rest[i + 1].starts_with("--") {
                    i += 1;
                    cmd_ok.push(rest[i].clone());
                }
            }
            "--json" => as_json = true,
            other => {
                eprintln!("quota checkpoint: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(root), Some(slug)) = (root, slug) else {
        eprintln!("quota checkpoint requires --root and --slug");
        return ExitCode::from(2);
    };
    let res = match sub {
        "save" => save_checkpoint(&root, &slug, &done, &finding, &anchor, &cmd_ok),
        "load" => load_checkpoint(&root, &slug),
        other => Err(format!("unknown checkpoint action {other:?}")),
    };
    match res {
        Ok(val) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&val).unwrap_or_default());
            } else {
                println!(
                    "checkpoint: {} (digest={})",
                    val["checkpoint_path"].as_str().unwrap_or(""),
                    val["tree_digest"].as_str().unwrap_or("")
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("quota checkpoint: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_quota_audit_transcripts(args: &[String]) -> ExitCode {
    let mut brain_dir: Option<PathBuf> = None;
    let mut conv_id: Option<String> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--brain-dir" => match next_val(args, &mut i, "--brain-dir") {
                Ok(v) => brain_dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--conv-id" => match next_val(args, &mut i, "--conv-id") {
                Ok(v) => conv_id = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("audit-transcripts: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(brain_dir) = brain_dir else {
        eprintln!("audit-transcripts requires --brain-dir");
        return ExitCode::from(2);
    };
    match audit_transcripts(&brain_dir, conv_id.as_deref()) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            } else {
                println!(
                    "transcript_audit: convs={} steps={} mb={} spawns={} overhead={}% inherit={}%",
                    res["conversations_scanned"],
                    res["total_steps"],
                    res["transcript_mb"],
                    res["subagent_spawns"],
                    res["overhead_pct"],
                    res["inherit_pct"]
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("audit-transcripts: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_quota_status(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = PathBuf::from(v),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("quota status: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    match load_ledger(&root) {
        Ok((_, _, ledger)) => {
            let out = json!({
                "active_provider": ledger.active_provider,
                "failover_order": ledger.failover_order,
                "outer_harness": detect_outer_harness(Some(&root), "auto"),
                "providers": ledger.providers,
            });
            if as_json {
                println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
            } else {
                println!(
                    "quota status: active={} providers={}",
                    ledger.active_provider,
                    ledger.providers.len()
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("quota status: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_quota_check(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut provider: Option<String> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = PathBuf::from(v),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--provider" => match next_val(args, &mut i, "--provider") {
                Ok(v) => provider = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("quota check: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    match quota_check(&root, provider.as_deref()) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            } else {
                println!(
                    "quota check: provider={} ok={}",
                    res["provider"].as_str().unwrap_or(""),
                    res["ok"]
                );
            }
            if res["ok"].as_bool().unwrap_or(false) {
                ExitCode::SUCCESS
            } else {
                ExitCode::from(1)
            }
        }
        Err(e) => {
            eprintln!("quota check: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_quota_record(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut provider = "agy".to_string();
    let mut tokens = 0u64;
    let mut cost_usd = 0.0f64;
    let mut limit_usd: Option<f64> = None;
    let mut rate_limited = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = PathBuf::from(v),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--provider" => match next_val(args, &mut i, "--provider") {
                Ok(v) => provider = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--tokens" => match next_val(args, &mut i, "--tokens").and_then(|v| v.parse().map_err(|_| "invalid --tokens".to_string())) {
                Ok(v) => tokens = v,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--cost-usd" => match next_val(args, &mut i, "--cost-usd").and_then(|v| {
                let parsed = v
                    .parse::<f64>()
                    .map_err(|_| "invalid --cost-usd".to_string())?;
                if !parsed.is_finite() || parsed < 0.0 {
                    Err("invalid --cost-usd: must be a finite non-negative number".to_string())
                } else {
                    Ok(parsed)
                }
            }) {
                Ok(v) => cost_usd = v,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--limit-usd" => match next_val(args, &mut i, "--limit-usd").and_then(|v| {
                let parsed = v
                    .parse::<f64>()
                    .map_err(|_| "invalid --limit-usd".to_string())?;
                if !parsed.is_finite() || parsed < 0.0 {
                    Err("invalid --limit-usd: must be a finite non-negative number".to_string())
                } else {
                    Ok(parsed)
                }
            }) {
                Ok(v) => limit_usd = Some(v),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--rate-limited" => rate_limited = true,
            "--json" => as_json = true,
            other => {
                eprintln!("quota record: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    match quota_record(&root, &provider, tokens, cost_usd, limit_usd, rate_limited) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            } else {
                println!("quota recorded for {provider}");
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("quota record: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_quota_failover(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut from: Option<String> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = PathBuf::from(v),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--from" => match next_val(args, &mut i, "--from") {
                Ok(v) => from = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("quota failover: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    match quota_failover(&root, from.as_deref()) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            } else {
                println!(
                    "quota failover: switched={} active={}",
                    res["switched"],
                    res["active_provider"].as_str().unwrap_or("")
                );
            }
            if res["switched"].as_bool().unwrap_or(false) {
                ExitCode::SUCCESS
            } else {
                ExitCode::from(1)
            }
        }
        Err(e) => {
            eprintln!("quota failover: {e}");
            ExitCode::from(2)
        }
    }
}
