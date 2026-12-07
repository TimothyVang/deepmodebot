use std::collections::{BTreeMap, HashMap, HashSet};
use std::path::Path;
use std::process::ExitCode;
use std::sync::{Arc, OnceLock};

use axum::extract::State;
use axum::http::{HeaderMap, StatusCode};
use axum::response::IntoResponse;
use axum::routing::get;
use axum::Router;
use dmb_core::paths::atomic_write_text;
use dmb_core::process::run_cmd;
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

pub const ARENA_HTML: &str = include_str!("../data/arena.html");
pub const FONT_HEX: &str = include_str!("../data/font8x8_basic.hex");

pub const MAX_LINE: usize = 2000;
pub const MIN_W: usize = 60;
pub const MIN_H: usize = 20;
pub const FRAME_SCENE: usize = 18;
pub const FRAMES_LAST: usize = 3;
pub const TYPE_CPS: f64 = 60.0;

const AGENTS: &[&str] = &[
    "omp", "claude", "codex", "gemini", "cursor", "copilot", "opencode", "qwen", "kimi", "droid",
    "kiro", "pi", "iflow", "auggie", "goose", "amp", "bot.py",
];
const PR_AGENT_MARKERS: &[&str] = &["PR Reviewer Guide", "PR Code Suggestions"];
const WRITERS: &[&str] = &["OWNER", "MEMBER", "COLLABORATOR"];

const PAL: [[u8; 3]; 4] = [
    [0xE0, 0xEF, 0xC4],
    [0xA3, 0xC4, 0x7A],
    [0x4F, 0x7D, 0x4A],
    [0x1D, 0x33, 0x24],
];

struct ThreadPatterns {
    signature: Regex,
    thread_url: Regex,
    finding: Regex,
    verdict: Regex,
    answer_item: Regex,
    answer_row: Regex,
    answer_inline: Regex,
    table_rule: Regex,
    modeled: Regex,
    fenced_code: Regex,
    inline_code: Regex,
    html_tag: Regex,
    strong_focus: Regex,
    no_major: Regex,
    sha: Regex,
    finding_id: Regex,
    answer_gist: Regex,
    vote_gist: Regex,
    done_gist: Regex,
    tally: Regex,
    p_finding: Regex,
    word: Regex,
    multi_space: Regex,
    repo_re: Regex,
}

fn tpats() -> &'static ThreadPatterns {
    static P: OnceLock<ThreadPatterns> = OnceLock::new();
    P.get_or_init(|| ThreadPatterns {
        signature: Regex::new(
            r"^\*\*\S+ ((?:author|reviewer|verifier \d|panel|coordinator|trunk check)\b[^*]*)\*\*\s*·\s*(.*)$",
        )
        .expect("valid regex"),
        thread_url: Regex::new(
            r"^https://github\.com/([\w.-]+/[\w.-]+)/(pull|issues)/(\d+)(?:[/?#].*)?$",
        )
        .expect("valid regex"),
        finding: Regex::new(r"^\s*[-*]?\s*\**(P[012])\b[^—\n]*—\s*(.+)$").expect("valid regex"),
        verdict: Regex::new(r"(?i)(VERDICT:\s*(?:NOT )?DONE|^`?(?:panel|conversation):\s*[^\n]+)")
            .expect("valid regex"),
        answer_item: Regex::new(
            r"(?i)^\s*(?:\d+[.)]|[-*])\s*\*\*(.+?)[:.]?\s+(fixed|dismissed)\.?\*\*\s*(.*)$",
        )
        .expect("valid regex"),
        answer_row: Regex::new(
            r"(?i)^\|\s*([^|]*[^\s|])\s*\|\s*\*\*(fixed|dismissed)(?: in `?[0-9a-f]{7,40}`?)?\*\*[:.]?\s*(.*?)\s*\|?$",
        )
        .expect("valid regex"),
        answer_inline: Regex::new(
            r"(?i)\*\*(fixed|dismissed)(?: in `?[0-9a-f]{7,40}`?)?\*\*",
        )
        .expect("valid regex"),
        table_rule: Regex::new(r"^\|\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?$").expect("valid regex"),
        modeled: Regex::new(r"^(\S+) \((.+)\)$").expect("valid regex"),
        fenced_code: Regex::new(r"(?s)```.*?```").expect("valid regex"),
        inline_code: Regex::new(r"`[^`\n]+`").expect("valid regex"),
        html_tag: Regex::new(r"<[^>]+>").expect("valid regex"),
        strong_focus: Regex::new(r"<strong>([^<]{3,80})</strong>").expect("valid regex"),
        no_major: Regex::new(r"No major issues detected[^<\n]*").expect("valid regex"),
        sha: Regex::new(r"^[0-9a-f]{7,40}$").expect("valid regex"),
        finding_id: Regex::new(r"^[A-Za-z]+\d+$").expect("valid regex"),
        answer_gist: Regex::new(
            r"(?i)^(fixed|dismissed)\b\s*(.*?)(?:\s+in ([0-9a-f]{7,40}))?\s*—\s*(.*)$",
        )
        .expect("valid regex"),
        vote_gist: Regex::new(r"(?i)^vote:\s*(\S+)(?:\s*—\s*(.*))?$").expect("valid regex"),
        done_gist: Regex::new(r"(?i)^VERDICT:\s*((?:NOT )?DONE)").expect("valid regex"),
        tally: Regex::new(r"(?i)(?:^|[^0-9])(\d{1,3})/(\d{1,3})(?:[^0-9]|$)\s*(PASS|DONE)?")
            .expect("valid regex"),
        p_finding: Regex::new(r"^(P[012]):\s*(.*)$").expect("valid regex"),
        word: Regex::new(r"[a-z0-9_]+").expect("valid regex"),
        multi_space: Regex::new(r" {2,}").expect("valid regex"),
        repo_re: Regex::new(r"^[\w.-]+/[\w.-]+$").expect("valid regex"),
    })
}

pub fn sprite_rows(kind: &str) -> &'static [&'static str; 16] {
    static AUTHOR: [&str; 16] = [
        "....33333333....",
        "...3222222223...",
        "..333333333333..",
        "...3111111113...",
        "...3133113313...",
        "...3133113313...",
        "...3111111113.3.",
        "...3113333113313",
        "....33333333.313",
        ".....3223....313",
        "...33222233..313",
        "..32222222233313",
        "..32222222223313",
        "..3222222222333.",
        "..322222222223..",
        "...333....333...",
    ];
    static REVIEWER: [&str; 16] = [
        "................",
        "....33333333....",
        "...3111111113...",
        "..333333333333..",
        "..300033330003..",
        "..300033330003..",
        "..333333333333..",
        "...3111111113...",
        "...3113333113...",
        "....33333333.33.",
        "...3322222333003",
        "..32222222223003",
        "..3222222223.33.",
        "..32222222233...",
        "..322222222223..",
        "...333....333...",
    ];
    static VERIFIER: [&str; 16] = [
        "..333333333333..",
        ".32222222222223.",
        ".32000000000023.",
        ".32000000033023.",
        ".32000000330023.",
        ".32030003300023.",
        ".32033033000023.",
        ".32003330000023.",
        ".32000300000023.",
        ".32000000000023.",
        "..320000000023..",
        "..322000000223..",
        "...3220000223...",
        "....32222223....",
        ".....322223.....",
        "......3333......",
    ];
    static PANEL: [&str; 16] = [
        "..3333333333....",
        "..3222222223....",
        "..3333333333.333",
        "..3111111113.333",
        "..3133113313..3.",
        "..3111111113..3.",
        "..3113333113..3.",
        "...33333333...3.",
        ".33300000033.33.",
        ".33330000333333.",
        ".333330033333...",
        ".333333333333...",
        ".333333333333...",
        ".333333333333...",
        ".333333333333...",
        "..333....333....",
    ];
    static COORDINATOR: [&str; 16] = [
        "..3....33....3..",
        ".3....3113....3.",
        ".3.....33.....3.",
        "..3....33....3..",
        "....33333333....",
        "...3111111113...",
        "...3133113313...",
        "...3111111113...",
        "...3113333113...",
        "....33333333....",
        "...3322222233...",
        "..322200002223..",
        "..322200002223..",
        "..322222222223..",
        "..322222222223..",
        "...333....333...",
    ];
    static PR_AGENT: [&str; 16] = [
        "................",
        ".....333333.....",
        "...3311111133...",
        "..311111111113..",
        ".31111333311113.",
        "3311130000311133",
        "3231300330031323",
        "3231300330031323",
        "3311130000311133",
        ".31111333311113.",
        "..311111111113..",
        "...3311111133...",
        ".....333333.....",
        "......3..3......",
        ".....3....3.....",
        "................",
    ];
    static PR: [&str; 16] = [
        "..333333333.....",
        "..3000000033....",
        "..30000000303...",
        "..300000003333..",
        "..300000000003..",
        "..303300003303..",
        "..303300003303..",
        "..300000000003..",
        "..302222222203..",
        "..300000000003..",
        "..302222220003..",
        "..300000000003..",
        "..302222222203..",
        "..300000000003..",
        "..333333333333..",
        "................",
    ];
    static ISSUE: [&str; 16] = [
        "................",
        "..333333333333..",
        ".31111111111113.",
        ".31111133111113.",
        ".31111133111113.",
        ".31111133111113.",
        ".31111133111113.",
        ".31111111111113.",
        ".31111133111113.",
        ".31111111111113.",
        "..331133333333..",
        "...3113.........",
        "...313..........",
        "...33...........",
        "................",
        "................",
    ];
    match kind {
        "author" => &AUTHOR,
        "reviewer" => &REVIEWER,
        "verifier" => &VERIFIER,
        "panel" => &PANEL,
        "coordinator" => &COORDINATOR,
        "pr-agent" => &PR_AGENT,
        "pr" => &PR,
        "issue" => &ISSUE,
        _ => &AUTHOR,
    }
}

pub fn all_sprites_json() -> Value {
    let mut map = serde_json::Map::new();
    for k in [
        "author",
        "reviewer",
        "verifier",
        "panel",
        "coordinator",
        "pr-agent",
        "pr",
        "issue",
    ] {
        map.insert(k.to_string(), json!(sprite_rows(k).as_slice()));
    }
    Value::Object(map)
}

// ============================================================================
// show_thread.py parity
// ============================================================================

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct SignatureInfo {
    pub role: String,
    pub voice: String,
    pub kind: String,
    pub number: Option<u8>,
    pub lens: Option<String>,
    pub agent: Option<String>,
    pub model: Option<String>,
    pub head: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Voice {
    pub id: u64,
    pub html_url: String,
    pub time: String,
    pub role: String,
    pub voice: String,
    pub kind: String,
    pub number: Option<u8>,
    pub lens: Option<String>,
    pub agent: Option<String>,
    pub model: Option<String>,
    pub head: String,
    pub gist: Vec<String>,
    pub findings: BTreeMap<String, String>,
    pub body: String,
}

pub fn parse_url(url: &str) -> Option<(String, u64, String)> {
    let caps = tpats().thread_url.captures(url.trim())?;
    let repo = caps[1].to_string();
    let kind = if &caps[2] == "pull" { "pr" } else { "issue" }.to_string();
    let num: u64 = caps[3].parse().ok()?;
    Some((repo, num, kind))
}

pub fn gh_json(path: &str, paginate: bool) -> Result<Value, String> {
    let args: Vec<&str> = if paginate {
        vec!["api", "--paginate", "--jq", ".[]", path]
    } else {
        vec!["api", path]
    };
    let res = run_cmd("gh", &args);
    if res.code != 0 {
        let tail: String = res.stderr.trim().chars().rev().take(400).collect();
        let tail: String = tail.chars().rev().collect();
        return Err(format!("gh api {path} failed: {tail}"));
    }
    if paginate {
        let mut arr = Vec::new();
        for line in res.stdout.lines() {
            let t = line.trim();
            if t.is_empty() {
                continue;
            }
            let val: Value = serde_json::from_str(t)
                .map_err(|e| format!("failed to parse gh json line: {e}"))?;
            arr.push(val);
        }
        Ok(Value::Array(arr))
    } else {
        serde_json::from_str(&res.stdout).map_err(|e| format!("failed to parse gh json: {e}"))
    }
}

pub fn parse_signature(line: &str) -> Option<SignatureInfo> {
    let caps = tpats().signature.captures(line.trim())?;
    let voice = caps[1].trim().to_string();
    let head = caps[2]
        .replace("head", "")
        .replace('`', "")
        .trim()
        .to_string();
    let parts: Vec<&str> = voice.split('·').map(str::trim).collect();
    let role = parts.first().copied().unwrap_or("").to_string();
    let kind = if role == "trunk check" {
        "verifier".to_string()
    } else {
        role.split_whitespace().next().unwrap_or("").to_string()
    };
    let number = if kind == "verifier" && role != "trunk check" {
        role.split_whitespace()
            .nth(1)
            .and_then(|s| s.parse::<u8>().ok())
    } else {
        None
    };
    let mut lens = None;
    let mut agent = None;
    let mut model = None;
    for label in parts.iter().skip(1).copied().filter(|s| !s.is_empty()) {
        if let Some(mc) = tpats().modeled.captures(label) {
            agent = Some(mc[1].to_string());
            model = Some(mc[2].to_string());
        } else if AGENTS.contains(&label) {
            agent = Some(label.to_string());
        } else {
            lens = Some(label.to_string());
        }
    }
    Some(SignatureInfo {
        role,
        voice,
        kind,
        number,
        lens,
        agent,
        model,
        head,
    })
}

pub fn is_pr_agent(body: &str) -> bool {
    PR_AGENT_MARKERS.iter().any(|m| body.contains(m))
}

pub fn may_speak(comment: &Value) -> bool {
    let is_bot = comment
        .get("user")
        .and_then(|u| u.get("type"))
        .and_then(Value::as_str)
        == Some("Bot");
    let assoc = comment
        .get("author_association")
        .and_then(Value::as_str)
        .unwrap_or("");
    is_bot || WRITERS.contains(&assoc)
}

fn strip_html_comments(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    let mut rest = text;
    while let Some(start) = rest.find("<!--") {
        out.push_str(&rest[..start]);
        let after = &rest[start + 4..];
        if let Some(end) = after.find("-->") {
            rest = &after[end + 3..];
        } else {
            return out;
        }
    }
    out.push_str(rest);
    out
}

fn decode_html_entity(entity: &str) -> Option<char> {
    match entity {
        "amp" => Some('&'),
        "lt" => Some('<'),
        "gt" => Some('>'),
        "quot" => Some('"'),
        "apos" | "#39" | "#x27" => Some('\''),
        "nbsp" => Some('\u{00a0}'),
        e if e.starts_with("#x") || e.starts_with("#X") => {
            let hex = &e[2..];
            (!hex.is_empty() && hex.bytes().all(|b| b.is_ascii_hexdigit()))
                .then(|| u32::from_str_radix(&hex[..hex.len().min(7)], 16).ok())
                .flatten()
                .and_then(char::from_u32)
        }
        e if e.starts_with('#') => {
            let dec = &e[1..];
            (!dec.is_empty() && dec.bytes().all(|b| b.is_ascii_digit()))
                .then(|| dec[..dec.len().min(7)].parse::<u32>().ok())
                .flatten()
                .and_then(char::from_u32)
        }
        _ => None,
    }
}

pub fn unescape_html(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    let bytes = s.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'&' {
            if let Some(semi_rel) = s[i..].find(';') {
                if semi_rel <= 12 {
                    let entity = &s[i + 1..i + semi_rel];
                    let decoded = decode_html_entity(entity);
                    if let Some(ch) = decoded {
                        out.push(ch);
                        i += semi_rel + 1;
                        continue;
                    }
                }
            }
        }
        let ch = s[i..].chars().next().expect("checked invariant");
        out.push(ch);
        i += ch.len_utf8();
    }
    out
}

pub fn clean(text: &str) -> String {
    let p = tpats();
    let without_code = p.fenced_code.replace_all(text, "");
    let cleaned_nul = without_code.replace('\0', "");
    let mut spans: Vec<String> = Vec::new();
    let shielded = p
        .inline_code
        .replace_all(&cleaned_nul, |caps: &regex::Captures| {
            let idx = spans.len();
            spans.push(caps[0].to_string());
            format!("\x00{idx}\x00")
        })
        .into_owned();
    let no_comments = strip_html_comments(&shielded);
    let no_tags = p.html_tag.replace_all(&no_comments, " ").into_owned();
    let mut restored = String::with_capacity(no_tags.len());
    let mut rest = no_tags.as_str();
    while let Some(a) = rest.find('\x00') {
        restored.push_str(&rest[..a]);
        let after = &rest[a + 1..];
        if let Some(b) = after.find('\x00') {
            if let Ok(idx) = after[..b].parse::<usize>() {
                if let Some(span) = spans.get(idx) {
                    restored.push_str(span);
                }
            }
            rest = &after[b + 1..];
        } else {
            break;
        }
    }
    restored.push_str(rest);
    unescape_html(&restored)
}

fn clip(text: &str, limit: Option<usize>) -> String {
    match limit {
        None => text.to_string(),
        Some(n) => text.chars().take(n).collect(),
    }
}

pub fn json_objects(body: &str) -> Vec<Value> {
    let mut out = Vec::new();
    let mut current: Option<Vec<&str>> = None;
    let mut lang = String::new();
    for line in body.lines() {
        let stripped = line.trim();
        if !stripped.starts_with("```") {
            if let Some(ref mut buf) = current {
                buf.push(line);
            }
        } else if current.is_none() {
            current = Some(Vec::new());
            lang = stripped[3..].trim().to_ascii_lowercase();
        } else {
            let block = current.take().expect("checked invariant").join("\n");
            let trimmed = block.trim();
            if (lang.is_empty() || lang == "json") && trimmed.starts_with('{') {
                if let Some(val) = dmb_core::json::parse_value(trimmed) {
                    if val.is_object() {
                        out.push(val);
                    }
                }
            }
        }
    }
    out
}

fn records<'a>(data: &'a Value, key: &str) -> Vec<&'a Value> {
    data.get(key)
        .and_then(Value::as_array)
        .map(|arr| arr.iter().filter(|v| v.is_object()).collect())
        .unwrap_or_default()
}

pub fn json_gist(objects: &[Value], limit: Option<usize>) -> Vec<String> {
    let mut out = Vec::new();
    let mut seen = HashSet::new();
    fn push_unique(out: &mut Vec<String>, seen: &mut HashSet<String>, s: String) {
        if seen.insert(s.clone()) {
            out.push(s);
        }
    }
    for data in objects {
        for f in records(data, "findings") {
            let sev = f.get("severity").and_then(Value::as_str).unwrap_or("?");
            let file = f.get("file").and_then(Value::as_str).unwrap_or("");
            let line = match f.get("line") {
                Some(Value::Number(n)) => n.to_string(),
                Some(Value::String(s)) => s.clone(),
                _ => String::new(),
            };
            let claim = f.get("claim").and_then(Value::as_str).unwrap_or("");
            push_unique(&mut out, &mut seen, format!("{sev}: {file}:{line} — {}", clip(claim, limit)));
        }
        for r in records(data, "responses") {
            let action = r.get("action").and_then(Value::as_str).unwrap_or("?");
            let id = r.get("id").and_then(Value::as_str).unwrap_or("");
            let sha_part = r
                .get("sha")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(|s| format!(" in {}", s.chars().take(8).collect::<String>()))
                .unwrap_or_default();
            let reason = r.get("reason").and_then(Value::as_str).unwrap_or("");
            push_unique(&mut out, &mut seen, format!("{action} {id}{sha_part} — {}", clip(reason, limit)));
        }
        if let Some(vote) = data.get("vote") {
            let v_str = match vote {
                Value::String(s) => s.clone(),
                other => other.to_string(),
            };
            let ev = data.get("evidence").and_then(Value::as_str).unwrap_or("");
            push_unique(&mut out, &mut seen, format!("vote: {v_str} — {}", clip(ev, limit)));
        }
        if out.is_empty() && data.get("findings").is_some() {
            push_unique(&mut out, &mut seen, "no findings".to_string());
        }
    }
    out
}

pub fn finding_texts(objects: &[Value]) -> BTreeMap<String, String> {
    let mut out = BTreeMap::new();
    for data in objects {
        for (i, f) in records(data, "findings").into_iter().enumerate() {
            let sev = f
                .get("severity")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_ascii_uppercase();
            if matches!(sev.as_str(), "P0" | "P1" | "P2") {
                let id = f
                    .get("id")
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
                    .map(String::from)
                    .unwrap_or_else(|| format!("F{}", i + 1));
                let file = f.get("file").and_then(Value::as_str).unwrap_or("");
                let claim = f.get("claim").and_then(Value::as_str).unwrap_or("");
                out.entry(id).or_insert_with(|| format!("{file} {claim}"));
            }
        }
    }
    out
}

fn split_sentences(line: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut start = 0;
    let chars: Vec<(usize, char)> = line.char_indices().collect();
    let mut i = 0;
    while i < chars.len() {
        let (idx, ch) = chars[i];
        if matches!(ch, '.' | '!' | '?') && i + 1 < chars.len() && chars[i + 1].1.is_whitespace() {
            let end = idx + ch.len_utf8();
            out.push(line[start..end].to_string());
            let mut j = i + 1;
            while j < chars.len() && chars[j].1.is_whitespace() {
                j += 1;
            }
            if j < chars.len() {
                start = chars[j].0;
                i = j;
                continue;
            } else {
                start = line.len();
                break;
            }
        }
        i += 1;
    }
    if start < line.len() {
        out.push(line[start..].to_string());
    }
    out
}

pub fn prose_answers(lines: &[String], limit: Option<usize>) -> Vec<String> {
    let p = tpats();
    let mut out = Vec::new();
    for line in lines {
        if let Some(caps) = p
            .answer_item
            .captures(line)
            .or_else(|| p.answer_row.captures(line))
        {
            let title = caps[1].replace("**", "");
            let action = caps[2].to_ascii_lowercase();
            let rest = caps[3].replace("**", "");
            out.push(format!("{} {} — {}", action, title.trim(), clip(&rest, limit)));
            continue;
        }
        if let Some(caps) = p.answer_inline.captures(line) {
            let action = caps[1].to_ascii_lowercase();
            let sentences = split_sentences(line);
            if let Some(sent) = sentences.into_iter().find(|s| p.answer_inline.is_match(s)) {
                out.push(format!(
                    "{action} — {}",
                    clip(&sent.replace("**", ""), limit)
                ));
            }
        }
    }
    out
}

fn split_unescaped_pipes(s: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut cur = String::new();
    let chars: Vec<char> = s.chars().collect();
    let mut i = 0;
    while i < chars.len() {
        if chars[i] == '\\' && i + 1 < chars.len() && chars[i + 1] == '|' {
            cur.push('|');
            i += 2;
        } else if chars[i] == '|' {
            out.push(cur.trim().to_string());
            cur.clear();
            i += 1;
        } else {
            cur.push(chars[i]);
            i += 1;
        }
    }
    out.push(cur.trim().to_string());
    out
}

pub fn untable(lines: &[String]) -> Vec<String> {
    let p = tpats();
    let is_rule = |i: usize| -> bool {
        i >= 1
            && i < lines.len()
            && p.table_rule.is_match(&lines[i])
            && lines[i - 1].starts_with('|')
            && !(i >= 2 && lines[i - 2].starts_with('|'))
    };
    let mut out = Vec::new();
    for (i, line) in lines.iter().enumerate() {
        if !line.starts_with('|') || p.answer_row.is_match(line) {
            out.push(line.clone());
        } else if !(is_rule(i) || is_rule(i + 1)) {
            let trimmed = line.trim_matches('|');
            let cells: Vec<String> = split_unescaped_pipes(trimmed)
                .into_iter()
                .filter(|c| !c.is_empty())
                .collect();
            if !cells.is_empty() {
                out.push(cells.join(" · "));
            }
        }
    }
    out
}

pub fn gist(body: &str, kind: &str, limit: Option<usize>, objects: Option<&[Value]>) -> Vec<String> {
    let p = tpats();
    if kind == "pr-agent" && body.contains("PR Reviewer Guide") {
        if let Some((_, after)) = body.split_once("Recommended focus areas") {
            let section = after.split("</table>").next().unwrap_or(after);
            let mut titles = Vec::new();
            let mut seen = HashSet::new();
            for caps in p.strong_focus.captures_iter(section) {
                let t = caps[1].trim().to_string();
                if seen.insert(t.clone()) {
                    titles.push(t);
                }
            }
            if !titles.is_empty() {
                return vec![format!("focus: {}", titles.join("; "))];
            }
        }
        if let Some(m) = p.no_major.find(body) {
            return vec![m.as_str().trim().to_string()];
        }
        return vec!["No major issues detected".to_string()];
    }

    let owned_objs;
    let objs = match objects {
        Some(o) => o,
        None => {
            owned_objs = json_objects(body);
            &owned_objs
        }
    };
    let structured = json_gist(objs, limit);
    if !structured.is_empty() {
        return structured;
    }

    let raw_lines: Vec<String> = clean(body)
        .lines()
        .map(|l| l.trim().chars().take(MAX_LINE).collect::<String>())
        .filter(|l| !l.is_empty())
        .collect();
    let lines = untable(&raw_lines);

    let found: Vec<String> = lines
        .iter()
        .filter_map(|l| {
            let c = p.finding.captures(l)?;
            Some(format!(
                "{}: {}",
                &c[1],
                clip(&c[2].replace("**", ""), limit)
            ))
        })
        .collect();
    let verdict = lines
        .iter()
        .find_map(|l| p.verdict.captures(l).map(|c| c[1].to_string()));
    if !found.is_empty() {
        let mut res = Vec::new();
        if let Some(v) = verdict {
            res.push(v);
        }
        res.extend(found);
        return res;
    }
    if let Some(v) = verdict {
        return vec![v];
    }

    let tail = if lines.len() > 1 { &lines[1..] } else { &[] };
    let mut first = tail
        .iter()
        .find(|l| !l.starts_with('#'))
        .cloned()
        .unwrap_or_default();
    let answers = if kind == "author" {
        prose_answers(tail, limit)
    } else {
        Vec::new()
    };
    if !answers.is_empty() {
        if p.answer_item.is_match(&first) || p.answer_row.is_match(&first) {
            first.clear();
        } else {
            let kept: Vec<String> = split_sentences(&first)
                .into_iter()
                .take_while(|s| !p.answer_inline.is_match(s))
                .collect();
            first = kept.join(" ");
        }
    }
    let first_clean = clip(&first.replace("**", ""), limit.map(|n| n + 60));
    let mut out = Vec::new();
    if !first_clean.is_empty() {
        out.push(first_clean);
    }
    out.extend(answers);
    out
}

pub fn voice(comment: &Value, limit: Option<usize>) -> Option<Voice> {
    if !may_speak(comment) {
        return None;
    }
    let body = comment.get("body").and_then(Value::as_str).unwrap_or("");
    let first_line = body.trim().lines().next().unwrap_or("");
    let who = match parse_signature(first_line) {
        Some(sig) => sig,
        None => {
            if !is_pr_agent(body) {
                return None;
            }
            SignatureInfo {
                role: "pr-agent".to_string(),
                voice: "pr-agent".to_string(),
                kind: "pr-agent".to_string(),
                number: None,
                lens: None,
                agent: None,
                model: None,
                head: String::new(),
            }
        }
    };
    let objects = json_objects(body);
    let gist_lines = gist(body, &who.kind, limit, Some(&objects));
    let findings = finding_texts(&objects);
    Some(Voice {
        id: comment.get("id").and_then(Value::as_u64).unwrap_or(0),
        html_url: comment
            .get("html_url")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string(),
        time: comment
            .get("created_at")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string(),
        role: who.role,
        voice: who.voice,
        kind: who.kind,
        number: who.number,
        lens: who.lens,
        agent: who.agent,
        model: who.model,
        head: who.head,
        gist: gist_lines,
        findings,
        body: body.to_string(),
    })
}

pub fn printable(line: &str) -> String {
    line.chars()
        .filter(|&c| {
            let cp = c as u32;
            !((cp <= 0x08) || (0x0b..=0x1f).contains(&cp) || (0x7f..=0x9f).contains(&cp))
        })
        .collect()
}

pub fn digest(found: &[Voice], full: bool) -> Vec<String> {
    let mut out = Vec::new();
    for v in found {
        let hhmm: String = if v.time.chars().count() >= 16 {
            v.time.chars().skip(11).take(5).collect()
        } else {
            String::new()
        };
        let head_part = if v.head.is_empty() {
            String::new()
        } else {
            format!("  @ {}", v.head)
        };
        out.push(format!("\n{hhmm}  {}{head_part}  (#{})", v.voice, v.id));
        if !full {
            for line in &v.gist {
                out.push(format!("    {line}"));
            }
        } else {
            let lines: Vec<&str> = v.body.trim().lines().collect();
            let slice = if v.kind == "pr-agent" || lines.is_empty() {
                &lines[..]
            } else {
                &lines[1..]
            };
            for line in slice {
                out.push(format!("    {line}"));
            }
        }
    }
    out.into_iter().map(|l| printable(&l)).collect()
}

// ============================================================================
// arena.py state machine
// ============================================================================

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Score {
    pub open: usize,
    pub peak: usize,
    pub votes: [Option<String>; 3],
    pub merged: bool,
}

impl Default for Score {
    fn default() -> Self {
        Self {
            open: 0,
            peak: 0,
            votes: [None, None, None],
            merged: false,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BattleTurn {
    pub id: u64,
    pub html_url: String,
    pub time: String,
    pub role: String,
    pub voice: String,
    pub kind: String,
    pub number: Option<u8>,
    pub lens: Option<String>,
    pub agent: Option<String>,
    pub model: Option<String>,
    pub head: String,
    pub gist: Vec<String>,
    #[serde(default)]
    pub body: String,
    pub name: String,
    pub lines: Vec<String>,
    pub after: Score,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ThreadMeta {
    pub url: String,
    pub repo: String,
    pub number: u64,
    pub kind: String,
    pub title: String,
    pub state: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ThreadBattle {
    pub url: String,
    pub repo: String,
    pub number: u64,
    pub kind: String,
    pub title: String,
    pub state: String,
    pub label: String,
    pub intro: Vec<String>,
    pub turns: Vec<BattleTurn>,
    pub outro: Vec<String>,
}

pub fn thread_label(kind: &str, number: u64) -> String {
    format!("{} #{number}", if kind == "pr" { "PR" } else { "Issue" })
}

pub fn speaker_name(v: &Voice) -> String {
    if v.kind == "pr-agent" {
        "PR-AGENT".to_string()
    } else {
        v.role.to_ascii_uppercase()
    }
}

pub fn full_name(v: &Voice) -> String {
    let s = speaker_name(v);
    match &v.lens {
        Some(l) if !l.is_empty() => format!("{s} ({l})"),
        _ => s,
    }
}

fn same_head(a: &str, b: &str) -> bool {
    a.starts_with(b) || b.starts_with(a)
}

pub fn fold(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for ch in text.chars() {
        if ch == '`' {
            continue;
        }
        if ch < ' ' || ch == '\x7f' {
            out.push(' ');
        } else if (ch as u32) < 128 {
            out.push(ch);
        } else {
            match ch {
                '—' | '–' | '‑' | '·' => out.push('-'),
                '•' => out.push('*'),
                '×' => out.push('x'),
                '→' => out.push_str("->"),
                '←' => out.push_str("<-"),
                '⇒' => out.push_str("=>"),
                '…' => out.push_str("..."),
                '‘' | '’' => out.push('\''),
                '“' | '”' => out.push('"'),
                '≥' => out.push_str(">="),
                '≤' => out.push_str("<="),
                '≠' => out.push_str("!="),
                '✓' | '✔' => out.push('v'),
                '✗' | '✘' => out.push('x'),
                '°' => out.push('o'),
                '\u{00a0}' => out.push(' '),
                // Basic Latin-1 accented letters folded cleanly
                'á' | 'à' | 'â' | 'ä' | 'ã' | 'å' => out.push('a'),
                'Á' | 'À' | 'Â' | 'Ä' | 'Ã' | 'Å' => out.push('A'),
                'é' | 'è' | 'ê' | 'ë' => out.push('e'),
                'É' | 'È' | 'Ê' | 'Ë' => out.push('E'),
                'í' | 'ì' | 'î' | 'ï' => out.push('i'),
                'Í' | 'Ì' | 'Î' | 'Ï' => out.push('I'),
                'ó' | 'ò' | 'ô' | 'ö' | 'õ' => out.push('o'),
                'Ó' | 'Ò' | 'Ô' | 'Ö' | 'Õ' => out.push('O'),
                'ú' | 'ù' | 'û' | 'ü' => out.push('u'),
                'Ú' | 'Ù' | 'Û' | 'Ü' => out.push('U'),
                'ñ' => out.push('n'),
                'Ñ' => out.push('N'),
                'ç' => out.push('c'),
                'Ç' => out.push('C'),
                _ => {}
            }
        }
    }
    tpats()
        .multi_space
        .replace_all(&out, " ")
        .trim()
        .to_string()
}

pub fn turn_lines(v: &Voice, first: bool, prev_head: &str) -> Vec<String> {
    let p = tpats();
    let name = full_name(v);
    let who = speaker_name(v);
    let mut lines = vec![if first {
        format!("{name} appeared!")
    } else {
        format!("{name} returns!")
    }];

    let head = v.head.as_str();
    if p.sha.is_match(head) && p.sha.is_match(prev_head) && !same_head(head, prev_head) {
        lines.push(format!("The head moved to {head}."));
    }

    if v.kind == "panel" && !v.gist.is_empty() {
        let joined = v.gist.join(" ");
        if let Some(caps) = p.tally.captures(&joined) {
            let k = &caps[1];
            let n = &caps[2];
            let word = caps.get(3).map(|m| m.as_str().to_ascii_uppercase());
            lines.push(match word {
                Some(w) => format!("The panel: {k}/{n} {w}."),
                None => format!("The panel: {k}/{n}."),
            });
        }
    }

    let parse_ans = |g: &str| -> Option<(String, String, String, String)> {
        let c = p.answer_gist.captures(g)?;
        let action = c[1].to_ascii_lowercase();
        let ident = c[2].to_string();
        let sha_explicit = c.get(3).map(|m| m.as_str()).unwrap_or("");
        let sha = if !sha_explicit.is_empty() {
            sha_explicit.to_string()
        } else if action == "fixed" && p.sha.is_match(head) {
            head.to_string()
        } else {
            String::new()
        };
        let reason = c[4].to_string();
        Some((action, ident, sha, reason))
    };

    let mut moves: HashMap<(String, String), usize> = HashMap::new();
    for g in &v.gist {
        if let Some((action, _, sha, _)) = parse_ans(g) {
            *moves.entry((action, sha)).or_insert(0) += 1;
        }
    }

    for g in &v.gist {
        if let Some(c) = p.p_finding.captures(g) {
            let sev = &c[1];
            lines.push(format!("It found a {sev}: {}", &c[2]));
            if sev == "P0" {
                lines.push("A critical hit!".to_string());
            } else if sev == "P1" {
                lines.push("It's super effective!".to_string());
            }
        } else if let Some((action, ident, sha, reason)) = parse_ans(g) {
            if let Some(count) = moves.remove(&(action.clone(), sha.clone())) {
                let verb = if action == "fixed" { "FIX" } else { "DISMISS" };
                let x_part = if count > 1 {
                    format!(" x{count}")
                } else {
                    String::new()
                };
                let sha_part = if !sha.is_empty() {
                    format!(" (in {sha})")
                } else {
                    String::new()
                };
                lines.push(format!("{who} used {verb}!{x_part}{sha_part}"));
            }
            if !ident.is_empty() {
                lines.push(format!("{ident} — {reason}"));
            } else {
                lines.push(reason);
            }
        } else if let Some(c) = p.vote_gist.captures(g) {
            lines.push(format!("{who} voted {}!", c[1].to_ascii_uppercase()));
            if let Some(ev) = c.get(2).map(|m| m.as_str()).filter(|s| !s.is_empty()) {
                lines.push(ev.to_string());
            }
        } else if let Some(c) = p.done_gist.captures(g) {
            let verdict = c[1].to_ascii_uppercase();
            if v.kind == "verifier" {
                lines.push(format!("{who} voted {verdict}!"));
            } else {
                lines.push(format!("{who}'s verdict: {verdict}!"));
            }
        } else if let Some(rest) = g.strip_prefix("focus: ") {
            lines.push(format!("It points at: {rest}"));
        } else if g == "no findings" {
            lines.push("It found no findings!".to_string());
        } else {
            lines.push(g.clone());
        }
    }

    lines.into_iter().map(|l| fold(&l)).collect()
}

fn vote_of(v: &Voice) -> Option<String> {
    let p = tpats();
    for g in &v.gist {
        if let Some(c) = p.vote_gist.captures(g) {
            return Some(if c[1].eq_ignore_ascii_case("PASS") {
                "PASS".to_string()
            } else {
                "FAIL".to_string()
            });
        }
        if let Some(c) = p.done_gist.captures(g) {
            return Some(if c[1].eq_ignore_ascii_case("DONE") {
                "PASS".to_string()
            } else {
                "FAIL".to_string()
            });
        }
    }
    None
}

fn is_merge_note(v: &Voice) -> bool {
    v.head == "merge note" || v.gist.iter().any(|g| g.starts_with("Merged"))
}

fn words(text: &str) -> HashSet<String> {
    let lower = text.to_ascii_lowercase();
    tpats()
        .word
        .find_iter(&lower)
        .map(|m| m.as_str().to_string())
        .filter(|w| w.len() > 3)
        .collect()
}

pub fn battle(meta: ThreadMeta, found: &[Voice]) -> ThreadBattle {
    let p = tpats();
    let label = thread_label(&meta.kind, meta.number);
    let merged = meta.state == "merged";
    let mut score = Score::default();
    let mut seen: HashSet<String> = HashSet::new();
    let mut head = String::new();
    let mut panel_seen = false;
    let mut merge_said = false;
    let mut turns: Vec<BattleTurn> = Vec::new();
    // Preserves report order: Vec<((reviewer_name, finding_id), text)>
    let mut open_findings: Vec<((String, String), String)> = Vec::new();
    let mut reported: HashMap<String, Vec<(String, String)>> = HashMap::new();

    for v in found {
        let fname = full_name(v);
        let mut lines = turn_lines(v, !seen.contains(&fname), &head);
        seen.insert(fname.clone());
        if p.sha.is_match(&v.head) {
            head = v.head.clone();
        }
        if v.kind == "reviewer" || v.kind == "pr-agent" {
            if let Some(prev_keys) = reported.get(&fname) {
                open_findings.retain(|(k, _)| !prev_keys.contains(k));
            }
            let texts: Vec<(String, String)> = if !v.findings.is_empty() {
                v.findings
                    .iter()
                    .map(|(k, val)| (k.clone(), val.clone()))
                    .collect()
            } else {
                v.gist
                    .iter()
                    .filter(|g| p.p_finding.is_match(g))
                    .map(|g| (g.clone(), g.clone()))
                    .collect()
            };
            let new_keys: Vec<(String, String)> = texts
                .iter()
                .map(|(id, _)| (fname.clone(), id.clone()))
                .collect();
            reported.insert(fname.clone(), new_keys);
            for (id, txt) in texts {
                let key = (fname.clone(), id);
                if let Some(slot) = open_findings.iter_mut().find(|(k, _)| *k == key) {
                    slot.1 = txt;
                } else {
                    open_findings.push((key, txt));
                }
            }
        } else if v.kind == "author" {
            for g in &v.gist {
                if let Some(c) = p.answer_gist.captures(g) {
                    if !open_findings.is_empty() {
                        let ident = c[2].trim();
                        let reason = &c[4];
                        let remove_idx = if p.finding_id.is_match(ident) {
                            open_findings.iter().position(|(k, _)| k.1 == ident)
                        } else {
                            let said = words(if ident.is_empty() { reason } else { ident });
                            let mut best_idx = None;
                            let mut best_score = 0usize;
                            for (idx, (_, txt)) in open_findings.iter().enumerate() {
                                let overlap = said.intersection(&words(txt)).count();
                                if overlap > best_score {
                                    best_score = overlap;
                                    best_idx = Some(idx);
                                }
                            }
                            best_idx
                        };
                        if let Some(idx) = remove_idx {
                            open_findings.remove(idx);
                        }
                    }
                }
            }
        } else if v.kind == "verifier" {
            if let (Some(num), Some(vt)) = (v.number, vote_of(v)) {
                if (1..=3).contains(&num) {
                    if panel_seen {
                        score.votes = [None, None, None];
                        panel_seen = false;
                    }
                    score.votes[(num - 1) as usize] = Some(vt);
                }
            }
        } else if v.kind == "panel" {
            panel_seen = true;
        }

        score.open = open_findings.len();
        score.peak = score.peak.max(score.open);
        if merged && !merge_said && is_merge_note(v) {
            lines.push(format!("{label} was merged!"));
            merge_said = true;
            score.merged = true;
        }

        turns.push(BattleTurn {
            id: v.id,
            html_url: v.html_url.clone(),
            time: v.time.clone(),
            role: v.role.clone(),
            voice: v.voice.clone(),
            kind: v.kind.clone(),
            number: v.number,
            lens: v.lens.clone(),
            agent: v.agent.clone(),
            model: v.model.clone(),
            head: v.head.clone(),
            gist: v.gist.clone(),
            body: v.body.clone(),
            name: speaker_name(v),
            lines,
            after: score.clone(),
        });
    }

    let outro = if merged {
        if merge_said {
            Vec::new()
        } else {
            vec![fold(&format!("{label} was merged!"))]
        }
    } else if meta.state == "closed" {
        vec![fold(&format!("{label} was closed."))]
    } else {
        vec!["The conversation goes on...".to_string()]
    };

    let intro = vec![
        if meta.kind == "pr" {
            format!("{label} wants to merge!")
        } else {
            format!("{label} was opened!")
        },
        fold(&format!("\"{}\"", meta.title)),
    ];

    ThreadBattle {
        url: meta.url,
        repo: meta.repo,
        number: meta.number,
        kind: meta.kind,
        title: meta.title,
        state: meta.state,
        label,
        intro,
        turns,
        outro,
    }
}

pub fn render_arena_html(data: &Value) -> String {
    let blob = serde_json::to_string(data)
        .unwrap_or_else(|_| "{}".to_string())
        .replace('<', "\\u003c");
    ARENA_HTML
        .replace("__FONT_HEX__", FONT_HEX.trim())
        .replace("__ARENA_DATA__", &blob)
}

// ============================================================================
// arena_tui.py parity (pure terminal renderer + UI state machine)
// ============================================================================

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ColorMode {
    TrueColor,
    Xterm256,
    Mono,
    Ascii,
}

impl ColorMode {
    pub fn is_colour(self) -> bool {
        matches!(self, ColorMode::TrueColor | ColorMode::Xterm256)
    }
}

#[derive(Debug, Clone, Copy)]
struct Glyphs {
    h: &'static str,
    v: &'static str,
    tl: &'static str,
    tr: &'static str,
    bl: &'static str,
    br: &'static str,
    dh: &'static str,
    dv: &'static str,
    dtl: &'static str,
    dtr: &'static str,
    dbl: &'static str,
    dbr: &'static str,
    dot: &'static str,
    more: &'static str,
    pip: &'static str,
    nopip: &'static str,
    failpip: &'static str,
    full: &'static str,
    empty: &'static str,
    cursor: &'static str,
    up: &'static str,
    down: &'static str,
    left: &'static str,
    updown: &'static str,
}

const UNICODE_GLYPHS: Glyphs = Glyphs {
    h: "─",
    v: "│",
    tl: "┌",
    tr: "┐",
    bl: "└",
    br: "┘",
    dh: "═",
    dv: "║",
    dtl: "╔",
    dtr: "╗",
    dbl: "╚",
    dbr: "╝",
    dot: "·",
    more: "▼",
    pip: "●",
    nopip: "○",
    failpip: "×",
    full: "█",
    empty: "░",
    cursor: "►",
    up: "▲",
    down: "▼",
    left: "←",
    updown: "↑↓",
};

const ASCII_GLYPHS: Glyphs = Glyphs {
    h: "-",
    v: "|",
    tl: "+",
    tr: "+",
    bl: "+",
    br: "+",
    dh: "=",
    dv: "|",
    dtl: "+",
    dtr: "+",
    dbl: "+",
    dbr: "+",
    dot: "-",
    more: "v",
    pip: "*",
    nopip: "o",
    failpip: "x",
    full: "#",
    empty: ".",
    cursor: ">",
    up: "^",
    down: "v",
    left: "<-",
    updown: "Up/Down",
};

fn glyphs(mode: ColorMode) -> &'static Glyphs {
    if mode == ColorMode::Ascii {
        &ASCII_GLYPHS
    } else {
        &UNICODE_GLYPHS
    }
}

pub fn colour_mode_from_env(env: &HashMap<String, String>, ascii_flag: bool) -> ColorMode {
    if ascii_flag {
        return ColorMode::Ascii;
    }
    if env.get("NO_COLOR").is_some_and(|v| !v.is_empty()) {
        return ColorMode::Mono;
    }
    let ct = env
        .get("COLORTERM")
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    if ct == "truecolor" || ct == "24bit" || env.get("WT_SESSION").is_some_and(|v| !v.is_empty()) {
        return ColorMode::TrueColor;
    }
    ColorMode::Xterm256
}

pub fn xterm256(rgb: [u8; 3]) -> u8 {
    let levels: [i32; 6] = [0, 95, 135, 175, 215, 255];
    let mut best = 16u8;
    let mut best_d = i32::MAX;
    for i in 16u16..256u16 {
        let c = if i < 232 {
            let n = (i - 16) as usize;
            [levels[n / 36], levels[(n / 6) % 6], levels[n % 6]]
        } else {
            let g = 8 + 10 * (i as i32 - 232);
            [g, g, g]
        };
        let d = (rgb[0] as i32 - c[0]).pow(2)
            + (rgb[1] as i32 - c[1]).pow(2)
            + (rgb[2] as i32 - c[2]).pow(2);
        if d < best_d {
            best_d = d;
            best = i as u8;
        }
    }
    best
}

fn sgr(fg: usize, bg: usize, mode: ColorMode) -> String {
    if mode == ColorMode::TrueColor {
        let f = PAL[fg];
        let b = PAL[bg];
        format!(
            "\x1b[38;2;{};{};{};48;2;{};{};{}m",
            f[0], f[1], f[2], b[0], b[1], b[2]
        )
    } else {
        format!("\x1b[38;5;{};48;5;{}m", xterm256(PAL[fg]), xterm256(PAL[bg]))
    }
}

pub fn split_long(word: &str, n: usize) -> Vec<String> {
    let mut out = Vec::new();
    let mut rem = word.to_string();
    while rem.chars().count() > n {
        let head: String = rem.chars().take(n).collect();
        let best_sep = ['/', '.', ':', '-', '_', ',', '=', '&', '?']
            .iter()
            .filter_map(|&sep| head.rfind(sep))
            .max();
        let split_chars = match best_sep {
            Some(byte_idx) => {
                let char_idx = head[..byte_idx].chars().count();
                if char_idx >= n / 2 {
                    char_idx + 1
                } else {
                    n
                }
            }
            None => n,
        };
        let left: String = rem.chars().take(split_chars).collect();
        rem = rem.chars().skip(split_chars).collect();
        out.push(left);
    }
    out.push(rem);
    out
}

pub fn wrap(text: &str, n: usize) -> Vec<String> {
    let n = n.max(1);
    let mut out = Vec::new();
    let mut line = String::new();
    for raw_word in text.split_whitespace() {
        let mut word = raw_word.to_string();
        if word.chars().count() > n {
            if !line.is_empty() {
                out.push(std::mem::take(&mut line));
            }
            let mut parts = split_long(&word, n);
            word = parts.pop().unwrap_or_default();
            out.extend(parts);
        }
        if line.is_empty() {
            line = word;
        } else if line.chars().count() + 1 + word.chars().count() <= n {
            line.push(' ');
            line.push_str(&word);
        } else {
            out.push(std::mem::take(&mut line));
            line = word;
        }
    }
    if !line.is_empty() {
        out.push(line);
    }
    if out.is_empty() {
        vec![String::new()]
    } else {
        out
    }
}

pub fn pages(text: &str, n: usize) -> Vec<(String, String)> {
    let lines = wrap(text, n);
    let mut out = Vec::new();
    let mut i = 0;
    while i < lines.len() {
        let a = lines[i].clone();
        let b = lines.get(i + 1).cloned().unwrap_or_default();
        out.push((a, b));
        i += 2;
    }
    out
}

#[derive(Debug, Clone)]
pub struct DialogBox {
    pub turn: i64,
    pub lines: (String, String),
}

pub fn build_boxes(t: &ThreadBattle, cols: usize) -> Vec<DialogBox> {
    let mut boxes = Vec::new();
    for s in &t.intro {
        for p in pages(s, cols) {
            boxes.push(DialogBox { turn: -1, lines: p });
        }
    }
    for (i, v) in t.turns.iter().enumerate() {
        for s in &v.lines {
            for p in pages(s, cols) {
                boxes.push(DialogBox {
                    turn: i as i64,
                    lines: p,
                });
            }
        }
    }
    for s in &t.outro {
        for p in pages(s, cols) {
            boxes.push(DialogBox {
                turn: t.turns.len() as i64,
                lines: p,
            });
        }
    }
    boxes
}

pub fn text_cols(width: usize) -> usize {
    width.saturating_sub(6).max(10)
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum BoxAnchor {
    Intro,
    Turn(u64),
    Outro,
}

pub fn box_key(t: &ThreadBattle, boxes: &[DialogBox], i: usize) -> (BoxAnchor, usize) {
    let tu = boxes[i].turn;
    let anchor = if tu < 0 {
        BoxAnchor::Intro
    } else if (tu as usize) >= t.turns.len() {
        BoxAnchor::Outro
    } else {
        BoxAnchor::Turn(t.turns[tu as usize].id)
    };
    let mut ord = 0usize;
    while i >= ord + 1 && boxes[i - 1 - ord].turn == tu {
        ord += 1;
    }
    (anchor, ord)
}

#[derive(Debug, Clone)]
pub struct UiState {
    pub threads: Vec<ThreadBattle>,
    pub live: bool,
    pub now: f64,
    pub mode: String, // "menu" or "battle"
    pub sel: usize,
    pub th: Option<ThreadBattle>,
    pub boxes: Vec<DialogBox>,
    pub cols: Option<usize>,
    pub bi: usize,
    pub typed: f64,
    pub done_at: Option<f64>,
    pub auto: bool,
    pub want_refresh: bool,
    pub status: String,
    pub error: String,
}

impl UiState {
    pub fn new(threads: Vec<ThreadBattle>, live: bool, now: f64) -> Self {
        let mut ui = Self {
            threads,
            live,
            now,
            mode: "menu".to_string(),
            sel: 0,
            th: None,
            boxes: Vec::new(),
            cols: None,
            bi: 0,
            typed: 0.0,
            done_at: None,
            auto: false,
            want_refresh: false,
            status: String::new(),
            error: String::new(),
        };
        if ui.threads.len() == 1 {
            ui.open(0);
        }
        ui
    }

    pub fn open(&mut self, i: usize) {
        if i < self.threads.len() {
            self.th = Some(self.threads[i].clone());
            self.sel = i;
            self.mode = "battle".to_string();
            self.boxes.clear();
            self.cols = None;
            self.go(0, false);
        }
    }

    pub fn layout(&mut self, cols: usize) {
        if self.mode != "battle" || self.cols == Some(cols) {
            return;
        }
        let Some(ref th) = self.th else {
            return;
        };
        let key = if self.boxes.is_empty() {
            (BoxAnchor::Intro, 0)
        } else {
            box_key(th, &self.boxes, self.bi)
        };
        self.boxes = build_boxes(th, cols);
        self.cols = Some(cols);
        self.bi = self.locate(&key);
        self.typed = self.typed.min(self.box_len() as f64);
    }

    pub fn locate(&self, key: &(BoxAnchor, usize)) -> usize {
        let Some(ref t) = self.th else {
            return 0;
        };
        let tu = match key.0 {
            BoxAnchor::Intro => Some(-1i64),
            BoxAnchor::Outro => Some(t.turns.len() as i64),
            BoxAnchor::Turn(id) => t.turns.iter().position(|v| v.id == id).map(|i| i as i64),
        };
        let Some(tu) = tu else {
            return self.bi.min(self.boxes.len().saturating_sub(1));
        };
        let Some(first) = self.boxes.iter().position(|b| b.turn == tu) else {
            return self.bi.min(self.boxes.len().saturating_sub(1));
        };
        let last = self
            .boxes
            .iter()
            .rposition(|b| b.turn == tu)
            .unwrap_or(first);
        (first + key.1).min(last)
    }

    pub fn box_len(&self) -> usize {
        self.boxes
            .get(self.bi)
            .map(|b| b.lines.0.chars().count() + b.lines.1.chars().count())
            .unwrap_or(0)
    }

    pub fn go(&mut self, i: usize, full: bool) {
        self.bi = if self.boxes.is_empty() {
            0
        } else {
            i.min(self.boxes.len() - 1)
        };
        self.typed = if full { self.box_len() as f64 } else { 0.0 };
        self.done_at = if full { Some(self.now) } else { None };
    }

    pub fn advance(&mut self) {
        if self.typed < self.box_len() as f64 {
            self.typed = self.box_len() as f64;
            self.done_at = Some(self.now);
        } else if self.bi + 1 < self.boxes.len() {
            self.go(self.bi + 1, false);
        }
    }

    pub fn first_box(&self, turn: i64) -> usize {
        self.boxes
            .iter()
            .position(|b| b.turn == turn)
            .unwrap_or(0)
    }

    pub fn key(&mut self, k: &str) -> Option<&'static str> {
        if matches!(k, "q" | "Q" | "ctrl-c") {
            return Some("quit");
        }
        if matches!(k, "r" | "R") {
            self.want_refresh = true;
            return None;
        }
        if self.mode == "menu" {
            match k {
                "up" => self.sel = self.sel.saturating_sub(1),
                "down" => {
                    if !self.threads.is_empty() {
                        self.sel = (self.sel + 1).min(self.threads.len() - 1);
                    }
                }
                "enter" | "space" | "right" => {
                    if !self.threads.is_empty() {
                        self.open(self.sel);
                    }
                }
                "esc" => return Some("quit"),
                _ => {}
            }
            return None;
        }
        match k {
            "enter" | "space" | "right" => self.advance(),
            "left" | "backspace" | "b" | "B" => {
                if self.bi > 0 {
                    self.go(self.bi - 1, true);
                }
            }
            "a" | "A" => self.auto = !self.auto,
            "l" | "L" | "end" => {
                if let Some(ref th) = self.th {
                    if !th.turns.is_empty() {
                        let idx = self.first_box((th.turns.len() - 1) as i64);
                        self.go(idx, false);
                    }
                }
            }
            "home" => self.go(0, false),
            "esc" => {
                self.mode = "menu".to_string();
                self.th = None;
                self.boxes.clear();
                self.cols = None;
            }
            _ => {}
        }
        None
    }

    pub fn tick(&mut self, now: f64) {
        let dt = (now - self.now).max(0.0);
        self.now = now;
        if self.mode != "battle" || self.boxes.is_empty() {
            return;
        }
        let n = self.box_len();
        if self.typed < n as f64 {
            self.typed = (self.typed + dt * TYPE_CPS).min(n as f64);
            if self.typed >= n as f64 {
                self.done_at = Some(now);
            }
        } else if self.auto
            && self.bi + 1 < self.boxes.len()
            && now - self.done_at.unwrap_or(now) > 1.0 + n as f64 * 0.025
        {
            self.go(self.bi + 1, false);
        }
    }

    pub fn shown_turn(&self) -> i64 {
        self.boxes.get(self.bi).map(|b| b.turn).unwrap_or(-1)
    }

    pub fn score(&self) -> Score {
        let Some(ref t) = self.th else {
            return Score::default();
        };
        let tu = self.shown_turn();
        if tu < 0 || t.turns.is_empty() {
            let mut s = Score::default();
            s.merged = tu >= t.turns.len() as i64 && t.state == "merged";
            return s;
        }
        if (tu as usize) >= t.turns.len() {
            let mut s = t.turns.last().expect("checked invariant").after.clone();
            s.merged = t.state == "merged";
            return s;
        }
        t.turns[tu as usize].after.clone()
    }

    pub fn speaker(&self) -> Option<&BattleTurn> {
        let t = self.th.as_ref()?;
        let tu = self.shown_turn();
        if tu < 0 || t.turns.is_empty() {
            return None;
        }
        let idx = (tu as usize).min(t.turns.len() - 1);
        t.turns.get(idx)
    }
}

#[derive(Clone)]
enum Cell {
    Char(char, usize, usize),
    Pixels(Option<usize>, Option<usize>),
}

pub struct Grid {
    w: usize,
    h: usize,
    cells: Vec<Vec<Cell>>,
}

impl Grid {
    pub fn new(w: usize, h: usize) -> Self {
        Self {
            w,
            h,
            cells: vec![vec![Cell::Char(' ', 3, 0); w]; h],
        }
    }

    fn text(&mut self, x: isize, y: isize, s: &str, fg: usize) {
        if y < 0 || (y as usize) >= self.h {
            return;
        }
        let row = &mut self.cells[y as usize];
        for (i, ch) in s.chars().enumerate() {
            let cx = x + i as isize;
            if cx >= 0 && (cx as usize) < self.w {
                row[cx as usize] = Cell::Char(ch, fg, 0);
            }
        }
    }

    fn right(&mut self, x_end: isize, y: isize, s: &str, fg: usize) {
        let len = s.chars().count() as isize;
        self.text(x_end - len, y, s, fg);
    }

    fn pixels(&mut self, x: isize, y: isize, top: Option<usize>, bottom: Option<usize>) {
        if y >= 0 && (y as usize) < self.h && x >= 0 && (x as usize) < self.w {
            self.cells[y as usize][x as usize] = Cell::Pixels(top, bottom);
        }
    }

    fn sprite(&mut self, x: isize, y: isize, rows: &[&str; 16], scale: usize) {
        let parse_px = |b: u8| -> Option<usize> {
            if b == b'.' {
                None
            } else {
                Some((b - b'0') as usize)
            }
        };
        for r in 0..(8 * scale) {
            let top = rows[(2 * r) / scale].as_bytes();
            let bot = rows[(2 * r + 1) / scale].as_bytes();
            for c in 0..(16 * scale) {
                let a = parse_px(top[c / scale]);
                let b = parse_px(bot[c / scale]);
                if a.is_some() || b.is_some() {
                    self.pixels(x + c as isize, y + r as isize, a, b);
                }
            }
        }
    }

    fn platform(&mut self, cx: isize, y: isize, half: isize) {
        for x in (cx - half)..(cx + half) {
            let edge = x == cx - half || x == cx + half - 1;
            self.pixels(x, y, if edge { None } else { Some(1) }, if edge { Some(1) } else { None });
        }
    }

    fn draw_box(&mut self, x: isize, y: isize, w: usize, h: usize, g: &Glyphs, double: bool) {
        if w < 2 || h < 2 {
            return;
        }
        let (tl, tr, bl, br, hz, vt) = if double {
            (g.dtl, g.dtr, g.dbl, g.dbr, g.dh, g.dv)
        } else {
            (g.tl, g.tr, g.bl, g.br, g.h, g.v)
        };
        let top_line = format!("{tl}{}{tr}", hz.repeat(w - 2));
        let mid_line = format!("{vt}{}{vt}", " ".repeat(w - 2));
        let bot_line = format!("{bl}{}{br}", hz.repeat(w - 2));
        self.text(x, y, &top_line, 3);
        for yy in 1..(h - 1) {
            self.text(x, y + yy as isize, &mid_line, 3);
        }
        self.text(x, y + (h - 1) as isize, &bot_line, 3);
    }

    fn emit(&self, mode: ColorMode) -> Vec<String> {
        let mut lines = Vec::with_capacity(self.h);
        for row in &self.cells {
            let mut out = String::new();
            let mut cur: Option<(usize, usize)> = None;
            for cell in row {
                let (ch, fg, bg) = match *cell {
                    Cell::Char(c, fg, bg) => (c, fg, bg),
                    Cell::Pixels(top, bot) => {
                        let t = top.unwrap_or(0);
                        let u = bot.unwrap_or(0);
                        if mode.is_colour() {
                            if t != u {
                                ('▀', t, u)
                            } else {
                                (' ', 3, t)
                            }
                        } else {
                            (shade(t, u, mode), 3, 0)
                        }
                    }
                };
                if mode.is_colour() && cur != Some((fg, bg)) {
                    out.push_str(&sgr(fg, bg, mode));
                    cur = Some((fg, bg));
                }
                out.push(ch);
            }
            if mode.is_colour() {
                out.push_str("\x1b[0m");
            }
            lines.push(out);
        }
        lines
    }
}

fn shade(t: usize, b: usize, mode: ColorMode) -> char {
    if mode == ColorMode::Ascii {
        if t >= 2 && b >= 2 {
            '#'
        } else if t >= 2 {
            '"'
        } else if b >= 2 {
            '_'
        } else if t > 0 || b > 0 {
            ':'
        } else {
            ' '
        }
    } else if t >= 2 && b >= 2 {
        if t == 3 && b == 3 { '█' } else { '▓' }
    } else if t >= 2 {
        '▀'
    } else if b >= 2 {
        '▄'
    } else if t > 0 || b > 0 {
        '░'
    } else {
        ' '
    }
}

fn cut(s: &str, n: usize) -> String {
    if s.chars().count() <= n {
        s.to_string()
    } else if n == 0 {
        String::new()
    } else {
        let mut pref: String = s.chars().take(n - 1).collect();
        pref.push('.');
        pref
    }
}

fn dialog_rows(height: usize) -> (usize, (usize, usize)) {
    if height < 26 {
        (4, (1, 2))
    } else if height < 32 {
        (5, (1, 3))
    } else {
        (7, (2, 4))
    }
}

fn draw_scene(
    grid: &mut Grid,
    g: &Glyphs,
    t: &ThreadBattle,
    score: &Score,
    v: Option<&BattleTurn>,
    final_turn: bool,
    scene: usize,
) {
    let w = grid.w;
    let scale = if w >= 110 && scene >= 32 { 2 } else { 1 };
    let sh = 8 * scale;
    let sw = 16 * scale;
    let plat = if scene >= 2 * sh + 2 { 1 } else { 0 };
    let pad = (scene.saturating_sub(2 * sh + 2 * plat)) / 3;
    let top_y = pad;
    let bot_y = scene.saturating_sub(pad + plat + sh);

    let ox = w.saturating_sub(sw + (w / 12).max(2));
    if plat > 0 {
        grid.platform((ox + sw / 2) as isize, (top_y + sh) as isize, (sw / 2 + 2) as isize);
    }
    let thread_sprite = if t.kind == "pr" {
        sprite_rows("pr")
    } else {
        sprite_rows("issue")
    };
    grid.sprite(ox as isize, top_y as isize, thread_sprite, scale);
    let bw = 34usize.min(ox.saturating_sub(6));
    let y = top_y + (sh.saturating_sub(4)) / 2;
    grid.text(2, y as isize, &cut(&fold(&t.label).to_ascii_uppercase(), bw), 3);

    let state = if score.merged || (final_turn && t.state != "open") {
        Some(if score.merged {
            "MERGED".to_string()
        } else {
            t.state.to_ascii_uppercase()
        })
    } else {
        None
    };
    if let Some(ref st) = state {
        if t.kind == "pr" {
            grid.right((2 + bw) as isize, y as isize, st, 2);
        }
    }

    let bar_w = bw.saturating_sub(6);
    let fill = if score.peak > 0 {
        ((bar_w * score.open) as f64 / score.peak as f64).round() as usize
    } else {
        0
    }
    .min(bar_w);
    grid.text(2, (y + 1) as isize, "OPEN ", 3);
    grid.text(7, (y + 1) as isize, &g.full.repeat(fill), 3);
    grid.text((7 + fill) as isize, (y + 1) as isize, &g.empty.repeat(bar_w - fill), 2);
    grid.text(2, (y + 2) as isize, &format!("{}/{}", score.open, score.peak), 2);

    if t.kind == "pr" {
        let pips: String = score
            .votes
            .iter()
            .map(|v| match v.as_deref() {
                Some("PASS") => g.pip,
                Some("FAIL") => g.failpip,
                _ => g.nopip,
            })
            .collect();
        grid.right((2 + bw) as isize, (y + 2) as isize, &format!("VOTE {pips}"), 2);
    } else if let Some(ref st) = state {
        grid.right((2 + bw) as isize, (y + 2) as isize, st, 2);
    }
    grid.text(0, (y + 1) as isize, g.v, 3);
    grid.text(0, (y + 2) as isize, g.v, 3);
    grid.text(0, (y + 3) as isize, &format!("{}{}", g.bl, g.h.repeat(bw + 1)), 3);

    let px = (w / 12).max(2);
    if plat > 0 {
        grid.platform((px + sw / 2) as isize, (bot_y + sh) as isize, (sw / 2 + 2) as isize);
    }
    if let Some(turn) = v {
        grid.sprite(px as isize, bot_y as isize, sprite_rows(&turn.kind), scale);
        let pw = 34usize.min(w.saturating_sub(px + sw + 6));
        let x2 = w.saturating_sub(pw + 2);
        let mut info_rows: Vec<(String, usize)> = vec![(fold(&turn.name), 3)];
        let second = turn
            .lens
            .as_deref()
            .or(turn.agent.as_deref())
            .unwrap_or("");
        if !second.is_empty() {
            info_rows.push((fold(second), 2));
        }
        if let Some(ref m) = turn.model {
            let short = m.rsplit('/').next().unwrap_or(m);
            if !short.is_empty() {
                info_rows.push((fold(short), 2));
            }
        }
        let head = if tpats().sha.is_match(&turn.head) {
            let short: String = turn.head.chars().take(7).collect();
            format!("@{short}")
        } else {
            fold(&turn.head)
        };
        let bottom = (bot_y + sh - 1) as isize;
        grid.text((x2 + pw) as isize, bottom, g.br, 3);
        grid.text(x2 as isize - 1, bottom, &g.h.repeat(pw + 1), 3);
        grid.text(x2 as isize, bottom - 1, &cut(&head, pw.saturating_sub(7)), 2);
        let hhmm: String = if turn.time.chars().count() >= 16 {
            turn.time.chars().skip(11).take(5).collect()
        } else {
            String::new()
        };
        grid.right((x2 + pw - 1) as isize, bottom - 1, &hhmm, 2);
        grid.text((x2 + pw) as isize, bottom - 1, g.v, 3);
        for (k, (s, c)) in info_rows.iter().rev().enumerate() {
            let yy = bottom - 2 - k as isize;
            grid.text(x2 as isize, yy, &cut(s, pw.saturating_sub(1)), *c);
            grid.text((x2 + pw) as isize, yy, g.v, 3);
        }
    }
}

pub fn turn_frame(t: &ThreadBattle, i: usize, width: usize, mode: ColorMode) -> Vec<String> {
    let width = width.max(MIN_W);
    let v = &t.turns[i];
    let g = glyphs(mode);
    let cols = text_cols(width);
    let text: Vec<String> = v
        .lines
        .iter()
        .flat_map(|line| wrap(line, cols))
        .collect();
    let mut grid = Grid::new(width, FRAME_SCENE + text.len() + 2);
    draw_scene(
        &mut grid,
        g,
        t,
        &v.after,
        Some(v),
        i + 1 == t.turns.len(),
        FRAME_SCENE,
    );
    let y = FRAME_SCENE as isize;
    grid.draw_box(0, y, width, text.len() + 2, g, true);
    let left = format!("TURN {}/{}", i + 1, t.turns.len());
    grid.text(2, y, &format!(" {left} "), 3);
    let where_str = format!("{} {} #{}", fold(&t.label), g.dot, v.id);
    let room = width.saturating_sub(left.len() + 10);
    grid.right((width - 2) as isize, y, &format!(" {} ", cut(&where_str, room)), 2);
    for (k, row) in text.iter().enumerate() {
        grid.text(2, y + 1 + k as isize, row, 3);
    }
    grid.emit(mode)
}

pub fn frames(
    threads: &[ThreadBattle],
    since: u64,
    last: Option<usize>,
    width: usize,
    mode: ColorMode,
) -> Vec<String> {
    let effective_last = if since == 0 && last.is_none() {
        Some(FRAMES_LAST)
    } else {
        last
    };
    let g = glyphs(mode);
    let mut out = Vec::new();
    let mut newest = since;
    let mut shown = 0usize;

    for t in threads {
        let mut picked: Vec<usize> = t
            .turns
            .iter()
            .enumerate()
            .filter(|(_, v)| v.id > since)
            .map(|(i, _)| i)
            .collect();
        if let Some(n) = effective_last {
            if n == 0 {
                picked.clear();
            } else if picked.len() > n {
                picked = picked[picked.len() - n..].to_vec();
            }
        }
        for v in &t.turns {
            newest = newest.max(v.id);
        }
        if picked.is_empty() {
            continue;
        }
        let header = format!(
            "{} {} {} {} {}",
            t.label,
            g.dot,
            t.state,
            g.dot,
            fold(&t.title)
        );
        out.push(cut(&header, width));
        out.push(fold(&t.url).chars().take(width).collect());
        for i in picked {
            out.extend(turn_frame(t, i, width, mode));
            out.push(String::new());
            shown += 1;
        }
    }
    if shown == 0 {
        out.push(if since > 0 {
            format!("arena: no bot turns since {since}")
        } else {
            "arena: no bot turns yet".to_string()
        });
    }
    out.push(if newest > 0 {
        format!("arena: newest comment {newest} (next: --since {newest})")
    } else {
        "arena: no comments yet".to_string()
    });
    out
}

pub fn frame(ui: &UiState, width: usize, height: usize, mode: ColorMode) -> Vec<String> {
    if width < MIN_W || height < MIN_H {
        let msg = cut(
            &format!("make the window larger (at least {MIN_W}x{MIN_H}, now {width}x{height})"),
            width,
        );
        let mut out = vec![format!("{msg:<width$}")];
        for _ in 1..height {
            out.push(" ".repeat(width));
        }
        return out;
    }
    let mut grid = Grid::new(width, height);
    let g = glyphs(mode);
    let (dlg_h, (r1, r2)) = dialog_rows(height);
    if ui.mode == "menu" {
        grid.draw_box(0, 0, width, 3, g, true);
        grid.text(2, 1, "CONVERSATIONS", 3);
        grid.right((width - 2) as isize, 1, &ui.threads.len().to_string(), 2);
        let list_h = height.saturating_sub(dlg_h + 3);
        grid.draw_box(0, 3, width, list_h, g, true);
        let per = if list_h >= 14 { 3 } else { 2 };
        let rows = ((list_h.saturating_sub(2)) / per).max(1);
        let top = ui.sel.saturating_add(1).saturating_sub(rows);
        for (k, t) in ui.threads.iter().skip(top).take(rows).enumerate() {
            let idx = top + k;
            let y = (4 + k * per) as isize;
            if idx == ui.sel {
                grid.text(2, y, g.cursor, 3);
            }
            let lbl = fold(&t.label).to_ascii_uppercase();
            grid.text(4, y, &lbl, 3);
            let turn_word = if t.turns.len() == 1 { "TURN" } else { "TURNS" };
            grid.text(
                (4 + lbl.len() + 2) as isize,
                y,
                &format!("{} {turn_word}", t.turns.len()),
                2,
            );
            grid.right((width - 3) as isize, y, &t.state.to_ascii_uppercase(), 3);
            grid.text(4, y + 1, &cut(&fold(&t.title), width.saturating_sub(8)), 2);
        }
        if top > 0 {
            grid.text((width - 5) as isize, (3 + list_h - 2) as isize, g.up, 3);
        }
        if top + rows < ui.threads.len() {
            grid.text((width - 3) as isize, (3 + list_h - 2) as isize, g.down, 3);
        }
        let y = (height - dlg_h) as isize;
        grid.draw_box(0, y, width, dlg_h, g, true);
        let prompt = if ui.threads.is_empty() {
            "No conversations yet."
        } else {
            "Which conversation?"
        };
        grid.text(2, y + r1 as isize, prompt, 3);
        let hint = format!("{} pick {} Enter watch {} q quit", g.updown, g.dot, g.dot);
        grid.text(2, y + dlg_h as isize - 1, &format!(" {} ", cut(&hint, width - 6)), 2);
    } else if let Some(ref t) = ui.th {
        let sc = ui.score();
        let sp = ui.speaker();
        draw_scene(
            &mut grid,
            g,
            t,
            &sc,
            sp,
            ui.shown_turn() >= t.turns.len() as i64,
            height - dlg_h,
        );
        let y = (height - dlg_h) as isize;
        grid.draw_box(0, y, width, dlg_h, g, true);
        let n_turns = t.turns.len();
        let cur_turn = (ui.shown_turn() + 1).clamp(0, n_turns as i64);
        let left = format!("TURN {cur_turn}/{n_turns}");
        grid.text(2, y, &format!(" {left} "), 3);
        if let Some(box_item) = ui.boxes.get(ui.bi) {
            let n = ui.typed as usize;
            let a = &box_item.lines.0;
            let b = &box_item.lines.1;
            let a_cut: String = a.chars().take(n).collect();
            let b_cut: String = b
                .chars()
                .take(n.saturating_sub(a.chars().count()))
                .collect();
            grid.text(2, y + r1 as isize, &a_cut, 3);
            grid.text(2, y + r2 as isize, &b_cut, 3);
            let more = n >= a.chars().count() + b.chars().count()
                && ui.bi + 1 < ui.boxes.len();
            if more {
                grid.text((width - 3) as isize, y + r2 as isize, g.more, 3);
            }
        }
        let hint = format!(
            "Enter next {} {} back {} A auto {} L latest {} Esc threads {} q quit",
            g.dot, g.left, g.dot, g.dot, g.dot, g.dot
        );
        let bottom = if !ui.error.is_empty() {
            (&ui.error, 3)
        } else {
            (&hint, 2)
        };
        grid.text(
            2,
            y + dlg_h as isize - 1,
            &format!(" {} ", cut(bottom.0, width - 6)),
            bottom.1,
        );
    }
    grid.emit(mode)
}

pub fn parse_posix_keys(data: &str) -> Vec<String> {
    let mut keys = Vec::new();
    let bytes = data.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == 0x1b && i + 1 < bytes.len() && (bytes[i + 1] == b'[' || bytes[i + 1] == b'O') {
            let mut j = i + 2;
            while j < bytes.len() && !bytes[j].is_ascii_alphabetic() && bytes[j] != b'~' {
                j += 1;
            }
            let end = (j + 1).min(bytes.len());
            let seq = &data[i + 1..end];
            let name = match seq {
                "[A" | "OA" => "up",
                "[B" | "OB" => "down",
                "[C" | "OC" => "right",
                "[D" | "OD" => "left",
                "[H" | "OH" | "[1~" | "[7~" => "home",
                "[F" | "OF" | "[4~" | "[8~" => "end",
                _ => "unknown",
            };
            keys.push(name.to_string());
            i = end;
            continue;
        }
        let ch = data[i..].chars().next().expect("checked invariant");
        let name = match ch {
            '\r' | '\n' => "enter".to_string(),
            ' ' => "space".to_string(),
            '\x7f' | '\x08' => "backspace".to_string(),
            '\x03' => "ctrl-c".to_string(),
            '\x1b' => "esc".to_string(),
            other => other.to_string(),
        };
        keys.push(name);
        i += ch.len_utf8();
    }
    keys
}

pub fn parse_windows_keys(chars: &[char]) -> Vec<String> {
    let mut keys = Vec::new();
    let mut i = 0;
    while i < chars.len() {
        let ch = chars[i];
        if (ch == '\x00' || ch == '\u{00e0}') && i + 1 < chars.len() {
            let name = match chars[i + 1] {
                'H' => "up",
                'P' => "down",
                'K' => "left",
                'M' => "right",
                'G' => "home",
                'O' => "end",
                _ => "unknown",
            };
            keys.push(name.to_string());
            i += 2;
            continue;
        }
        let name = match ch {
            '\r' | '\n' => "enter".to_string(),
            ' ' => "space".to_string(),
            '\x7f' | '\x08' => "backspace".to_string(),
            '\x03' => "ctrl-c".to_string(),
            '\x1b' => "esc".to_string(),
            other => other.to_string(),
        };
        keys.push(name);
        i += 1;
    }
    keys
}

// ============================================================================
// GitHub fetching & live HTTP server
// ============================================================================

fn thread_meta_from_issue(repo: &str, issue: &Value) -> ThreadMeta {
    let pull = issue.get("pull_request");
    let merged = pull
        .and_then(|p| p.get("merged_at"))
        .is_some_and(|v| !v.is_null());
    ThreadMeta {
        url: issue
            .get("html_url")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string(),
        repo: repo.to_string(),
        number: issue.get("number").and_then(Value::as_u64).unwrap_or(0),
        kind: if pull.is_some() { "pr" } else { "issue" }.to_string(),
        title: issue
            .get("title")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string(),
        state: if merged {
            "merged".to_string()
        } else {
            issue
                .get("state")
                .and_then(Value::as_str)
                .unwrap_or("open")
                .to_string()
        },
    }
}

fn load_voices_from_gh(repo: &str, number: u64, limit: Option<usize>) -> Result<Vec<Voice>, String> {
    let raw = gh_json(&format!("repos/{repo}/issues/{number}/comments"), true)?;
    let arr = raw.as_array().cloned().unwrap_or_default();
    Ok(arr.iter().filter_map(|c| voice(c, limit)).collect())
}

fn gather_threads(
    urls: &[String],
    repo: Option<&str>,
    limit: usize,
) -> (Vec<ThreadBattle>, Vec<String>) {
    let mut errors = Vec::new();
    let mut jobs: Vec<(String, Value)> = Vec::new();

    if let Some(r) = repo {
        match gh_json(
            &format!("repos/{r}/issues?state=all&sort=updated&direction=desc&per_page={limit}"),
            false,
        ) {
            Ok(Value::Array(list)) => {
                for issue in list {
                    if issue.get("comments").and_then(Value::as_u64).unwrap_or(0) > 0 {
                        jobs.push((r.to_string(), issue));
                    }
                }
            }
            Ok(_) => {}
            Err(e) => {
                errors.push(e);
                return (Vec::new(), errors);
            }
        }
    } else {
        for url in urls {
            if let Some((r, num, _)) = parse_url(url) {
                match gh_json(&format!("repos/{r}/issues/{num}"), false) {
                    Ok(issue) => jobs.push((r, issue)),
                    Err(e) => errors.push(format!("{url}: {e}")),
                }
            }
        }
    }

    let mut threads = Vec::new();
    for (r, issue) in jobs {
        let num = issue.get("number").and_then(Value::as_u64).unwrap_or(0);
        match load_voices_from_gh(&r, num, None) {
            Ok(found) => {
                if !found.is_empty() || repo.is_none() {
                    threads.push(battle(thread_meta_from_issue(&r, &issue), &found));
                }
            }
            Err(e) => {
                let u = issue.get("html_url").and_then(Value::as_str).unwrap_or("");
                errors.push(format!("{u}: {e}"));
            }
        }
    }
    (threads, errors)
}

pub fn build_arena_payload(threads: &[ThreadBattle], errors: &[String], live: bool) -> Value {
    json!({
        "generated": dmb_core::time::now_iso8601(),
        "live": live,
        "threads": threads,
        "errors": errors,
        "sprites": all_sprites_json(),
    })
}

#[derive(Clone)]
struct ArenaRefreshConfig {
    urls: Vec<String>,
    repo: Option<String>,
    limit: usize,
}

#[derive(Clone)]
struct ArenaServerState {
    port: u16,
    data: Arc<tokio::sync::RwLock<Value>>,
    refresh: Option<ArenaRefreshConfig>,
}

fn host_allowed(headers: &HeaderMap, port: u16) -> bool {
    let host = headers
        .get("host")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("");
    host == format!("127.0.0.1:{port}") || host == format!("localhost:{port}")
}

async fn arena_index(State(st): State<ArenaServerState>, headers: HeaderMap) -> impl IntoResponse {
    if !host_allowed(&headers, st.port) {
        return (StatusCode::FORBIDDEN, "forbidden").into_response();
    }
    let snapshot = st.data.read().await.clone();
    let body = render_arena_html(&snapshot);
    (
        StatusCode::OK,
        [
            ("content-type", "text/html; charset=utf-8"),
            ("cache-control", "no-store"),
        ],
        body,
    )
        .into_response()
}

async fn arena_api(State(st): State<ArenaServerState>, headers: HeaderMap) -> impl IntoResponse {
    if !host_allowed(&headers, st.port) {
        return (StatusCode::FORBIDDEN, "forbidden").into_response();
    }
    let payload = if let Some(cfg) = st.refresh.clone() {
        match tokio::task::spawn_blocking(move || {
            let (threads, errors) = gather_threads(&cfg.urls, cfg.repo.as_deref(), cfg.limit);
            build_arena_payload(&threads, &errors, true)
        })
        .await
        {
            Ok(fresh) => {
                *st.data.write().await = fresh.clone();
                fresh
            }
            Err(_) => st.data.read().await.clone(),
        }
    } else {
        st.data.read().await.clone()
    };
    let body = serde_json::to_string(&payload).unwrap_or_else(|_| "{}".to_string());
    (
        StatusCode::OK,
        [
            ("content-type", "application/json"),
            ("cache-control", "no-store"),
        ],
        body,
    )
        .into_response()
}

pub fn arena_router(port: u16, data: Value) -> Router {
    let state = ArenaServerState {
        port,
        data: Arc::new(tokio::sync::RwLock::new(data)),
        refresh: None,
    };
    Router::new()
        .route("/", get(arena_index))
        .route("/index.html", get(arena_index))
        .route("/api/threads", get(arena_api))
        .with_state(state)
}

fn arena_router_live(port: u16, data: Value, refresh: ArenaRefreshConfig) -> Router {
    let state = ArenaServerState {
        port,
        data: Arc::new(tokio::sync::RwLock::new(data)),
        refresh: Some(refresh),
    };
    Router::new()
        .route("/", get(arena_index))
        .route("/index.html", get(arena_index))
        .route("/api/threads", get(arena_api))
        .with_state(state)
}
// ============================================================================
// CLI entrypoints: show-thread, pr-thread, arena-tui
// ============================================================================

pub fn run_show_thread(args: &[String]) -> ExitCode {
    if args.is_empty() || matches!(args[0].as_str(), "-h" | "--help" | "help") {
        println!(
            "Usage: dmb show-thread <pr-or-issue-url> [--full] [--since <comment-id>] [--json]"
        );
        return ExitCode::SUCCESS;
    }
    let mut url: Option<String> = None;
    let mut full = false;
    let mut since: u64 = 0;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--full" => {
                full = true;
                i += 1;
            }
            "--since" if i + 1 < args.len() => {
                since = args[i + 1].parse().unwrap_or(0);
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            s if !s.starts_with('-') && url.is_none() => {
                url = Some(s.to_string());
                i += 1;
            }
            other => {
                eprintln!("show-thread: unknown argument {other:?}");
                return ExitCode::from(2);
            }
        }
    }
    let Some(u) = url else {
        eprintln!("show-thread: give a GitHub PR or issue URL");
        return ExitCode::from(2);
    };
    let Some((repo, num, _)) = parse_url(&u) else {
        eprintln!(
            "show-thread: give a GitHub PR or issue URL, e.g. https://github.com/owner/repo/pull/12"
        );
        return ExitCode::from(2);
    };
    let found = match load_voices_from_gh(&repo, num, Some(140)) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("show-thread: {e}");
            return ExitCode::FAILURE;
        }
    };
    let shown: Vec<Voice> = found.into_iter().filter(|v| v.id > since).collect();
    if as_json {
        println!("{}", dmb_core::json::to_pretty(&shown));
        return ExitCode::SUCCESS;
    }
    if shown.is_empty() {
        println!(
            "show-thread: no bot or PR-Agent comments{}",
            if since > 0 { " since that id" } else { "" }
        );
        return ExitCode::SUCCESS;
    }
    for line in digest(&shown, full) {
        println!("{line}");
    }
    ExitCode::SUCCESS
}

pub fn run_pr_thread(args: &[String], default_frames: bool) -> ExitCode {
    if args.is_empty() || matches!(args[0].as_str(), "-h" | "--help" | "help") {
        println!(
            "Usage: dmb pr-thread [<thread-url> ...] [--pr N] [--repo owner/repo] [--format text|frames|json|html] [--frames] [--full] [--since ID] [--last N] [--width 80] [--color|--ascii] [--out FILE] [--serve] [--port 8765] [--limit 30]"
        );
        return ExitCode::SUCCESS;
    }

    let mut urls: Vec<String> = Vec::new();
    let mut pr_num: Option<u64> = None;
    let mut repo: Option<String> = None;
    let mut format = if default_frames {
        "frames".to_string()
    } else {
        "text".to_string()
    };
    let mut full = false;
    let mut since: u64 = 0;
    let mut last: Option<usize> = None;
    let mut width: usize = 80;
    let mut color = false;
    let mut ascii = false;
    let mut out_file: Option<String> = None;
    let mut serve = false;
    let mut port: u16 = 8765;
    let mut limit: usize = 30;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--pr" if i + 1 < args.len() => {
                pr_num = args[i + 1].trim_start_matches('#').parse().ok();
                i += 2;
            }
            "--repo" if i + 1 < args.len() => {
                repo = Some(args[i + 1].clone());
                i += 2;
            }
            "--format" if i + 1 < args.len() => {
                format = args[i + 1].to_ascii_lowercase();
                i += 2;
            }
            "--frames" => {
                format = "frames".to_string();
                i += 1;
            }
            "--full" => {
                full = true;
                i += 1;
            }
            "--since" if i + 1 < args.len() => {
                since = args[i + 1].parse().unwrap_or(0);
                i += 2;
            }
            "--last" if i + 1 < args.len() => {
                match args[i + 1].parse::<usize>() {
                    Ok(n) if n >= 1 => last = Some(n),
                    _ => {
                        eprintln!("pr-thread: --last must be >= 1");
                        return ExitCode::from(2);
                    }
                }
                i += 2;
            }
            "--width" if i + 1 < args.len() => {
                width = args[i + 1].parse().unwrap_or(80);
                i += 2;
            }
            "--color" => {
                color = true;
                i += 1;
            }
            "--ascii" => {
                ascii = true;
                i += 1;
            }
            "--out" if i + 1 < args.len() => {
                out_file = Some(args[i + 1].clone());
                i += 2;
            }
            "--serve" => {
                serve = true;
                i += 1;
            }
            "--port" if i + 1 < args.len() => {
                port = args[i + 1].parse().unwrap_or(8765);
                i += 2;
            }
            "--limit" if i + 1 < args.len() => {
                limit = args[i + 1].parse().unwrap_or(30).clamp(1, 100);
                i += 2;
            }
            "--json" => {
                format = "json".to_string();
                i += 1;
            }
            s if !s.starts_with('-') => {
                urls.push(s.to_string());
                i += 1;
            }
            other => {
                eprintln!("pr-thread: unknown argument {other:?}");
                return ExitCode::from(2);
            }
        }
    }

    if !matches!(format.as_str(), "text" | "frames" | "json" | "html") {
        eprintln!("pr-thread: --format must be one of text, frames, json, html (got {format:?})");
        return ExitCode::from(2);
    }
    if color && ascii {
        eprintln!("pr-thread: --color or --ascii, not both");
        return ExitCode::from(2);
    }
    if width < MIN_W {
        eprintln!("pr-thread: --width is at least {MIN_W}");
        return ExitCode::from(2);
    }
    if let (Some(n), Some(ref r)) = (pr_num, &repo) {
        urls.push(format!("https://github.com/{r}/pull/{n}"));
        repo = None;
    }

    if urls.is_empty() && repo.is_none() {
        eprintln!("pr-thread: give thread URLs, --pr N --repo owner/name, or --repo owner/name");
        return ExitCode::from(2);
    }
    if let Some(ref r) = repo {
        if !tpats().repo_re.is_match(r) {
            eprintln!("pr-thread: --repo takes owner/repo");
            return ExitCode::from(2);
        }
    }
    for u in &urls {
        if parse_url(u).is_none() {
            eprintln!("pr-thread: not a GitHub PR or issue URL: {u}");
            return ExitCode::from(2);
        }
    }

    let (threads, errors) = gather_threads(&urls, repo.as_deref(), limit);
    for err in &errors {
        eprintln!("arena: {err}");
    }

    let data = build_arena_payload(&threads, &errors, false);

    if let Some(ref out_p) = out_file {
        let html = render_arena_html(&data);
        if let Err(e) = atomic_write_text(Path::new(out_p), &html) {
            eprintln!("arena: failed writing {out_p}: {e}");
            return ExitCode::FAILURE;
        }
        println!("arena: wrote {out_p} ({} thread(s))", threads.len());
        if !serve {
            return if !errors.is_empty() && threads.is_empty() {
                ExitCode::FAILURE
            } else {
                ExitCode::SUCCESS
            };
        }
    }

    if serve {
        let rt = match tokio::runtime::Builder::new_multi_thread()
            .worker_threads(2)
            .enable_all()
            .build()
        {
            Ok(r) => r,
            Err(e) => {
                eprintln!("arena: runtime init failed: {e}");
                return ExitCode::FAILURE;
            }
        };
        let live_data = build_arena_payload(&threads, &errors, true);
        let app = arena_router_live(
            port,
            live_data,
            ArenaRefreshConfig {
                urls: urls.clone(),
                repo: repo.clone(),
                limit,
            },
        );
        let addr = format!("127.0.0.1:{port}");
        return rt.block_on(async move {
            let listener = match tokio::net::TcpListener::bind(&addr).await {
                Ok(l) => l,
                Err(e) => {
                    eprintln!("arena: cannot listen on {addr}: {e}");
                    return ExitCode::FAILURE;
                }
            };
            println!("arena: serving http://{addr}/ (Ctrl+C stops)");
            let _ = axum::serve(listener, app)
                .with_graceful_shutdown(async {
                    let _ = tokio::signal::ctrl_c().await;
                })
                .await;
            ExitCode::SUCCESS
        });
    }

    match format.as_str() {
        "json" => {
            println!("{}", dmb_core::json::to_pretty(&data));
            if !errors.is_empty() && threads.is_empty() {
                return ExitCode::FAILURE;
            }
        }
        "html" => {
            print!("{}", render_arena_html(&data));
            if !errors.is_empty() && threads.is_empty() {
                return ExitCode::FAILURE;
            }
        }
        "frames" => {
            if !errors.is_empty() && threads.is_empty() {
                eprintln!("arena: could not load any thread");
                return ExitCode::FAILURE;
            }
            let mode = if ascii {
                ColorMode::Ascii
            } else if color {
                let env: HashMap<String, String> = std::env::vars()
                    .filter(|(k, _)| k != "NO_COLOR")
                    .collect();
                colour_mode_from_env(&env, false)
            } else {
                ColorMode::Mono
            };
            let mut out = frames(&threads, since, last, width, mode);
            if !errors.is_empty() {
                if let Some(slot) = out.last_mut() {
                    *slot = format!(
                        "arena: {} thread(s) failed to load; run again with the same --since",
                        errors.len()
                    );
                }
            }
            println!("{}", out.join("\n"));
            if !errors.is_empty() {
                return ExitCode::FAILURE;
            }
        }
        _ => {
            if !errors.is_empty() && threads.is_empty() {
                eprintln!("pr-thread: could not load any thread");
                return ExitCode::FAILURE;
            }
            for t in &threads {
                println!(
                    "{}\n{}",
                    printable(&format!("{} · {} · {}", t.label, t.state, t.title)),
                    t.url
                );
                let mut voices_view: Vec<Voice> = t
                    .turns
                    .iter()
                    .filter(|turn| turn.id > since)
                    .map(|turn| Voice {
                        id: turn.id,
                        html_url: turn.html_url.clone(),
                        time: turn.time.clone(),
                        role: turn.role.clone(),
                        voice: turn.voice.clone(),
                        kind: turn.kind.clone(),
                        number: turn.number,
                        lens: turn.lens.clone(),
                        agent: turn.agent.clone(),
                        model: turn.model.clone(),
                        head: turn.head.clone(),
                        gist: turn.gist.clone(),
                        findings: BTreeMap::new(),
                        body: if turn.body.is_empty() {
                            turn.gist.join("\n")
                        } else {
                            turn.body.clone()
                        },
                    })
                    .collect();
                if let Some(n) = last {
                    if voices_view.len() > n {
                        let start = voices_view.len() - n;
                        voices_view.drain(..start);
                    }
                }
                for line in digest(&voices_view, full) {
                    println!("{line}");
                }
                println!();
            }
        }
    }

    ExitCode::SUCCESS
}

#[cfg(test)]
mod tests {
    use super::*;

    fn mk_comment(body: &str, id: u64) -> Value {
        json!({
            "id": id,
            "html_url": format!("https://github.com/o/r/pull/1#issuecomment-{id}"),
            "created_at": "2026-11-11T21:56:00Z",
            "body": body,
            "user": {"login": "o", "type": "User"},
            "author_association": "OWNER"
        })
    }

    fn fenced(v: Value) -> String {
        format!("```json\n{}\n```", serde_json::to_string(&v).unwrap())
    }

    #[test]
    fn test_parse_url_and_signatures() {
        assert_eq!(
            parse_url("https://github.com/o/r/pull/12/files"),
            Some(("o/r".into(), 12, "pr".into()))
        );
        assert_eq!(
            parse_url("https://github.com/o/r.js/issues/7#issuecomment-9"),
            Some(("o/r.js".into(), 7, "issue".into()))
        );
        assert!(parse_url("https://example.com/o/r/pull/1").is_none());

        let sig = parse_signature("**deepmodebot reviewer · UI/UX** · head `e840ec3e`").unwrap();
        assert_eq!(sig.role, "reviewer");
        assert_eq!(sig.lens.as_deref(), Some("UI/UX"));
        assert_eq!(sig.head, "e840ec3e");

        let ver = parse_signature("**deepmodebot verifier 2 · edges** · head `0330d961`").unwrap();
        assert_eq!(ver.kind, "verifier");
        assert_eq!(ver.number, Some(2));
        assert_eq!(ver.lens.as_deref(), Some("edges"));

        let trunk = parse_signature("**deepmodebot trunk check · claude** · head `1234567`").unwrap();
        assert_eq!(trunk.kind, "verifier");
        assert_eq!(trunk.number, None);
        assert_eq!(trunk.agent.as_deref(), Some("claude"));

        assert!(parse_signature("**deepmodebot reviewers** · head `abc1234`").is_none());
    }

    #[test]
    fn test_prose_answers_and_clean_entities() {
        let body = "**deepmodebot author** · head `ed506edb`\n\nAnswers to round 1:\n\n\
1. **P1 clipped text: fixed.** Show more toggles.\n\
| security P2: install source | **fixed**: the URL comes from the identity. |\n\
| build P2: shared checkout | **fixed in `47d46cf1`**. Only fresh installs get the fork. |\n\
The one new P2 is **dismissed**: it is intended. Done.\n";
        assert_eq!(
            gist(body, "author", Some(140), None),
            vec![
                "Answers to round 1:",
                "fixed P1 clipped text — Show more toggles.",
                "fixed security P2: install source — the URL comes from the identity.",
                "fixed build P2: shared checkout — Only fresh installs get the fork.",
                "dismissed — The one new P2 is dismissed: it is intended.",
            ]
        );
    }

    #[test]
    fn test_battle_scoring_re_reports_and_frames_rendering() {
        let f = |id: &str, sev: &str, claim: &str| {
            json!({"id": id, "severity": sev, "file": "a.rs", "line": 1, "claim": claim})
        };
        let found = vec![
            voice(
                &mk_comment(
                    &format!(
                        "**deepmodebot reviewer · security** · head `aaaaaaa`\n\n{}",
                        fenced(json!({"findings": [f("F1", "P1", "Windows encoding crash"), f("F2", "P2", "Empty pane after reload")]}))
                    ),
                    1,
                ),
                None,
            )
            .unwrap(),
            voice(
                &mk_comment(
                    "**deepmodebot author** · head `bbbbbbb`\n\nAnswers:\n\n1. **Empty pane: fixed.** Reload keeps it.",
                    2,
                ),
                None,
            )
            .unwrap(),
            voice(
                &mk_comment(
                    &format!(
                        "**deepmodebot verifier 1 · omp** · head `bbbbbbb`\n\n{}",
                        fenced(json!({"vote": "PASS", "evidence": "ok"}))
                    ),
                    3,
                ),
                None,
            )
            .unwrap(),
            voice(
                &mk_comment(
                    &format!(
                        "**deepmodebot author** · head `ccccccc`\n\n{}",
                        fenced(json!({"responses": [{"id": "F1", "action": "fixed", "reason": "utf-8"}]}))
                    ),
                    4,
                ),
                None,
            )
            .unwrap(),
            voice(
                &mk_comment(
                    "**deepmodebot coordinator · bot.py** · head `ccccccc`\n\nMerged `ccccccc` (squash). Panel 3/3.",
                    5,
                ),
                None,
            )
            .unwrap(),
        ];

        let meta = ThreadMeta {
            url: "https://github.com/o/r/pull/9".into(),
            repo: "o/r".into(),
            number: 9,
            kind: "pr".into(),
            title: "Add x".into(),
            state: "merged".into(),
        };
        let b = battle(meta, &found);
        assert_eq!(b.turns.len(), 5);
        assert_eq!(b.turns[0].after.open, 2);
        assert_eq!(b.turns[1].after.open, 1);
        assert_eq!(b.turns[2].after.votes, [Some("PASS".into()), None, None]);
        assert_eq!(b.turns[3].after.open, 0);
        assert!(b.turns[4].after.merged);
        assert_eq!(b.turns[4].lines.last().map(String::as_str), Some("PR #9 was merged!"));

        let rendered_frames = frames(&[b.clone()], 0, Some(2), 80, ColorMode::Ascii);
        assert!(rendered_frames.iter().any(|l| l.contains("TURN 5/5")));
        assert!(rendered_frames
            .last()
            .unwrap()
            .contains("newest comment 5 (next: --since 5)"));

        let mut ui = UiState::new(vec![b], false, 0.0);
        ui.layout(text_cols(80));
        let screen = frame(&ui, 80, 24, ColorMode::Mono);
        assert_eq!(screen.len(), 24);
        assert!(ui.key("right").is_none());
        assert_eq!(ui.key("q"), Some("quit"));

        let html = render_arena_html(&build_arena_payload(&ui.threads, &[], false));
        assert!(!html.contains("__ARENA_DATA__"));
        assert!(!html.contains("__FONT_HEX__"));
    }

    #[test]
    fn test_all_sprites_are_16x16_in_palette() {
        for name in [
            "author",
            "reviewer",
            "verifier",
            "panel",
            "coordinator",
            "pr-agent",
            "pr",
            "issue",
        ] {
            let rows = sprite_rows(name);
            assert_eq!(rows.len(), 16, "{name}");
            for row in rows {
                assert_eq!(row.len(), 16, "{name}: {row}");
                assert!(row.bytes().all(|b| matches!(b, b'.' | b'0'..=b'3')));
            }
        }
    }
}
