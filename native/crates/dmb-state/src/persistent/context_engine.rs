use super::config::ContextSettings;
use chrono::{DateTime, Utc};
fn fnv1a64(bytes: &[u8]) -> u64 {
    let mut h: u64 = 0xcbf29ce484222325;
    for &b in bytes {
        h ^= b as u64;
        h = h.wrapping_mul(0x100000001b3);
    }
    h
}

fn chain_hash(prefix: u64, item: u64) -> u64 {
    let mut h = prefix ^ item;
    h = h.wrapping_mul(0x100000001b3);
    h ^ (h >> 33)
}
use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};
use std::collections::HashMap;

pub const CUT_ENTRY_TYPE: &str = "deepmodebot/persistent-cut";
pub const HANDOFF_TYPE: &str = "deepmodebot/persistent-handoff";
pub const IMAGE_CHARS: usize = 4_000;
const ARG_HEAD_CHARS: usize = 200;
pub const FOLD_DIGEST_MAX_CHARS: usize = 24_000;
pub const FOLD_LEAD: &str = "Earlier parts of this conversation were folded. What happened is kept in the persistent notes below and in the full transcript; brain_search finds anything, brain_recall loads exact words.";
const LOOKBACK_BLOCKS: usize = 20;
const CHECKPOINT_TURNS: usize = 15;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum CutReason {
    Batch,
    Cold,
    Manual,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct CutRecord {
    pub v: u32,
    pub through_ts: f64,
    pub at: f64,
    pub reason: CutReason,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub open_turn_ts: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub handoff: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ProjectedView {
    pub messages: Vec<Value>,
    pub masked: usize,
    pub saved_chars: usize,
}

#[derive(Debug, Clone, Copy, Default)]
pub struct ContentSize {
    pub chars: usize,
    pub images: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PointerHit {
    pub title: String,
    pub text: String,
    pub images: Vec<Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FoldResult {
    pub summary: String,
    pub first_kept_entry_id: String,
    pub tokens_before: u64,
    pub details: Value,
}

#[derive(Debug, Clone, Copy, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ReplayPrices {
    pub read_per_m: f64,
    pub write_per_m: f64,
}

impl Default for ReplayPrices {
    fn default() -> Self {
        Self {
            read_per_m: 0.2,
            write_per_m: 8.0,
        }
    }
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ScenarioResult {
    pub reads: u64,
    pub writes: u64,
    pub cost_usd: f64,
    pub cuts: usize,
    pub cold_cuts: usize,
    pub cold: usize,
    pub breaks: usize,
    pub final_context: u64,
    pub max_context: u64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ActualUsage {
    pub reads: u64,
    pub writes: u64,
    pub cost_usd: f64,
    pub final_context: u64,
    pub max_context: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ReplayReport {
    pub requests: usize,
    pub compactions: usize,
    pub recorded_cuts: usize,
    pub malformed_lines: usize,
    pub chars_per_token: f64,
    pub overhead_tokens: f64,
    pub prices: ReplayPrices,
    pub actual: ActualUsage,
    pub baseline: ScenarioResult,
    pub engine: ScenarioResult,
    pub cost_savings_pct: f64,
    pub max_context_reduction_pct: f64,
}

pub fn id_key(id: &str) -> String {
    let cleaned: String = id
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '_' || *c == '-')
        .collect();
    let len = cleaned.len();
    cleaned[len.saturating_sub(8)..].to_string()
}

pub fn ts_key(timestamp_ms: f64) -> String {
    let mut n = (timestamp_ms.trunc().max(0.0)) as u64;
    if n == 0 {
        return "0".to_string();
    }
    const DIGITS: &[u8] = b"0123456789abcdefghijklmnopqrstuvwxyz";
    let mut buf = Vec::new();
    while n > 0 {
        buf.push(DIGITS[(n % 36) as usize] as char);
        n /= 36;
    }
    buf.into_iter().rev().collect()
}

pub fn format_count(n: usize) -> String {
    let s = n.to_string();
    let mut out = String::with_capacity(s.len() + s.len() / 3);
    for (idx, ch) in s.chars().rev().enumerate() {
        if idx > 0 && idx % 3 == 0 {
            out.push(',');
        }
        out.push(ch);
    }
    out.chars().rev().collect()
}

pub fn content_size(content: &Value) -> ContentSize {
    if let Some(s) = content.as_str() {
        return ContentSize {
            chars: s.chars().count(),
            images: 0,
        };
    }
    let mut size = ContentSize::default();
    if let Some(arr) = content.as_array() {
        for block in arr {
            match block.get("type").and_then(Value::as_str) {
                Some("text") => {
                    if let Some(t) = block.get("text").and_then(Value::as_str) {
                        size.chars += t.chars().count();
                    }
                }
                Some("image") => size.images += 1,
                _ => {}
            }
        }
    }
    size
}

fn assistant_block_chars(block: &Value) -> usize {
    match block.get("type").and_then(Value::as_str) {
        Some("text") => block.get("text").and_then(Value::as_str).map_or(0, |s| s.chars().count()),
        Some("thinking") => block.get("thinking").and_then(Value::as_str).map_or(0, |s| s.chars().count()),
        Some("redactedThinking") => block.get("data").and_then(Value::as_str).map_or(0, |s| s.chars().count()),
        Some("toolCall") => {
            let name_len = block.get("name").and_then(Value::as_str).map_or(0, str::len);
            let arg_len = block
                .get("arguments")
                .and_then(|a| serde_json::to_string(a).ok())
                .map_or(0, |s| s.chars().count());
            name_len + arg_len
        }
        Some("image") => IMAGE_CHARS,
        _ => 0,
    }
}

pub fn message_chars(msg: &Value) -> usize {
    let role = msg.get("role").and_then(Value::as_str).unwrap_or("");
    if role == "assistant" {
        return match msg.get("content") {
            Some(Value::Array(arr)) => arr.iter().map(assistant_block_chars).sum(),
            Some(Value::String(s)) => s.chars().count(),
            _ => 0,
        };
    }
    let size = msg.get("content").map(content_size).unwrap_or_default();
    let base = size.chars + size.images * IMAGE_CHARS;
    if matches!(role, "user" | "custom" | "toolResult") {
        return base;
    }
    let extra: usize = ["summary", "command", "output", "code"]
        .iter()
        .filter_map(|k| msg.get(k).and_then(Value::as_str))
        .map(|s| s.chars().count())
        .sum();
    base + extra
}

pub fn latest_cut(entries: &[Value]) -> Option<CutRecord> {
    for e in entries.iter().rev() {
        if e.get("type").and_then(Value::as_str) != Some("custom") {
            continue;
        }
        let ct = e.get("customType").and_then(Value::as_str).unwrap_or("");
        if ct != CUT_ENTRY_TYPE && ct != "omp-bots/cut" {
            continue;
        }
        if let Some(data) = e.get("data") {
            if let Ok(cut) = serde_json::from_value::<CutRecord>(data.clone()) {
                if cut.v == 1 && cut.through_ts.is_finite() && cut.at.is_finite() {
                    return Some(cut);
                }
            }
        }
    }
    None
}

struct Layout {
    keep_start: usize,
    eff: Vec<f64>,
    turn_ts: f64,
}

fn layout(messages: &[Value], s: &ContextSettings) -> Layout {
    let mut eff = Vec::with_capacity(messages.len());
    let mut users = Vec::new();
    let mut last = f64::NEG_INFINITY;
    for (i, m) in messages.iter().enumerate() {
        if let Some(ts) = m.get("timestamp").and_then(Value::as_f64) {
            if ts.is_finite() && ts > last {
                last = ts;
            }
        }
        eff.push(last);
        let is_user = m.get("role").and_then(Value::as_str) == Some("user")
            && !m.get("synthetic").and_then(Value::as_bool).unwrap_or(false);
        if is_user {
            users.push(i);
        }
    }
    let turn_ts = users
        .last()
        .map(|&idx| eff[idx])
        .unwrap_or(f64::NEG_INFINITY);
    let turns = s.keep_turns.max(1);
    let turn_start = if users.len() >= turns {
        users[users.len() - turns]
    } else {
        0
    };

    let tail_chars = (s.keep_tail_tokens as f64 * s.chars_per_token).max(0.0) as usize;
    let mut tail_start = 0usize;
    let mut tail = 0usize;
    for i in (turn_start + 1..messages.len()).rev() {
        tail += message_chars(&messages[i]);
        if tail >= tail_chars {
            tail_start = i;
            break;
        }
    }
    while tail_start > turn_start
        && messages[tail_start]
            .get("role")
            .and_then(Value::as_str)
            == Some("toolResult")
    {
        tail_start -= 1;
    }

    Layout {
        keep_start: turn_start.max(tail_start),
        eff,
        turn_ts,
    }
}

/// Pure, deterministic, cache-aware projection of `messages` through `cut`.
/// Between two cuts, the view only grows at the end so provider prompt cache keeps hitting.
pub fn project_view(
    messages: &[Value],
    cut: Option<&CutRecord>,
    s: &ContextSettings,
) -> ProjectedView {
    let mut out = messages.to_vec();
    let Some(cut) = cut else {
        return ProjectedView {
            messages: out,
            masked: 0,
            saved_chars: 0,
        };
    };
    let lay = layout(messages, s);
    let light_from = cut
        .open_turn_ts
        .unwrap_or(f64::INFINITY)
        .min(lay.turn_ts);
    let mut masked = 0usize;
    let mut saved_chars = 0usize;
    let mut end = 0usize;

    while end < messages.len() {
        let ts = lay.eff[end];
        if ts > cut.through_ts {
            break;
        }
        if end < lay.keep_start {
            if let Some((trimmed, saved)) = trim_message(&messages[end], s, ts >= light_from) {
                out[end] = trimmed;
                masked += 1;
                saved_chars += saved;
            }
        }
        end += 1;
    }

    if let Some(handoff) = cut
        .handoff
        .as_deref()
        .map(str::trim)
        .filter(|t| !t.is_empty())
    {
        if end > 0 {
            while end < messages.len()
                && messages[end].get("role").and_then(Value::as_str) == Some("toolResult")
            {
                end += 1;
            }
            out.insert(
                end,
                json!({
                    "role": "custom",
                    "customType": HANDOFF_TYPE,
                    "content": handoff,
                    "display": false,
                    "timestamp": cut.through_ts,
                }),
            );
        }
    }

    ProjectedView {
        messages: out,
        masked,
        saved_chars,
    }
}

fn candidate_boundary(lay: &Layout, cut: Option<&CutRecord>) -> Option<(f64, f64)> {
    if lay.keep_start == 0 {
        return None;
    }
    let mut candidate = lay.eff[lay.keep_start - 1];
    if let Some(&first_kept) = lay.eff.get(lay.keep_start) {
        if first_kept <= candidate {
            candidate = first_kept - 1.0;
        }
    }
    let from = cut.map(|c| c.through_ts).unwrap_or(f64::NEG_INFINITY);
    (candidate.is_finite() && candidate > from).then_some((candidate, from))
}

fn finalize_cut_decision(
    candidate: f64,
    gain: usize,
    turn_ts: f64,
    last_assistant: Option<f64>,
    s: &ContextSettings,
    now_ms: f64,
) -> Option<CutRecord> {
    if gain == 0 {
        return None;
    }
    let open_turn_ts = Some(if turn_ts.is_finite() {
        turn_ts
    } else {
        -9_007_199_254_740_991.0
    });
    let batch_chars = (s.batch_tokens as f64 * s.chars_per_token).max(1.0) as usize;
    let reason = if gain >= batch_chars {
        CutReason::Batch
    } else if last_assistant.is_none_or(|t| now_ms - t > (s.cache_ttl_minutes as f64) * 60_000.0) {
        CutReason::Cold
    } else {
        return None;
    };
    Some(CutRecord {
        v: 1,
        through_ts: candidate,
        at: now_ms,
        reason,
        open_turn_ts,
        handoff: None,
    })
}

/// Decide whether to advance the monotonic cut boundary before sending the next request.
pub fn decide_cut(
    messages: &[Value],
    cut: Option<&CutRecord>,
    s: &ContextSettings,
    now_ms: f64,
) -> Option<CutRecord> {
    if !s.enabled {
        return None;
    }
    let lay = layout(messages, s);
    let (candidate, from) = candidate_boundary(&lay, cut)?;
    let old_light_from = cut
        .and_then(|c| c.open_turn_ts)
        .unwrap_or(f64::INFINITY)
        .min(lay.turn_ts);
    let mut gain = 0usize;
    for i in 0..lay.keep_start {
        let ts = lay.eff[i];
        if ts > candidate {
            break;
        }
        let m = &messages[i];
        let trimmed = if ts > from {
            trim_message(m, s, ts >= lay.turn_ts)
        } else if m.get("role").and_then(Value::as_str) == Some("assistant")
            && ts >= old_light_from
            && ts < lay.turn_ts
        {
            trim_assistant(m, s)
        } else {
            None
        };
        if let Some((_, saved)) = trimmed {
            gain += saved;
        }
    }
    let last_assistant = messages.iter().rev().find_map(|m| {
        (m.get("role").and_then(Value::as_str) == Some("assistant"))
            .then(|| m.get("timestamp").and_then(Value::as_f64).filter(|t| t.is_finite()))
            .flatten()
    });
    finalize_cut_decision(candidate, gain, lay.turn_ts, last_assistant, s, now_ms)
}

fn pointer_text(what: &str, reference: &str, size: ContentSize) -> String {
    let mut parts = Vec::new();
    if size.chars > 0 || size.images == 0 {
        parts.push(format!("{} chars", format_count(size.chars)));
    }
    if size.images > 0 {
        parts.push(format!(
            "{} {}",
            size.images,
            if size.images == 1 { "image" } else { "images" }
        ));
    }
    let recall = if size.images > 0 {
        format!("brain_recall(\"{reference}\") returns it word for word, images included")
    } else {
        format!("brain_recall(\"{reference}\") returns it word for word")
    };
    format!(
        "[earlier {what}, {}, seen and used before; trimmed from context to save space. {recall}]",
        parts.join(" and ")
    )
}

fn trim_message(m: &Value, s: &ContextSettings, current_turn: bool) -> Option<(Value, usize)> {
    match m.get("role").and_then(Value::as_str) {
        Some("toolResult") => trim_tool_result(m, s),
        Some("custom") => trim_custom(m, s),
        Some("assistant") if !current_turn => trim_assistant(m, s),
        _ => None,
    }
}

fn trim_tool_result(m: &Value, s: &ContextSettings) -> Option<(Value, usize)> {
    let call_id = m.get("toolCallId").and_then(Value::as_str)?;
    let content = m.get("content")?;
    if !content.is_array() && !content.is_string() {
        return None;
    }
    let size = content_size(content);
    if size.chars < s.min_mask_chars && size.images == 0 {
        return None;
    }
    let key = id_key(call_id);
    if key.is_empty() {
        return None;
    }
    let tool_name = m.get("toolName").and_then(Value::as_str).unwrap_or("tool");
    let text = pointer_text(&format!("{tool_name} output"), &format!("t:{key}"), size);
    let original = size.chars + size.images * IMAGE_CHARS;
    let saved = original.saturating_sub(text.chars().count());
    if saved == 0 {
        return None;
    }
    let mut obj = m.as_object()?.clone();
    obj.insert("content".to_string(), json!([{ "type": "text", "text": text }]));
    Some((Value::Object(obj), saved))
}

fn trim_custom(m: &Value, s: &ContextSettings) -> Option<(Value, usize)> {
    let ts = m.get("timestamp").and_then(Value::as_f64)?;
    if !ts.is_finite() {
        return None;
    }
    let custom_type = m.get("customType").and_then(Value::as_str).unwrap_or("custom");
    if custom_type == HANDOFF_TYPE {
        return None;
    }
    let content = m.get("content")?;
    let size = content_size(content);
    if size.chars < s.min_mask_chars && size.images == 0 {
        return None;
    }
    let text = pointer_text(
        &format!("{custom_type} message"),
        &format!("w:{}", ts_key(ts)),
        size,
    );
    let original = size.chars + size.images * IMAGE_CHARS;
    let saved = original.saturating_sub(text.chars().count());
    if saved == 0 {
        return None;
    }
    let mut obj = m.as_object()?.clone();
    if content.is_string() {
        obj.insert("content".to_string(), Value::String(text));
    } else {
        obj.insert("content".to_string(), json!([{ "type": "text", "text": text }]));
    }
    Some((Value::Object(obj), saved))
}

fn thinking_chars(block: &Value) -> Option<usize> {
    match block.get("type").and_then(Value::as_str) {
        Some("thinking") => Some(
            block
                .get("thinking")
                .and_then(Value::as_str)
                .map(|s| s.chars().count())
                .unwrap_or(0),
        ),
        Some("redactedThinking") => Some(
            block
                .get("data")
                .and_then(Value::as_str)
                .map(|s| s.chars().count())
                .unwrap_or(0),
        ),
        _ => None,
    }
}

fn trim_assistant(m: &Value, s: &ContextSettings) -> Option<(Value, usize)> {
    let blocks = m.get("content").and_then(Value::as_array)?;
    let drop_thinking = blocks.iter().any(|b| {
        thinking_chars(b).is_none()
            && (b.get("type").and_then(Value::as_str) != Some("text")
                || b.get("text")
                    .and_then(Value::as_str)
                    .is_some_and(|t| !t.trim().is_empty()))
    });
    let mut next_blocks = Vec::with_capacity(blocks.len());
    let mut saved = 0usize;
    let mut changed = false;
    for b in blocks {
        if let Some(tc) = thinking_chars(b) {
            if drop_thinking {
                saved += tc;
                changed = true;
                continue;
            }
        }
        if b.get("type").and_then(Value::as_str) == Some("toolCall") {
            if let Some((trimmed_call, call_saved)) = trim_tool_call(b, s) {
                next_blocks.push(trimmed_call);
                saved += call_saved;
                changed = true;
                continue;
            }
        }
        next_blocks.push(b.clone());
    }
    if !changed {
        return None;
    }
    let mut obj = m.as_object()?.clone();
    obj.insert("content".to_string(), Value::Array(next_blocks));
    Some((Value::Object(obj), saved))
}

fn trim_tool_call(block: &Value, s: &ContextSettings) -> Option<(Value, usize)> {
    let id = block.get("id").and_then(Value::as_str)?;
    let args = block.get("arguments")?;
    if !args.is_object() {
        return None;
    }
    let key = id_key(id);
    if key.is_empty() {
        return None;
    }
    let suffix = format!(" … [trimmed; brain_recall(\"a:{key}\") returns the full call]");
    let mut saved = 0usize;
    let (next_args, mutated) = shorten_strings(args, s.arg_max_chars, &suffix, &mut saved);
    if !mutated || saved == 0 {
        return None;
    }
    let mut obj = block.as_object()?.clone();
    obj.insert("arguments".to_string(), next_args);
    Some((Value::Object(obj), saved))
}

fn shorten_strings(v: &Value, max: usize, suffix: &str, saved: &mut usize) -> (Value, bool) {
    match v {
        Value::String(s) => {
            let char_len = s.chars().count();
            if char_len <= max {
                return (v.clone(), false);
            }
            let head: String = s.chars().take(ARG_HEAD_CHARS).collect();
            let short = format!("{head}{suffix}");
            let short_len = short.chars().count();
            if short_len >= char_len {
                return (v.clone(), false);
            }
            *saved += char_len - short_len;
            (Value::String(short), true)
        }
        Value::Array(arr) => {
            let mut mutated = false;
            let mut out = Vec::with_capacity(arr.len());
            for item in arr {
                let (next, m) = shorten_strings(item, max, suffix, saved);
                mutated |= m;
                out.push(next);
            }
            (Value::Array(out), mutated)
        }
        Value::Object(map) => {
            let mut mutated = false;
            let mut out = Map::with_capacity(map.len());
            for (k, val) in map {
                let (next, m) = shorten_strings(val, max, suffix, saved);
                mutated |= m;
                out.insert(k.clone(), next);
            }
            (Value::Object(out), mutated)
        }
        _ => (v.clone(), false),
    }
}

/// Resolve a pointer (`t:<id8>`, `a:<id8>`, `w:<ts36>`) back to the exact original in a session journal.
pub fn find_by_pointer(entries: &[Value], id: &str) -> Option<PointerHit> {
    let trimmed = id.trim();
    let (prefix, key) = trimmed.split_once(':')?;
    if key.is_empty()
        || !key
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '-')
    {
        return None;
    }
    match prefix {
        "t" => find_tool_result(entries, key),
        "a" => find_tool_call(entries, key),
        "w" => find_custom(entries, key),
        _ => None,
    }
}

fn text_of(content: &Value) -> String {
    if let Some(s) = content.as_str() {
        return s.to_string();
    }
    let Some(arr) = content.as_array() else {
        return String::new();
    };
    let mut parts = Vec::new();
    for b in arr {
        if b.get("type").and_then(Value::as_str) == Some("text") {
            if let Some(t) = b.get("text").and_then(Value::as_str) {
                parts.push(t);
            }
        }
    }
    parts.join("\n")
}

fn images_of(content: &Value) -> Vec<Value> {
    let Some(arr) = content.as_array() else {
        return Vec::new();
    };
    arr.iter()
        .filter(|b| b.get("type").and_then(Value::as_str) == Some("image"))
        .cloned()
        .collect()
}

fn find_tool_result(entries: &[Value], key: &str) -> Option<PointerHit> {
    for e in entries {
        let msg = if e.get("type").and_then(Value::as_str) == Some("message") {
            e.get("message")
        } else {
            Some(e)
        }?;
        if msg.get("role").and_then(Value::as_str) != Some("toolResult") {
            continue;
        }
        let Some(cid) = msg.get("toolCallId").and_then(Value::as_str) else {
            continue;
        };
        if id_key(cid) != key {
            continue;
        }
        let tool = msg.get("toolName").and_then(Value::as_str).unwrap_or("tool");
        let content = msg.get("content").unwrap_or(&Value::Null);
        return Some(PointerHit {
            title: format!("{tool} output"),
            text: text_of(content),
            images: images_of(content),
        });
    }
    None
}

fn find_tool_call(entries: &[Value], key: &str) -> Option<PointerHit> {
    for e in entries {
        let msg = if e.get("type").and_then(Value::as_str) == Some("message") {
            e.get("message")
        } else {
            Some(e)
        }?;
        if msg.get("role").and_then(Value::as_str) != Some("assistant") {
            continue;
        }
        let Some(blocks) = msg.get("content").and_then(Value::as_array) else {
            continue;
        };
        for b in blocks {
            if b.get("type").and_then(Value::as_str) != Some("toolCall") {
                continue;
            }
            let Some(cid) = b.get("id").and_then(Value::as_str) else {
                continue;
            };
            if id_key(cid) != key {
                continue;
            }
            let name = b.get("name").and_then(Value::as_str).unwrap_or("tool");
            let args = b.get("arguments").cloned().unwrap_or(Value::Null);
            let pretty = serde_json::to_string_pretty(&json!({ "name": name, "arguments": args }))
                .unwrap_or_default();
            return Some(PointerHit {
                title: format!("{name} call"),
                text: pretty,
                images: Vec::new(),
            });
        }
    }
    None
}

fn match_custom_entry(entry: &Value, key: &str) -> Option<(String, String, Vec<Value>)> {
    if entry.get("type").and_then(Value::as_str) == Some("custom_message") {
        let ts_ms = entry
            .get("timestamp")
            .and_then(Value::as_str)
            .and_then(|s| DateTime::parse_from_rfc3339(s).ok())?
            .timestamp_millis() as f64;
        if ts_key(ts_ms) != key {
            return None;
        }
        let ct = entry.get("customType").and_then(Value::as_str).unwrap_or("custom");
        let c = entry.get("content").unwrap_or(&Value::Null);
        return Some((ct.to_string(), text_of(c), images_of(c)));
    }
    let msg = if entry.get("type").and_then(Value::as_str) == Some("message") {
        entry.get("message")?
    } else {
        entry
    };
    if msg.get("role").and_then(Value::as_str) != Some("custom") {
        return None;
    }
    let ts = msg.get("timestamp").and_then(Value::as_f64).filter(|t| t.is_finite())?;
    if ts_key(ts) != key {
        return None;
    }
    let ct = msg.get("customType").and_then(Value::as_str).unwrap_or("custom");
    let c = msg.get("content").unwrap_or(&Value::Null);
    Some((ct.to_string(), text_of(c), images_of(c)))
}

fn find_custom(entries: &[Value], key: &str) -> Option<PointerHit> {
    let found: Vec<(String, String, Vec<Value>)> = entries
        .iter()
        .filter_map(|e| match_custom_entry(e, key))
        .collect();
    let first = found.first()?;
    let images: Vec<Value> = found.iter().flat_map(|f| f.2.clone()).collect();
    if found.len() == 1 {
        return Some(PointerHit {
            title: format!("{} message", first.0),
            text: first.1.clone(),
            images,
        });
    }
    let text = found
        .iter()
        .map(|(ct, body, _)| format!("[{ct}]\n{body}"))
        .collect::<Vec<_>>()
        .join("\n\n");
    Some(PointerHit {
        title: format!("{} custom messages", found.len()),
        text,
        images,
    })
}

/// Deterministic zero-LLM compaction fold for `session_before_compact`.
pub fn build_fold(
    first_kept_entry_id: &str,
    tokens_before: u64,
    digest: &str,
    span_from: Option<&str>,
    span_to: Option<&str>,
) -> FoldResult {
    let (capped, kept) = cap_digest(digest.trim(), FOLD_DIGEST_MAX_CHARS);
    let from = span_from.map(format_span_time);
    let to = span_to.map(format_span_time);
    let span_line = match (from, to) {
        (Some(a), Some(b)) => format!("Folded span: {a} to {b}."),
        (Some(a), None) => format!("Folded span: from {a}."),
        (None, Some(b)) => format!("Folded span: until {b}."),
        (None, None) => String::new(),
    };
    let mut parts = vec![FOLD_LEAD.to_string()];
    if !span_line.is_empty() {
        parts.push(span_line);
    }
    if !capped.is_empty() {
        parts.push(capped);
    }
    FoldResult {
        summary: parts.join("\n\n"),
        first_kept_entry_id: first_kept_entry_id.to_string(),
        tokens_before,
        details: json!({
            "deepmodebotPersistent": {
                "v": 1,
                "digestChars": kept,
                "zeroLlm": true
            }
        }),
    }
}

fn format_span_time(raw: &str) -> String {
    if let Ok(dt) = DateTime::parse_from_rfc3339(raw) {
        return format!("{} UTC", dt.with_timezone(&Utc).format("%Y-%m-%d %H:%M"));
    }
    raw.to_string()
}

fn cap_digest(text: &str, max_chars: usize) -> (String, usize) {
    let total = text.chars().count();
    if total <= max_chars {
        return (text.to_string(), total);
    }
    let room = max_chars.saturating_sub(120);
    let prefix: String = text.chars().take(room).collect();
    let kept = match prefix.rfind('\n') {
        Some(idx) if idx > 0 => prefix[..idx].trim_end().to_string(),
        _ => prefix.trim_end().to_string(),
    };
    let kept_len = kept.chars().count();
    let omitted = total.saturating_sub(kept_len);
    let marker = format!(
        "[… {} more characters of persistent notes not shown; brain_search finds them]",
        format_count(omitted)
    );
    (format!("{kept}\n{marker}"), kept_len)
}

/// Parse an OMP session JSONL file, skipping blank lines and counting torn/malformed lines.
pub fn parse_session_jsonl(raw: &str) -> (Vec<Value>, usize) {
    let mut entries = Vec::new();
    let mut malformed = 0usize;
    for line in raw.lines() {
        if line.trim().is_empty() {
            continue;
        }
        match serde_json::from_str::<Value>(line) {
            Ok(v) if v.is_object() && v.get("type").and_then(Value::as_str).is_some() => {
                entries.push(v);
            }
            _ => malformed += 1,
        }
    }
    (entries, malformed)
}

#[derive(Clone, Copy)]
struct TrimVariant {
    chars: usize,
    blocks: usize,
    hash: u64,
    saved: usize,
}

struct IndexedMsg {
    timestamp: f64,
    is_assistant: bool,
    is_tool_result: bool,
    is_layout_user: bool,
    is_checkpoint_owner: bool,
    orig_chars: usize,
    orig_blocks: usize,
    orig_hash: u64,
    light_trim: Option<TrimVariant>,
    full_trim: Option<TrimVariant>,
}

impl IndexedMsg {
    fn from_value(m: &Value, ts: f64, settings: &ContextSettings) -> Self {
        let role = m.get("role").and_then(Value::as_str).unwrap_or("");
        let synthetic = m.get("synthetic").and_then(Value::as_bool).unwrap_or(false);
        let is_layout_user = role == "user" && !synthetic;
        let is_checkpoint_owner =
            is_layout_user && m.get("attribution").and_then(Value::as_str) != Some("agent");
        let orig_chars = message_chars(m);
        let orig_blocks = blocks_of(m);
        let orig_hash = fnv1a64(serde_json::to_string(m).unwrap_or_default().as_bytes());
        let light_trim = trim_message(m, settings, true).map(|(tm, saved)| TrimVariant {
            chars: message_chars(&tm),
            blocks: blocks_of(&tm),
            hash: fnv1a64(serde_json::to_string(&tm).unwrap_or_default().as_bytes()),
            saved,
        });
        let full_trim = if role == "assistant" {
            trim_message(m, settings, false).map(|(tm, saved)| TrimVariant {
                chars: message_chars(&tm),
                blocks: blocks_of(&tm),
                hash: fnv1a64(serde_json::to_string(&tm).unwrap_or_default().as_bytes()),
                saved,
            })
        } else {
            light_trim
        };
        Self {
            timestamp: ts,
            is_assistant: role == "assistant",
            is_tool_result: role == "toolResult",
            is_layout_user,
            is_checkpoint_owner,
            orig_chars,
            orig_blocks,
            orig_hash,
            light_trim,
            full_trim,
        }
    }
}

struct ReplayRequest {
    at: f64,
    msg_ids: Vec<usize>,
    input: u64,
    cache_read: u64,
    cache_write: u64,
    model: Option<String>,
}

fn parse_entry_ts(e: &Value, msg: &Value, fallback_ts: &mut f64) -> f64 {
    let ts = msg
        .get("timestamp")
        .and_then(Value::as_f64)
        .or_else(|| {
            e.get("timestamp")
                .and_then(Value::as_str)
                .and_then(|s| DateTime::parse_from_rfc3339(s).ok())
                .map(|dt| dt.timestamp_millis() as f64)
        })
        .unwrap_or_else(|| {
            *fallback_ts += 1_000.0;
            *fallback_ts
        });
    *fallback_ts = fallback_ts.max(ts);
    ts
}

fn assistant_request_from_msg(msg: &Value, ts: f64, history: &[usize]) -> Option<ReplayRequest> {
    if msg.get("role").and_then(Value::as_str) != Some("assistant") {
        return None;
    }
    let usage = msg.get("usage")?.as_object()?;
    let input = usage.get("input").and_then(Value::as_u64).unwrap_or(0);
    let cache_read = usage.get("cacheRead").and_then(Value::as_u64).unwrap_or(0);
    let cache_write = usage.get("cacheWrite").and_then(Value::as_u64).unwrap_or(0);
    (input + cache_read + cache_write > 0).then(|| ReplayRequest {
        at: ts,
        msg_ids: history.to_vec(),
        input,
        cache_read,
        cache_write,
        model: msg.get("model").and_then(Value::as_str).map(str::to_string),
    })
}

fn extract_requests(
    entries: &[Value],
    settings: &ContextSettings,
) -> (Vec<IndexedMsg>, Vec<ReplayRequest>) {
    let mut pool = Vec::new();
    let mut requests = Vec::new();
    let mut history = Vec::new();
    let mut fallback_ts = 1_700_000_000_000.0f64;

    for e in entries {
        match e.get("type").and_then(Value::as_str) {
            Some("compaction") => {
                if let Some(summary) = e.get("summary").and_then(Value::as_str) {
                    let keep_tail = history.len().min(4);
                    let tail = history.split_off(history.len() - keep_tail);
                    history.clear();
                    let cmp = json!({
                        "role": "custom",
                        "customType": "compaction",
                        "content": summary,
                        "timestamp": fallback_ts,
                    });
                    let id = pool.len();
                    pool.push(IndexedMsg::from_value(&cmp, fallback_ts, settings));
                    history.push(id);
                    history.extend(tail);
                }
            }
            Some("message") => {
                let Some(msg) = e.get("message") else {
                    continue;
                };
                let ts = parse_entry_ts(e, msg, &mut fallback_ts);
                if let Some(req) = assistant_request_from_msg(msg, ts, &history) {
                    requests.push(req);
                }
                let id = pool.len();
                pool.push(IndexedMsg::from_value(msg, ts, settings));
                history.push(id);
            }
            _ => {}
        }
    }
    (pool, requests)
}

fn fit_sizes(points: &[(f64, f64)], default_cpt: f64) -> (f64, f64) {
    if points.is_empty() {
        return (default_cpt, 0.0);
    }
    let n = points.len() as f64;
    let mc = points.iter().map(|(c, _)| *c).sum::<f64>() / n;
    let mt = points.iter().map(|(_, t)| *t).sum::<f64>() / n;
    let mut cov = 0.0;
    let mut varc = 0.0;
    for &(c, t) in points {
        cov += (c - mc) * (t - mt);
        varc += (c - mc) * (c - mc);
    }
    let slope = if varc > 0.0 { cov / varc } else { 0.0 };
    if slope > 0.05 && slope < 2.0 {
        let cpt = 1.0 / slope;
        let overhead = (mt - slope * mc).max(0.0);
        (cpt, overhead)
    } else {
        let (c0, t0) = points[0];
        (default_cpt, (t0 - c0 / default_cpt).max(0.0))
    }
}

fn compute_cost(reads: u64, writes: u64, prices: ReplayPrices) -> f64 {
    (reads as f64 * prices.read_per_m + writes as f64 * prices.write_per_m) / 1_000_000.0
}

fn blocks_of(m: &Value) -> usize {
    if m.get("role").and_then(Value::as_str) == Some("toolResult") {
        return 1;
    }
    m.get("content")
        .and_then(Value::as_array)
        .map(|a| a.len().max(1))
        .unwrap_or(1)
}

fn layout_indexed(pool: &[IndexedMsg], ids: &[usize], s: &ContextSettings) -> Layout {
    let mut eff = Vec::with_capacity(ids.len());
    let mut users = Vec::new();
    let mut last = f64::NEG_INFINITY;
    for (i, &id) in ids.iter().enumerate() {
        let m = &pool[id];
        if m.timestamp.is_finite() && m.timestamp > last {
            last = m.timestamp;
        }
        eff.push(last);
        if m.is_layout_user {
            users.push(i);
        }
    }
    let turn_ts = users
        .last()
        .map(|&idx| eff[idx])
        .unwrap_or(f64::NEG_INFINITY);
    let turns = s.keep_turns.max(1);
    let turn_start = if users.len() >= turns {
        users[users.len() - turns]
    } else {
        0
    };
    let tail_chars = (s.keep_tail_tokens as f64 * s.chars_per_token).max(0.0) as usize;
    let mut tail_start = 0usize;
    let mut tail = 0usize;
    for i in (turn_start + 1..ids.len()).rev() {
        tail += pool[ids[i]].orig_chars;
        if tail >= tail_chars {
            tail_start = i;
            break;
        }
    }
    while tail_start > turn_start && pool[ids[tail_start]].is_tool_result {
        tail_start -= 1;
    }
    Layout {
        keep_start: turn_start.max(tail_start),
        eff,
        turn_ts,
    }
}

fn decide_cut_indexed(
    pool: &[IndexedMsg],
    ids: &[usize],
    lay: &Layout,
    cut: Option<&CutRecord>,
    s: &ContextSettings,
    now_ms: f64,
) -> Option<CutRecord> {
    if !s.enabled {
        return None;
    }
    let (candidate, from) = candidate_boundary(lay, cut)?;
    let old_light_from = cut
        .and_then(|c| c.open_turn_ts)
        .unwrap_or(f64::INFINITY)
        .min(lay.turn_ts);
    let mut gain = 0usize;
    for i in 0..lay.keep_start {
        let ts = lay.eff[i];
        if ts > candidate {
            break;
        }
        let m = &pool[ids[i]];
        let tv = if ts > from {
            if ts >= lay.turn_ts { m.light_trim } else { m.full_trim }
        } else if m.is_assistant && ts >= old_light_from && ts < lay.turn_ts {
            m.full_trim
        } else {
            None
        };
        gain += tv.map_or(0, |t| t.saved);
    }
    let last_assistant = ids.iter().rev().find_map(|&id| {
        let m = &pool[id];
        (m.is_assistant && m.timestamp.is_finite()).then_some(m.timestamp)
    });
    finalize_cut_decision(candidate, gain, lay.turn_ts, last_assistant, s, now_ms)
}

fn breakpoints_indexed(pool: &[IndexedMsg], ids: &[usize], changed_at: Option<usize>) -> Vec<usize> {
    let n = ids.len();
    if n == 0 {
        return Vec::new();
    }
    let wire_start = |i: usize| -> usize {
        let mut k = i;
        if pool[ids[k]].is_assistant {
            return k;
        }
        while k > 0 && !pool[ids[k - 1]].is_assistant {
            k -= 1;
        }
        k
    };
    let wire_end = |i: usize| -> usize {
        let mut k = i + 1;
        if pool[ids[i]].is_assistant {
            return k;
        }
        while k < n && !pool[ids[k]].is_assistant {
            k += 1;
        }
        k
    };
    let stable_end = changed_at.map(&wire_start).unwrap_or(n);
    let mut owner = 0usize;
    let mut checkpoint = 0usize;
    for (i, &id) in ids[..stable_end].iter().enumerate() {
        if pool[id].is_checkpoint_owner {
            owner += 1;
            if owner % CHECKPOINT_TURNS == 0 {
                checkpoint = wire_end(i).min(stable_end);
            }
        }
    }
    let second = if checkpoint > 0 {
        checkpoint
    } else if changed_at.is_some() {
        stable_end
    } else {
        wire_start(n - 1)
    };
    if second > 0 && second < n {
        vec![n, second]
    } else {
        vec![n]
    }
}

struct RequestPrefixes {
    msg_hashes: Vec<u64>,
    prefix_hashes: Vec<u64>,
    prefix_tokens: Vec<f64>,
    prefix_blocks: Vec<usize>,
}

fn build_request_prefixes(
    pool: &[IndexedMsg],
    ids: &[usize],
    cut: Option<&CutRecord>,
    lay: Option<&Layout>,
    cpt: f64,
    overhead: f64,
) -> RequestPrefixes {
    let mut msg_hashes = Vec::with_capacity(ids.len());
    let mut prefix_hashes = Vec::with_capacity(ids.len() + 1);
    let mut prefix_tokens = Vec::with_capacity(ids.len() + 1);
    let mut prefix_blocks = Vec::with_capacity(ids.len() + 1);
    let mut cur_hash = 0x9e3779b97f4a7c15u64;
    let mut cur_tok = overhead;
    let mut cur_blk = 0usize;
    prefix_hashes.push(cur_hash);
    prefix_tokens.push(cur_tok);
    prefix_blocks.push(cur_blk);

    let light_from = match (cut, lay) {
        (Some(c), Some(l)) => c.open_turn_ts.unwrap_or(f64::INFINITY).min(l.turn_ts),
        _ => f64::INFINITY,
    };

    for (i, &id) in ids.iter().enumerate() {
        let m = &pool[id];
        let trimmed = match (cut, lay) {
            (Some(c), Some(l)) if l.eff[i] <= c.through_ts && i < l.keep_start => {
                if l.eff[i] >= light_from { m.light_trim } else { m.full_trim }
            }
            _ => None,
        };
        let (chars, blocks, h) = match trimmed {
            Some(t) => (t.chars, t.blocks, t.hash),
            None => (m.orig_chars, m.orig_blocks, m.orig_hash),
        };
        cur_hash = chain_hash(cur_hash, h);
        cur_tok += chars as f64 / cpt;
        cur_blk += blocks;
        msg_hashes.push(h);
        prefix_hashes.push(cur_hash);
        prefix_tokens.push(cur_tok);
        prefix_blocks.push(cur_blk);
    }

    RequestPrefixes {
        msg_hashes,
        prefix_hashes,
        prefix_tokens,
        prefix_blocks,
    }
}

fn find_best_cache_hit(
    bps: &[usize],
    pref: &RequestPrefixes,
    cache: &mut HashMap<u64, f64>,
    now_ms: f64,
    ttl_ms: f64,
) -> usize {
    let mut best = 0usize;
    for &bp in bps {
        let bp_blocks = pref.prefix_blocks[bp];
        for idx in (1..=bp).rev() {
            if bp_blocks.saturating_sub(pref.prefix_blocks[idx]) > LOOKBACK_BLOCKS {
                break;
            }
            let fresh = cache
                .get(&pref.prefix_hashes[idx])
                .is_some_and(|&touched| now_ms - touched <= ttl_ms);
            if fresh {
                best = best.max(idx);
                cache.insert(pref.prefix_hashes[idx], now_ms);
                break;
            }
        }
    }
    best
}

fn simulate(
    pool: &[IndexedMsg],
    requests: &[ReplayRequest],
    settings: &ContextSettings,
    cpt: f64,
    overhead: f64,
    prices: ReplayPrices,
    use_engine: bool,
) -> ScenarioResult {
    let mut res = ScenarioResult::default();
    let ttl_ms = (settings.cache_ttl_minutes as f64) * 60_000.0;
    let mut cache: HashMap<u64, f64> = HashMap::new();
    let mut head_touched: Option<f64> = None;
    let mut head_model: Option<String> = None;
    let mut prev_hashes: Vec<u64> = Vec::new();
    let mut cut: Option<CutRecord> = None;

    for req in requests {
        let ids = &req.msg_ids;
        let lay = use_engine.then(|| {
            let l = layout_indexed(pool, ids, settings);
            if let Some(next_cut) = decide_cut_indexed(pool, ids, &l, cut.as_ref(), settings, req.at) {
                res.cuts += 1;
                res.cold_cuts += usize::from(next_cut.reason == CutReason::Cold);
                cut = Some(next_cut);
            }
            l
        });

        if head_model.as_deref() != req.model.as_deref() {
            cache.clear();
            head_touched = None;
            head_model = req.model.clone();
        }
        let head_warm = head_touched.is_some_and(|t| req.at - t <= ttl_ms);
        if !head_warm {
            cache.clear();
        }

        let pref = build_request_prefixes(pool, ids, cut.as_ref(), lay.as_ref(), cpt, overhead);
        let common = prev_hashes.len().min(pref.msg_hashes.len());
        let changed_at = (!prev_hashes.is_empty())
            .then(|| (0..common).find(|&i| prev_hashes[i] != pref.msg_hashes[i]))
            .flatten();
        let bps = breakpoints_indexed(pool, ids, changed_at);
        let total_toks = pref.prefix_tokens[ids.len()].round() as u64;
        let best_read_idx = if head_warm {
            find_best_cache_hit(&bps, &pref, &mut cache, req.at, ttl_ms)
        } else {
            0
        };
        let read_toks = if head_warm {
            pref.prefix_tokens[best_read_idx].round() as u64
        } else {
            0
        };
        let write_toks = total_toks.saturating_sub(read_toks);

        if read_toks == 0 {
            res.cold += 1;
        } else if !prev_hashes.is_empty() && best_read_idx < common {
            res.breaks += 1;
        }
        for &bp in &bps {
            if bp > 0 {
                cache.insert(pref.prefix_hashes[bp], req.at);
            }
        }
        head_touched = Some(req.at);
        prev_hashes = pref.msg_hashes;
        res.reads += read_toks;
        res.writes += write_toks;
        res.final_context = total_toks;
        res.max_context = res.max_context.max(total_toks);
    }

    res.cost_usd = compute_cost(res.reads, res.writes, prices);
    res
}

/// Replay an OMP session JSONL file comparing `baseline` (untrimmed) vs `engine` (monotonic cuts).
pub fn replay_session_jsonl(
    raw_jsonl: &str,
    settings: &ContextSettings,
    prices: ReplayPrices,
) -> ReplayReport {
    let (entries, malformed_lines) = parse_session_jsonl(raw_jsonl);
    let compactions = entries
        .iter()
        .filter(|e| e.get("type").and_then(Value::as_str) == Some("compaction"))
        .count();
    let recorded_cuts = entries
        .iter()
        .filter(|e| {
            e.get("type").and_then(Value::as_str) == Some("custom")
                && matches!(
                    e.get("customType").and_then(Value::as_str),
                    Some(CUT_ENTRY_TYPE) | Some("omp-bots/cut")
                )
        })
        .count();

    let (pool, requests) = extract_requests(&entries, settings);
    let mut points = Vec::with_capacity(requests.len());
    let mut actual = ActualUsage::default();
    for r in &requests {
        let toks = r.input + r.cache_read + r.cache_write;
        let chars: usize = r.msg_ids.iter().map(|&id| pool[id].orig_chars).sum();
        points.push((chars as f64, toks as f64));
        actual.reads += r.cache_read;
        actual.writes += r.cache_write + r.input;
        actual.final_context = toks;
        actual.max_context = actual.max_context.max(toks);
    }
    actual.cost_usd = compute_cost(actual.reads, actual.writes, prices);
    let (cpt, overhead) = fit_sizes(&points, settings.chars_per_token);

    let baseline = simulate(&pool, &requests, settings, cpt, overhead, prices, false);
    let engine = simulate(&pool, &requests, settings, cpt, overhead, prices, true);
    let cost_savings_pct = if baseline.cost_usd > 0.0 {
        ((baseline.cost_usd - engine.cost_usd) / baseline.cost_usd) * 100.0
    } else {
        0.0
    };
    let max_context_reduction_pct = if baseline.max_context > 0 {
        ((baseline.max_context.saturating_sub(engine.max_context)) as f64
            / baseline.max_context as f64)
            * 100.0
    } else {
        0.0
    };

    ReplayReport {
        requests: requests.len(),
        compactions,
        recorded_cuts,
        malformed_lines,
        chars_per_token: (cpt * 100.0).round() / 100.0,
        overhead_tokens: overhead.round(),
        prices,
        actual,
        baseline,
        engine,
        cost_savings_pct: (cost_savings_pct * 10.0).round() / 10.0,
        max_context_reduction_pct: (max_context_reduction_pct * 10.0).round() / 10.0,
    }
}
