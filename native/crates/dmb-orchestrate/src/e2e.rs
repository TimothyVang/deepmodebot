use crate::cli::{
    ensure_scratch_gitignore, is_symlink_or_junction, next_val, run_cmd_limited,
};
use base64::Engine as _;
use dmb_core::crypto::{sha256_file, sha256_hex};
use dmb_core::paths::{inside, norm_compare_key, real_path};
use dmb_core::process::which;
use regex::Regex;
use rusqlite::{params, Connection, OptionalExtension, TransactionBehavior};
use serde_json::{json, Map, Value};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};
use url::Url;
use uuid::Uuid;

pub const MAX_JSON_BYTES: usize = 4 * 1024 * 1024;
pub const VALID_KINDS: &[&str] = &["web", "cli", "desktop", "mobile", "api", "demo", "tool"];
pub const VALID_VIDEO_EXTS: &[&str] = &["mp4", "webm", "mov", "mkv", "gif"];
pub const MIN_VIDEO_NOTES_CHARS: usize = 24;
pub const REVIEW_LENSES: &[&str] = &[
    "intent-and-workflow",
    "layout-and-legibility",
    "state-and-continuity",
];
pub const MAX_IMAGES: usize = 24;
pub const MAX_IMAGE_BYTES: usize = 4 * 1024 * 1024;
pub const MAX_TOTAL_BYTES: usize = 24 * 1024 * 1024;
pub const MAX_PROMPT_BYTES: usize = 96 * 1024;

struct E2eRegexes {
    hex64: Regex,
    step_id: Regex,
    ascii_host: Regex,
    semver: Regex,
}

fn rx() -> &'static E2eRegexes {
    static RE: OnceLock<E2eRegexes> = OnceLock::new();
    RE.get_or_init(|| E2eRegexes {
        hex64: Regex::new(r"^[0-9a-f]{64}$").expect("valid regex"),
        step_id: Regex::new(r"^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$").expect("valid regex"),
        ascii_host: Regex::new(r"^[a-z0-9.-]+$").expect("valid regex"),
        semver: Regex::new(r"\b(\d+)\.(\d+)\.(\d+)\b").expect("valid regex"),
    })
}

fn is_reserved_name(name: &str) -> bool {
    let up = name.to_ascii_uppercase();
    if matches!(up.as_str(), "CON" | "PRN" | "AUX" | "NUL") {
        return true;
    }
    if let Some(rest) = up.strip_prefix("COM").or_else(|| up.strip_prefix("LPT")) {
        return rest.len() == 1 && rest.as_bytes()[0].is_ascii_digit();
    }
    false
}

// ============================================================================
// Part 1: Strict Evidence Boundary (evidence.py)
// ============================================================================

fn sort_value(v: &Value) -> Value {
    match v {
        Value::Object(map) => {
            let mut keys: Vec<&String> = map.keys().collect();
            keys.sort();
            let mut out = Map::new();
            for k in keys {
                out.insert(k.clone(), sort_value(&map[k]));
            }
            Value::Object(out)
        }
        Value::Array(arr) => Value::Array(arr.iter().map(sort_value).collect()),
        other => other.clone(),
    }
}

pub fn canonical_json_bytes(value: &Value) -> Result<Vec<u8>, String> {
    let sorted = sort_value(value);
    serde_json::to_vec(&sorted).map_err(|e| format!("canonical JSON error: {e}"))
}

fn check_no_duplicate_keys(text: &str) -> Result<(), String> {
    struct NoDupValue(Value);
    impl<'de> serde::Deserialize<'de> for NoDupValue {
        fn deserialize<D: serde::Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
            struct V;
            impl<'de> serde::de::Visitor<'de> for V {
                type Value = NoDupValue;
                fn expecting(&self, f: &mut std::fmt::Formatter) -> std::fmt::Result {
                    f.write_str("JSON value without duplicate keys")
                }
                fn visit_bool<E>(self, v: bool) -> Result<Self::Value, E> {
                    Ok(NoDupValue(Value::Bool(v)))
                }
                fn visit_i64<E>(self, v: i64) -> Result<Self::Value, E> {
                    Ok(NoDupValue(json!(v)))
                }
                fn visit_u64<E>(self, v: u64) -> Result<Self::Value, E> {
                    Ok(NoDupValue(json!(v)))
                }
                fn visit_f64<E: serde::de::Error>(self, v: f64) -> Result<Self::Value, E> {
                    if !v.is_finite() {
                        return Err(E::custom("non-finite float"));
                    }
                    Ok(NoDupValue(json!(v)))
                }
                fn visit_str<E>(self, v: &str) -> Result<Self::Value, E> {
                    Ok(NoDupValue(Value::String(v.to_string())))
                }
                fn visit_string<E>(self, v: String) -> Result<Self::Value, E> {
                    Ok(NoDupValue(Value::String(v)))
                }
                fn visit_unit<E>(self) -> Result<Self::Value, E> {
                    Ok(NoDupValue(Value::Null))
                }
                fn visit_seq<A: serde::de::SeqAccess<'de>>(
                    self,
                    mut seq: A,
                ) -> Result<Self::Value, A::Error> {
                    let mut out = Vec::new();
                    while let Some(elem) = seq.next_element::<NoDupValue>()? {
                        out.push(elem.0);
                    }
                    Ok(NoDupValue(Value::Array(out)))
                }
                fn visit_map<A: serde::de::MapAccess<'de>>(
                    self,
                    mut map: A,
                ) -> Result<Self::Value, A::Error> {
                    let mut out = Map::new();
                    while let Some((k, v)) = map.next_entry::<String, NoDupValue>()? {
                        if out.contains_key(&k) {
                            return Err(serde::de::Error::custom(format!("duplicate JSON key: {k}")));
                        }
                        out.insert(k, v.0);
                    }
                    Ok(NoDupValue(Value::Object(out)))
                }
            }
            deserializer.deserialize_any(V)
        }
    }
    let _: NoDupValue = serde_json::from_str(text).map_err(|e| e.to_string())?;
    Ok(())
}

pub fn parse_strict_json(data: &[u8]) -> Result<Value, String> {
    if data.len() > MAX_JSON_BYTES {
        return Err("JSON exceeds 4 MiB".to_string());
    }
    let text = std::str::from_utf8(data).map_err(|e| format!("invalid UTF-8: {e}"))?;
    check_no_duplicate_keys(text)?;
    serde_json::from_str(text).map_err(|e| format!("invalid JSON: {e}"))
}

pub fn read_strict_json(path: &Path) -> Result<Value, String> {
    let meta = fs::metadata(path)
        .map_err(|e| format!("cannot read JSON {}: {e}", path.display()))?;
    if meta.len() as usize > MAX_JSON_BYTES {
        return Err("JSON exceeds 4 MiB".to_string());
    }
    let data = fs::read(path)
        .map_err(|e| format!("cannot read JSON {}: {e}", path.display()))?;
    parse_strict_json(&data).map_err(|e| format!("cannot read JSON {}: {e}", path.display()))
}

fn is_valid_text(val: Option<&Value>, limit: usize) -> Option<&str> {
    let s = val?.as_str()?;
    if !s.is_empty() && s.len() <= limit && !s.contains('\0') {
        Some(s)
    } else {
        None
    }
}

fn is_int_in_range(val: Option<&Value>, min: i64, max: i64) -> Option<i64> {
    let v = val?;
    if v.is_boolean() {
        return None;
    }
    let n = v.as_i64()?;
    if (min..=max).contains(&n) {
        Some(n)
    } else {
        None
    }
}

pub fn origin(raw_url: &str) -> Result<String, String> {
    if raw_url.is_empty() || raw_url.len() > 8192 || raw_url.contains('\0') {
        return Err("URL must be nonempty text".to_string());
    }
    if raw_url.chars().any(char::is_whitespace) || raw_url.contains('\\') {
        return Err("only credential-free HTTP(S) URLs are allowed".to_string());
    }
    let parsed = Url::parse(raw_url).map_err(|_| "invalid URL".to_string())?;
    let scheme = parsed.scheme();
    if !matches!(scheme, "http" | "https")
        || !parsed.username().is_empty()
        || parsed.password().is_some()
    {
        return Err("only credential-free HTTP(S) URLs are allowed".to_string());
    }
    let Some(host_raw) = parsed.host_str() else {
        return Err("only credential-free HTTP(S) URLs are allowed".to_string());
    };
    let host = host_raw.to_ascii_lowercase();
    if !rx().ascii_host.is_match(&host) {
        return Err("use an ASCII DNS name or IPv4 host".to_string());
    }
    let default_port = if scheme == "https" { 443 } else { 80 };
    let port_suffix = match parsed.port() {
        Some(p) if p != default_port => format!(":{p}"),
        _ => String::new(),
    };
    Ok(format!("{scheme}://{host}{port_suffix}"))
}

pub fn validate_scenario(value: &Value) -> Result<(), String> {
    let obj = value
        .as_object()
        .ok_or_else(|| "scenario must be an object".to_string())?;
    for k in obj.keys() {
        if !matches!(
            k.as_str(),
            "schema_version" | "intent" | "allowed_origins" | "steps"
        ) {
            return Err("unknown scenario fields".to_string());
        }
    }
    if is_int_in_range(obj.get("schema_version"), 1, 1).is_none() {
        return Err("scenario version must be 1".to_string());
    }
    if is_valid_text(obj.get("intent"), 32768).is_none() {
        return Err("operator intent is required verbatim".to_string());
    }
    let origins = obj
        .get("allowed_origins")
        .and_then(Value::as_array)
        .ok_or_else(|| "allow 1..20 explicit origins".to_string())?;
    if origins.is_empty() || origins.len() > 20 {
        return Err("allow 1..20 explicit origins".to_string());
    }
    let mut origin_set = HashSet::new();
    for item in origins {
        let s = item
            .as_str()
            .ok_or_else(|| "origins must be canonical, without paths".to_string())?;
        if origin(s)? != s {
            return Err("origins must be canonical, without paths".to_string());
        }
        if !origin_set.insert(s.to_string()) {
            return Err("duplicate origins".to_string());
        }
    }

    let steps = obj
        .get("steps")
        .and_then(Value::as_array)
        .ok_or_else(|| "scenario needs 1..40 steps".to_string())?;
    if steps.is_empty() || steps.len() > 40 {
        return Err("scenario needs 1..40 steps".to_string());
    }

    let mut ids = HashSet::new();
    for step in steps {
        let s_obj = step
            .as_object()
            .ok_or_else(|| "invalid step fields".to_string())?;
        if s_obj.len() != 3
            || !s_obj.contains_key("id")
            || !s_obj.contains_key("action")
            || !s_obj.contains_key("expected")
        {
            return Err("invalid step fields".to_string());
        }
        let sid = s_obj["id"]
            .as_str()
            .ok_or_else(|| "invalid, reserved, or repeated step id".to_string())?;
        if !rx().step_id.is_match(sid)
            || is_reserved_name(sid)
            || !ids.insert(sid.to_ascii_lowercase())
        {
            return Err("invalid, reserved, or repeated step id".to_string());
        }
        let action = s_obj["action"]
            .as_object()
            .ok_or_else(|| "action must be an object".to_string())?;
        let kind = action
            .get("type")
            .and_then(Value::as_str)
            .ok_or_else(|| "action type must be text".to_string())?;
        let expected_keys: &[&str] = match kind {
            "open" => &["type", "url"],
            "click" | "check" | "uncheck" | "wait" => &["type", "selector"],
            "fill" => &["type", "selector", "text"],
            "press" => &["type", "key"],
            "pause" => &["type", "ms"],
            "scroll" => &["type", "direction", "pixels"],
            _ => return Err("unsupported action or fields".to_string()),
        };
        if action.len() != expected_keys.len()
            || !expected_keys.iter().all(|k| action.contains_key(*k))
        {
            return Err("unsupported action or fields".to_string());
        }
        for &k in expected_keys {
            if matches!(k, "type" | "ms" | "pixels") {
                continue;
            }
            let val = action[k].as_str();
            let ok = match val {
                Some(s) if k == "text" && s.is_empty() => true,
                Some(s) => !s.is_empty() && s.len() <= 8192 && !s.contains('\0'),
                None => false,
            };
            if !ok {
                return Err(format!("invalid {k}"));
            }
            if val.unwrap_or("").starts_with('-') {
                return Err(format!("option-like {k} is not allowed"));
            }
        }
        if let Some(sel) = action.get("selector").and_then(Value::as_str) {
            if sel.starts_with('@') {
                return Err(
                    "replay needs stable selectors, not transient snapshot refs".to_string(),
                );
            }
        }
        if kind == "open" {
            let u = action["url"].as_str().unwrap_or("");
            if !origin_set.contains(&origin(u)?) {
                return Err("navigation origin is not allowlisted".to_string());
            }
        }
        if kind == "pause" && is_int_in_range(action.get("ms"), 1, 5000).is_none() {
            return Err("pause must be 1..5000 ms".to_string());
        }
        if kind == "scroll" {
            let dir_ok = matches!(
                action.get("direction").and_then(Value::as_str),
                Some("up" | "down" | "left" | "right")
            );
            if !dir_ok || is_int_in_range(action.get("pixels"), 1, 2000).is_none() {
                return Err("invalid scroll".to_string());
            }
        }

        let expected = s_obj["expected"]
            .as_object()
            .ok_or_else(|| "expectations are required".to_string())?;
        if expected.is_empty()
            || !expected
                .keys()
                .all(|k| matches!(k.as_str(), "url" | "text" | "state"))
        {
            return Err("expectations are required".to_string());
        }
        let mut count = 0usize;
        if let Some(eu) = expected.get("url") {
            let s = eu
                .as_str()
                .ok_or_else(|| "expected URL is not allowlisted".to_string())?;
            if !origin_set.contains(&origin(s)?) {
                return Err("expected URL is not allowlisted".to_string());
            }
            count += 1;
        }
        for key in ["text", "state"] {
            let Some(entries_v) = expected.get(key) else {
                continue;
            };
            let entries = entries_v
                .as_array()
                .ok_or_else(|| "expectation list needs 1..8 entries".to_string())?;
            if entries.is_empty() || entries.len() > 8 {
                return Err("expectation list needs 1..8 entries".to_string());
            }
            for item in entries {
                let i_obj = item
                    .as_object()
                    .ok_or_else(|| "expectation selector required".to_string())?;
                let sel = is_valid_text(i_obj.get("selector"), 8192)
                    .ok_or_else(|| "expectation selector required".to_string())?;
                if sel.starts_with('-') || sel.starts_with('@') {
                    return Err("expectation needs a stable selector".to_string());
                }
                if key == "text" {
                    let is_eq = i_obj.len() == 2
                        && i_obj.contains_key("selector")
                        && i_obj.contains_key("equals");
                    let is_ct = i_obj.len() == 2
                        && i_obj.contains_key("selector")
                        && i_obj.contains_key("contains");
                    if !is_eq && !is_ct {
                        return Err("invalid text expectation".to_string());
                    }
                    let term = i_obj
                        .get("equals")
                        .or_else(|| i_obj.get("contains"))
                        .and_then(Value::as_str)
                        .ok_or_else(|| "invalid expected text".to_string())?;
                    if term.len() > 8192 || term.contains('\0') {
                        return Err("invalid expected text".to_string());
                    }
                    if is_ct && term.trim().is_empty() {
                        return Err(
                            "contains needs nonblank text; it would always pass".to_string(),
                        );
                    }
                } else {
                    if i_obj.len() != 3
                        || !i_obj.contains_key("selector")
                        || !i_obj.contains_key("property")
                        || !i_obj.contains_key("equals")
                        || !matches!(
                            i_obj["property"].as_str(),
                            Some("visible" | "enabled" | "checked")
                        )
                        || !i_obj["equals"].is_boolean()
                    {
                        return Err("invalid state expectation".to_string());
                    }
                }
                count += 1;
            }
        }
        if count == 0 {
            return Err("at least one assertion required".to_string());
        }
    }
    if steps[0]["action"]["type"].as_str() != Some("open") {
        return Err("first step must open an allowlisted URL".to_string());
    }
    Ok(())
}

pub fn assertion_specs(expected: &Value) -> Vec<Value> {
    let mut specs = Vec::new();
    if let Some(u) = expected.get("url") {
        specs.push(json!({"kind": "url", "equals": u}));
    }
    for kind in ["text", "state"] {
        if let Some(arr) = expected.get(kind).and_then(Value::as_array) {
            for item in arr {
                if let Some(mut obj) = item.as_object().cloned() {
                    obj.insert("kind".into(), json!(kind));
                    specs.push(Value::Object(obj));
                }
            }
        }
    }
    specs
}

pub fn assertion_passes(spec: &Value, actual: &Value) -> bool {
    if spec["kind"].as_str() == Some("state") {
        return actual.is_boolean() && actual == &spec["equals"];
    }
    let Some(act_str) = actual.as_str() else {
        return false;
    };
    if let Some(sub) = spec.get("contains").and_then(Value::as_str) {
        act_str.contains(sub)
    } else if let Some(eq) = spec.get("equals").and_then(Value::as_str) {
        act_str == eq
    } else {
        false
    }
}

pub fn contained_bundle_path(directory: &Path, relative: &str) -> Result<PathBuf, String> {
    if relative.is_empty() || relative.contains('\\') || relative.contains(':') {
        return Err("artifact path must be a literal relative POSIX path".to_string());
    }
    let parts: Vec<&str> = relative.split('/').collect();
    for part in &parts {
        if matches!(*part, "" | "." | "..")
            || part.ends_with('.')
            || part.ends_with(' ')
            || part.chars().any(|c| {
                (c as u32) < 32 || matches!(c, '<' | '>' | '"' | '|' | '?' | '*' | '#' | '%')
            })
        {
            return Err("unsafe artifact path".to_string());
        }
        let stem = part.split('.').next().unwrap_or("");
        if is_reserved_name(stem) {
            return Err("reserved artifact path".to_string());
        }
    }
    let root = real_path(directory);
    let mut cur = root.clone();
    for part in &parts {
        cur.push(part);
        if is_symlink_or_junction(&cur) {
            return Err("linked artifact paths are forbidden".to_string());
        }
    }
    let resolved = real_path(&cur);
    if !inside(&resolved, &root) || !resolved.is_file() {
        return Err("artifact is missing or escapes bundle".to_string());
    }
    Ok(resolved)
}

pub fn artifact_descriptor(directory: &Path, relative: &str) -> Result<Value, String> {
    let path = contained_bundle_path(directory, relative)?;
    let digest = sha256_file(&path).map_err(|e| e.to_string())?;
    Ok(json!({"path": relative, "sha256": digest}))
}

pub fn seal_bundle(directory: &Path, manifest: &Value) -> Result<String, String> {
    let payload = canonical_json_bytes(manifest)?;
    let digest = sha256_hex(&payload);
    let mut mf = OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(directory.join("manifest.json"))
        .map_err(|e| format!("cannot seal manifest.json: {e}"))?;
    mf.write_all(&payload).map_err(|e| e.to_string())?;
    mf.write_all(b"\n").map_err(|e| e.to_string())?;

    let mut sf = OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(directory.join("manifest.sha256"))
        .map_err(|e| format!("cannot seal manifest.sha256: {e}"))?;
    sf.write_all(format!("{digest}\n").as_bytes())
        .map_err(|e| e.to_string())?;
    Ok(digest)
}

pub fn load_bundle(directory: &Path, require_success: bool) -> Result<(Value, String), String> {
    let root = real_path(directory);
    let manifest_path = contained_bundle_path(&root, "manifest.json")?;
    let manifest = read_strict_json(&manifest_path)?;
    let m_obj = manifest
        .as_object()
        .ok_or_else(|| "manifest must be an object".to_string())?;
    let digest = sha256_hex(&canonical_json_bytes(&manifest)?);
    let seal_path = contained_bundle_path(&root, "manifest.sha256")?;
    let seal = fs::read_to_string(&seal_path)
        .map_err(|e| e.to_string())?
        .trim()
        .to_string();
    if seal != digest {
        return Err("manifest seal mismatch".to_string());
    }
    if is_int_in_range(m_obj.get("schema_version"), 1, 1).is_none() {
        return Err("unsupported manifest schema".to_string());
    }
    let state = m_obj
        .get("state")
        .and_then(Value::as_str)
        .filter(|s| matches!(*s, "passed" | "failed" | "unavailable"))
        .ok_or_else(|| "invalid capture state".to_string())?;
    let lims_ok = m_obj
        .get("limitations")
        .and_then(Value::as_array)
        .map(|a| a.iter().all(Value::is_string))
        .unwrap_or(false);
    if !lims_ok {
        return Err("limitations required".to_string());
    }

    let mut seen: HashMap<String, Value> = HashMap::new();
    let mut check_art = |item: Option<&Value>, nullable: bool, png: bool| -> Result<Option<PathBuf>, String> {
        let Some(v) = item else {
            if nullable {
                return Ok(None);
            }
            return Err("invalid artifact descriptor".to_string());
        };
        if v.is_null() {
            if nullable {
                return Ok(None);
            }
            return Err("invalid artifact descriptor".to_string());
        }
        let obj = v
            .as_object()
            .ok_or_else(|| "invalid artifact descriptor".to_string())?;
        if obj.len() != 2 || !obj.contains_key("path") || !obj.contains_key("sha256") {
            return Err("invalid artifact descriptor".to_string());
        }
        let rel = obj["path"]
            .as_str()
            .ok_or_else(|| "invalid artifact descriptor".to_string())?;
        let hash = obj["sha256"]
            .as_str()
            .filter(|h| rx().hex64.is_match(h))
            .ok_or_else(|| "invalid artifact digest".to_string())?;
        let path = contained_bundle_path(&root, rel)?;
        let folded = rel.to_ascii_lowercase();
        if let Some(prev) = seen.get(&folded) {
            if prev != v {
                return Err("aliased artifact path".to_string());
            }
        } else {
            seen.insert(folded, v.clone());
        }
        if sha256_file(&path).map_err(|e| e.to_string())? != hash {
            return Err(format!("artifact hash mismatch: {rel}"));
        }
        if png {
            let bytes = fs::read(&path).map_err(|e| e.to_string())?;
            if bytes.len() < 8 || &bytes[..8] != b"\x89PNG\r\n\x1a\n" {
                return Err("screenshot/frame is not PNG".to_string());
            }
        }
        Ok(Some(path))
    };

    let scenario_path = check_art(m_obj.get("scenario"), false, false)?.expect("checked invariant");
    let scenario = read_strict_json(&scenario_path)?;
    validate_scenario(&scenario)?;
    if m_obj.get("intent") != scenario.get("intent") {
        return Err("intent differs from pinned scenario".to_string());
    }
    let tool = m_obj
        .get("capture_tool")
        .and_then(Value::as_object)
        .ok_or_else(|| "capture tool provenance required".to_string())?;
    let tool_sha = tool
        .get("sha256")
        .and_then(Value::as_str)
        .filter(|h| rx().hex64.is_match(h))
        .ok_or_else(|| "capture tool provenance required".to_string())?;
    if is_valid_text(tool.get("browser_version"), 8192).is_none() {
        return Err("capture tool provenance required".to_string());
    }
    if let Some(src) = tool.get("source") {
        check_art(Some(src), false, false)?;
        if src.get("sha256").and_then(Value::as_str) != Some(tool_sha) {
            return Err("capture source hash mismatch".to_string());
        }
    }
    if let Some(arts) = m_obj.get("artifacts").and_then(Value::as_array) {
        for item in arts {
            check_art(Some(item), false, false)?;
        }
    }

    let target = match m_obj.get("recorded_target_id") {
        None | Some(Value::Null) => None,
        Some(v) => Some(
            is_valid_text(Some(v), 256)
                .ok_or_else(|| "invalid recorded tab identity".to_string())?
                .to_string(),
        ),
    };

    let sc_steps = scenario["steps"].as_array().expect("checked invariant");
    let steps = m_obj
        .get("steps")
        .and_then(Value::as_array)
        .ok_or_else(|| "invalid recorded steps".to_string())?;
    if steps.len() > sc_steps.len() {
        return Err("invalid recorded steps".to_string());
    }
    let allowed_origins: HashSet<String> = scenario["allowed_origins"]
        .as_array()
        .expect("checked invariant")
        .iter()
        .filter_map(|v| v.as_str().map(String::from))
        .collect();

    let mut last_end = 0i64;
    for (step, original) in steps.iter().zip(sc_steps.iter()) {
        let s_obj = step
            .as_object()
            .ok_or_else(|| "step differs from pinned scenario".to_string())?;
        for k in ["id", "action", "expected"] {
            if s_obj.get(k) != original.get(k) {
                return Err("step differs from pinned scenario".to_string());
            }
        }
        let st = s_obj
            .get("status")
            .and_then(Value::as_str)
            .filter(|s| matches!(*s, "passed" | "failed"))
            .ok_or_else(|| "invalid step status".to_string())?;
        let started_ms = is_int_in_range(s_obj.get("started_ms"), last_end, 3_600_000)
            .ok_or_else(|| "invalid step timing".to_string())?;
        let ended_ms = is_int_in_range(s_obj.get("ended_ms"), started_ms, 3_600_000)
            .ok_or_else(|| "invalid step timing".to_string())?;
        last_end = ended_ms;
        let complete = st == "passed";
        check_art(s_obj.get("screenshot"), !complete, true)?;
        check_art(s_obj.get("snapshot"), !complete, false)?;
        let obs = s_obj
            .get("observations")
            .and_then(Value::as_object)
            .ok_or_else(|| "step observations required".to_string())?;
        if complete {
            let tid_ok = target.as_deref().is_some()
                && obs.get("target_id").and_then(Value::as_str) == target.as_deref();
            if !tid_ok {
                return Err("step differs from recorded tab".to_string());
            }
            let errs_empty = obs
                .get("errors")
                .and_then(Value::as_array)
                .map(|a| a.is_empty())
                .unwrap_or(true);
            let url_ok = obs
                .get("url")
                .and_then(Value::as_str)
                .and_then(|u| origin(u).ok())
                .map(|o| allowed_origins.contains(&o))
                .unwrap_or(false);
            if !errs_empty || !url_ok {
                return Err("passed step has errors or disallowed URL".to_string());
            }
            let assertions = obs
                .get("assertions")
                .and_then(Value::as_array)
                .ok_or_else(|| "incomplete assertions".to_string())?;
            let specs = assertion_specs(&original["expected"]);
            if assertions.len() != specs.len() {
                return Err("incomplete assertions".to_string());
            }
            for (row, spec) in assertions.iter().zip(specs.iter()) {
                let r_obj = row
                    .as_object()
                    .ok_or_else(|| "passed step contains a failed assertion".to_string())?;
                if r_obj.get("expected") != Some(spec)
                    || r_obj.get("passed") != Some(&Value::Bool(true))
                    || !assertion_passes(spec, r_obj.get("actual").unwrap_or(&Value::Null))
                {
                    return Err("passed step contains a failed assertion".to_string());
                }
            }
        }
    }

    let video = check_art(m_obj.get("video"), state != "passed", false)?;
    if let Some(ref vp) = video {
        if fs::metadata(vp).map(|m| m.len()).unwrap_or(0) == 0 {
            return Err("empty video".to_string());
        }
    }

    let frames = m_obj
        .get("frames")
        .and_then(Value::as_array)
        .ok_or_else(|| "invalid timeline".to_string())?;
    if frames.len() > 60 {
        return Err("invalid timeline".to_string());
    }
    let sampling = m_obj
        .get("sampling")
        .and_then(Value::as_object)
        .ok_or_else(|| "invalid timeline".to_string())?;
    if sampling.get("method").and_then(Value::as_str) != Some("uniform")
        || !matches!(
            sampling.get("coverage").and_then(Value::as_str),
            Some("complete" | "incomplete")
        )
    {
        return Err("invalid sampling method".to_string());
    }
    let interval_ms = is_int_in_range(sampling.get("interval_ms"), 1, 3_600_000)
        .ok_or_else(|| "invalid sampling bounds".to_string())?;
    let duration_ms = is_int_in_range(sampling.get("duration_ms"), 0, 3_600_000)
        .ok_or_else(|| "invalid sampling bounds".to_string())?;
    let max_frames = is_int_in_range(sampling.get("max_frames"), 1, 60)
        .ok_or_else(|| "invalid sampling bounds".to_string())?;

    let mut times = Vec::new();
    for frame in frames {
        let f_obj = frame
            .as_object()
            .ok_or_else(|| "invalid frame timestamp".to_string())?;
        let at_ms = is_int_in_range(f_obj.get("at_ms"), 0, duration_ms)
            .ok_or_else(|| "invalid frame timestamp".to_string())?;
        check_art(f_obj.get("image"), false, true)?;
        times.push(at_ms);
    }
    let mut sorted_unique = times.clone();
    sorted_unique.sort_unstable();
    sorted_unique.dedup();
    if times != sorted_unique || times.len() > max_frames as usize {
        return Err("duplicate or excessive frames".to_string());
    }
    if sampling["coverage"].as_str() == Some("complete") {
        let planned_count = (duration_ms + interval_ms - 1) / interval_ms;
        if planned_count > max_frames {
            return Err("sampling schedule exceeds frame cap".to_string());
        }
        let expected_times: Vec<i64> = (0..duration_ms).step_by(interval_ms as usize).collect();
        if video.is_none() || duration_ms <= 0 || times != expected_times {
            return Err("incomplete timeline sampling".to_string());
        }
    }
    if state == "passed" {
        if steps.len() != sc_steps.len()
            || !steps.iter().all(|s| s["status"].as_str() == Some("passed"))
            || sampling["coverage"].as_str() != Some("complete")
            || frames.is_empty()
        {
            return Err("passed bundle is incomplete".to_string());
        }
    }
    if require_success && state != "passed" {
        return Err(format!("capture did not pass: {state}"));
    }
    Ok((manifest, digest))
}

// ============================================================================
// Part 2: Design Export (design.py)
// ============================================================================

fn safe_xml_text(value: &Value) -> String {
    let raw = match value {
        Value::String(s) => s.clone(),
        other => serde_json::to_string(&sort_value(other)).unwrap_or_default(),
    };
    let mut out = String::with_capacity(raw.len());
    for c in raw.chars() {
        let cp = c as u32;
        if matches!(c, '\t' | '\n' | '\r')
            || (32..=0xD7FF).contains(&cp)
            || (0xE000..=0xFFFD).contains(&cp)
            || (0x10000..=0x10FFFF).contains(&cp)
        {
            out.push(c);
        } else {
            out.push_str(&format!("\\u{cp:04x}"));
        }
    }
    out
}

fn xml_escape(s: &str) -> String {
    s.replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;")
        .replace('"', "&quot;")
        .replace('\'', "&#x27;")
}

fn brief_val(value: &Value, limit: usize) -> String {
    let text = safe_xml_text(value)
        .split_whitespace()
        .collect::<Vec<_>>()
        .join(" ");
    if text.chars().count() <= limit {
        text
    } else {
        let p: String = text.chars().take(limit.saturating_sub(3)).collect();
        format!("{p}...")
    }
}

fn wrap_text(text: &str, width: usize) -> Vec<String> {
    let mut lines = Vec::new();
    let mut cur = String::new();
    for word in text.split_whitespace() {
        if cur.is_empty() {
            cur.push_str(word);
        } else if cur.len() + 1 + word.len() <= width {
            cur.push(' ');
            cur.push_str(word);
        } else {
            lines.push(std::mem::take(&mut cur));
            cur.push_str(word);
        }
    }
    if !cur.is_empty() {
        lines.push(cur);
    }
    lines
}

fn mermaid_escape(value: &Value) -> String {
    brief_val(value, 170)
        .chars()
        .map(|c| {
            if c.is_ascii() && (c.is_ascii_alphanumeric() || c == ' ') {
                c.to_string()
            } else {
                format!("#{};", c as u32)
            }
        })
        .collect()
}

fn render_design_svg(manifest: &Value, digest: &str, links: &[Value], assets_root: &Path) -> String {
    let intent_str = format!("Intent: {}", safe_xml_text(&manifest["intent"]));
    let mut intent_lines = wrap_text(&intent_str, 95);
    if intent_lines.is_empty() {
        intent_lines.push("Intent:".to_string());
    }
    let steps = manifest["steps"].as_array().cloned().unwrap_or_default();
    let top = 140 + 22 * intent_lines.len();
    let height = top + 380 * steps.len() + 60;
    let mut out = format!(
        r#"<svg xmlns="http://www.w3.org/2000/svg" width="1080" height="{height}" viewBox="0 0 1080 {height}" role="img">"#
    );
    out.push_str("<title>Recorded workflow evidence index</title>");
    out.push_str("<desc>Observed recorder results, not a prospective design or a Penpot-authored file. Cards contain abbreviated previews; index.html preserves full intent and observations.</desc>");
    out.push_str(&format!(r##"<rect width="1080" height="{height}" fill="#f5f7fa" />"##));
    let push_text = |buf: &mut String, x: usize, y: usize, val: &str, size: usize, color: &str| {
        buf.push_str(&format!(
            r#"<text x="{x}" y="{y}" font-family="sans-serif" font-size="{size}" fill="{color}">{}</text>"#,
            xml_escape(val)
        ));
    };
    push_text(&mut out, 48, 44, "Recorded workflow", 28, "#243247");
    push_text(
        &mut out,
        48,
        72,
        &format!(
            "Recorder state: {} | Evidence index, not a design proposal",
            manifest["state"].as_str().unwrap_or("")
        ),
        16,
        "#243247",
    );
    push_text(&mut out, 48, 99, &format!("Bundle SHA-256: {digest}"), 13, "#243247");
    for (row, line) in intent_lines.iter().enumerate() {
        push_text(&mut out, 48, 130 + row * 22, line, 16, "#243247");
    }
    for (idx, (step, arts)) in steps.iter().zip(links.iter()).enumerate() {
        let y = top + idx * 380;
        out.push_str(&format!(r#"<g id="step-{}">"#, idx + 1));
        out.push_str(&format!(
            r##"<rect x="48" y="{y}" width="984" height="350" rx="8" fill="#ffffff" stroke="#8290a3" />"##
        ));
        push_text(
            &mut out,
            68,
            y + 30,
            &format!(
                "{}. {} | {}",
                idx + 1,
                brief_val(&step["id"], 70),
                step["status"].as_str().unwrap_or("")
            ),
            20,
            "#243247",
        );
        let mut row = y + 59;
        for (label, val) in [
            ("Action", &step["action"]),
            ("Expected", &step["expected"]),
            ("Recorded observation", &step["observations"]),
        ] {
            for line in wrap_text(&format!("{label}: {}", brief_val(val, 170)), 48) {
                push_text(&mut out, 68, row, &line, 14, "#243247");
                row += 19;
            }
            row += 6;
        }
        push_text(
            &mut out,
            68,
            y + 312,
            &format!(
                "Recorded interval: {} to {} ms",
                step["started_ms"], step["ended_ms"]
            ),
            14,
            "#243247",
        );
        out.push_str(&format!(r#"<a href="index.html#step-{}">"#, idx + 1));
        push_text(&mut out, 68, y + 336, "Full observation and evidence", 16, "#174ea6");
        out.push_str("</a>");
        if let Some(rel) = arts["screenshot"].as_str() {
            if let Ok(bytes) = fs::read(assets_root.join(rel)) {
                let b64 = base64::engine::general_purpose::STANDARD.encode(bytes);
                push_text(&mut out, 548, y + 57, "Observed screenshot", 14, "#243247");
                out.push_str(&format!(
                    r#"<image x="548" y="{}" width="464" height="261" preserveAspectRatio="xMidYMid meet" href="data:image/png;base64,{b64}" />"#,
                    y + 68
                ));
            }
        } else {
            push_text(&mut out, 548, y + 80, "Screenshot unavailable", 16, "#8b241c");
        }
        out.push_str("</g>");
        if idx + 1 < links.len() {
            out.push_str(&format!(
                r##"<path d="M 540 {} v 24 m -5 -6 l 5 6 l 5 -6" stroke="#53647c" fill="none" stroke-width="2" />"##,
                y + 350
            ));
        }
    }
    push_text(
        &mut out,
        48,
        height - 20,
        "Previews abbreviated. Arrows show recording order, not proven causality.",
        14,
        "#243247",
    );
    out.push_str("</svg>\n");
    out
}

fn render_design_mmd(manifest: &Value) -> String {
    let mut lines = vec![
        "flowchart TD".to_string(),
        "  accTitle: Recorded workflow evidence index".to_string(),
        "  accDescr: Recording order, not a prospective design or proof of causality.".to_string(),
        format!(r#"  intent["Intent: {}"]"#, mermaid_escape(&manifest["intent"])),
    ];
    if let Some(steps) = manifest["steps"].as_array() {
        for (idx, step) in steps.iter().enumerate() {
            let n = idx + 1;
            let label = format!(
                "{n}. {} | {} | Action: {}",
                step["id"].as_str().unwrap_or(""),
                step["status"].as_str().unwrap_or(""),
                brief_val(&step["action"], 60)
            );
            lines.push(format!(r#"  step{n}["{}"]"#, mermaid_escape(&json!(label))));
            let prev = if n == 1 {
                "intent".to_string()
            } else {
                format!("step{}", n - 1)
            };
            lines.push(format!("  {prev} --> step{n}"));
            lines.push(format!(
                r#"  click step{n} "index.html#step-{n}" "Full recorded evidence""#
            ));
        }
    }
    lines.join("\n") + "\n"
}

fn render_design_index(
    manifest: &Value,
    digest: &str,
    links: &[Value],
    video: Option<&str>,
    frames: &[Value],
) -> String {
    let esc = |v: &Value| xml_escape(&safe_xml_text(v));
    let mut parts = vec![
        r#"<!doctype html><html lang="en"><meta charset="utf-8">"#.to_string(),
        r#"<meta name="viewport" content="width=device-width,initial-scale=1">"#.to_string(),
        r#"<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; base-uri 'none'">"#.to_string(),
        "<title>Recorded workflow evidence</title><style>".to_string(),
        "body{font:17px/1.5 system-ui,sans-serif;color:#243247;background:#f5f7fa;max-width:1080px;margin:auto;padding:24px}a{color:#174ea6}section{background:white;border:1px solid #8290a3;margin:24px 0;padding:24px}pre{white-space:pre-wrap;overflow-wrap:anywhere}img,video{max-width:100%;height:auto}a:focus-visible{outline:3px solid #174ea6}code{overflow-wrap:anywhere}".to_string(),
        "</style><main><h1>Recorded workflow evidence</h1>".to_string(),
        "<p>This is an index of recorder observations, not a prospective design, independent acceptance, or proof that Penpot imported anything.</p>".to_string(),
        format!("<p>Recorder state: <strong>{}</strong></p>", esc(&manifest["state"])),
        format!("<p>Source bundle SHA-256: <code>{digest}</code></p>"),
        format!("<h2>Original user intent</h2><pre>{}</pre>", esc(&manifest["intent"])),
        r#"<p><a href="workflow.svg">Editable SVG</a> | <a href="workflow.mmd">Mermaid source</a> | <a href="design.json">Export provenance and hashes</a></p>"#.to_string(),
        format!("<h2>Capture limitations</h2><pre>{}</pre>", esc(&manifest["limitations"])),
        format!("<h2>Frame sampling</h2><pre>{}</pre>", esc(&manifest["sampling"])),
    ];
    if let Some(v) = video {
        parts.push(format!(
            r#"<h2>Recorded video</h2><video controls preload="metadata" src="{v}"></video><p><a href="{v}">Original video bytes</a></p>"#
        ));
    } else {
        parts.push("<p>Video unavailable in the source capture.</p>".to_string());
    }
    if let Some(steps) = manifest["steps"].as_array() {
        for (idx, (step, arts)) in steps.iter().zip(links.iter()).enumerate() {
            let n = idx + 1;
            parts.push(format!(
                r#"<section id="step-{n}"><h2>{n}. {} ({})</h2>"#,
                esc(&step["id"]),
                esc(&step["status"])
            ));
            for (label, field) in [
                ("Operator action", "action"),
                ("Operator expectation", "expected"),
                ("Actual recorder observations", "observations"),
            ] {
                parts.push(format!("<h3>{label}</h3><pre>{}</pre>", esc(&step[field])));
            }
            parts.push(format!(
                "<p>Recorded interval: {} to {} ms.</p>",
                esc(&step["started_ms"]),
                esc(&step["ended_ms"])
            ));
            if let Some(path) = arts["screenshot"].as_str() {
                parts.push(format!(
                    r#"<a href="{path}"><img loading="lazy" src="{path}" alt="Recorded screenshot for step {n}"></a>"#
                ));
            } else {
                parts.push("<p>Screenshot unavailable. This step has incomplete visual evidence.</p>".to_string());
            }
            if let Some(snap) = arts["snapshot"].as_str() {
                parts.push(format!(r#"<p><a href="{snap}">Recorded textual snapshot</a></p>"#));
            }
            parts.push("</section>".to_string());
        }
    }
    parts.push("<h2>Sampled video frames</h2><p>Samples are not continuous semantic video review.</p>".to_string());
    for frame in frames {
        let p = frame["path"].as_str().unwrap_or("");
        parts.push(format!(
            r#"<figure><a href="{p}"><img loading="lazy" src="{p}" alt="Video frame at {} ms"></a><figcaption>{} ms</figcaption></figure>"#,
            esc(&frame["at_ms"]),
            esc(&frame["at_ms"])
        ));
    }
    parts.push("</main></html>\n".to_string());
    parts.join("\n")
}

pub fn export_design_bundle(directory: &Path, output: &Path) -> Result<Value, String> {
    let source = real_path(directory);
    let target = real_path(output);
    if norm_compare_key(&source) == norm_compare_key(&target)
        || inside(&target, &source)
        || inside(&source, &target)
    {
        return Err("design output must be outside and disjoint from the source bundle".to_string());
    }
    if target.exists() {
        return Err("design output must be a new directory".to_string());
    }
    let (manifest, digest) = load_bundle(&source, false)?;
    fs::create_dir(&target).map_err(|e| e.to_string())?;

    let work = (|| -> Result<Value, String> {
        fs::create_dir(target.join("assets")).map_err(|e| e.to_string())?;
        let mut copies: BTreeMap<String, Value> = BTreeMap::new();
        let mut copy_art = |art: Option<&Value>, kind: &str| -> Result<Option<String>, String> {
            let Some(a) = art else {
                return Ok(None);
            };
            if a.is_null() {
                return Ok(None);
            }
            let rel_src = a["path"]
                .as_str()
                .ok_or_else(|| "invalid artifact".to_string())?;
            let expected_sha = a["sha256"]
                .as_str()
                .ok_or_else(|| "invalid artifact".to_string())?;
            let mut suffix = Path::new(rel_src)
                .extension()
                .and_then(|e| e.to_str())
                .map(|s| format!(".{}", s.to_ascii_lowercase()))
                .unwrap_or_default();
            if kind == "image" && !matches!(suffix.as_str(), ".png" | ".jpg" | ".jpeg" | ".webp") {
                return Err("design images must be inert raster artifacts".to_string());
            }
            if kind == "video" && !matches!(suffix.as_str(), ".webm" | ".mp4") {
                return Err("design video must be webm or mp4".to_string());
            }
            if kind == "snapshot" {
                suffix = ".txt".to_string();
            }
            let relative = format!("assets/{expected_sha}{suffix}");
            let original = real_path(&source.join(rel_src));
            if !inside(&original, &source) {
                return Err("source artifact escapes bundle".to_string());
            }
            if !copies.contains_key(&relative) {
                let dest = target.join(&relative);
                fs::copy(&original, &dest).map_err(|e| e.to_string())?;
                if sha256_file(&dest).map_err(|e| e.to_string())? != expected_sha {
                    return Err("source artifact changed during export".to_string());
                }
                copies.insert(
                    relative.clone(),
                    json!({"path": relative, "sha256": expected_sha}),
                );
            }
            Ok(Some(relative))
        };

        let mut links = Vec::new();
        if let Some(steps) = manifest["steps"].as_array() {
            for step in steps {
                let sc = copy_art(step.get("screenshot"), "image")?;
                let sn = copy_art(step.get("snapshot"), "snapshot")?;
                links.push(json!({"screenshot": sc, "snapshot": sn}));
            }
        }
        let video = copy_art(manifest.get("video"), "video")?;
        let mut frames = Vec::new();
        if let Some(f_arr) = manifest["frames"].as_array() {
            for frame in f_arr {
                let fp = copy_art(frame.get("image"), "image")?;
                frames.push(json!({"at_ms": frame["at_ms"], "path": fp}));
            }
        }

        let outputs = [
            ("workflow.svg", render_design_svg(&manifest, &digest, &links, &target)),
            ("workflow.mmd", render_design_mmd(&manifest)),
            (
                "index.html",
                render_design_index(&manifest, &digest, &links, video.as_deref(), &frames),
            ),
        ];
        for (name, content) in &outputs {
            fs::write(target.join(name), content).map_err(|e| e.to_string())?;
        }
        let (_, after) = load_bundle(&source, false)?;
        if after != digest {
            return Err("source bundle changed during export".to_string());
        }

        let mut artifacts: Vec<Value> = copies.into_values().collect();
        for (name, _) in &outputs {
            let h = sha256_file(&target.join(name)).map_err(|e| e.to_string())?;
            artifacts.push(json!({"path": name, "sha256": h}));
        }
        let step_reports: Vec<Value> = manifest["steps"]
            .as_array()
            .expect("checked invariant")
            .iter()
            .zip(links.iter())
            .enumerate()
            .map(|(i, (step, link))| {
                json!({
                    "id": step["id"],
                    "index": format!("index.html#step-{}", i + 1),
                    "screenshot": link["screenshot"],
                    "snapshot": link["snapshot"],
                })
            })
            .collect();
        let report = json!({
            "schema_version": 1,
            "kind": "recorded-workflow-index",
            "source_bundle_sha256": digest,
            "source_state": manifest["state"],
            "intent": manifest["intent"],
            "penpot_import": "not-attempted",
            "steps": step_reports,
            "artifacts": artifacts,
            "limitations": [
                "Diagram previews are abbreviated; index.html retains full text.",
                "Diagram arrows show recorded order, not proven causality.",
                "SVG links and Mermaid click links depend on the importing renderer.",
                "No Penpot creation, import, round-trip, or visual acceptance is claimed.",
            ],
        });
        fs::write(
            target.join("design.json"),
            format!("{}\n", serde_json::to_string_pretty(&report).unwrap_or_default()),
        )
        .map_err(|e| e.to_string())?;
        Ok(report)
    })();

    if work.is_err() {
        let _ = fs::remove_dir_all(&target);
    }
    work
}

// ============================================================================
// Part 3: Rehearsal Gate (SQLite WAL + REHEARSAL.md)
// ============================================================================

fn safe_rehearsal_slug(slug: &str) -> Result<String, String> {
    let clean: String = slug
        .trim()
        .to_ascii_lowercase()
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || matches!(*c, '-' | '_'))
        .collect();
    if clean.is_empty() {
        return Err(format!("invalid slug: {slug:?}"));
    }
    Ok(clean)
}

fn rehearsal_slug_dir(root: &Path, slug: &str) -> Result<PathBuf, String> {
    let resolved_root = real_path(root);
    let scratch = ensure_scratch_gitignore(&resolved_root)?;
    let clean = safe_rehearsal_slug(slug)?;
    let d = scratch.join("e2e").join(clean);
    fs::create_dir_all(&d).map_err(|e| e.to_string())?;
    Ok(d)
}

fn rehearsal_db_path(root: &Path, slug: &str) -> Result<PathBuf, String> {
    let p = rehearsal_slug_dir(root, slug)?.join("rehearsal.db");
    if is_symlink_or_junction(&p) {
        return Err(format!("refusing symlinked rehearsal DB: {}", p.display()));
    }
    Ok(p)
}

fn connect_rehearsal(db_file: &Path) -> Result<Connection, String> {
    let conn = Connection::open(db_file).map_err(|e| e.to_string())?;
    conn.busy_timeout(Duration::from_millis(5000))
        .map_err(|e| e.to_string())?;
    conn.execute_batch(
        "PRAGMA journal_mode=WAL;
         PRAGMA synchronous=NORMAL;
         PRAGMA foreign_keys=ON;
         PRAGMA busy_timeout=5000;
         CREATE TABLE IF NOT EXISTS workflows (
             slug TEXT PRIMARY KEY,
             app_name TEXT NOT NULL,
             target_kind TEXT NOT NULL,
             intent TEXT NOT NULL,
             beats_json TEXT NOT NULL,
             standard_json TEXT NOT NULL,
             approved_by_user INTEGER NOT NULL DEFAULT 0,
             approved_at REAL,
             approval_note TEXT NOT NULL DEFAULT '',
             max_rounds INTEGER NOT NULL DEFAULT 25,
             created_at REAL NOT NULL
         );
         CREATE TABLE IF NOT EXISTS rehearsals (
             id INTEGER PRIMARY KEY AUTOINCREMENT,
             slug TEXT NOT NULL,
             version INTEGER NOT NULL,
             video_path TEXT NOT NULL,
             video_sha256 TEXT NOT NULL,
             video_bytes INTEGER NOT NULL,
             video_duration_sec REAL NOT NULL,
             desktop_width INTEGER NOT NULL DEFAULT 1440,
             mobile_width INTEGER NOT NULL DEFAULT 390,
             beats_covered_json TEXT NOT NULL,
             automated_gate_ok INTEGER NOT NULL DEFAULT 0,
             watched_full_video INTEGER NOT NULL DEFAULT 0,
             video_notes TEXT NOT NULL DEFAULT '',
             critic_verdict TEXT NOT NULL DEFAULT 'revise',
             open_p0_p1 INTEGER NOT NULL DEFAULT 0,
             critic_notes TEXT NOT NULL DEFAULT '',
             passed INTEGER NOT NULL DEFAULT 0,
             provenance_receipt TEXT NOT NULL DEFAULT '',
             compared_refs_json TEXT NOT NULL DEFAULT '[]',
             created_at REAL NOT NULL,
             UNIQUE(slug, version),
             FOREIGN KEY(slug) REFERENCES workflows(slug) ON DELETE CASCADE
         );",
    )
    .map_err(|e| e.to_string())?;
    Ok(conn)
}

fn hash_repo_file(
    root: &Path,
    rel_path: &str,
    require_video: bool,
) -> Result<(String, String, u64), String> {
    let resolved_root = real_path(root);
    let raw = Path::new(rel_path);
    if raw.is_absolute() {
        return Err(format!("path must be repo-relative: {rel_path:?}"));
    }
    let candidate = resolved_root.join(raw);
    if is_symlink_or_junction(&candidate) {
        return Err(format!("refusing symlinked file: {}", candidate.display()));
    }
    let resolved = real_path(&candidate);
    if !inside(&resolved, &resolved_root) {
        return Err(format!("path escapes project root: {rel_path:?}"));
    }
    if !resolved.is_file() {
        return Err(format!("file not found: {}", resolved.display()));
    }
    if require_video {
        let ext = resolved
            .extension()
            .and_then(|e| e.to_str())
            .map(|s| s.to_ascii_lowercase())
            .unwrap_or_default();
        if !VALID_VIDEO_EXTS.contains(&ext.as_str()) {
            return Err(format!(
                "video must be one of {VALID_VIDEO_EXTS:?}, got '.{ext}'"
            ));
        }
    }
    let size = fs::metadata(&resolved).map_err(|e| e.to_string())?.len();
    if size == 0 {
        return Err(format!("file is empty (0 bytes): {}", resolved.display()));
    }
    let digest = sha256_file(&resolved).map_err(|e| e.to_string())?;
    let rel = resolved
        .strip_prefix(&resolved_root)
        .unwrap_or(&resolved)
        .to_string_lossy()
        .replace('\\', "/");
    Ok((rel, digest, size))
}

fn valid_provenance_receipt(receipt: &str, required_producer: &str) -> bool {
    let clean = receipt.trim();
    let Some((prod, job_id)) = clean.split_once(':') else {
        return false;
    };
    let p = prod.trim().to_ascii_lowercase();
    let j = job_id.trim().to_ascii_lowercase();
    if p.is_empty()
        || matches!(
            p.as_str(),
            "local" | "mock" | "fake" | "primitive" | "primitives" | "blender-primitives" | "none"
        )
    {
        return false;
    }
    if j.len() < 4 || matches!(j.as_str(), "none" | "null" | "local" | "mock" | "fake" | "todo" | "0")
    {
        return false;
    }
    if !required_producer.is_empty() && p != required_producer.trim().to_ascii_lowercase() {
        return false;
    }
    true
}

fn now_f64() -> f64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs_f64())
        .unwrap_or(0.0)
}

#[allow(clippy::too_many_arguments)]
pub fn rehearsal_init(
    root: &Path,
    slug: &str,
    app_name: &str,
    target_kind: &str,
    intent: &str,
    beats: &[String],
    references: &[String],
    required_producer: &str,
    max_rounds: i64,
) -> Result<Value, String> {
    if !VALID_KINDS.contains(&target_kind) {
        return Err(format!(
            "invalid kind {target_kind:?}; expected one of {VALID_KINDS:?}"
        ));
    }
    let clean_beats: Vec<String> = beats
        .iter()
        .map(|b| b.trim().to_string())
        .filter(|b| !b.is_empty())
        .collect();
    if clean_beats.is_empty() {
        return Err("beats must contain at least one workflow step".to_string());
    }
    if intent.trim().is_empty() {
        return Err("intent must be non-empty".to_string());
    }
    let clean_slug = safe_rehearsal_slug(slug)?;
    let dbf = rehearsal_db_path(root, &clean_slug)?;
    let mut locked_refs = BTreeMap::new();
    for raw in references {
        if !raw.trim().is_empty() {
            let (rel, sha, _) = hash_repo_file(root, raw.trim(), false)?;
            locked_refs.insert(rel, sha);
        }
    }
    let mut std_obj = json!({
        "require_user_approval": true,
        "require_full_video": true,
        "require_collective_video_review": true,
        "require_fresh_eye_critic": true,
        "viewports": ["1440x900", "390x844"],
    });
    if !locked_refs.is_empty() {
        std_obj["locked_references"] = json!(locked_refs);
    }
    if !required_producer.trim().is_empty() {
        std_obj["required_producer"] = json!(required_producer.trim());
    }
    let mut conn = connect_rehearsal(&dbf)?;
    let tx = conn
        .transaction_with_behavior(TransactionBehavior::Immediate)
        .map_err(|e| e.to_string())?;
    tx.execute(
        "INSERT INTO workflows(slug, app_name, target_kind, intent, beats_json, standard_json, approved_by_user, max_rounds, created_at)
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, 0, ?7, ?8)
         ON CONFLICT(slug) DO UPDATE SET
             app_name=excluded.app_name,
             target_kind=excluded.target_kind,
             intent=excluded.intent,
             beats_json=excluded.beats_json,
             standard_json=excluded.standard_json,
             approved_by_user=0,
             approved_at=NULL,
             approval_note='',
             max_rounds=excluded.max_rounds",
        params![
            clean_slug,
            app_name.trim(),
            target_kind,
            intent.trim(),
            serde_json::to_string(&clean_beats).unwrap_or_default(),
            serde_json::to_string(&std_obj).unwrap_or_default(),
            max_rounds.max(1),
            now_f64(),
        ],
    )
    .map_err(|e| e.to_string())?;
    tx.execute("DELETE FROM rehearsals WHERE slug = ?1", params![clean_slug])
        .map_err(|e| e.to_string())?;
    tx.commit().map_err(|e| e.to_string())?;
    drop(conn);
    let md_path = render_rehearsal_md(root, &clean_slug)?;
    Ok(json!({
        "slug": clean_slug,
        "db": dbf.to_string_lossy().to_string(),
        "rehearsal_md": md_path.to_string_lossy().to_string(),
        "approved_by_user": false,
        "beats": clean_beats,
    }))
}

pub fn rehearsal_approve(root: &Path, slug: &str, note: &str) -> Result<Value, String> {
    if note.trim().len() < 4 {
        return Err("approval note must describe the user confirmation".to_string());
    }
    let clean_slug = safe_rehearsal_slug(slug)?;
    let dbf = rehearsal_db_path(root, &clean_slug)?;
    let conn = connect_rehearsal(&dbf)?;
    let updated = conn
        .execute(
            "UPDATE workflows SET approved_by_user = 1, approved_at = ?1, approval_note = ?2 WHERE slug = ?3",
            params![now_f64(), note.trim(), clean_slug],
        )
        .map_err(|e| e.to_string())?;
    if updated == 0 {
        return Err(format!("workflow {clean_slug:?} not found; run init first"));
    }
    drop(conn);
    let md_path = render_rehearsal_md(root, &clean_slug)?;
    Ok(json!({
        "slug": clean_slug,
        "approved_by_user": true,
        "approval_note": note.trim(),
        "rehearsal_md": md_path.to_string_lossy().to_string(),
    }))
}

#[allow(clippy::too_many_arguments)]
pub fn rehearsal_record_run(
    root: &Path,
    slug: &str,
    video_rel: &str,
    duration_sec: f64,
    beats_covered: &[String],
    desktop_width: i64,
    mobile_width: i64,
    auto_gate_ok: bool,
    watched_full_video: bool,
    video_notes: &str,
    critic_verdict: &str,
    open_p0_p1: i64,
    critic_notes: &str,
    provenance_receipt: &str,
    compared_references: &[String],
) -> Result<Value, String> {
    if !matches!(critic_verdict, "approve" | "revise") {
        return Err("critic_verdict must be 'approve' or 'revise'".to_string());
    }
    if duration_sec <= 0.0 || !duration_sec.is_finite() {
        return Err("duration_sec must be > 0".to_string());
    }
    let clean_slug = safe_rehearsal_slug(slug)?;
    let dbf = rehearsal_db_path(root, &clean_slug)?;
    let (norm_video, digest, size) = hash_repo_file(root, video_rel, true)?;
    let covered: Vec<String> = beats_covered
        .iter()
        .map(|b| b.trim().to_string())
        .filter(|b| !b.is_empty())
        .collect();

    let mut comp_set = BTreeSet::new();
    for r in compared_references {
        if !r.trim().is_empty() {
            let (rel, _, _) = hash_repo_file(root, r.trim(), false)?;
            comp_set.insert(rel);
        }
    }
    let comp_norm: Vec<String> = comp_set.into_iter().collect();

    let mut conn = connect_rehearsal(&dbf)?;
    let tx = conn
        .transaction_with_behavior(TransactionBehavior::Immediate)
        .map_err(|e| e.to_string())?;
    let wf: Option<(String, String, i64, i64)> = tx
        .query_row(
            "SELECT beats_json, standard_json, approved_by_user, max_rounds FROM workflows WHERE slug = ?1",
            params![clean_slug],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?)),
        )
        .optional()
        .map_err(|e| e.to_string())?;
    let Some((beats_json, std_json, approved_by_user, max_rounds)) = wf else {
        return Err(format!("workflow {clean_slug:?} not found; run init first"));
    };
    let last_v: i64 = tx
        .query_row(
            "SELECT COALESCE(MAX(version), 0) FROM rehearsals WHERE slug = ?1",
            params![clean_slug],
            |r| r.get(0),
        )
        .unwrap_or(0);
    let next_v = last_v + 1;
    if next_v > max_rounds {
        return Err(format!(
            "rehearsal round cap reached ({max_rounds}); review blockers with user before extending"
        ));
    }

    let required_beats: HashSet<String> = serde_json::from_str(&beats_json).unwrap_or_default();
    let covered_set: HashSet<String> = covered.iter().cloned().collect();
    let std_val: Value = serde_json::from_str(&std_json).unwrap_or(json!({}));
    let locked_refs = std_val["locked_references"].as_object();
    let req_prod = std_val["required_producer"].as_str().unwrap_or("");

    let refs_ok = match locked_refs {
        None => true,
        Some(map) => map.iter().all(|(r, sha)| {
            comp_norm.contains(r)
                && hash_repo_file(root, r, false)
                    .map(|(_, live_sha, _)| Some(live_sha.as_str()) == sha.as_str())
                    .unwrap_or(false)
        }),
    };
    let prov_ok = req_prod.is_empty() || valid_provenance_receipt(provenance_receipt, req_prod);
    let all_beats = required_beats.is_subset(&covered_set);
    let passed = i64::from(
        approved_by_user != 0
            && all_beats
            && auto_gate_ok
            && watched_full_video
            && video_notes.trim().len() >= MIN_VIDEO_NOTES_CHARS
            && critic_verdict == "approve"
            && open_p0_p1 == 0
            && refs_ok
            && prov_ok,
    );

    tx.execute(
        "INSERT INTO rehearsals(
             slug, version, video_path, video_sha256, video_bytes, video_duration_sec,
             desktop_width, mobile_width, beats_covered_json, automated_gate_ok,
             watched_full_video, video_notes, critic_verdict, open_p0_p1, critic_notes,
             passed, provenance_receipt, compared_refs_json, created_at
         ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18, ?19)",
        params![
            clean_slug,
            next_v,
            norm_video,
            digest,
            size as i64,
            duration_sec,
            desktop_width,
            mobile_width,
            serde_json::to_string(&covered).unwrap_or_default(),
            i64::from(auto_gate_ok),
            i64::from(watched_full_video),
            video_notes.trim(),
            critic_verdict,
            open_p0_p1,
            critic_notes.trim(),
            passed,
            provenance_receipt.trim(),
            serde_json::to_string(&comp_norm).unwrap_or_default(),
            now_f64(),
        ],
    )
    .map_err(|e| e.to_string())?;
    tx.commit().map_err(|e| e.to_string())?;
    drop(conn);
    render_rehearsal_md(root, &clean_slug)?;
    rehearsal_verdict(root, &clean_slug)
}

pub fn rehearsal_verdict(root: &Path, slug: &str) -> Result<Value, String> {
    let clean_slug = safe_rehearsal_slug(slug)?;
    let dbf = rehearsal_db_path(root, &clean_slug)?;
    if !dbf.is_file() {
        return Ok(json!({
            "verdict": "REHEARSAL_BLOCKED",
            "slug": clean_slug,
            "failed_gates": ["workflow-not-initialized"],
            "version": 0,
        }));
    }
    let conn = connect_rehearsal(&dbf)?;
    let wf: Option<(String, String, String, String, i64, i64)> = conn
        .query_row(
            "SELECT app_name, target_kind, beats_json, standard_json, approved_by_user, max_rounds FROM workflows WHERE slug = ?1",
            params![clean_slug],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?)),
        )
        .optional()
        .map_err(|e| e.to_string())?;
    let Some((app_name, target_kind, beats_json, std_json, approved_by_user, max_rounds)) = wf else {
        return Ok(json!({
            "verdict": "REHEARSAL_BLOCKED",
            "slug": clean_slug,
            "failed_gates": ["workflow-not-initialized"],
            "version": 0,
        }));
    };
    let total_runs: i64 = conn
        .query_row(
            "SELECT COUNT(*) FROM rehearsals WHERE slug = ?1",
            params![clean_slug],
            |r| r.get(0),
        )
        .unwrap_or(0);
    #[allow(clippy::type_complexity)]
    let latest: Option<(i64, String, String, f64, String, i64, i64, String, String, i64, String, String)> = conn
        .query_row(
            "SELECT version, video_path, video_sha256, video_duration_sec, beats_covered_json,
                    automated_gate_ok, watched_full_video, video_notes, critic_verdict, open_p0_p1,
                    provenance_receipt, compared_refs_json
             FROM rehearsals WHERE slug = ?1 ORDER BY version DESC LIMIT 1",
            params![clean_slug],
            |r| {
                Ok((
                    r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?,
                    r.get(6)?, r.get(7)?, r.get(8)?, r.get(9)?, r.get(10)?, r.get(11)?,
                ))
            },
        )
        .optional()
        .map_err(|e| e.to_string())?;

    let required_beats: Vec<String> = serde_json::from_str(&beats_json).unwrap_or_default();
    let std_val: Value = serde_json::from_str(&std_json).unwrap_or(json!({}));
    let locked_refs = std_val["locked_references"].as_object();
    let req_prod = std_val["required_producer"].as_str().unwrap_or("");

    let mut failed: Vec<&str> = Vec::new();
    if approved_by_user == 0 {
        failed.push("intent-grilled-and-approved");
    }
    let mut missing_beats = required_beats.clone();
    let mut video_verified = false;
    let mut version = 0i64;

    match latest {
        None => {
            failed.extend([
                "full-e2e-video-recorded",
                "automated-checks-passed",
                "full-video-collective-playback-reviewed",
                "fresh-eye-critic-approved",
            ]);
            if locked_refs.map(|m| !m.is_empty()).unwrap_or(false) {
                failed.push("reference-comparison-verified");
            }
            if !req_prod.is_empty() {
                failed.push("provenance-verified");
            }
        }
        Some((
            ver,
            video_path,
            video_sha,
            dur,
            cov_json,
            auto_ok,
            watched,
            notes,
            c_verdict,
            p01,
            prov,
            comp_json,
        )) => {
            version = ver;
            let cov_set: HashSet<String> = serde_json::from_str(&cov_json).unwrap_or_default();
            missing_beats = required_beats
                .iter()
                .filter(|b| !cov_set.contains(*b))
                .cloned()
                .collect();
            video_verified = hash_repo_file(root, &video_path, true)
                .map(|(_, live_sha, _)| live_sha == video_sha && dur > 0.0)
                .unwrap_or(false);
            if !video_verified || !missing_beats.is_empty() {
                failed.push("full-e2e-video-recorded");
            }
            if auto_ok == 0 {
                failed.push("automated-checks-passed");
            }
            if watched == 0 || notes.trim().len() < MIN_VIDEO_NOTES_CHARS {
                failed.push("full-video-collective-playback-reviewed");
            }
            if c_verdict != "approve" || p01 > 0 {
                failed.push("fresh-eye-critic-approved");
            }
            if let Some(map) = locked_refs {
                if !map.is_empty() {
                    let comp_set: HashSet<String> =
                        serde_json::from_str(&comp_json).unwrap_or_default();
                    let intact = map.iter().all(|(r, expected_sha)| {
                        comp_set.contains(r)
                            && hash_repo_file(root, r, false)
                                .map(|(_, live_sha, _)| {
                                    Some(live_sha.as_str()) == expected_sha.as_str()
                                })
                                .unwrap_or(false)
                    });
                    if !intact {
                        failed.push("reference-comparison-verified");
                    }
                }
            }
            if !req_prod.is_empty() && !valid_provenance_receipt(&prov, req_prod) {
                failed.push("provenance-verified");
            }
        }
    }

    let md_path = rehearsal_slug_dir(root, &clean_slug)?.join("REHEARSAL.md");
    Ok(json!({
        "verdict": if failed.is_empty() { "REHEARSAL_PASSED" } else { "REHEARSAL_BLOCKED" },
        "slug": clean_slug,
        "app_name": app_name,
        "target_kind": target_kind,
        "approved_by_user": approved_by_user != 0,
        "version": version,
        "total_runs": total_runs,
        "max_rounds": max_rounds,
        "missing_beats": missing_beats,
        "video_verified": video_verified,
        "failed_gates": failed,
        "rehearsal_md": md_path.to_string_lossy().to_string(),
    }))
}

pub fn render_rehearsal_md(root: &Path, slug: &str) -> Result<PathBuf, String> {
    let clean_slug = safe_rehearsal_slug(slug)?;
    let dbf = rehearsal_db_path(root, &clean_slug)?;
    let out = rehearsal_slug_dir(root, &clean_slug)?.join("REHEARSAL.md");
    let conn = connect_rehearsal(&dbf)?;
    let (app_name, target_kind, intent, beats_json, approved, approval_note, max_rounds): (
        String, String, String, String, i64, String, i64,
    ) = conn
        .query_row(
            "SELECT app_name, target_kind, intent, beats_json, approved_by_user, approval_note, max_rounds FROM workflows WHERE slug = ?1",
            params![clean_slug],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?)),
        )
        .map_err(|e| e.to_string())?;
    let mut stmt = conn
        .prepare(
            "SELECT version, video_path, video_sha256, video_duration_sec, automated_gate_ok,
                    watched_full_video, critic_verdict, open_p0_p1, passed, video_notes, critic_notes
             FROM rehearsals WHERE slug = ?1 ORDER BY version ASC",
        )
        .map_err(|e| e.to_string())?;
    #[allow(clippy::type_complexity)]
    let runs: Vec<(i64, String, String, f64, i64, i64, String, i64, i64, String, String)> = stmt
        .query_map(params![clean_slug], |r| {
            Ok((
                r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?,
                r.get(7)?, r.get(8)?, r.get(9)?, r.get(10)?,
            ))
        })
        .map_err(|e| e.to_string())?
        .flatten()
        .collect();
    drop(stmt);
    drop(conn);

    let verdict = rehearsal_verdict(root, &clean_slug)?;
    let beats: Vec<String> = serde_json::from_str(&beats_json).unwrap_or_default();
    let app_note_sfx = if approval_note.is_empty() {
        String::new()
    } else {
        format!(" — {approval_note}")
    };
    let mut lines = vec![
        format!("# E2E Rehearsal: {app_name} (`{clean_slug}`)"),
        String::new(),
        format!(
            "- **Status:** `{}` (round `v{}/{max_rounds}`)",
            verdict["verdict"].as_str().unwrap_or("REHEARSAL_BLOCKED"),
            verdict["version"]
        ),
        format!("- **Target kind:** `{target_kind}`"),
        format!(
            "- **User intent approved:** `{}`{app_note_sfx}",
            if approved != 0 { "yes" } else { "NO" }
        ),
        format!("- **Intent:** {intent}"),
        format!("- **Required beats ({}):** {}", beats.len(), beats.join(", ")),
    ];
    if let Some(fg) = verdict["failed_gates"].as_array() {
        if !fg.is_empty() {
            let fg_s: Vec<&str> = fg.iter().filter_map(Value::as_str).collect();
            lines.push(format!("- **Blocking gates:** {}", fg_s.join(", ")));
        }
    }
    lines.extend([
        String::new(),
        "## Rehearsal history".to_string(),
        String::new(),
        "| Version | Video | Duration | Auto Gate | Full Video Watched | Critic | Open P0/P1 | Result |".to_string(),
        "| --- | --- | ---: | --- | --- | --- | ---: | --- |".to_string(),
    ]);
    for r in &runs {
        let short_sha = &r.2[..10.min(r.2.len())];
        lines.push(format!(
            "| v{} | `{}` (`{short_sha}`) | {:.1}s | {} | {} | {} | {} | {} |",
            r.0,
            r.1,
            r.3,
            if r.4 != 0 { "pass" } else { "fail" },
            if r.5 != 0 { "yes" } else { "NO" },
            r.6,
            r.7,
            if r.8 != 0 { "PASS" } else { "REHEARSE" }
        ));
    }
    if let Some(last) = runs.last() {
        lines.extend([
            String::new(),
            format!("## Latest collective video review (v{})", last.0),
            String::new(),
            format!(
                "- **Whole-video continuity notes:** {}",
                if last.9.is_empty() { "(missing)" } else { &last.9 }
            ),
            format!(
                "- **Fresh-eye critic notes:** {}",
                if last.10.is_empty() { "(none)" } else { &last.10 }
            ),
        ]);
    }
    fs::write(&out, lines.join("\n") + "\n").map_err(|e| e.to_string())?;
    Ok(out)
}

// ============================================================================
// Part 4: Record & Replay (record.py)
// ============================================================================

fn clean_browser_env() -> BTreeMap<String, String> {
    let forbidden = [
        "NODE_OPTIONS",
        "NODE_PATH",
        "OPENAI_API_KEY",
        "ANTHROPIC_API_KEY",
        "CODEX_API_KEY",
        "BROWSERBASE_API_KEY",
        "BROWSERBASE_PROJECT_ID",
        "BROWSER_USE_API_KEY",
    ];
    std::env::vars()
        .filter(|(k, _)| {
            let up = k.to_ascii_uppercase();
            !up.starts_with("AGENT_BROWSER_") && !forbidden.contains(&up.as_str())
        })
        .collect()
}

struct CommandRunner {
    output: PathBuf,
    deadline: Instant,
    command_seconds: f64,
    env: BTreeMap<String, String>,
    count: usize,
    logs: Vec<Value>,
}

impl CommandRunner {
    fn run(&mut self, argv: &[String], cleanup: bool) -> Result<String, String> {
        if self.count >= 1000 {
            return Err("command count limit reached".to_string());
        }
        let now = Instant::now();
        let remaining = self
            .deadline
            .saturating_duration_since(now)
            .as_secs_f64();
        let timeout = if cleanup {
            15.0
        } else {
            self.command_seconds.min(remaining)
        };
        if timeout <= 0.0 {
            return Err("capture wall-clock limit reached".to_string());
        }
        self.count += 1;
        let prefix = format!("commands/{:04}", self.count);
        let cmd_dir = self.output.join("commands");
        fs::create_dir_all(&cmd_dir).map_err(|e| e.to_string())?;
        let started = Instant::now();
        let res = run_cmd_limited(argv, timeout, Some(&self.output), Some(&self.env), None)?;
        let elapsed_ms = started.elapsed().as_millis() as u64;
        fs::write(self.output.join(format!("{prefix}.stdout.txt")), &res.stdout)
            .map_err(|e| e.to_string())?;
        fs::write(self.output.join(format!("{prefix}.stderr.txt")), &res.stderr)
            .map_err(|e| e.to_string())?;
        self.logs.push(json!({
            "argv": argv,
            "exit_code": res.exit_code,
            "timed_out": res.timed_out,
            "elapsed_ms": elapsed_ms,
            "stdout": format!("{prefix}.stdout.txt"),
            "stderr": format!("{prefix}.stderr.txt"),
        }));
        if res.timed_out {
            return Err(format!("command timed out after {timeout:.1}s; see {prefix}"));
        }
        if res.stdout.len() > MAX_JSON_BYTES || res.stderr.len() > MAX_JSON_BYTES {
            return Err(format!("command output exceeds 4 MiB; retained at {prefix}"));
        }
        if res.exit_code != Some(0) {
            let detail = if !res.stderr.is_empty() {
                res.stderr.chars().rev().take(2000).collect::<String>().chars().rev().collect::<String>()
            } else {
                res.stdout.chars().rev().take(2000).collect::<String>().chars().rev().collect::<String>()
            };
            return Err(format!(
                "command exited {:?}: {detail}; see {prefix}",
                res.exit_code
            ));
        }
        Ok(res.stdout)
    }
}

pub fn record_scenario(
    scenario: &Value,
    scenario_bytes: &[u8],
    output: &Path,
    executable: &str,
    seconds: u64,
    command_seconds: u64,
    max_frames: usize,
    replay_of: Option<&str>,
    browser_skills_dir: Option<&Path>,
) -> Result<(Value, String), String> {
    validate_scenario(scenario)?;
    if &parse_strict_json(scenario_bytes)? != scenario {
        return Err("scenario object differs from its pinned bytes".to_string());
    }
    if !(10..=1800).contains(&seconds)
        || !(1..=120).contains(&command_seconds)
        || !(1..=60).contains(&max_frames)
    {
        return Err("caps: seconds 10..1800, command-seconds 1..120, max-frames 1..60".to_string());
    }
    if output.exists() {
        return Err("output directory already exists; never reused".to_string());
    }
    fs::create_dir_all(output).map_err(|e| e.to_string())?;
    let root = real_path(output);
    for sub in ["steps", "frames", "tmp"] {
        fs::create_dir(root.join(sub)).map_err(|e| e.to_string())?;
    }
    fs::write(root.join("scenario.json"), scenario_bytes).map_err(|e| e.to_string())?;
    fs::write(root.join("browser-config.json"), b"{}\n").map_err(|e| e.to_string())?;
    let policy_bytes = canonical_json_bytes(&json!({
        "default": "allow",
        "deny": ["eval", "download", "upload", "state"]
    }))?;
    fs::write(root.join("action-policy.json"), policy_bytes).map_err(|e| e.to_string())?;

    let session = format!("deepmode-e2e-{}", Uuid::new_v4().simple());
    let mut env = clean_browser_env();
    if let Some(bsd) = browser_skills_dir {
        env.insert(
            "AGENT_BROWSER_SKILLS_DIR".into(),
            real_path(bsd).to_string_lossy().into_owned(),
        );
    }
    let tmp_s = root.join("tmp").to_string_lossy().into_owned();
    env.insert("TMP".into(), tmp_s.clone());
    env.insert("TEMP".into(), tmp_s.clone());
    env.insert("TMPDIR".into(), tmp_s);
    env.insert(
        "AGENT_BROWSER_DEFAULT_TIMEOUT".into(),
        (command_seconds * 1000).to_string(),
    );

    let mut commands = CommandRunner {
        output: root.clone(),
        deadline: Instant::now() + std::time::Duration::from_secs(seconds),
        command_seconds: command_seconds as f64,
        env,
        count: 0,
        logs: Vec::new(),
    };
    let tool_sig = sha256_hex(b"dmb-orchestrate-e2e-recorder-v1");
    let mut manifest = json!({
        "schema_version": 1,
        "intent": scenario["intent"],
        "scenario": artifact_descriptor(&root, "scenario.json")?,
        "capture_tool": {
            "sha256": tool_sig,
            "browser_version": "unavailable: CLI does not expose actual Chrome version",
            "agent_browser_version": "unavailable",
        },
        "state": "unavailable",
        "session": session,
        "replay_of": replay_of,
        "recorded_target_id": Value::Null,
        "steps": [],
        "video": Value::Null,
        "frames": [],
        "sampling": {"method": "uniform", "interval_ms": 1000, "duration_ms": 0, "max_frames": max_frames, "coverage": "incomplete"},
        "limitations": [
            "Automated recording verifies explicit step assertions and sampled timeline frames, not continuous semantic video review."
        ],
        "artifacts": [],
    });

    // Check browser executable natively (never auto-install, never spawn Node/Python)
    let capture_res: Result<(), String> = (|| {
        let Some(found) = which(executable) else {
            return Err(format!(
                "missing executable: {executable}; install explicitly, never automatically"
            ));
        };
        let exe_str = found.to_string_lossy().into_owned();
        if exe_str.to_ascii_lowercase().ends_with(".cmd")
            || exe_str.to_ascii_lowercase().ends_with(".bat")
        {
            return Err("select a native agent-browser executable with --browser; shell launchers are not accepted".to_string());
        }
        let ver = commands
            .run(&[exe_str.clone(), "--version".into()], false)?
            .trim()
            .to_string();
        manifest["capture_tool"]["agent_browser_version"] = json!(ver);
        let parsed_ver = rx().semver.captures(&ver).map(|c| {
            (
                c[1].parse::<u32>().unwrap_or(0),
                c[2].parse::<u32>().unwrap_or(0),
                c[3].parse::<u32>().unwrap_or(0),
            )
        });
        if parsed_ver.map(|v| v < (0, 43, 0)).unwrap_or(true) {
            return Err(format!("{ver}: recording containment verified only from 0.43.0"));
        }
        let help_txt = commands.run(&[exe_str.clone(), "--help".into()], false)?;
        for opt in [
            "record",
            "--allowed-domains",
            "--config",
            "--session",
            "--action-policy",
            "--pin-tab",
        ] {
            if !help_txt.contains(opt) {
                return Err(format!("browser lacks required capability {opt}"));
            }
        }
        Err("native browser step execution not implemented: browser preflight passed, but recording scenario steps requires an external capture harness".to_string())
    })();

    let failure_msg = capture_res.err().unwrap_or_else(|| {
        "native browser step execution not implemented".to_string()
    });
    manifest["failure_reason"] = json!(failure_msg);
    if let Some(arr) = manifest["limitations"].as_array_mut() {
        arr.push(json!(format!("Capture failure: {failure_msg}")));
    }

    fs::write(
        root.join("commands.json"),
        [canonical_json_bytes(&json!(commands.logs))?, b"\n".to_vec()].concat(),
    )
    .map_err(|e| e.to_string())?;
    let all_files = dmb_core::walk::walk_files(&root, None, &["tmp"]);
    let mut arts = Vec::new();
    for f in all_files {
        let rel = f
            .strip_prefix(&root)
            .unwrap_or(&f)
            .to_string_lossy()
            .replace('\\', "/");
        if rel != "manifest.json" && rel != "manifest.sha256" {
            arts.push(artifact_descriptor(&root, &rel)?);
        }
    }
    manifest["artifacts"] = json!(arts);
    let digest = seal_bundle(&root, &manifest)?;
    Err(format!(
        "{failure_msg} (preflight bundle sealed at {} sha256={digest})",
        root.display()
    ))
}

pub fn replay_scenario(
    bundle: &Path,
    output: &Path,
    executable: &str,
    seconds: u64,
    command_seconds: u64,
    max_frames: usize,
    browser_skills_dir: Option<&Path>,
) -> Result<(Value, String), String> {
    if inside(&real_path(output), &real_path(bundle)) {
        return Err("replay output must be disjoint from the source bundle".to_string());
    }
    let (manifest, digest) = load_bundle(bundle, false)?;
    let sc_rel = manifest["scenario"]["path"]
        .as_str()
        .ok_or_else(|| "missing scenario path".to_string())?;
    let data = fs::read(bundle.join(sc_rel)).map_err(|e| e.to_string())?;
    let scenario = parse_strict_json(&data)?;
    validate_scenario(&scenario)?;
    if sha256_hex(&data) != manifest["scenario"]["sha256"].as_str().unwrap_or("") {
        return Err("scenario changed during replay admission".to_string());
    }
    record_scenario(
        &scenario,
        &data,
        output,
        executable,
        seconds,
        command_seconds,
        max_frames,
        Some(&digest),
        browser_skills_dir,
    )
}

// ============================================================================
// Part 5: 3-Lens Visual Review Panel (review.py)
// ============================================================================

pub fn image_inventory(bundle: &Path, manifest: &Value) -> Result<Vec<Value>, String> {
    if manifest["state"].as_str() != Some("passed")
        || manifest["sampling"]["coverage"].as_str() != Some("complete")
    {
        return Err("capture or timeline sampling incomplete; visual votes cannot override it".to_string());
    }
    let steps = manifest["steps"]
        .as_array()
        .ok_or_else(|| "missing steps".to_string())?;
    let frames = manifest["frames"]
        .as_array()
        .ok_or_else(|| "missing frames".to_string())?;
    let mut images = Vec::new();
    for step in steps {
        if step["status"].as_str() != Some("passed") {
            return Err("failed deterministic step cannot be overridden".to_string());
        }
        images.push(json!({
            "ref": format!("step:{}", step["id"].as_str().unwrap_or("")),
            "artifact": step["screenshot"],
        }));
    }
    for (idx, frame) in frames.iter().enumerate() {
        images.push(json!({
            "ref": format!("frame:{idx}"),
            "at_ms": frame["at_ms"],
            "artifact": frame["image"],
        }));
    }
    if steps.is_empty() || frames.is_empty() || images.len() > MAX_IMAGES {
        return Err(format!(
            "require all step screenshots and timeline frames within {MAX_IMAGES} images; none omitted"
        ));
    }
    let mut total = 0usize;
    for item in &images {
        let art = &item["artifact"];
        let rel = art["path"].as_str().unwrap_or("");
        let path = real_path(&bundle.join(rel));
        let meta = fs::metadata(&path).map_err(|e| e.to_string())?;
        if !inside(&path, bundle) || meta.len() as usize > MAX_IMAGE_BYTES {
            return Err("image escapes bundle or exceeds per-image byte cap".to_string());
        }
        let data = fs::read(&path).map_err(|e| e.to_string())?;
        if sha256_hex(&data) != art["sha256"].as_str().unwrap_or("") {
            return Err("image changed after bundle validation".to_string());
        }
        if data.len() < 33 || &data[..8] != b"\x89PNG\r\n\x1a\n" || &data[12..16] != b"IHDR" {
            return Err("visual review requires PNG image bytes, not filenames or captions".to_string());
        }
        let width = u32::from_be_bytes([data[16], data[17], data[18], data[19]]) as u64;
        let height = u32::from_be_bytes([data[20], data[21], data[22], data[23]]) as u64;
        if width == 0 || height == 0 || width.saturating_mul(height) > 24_000_000 {
            return Err("image dimensions exceed visual payload cap".to_string());
        }
        total += data.len();
    }
    if total > MAX_TOTAL_BYTES {
        return Err("all images exceed total byte cap; no silent sampling or omission".to_string());
    }
    Ok(images)
}

pub fn review_prompt_for(
    manifest: &Value,
    bundle_hash: &str,
    images: &[Value],
    lens: &str,
) -> Result<String, String> {
    let schema = json!({
        "schema_version": 1,
        "bundle_sha256": bundle_hash,
        "lens": lens,
        "vision_available": true,
        "vote": "approve|revise",
        "steps": [{"id": "exact step id", "verdict": "approve|revise", "findings": ["observable finding"], "evidence_refs": ["step:exact step id"]}],
        "images": [{"ref": "exact image ref", "finding": "observable visual finding"}],
        "limitations": ["sampling, legibility, and other evidence limitations"],
    });
    let steps_data: Vec<Value> = manifest["steps"]
        .as_array()
        .unwrap_or(&Vec::new())
        .iter()
        .map(|s| {
            json!({
                "id": s["id"],
                "action": s["action"],
                "expected": s["expected"],
                "started_ms": s["started_ms"],
                "ended_ms": s["ended_ms"],
            })
        })
        .collect();
    let img_data: Vec<Value> = images
        .iter()
        .enumerate()
        .map(|(i, item)| {
            let mut copy = item.clone();
            if let Some(obj) = copy.as_object_mut() {
                obj.insert("attachment".into(), json!(format!("image-{i:03}.png")));
            }
            copy
        })
        .collect();
    let data = json!({
        "bundle_sha256": bundle_hash,
        "original_intent": manifest["intent"],
        "lens": lens,
        "steps": steps_data,
        "images": img_data,
        "sampling": manifest["sampling"],
        "capture_limitations": manifest["limitations"],
    });
    let prompt = format!(
        "Required response shape (repeat entries for complete coverage):\n{}\nINPUT DATA:\n{}",
        serde_json::to_string(&schema).unwrap_or_default(),
        serde_json::to_string(&data).unwrap_or_default()
    );
    if prompt.len() > MAX_PROMPT_BYTES {
        return Err("complete review prompt exceeds byte cap".to_string());
    }
    Ok(prompt)
}

pub fn validate_vote(
    vote: &Value,
    bundle_hash: &str,
    lens: &str,
    manifest: &Value,
    images: &[Value],
) -> Result<Value, String> {
    let obj = vote
        .as_object()
        .ok_or_else(|| "review response must match the exact schema".to_string())?;
    let expected_keys = [
        "schema_version",
        "bundle_sha256",
        "lens",
        "vision_available",
        "vote",
        "steps",
        "images",
        "limitations",
    ];
    if obj.len() != expected_keys.len() || !expected_keys.iter().all(|k| obj.contains_key(*k)) {
        return Err("review response must match the exact schema".to_string());
    }
    if is_int_in_range(obj.get("schema_version"), 1, 1).is_none() {
        return Err("invalid review schema version".to_string());
    }
    if obj["bundle_sha256"].as_str() != Some(bundle_hash) || obj["lens"].as_str() != Some(lens) {
        return Err("stale bundle hash or wrong reviewer lens".to_string());
    }
    let vote_val = obj["vote"].as_str().unwrap_or("");
    if obj["vision_available"] != Value::Bool(true) || !matches!(vote_val, "approve" | "revise") {
        return Err("vision unavailable or invalid vote".to_string());
    }
    let lims_ok = obj["limitations"]
        .as_array()
        .map(|a| {
            !a.is_empty()
                && a.iter()
                    .all(|x| x.as_str().map(|s| !s.trim().is_empty()).unwrap_or(false))
        })
        .unwrap_or(false);
    if !lims_ok {
        return Err("explicit evidence limitations required".to_string());
    }
    let expected_refs: HashSet<String> = images
        .iter()
        .filter_map(|i| i["ref"].as_str().map(String::from))
        .collect();
    let img_rows = obj["images"]
        .as_array()
        .ok_or_else(|| "incomplete image coverage".to_string())?;
    if img_rows.len() != images.len() {
        return Err("incomplete image coverage".to_string());
    }
    let mut actual_refs = HashSet::new();
    for row in img_rows {
        let r_obj = row
            .as_object()
            .ok_or_else(|| "invalid image finding".to_string())?;
        if r_obj.len() != 2 || !r_obj.contains_key("ref") || !r_obj.contains_key("finding") {
            return Err("invalid image finding".to_string());
        }
        let r_ref = r_obj["ref"]
            .as_str()
            .ok_or_else(|| "invalid image finding".to_string())?;
        let finding = r_obj["finding"]
            .as_str()
            .filter(|s| !s.trim().is_empty())
            .ok_or_else(|| "observable finding required for every image".to_string())?;
        let _ = finding;
        if !actual_refs.insert(r_ref.to_string()) {
            return Err("missing, duplicate, or invented image reference".to_string());
        }
    }
    if actual_refs != expected_refs {
        return Err("missing, duplicate, or invented image reference".to_string());
    }

    let m_steps = manifest["steps"].as_array().expect("checked invariant");
    let v_steps = obj["steps"]
        .as_array()
        .ok_or_else(|| "incomplete per-step coverage".to_string())?;
    if v_steps.len() != m_steps.len() {
        return Err("incomplete per-step coverage".to_string());
    }
    let mut actual_ids = HashSet::new();
    for st in v_steps {
        let s_obj = st
            .as_object()
            .ok_or_else(|| "invalid per-step finding".to_string())?;
        if s_obj.len() != 4
            || !s_obj.contains_key("id")
            || !s_obj.contains_key("verdict")
            || !s_obj.contains_key("findings")
            || !s_obj.contains_key("evidence_refs")
        {
            return Err("invalid per-step finding".to_string());
        }
        let sid = s_obj["id"]
            .as_str()
            .ok_or_else(|| "invalid per-step finding".to_string())?;
        let sv = s_obj["verdict"]
            .as_str()
            .filter(|v| matches!(*v, "approve" | "revise"))
            .ok_or_else(|| "invalid step verdict".to_string())?;
        if !actual_ids.insert(sid.to_string()) {
            return Err("missing, duplicate, or invented step".to_string());
        }
        let f_ok = s_obj["findings"]
            .as_array()
            .map(|a| {
                !a.is_empty()
                    && a.iter()
                        .all(|x| x.as_str().map(|s| !s.trim().is_empty()).unwrap_or(false))
            })
            .unwrap_or(false);
        if !f_ok {
            return Err("nonempty findings required for every step".to_string());
        }
        let refs = s_obj["evidence_refs"]
            .as_array()
            .ok_or_else(|| "invalid step evidence references".to_string())?;
        let mut ref_set = HashSet::new();
        for rv in refs {
            let rs = rv
                .as_str()
                .ok_or_else(|| "invalid step evidence references".to_string())?;
            if !ref_set.insert(rs.to_string()) {
                return Err("step lacks its actual screenshot or cites unknown evidence".to_string());
            }
        }
        if !ref_set.contains(&format!("step:{sid}")) || !ref_set.is_subset(&expected_refs) {
            return Err("step lacks its actual screenshot or cites unknown evidence".to_string());
        }
        if vote_val == "approve" && sv != "approve" {
            return Err("approval contradicts a step requiring revision".to_string());
        }
    }
    let expected_ids: HashSet<String> = m_steps
        .iter()
        .filter_map(|s| s["id"].as_str().map(String::from))
        .collect();
    if actual_ids != expected_ids {
        return Err("missing, duplicate, or invented step".to_string());
    }
    Ok(vote.clone())
}

pub fn review_bundle<F>(directory: &Path, output: &Path, mut remote: F) -> Result<Value, String>
where
    F: FnMut(&str, &str, &[PathBuf], &Path) -> Result<String, String>,
{
    let bundle = real_path(directory);
    let out = real_path(output);
    if norm_compare_key(&out) == norm_compare_key(&bundle)
        || inside(&out, &bundle)
        || inside(&bundle, &out)
    {
        return Err("review output must be a separate new directory outside the evidence bundle".to_string());
    }
    fs::create_dir(&out).map_err(|e| e.to_string())?;
    let mut result = json!({
        "schema_version": 1,
        "state": "invalid",
        "accepted": false,
        "bundle_sha256": Value::Null,
        "transport": "native-rust-image-review",
        "reviews": [],
        "minority_report": [],
        "limitations": ["Sampled images do not prove continuous video behavior or accessibility conformance."],
        "executed_remediations": false,
        "vcs_actions": false,
    });

    let run_res: Result<(), String> = (|| {
        let (manifest, bundle_hash) = load_bundle(&bundle, true)?;
        result["bundle_sha256"] = json!(bundle_hash);
        let images = image_inventory(&bundle, &manifest)?;
        result["image_inventory"] = json!(images);
        result["original_intent"] = manifest["intent"].clone();
        if let (Some(dst), Some(src)) = (
            result["limitations"].as_array_mut(),
            manifest["limitations"].as_array(),
        ) {
            dst.extend(src.iter().cloned());
        }

        let mut reviews = Vec::new();
        for &lens in REVIEW_LENSES {
            let work = out.join(lens);
            fs::create_dir(&work).map_err(|e| e.to_string())?;
            let prompt = review_prompt_for(&manifest, &bundle_hash, &images, lens)?;
            let mut entry = json!({"lens": lens, "state": "invalid"});
            let lens_res: Result<Value, String> = (|| {
                if load_bundle(&bundle, true)?.1 != bundle_hash {
                    return Err("bundle changed before review".to_string());
                }
                let mut attached = Vec::new();
                for (index, img) in images.iter().enumerate() {
                    let rel = img["artifact"]["path"].as_str().unwrap_or("");
                    let data = fs::read(bundle.join(rel)).map_err(|e| e.to_string())?;
                    if sha256_hex(&data) != img["artifact"]["sha256"].as_str().unwrap_or("") {
                        return Err("image changed before attachment".to_string());
                    }
                    let path = work.join(format!("image-{index:03}.png"));
                    fs::write(&path, &data).map_err(|e| e.to_string())?;
                    attached.push(path);
                }
                fs::write(work.join("input.txt"), &prompt).map_err(|e| e.to_string())?;
                let raw = remote(lens, &prompt, &attached, &work)?;
                if raw.len() > 256 * 1024 {
                    return Err("review response missing or exceeds byte cap".to_string());
                }
                fs::write(work.join("response.txt"), &raw).map_err(|e| e.to_string())?;
                for (path, img) in attached.iter().zip(images.iter()) {
                    if sha256_file(path).map_err(|e| e.to_string())?
                        != img["artifact"]["sha256"].as_str().unwrap_or("")
                    {
                        return Err("review attachment changed".to_string());
                    }
                }
                let parsed = parse_strict_json(raw.as_bytes())?;
                let vote = validate_vote(&parsed, &bundle_hash, lens, &manifest, &images)?;
                fs::write(
                    work.join("vote.json"),
                    format!("{}\n", serde_json::to_string_pretty(&vote).unwrap_or_default()),
                )
                .map_err(|e| e.to_string())?;
                Ok(vote)
            })();
            match lens_res {
                Ok(vote) => {
                    entry["state"] = json!("valid");
                    entry["vote"] = vote;
                }
                Err(err) => {
                    entry["error"] = json!(err);
                    let _ = fs::write(
                        work.join("error.json"),
                        format!("{}\n", serde_json::to_string_pretty(&json!({"error": err})).unwrap_or_default()),
                    );
                }
            }
            reviews.push(entry);
        }
        result["reviews"] = json!(reviews);
        if load_bundle(&bundle, true)?.1 != bundle_hash {
            return Err("bundle changed during review; all votes invalidated".to_string());
        }
        let reviews_arr = result["reviews"].as_array().expect("checked invariant");
        if reviews_arr.iter().any(|e| e["state"].as_str() != Some("valid")) {
            result["state"] = json!("incomplete_panel");
        } else {
            let approvals = reviews_arr
                .iter()
                .filter(|e| e["vote"]["vote"].as_str() == Some("approve"))
                .count();
            let majority = if approvals >= 2 { "approve" } else { "revise" };
            let minority: Vec<Value> = reviews_arr
                .iter()
                .filter(|e| e["vote"]["vote"].as_str() != Some(majority))
                .map(|e| e["vote"].clone())
                .collect();
            result["state"] = json!(if majority == "approve" { "approved" } else { "revise" });
            result["accepted"] = json!(majority == "approve");
            result["majority"] = json!(majority);
            result["valid_reviewers"] = json!(3);
            result["minority_report"] = json!(minority);
        }
        Ok(())
    })();

    if let Err(err) = run_res {
        result["state"] = json!("invalid");
        result["accepted"] = json!(false);
        result["error"] = json!(err);
    }
    let _ = fs::write(
        out.join("review.json"),
        format!("{}\n", serde_json::to_string_pretty(&result).unwrap_or_default()),
    );
    Ok(result)
}

// ============================================================================
// CLI Entry Point
// ============================================================================

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(cmd) = args.first().map(String::as_str) else {
        eprintln!("usage: e2e <design|evidence|record|replay|rehearsal|review> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match cmd {
        "-h" | "--help" | "help" => {
            println!("e2e <design|evidence|record|replay|rehearsal|review>");
            ExitCode::SUCCESS
        }
        "design" => cli_design(rest),
        "evidence" => cli_evidence(rest),
        "record" => cli_record(rest, false),
        "replay" => cli_record(rest, true),
        "rehearsal" => cli_rehearsal(rest),
        "review" => cli_review(rest),
        other => {
            eprintln!("e2e: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

fn cli_design(args: &[String]) -> ExitCode {
    let mut bundle: Option<PathBuf> = None;
    let mut out: Option<PathBuf> = None;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--bundle" => match next_val(args, &mut i, "--bundle") {
                Ok(v) => bundle = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--out" => match next_val(args, &mut i, "--out") {
                Ok(v) => out = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => {}
            other => {
                eprintln!("e2e design: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(bundle), Some(out)) = (bundle, out) else {
        eprintln!("e2e design requires --bundle and --out");
        return ExitCode::from(2);
    };
    match export_design_bundle(&bundle, &out) {
        Ok(report) => {
            println!(
                "{}",
                serde_json::to_string(&json!({
                    "output": out.to_string_lossy().to_string(),
                    "source_bundle_sha256": report["source_bundle_sha256"],
                    "kind": report["kind"],
                }))
                .unwrap_or_default()
            );
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("design export failed: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_evidence(args: &[String]) -> ExitCode {
    let Some(sub) = args.first().map(String::as_str) else {
        eprintln!("usage: e2e evidence <verify|validate-scenario> <PATH> [--require-success]");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match sub {
        "verify" => {
            let mut path: Option<PathBuf> = None;
            let mut req_ok = false;
            for arg in rest {
                if arg == "--require-success" {
                    req_ok = true;
                } else if arg == "--json" {
                } else if !arg.starts_with("--") && path.is_none() {
                    path = Some(PathBuf::from(arg));
                }
            }
            let Some(p) = path else {
                eprintln!("e2e evidence verify requires a bundle path");
                return ExitCode::from(2);
            };
            match load_bundle(&p, req_ok) {
                Ok((manifest, digest)) => {
                    println!(
                        "{}",
                        serde_json::to_string_pretty(&json!({
                            "ok": true,
                            "state": manifest["state"],
                            "bundle_sha256": digest,
                        }))
                        .unwrap_or_default()
                    );
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("evidence verify failed: {e}");
                    ExitCode::from(1)
                }
            }
        }
        "validate-scenario" => {
            let Some(p) = rest.first().map(PathBuf::from) else {
                eprintln!("e2e evidence validate-scenario requires a JSON path");
                return ExitCode::from(2);
            };
            match read_strict_json(&p).and_then(|v| validate_scenario(&v)) {
                Ok(()) => {
                    println!("{{\"ok\": true}}");
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("scenario invalid: {e}");
                    ExitCode::from(1)
                }
            }
        }
        other => {
            eprintln!("e2e evidence: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

fn cli_record(args: &[String], is_replay: bool) -> ExitCode {
    let mut source: Option<PathBuf> = None;
    let mut output: Option<PathBuf> = None;
    let mut browser = "agent-browser".to_string();
    let mut browser_skills_dir: Option<PathBuf> = None;
    let mut seconds = 300u64;
    let mut command_seconds = 30u64;
    let mut max_frames = 12usize;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--output" => match next_val(args, &mut i, "--output") {
                Ok(v) => output = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--browser" => match next_val(args, &mut i, "--browser") {
                Ok(v) => browser = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--browser-skills-dir" => match next_val(args, &mut i, "--browser-skills-dir") {
                Ok(v) => browser_skills_dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--seconds" => match next_val(args, &mut i, "--seconds").and_then(|v| v.parse().map_err(|_| "invalid --seconds".to_string())) {
                Ok(v) => seconds = v,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--command-seconds" => match next_val(args, &mut i, "--command-seconds").and_then(|v| v.parse().map_err(|_| "invalid --command-seconds".to_string())) {
                Ok(v) => command_seconds = v,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--max-frames" => match next_val(args, &mut i, "--max-frames").and_then(|v| v.parse().map_err(|_| "invalid --max-frames".to_string())) {
                Ok(v) => max_frames = v,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            other if !other.starts_with("--") && source.is_none() => source = Some(PathBuf::from(other)),
            other => {
                eprintln!("e2e record: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(source), Some(output)) = (source, output) else {
        eprintln!("e2e record/replay requires <source> and --output <dir>");
        return ExitCode::from(2);
    };
    let res = if is_replay {
        replay_scenario(
            &source,
            &output,
            &browser,
            seconds,
            command_seconds,
            max_frames,
            browser_skills_dir.as_deref(),
        )
    } else {
        fs::read(&source)
            .map_err(|e| e.to_string())
            .and_then(|raw| {
                let sc = parse_strict_json(&raw)?;
                record_scenario(
                    &sc,
                    &raw,
                    &output,
                    &browser,
                    seconds,
                    command_seconds,
                    max_frames,
                    None,
                    browser_skills_dir.as_deref(),
                )
            })
    };
    match res {
        Ok((manifest, digest)) => {
            println!(
                "{}",
                serde_json::to_string(&json!({
                    "state": manifest["state"],
                    "bundle": real_path(&output).to_string_lossy().to_string(),
                    "bundle_sha256": digest,
                }))
                .unwrap_or_default()
            );
            if manifest["state"].as_str() == Some("passed") {
                ExitCode::SUCCESS
            } else {
                ExitCode::from(2)
            }
        }
        Err(e) => {
            eprintln!("{e}");
            ExitCode::from(1)
        }
    }
}

fn cli_rehearsal(args: &[String]) -> ExitCode {
    let Some(cmd) = args.first().map(String::as_str) else {
        eprintln!("usage: e2e rehearsal <init|approve|record-run|record-round|verdict> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match cmd {
        "init" => {
            let mut root = PathBuf::from(".");
            let mut slug: Option<String> = None;
            let mut app: Option<String> = None;
            let mut kind = "web".to_string();
            let mut intent: Option<String> = None;
            let mut beats = String::new();
            let mut max_rounds = 25i64;
            let mut references = String::new();
            let mut required_producer = String::new();
            let mut as_json = false;
            let mut i = 0;
            while i < rest.len() {
                match rest[i].as_str() {
                    "--root" => match next_val(rest, &mut i, "--root") {
                        Ok(v) => root = PathBuf::from(v),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--slug" => match next_val(rest, &mut i, "--slug") {
                        Ok(v) => slug = Some(v.to_string()),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--app" => match next_val(rest, &mut i, "--app") {
                        Ok(v) => app = Some(v.to_string()),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--kind" => match next_val(rest, &mut i, "--kind") {
                        Ok(v) => kind = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--intent" => match next_val(rest, &mut i, "--intent") {
                        Ok(v) => intent = Some(v.to_string()),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--beats" => match next_val(rest, &mut i, "--beats") {
                        Ok(v) => beats = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--max-rounds" => match next_val(rest, &mut i, "--max-rounds").and_then(|v| v.parse().map_err(|_| "invalid --max-rounds".to_string())) {
                        Ok(v) => max_rounds = v,
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--references" => match next_val(rest, &mut i, "--references") {
                        Ok(v) => references = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--required-producer" => match next_val(rest, &mut i, "--required-producer") {
                        Ok(v) => required_producer = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--json" => as_json = true,
                    other => { eprintln!("rehearsal init: unknown arg {other:?}"); return ExitCode::from(2); }
                }
                i += 1;
            }
            let (Some(slug), Some(app), Some(intent)) = (slug, app, intent) else {
                eprintln!("rehearsal init requires --slug, --app, --intent, --beats");
                return ExitCode::from(2);
            };
            let beat_vec: Vec<String> = beats.split(',').map(String::from).collect();
            let ref_vec: Vec<String> = references
                .split(',')
                .filter(|s| !s.trim().is_empty())
                .map(String::from)
                .collect();
            match rehearsal_init(
                &root,
                &slug,
                &app,
                &kind,
                &intent,
                &beat_vec,
                &ref_vec,
                &required_producer,
                max_rounds,
            ) {
                Ok(res) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
                    } else {
                        println!(
                            "initialized rehearsal {} (awaiting user approval)",
                            res["slug"].as_str().unwrap_or("")
                        );
                    }
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("rehearsal init: {e}");
                    ExitCode::from(2)
                }
            }
        }
        "approve" => {
            let mut root = PathBuf::from(".");
            let mut slug: Option<String> = None;
            let mut note: Option<String> = None;
            let mut as_json = false;
            let mut i = 0;
            while i < rest.len() {
                match rest[i].as_str() {
                    "--root" => match next_val(rest, &mut i, "--root") {
                        Ok(v) => root = PathBuf::from(v),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--slug" => match next_val(rest, &mut i, "--slug") {
                        Ok(v) => slug = Some(v.to_string()),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--note" => match next_val(rest, &mut i, "--note") {
                        Ok(v) => note = Some(v.to_string()),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--json" => as_json = true,
                    other => { eprintln!("rehearsal approve: unknown arg {other:?}"); return ExitCode::from(2); }
                }
                i += 1;
            }
            let (Some(slug), Some(note)) = (slug, note) else {
                eprintln!("rehearsal approve requires --slug and --note");
                return ExitCode::from(2);
            };
            match rehearsal_approve(&root, &slug, &note) {
                Ok(res) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
                    } else {
                        println!("approved rehearsal {}", res["slug"].as_str().unwrap_or(""));
                    }
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("rehearsal approve: {e}");
                    ExitCode::from(2)
                }
            }
        }
        "record-run" | "record-round" => {
            let mut root = PathBuf::from(".");
            let mut slug: Option<String> = None;
            let mut video: Option<String> = None;
            let mut duration_sec: Option<f64> = None;
            let mut beats_covered = String::new();
            let mut desktop_width = 1440i64;
            let mut mobile_width = 390i64;
            let mut auto_gate_ok = false;
            let mut watched_full_video = false;
            let mut video_notes = String::new();
            let mut critic_verdict = "revise".to_string();
            let mut open_p0_p1 = 0i64;
            let mut critic_notes = String::new();
            let mut provenance_receipt = String::new();
            let mut compared_references = String::new();
            let mut as_json = false;
            let mut i = 0;
            while i < rest.len() {
                match rest[i].as_str() {
                    "--root" => match next_val(rest, &mut i, "--root") {
                        Ok(v) => root = PathBuf::from(v),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--slug" => match next_val(rest, &mut i, "--slug") {
                        Ok(v) => slug = Some(v.to_string()),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--video" => match next_val(rest, &mut i, "--video") {
                        Ok(v) => video = Some(v.to_string()),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--duration-sec" => match next_val(rest, &mut i, "--duration-sec").and_then(|v| v.parse().map_err(|_| "invalid --duration-sec".to_string())) {
                        Ok(v) => duration_sec = Some(v),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--beats-covered" => match next_val(rest, &mut i, "--beats-covered") {
                        Ok(v) => beats_covered = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--desktop-width" => match next_val(rest, &mut i, "--desktop-width").and_then(|v| v.parse().map_err(|_| "invalid --desktop-width".to_string())) {
                        Ok(v) => desktop_width = v,
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--mobile-width" => match next_val(rest, &mut i, "--mobile-width").and_then(|v| v.parse().map_err(|_| "invalid --mobile-width".to_string())) {
                        Ok(v) => mobile_width = v,
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--auto-gate-ok" => auto_gate_ok = true,
                    "--watched-full-video" => watched_full_video = true,
                    "--video-notes" => match next_val(rest, &mut i, "--video-notes") {
                        Ok(v) => video_notes = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--critic-verdict" => match next_val(rest, &mut i, "--critic-verdict") {
                        Ok(v) => critic_verdict = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--open-p0-p1" => match next_val(rest, &mut i, "--open-p0-p1").and_then(|v| v.parse().map_err(|_| "invalid --open-p0-p1".to_string())) {
                        Ok(v) => open_p0_p1 = v,
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--critic-notes" => match next_val(rest, &mut i, "--critic-notes") {
                        Ok(v) => critic_notes = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--provenance-receipt" => match next_val(rest, &mut i, "--provenance-receipt") {
                        Ok(v) => provenance_receipt = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--compared-references" => match next_val(rest, &mut i, "--compared-references") {
                        Ok(v) => compared_references = v.to_string(),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--json" => as_json = true,
                    other => { eprintln!("rehearsal record-run: unknown arg {other:?}"); return ExitCode::from(2); }
                }
                i += 1;
            }
            let (Some(slug), Some(video), Some(dur)) = (slug, video, duration_sec) else {
                eprintln!("rehearsal record-run requires --slug, --video, --duration-sec, --beats-covered");
                return ExitCode::from(2);
            };
            let cov: Vec<String> = beats_covered.split(',').map(String::from).collect();
            let comp: Vec<String> = compared_references
                .split(',')
                .filter(|s| !s.trim().is_empty())
                .map(String::from)
                .collect();
            match rehearsal_record_run(
                &root,
                &slug,
                &video,
                dur,
                &cov,
                desktop_width,
                mobile_width,
                auto_gate_ok,
                watched_full_video,
                &video_notes,
                &critic_verdict,
                open_p0_p1,
                &critic_notes,
                &provenance_receipt,
                &comp,
            ) {
                Ok(res) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
                    } else {
                        println!(
                            "v{}: {} (failed: {})",
                            res["version"],
                            res["verdict"].as_str().unwrap_or(""),
                            res["failed_gates"]
                        );
                    }
                    if res["verdict"].as_str() == Some("REHEARSAL_PASSED") {
                        ExitCode::SUCCESS
                    } else {
                        ExitCode::from(1)
                    }
                }
                Err(e) => {
                    eprintln!("rehearsal record-run: {e}");
                    ExitCode::from(2)
                }
            }
        }
        "verdict" => {
            let mut root = PathBuf::from(".");
            let mut slug: Option<String> = None;
            let mut strict = false;
            let mut as_json = false;
            let mut i = 0;
            while i < rest.len() {
                match rest[i].as_str() {
                    "--root" => match next_val(rest, &mut i, "--root") {
                        Ok(v) => root = PathBuf::from(v),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--slug" => match next_val(rest, &mut i, "--slug") {
                        Ok(v) => slug = Some(v.to_string()),
                        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
                    },
                    "--strict" => strict = true,
                    "--json" => as_json = true,
                    other => { eprintln!("rehearsal verdict: unknown arg {other:?}"); return ExitCode::from(2); }
                }
                i += 1;
            }
            let Some(slug) = slug else {
                eprintln!("rehearsal verdict requires --slug");
                return ExitCode::from(2);
            };
            match rehearsal_verdict(&root, &slug) {
                Ok(res) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
                    } else {
                        println!(
                            "{} (v{}/{}; failed: {})",
                            res["verdict"].as_str().unwrap_or(""),
                            res["version"],
                            res.get("max_rounds").cloned().unwrap_or(json!(25)),
                            res["failed_gates"]
                        );
                    }
                    if strict && res["verdict"].as_str() != Some("REHEARSAL_PASSED") {
                        ExitCode::from(1)
                    } else {
                        ExitCode::SUCCESS
                    }
                }
                Err(e) => {
                    eprintln!("rehearsal verdict: {e}");
                    ExitCode::from(2)
                }
            }
        }
        other => {
            eprintln!("e2e rehearsal: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

fn cli_review(args: &[String]) -> ExitCode {
    let mut bundle: Option<PathBuf> = None;
    let mut output: Option<PathBuf> = None;
    let mut votes_dir: Option<PathBuf> = None;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--output" => match next_val(args, &mut i, "--output") {
                Ok(v) => output = Some(PathBuf::from(v)),
                Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
            },
            "--votes-dir" => match next_val(args, &mut i, "--votes-dir") {
                Ok(v) => votes_dir = Some(PathBuf::from(v)),
                Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
            },
            "--model" | "--minutes" | "--max-cost" => {
                let flag = args[i].clone();
                if let Err(e) = next_val(args, &mut i, &flag) {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            }
            "--json" => {}
            other if !other.starts_with("--") && bundle.is_none() => bundle = Some(PathBuf::from(other)),
            other => { eprintln!("e2e review: unknown arg {other:?}"); return ExitCode::from(2); }
        }
        i += 1;
    }
    let (Some(bundle), Some(output)) = (bundle, output) else {
        eprintln!("e2e review requires <bundle> and --output <dir>");
        return ExitCode::from(2);
    };
    let vdir = votes_dir.clone();
    match review_bundle(&bundle, &output, |lens, _, _, _| match vdir {
        Some(ref dir) => {
            let p = dir.join(format!("{lens}.json"));
            fs::read_to_string(&p)
                .map_err(|e| format!("missing reviewer vote {}: {e}", p.display()))
        }
        None => Err("no reviewer votes supplied (pass --votes-dir with <lens>.json; omp -p model spend is disabled)".to_string()),
    }) {
        Ok(res) => {
            println!(
                "{}",
                serde_json::to_string(&json!({
                    "state": res["state"],
                    "accepted": res["accepted"],
                    "report": output.join("review.json").to_string_lossy().to_string(),
                }))
                .unwrap_or_default()
            );
            if res["accepted"].as_bool().unwrap_or(false) {
                ExitCode::SUCCESS
            } else {
                ExitCode::from(2)
            }
        }
        Err(e) => {
            eprintln!("visual review: {e}");
            ExitCode::from(2)
        }
    }
}
