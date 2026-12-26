use crate::workflow_inventory::inside;
use serde_json::{json, Value};
use std::collections::BTreeSet;
use std::fs::{self, File};
use std::io::{BufRead, BufReader, Read};
use std::path::Path;
use std::sync::LazyLock;

use regex::Regex;

static SCRUB: LazyLock<[(Regex, &str); 3]> = LazyLock::new(|| {
    [
        (r"(?i)light[ -]?panel[ -]?", ""),
        (r"(?i)deep[ -]?mode", "the workflow"),
        (r"(?i)\bplaybook(s?)\b", "checklist${1}"),
    ]
    .map(|(pattern, replacement)| {
        (
            Regex::new(pattern).expect("fixed scrub pattern"),
            replacement,
        )
    })
});

static SKILL_HINT: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r#"(?i)(?:\.omp[/\\]+(?:\.[/\\]+)*skills|skill://)[^\s"'`<>]*"#)
        .expect("fixed skill hint pattern")
});

fn contains_skill_hint(value: &Value) -> bool {
    match value {
        Value::String(text) => SKILL_HINT.is_match(text),
        Value::Array(values) => values.iter().any(contains_skill_hint),
        Value::Object(values) => values
            .iter()
            .any(|(key, value)| SKILL_HINT.is_match(key) || contains_skill_hint(value)),
        _ => false,
    }
}

struct Blinding {
    paths: Regex,
    candidate: Regex,
}

impl Blinding {
    fn new(folder: &str, task: &str) -> Result<Self, String> {
        if folder.is_empty() || !crate::outcome_setup::slug(task) {
            return Err("expected a project directory and task slug".into());
        }
        let unc = folder.starts_with(r"\\") || folder.starts_with("//");
        let windows = folder.as_bytes().get(1) == Some(&b':') || unc;
        let pattern = if windows {
            folder
                .split(['/', '\\'])
                .filter(|part| !part.is_empty())
                .map(regex::escape)
                .collect::<Vec<_>>()
                .join(r"[/\\]+")
        } else {
            regex::escape(folder)
        };
        let prefix = if unc { r"[/\\]{2,}" } else { "" };
        Ok(Self {
            paths: Regex::new(&format!("(?i){prefix}{pattern}")).map_err(|e| e.to_string())?,
            candidate: Regex::new(&format!(r"(?i)\b{}-\d+\b", regex::escape(task)))
                .map_err(|e| e.to_string())?,
        })
    }

    fn scrub(&self, text: &str) -> String {
        let paths = self.paths.replace_all(text, "<project>");
        let mut text = self.candidate.replace_all(&paths, "<project>").into_owned();
        for (pattern, replacement) in SCRUB.iter() {
            if let std::borrow::Cow::Owned(updated) = pattern.replace_all(&text, *replacement) {
                text = updated;
            }
        }
        text
    }

    fn render(&self, reply: &str, calls: &[Value]) -> BlindedTranscript {
        let mut actions = String::new();
        for call in calls {
            let args = &call["args"];
            let name = call["name"].as_str().unwrap_or("None");
            if SKILL_HINT.is_match(name) || contains_skill_hint(args) {
                continue;
            }
            let main = ["command", "path", "pattern", "input"]
                .iter()
                .map(|field| &args[*field])
                .find(|v| truthy(v))
                .unwrap_or(args);
            let fallback;
            let text = if let Some(text) = main.as_str() {
                text
            } else {
                fallback = main.to_string();
                &fallback
            };
            if call.get("helper").is_some() {
                actions.push_str("[helper] ");
            }
            actions.push_str(&self.scrub(name).replace(['\r', '\n'], " "));
            actions.push_str(": ");
            actions.extend(self.scrub(text).chars().take(400).map(|ch| {
                if matches!(ch, '\r' | '\n') {
                    ' '
                } else {
                    ch
                }
            }));
            actions.push('\n');
        }
        if actions.is_empty() {
            actions.push('\n');
        }
        let reply = SKILL_HINT.replace_all(reply, "<skill>");
        BlindedTranscript {
            reply: self.scrub(&reply) + "\n",
            actions,
        }
    }
}

#[derive(serde::Serialize, serde::Deserialize)]
pub(crate) struct BlindedTranscript {
    pub(crate) reply: String,
    pub(crate) actions: String,
}

#[derive(Default)]
pub(crate) struct Trace {
    reply: String,
    pub(crate) cost: f64,
    pub(crate) models: BTreeSet<String>,
    pub(crate) calls: Vec<Value>,
}

fn rounded(cost: f64) -> f64 {
    format!("{cost:.4}").parse().unwrap_or(cost)
}

fn truthy(value: &Value) -> bool {
    match value {
        Value::Null => false,
        Value::Bool(value) => *value,
        Value::Number(value) => value.as_f64() != Some(0.0),
        Value::String(value) => !value.is_empty(),
        Value::Array(value) => !value.is_empty(),
        Value::Object(value) => !value.is_empty(),
    }
}

impl Trace {
    pub(crate) fn reply(&self) -> &str {
        self.reply
            .trim_matches(crate::outcome_setup::python_whitespace)
    }

    fn absorb(&mut self, message: &mut Value, helper: Option<&str>) -> Result<f64, String> {
        let model = message["model"].as_str().unwrap_or("None");
        let provider = message["provider"].as_str().unwrap_or("None");
        self.models.insert(format!("{provider}/{model}"));
        let cost = event_cost(&message["usage"]["cost"]["total"])?;
        if let Some(parts) = message.get_mut("content").and_then(Value::as_array_mut) {
            if helper.is_none() {
                self.update_reply(parts);
            }
            self.calls
                .extend(parts.iter_mut().filter_map(|part| tool_call(part, helper)));
        }
        Ok(cost)
    }

    fn update_reply(&mut self, parts: &[Value]) {
        let text = parts
            .iter()
            .filter(|part| part["type"] == "text")
            .filter_map(|part| part["text"].as_str());
        if text.clone().any(|s| {
            !s.trim_matches(crate::outcome_setup::python_whitespace)
                .is_empty()
        }) {
            self.reply.clear();
            self.reply.extend(text);
        }
    }
}

fn event_cost(amount: &Value) -> Result<f64, String> {
    if !truthy(amount) {
        return Ok(0.0);
    }
    amount
        .as_f64()
        .or_else(|| amount.as_str()?.trim().parse().ok())
        .or_else(|| amount.as_bool().map(|v| f64::from(u8::from(v))))
        .filter(|v| v.is_finite())
        .ok_or_else(|| "invalid event cost".into())
}

fn tool_call(part: &mut Value, helper: Option<&str>) -> Option<Value> {
    if !matches!(part["type"].as_str(), Some("toolCall" | "tool_use")) {
        return None;
    }
    let part = part.as_object_mut()?;
    let args = part
        .remove("arguments")
        .filter(truthy)
        .or_else(|| part.remove("input").filter(truthy))
        .unwrap_or_else(|| Value::Object(Default::default()));
    let mut call = serde_json::Map::new();
    call.insert("name".into(), part.remove("name").unwrap_or_default());
    call.insert("args".into(), args);
    if let Some(helper) = helper {
        call.insert("helper".into(), Value::String(helper.into()));
    }
    Some(Value::Object(call))
}

fn assistant_message(mut event: Value) -> Option<Value> {
    if !matches!(event["type"].as_str(), Some("message_end" | "message")) {
        return None;
    }
    let message = event.get_mut("message")?;
    (message["role"] == "assistant").then(|| message.take())
}

fn events(
    path: &Path,
    helper: Option<&str>,
    trace: &mut Trace,
    mut usage: Option<&mut Usage>,
) -> Result<(), String> {
    let file = match File::open(path) {
        Ok(file) => file,
        Err(error) if usage.is_none() && error.kind() == std::io::ErrorKind::NotFound => {
            return Ok(())
        }
        Err(error) => return Err(format!("{}: {error}", path.display())),
    };
    let mut cost = 0.0;
    for_each_event_line(path, file, |line| {
        let event = serde_json::from_str::<Value>(&String::from_utf8_lossy(line)).ok();
        if let Some(usage) = usage.as_deref_mut() {
            usage.observe(event.as_ref());
        }
        if let Some(mut message) = event.and_then(assistant_message) {
            cost += trace.absorb(&mut message, helper)?;
        }
        Ok(())
    })?;
    trace.cost = if helper.is_some() {
        rounded(trace.cost + rounded(cost))
    } else {
        rounded(cost)
    };
    Ok(())
}

fn for_each_event_line(
    path: &Path,
    file: File,
    mut visit: impl FnMut(&[u8]) -> Result<(), String>,
) -> Result<(), String> {
    let mut reader = BufReader::new(file);
    let mut line = Vec::new();
    const MAX_LINE: u64 = 32 * 1024 * 1024;
    loop {
        line.clear();
        if (&mut reader)
            .take(MAX_LINE + 1)
            .read_until(b'\n', &mut line)
            .map_err(|e| e.to_string())?
            == 0
        {
            break;
        }
        if line.len() as u64 > MAX_LINE {
            return Err(format!("{}: event line exceeds 32 MiB", path.display()));
        }
        visit(&line)?;
    }
    Ok(())
}

pub(crate) fn command(root: &Path, args: &[String]) -> Result<Value, String> {
    let (run, blinding) = match args {
        [run] => (run, None),
        [run, folder, task] => (run, Some(Blinding::new(folder, task)?)),
        _ => return Err("expected RUN_DIRECTORY [CANDIDATE_DIRECTORY TASK]".into()),
    };
    let folder = fs::canonicalize(root.join(run)).map_err(|e| e.to_string())?;
    let root = fs::canonicalize(root).map_err(|e| e.to_string())?;
    if !folder.is_dir() || !folder.starts_with(&root) {
        return Err("run directory must be within the repository".into());
    }
    let trace = read_trace(&folder, None)?;
    let rendered = blinding.map(|blind| blind.render(trace.reply(), &trace.calls));
    let mut packet = vec![
        json!(trace.reply()),
        json!(trace.cost),
        json!(trace.models),
        json!(trace.calls),
    ];
    packet.extend(rendered.map(|transcript| json!(transcript)));
    Ok(Value::Array(packet))
}

pub(crate) fn collection_trace(
    folder: &Path,
    candidate: &str,
    task: &str,
) -> Result<(Trace, BlindedTranscript), String> {
    if !folder.is_dir() {
        return Err(format!("missing run directory: {}", folder.display()));
    }
    let trace = read_trace(folder, None)?;
    let transcript = Blinding::new(candidate, task)?.render(trace.reply(), &trace.calls);
    Ok((trace, transcript))
}

fn read_trace(folder: &Path, mut usage: Option<&mut Usage>) -> Result<Trace, String> {
    let mut trace = Trace::default();
    events(
        &inside(folder, "events.jsonl")?,
        None,
        &mut trace,
        usage.as_deref_mut(),
    )?;
    for helper in helper_paths(folder)? {
        let name = helper
            .file_stem()
            .and_then(|s| s.to_str())
            .ok_or("invalid helper name")?;
        events(&helper, Some(name), &mut trace, usage.as_deref_mut())?;
    }
    Ok(trace)
}

fn helper_paths(folder: &Path) -> Result<Vec<std::path::PathBuf>, String> {
    let sessions = inside(folder, "sessions")?;
    let mut helpers = Vec::new();
    if sessions.is_dir() {
        for session in fs::read_dir(&sessions).map_err(|e| e.to_string())? {
            let session = session.map_err(|e| e.to_string())?;
            if !session.file_type().map_err(|e| e.to_string())?.is_dir() {
                continue;
            }
            for entry in fs::read_dir(session.path()).map_err(|e| e.to_string())? {
                let entry = entry.map_err(|e| e.to_string())?;
                if helper_filename(&entry.file_name())
                    && entry.file_type().map_err(|e| e.to_string())?.is_file()
                {
                    helpers.push(entry.path());
                }
            }
        }
    }
    #[cfg(windows)]
    helpers.sort_by_cached_key(|path| {
        path.components()
            .map(|part| part.as_os_str().to_string_lossy().to_lowercase())
            .collect::<Vec<_>>()
    });
    #[cfg(not(windows))]
    helpers.sort_unstable();
    Ok(helpers)
}

fn message_tokens(usage: &Value) -> Option<u64> {
    let total = if usage["totalTokens"].is_null() {
        let cache = |key| usage.get(key).map_or(Some(0), Value::as_u64);
        usage["input"]
            .as_u64()?
            .checked_add(usage["output"].as_u64()?)?
            .checked_add(cache("cacheRead")?)?
            .checked_add(cache("cacheWrite")?)?
    } else {
        usage["totalTokens"].as_u64()?
    };
    (total > 0).then_some(total)
}

struct Usage {
    retries: usize,
    denials: usize,
    tokens: Option<u64>,
}

impl Usage {
    fn observe(&mut self, event: Option<&Value>) {
        let Some(Value::Object(event)) = event else {
            self.tokens = None;
            return;
        };
        match event.get("type").and_then(Value::as_str) {
            Some("auto_retry_start" | "retry_start") => self.retries += 1,
            Some("tool_denied" | "permission_denied") => self.denials += 1,
            Some("message" | "message_end") => {
                if let Some(message) = event
                    .get("message")
                    .filter(|message| message["role"] == "assistant")
                {
                    self.tokens = self
                        .tokens
                        .and_then(|total| total.checked_add(message_tokens(&message["usage"])?));
                }
            }
            _ => (),
        }
    }
}

fn impact_confidence(reply: &str) -> Option<f64> {
    const PREFIX: &str = "DMB_CONFIDENCE=";
    let mut matches = reply
        .split([
            '\n', '\r', '\x0b', '\x0c', '\x1c', '\x1d', '\x1e', '\u{85}', '\u{2028}', '\u{2029}',
        ])
        .filter(|line| line.starts_with(PREFIX));
    let line = matches.next()?;
    if matches.next().is_some()
        || !reply
            .trim_end_matches(crate::outcome_setup::python_whitespace)
            .ends_with(line)
    {
        return None;
    }
    let value = line.strip_prefix(PREFIX)?;
    let (whole, fraction) = value
        .split_once('.')
        .map_or((value, None), |(whole, frac)| (whole, Some(frac)));
    match (whole, fraction) {
        ("0", None) => Some(0.0),
        ("1", None) => Some(1.0),
        ("1", Some(frac)) if !frac.is_empty() && frac.bytes().all(|b| b == b'0') => Some(1.0),
        ("0", Some(frac)) if !frac.is_empty() => {
            if frac.bytes().all(|b| b.is_ascii_digit()) {
                return value.parse().ok();
            }
            if frac.is_ascii() {
                return None;
            }
            let mut normalized = String::with_capacity(value.len());
            normalized.push_str("0.");
            for ch in frac.chars() {
                normalized.push(char::from(decimal_digit(ch)?));
            }
            normalized.parse().ok()
        }
        _ => None,
    }
}

fn decimal_digit(ch: char) -> Option<u8> {
    // Unicode 15.1 decimal-zero code points, matching the Python 3.13 evaluator.
    const ZERO: &[u32] = &[
        0x30, 0x660, 0x6f0, 0x7c0, 0x966, 0x9e6, 0xa66, 0xae6, 0xb66, 0xbe6, 0xc66, 0xce6, 0xd66,
        0xde6, 0xe50, 0xed0, 0xf20, 0x1040, 0x1090, 0x17e0, 0x1810, 0x1946, 0x19d0, 0x1a80, 0x1a90,
        0x1b50, 0x1bb0, 0x1c40, 0x1c50, 0xa620, 0xa8d0, 0xa900, 0xa9d0, 0xa9f0, 0xaa50, 0xabf0,
        0xff10, 0x104a0, 0x10d30, 0x11066, 0x110f0, 0x11136, 0x111d0, 0x112f0, 0x11450, 0x114d0,
        0x11650, 0x116c0, 0x11730, 0x118e0, 0x11950, 0x11c50, 0x11d50, 0x11da0, 0x11f50, 0x16a60,
        0x16ac0, 0x16b50, 0x1d7ce, 0x1d7d8, 0x1d7e2, 0x1d7ec, 0x1d7f6, 0x1e140, 0x1e2f0, 0x1e4f0,
        0x1e950, 0x1fbf0,
    ];
    let code = u32::from(ch);
    let index = ZERO.partition_point(|&zero| zero <= code).checked_sub(1)?;
    let offset = code - ZERO[index];
    (offset < 10).then(|| b'0' + offset as u8)
}

fn impact_observation(folder: &Path) -> Result<(Trace, Value), String> {
    let mut usage = Usage {
        retries: 0,
        denials: 0,
        tokens: Some(0),
    };
    let trace = read_trace(folder, Some(&mut usage))?;
    Ok((
        trace,
        json!({
            "retries": usage.retries,
            "tool_denials": usage.denials,
            "tokens": usage.tokens.filter(|total| *total > 0),
        }),
    ))
}

pub(crate) fn impact_trace(root: &Path, args: &[String]) -> Result<Value, String> {
    let [directory] = args else {
        return Err("expected RUN_DIRECTORY".into());
    };
    let (trace, usage) = impact_observation(&inside(root, directory)?)?;
    let reply = trace
        .reply
        .trim_matches(crate::outcome_setup::python_whitespace);
    Ok(json!([reply, trace.cost, trace.models, trace.calls, usage, impact_confidence(reply)]))
}

pub(crate) fn impact_result(
    folder: &Path,
    workspace: &Path,
    model: &str,
    code: i64,
) -> Result<Value, String> {
    let (trace, mut result) = impact_observation(folder)?;
    let hits = crate::outcome_audit::outside_paths(&trace.calls, &workspace.to_string_lossy());
    let reply = trace.reply.trim_matches(crate::outcome_setup::python_whitespace);
    let models_match = trace.models.len() == 1 && trace.models.contains(model);
    result["exit"] = json!(code);
    result["models"] = json!(trace.models);
    result["cost"] = json!(trace.cost);
    result["contaminated"] = json!(!hits.is_empty());
    result["confidence"] = json!(impact_confidence(reply));
    result["outside_paths"] = json!(hits);
    result["tool_calls"] = json!(trace.calls.len());
    result["helper_calls"] = json!(trace.calls.iter().filter(|c| c.get("helper").is_some()).count());
    if code != 0 || reply.is_empty() {
        result["status"] = json!("error");
    } else if !hits.is_empty() {
        result["status"] = json!("contaminated");
    } else if !models_match {
        result["status"] = json!("model_drift");
    }
    Ok(result)
}

fn normalize_judge_reply(text: &str) -> String {
    text.trim_matches(crate::outcome_setup::python_whitespace)
        .replace("\r\n", "\n")
        .replace('\r', "\n")
}

#[derive(serde::Serialize)]
pub(crate) struct JudgeObservation {
    pub(crate) meta: Value,
    pub(crate) reply: String,
    pub(crate) cost: f64,
    pub(crate) models: BTreeSet<String>,
    pub(crate) calls: Vec<Value>,
}

pub(crate) fn judge_inputs(root: &Path, args: &[String]) -> Result<Value, String> {
    let (prefix, reparse) = match args {
        [prefix] => (prefix, false),
        [prefix, flag] if flag == "--reparse" => (prefix, true),
        _ => return Err("expected RUN_PREFIX [--reparse]".into()),
    };
    load_judge_observations(root, prefix, reparse).map(|inputs| json!(inputs))
}

pub(crate) fn load_judge_observations(
    root: &Path,
    prefix: &str,
    reparse: bool,
) -> Result<[(String, JudgeObservation); 2], String> {
    if !crate::outcome_setup::slug(prefix) {
        return Err("expected a lowercase run prefix".into());
    }
    let runs = inside(root, &format!(".scratch/{prefix}-runs"))?;
    let [first, second]: [String; 2] = read_json(&runs, "judge-models.json")?;
    if first == second || first.is_empty() || second.is_empty() {
        return Err("expected two distinct judge model IDs".into());
    }
    let mut pending = Vec::new();
    let mut inputs = Vec::with_capacity(2);
    for (index, model) in [first, second].into_iter().enumerate() {
        let run = inside(&runs, &format!("judge-{}", index + 1))?;
        let meta: Value = read_json(&run, "meta.json")?;
        if !meta["pack"].as_str().is_some_and(|pack| !pack.is_empty()) {
            return Err(format!("judge-{}: missing judge pack", index + 1));
        }
        let trace = read_trace(&run, None)?;
        let path = inside(&run, "reply.md")?;
        let saved = if reparse {
            match fs::read_to_string(&path) {
                Ok(text) => Some(text),
                Err(error) if error.kind() == std::io::ErrorKind::NotFound => None,
                Err(error) => return Err(format!("{}: {error}", path.display())),
            }
        } else {
            None
        };
        let reply = match saved {
            Some(text) => normalize_judge_reply(&text),
            None => {
                let reply = normalize_judge_reply(&trace.reply);
                pending.push((
                    path,
                    crate::workflow_inventory::local_text(&format!("{reply}\n")).into_owned(),
                ));
                reply
            }
        };
        inputs.push((
            model,
            JudgeObservation {
                meta,
                reply,
                cost: trace.cost,
                models: trace.models,
                calls: trace.calls,
            },
        ));
    }
    for (path, text) in pending {
        if reparse {
            crate::workflow_inventory::write_new(&path, text.as_bytes())?;
        } else {
            dmb_core::paths::atomic_write_text(&path, &text)
                .map_err(|e| format!("{}: {e}", path.display()))?;
        }
    }
    inputs
        .try_into()
        .map_err(|_| "expected two saved judge observations".into())
}

fn read_json<T: serde::de::DeserializeOwned>(directory: &Path, name: &str) -> Result<T, String> {
    let path = inside(directory, name)?;
    let file = File::open(&path).map_err(|e| format!("{}: {e}", path.display()))?;
    serde_json::from_reader(BufReader::new(file)).map_err(|e| format!("{}: {e}", path.display()))
}

fn helper_filename(name: &std::ffi::OsStr) -> bool {
    let name = name.to_string_lossy();
    #[cfg(windows)]
    let name = name.to_ascii_lowercase();
    name.ends_with(".jsonl")
}
