use crate::cli::{
    atomic_write_text_contained, ensure_contained, is_symlink_or_junction, next_val,
    read_stdin_to_string, reject_unsafe_root,
};
use dmb_core::time::now_iso8601;
use regex::Regex;
use serde_json::{json, Value};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;
use std::time::UNIX_EPOCH;
use url::Url;

pub const CATALOG_ID: &str = "https://a2ui.org/catalogs/deepmodebot-cockpit/v1/catalog.json";
const HTML_TEMPLATE: &str = include_str!("gen_ui_template.html");

struct GenUiRegexes {
    script_injection: Regex,
    slug_clean: Regex,
    placeholder: Regex,
}

fn rx() -> &'static GenUiRegexes {
    static RE: OnceLock<GenUiRegexes> = OnceLock::new();
    RE.get_or_init(|| GenUiRegexes {
        script_injection: Regex::new(
            r"(?i)(?:<\s*/?\s*(?:script|iframe|object|embed)\b|javascript\s*:|vbscript\s*:|data\s*:\s*text/html|\bon[a-z]{2,20}\s*=)",
        )
        .expect("valid regex"),
        slug_clean: Regex::new(r"[^A-Za-z0-9._-]+").expect("valid regex"),
        placeholder: Regex::new(r"__PAGE_TITLE__|__A2UI_JSON__").expect("valid regex"),
    })
}

pub fn default_catalog() -> Value {
    json!({
        "protocolVersion": "1.0",
        "catalogId": CATALOG_ID,
        "components": {
            "SurfaceShell": {
                "type": "object",
                "description": "Top-level Operate-mode cockpit container with header telemetry and body sections.",
                "properties": {
                    "title": {"type": ["string", "object"]},
                    "subtitle": {"type": ["string", "object"]},
                    "modeBadge": {"type": ["string", "object"]},
                    "children": {"type": "array", "items": {"type": "string"}}
                },
                "required": ["title", "children"]
            },
            "MetricStrip": {
                "type": "object",
                "description": "Horizontal strip of key numeric or categorical repo/audit metrics.",
                "properties": {"children": {"type": "array", "items": {"type": "string"}}},
                "required": ["children"]
            },
            "MetricTile": {
                "type": "object",
                "description": "Single metric card bound to a label, value, and tone.",
                "properties": {
                    "label": {"type": ["string", "object"]},
                    "value": {"type": ["string", "number", "object"]},
                    "tone": {"type": ["string", "object"]}
                },
                "required": ["label", "value"]
            },
            "Section": {
                "type": "object",
                "description": "Titled content group holding cards or rows.",
                "properties": {
                    "heading": {"type": ["string", "object"]},
                    "summary": {"type": ["string", "object"]},
                    "children": {"type": "array", "items": {"type": "string"}}
                },
                "required": ["heading", "children"]
            },
            "SuggestionCard": {
                "type": "object",
                "description": "Ranked /deep prompt card with priority, category, evidence list, and action trigger.",
                "properties": {
                    "itemIndex": {"type": "integer"},
                    "priority": {"type": ["string", "object"]},
                    "kind": {"type": ["string", "object"]},
                    "title": {"type": ["string", "object"]},
                    "evidence": {"type": ["array", "object"]},
                    "prompt": {"type": ["string", "object"]},
                    "selected": {"type": ["boolean", "object"]},
                    "action": {"type": "object"}
                },
                "required": ["priority", "kind", "title", "prompt"]
            },
            "DecisionCard": {
                "type": "object",
                "description": "Interactive decision-frontier node with options, recommended pick, rationale, and reversal path.",
                "properties": {
                    "itemIndex": {"type": "integer"},
                    "decisionId": {"type": "string"},
                    "question": {"type": ["string", "object"]},
                    "choice": {"type": ["string", "object"]},
                    "options": {"type": ["array", "object"]},
                    "why": {"type": ["string", "object"]},
                    "reverse": {"type": ["string", "object"]},
                    "action": {"type": "object"}
                },
                "required": ["decisionId", "question", "choice", "options"]
            },
            "FindingRow": {
                "type": "object",
                "description": "Audit or Prosecutor finding row with severity, kind, file location, and detail.",
                "properties": {
                    "severity": {"type": ["string", "object"]},
                    "category": {"type": ["string", "object"]},
                    "location": {"type": ["string", "object"]},
                    "detail": {"type": ["string", "object"]}
                },
                "required": ["severity", "location", "detail"]
            },
            "ActionButton": {
                "type": "object",
                "description": "Explicit user action trigger emitting a v1.0 renderer_to_agent action message.",
                "properties": {
                    "child": {"type": "string"},
                    "variant": {"type": "string"},
                    "action": {"type": "object"}
                },
                "required": ["child", "action"]
            },
            "Text": {
                "type": "object",
                "description": "Plain text leaf component.",
                "properties": {"text": {"type": ["string", "object"]}},
                "required": ["text"]
            }
        }
    })
}

pub fn sanitize_slug(slug: &str) -> String {
    let cleaned = rx()
        .slug_clean
        .replace_all(slug.trim(), "-")
        .trim_matches(|c| c == '.' || c == '-')
        .to_string();
    if cleaned.is_empty() {
        "surface".to_string()
    } else {
        cleaned.chars().take(64).collect()
    }
}

pub fn resolve_json_pointer<'a>(data: &'a Value, pointer: &str) -> Option<&'a Value> {
    if pointer == "/" {
        return Some(data);
    }
    if !pointer.starts_with('/') {
        return None;
    }
    let mut cur = data;
    for raw_part in pointer.trim_start_matches('/').split('/') {
        let part = raw_part.replace("~1", "/").replace("~0", "~");
        match cur {
            Value::Object(map) => {
                cur = map.get(&part)?;
            }
            Value::Array(arr) => {
                if !part.chars().all(|c| c.is_ascii_digit()) || part.is_empty() {
                    return None;
                }
                let idx: usize = part.parse().ok()?;
                cur = arr.get(idx)?;
            }
            _ => return None,
        }
    }
    Some(cur)
}

fn value_type_name(val: &Value) -> &'static str {
    match val {
        Value::Null => "null",
        Value::Bool(_) => "bool",
        Value::Number(n) => {
            if n.is_i64() || n.is_u64() {
                "int"
            } else {
                "float"
            }
        }
        Value::String(_) => "str",
        Value::Array(_) => "list",
        Value::Object(_) => "dict",
    }
}

fn matches_schema_type(val: &Value, expected: &[String]) -> bool {
    for t in expected {
        match t.as_str() {
            "string" if val.is_string() => return true,
            "boolean" if val.is_boolean() => return true,
            "integer" if matches!(val, Value::Number(n) if n.is_i64() || n.is_u64()) => return true,
            "number" if val.is_number() => return true,
            "array" if val.is_array() => return true,
            "object" if val.is_object() => return true,
            _ => {}
        }
    }
    false
}

fn expected_types_from_schema(v: &Value) -> Vec<String> {
    match v {
        Value::String(s) => vec![s.clone()],
        Value::Array(arr) => arr
            .iter()
            .filter_map(|x| x.as_str().map(String::from))
            .collect(),
        _ => Vec::new(),
    }
}

fn scan_data_model_value(val: &Value, ptr: &str, errors: &mut Vec<String>, depth: usize) {
    if depth > 64 {
        let msg = format!("updateDataModel{ptr} exceeds maximum nesting depth (64)");
        if !errors.contains(&msg) {
            errors.push(msg);
        }
        return;
    }
    match val {
        Value::String(s) => {
            if rx().script_injection.is_match(s) {
                let msg = format!(
                    "updateDataModel{ptr} contains forbidden executable/script pattern in string value"
                );
                if !errors.contains(&msg) {
                    errors.push(msg);
                }
            }
        }
        Value::Object(map) => {
            for (k, sub) in map {
                if rx().script_injection.is_match(k) {
                    let msg = format!(
                        "updateDataModel{ptr} has forbidden pattern in key {k:?}"
                    );
                    if !errors.contains(&msg) {
                        errors.push(msg);
                    }
                }
                let child_ptr = format!("{ptr}/{k}");
                scan_data_model_value(sub, &child_ptr, errors, depth + 1);
            }
        }
        Value::Array(arr) => {
            for (idx, item) in arr.iter().enumerate() {
                let child_ptr = format!("{ptr}/{idx}");
                scan_data_model_value(item, &child_ptr, errors, depth + 1);
            }
        }
        _ => {}
    }
}

fn scan_component_value(val: &Value, comp_id: &str, data_model: &Value, errors: &mut Vec<String>) {
    match val {
        Value::String(s) => {
            if rx().script_injection.is_match(s) {
                errors.push(format!(
                    "component '{comp_id}' contains forbidden executable/script pattern in string value"
                ));
            }
        }
        Value::Object(map) => {
            if map.len() == 1 && map.contains_key("@path") {
                match map.get("@path").and_then(Value::as_str) {
                    Some(ptr) if ptr.starts_with('/') => {
                        if let Some(resolved) = resolve_json_pointer(data_model, ptr) {
                            scan_data_model_value(resolved, ptr, errors, 0);
                        } else {
                            errors.push(format!(
                                "component '{comp_id}' @path {ptr:?} does not resolve in updateDataModel"
                            ));
                        }
                    }
                    other => {
                        errors.push(format!(
                            "component '{comp_id}' has invalid @path pointer {other:?} (must start with '/')"
                        ));
                    }
                }
                return;
            }
            for (k, sub) in map {
                if rx().script_injection.is_match(k) {
                    errors.push(format!(
                        "component '{comp_id}' has forbidden pattern in property key {k:?}"
                    ));
                }
                scan_component_value(sub, comp_id, data_model, errors);
            }
        }
        Value::Array(arr) => {
            for item in arr {
                scan_component_value(item, comp_id, data_model, errors);
            }
        }
        _ => {}
    }
}

pub fn validate_a2ui_bundle(bundle: &Value) -> Value {
    let mut errors: Vec<String> = Vec::new();
    let Some(obj) = bundle.as_object() else {
        return json!({"valid": false, "errors": ["bundle root must be a JSON object"], "component_count": 0});
    };
    if obj.get("version").and_then(Value::as_str) != Some("1.0") {
        errors.push(format!(
            "bundle version must be '1.0', got {:?}",
            obj.get("version")
        ));
    }

    let mut allowed_components: serde_json::Map<String, Value> = serde_json::Map::new();
    let mut catalog_id = String::new();
    match obj.get("catalog").and_then(Value::as_object) {
        None => errors.push("missing or invalid 'catalog' object".to_string()),
        Some(cat) => {
            if cat.get("protocolVersion").and_then(Value::as_str) != Some("1.0") {
                errors.push(format!(
                    "catalog.protocolVersion must be '1.0', got {:?}",
                    cat.get("protocolVersion")
                ));
            }
            catalog_id = cat
                .get("catalogId")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string();
            if catalog_id.is_empty() {
                errors.push("catalog.catalogId must be non-empty".to_string());
            }
            match cat.get("components").and_then(Value::as_object) {
                Some(comps) if !comps.is_empty() => allowed_components = comps.clone(),
                _ => errors.push("catalog.components must be a non-empty object".to_string()),
            }
        }
    }

    let Some(messages) = obj.get("messages").and_then(Value::as_array) else {
        errors.push("messages must be a list containing createSurface, updateComponents, and updateDataModel".to_string());
        return json!({"valid": false, "errors": errors, "component_count": 0});
    };
    if messages.len() < 3 {
        errors.push("messages must be a list containing createSurface, updateComponents, and updateDataModel".to_string());
        return json!({"valid": false, "errors": errors, "component_count": 0});
    }

    let known_ops = ["createSurface", "updateComponents", "updateDataModel", "deleteSurface"];
    let mut create_msg: Option<&serde_json::Map<String, Value>> = None;
    let mut update_comp_msg: Option<&serde_json::Map<String, Value>> = None;
    let mut update_data_msg: Option<&serde_json::Map<String, Value>> = None;

    for (idx, msg) in messages.iter().enumerate() {
        let Some(m_obj) = msg.as_object() else {
            errors.push(format!("messages[{idx}] must be an object"));
            continue;
        };
        if m_obj.get("version").and_then(Value::as_str) != Some("1.0") {
            errors.push(format!(
                "messages[{idx}].version must be '1.0', got {:?}",
                m_obj.get("version")
            ));
        }
        let msg_ops: Vec<&String> = m_obj.keys().filter(|k| k.as_str() != "version").collect();
        let unknown_ops: Vec<&String> = msg_ops
            .iter()
            .copied()
            .filter(|k| !known_ops.contains(&k.as_str()))
            .collect();
        if !unknown_ops.is_empty() {
            errors.push(format!(
                "messages[{idx}] has unknown operation key(s): {unknown_ops:?}"
            ));
        }
        if msg_ops.len() != 1 {
            errors.push(format!(
                "messages[{idx}] must contain exactly one A2UI operation key, got {msg_ops:?}"
            ));
            continue;
        }
        match msg_ops[0].as_str() {
            "createSurface" => {
                if create_msg.is_some() {
                    errors.push("duplicate createSurface message in initial bundle".to_string());
                } else {
                    create_msg = m_obj.get("createSurface").and_then(Value::as_object);
                }
            }
            "updateComponents" => {
                if update_comp_msg.is_some() {
                    errors.push("duplicate updateComponents message in initial bundle".to_string());
                } else {
                    update_comp_msg = m_obj.get("updateComponents").and_then(Value::as_object);
                }
            }
            "updateDataModel" => {
                if update_data_msg.is_some() {
                    errors.push("duplicate updateDataModel message in initial bundle".to_string());
                } else {
                    update_data_msg = m_obj.get("updateDataModel").and_then(Value::as_object);
                }
            }
            _ => {}
        }
    }

    if create_msg.is_none() {
        errors.push("missing createSurface message".to_string());
    }
    if update_comp_msg.is_none() {
        errors.push("missing updateComponents message".to_string());
    }
    if update_data_msg.is_none() {
        errors.push("missing updateDataModel message".to_string());
    }
    if !errors.is_empty() {
        return json!({"valid": false, "errors": errors, "component_count": 0});
    }

    let c_msg = create_msg.expect("checked invariant");
    let uc_msg = update_comp_msg.expect("checked invariant");
    let ud_msg = update_data_msg.expect("checked invariant");

    let surface_id = c_msg
        .get("surfaceId")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    if surface_id.trim().is_empty() {
        errors.push("createSurface.surfaceId must be a non-empty string".to_string());
    }
    if c_msg.get("catalogId").and_then(Value::as_str) != Some(catalog_id.as_str()) {
        errors.push(format!(
            "createSurface.catalogId {:?} does not match catalog {:?}",
            c_msg.get("catalogId"),
            catalog_id
        ));
    }
    if uc_msg.get("surfaceId").and_then(Value::as_str) != Some(surface_id.as_str()) {
        errors.push("updateComponents.surfaceId does not match createSurface.surfaceId".to_string());
    }
    if ud_msg.get("surfaceId").and_then(Value::as_str) != Some(surface_id.as_str()) {
        errors.push("updateDataModel.surfaceId does not match createSurface.surfaceId".to_string());
    }
    if ud_msg.get("path").and_then(Value::as_str) != Some("/") {
        errors.push(format!(
            "initial updateDataModel.path must be '/', got {:?}",
            ud_msg.get("path")
        ));
    }

    let empty_obj = json!({});
    let data_model = match ud_msg.get("value") {
        Some(v) if v.is_object() => {
            scan_data_model_value(v, "", &mut errors, 0);
            v
        }
        _ => {
            errors.push("updateDataModel.value must be a JSON object".to_string());
            &empty_obj
        }
    };
    let Some(raw_components) = uc_msg.get("components").and_then(Value::as_array) else {
        errors.push("updateComponents.components must be a non-empty flat list".to_string());
        return json!({"valid": false, "errors": errors, "component_count": 0});
    };
    if raw_components.is_empty() {
        errors.push("updateComponents.components must be a non-empty flat list".to_string());
        return json!({"valid": false, "errors": errors, "component_count": 0});
    }

    let mut by_id: HashMap<String, &serde_json::Map<String, Value>> = HashMap::new();
    let mut edges: HashMap<String, Vec<String>> = HashMap::new();

    for (idx, comp) in raw_components.iter().enumerate() {
        let Some(c_obj) = comp.as_object() else {
            errors.push(format!("components[{idx}] must be an object"));
            continue;
        };
        let Some(cid) = c_obj.get("id").and_then(Value::as_str).filter(|s| !s.trim().is_empty()) else {
            errors.push(format!("components[{idx}] missing valid string 'id'"));
            continue;
        };
        if by_id.contains_key(cid) {
            errors.push(format!("duplicate component id {cid:?}"));
            continue;
        }
        let ctype = c_obj.get("component").and_then(Value::as_str);
        match ctype {
            Some(ct) if allowed_components.contains_key(ct) => {
                if let Some(req_arr) = allowed_components[ct].get("required").and_then(Value::as_array) {
                    for req in req_arr.iter().filter_map(Value::as_str) {
                        if !c_obj.contains_key(req) {
                            errors.push(format!(
                                "component '{cid}' ({ct}) missing required property {req:?}"
                            ));
                        }
                    }
                }
            }
            other => {
                errors.push(format!(
                    "component '{cid}' uses uncataloged component type {other:?}"
                ));
            }
        }
        by_id.insert(cid.to_string(), c_obj);
        let mut child_refs = Vec::new();
        if let Some(child_v) = c_obj.get("child") {
            match child_v.as_str() {
                Some(s) if !s.is_empty() => child_refs.push(s.to_string()),
                _ => errors.push(format!(
                    "component '{cid}'.child must be a non-empty component id string"
                )),
            }
        }
        if let Some(children_v) = c_obj.get("children") {
            match children_v.as_array() {
                Some(arr)
                    if arr
                        .iter()
                        .all(|x| x.as_str().map(|s| !s.is_empty()).unwrap_or(false)) =>
                {
                    for x in arr {
                        child_refs.push(x.as_str().expect("checked invariant").to_string());
                    }
                }
                _ => errors.push(format!(
                    "component '{cid}'.children must be a list of component id strings"
                )),
            }
        }
        edges.insert(cid.to_string(), child_refs);

        let prop_defs = ctype
            .and_then(|ct| allowed_components.get(ct))
            .and_then(|d| d.get("properties"))
            .and_then(Value::as_object);
        for (prop_k, prop_v) in c_obj {
            if matches!(prop_k.as_str(), "id" | "component" | "child" | "children") {
                continue;
            }
            scan_component_value(prop_v, cid, data_model, &mut errors);
            if let Some(expected_val) = prop_defs
                .and_then(|pd| pd.get(prop_k))
                .and_then(|d| d.get("type"))
            {
                let expected_t = expected_types_from_schema(expected_val);
                if let Some(pmap) = prop_v.as_object() {
                    if pmap.len() == 1 && pmap.contains_key("@path") {
                        if let Some(ptr) = pmap.get("@path").and_then(Value::as_str) {
                            if let Some(resolved_v) = resolve_json_pointer(data_model, ptr) {
                                let non_obj: Vec<String> = expected_t
                                    .iter()
                                    .filter(|t| t.as_str() != "object")
                                    .cloned()
                                    .collect();
                                let check_t = if non_obj.is_empty() { &expected_t } else { &non_obj };
                                if !matches_schema_type(resolved_v, check_t) {
                                    errors.push(format!(
                                        "component '{cid}'.{prop_k} @path target has invalid type {} (expected {check_t:?})",
                                        value_type_name(resolved_v)
                                    ));
                                }
                            }
                        }
                        continue;
                    }
                }
                if !matches_schema_type(prop_v, &expected_t) {
                    errors.push(format!(
                        "component '{cid}'.{prop_k} has invalid type {} (expected {expected_t:?})",
                        value_type_name(prop_v)
                    ));
                }
            }
        }
    }

    if !by_id.contains_key("root") {
        errors.push("updateComponents.components must include an entry with id='root'".to_string());
    } else {
        for (cid, refs) in &edges {
            for r in refs {
                if !by_id.contains_key(r) {
                    errors.push(format!(
                        "component '{cid}' references non-existent child id {r:?}"
                    ));
                }
            }
        }
        let mut state: HashMap<String, u8> = HashMap::new();
        let mut reachable: HashSet<String> = HashSet::new();
        fn dfs(
            node: &str,
            by_id: &HashMap<String, &serde_json::Map<String, Value>>,
            edges: &HashMap<String, Vec<String>>,
            state: &mut HashMap<String, u8>,
            reachable: &mut HashSet<String>,
            errors: &mut Vec<String>,
        ) {
            state.insert(node.to_string(), 1);
            reachable.insert(node.to_string());
            if let Some(nxts) = edges.get(node) {
                for nxt in nxts {
                    if !by_id.contains_key(nxt) {
                        continue;
                    }
                    match state.get(nxt).copied().unwrap_or(0) {
                        1 => errors.push(format!(
                            "cycle detected in component graph involving '{node}' -> '{nxt}'"
                        )),
                        0 => dfs(nxt, by_id, edges, state, reachable, errors),
                        _ => {}
                    }
                }
            }
            state.insert(node.to_string(), 2);
        }
        dfs("root", &by_id, &edges, &mut state, &mut reachable, &mut errors);
        let mut orphans: Vec<String> = by_id
            .keys()
            .filter(|k| !reachable.contains(*k))
            .cloned()
            .collect();
        orphans.sort();
        if !orphans.is_empty() {
            errors.push(format!(
                "unreachable orphan component(s) not connected from 'root': {orphans:?}"
            ));
        }
    }

    json!({
        "valid": errors.is_empty(),
        "surface_id": surface_id,
        "catalog_id": catalog_id,
        "component_count": by_id.len(),
        "errors": errors,
    })
}

pub fn compile_spec_to_a2ui(spec: &Value, surface_id: &str) -> Value {
    let title = spec
        .get("title")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .unwrap_or("Deepmodebot Visual Cockpit");
    let subtitle = spec.get("subtitle").and_then(Value::as_str).unwrap_or("");
    let mode_badge = spec
        .get("mode_badge")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .unwrap_or("A2UI 1.0 · Operate");

    let metrics: Vec<Value> = spec
        .get("metrics")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .map(|m| {
                    json!({
                        "label": m.get("label").and_then(Value::as_str).unwrap_or(""),
                        "value": m.get("value").cloned().unwrap_or(json!(0)),
                        "tone": m.get("tone").and_then(Value::as_str).unwrap_or("neutral"),
                    })
                })
                .collect()
        })
        .unwrap_or_default();

    let suggestions: Vec<Value> = spec
        .get("suggestions")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .enumerate()
                .map(|(idx, s)| {
                    let ev: Vec<String> = s
                        .get("evidence")
                        .and_then(Value::as_array)
                        .map(|a| {
                            a.iter()
                                .map(|e| e.as_str().map(String::from).unwrap_or_else(|| e.to_string()))
                                .collect()
                        })
                        .unwrap_or_default();
                    json!({
                        "priority": s.get("priority").and_then(Value::as_str).unwrap_or("P1"),
                        "kind": s.get("kind").and_then(Value::as_str).unwrap_or("gap"),
                        "title": s.get("title").and_then(Value::as_str).unwrap_or(""),
                        "evidence": ev,
                        "prompt": s.get("prompt").and_then(Value::as_str).unwrap_or(""),
                        "selected": s.get("selected").and_then(Value::as_bool).unwrap_or(idx == 0),
                    })
                })
                .collect()
        })
        .unwrap_or_default();

    let decisions: Vec<Value> = spec
        .get("decisions")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .enumerate()
                .map(|(idx, d)| {
                    let mut opts: Vec<String> = d
                        .get("options")
                        .and_then(Value::as_array)
                        .map(|a| {
                            a.iter()
                                .map(|o| o.as_str().map(String::from).unwrap_or_else(|| o.to_string()))
                                .collect()
                        })
                        .unwrap_or_default();
                    let choice = d
                        .get("choice")
                        .and_then(Value::as_str)
                        .map(String::from)
                        .or_else(|| opts.first().cloned())
                        .unwrap_or_else(|| "Proceed".to_string());
                    if opts.is_empty() {
                        opts.push(choice.clone());
                    }
                    json!({
                        "id": d.get("id").and_then(Value::as_str).map(String::from).unwrap_or_else(|| format!("d{}", idx + 1)),
                        "question": d.get("question").and_then(Value::as_str).unwrap_or(""),
                        "choice": choice,
                        "options": opts,
                        "why": d.get("why").and_then(Value::as_str).unwrap_or(""),
                        "reverse": d.get("reverse").and_then(Value::as_str).unwrap_or(""),
                    })
                })
                .collect()
        })
        .unwrap_or_default();

    let mut findings: Vec<Value> = spec
        .get("findings")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .map(|f| {
                    json!({
                        "severity": f.get("severity").and_then(Value::as_str).unwrap_or("P1"),
                        "category": f.get("category").and_then(Value::as_str).unwrap_or("audit"),
                        "location": f.get("location").and_then(Value::as_str).unwrap_or(""),
                        "detail": f.get("detail").and_then(Value::as_str).unwrap_or(""),
                    })
                })
                .collect()
        })
        .unwrap_or_default();

    // Support timeline / comparison entries in generic specs by projecting them into findings
    if let Some(timeline) = spec.get("timeline").and_then(Value::as_array) {
        for item in timeline {
            findings.push(json!({
                "severity": item.get("severity").and_then(Value::as_str).unwrap_or("P2"),
                "category": "timeline",
                "location": item.get("at").or_else(|| item.get("time")).and_then(Value::as_str).unwrap_or("event"),
                "detail": item.get("label").or_else(|| item.get("detail")).and_then(Value::as_str).unwrap_or(""),
            }));
        }
    }
    if let Some(comparisons) = spec.get("comparison").and_then(Value::as_array) {
        for item in comparisons {
            findings.push(json!({
                "severity": item.get("severity").and_then(Value::as_str).unwrap_or("P1"),
                "category": "comparison",
                "location": item.get("dimension").or_else(|| item.get("label")).and_then(Value::as_str).unwrap_or("diff"),
                "detail": item.get("detail").or_else(|| item.get("delta")).and_then(Value::as_str).unwrap_or(""),
            }));
        }
    }

    let data_model = json!({
        "meta": {
            "title": title,
            "subtitle": subtitle,
            "modeBadge": mode_badge,
            "generatedAt": now_iso8601(),
        },
        "metrics": metrics,
        "suggestions": suggestions,
        "decisions": decisions,
        "findings": findings,
    });

    let mut components: Vec<Value> = Vec::new();
    let mut root_children: Vec<String> = Vec::new();

    if !data_model["metrics"].as_array().expect("checked invariant").is_empty() {
        let mut metric_ids = Vec::new();
        for idx in 0..data_model["metrics"].as_array().expect("checked invariant").len() {
            let mid = format!("metric_{idx}");
            metric_ids.push(mid.clone());
            components.push(json!({
                "id": mid,
                "component": "MetricTile",
                "label": {"@path": format!("/metrics/{idx}/label")},
                "value": {"@path": format!("/metrics/{idx}/value")},
                "tone": {"@path": format!("/metrics/{idx}/tone")},
            }));
        }
        components.push(json!({"id": "metrics_strip", "component": "MetricStrip", "children": metric_ids}));
        root_children.push("metrics_strip".to_string());
    }

    if !data_model["decisions"].as_array().expect("checked invariant").is_empty() {
        let mut dec_ids = Vec::new();
        for (idx, dec) in data_model["decisions"].as_array().expect("checked invariant").iter().enumerate() {
            let did = format!("decision_{idx}");
            let dec_id = dec["id"].as_str().unwrap_or("");
            dec_ids.push(did.clone());
            components.push(json!({
                "id": did,
                "component": "DecisionCard",
                "decisionId": dec_id,
                "question": {"@path": format!("/decisions/{idx}/question")},
                "choice": {"@path": format!("/decisions/{idx}/choice")},
                "options": {"@path": format!("/decisions/{idx}/options")},
                "why": {"@path": format!("/decisions/{idx}/why")},
                "reverse": {"@path": format!("/decisions/{idx}/reverse")},
                "action": {
                    "event": {
                        "name": "override_decision",
                        "context": {
                            "decisionId": dec_id,
                            "choice": {"@path": format!("/decisions/{idx}/choice")},
                        }
                    }
                }
            }));
        }
        components.push(json!({
            "id": "decisions_section",
            "component": "Section",
            "heading": "Converged Decisions & Trade-offs",
            "summary": "Agent-recommended choices pre-selected; click any option to override and export back.",
            "children": dec_ids,
        }));
        root_children.push("decisions_section".to_string());
    }

    if !data_model["suggestions"].as_array().expect("checked invariant").is_empty() {
        let mut sug_ids = Vec::new();
        for idx in 0..data_model["suggestions"].as_array().expect("checked invariant").len() {
            let sid = format!("suggestion_{idx}");
            sug_ids.push(sid.clone());
            components.push(json!({
                "id": sid,
                "component": "SuggestionCard",
                "itemIndex": idx,
                "priority": {"@path": format!("/suggestions/{idx}/priority")},
                "kind": {"@path": format!("/suggestions/{idx}/kind")},
                "title": {"@path": format!("/suggestions/{idx}/title")},
                "evidence": {"@path": format!("/suggestions/{idx}/evidence")},
                "prompt": {"@path": format!("/suggestions/{idx}/prompt")},
                "selected": {"@path": format!("/suggestions/{idx}/selected")},
                "action": {
                    "event": {
                        "name": "run_suggested_prompt",
                        "context": {
                            "priority": {"@path": format!("/suggestions/{idx}/priority")},
                            "prompt": {"@path": format!("/suggestions/{idx}/prompt")},
                        }
                    }
                }
            }));
        }
        components.push(json!({
            "id": "suggestions_section",
            "component": "Section",
            "heading": "Ranked Hardcore /deep Prompts",
            "summary": "Filter by priority or category, inspect file:line receipts, or combine multiple prompts.",
            "children": sug_ids,
        }));
        root_children.push("suggestions_section".to_string());
    }

    if !data_model["findings"].as_array().expect("checked invariant").is_empty() {
        let mut find_ids = Vec::new();
        for idx in 0..data_model["findings"].as_array().expect("checked invariant").len() {
            let fid = format!("finding_{idx}");
            find_ids.push(fid.clone());
            components.push(json!({
                "id": fid,
                "component": "FindingRow",
                "severity": {"@path": format!("/findings/{idx}/severity")},
                "category": {"@path": format!("/findings/{idx}/category")},
                "location": {"@path": format!("/findings/{idx}/location")},
                "detail": {"@path": format!("/findings/{idx}/detail")},
            }));
        }
        components.push(json!({
            "id": "findings_section",
            "component": "Section",
            "heading": "Prosecutor & Diff Audit Evidence",
            "summary": "Verified file:line observations, risk signals, and deterministic gate checks.",
            "children": find_ids,
        }));
        root_children.push("findings_section".to_string());
    }

    if root_children.is_empty() {
        components.push(json!({
            "id": "empty_note",
            "component": "Text",
            "text": "No findings, suggestions, or decisions in payload."
        }));
        root_children.push("empty_note".to_string());
    }

    components.push(json!({"id": "export_btn_label", "component": "Text", "text": "Dispatch selection to agent"}));
    components.push(json!({
        "id": "export_btn",
        "component": "ActionButton",
        "child": "export_btn_label",
        "variant": "primary",
        "action": {
            "event": {
                "name": "submit_cockpit_selection",
                "context": {
                    "suggestions": {"@path": "/suggestions"},
                    "decisions": {"@path": "/decisions"},
                }
            }
        }
    }));
    root_children.push("export_btn".to_string());

    components.insert(
        0,
        json!({
            "id": "root",
            "component": "SurfaceShell",
            "title": {"@path": "/meta/title"},
            "subtitle": {"@path": "/meta/subtitle"},
            "modeBadge": {"@path": "/meta/modeBadge"},
            "children": root_children,
        }),
    );

    json!({
        "protocol": "A2UI",
        "version": "1.0",
        "catalog": default_catalog(),
        "messages": [
            {
                "version": "1.0",
                "createSurface": {
                    "surfaceId": surface_id,
                    "catalogId": CATALOG_ID,
                }
            },
            {
                "version": "1.0",
                "updateComponents": {
                    "surfaceId": surface_id,
                    "components": components,
                }
            },
            {
                "version": "1.0",
                "updateDataModel": {
                    "surfaceId": surface_id,
                    "path": "/",
                    "value": data_model,
                }
            }
        ]
    })
}

pub fn safe_json_for_html_script(payload: &Value) -> String {
    let raw = serde_json::to_string_pretty(payload).unwrap_or_else(|_| "{}".to_string());
    raw.replace('<', "\\u003c")
        .replace('\u{2028}', "\\u2028")
        .replace('\u{2029}', "\\u2029")
}

pub fn render_html_cockpit(bundle: &Value, page_title: &str) -> String {
    let safe_title = page_title
        .replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;")
        .replace('"', "&quot;");
    let embedded = safe_json_for_html_script(bundle);
    rx().placeholder
        .replace_all(HTML_TEMPLATE, |caps: &regex::Captures| {
            if &caps[0] == "__PAGE_TITLE__" {
                safe_title.clone()
            } else {
                embedded.clone()
            }
        })
        .into_owned()
}

pub fn prune_old_gen_ui_surfaces(gen_base: &Path, safe_root: &Path, keep: usize) {
    if !gen_base.is_dir() || is_symlink_or_junction(gen_base) {
        return;
    }
    let Ok(rd) = fs::read_dir(gen_base) else {
        return;
    };
    let mut dirs: Vec<(u128, PathBuf)> = rd
        .flatten()
        .map(|e| e.path())
        .filter(|p| p.is_dir() && !is_symlink_or_junction(p))
        .map(|p| {
            let mtime = fs::metadata(&p)
                .and_then(|m| m.modified())
                .ok()
                .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
                .map(|d| d.as_nanos())
                .unwrap_or(0);
            (mtime, p)
        })
        .collect();
    if dirs.len() <= keep {
        return;
    }
    dirs.sort_by(|a, b| b.0.cmp(&a.0));
    for (_, old_d) in dirs.into_iter().skip(keep) {
        if ensure_contained(&old_d, safe_root).is_ok() {
            let _ = fs::remove_dir_all(&old_d);
        }
    }
}

pub fn write_surface_artifacts(
    root: &Path,
    slug: &str,
    spec: &Value,
    open_browser: bool,
) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    let clean_slug = sanitize_slug(slug);
    let gen_base = safe_root.join(".scratch").join("gen-ui");
    let out_dir = gen_base.join(&clean_slug);
    ensure_contained(&out_dir, &safe_root)?;
    fs::create_dir_all(&out_dir).map_err(|e| e.to_string())?;
    ensure_contained(&out_dir, &gen_base)?;

    let surface_id = format!("deepmodebot-{clean_slug}-surface");
    let bundle = compile_spec_to_a2ui(spec, &surface_id);
    let validation = validate_a2ui_bundle(&bundle);
    if !validation["valid"].as_bool().unwrap_or(false) {
        return Err(format!(
            "generated A2UI bundle failed validation: {}",
            validation["errors"]
        ));
    }

    let a2ui_path = out_dir.join("surface.a2ui.json");
    let html_path = out_dir.join("index.html");
    ensure_contained(&a2ui_path, &out_dir)?;
    ensure_contained(&html_path, &out_dir)?;
    let a2ui_text = format!(
        "{}\n",
        serde_json::to_string_pretty(&bundle).unwrap_or_default()
    );
    atomic_write_text_contained(&a2ui_path, &a2ui_text, &safe_root)?;
    let page_title = spec
        .get("title")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .unwrap_or("Deepmodebot Visual Cockpit");
    let html_text = render_html_cockpit(&bundle, page_title);
    atomic_write_text_contained(&html_path, &html_text, &safe_root)?;
    prune_old_gen_ui_surfaces(&gen_base, &safe_root, 8);

    let html_uri = Url::from_file_path(dmb_core::paths::real_path(&html_path))
        .map(|u| u.to_string())
        .unwrap_or_else(|_| format!("file://{}", html_path.to_string_lossy().replace('\\', "/")));

    let mut opened = false;
    if open_browser {
        #[cfg(windows)]
        {
            let abs_path_str = dmb_core::paths::real_path(&html_path)
                .to_string_lossy()
                .into_owned();
            opened = dmb_core::process::run_cmd(
                "rundll32.exe",
                &["url.dll,FileProtocolHandler", &abs_path_str],
            )
            .code
                == 0;
        }
        #[cfg(target_os = "macos")]
        {
            opened = dmb_core::process::run_cmd("open", &[&html_uri]).code == 0;
        }
        #[cfg(all(unix, not(target_os = "macos")))]
        {
            opened = dmb_core::process::run_cmd("xdg-open", &[&html_uri]).code == 0;
        }
    }

    Ok(json!({
        "valid": true,
        "protocol": "A2UI",
        "version": "1.0",
        "surface_id": surface_id,
        "slug": clean_slug,
        "component_count": validation["component_count"],
        "a2ui_path": a2ui_path.to_string_lossy().to_string(),
        "html_path": html_path.to_string_lossy().to_string(),
        "html_uri": html_uri,
        "opened_browser": opened,
    }))
}

pub fn generate_from_suggest(
    root: &Path,
    slug: &str,
    limit: usize,
    open_browser: bool,
    precomputed: Option<Value>,
) -> Result<Value, String> {
    let report = match precomputed {
        Some(v) => v,
        None => crate::prompt_tools::suggest_prompts(root, limit)?,
    };
    let report_root = PathBuf::from(report["root"].as_str().unwrap_or("."));
    let name = report_root
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("repo");
    let overclaim_hits = report["overclaim_hits"].as_u64().unwrap_or(0);
    let broken_link_hits = report["broken_link_hits"].as_u64().unwrap_or(0);
    let verify_len = report["verify_skills"]
        .as_array()
        .map(|a| a.len())
        .unwrap_or(0);
    let sug_len = report["suggestions"]
        .as_array()
        .map(|a| a.len())
        .unwrap_or(0);
    let total_tasks = report["total_leverage_tasks"]
        .as_u64()
        .unwrap_or(sug_len as u64);

    let findings: Vec<Value> = report["core_modules"]
        .as_array()
        .map(|arr| {
            arr.iter()
                .map(|m| {
                    json!({
                        "severity": "P1",
                        "category": "core-module",
                        "location": m["path"].as_str().unwrap_or(""),
                        "detail": format!(
                            "{} lines — top Hardcore Mode architectural ceiling candidate",
                            m["lines"]
                        ),
                    })
                })
                .collect()
        })
        .unwrap_or_default();

    let spec = json!({
        "title": format!("Full-Scope High-Leverage Task & Gap Cockpit ({name})"),
        "subtitle": report["root"],
        "mode_badge": "A2UI 1.0 · /suggest · full-scope",
        "metrics": [
            {"label": "Code files", "value": report["code_file_count"], "tone": "neutral"},
            {"label": "Active diff", "value": report["diff_size"], "tone": "neutral"},
            {"label": "Overclaim hits", "value": overclaim_hits, "tone": if overclaim_hits > 0 { "warn" } else { "ok" }},
            {"label": "Broken doc links", "value": broken_link_hits, "tone": if broken_link_hits > 0 { "warn" } else { "ok" }},
            {"label": "Verify skills", "value": verify_len, "tone": if verify_len > 0 { "ok" } else { "warn" }},
            {"label": "High-leverage tasks", "value": format!("{sug_len}/{total_tasks}"), "tone": "neutral"},
        ],
        "suggestions": report["suggestions"],
        "findings": findings,
    });
    let ui_meta = write_surface_artifacts(&report_root, slug, &spec, open_browser)?;
    Ok(json!({
        "suggest_report": report,
        "ui_surface": ui_meta,
    }))
}

pub fn generate_from_grill(
    root: &Path,
    slug: &str,
    base: Option<&str>,
    custom_spec: Option<Value>,
    open_browser: bool,
) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    let name = safe_root
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("repo");
    if let Some(mut spec) = custom_spec {
        if let Some(obj) = spec.as_object_mut() {
            obj.entry("title")
                .or_insert_with(|| json!(format!("Decision & Plan Grill Cockpit ({name})")));
            obj.entry("subtitle")
                .or_insert_with(|| json!(safe_root.to_string_lossy().to_string()));
            obj.entry("mode_badge")
                .or_insert_with(|| json!("A2UI 1.0 · grill"));
        }
        return write_surface_artifacts(&safe_root, slug, &spec, open_browser);
    }

    let diff = crate::self_grill::inspect_diff(&safe_root, base, false, None)?;
    let mut findings = Vec::new();
    if let Some(arr) = diff["sensitive_paths"].as_array() {
        for p in arr {
            findings.push(json!({
                "severity": "P0",
                "category": "sensitive-path",
                "location": p.as_str().unwrap_or(""),
                "detail": "Touches trust, auth, secret, or harness boundary",
            }));
        }
    }
    if let Some(arr) = diff["toy_shortcuts"].as_array() {
        for s in arr {
            findings.push(json!({
                "severity": if s["critical"].as_bool().unwrap_or(false) { "P0" } else { "P1" },
                "category": s["kind"].as_str().unwrap_or("shortcut"),
                "location": format!("{}:{}", s["path"].as_str().unwrap_or(""), s["line"]),
                "detail": s["text"].as_str().unwrap_or(""),
            }));
        }
    }
    if let Some(arr) = diff["workaround_smells"].as_array() {
        for w in arr {
            findings.push(json!({
                "severity": "P1",
                "category": w["kind"].as_str().unwrap_or("smell"),
                "location": format!("{}:{}", w["path"].as_str().unwrap_or(""), w["line"]),
                "detail": w["text"].as_str().unwrap_or(""),
            }));
        }
    }
    if let Some(arr) = diff["added_comments"].as_array() {
        for c in arr.iter().take(15) {
            findings.push(json!({
                "severity": "P2",
                "category": "added-comment",
                "location": format!("{}:{}", c["path"].as_str().unwrap_or(""), c["line"]),
                "detail": c["text"].as_str().unwrap_or(""),
            }));
        }
    }
    let sens_len = diff["sensitive_paths"].as_array().map(|a| a.len()).unwrap_or(0);
    let toy_cnt = diff["toy_shortcut_count"].as_u64().unwrap_or(0);
    let cmt_cnt = diff["added_comment_count"].as_u64().unwrap_or(0);
    let spec = json!({
        "title": format!("Self-Grill & Prosecutor Diff Cockpit ({name})"),
        "subtitle": safe_root.to_string_lossy().to_string(),
        "mode_badge": "A2UI 1.0 · self-grill",
        "metrics": [
            {"label": "Measured size", "value": diff["measured_size"], "tone": "neutral"},
            {"label": "Changed files", "value": diff["file_count"], "tone": "neutral"},
            {"label": "Lines +/-", "value": format!("+{}/-{}", diff["lines_added"], diff["lines_deleted"]), "tone": "neutral"},
            {"label": "Sensitive paths", "value": sens_len, "tone": if sens_len > 0 { "warn" } else { "ok" }},
            {"label": "Toy shortcuts", "value": toy_cnt, "tone": if toy_cnt > 0 { "warn" } else { "ok" }},
            {"label": "Added comments", "value": cmt_cnt, "tone": if cmt_cnt > 0 { "warn" } else { "ok" }},
        ],
        "findings": findings,
    });
    write_surface_artifacts(&safe_root, slug, &spec, open_browser)
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(cmd) = args.first().map(String::as_str) else {
        eprintln!("usage: gen-ui <from-suggest|from-grill|render|validate-a2ui> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match cmd {
        "-h" | "--help" | "help" => {
            println!("gen-ui <from-suggest|from-grill|render|validate-a2ui>");
            ExitCode::SUCCESS
        }
        "from-suggest" => cli_from_suggest(rest),
        "from-grill" => cli_from_grill(rest),
        "render" => cli_render(rest),
        "validate-a2ui" | "validate" => cli_validate(rest),
        other => {
            eprintln!("gen-ui: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

fn cli_from_suggest(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut slug = "suggest".to_string();
    let mut limit = 0usize;
    let mut open = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--slug" => match next_val(args, &mut i, "--slug") {
                Ok(v) => slug = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--limit" => match next_val(args, &mut i, "--limit").and_then(|v| v.parse().map_err(|_| "invalid --limit".to_string())) {
                Ok(v) => limit = v,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--open" => open = true,
            "--json" => as_json = true,
            other => {
                eprintln!("gen-ui from-suggest: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(root) = root else {
        eprintln!("gen-ui from-suggest requires --root");
        return ExitCode::from(2);
    };
    match generate_from_suggest(&root, &slug, limit, open, None) {
        Ok(res) => {
            let ui = &res["ui_surface"];
            if as_json {
                println!("{}", serde_json::to_string_pretty(ui).unwrap_or_default());
            } else {
                println!("A2UI 1.0 surface: {}", ui["a2ui_path"].as_str().unwrap_or(""));
                println!("Interactive HTML: {}", ui["html_path"].as_str().unwrap_or(""));
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("gen-ui from-suggest: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_from_grill(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut slug = "grill".to_string();
    let mut base: Option<String> = None;
    let mut spec_stdin = false;
    let mut spec_file: Option<PathBuf> = None;
    let mut open = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--slug" => match next_val(args, &mut i, "--slug") {
                Ok(v) => slug = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--base" => match next_val(args, &mut i, "--base") {
                Ok(v) => base = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--spec-stdin" => spec_stdin = true,
            "--spec-file" => match next_val(args, &mut i, "--spec-file") {
                Ok(v) => spec_file = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--open" => open = true,
            "--json" => as_json = true,
            other => {
                eprintln!("gen-ui from-grill: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(root) = root else {
        eprintln!("gen-ui from-grill requires --root");
        return ExitCode::from(2);
    };
    let custom = if spec_stdin {
        match read_stdin_to_string()
            .and_then(|s| serde_json::from_str::<Value>(&s).map_err(|e| e.to_string()))
        {
            Ok(v) => Some(v),
            Err(e) => {
                eprintln!("gen-ui from-grill: invalid spec stdin: {e}");
                return ExitCode::from(2);
            }
        }
    } else if let Some(sf) = spec_file {
        match fs::read_to_string(&sf)
            .map_err(|e| e.to_string())
            .and_then(|s| serde_json::from_str::<Value>(&s).map_err(|e| e.to_string()))
        {
            Ok(v) => Some(v),
            Err(e) => {
                eprintln!("gen-ui from-grill: invalid spec file: {e}");
                return ExitCode::from(2);
            }
        }
    } else {
        None
    };
    match generate_from_grill(&root, &slug, base.as_deref(), custom, open) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            } else {
                println!("A2UI 1.0 surface: {}", res["a2ui_path"].as_str().unwrap_or(""));
                println!("Interactive HTML: {}", res["html_path"].as_str().unwrap_or(""));
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("gen-ui from-grill: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_render(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut use_stdin = false;
    let mut file: Option<PathBuf> = None;
    let mut open = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--slug" => match next_val(args, &mut i, "--slug") {
                Ok(v) => slug = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--stdin" => use_stdin = true,
            "--file" => match next_val(args, &mut i, "--file") {
                Ok(v) => file = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--open" => open = true,
            "--json" => as_json = true,
            other => {
                eprintln!("gen-ui render: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(root), Some(slug)) = (root, slug) else {
        eprintln!("gen-ui render requires --root and --slug");
        return ExitCode::from(2);
    };
    let raw = if let Some(f) = file {
        match fs::read_to_string(&f) {
            Ok(s) => s,
            Err(e) => {
                eprintln!("gen-ui render: failed to read {}: {e}", f.display());
                return ExitCode::from(2);
            }
        }
    } else if use_stdin {
        match read_stdin_to_string() {
            Ok(s) => s,
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(2);
            }
        }
    } else {
        match read_stdin_to_string() {
            Ok(s) => s,
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(2);
            }
        }
    };
    let spec: Value = match serde_json::from_str(&raw) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("gen-ui render: invalid JSON spec: {e}");
            return ExitCode::from(2);
        }
    };
    match write_surface_artifacts(&root, &slug, &spec, open) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            } else {
                println!("A2UI 1.0 surface: {}", res["a2ui_path"].as_str().unwrap_or(""));
                println!("Interactive HTML: {}", res["html_path"].as_str().unwrap_or(""));
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("gen-ui render: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_validate(args: &[String]) -> ExitCode {
    let mut file: Option<PathBuf> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--file" => match next_val(args, &mut i, "--file") {
                Ok(v) => file = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other if !other.starts_with("--") && file.is_none() => file = Some(PathBuf::from(other)),
            other => {
                eprintln!("gen-ui validate-a2ui: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(file) = file else {
        eprintln!("gen-ui validate-a2ui requires --file");
        return ExitCode::from(2);
    };
    let raw = match fs::read_to_string(&file) {
        Ok(s) => s,
        Err(e) => {
            eprintln!("gen-ui validate-a2ui: {e}");
            return ExitCode::from(2);
        }
    };
    let bundle: Value = match serde_json::from_str(&raw) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("gen-ui validate-a2ui: invalid JSON: {e}");
            return ExitCode::from(2);
        }
    };
    let res = validate_a2ui_bundle(&bundle);
    if as_json {
        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
    } else if res["valid"].as_bool().unwrap_or(false) {
        println!(
            "OK ({} components on {})",
            res["component_count"],
            res["surface_id"].as_str().unwrap_or("")
        );
    } else if let Some(errs) = res["errors"].as_array() {
        for err in errs {
            eprintln!("ERROR: {}", err.as_str().unwrap_or(""));
        }
    }
    if res["valid"].as_bool().unwrap_or(false) {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(2)
    }
}
