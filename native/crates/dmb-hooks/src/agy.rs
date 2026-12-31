use crate::common::{
    allow_nested_subagents, anti_tamper_write_deny_reason, build_workspace_overview,
    code_quality_directive,
    code_quality_enabled, containment_deny_reason, eval_rule_deny_reason, expand_user_path,
    extra_write_roots_for, extract_omp_edit_targets, find_shell_reward_hack, holdout_command_hit,
    holdout_reason_quoted, holdout_tool_hit, is_any_url, is_nested_env, is_non_scratch_repo_write,
    is_overhead_agent, is_session_url, is_ship_command, path_inside_any, prune_old_files,
    record_thrash_signal, resolve_project_roots, rule_deny_reason, rules_watch_notice,
    rust_only_no_python_deny_reason, sanitize_id, slice_deny_reason, spec_hook_check,
    spec_rubric_directive, spec_rubric_mode, strip_omp_target_wrappers,
    ui_or_motion_contract_deny_reason, unfinished_board_resume_message, worker_brief_path,
    worker_slice_shell_deny_reason, HarnessKind, SpecMode, ThrashSignal, ThrashState,
    AGY_NESTED_REASON, MARK_MAX_AGE_SECS, REWARD_HACK_SUFFIX_AGY_CLAUDE,
};
use dmb_core::paths::{absolute, home_dir, norm_compare_key, real_path};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};
use std::env;
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const WRITE_TOOLS: &[&str] = &[
    "write_file",
    "edit_file",
    "write_to_file",
    "replace_file_content",
    "multi_replace_file_content",
];
const SHELL_TOOLS: &[&str] = &["run_command", "execute_command", "bash"];

struct AgyRegexes {
    activation: Regex,
    read_only_map: Regex,
}

fn arx() -> &'static AgyRegexes {
    static RE: OnceLock<AgyRegexes> = OnceLock::new();
    RE.get_or_init(|| AgyRegexes {
        activation: Regex::new(
            r"^\s*/(?:deepmodebot:)?(?:deep|deepmodebot|suggest|research|tournament|review-pr|land-pr|pr-thread|contribute|project-brief)\b",
        )
        .expect("valid regex"),
        read_only_map: Regex::new(r"^\s*/(?:deepmodebot:)?(?:review-pr|pr-thread)\b").expect("valid regex"),
    })
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct AgyMarkState {
    #[serde(default = "default_true")]
    active: bool,
    #[serde(default)]
    map_injected: bool,
    #[serde(default)]
    spec_injected: bool,
    #[serde(default)]
    resume_injected: bool,
    #[serde(default)]
    spec_enforced: bool,
    #[serde(default)]
    edited_repo: bool,
    #[serde(default)]
    thrash: ThrashState,
    #[serde(default)]
    gates: crate::common::target::TargetGates,
}

fn default_true() -> bool {
    true
}

fn guard_data_dir() -> PathBuf {
    if let Ok(v) = env::var("PLUGIN_DATA") {
        if !v.is_empty() {
            return PathBuf::from(v);
        }
    }
    home_dir()
        .join(".gemini")
        .join("antigravity")
        .join("deepmodebot-guard")
}

fn conversation_id(event: &Value) -> String {
    let raw = event
        .get("conversationId")
        .or_else(|| event.get("session_id"))
        .and_then(Value::as_str)
        .unwrap_or("");
    sanitize_id(raw)
}

fn session_mark_path_for_id(id: &str) -> Option<PathBuf> {
    let clean = sanitize_id(id);
    if clean.is_empty() {
        None
    } else {
        Some(guard_data_dir().join("active-sessions").join(clean))
    }
}

fn session_mark_path(event: &Value) -> Option<PathBuf> {
    let id = conversation_id(event);
    session_mark_path_for_id(&id)
}

fn read_mark_state(mark_path: &Path) -> Option<AgyMarkState> {
    let raw = fs::read_to_string(mark_path).ok()?;
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Some(AgyMarkState {
            active: true,
            ..Default::default()
        });
    }
    match serde_json::from_str::<Value>(trimmed) {
        Ok(Value::Object(map)) => Some(AgyMarkState {
            active: map.get("active").and_then(Value::as_bool).unwrap_or(true),
            map_injected: map
                .get("mapInjected")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            spec_injected: map
                .get("specInjected")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            resume_injected: map
                .get("resumeInjected")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            spec_enforced: map
                .get("specEnforced")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            edited_repo: map
                .get("editedRepo")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            gates: map.get("gates").and_then(|v| serde_json::from_value(v.clone()).ok()).unwrap_or_default(),
            thrash: map
                .get("thrash")
                .and_then(|v| serde_json::from_value::<ThrashState>(v.clone()).ok())
                .unwrap_or_default(),
        }),
        _ => Some(AgyMarkState {
            active: true,
            ..Default::default()
        }),
    }
}

fn write_mark_state(mark_path: &Path, state: &AgyMarkState) {
    if let Some(parent) = mark_path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(s) = serde_json::to_string(state) {
        let _ = fs::write(mark_path, s);
    }
}

fn mark_session_active(
    mark_path: &Path,
    prev_state: Option<&AgyMarkState>,
    active: bool,
    spec_enforced: bool,
    reset_thrash: bool,
) -> AgyMarkState {
    if let Some(folder) = mark_path.parent() {
        let _ = fs::create_dir_all(folder);
        prune_old_files(folder, MARK_MAX_AGE_SECS);
    }
    let existing = prev_state
        .cloned()
        .or_else(|| read_mark_state(mark_path))
        .unwrap_or_default();
    let next = AgyMarkState {
        active,
        map_injected: existing.map_injected,
        spec_injected: existing.spec_injected,
        resume_injected: existing.resume_injected,
        spec_enforced,
        edited_repo: existing.edited_repo,
        gates: existing.gates,
        thrash: if reset_thrash {
            ThrashState::default()
        } else {
            existing.thrash
        },
    };
    write_mark_state(mark_path, &next);
    next
}

fn maybe_inject_resume_step(
    root: &Path,
    conv_id: &str,
    spec_mode: SpecMode,
    read_only: bool,
    mark_path: Option<&Path>,
    state: &mut AgyMarkState,
    steps: &mut Vec<Value>,
) {
    if spec_mode == SpecMode::Off || read_only || state.resume_injected {
        return;
    }
    let Some(msg) = unfinished_board_resume_message(root, conv_id) else {
        return;
    };
    state.resume_injected = true;
    if let Some(mp) = mark_path {
        write_mark_state(mp, state);
    }
    steps.push(json!({
        "systemMessage": {
            "systemMessage": msg,
            "metadata": {
                "source": "deepmodebot",
                "kind": "spec-resume"
            }
        }
    }));
}

fn claim_rules_notice(event: &Value) -> bool {
    let id = conversation_id(event);
    if id.is_empty() {
        let inv = event.get("invocationNum").and_then(Value::as_i64);
        return inv.is_none() || inv <= Some(1);
    }
    let folder = guard_data_dir().join("rules-notice");
    let mark = folder.join(&id);
    if mark.exists() {
        return false;
    }
    if fs::create_dir_all(&folder).is_ok() {
        prune_old_files(&folder, MARK_MAX_AGE_SECS);
        let _ = fs::write(&mark, "");
    }
    true
}

fn rules_notice_step(cwd: &Path) -> Option<Value> {
    let raw = rules_watch_notice(cwd, "agy")?;
    let parsed: Value = serde_json::from_str(&raw).ok()?;
    let msg = parsed
        .get("systemMessage")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())?;
    Some(json!({
        "systemMessage": {
            "systemMessage": msg,
            "metadata": {
                "source": "deepmodebot",
                "kind": "rules-notice"
            }
        }
    }))
}

fn resolve_session_cwd(event: &Value) -> PathBuf {
    if let Some(c) = event.get("cwd").and_then(Value::as_str) {
        let t = c.trim();
        if !t.is_empty() {
            return expand_user_path(t);
        }
    }
    if let Some(arr) = event.get("workspacePaths").and_then(Value::as_array) {
        for item in arr {
            if let Some(s) = item.as_str() {
                let t = s.trim();
                if !t.is_empty() {
                    return expand_user_path(t);
                }
            }
        }
    }
    env::current_dir().unwrap_or_else(|_| PathBuf::from("."))
}

fn allowed_roots_agy(roots: &[PathBuf], event: &Value) -> Vec<PathBuf> {
    let home = home_dir();
    let mut allowed: Vec<PathBuf> = roots.to_vec();
    for surface in ["antigravity", "antigravity-cli", "antigravity-ide"] {
        allowed.push(home.join(".gemini").join(surface).join("brain"));
    }
    if let Some(art) = event.get("artifactDirectoryPath").and_then(Value::as_str) {
        let t = art.trim();
        if !t.is_empty() {
            allowed.push(expand_user_path(t));
        }
    }
    allowed.extend(extra_write_roots_for(roots));
    allowed.into_iter().map(|p| real_path(&p)).collect()
}

fn line_count(text: &str) -> usize {
    if text.is_empty() {
        0
    } else {
        text.split('\n').count()
    }
}

fn written_line_count(args: &Value, is_omp_edit: bool) -> usize {
    let Some(obj) = args.as_object() else {
        return 0;
    };
    if is_omp_edit {
        let body = obj.get("input").and_then(Value::as_str).unwrap_or("");
        return body.lines().filter(|ln| ln.starts_with('+')).count();
    }
    let direct = obj
        .get("Content")
        .or_else(|| obj.get("CodeContent"))
        .or_else(|| obj.get("Replacement"))
        .or_else(|| obj.get("ReplacementContent"))
        .or_else(|| obj.get("content"))
        .or_else(|| obj.get("rewrite"))
        .and_then(Value::as_str)
        .unwrap_or("");
    let mut lines = line_count(direct);
    if let Some(edits) = obj.get("Edits").and_then(Value::as_array) {
        for e in edits {
            if let Some(rep) = e.get("Replacement").and_then(Value::as_str) {
                lines += line_count(rep);
            }
        }
    }
    if let Some(chunks) = obj.get("ReplacementChunks").and_then(Value::as_array) {
        for c in chunks {
            if let Some(rep) = c.get("ReplacementContent").and_then(Value::as_str) {
                lines += line_count(rep);
            }
        }
    }
    lines
}

fn written_text_sample(args: &Value, is_omp_edit: bool) -> String {
    let Some(obj) = args.as_object() else {
        return String::new();
    };
    if is_omp_edit {
        return obj.get("input").and_then(Value::as_str).unwrap_or("").to_string();
    }
    let mut parts: Vec<&str> = ["Content", "CodeContent", "Replacement", "ReplacementContent", "content", "rewrite"]
        .into_iter()
        .filter_map(|k| obj.get(k).and_then(Value::as_str))
        .collect();
    for (arr_key, item_key) in [("Edits", "Replacement"), ("ReplacementChunks", "ReplacementContent")] {
        let iter = obj
            .get(arr_key)
            .and_then(Value::as_array)
            .into_iter()
            .flatten()
            .filter_map(|item| item.get(item_key).and_then(Value::as_str));
        parts.extend(iter);
    }
    parts.join("\n")
}

fn spawn_verdict(args: &Value) -> Value {
    let obj = args.as_object();
    let prompt_key = match obj {
        Some(m) if m.contains_key("Prompt") || !m.contains_key("prompt") => "Prompt",
        _ => "prompt",
    };
    let prompt = obj
        .and_then(|m| m.get(prompt_key))
        .and_then(Value::as_str)
        .unwrap_or("");
    if is_nested_env(true) && !allow_nested_subagents(prompt) {
        return json!({
            "decision": "deny",
            "reason": AGY_NESTED_REASON,
        });
    }
    let mut overwrite = Map::new();
    let agent = obj.and_then(|m| m.get("TypeName")).and_then(Value::as_str);
    let model = obj.and_then(|m| m.get("Model")).and_then(Value::as_str);
    if let Some(a) = agent {
        if is_overhead_agent(a) && model.is_none_or(|m| m.is_empty() || m == "inherit") {
            let tier = if a == "scout" { "flash_lite" } else { "flash" };
            overwrite.insert("Model".to_string(), json!(tier));
        }
    }
    if !prompt.contains("worker.md") {
        let brief = worker_brief_path();
        overwrite.insert(
            prompt_key.to_string(),
            json!(format!("Read {brief} before anything else.\n{prompt}")),
        );
    }
    if overwrite.is_empty() {
        json!({ "decision": "allow" })
    } else {
        json!({
            "decision": "allow",
            "overwrite": Value::Object(overwrite),
        })
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum AgyToolKind {
    Write { is_omp_edit: bool },
    Shell,
    Eval,
    ReadOrSearch,
    SubagentSpawn,
    Workflow,
    Swarm,
    Other,
}

fn unwrap_mcp_call<'a>(tool_name: &'a str, args: &'a Value) -> (&'a str, &'a Value) {
    if tool_name != "call_mcp_tool" {
        return (tool_name, args);
    }
    let inner_name = args
        .get("ToolName")
        .or_else(|| args.get("toolName"))
        .or_else(|| args.get("tool_name"))
        .and_then(Value::as_str)
        .unwrap_or(tool_name);
    let inner_args = args
        .get("Arguments")
        .or_else(|| args.get("arguments"))
        .filter(|v| v.is_object())
        .unwrap_or(args);
    (inner_name, inner_args)
}

fn classify_agy_tool(raw_name: &str, eff_name: &str) -> AgyToolKind {
    if WRITE_TOOLS.contains(&eff_name) {
        return AgyToolKind::Write { is_omp_edit: false };
    }
    if SHELL_TOOLS.contains(&eff_name) {
        return AgyToolKind::Shell;
    }
    match eff_name {
        "read_file" | "view_file" | "grep_search" | "find_by_name" | "list_dir" => {
            return AgyToolKind::ReadOrSearch;
        }
        "invoke_subagent" => return AgyToolKind::SubagentSpawn,
        "run_workflow" => return AgyToolKind::Workflow,
        "swarm" => return AgyToolKind::Swarm,
        _ => {}
    }
    let is_mcp = raw_name == "call_mcp_tool"
        || eff_name.starts_with("mcp_")
        || eff_name.starts_with("omp_");
    if !is_mcp {
        return AgyToolKind::Other;
    }
    let low = eff_name.to_ascii_lowercase();
    if low == "edit"
        || low == "omp_edit"
        || (low.ends_with("_edit") && !low.ends_with("_ast_edit"))
    {
        AgyToolKind::Write { is_omp_edit: true }
    } else if low == "write"
        || low == "ast_edit"
        || low == "omp_write"
        || low == "omp_ast_edit"
        || low.ends_with("_write")
        || low.ends_with("_ast_edit")
        || low.ends_with("_write_file")
        || low.ends_with("_edit_file")
    {
        AgyToolKind::Write { is_omp_edit: false }
    } else if low == "sh"
        || low == "exec"
        || low == "command"
        || low == "omp_sh"
        || low == "omp_bash"
        || low.ends_with("_sh")
        || low.ends_with("_bash")
        || low.ends_with("_exec")
        || low.ends_with("_command")
    {
        AgyToolKind::Shell
    } else if low == "eval" || low == "omp_eval" || low.ends_with("_eval") {
        AgyToolKind::Eval
    } else if low == "read"
        || low == "grep"
        || low == "glob"
        || low == "omp_read"
        || low == "omp_grep"
        || low == "omp_glob"
        || low.ends_with("_read")
        || low.ends_with("_grep")
        || low.ends_with("_glob")
    {
        AgyToolKind::ReadOrSearch
    } else {
        AgyToolKind::Other
    }
}

fn collect_raw_agy_targets(is_omp_edit: bool, args: &Value) -> Vec<String> {
    let Some(obj) = args.as_object() else {
        return Vec::new();
    };
    let mut raw = Vec::new();
    for key in ["Path", "TargetFile", "path", "targetFile", "file_path"] {
        if let Some(t) = obj.get(key).and_then(Value::as_str).map(str::trim).filter(|s| !s.is_empty()) {
            raw.push(t.to_string());
        }
    }
    if let Some(arr) = obj.get("paths").and_then(Value::as_array) {
        raw.extend(
            arr.iter()
                .filter_map(Value::as_str)
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .map(String::from),
        );
    }
    if is_omp_edit {
        if let Some(edit_body) = obj.get("input").and_then(Value::as_str) {
            raw.extend(extract_omp_edit_targets(edit_body, true));
        }
    }
    raw
}

fn extract_agy_write_targets(
    is_omp_edit: bool,
    is_mcp: bool,
    args: &Value,
) -> (Vec<String>, usize) {
    let unwrap_omp = is_omp_edit || is_mcp;
    let mut cleaned = Vec::new();
    for p in collect_raw_agy_targets(is_omp_edit, args) {
        let item = if unwrap_omp {
            strip_omp_target_wrappers(&p)
        } else {
            p
        };
        if !item.is_empty() && !cleaned.contains(&item) {
            cleaned.push(item);
        }
    }
    let raw_count = cleaned.len();
    let files = if unwrap_omp {
        cleaned.into_iter().filter(|p| !is_session_url(p)).collect()
    } else {
        cleaned
    };
    (files, raw_count)
}

fn get_cmd_arg(args: &Value) -> &str {
    args.as_object()
        .and_then(|m| {
            m.get("CommandLine")
                .or_else(|| m.get("command"))
                .or_else(|| m.get("cmd"))
                .and_then(Value::as_str)
        })
        .unwrap_or("")
}

fn get_eval_code(args: &Value) -> &str {
    args.as_object()
        .and_then(|m| m.get("code").or_else(|| m.get("Code")).and_then(Value::as_str))
        .unwrap_or("")
}

fn get_workflow_script(args: &Value) -> &str {
    args.as_object()
        .and_then(|m| m.get("Script").or_else(|| m.get("script")).and_then(Value::as_str))
        .unwrap_or("")
}

const MAX_WORKFLOW_SCRIPT_BYTES: u64 = 64 * 1024;

fn get_workflow_script_path(args: &Value) -> Option<&str> {
    args.as_object()
        .and_then(|m| {
            m.get("ScriptPath")
                .or_else(|| m.get("scriptPath"))
                .or_else(|| m.get("script_path"))
                .and_then(Value::as_str)
        })
        .map(str::trim)
        .filter(|s| !s.is_empty())
}

fn read_bounded_prefix(path: &Path, max_bytes: u64) -> Result<String, String> {
    let meta = fs::metadata(path).map_err(|e| e.to_string())?;
    if !meta.is_file() {
        return Err("not a regular file".to_string());
    }
    let file = fs::File::open(path).map_err(|e| e.to_string())?;
    let mut buf = Vec::new();
    file.take(max_bytes)
        .read_to_end(&mut buf)
        .map_err(|e| e.to_string())?;
    Ok(String::from_utf8_lossy(&buf).into_owned())
}

fn resolve_workflow_script_content(
    args: &Value,
    rule_cwd: &Path,
    allowed_roots: &[PathBuf],
) -> Result<String, String> {
    let inline = get_workflow_script(args);
    let Some(raw_path) = get_workflow_script_path(args) else {
        return Ok(inline.to_string());
    };
    let expanded = expand_user_path(raw_path);
    let abs = if expanded.is_absolute() {
        expanded
    } else {
        absolute(raw_path, rule_cwd)
    };
    let resolved = real_path(&abs);
    if !path_inside_any(&resolved, allowed_roots) {
        return Err(format!(
            "deepmodebot: run_workflow ScriptPath `{raw_path}` resolves outside allowed roots; blocking fail-closed."
        ));
    }
    let file_text = read_bounded_prefix(&resolved, MAX_WORKFLOW_SCRIPT_BYTES).map_err(|e| {
        format!(
            "deepmodebot: run_workflow ScriptPath `{raw_path}` could not be read for safety inspection ({e}); blocking fail-closed."
        )
    })?;
    if inline.is_empty() {
        Ok(file_text)
    } else {
        Ok(format!("{inline}\n{file_text}"))
    }
}

fn resolve_tool_cwd(args: &Value, session_cwd: &Path) -> PathBuf {
    args.as_object()
        .and_then(|m| m.get("Cwd").or_else(|| m.get("cwd")).and_then(Value::as_str))
        .filter(|s| !s.trim().is_empty())
        .map(|c| absolute(c.trim(), session_cwd))
        .unwrap_or_else(|| session_cwd.to_path_buf())
}

fn check_agy_swarm(args: &Value) -> Value {
    let brief = args
        .as_object()
        .and_then(|m| {
            m.get("brief")
                .or_else(|| m.get("Brief"))
                .or_else(|| m.get("prompt"))
                .or_else(|| m.get("Prompt"))
                .and_then(Value::as_str)
        })
        .unwrap_or("");
    if is_nested_env(true) && !allow_nested_subagents(brief) {
        return json!({ "decision": "deny", "reason": AGY_NESTED_REASON });
    }
    json!({ "decision": "allow" })
}

fn check_agy_shell_or_eval(
    is_eval: bool,
    raw_text: &str,
    rule_cwd: &Path,
    conv_id: &str,
    spec_mode: SpecMode,
    spec_enforced: bool,
    edited_repo: bool,
) -> Value {
    let normalized = if is_eval {
        raw_text.replace(['`', '}', ']'], " ")
    } else {
        raw_text.to_string()
    };
    if let Some(hit) = find_shell_reward_hack(&normalized) {
        return json!({
            "decision": "deny",
            "reason": format!(
                "deepmodebot anti-reward-hacking guard blocked \"{hit}\": {REWARD_HACK_SUFFIX_AGY_CLAUDE}"
            ),
        });
    }
    if let Some(reason) = worker_slice_shell_deny_reason(&normalized) {
        return json!({ "decision": "deny", "reason": reason });
    }
    if is_ship_command(&normalized) {
        let ship_roots = resolve_project_roots(rule_cwd);
        let ship_root = &ship_roots[0];
        let state = session_mark_path_for_id(conv_id).as_deref()
            .and_then(read_mark_state).unwrap_or_default();
        if let Some(reason) = state.gates.ship(
            ship_root, conv_id, state.spec_enforced || spec_enforced || spec_mode == SpecMode::Always,
            edited_repo || state.edited_repo, &normalized,
        ) {
            return json!({ "decision": "deny", "reason": reason });
        }
    }
    json!({ "decision": "allow" })
}

fn check_agy_workflow(
    args: &Value,
    script: &str,
    rule_cwd: &Path,
    conv_id: &str,
    spec_mode: SpecMode,
    spec_enforced: bool,
    edited_repo: bool,
) -> Value {
    let desc = args
        .get("Description")
        .or_else(|| args.get("description"))
        .and_then(Value::as_str)
        .unwrap_or("");
    let auth_text = format!("{desc}\n{script}");
    if is_nested_env(true) && !allow_nested_subagents(&auth_text) {
        return json!({ "decision": "deny", "reason": AGY_NESTED_REASON });
    }
    if !script.is_empty() {
        return check_agy_shell_or_eval(
            true,
            script,
            rule_cwd,
            conv_id,
            spec_mode,
            spec_enforced,
            edited_repo,
        );
    }
    json!({ "decision": "allow" })
}

fn check_agy_inactive_worker(
    kind: AgyToolKind,
    args: &Value,
    write_targets: &[String],
    session_cwd: &Path,
    root: &Path,
) -> Option<String> {
    match kind {
        AgyToolKind::Shell => worker_slice_shell_deny_reason(get_cmd_arg(args)),
        AgyToolKind::Eval => worker_slice_shell_deny_reason(get_eval_code(args)),
        AgyToolKind::Write { .. } => write_targets
            .iter()
            .filter(|t| !is_any_url(t))
            .find_map(|target| {
                let abs_target = absolute(target, session_cwd);
                slice_deny_reason(root, &abs_target.to_string_lossy())
            }),
        _ => None,
    }
}

fn check_agy_inactive_tool(
    kind: AgyToolKind,
    args: &Value,
    write_targets: &[String],
    session_cwd: &Path,
    root: &Path,
    has_worker: bool,
) -> Value {
    if has_worker {
        if let Some(reason) =
            check_agy_inactive_worker(kind, args, write_targets, session_cwd, root)
        {
            return json!({ "decision": "deny", "reason": reason });
        }
    }
    if !matches!(kind, AgyToolKind::Write { .. }) {
        return json!({ "decision": "allow" });
    }
    for target in write_targets.iter().filter(|t| !is_any_url(t)) {
        let abs_target = absolute(target, session_cwd);
        let resolved_target = real_path(&abs_target);
        if let Some(reason) = anti_tamper_write_deny_reason(target, &abs_target, &resolved_target) {
            return json!({ "decision": "deny", "reason": reason });
        }
        if let Some(reason) = rust_only_no_python_deny_reason(root, &resolved_target, target) {
            return json!({ "decision": "deny", "reason": reason });
        }
    }
    json!({ "decision": "allow" })
}

fn merge_workspace_roots(mut roots: Vec<PathBuf>, event: &Value) -> Vec<PathBuf> {
    if event
        .get("cwd")
        .and_then(Value::as_str)
        .is_some_and(|s| !s.trim().is_empty())
    {
        return roots;
    }
    let Some(ws_arr) = event.get("workspacePaths").and_then(Value::as_array) else {
        return roots;
    };
    let extras = ws_arr
        .iter()
        .skip(1)
        .filter_map(Value::as_str)
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .flat_map(|s| resolve_project_roots(&expand_user_path(s)));
    for extra_root in extras {
        let key = norm_compare_key(&extra_root);
        if !roots.iter().any(|r| norm_compare_key(r) == key) {
            roots.push(extra_root);
        }
    }
    roots
}

#[allow(clippy::too_many_arguments)]
fn check_single_agy_write_target(
    target: &str,
    session_cwd: &Path,
    roots: &[PathBuf],
    allowed: &[PathBuf],
    written_lines: usize,
    written_text: &str,
    conv_id: &str,
    active: bool,
    has_worker: bool,
    spec_enforced: bool,
    mark_path: Option<&Path>,
    state_mut: &mut Option<AgyMarkState>,
) -> Option<String> {
    let root = &roots[0];
    if is_any_url(target) {
        return active.then(|| containment_deny_reason(root, target));
    }
    let abs_target = absolute(target, session_cwd);
    let abs_str = abs_target.to_string_lossy();
    if let Some(reason) = slice_deny_reason(root, &abs_str) {
        return Some(reason);
    }
    let resolved_target = real_path(&abs_target);
    let target_inside_allowed = path_inside_any(&resolved_target, allowed);
    if active && !target_inside_allowed {
        return Some(containment_deny_reason(root, target));
    }
    if target_inside_allowed {
        if let Some(reason) = ui_or_motion_contract_deny_reason(
            root,
            &resolved_target,
            target,
            written_lines,
            written_text,
        ) {
            return Some(reason);
        }
        if let Some(reason) = rust_only_no_python_deny_reason(root, &resolved_target, target) {
            return Some(reason);
        }
    }
    if let Some(reason) = anti_tamper_write_deny_reason(target, &abs_target, &resolved_target) {
        return Some(reason);
    }
    let st = state_mut.get_or_insert_with(AgyMarkState::default);
    let Some(target_root) = st.gates.capture(&resolved_target, roots) else {
        if target_inside_allowed && !path_inside_any(&resolved_target, roots)
            && !path_inside_any(&resolved_target, &extra_write_roots_for(roots)) {
            return None;
        }
        return Some(containment_deny_reason(root, target));
    };
    if let Some(mp) = mark_path {
        write_mark_state(mp, st);
    }
    if !has_worker && is_non_scratch_repo_write(&target_root, &abs_target) {
        return check_agy_repo_write_gate(
            &target_root,
            conv_id,
            &abs_str,
            active,
            spec_enforced,
            mark_path,
            state_mut,
        );
    }
    None
}

fn check_agy_repo_write_gate(
    root: &Path,
    conv_id: &str,
    abs_str: &str,
    active: bool,
    spec_enforced: bool,
    mark_path: Option<&Path>,
    state_mut: &mut Option<AgyMarkState>,
) -> Option<String> {
    if spec_enforced {
        let pre_write = spec_hook_check(root, "pre-write", conv_id, abs_str, false, true, true);
        if pre_write.block {
            return Some(pre_write.reason);
        }
    }
    if let Some(mp) = mark_path {
        let st = state_mut.get_or_insert_with(|| AgyMarkState {
            active,
            spec_enforced,
            ..Default::default()
        });
        if !st.edited_repo {
            st.edited_repo = true;
            write_mark_state(mp, st);
        }
    }
    None
}

fn finalize_agy_write_thrash(
    write_targets: &[String],
    session_cwd: &Path,
    active: bool,
    spec_enforced: bool,
    mark_path: Option<&Path>,
    mut state_mut: Option<AgyMarkState>,
) -> Value {
    let Some(mp) = mark_path else {
        return json!({ "decision": "allow" });
    };
    let Some(first_target) = write_targets.iter().find(|t| !is_any_url(t)) else {
        return json!({ "decision": "allow" });
    };
    let st = state_mut.get_or_insert_with(|| AgyMarkState {
        active,
        spec_enforced,
        ..Default::default()
    });
    let abs_norm = absolute(first_target, session_cwd);
    let thrash_note = record_thrash_signal(
        &mut st.thrash,
        ThrashSignal::Edit(&abs_norm.to_string_lossy()),
    );
    write_mark_state(mp, st);
    match thrash_note {
        Some(msg) => json!({ "decision": "allow", "systemMessage": msg }),
        None => json!({ "decision": "allow" }),
    }
}

#[allow(clippy::too_many_arguments)]
fn check_agy_write_targets(
    event: &Value,
    args: &Value,
    is_omp_edit: bool,
    write_targets: &[String],
    session_cwd: &Path,
    session_roots: Vec<PathBuf>,
    conv_id: &str,
    active: bool,
    has_worker: bool,
    spec_enforced: bool,
    mark_path: Option<&Path>,
    mut state_mut: Option<AgyMarkState>,
) -> Value {
    if write_targets.is_empty() {
        return json!({ "decision": "allow" });
    }
    let roots = merge_workspace_roots(session_roots, event);
    let allowed = allowed_roots_agy(&roots, event);
    let written_lines = written_line_count(args, is_omp_edit);
    let written_text = written_text_sample(args, is_omp_edit);
    for target in write_targets {
        if let Some(reason) = check_single_agy_write_target(
            target,
            session_cwd,
            &roots,
            &allowed,
            written_lines,
            &written_text,
            conv_id,
            active,
            has_worker,
            spec_enforced,
            mark_path,
            &mut state_mut,
        ) {
            return json!({ "decision": "deny", "reason": reason });
        }
    }
    finalize_agy_write_thrash(
        write_targets,
        session_cwd,
        active,
        spec_enforced,
        mark_path,
        state_mut,
    )
}

fn handle_agy_stop(event: &Value, mark_path: Option<&Path>, conv_id: &str) -> Value {
    let term_reason = event
        .get("terminationReason")
        .and_then(Value::as_str)
        .unwrap_or("NO_TOOL_CALL");
    if !term_reason.is_empty() && term_reason != "NO_TOOL_CALL" {
        return json!({});
    }
    let stop_cwd = resolve_session_cwd(event);
    let stop_roots = resolve_project_roots(&stop_cwd);
    let stop_root = &stop_roots[0];
    let mut state = mark_path.and_then(read_mark_state).unwrap_or_default();
    let verdict = state.gates.stop(stop_root, conv_id, state.spec_enforced, state.edited_repo, state.active)
        .map(|(reason, pause)| (reason, pause || mark_path.is_none()));
    if let Some(mp) = mark_path {
        write_mark_state(mp, &state);
    }
    match verdict {
        Some((reason, true)) => json!({
            "systemMessage": reason, "pause": true, "incomplete": true,
        }),
        Some((reason, false)) => json!({ "decision": "continue", "reason": reason, "pause": false }),
        None => json!({}),
    }
}

fn agy_system_step(kind: &str, message: impl Into<String>) -> Value {
    json!({
        "systemMessage": {
            "systemMessage": message.into(),
            "metadata": {
                "source": "deepmodebot",
                "kind": kind
            }
        }
    })
}

#[allow(clippy::too_many_arguments)]
fn inject_active_pre_invocation_steps(
    pre_cwd: &Path,
    root: &Path,
    conv_id: &str,
    spec_mode: SpecMode,
    activated: bool,
    read_only: bool,
    spec_enforced: bool,
    mark_path: Option<&Path>,
    cur_state: &mut AgyMarkState,
    steps: &mut Vec<Value>,
) {
    maybe_inject_resume_step(
        root,
        conv_id,
        spec_mode,
        read_only,
        mark_path,
        cur_state,
        steps,
    );
    if activated && !cur_state.map_injected {
        if let Some(overview) = build_workspace_overview(pre_cwd, read_only) {
            cur_state.map_injected = true;
            if let Some(mp) = mark_path {
                write_mark_state(mp, cur_state);
            }
            steps.push(agy_system_step(
                "workspace-map",
                format!("deepmodebot workspace-map (auto-injected):\n{overview}"),
            ));
        }
    }
    if spec_enforced && !cur_state.spec_injected && !read_only {
        cur_state.spec_injected = true;
        if let Some(mp) = mark_path {
            write_mark_state(mp, cur_state);
        }
        steps.push(agy_system_step(
            "spec-rubric",
            spec_rubric_directive(conv_id, HarnessKind::Agy),
        ));
    }
    if activated && !read_only && code_quality_enabled(pre_cwd) {
        steps.push(agy_system_step("code-quality", code_quality_directive()));
    }
}

fn handle_agy_pre_invocation(
    event: &Value,
    mark_path: Option<&Path>,
    conv_id: &str,
    prompt_text: &str,
) -> Value {
    let mut steps: Vec<Value> = Vec::new();
    let pre_cwd = resolve_session_cwd(event);
    let pre_roots = resolve_project_roots(&pre_cwd);
    let spec_mode = spec_rubric_mode(&pre_roots[0]);
    if claim_rules_notice(event) {
        if let Some(notice) = rules_notice_step(&pre_cwd) {
            steps.push(notice);
        }
    }
    let activated = arx().activation.is_match(prompt_text);
    let invocation_num = event.get("invocationNum").and_then(Value::as_i64);
    let is_fresh_turn = invocation_num.is_none() || invocation_num <= Some(1);
    let prev_state = mark_path.and_then(read_mark_state);
    let prev_active = prev_state.as_ref().is_some_and(|s| s.active);
    let read_only = arx().read_only_map.is_match(prompt_text);
    let quiet = crate::common::quiet_context(read_only, spec_mode, prompt_text);

    if activated || spec_mode == SpecMode::Always || prev_active {
        let spec_enforced = spec_mode != SpecMode::Off && !read_only;
        let next_active = activated || prev_active;
        let next_spec_enforced =
            spec_enforced || prev_state.as_ref().is_some_and(|s| s.spec_enforced);
        let mut cur_state = if let Some(mp) = mark_path {
            mark_session_active(
                mp,
                prev_state.as_ref(),
                next_active,
                next_spec_enforced,
                is_fresh_turn,
            )
        } else {
            let mut s = prev_state.unwrap_or_default();
            s.active = next_active;
            s.spec_enforced = next_spec_enforced;
            if is_fresh_turn {
                s.thrash = ThrashState::default();
            }
            s
        };
        if is_fresh_turn {
            inject_active_pre_invocation_steps(
                &pre_cwd,
                &pre_roots[0],
                conv_id,
                spec_mode,
                activated,
                quiet,
                spec_enforced,
                mark_path,
                &mut cur_state,
                &mut steps,
            );
        }
    } else if is_fresh_turn {
        let mut inactive_state = prev_state.unwrap_or_default();
        inactive_state.active = false;
        maybe_inject_resume_step(
            &pre_roots[0],
            conv_id,
            spec_mode,
            quiet,
            mark_path,
            &mut inactive_state,
            &mut steps,
        );
    }
    if steps.is_empty() {
        json!({})
    } else {
        json!({ "injectSteps": steps })
    }
}

fn finalize_agy_shell_thrash(
    verdict: Value,
    cmd: &str,
    mark_path: Option<&Path>,
    mark_state: Option<AgyMarkState>,
    active: bool,
    spec_enforced: bool,
) -> Value {
    if verdict.get("decision").and_then(Value::as_str) != Some("allow") {
        return verdict;
    }
    let Some(mp) = mark_path else {
        return verdict;
    };
    let mut st = mark_state.unwrap_or(AgyMarkState {
        active,
        spec_enforced,
        ..Default::default()
    });
    let thrash_note = record_thrash_signal(&mut st.thrash, ThrashSignal::Shell(cmd));
    write_mark_state(mp, &st);
    match thrash_note {
        Some(msg) => json!({ "decision": "allow", "systemMessage": msg }),
        None => verdict,
    }
}

pub fn handle_agy_event(event: &Value, enforce: bool) -> Value {
    if !event.is_object() {
        return json!({});
    }
    let mark_path = session_mark_path(event);
    let conv_id = conversation_id(event);
    let prompt_text = event
        .get("lastUserInput")
        .or_else(|| event.get("prompt"))
        .and_then(Value::as_str)
        .unwrap_or("");
    let hook_event = event.get("hookEventName").and_then(Value::as_str);
    let is_stop = hook_event == Some("Stop");
    let is_pre_tool_use =
        hook_event == Some("PreToolUse") || (hook_event.is_none() && event.get("toolCall").is_some_and(|v| !v.is_null()));

    use crate::investigation::Event;
    let cwd = resolve_session_cwd(event);
    let check = |action| crate::investigation::guard(mark_path.as_deref(), &cwd, &conv_id, action);
    if is_stop {
        if matches!(event["terminationReason"].as_str(), None | Some("" | "NO_TOOL_CALL")) {
            if let Some(d) = check(Event::Stop) {
                return if d.pause {
                    json!({"systemMessage":d.reason,"pause":true,"incomplete":true})
                } else {
                    json!({"decision":"continue","reason":d.reason,"pause":false})
                };
            }
        }
        return handle_agy_stop(event, mark_path.as_deref(), &conv_id);
    }
    let post = hook_event == Some("PostToolUse");
    if !is_pre_tool_use && !post {
        check(Event::Prompt(prompt_text));
        return handle_agy_pre_invocation(event, mark_path.as_deref(), &conv_id, prompt_text);
    }

    // PreToolUse
    let empty_obj = json!({});
    let tool_call = event
        .get("toolCall")
        .filter(|v| v.is_object())
        .unwrap_or(&empty_obj);
    let raw_tool_name = tool_call
        .get("name")
        .and_then(Value::as_str)
        .unwrap_or("");
    let raw_args = tool_call
        .get("args")
        .filter(|v| v.is_object())
        .unwrap_or(&empty_obj);
    let (eff_tool_name, args) = unwrap_mcp_call(raw_tool_name, raw_args);
    if post {
        check(Event::After(eff_tool_name, args, event));
        return json!({});
    }
    if let Some(d) = check(Event::Before(eff_tool_name, args)) {
        return json!({"decision":"deny","reason":d.reason});
    }
    let kind = classify_agy_tool(raw_tool_name, eff_tool_name);
    let is_mcp = raw_tool_name == "call_mcp_tool"
        || eff_tool_name.starts_with("mcp_")
        || eff_tool_name.starts_with("omp_");

    let session_cwd = resolve_session_cwd(event);
    let rule_cwd = match kind {
        AgyToolKind::Shell | AgyToolKind::Eval | AgyToolKind::Workflow => {
            resolve_tool_cwd(args, &session_cwd)
        }
        _ => session_cwd.clone(),
    };
    let (write_targets, raw_target_count) = match kind {
        AgyToolKind::Write { is_omp_edit } => extract_agy_write_targets(is_omp_edit, is_mcp, args),
        _ => (Vec::new(), 0),
    };

    if let AgyToolKind::Write { is_omp_edit: true } = kind {
        if args
            .get("input")
            .and_then(Value::as_str)
            .is_some_and(|s| !s.trim().is_empty())
            && raw_target_count == 0
        {
            return json!({
                "decision": "deny",
                "reason": "deepmodebot: omp edit payload had non-empty input with no parseable [PATH#TAG] or MV targets; blocking fail-closed.",
            });
        }
    }

    let session_roots = resolve_project_roots(&session_cwd);
    let workflow_script: Option<String> = if matches!(kind, AgyToolKind::Workflow) {
        let wf_roots = merge_workspace_roots(session_roots.clone(), event);
        let wf_allowed = allowed_roots_agy(&wf_roots, event);
        match resolve_workflow_script_content(args, &rule_cwd, &wf_allowed) {
            Ok(content) => Some(content),
            Err(reason) => return json!({ "decision": "deny", "reason": reason }),
        }
    } else {
        None
    };

    if matches!(kind, AgyToolKind::Shell | AgyToolKind::Eval | AgyToolKind::Workflow) {
        let shell = matches!(kind, AgyToolKind::Shell).then(|| get_cmd_arg(args));
        if let Some(reason) = crate::common::target::session_shell_deny_reason(&session_cwd, &session_roots, shell) {
            return json!({ "decision": "deny", "reason": reason });
        }
    }
    let rule_reason = match kind {
        AgyToolKind::Shell => rule_deny_reason(&rule_cwd, &[], get_cmd_arg(args)),
        AgyToolKind::Eval => eval_rule_deny_reason(&rule_cwd, get_eval_code(args)),
        AgyToolKind::Workflow => {
            eval_rule_deny_reason(&rule_cwd, workflow_script.as_deref().unwrap_or(""))
        }
        AgyToolKind::Write { .. } => {
            let non_url: Vec<String> = write_targets
                .iter()
                .filter(|t| !is_any_url(t))
                .cloned()
                .collect();
            if non_url.is_empty() {
                None
            } else {
                rule_deny_reason(&session_cwd, &non_url, "")
            }
        }
        _ => None,
    };
    if let Some(reason) = rule_reason {
        return json!({ "decision": "deny", "reason": reason });
    }

    let mark_state = mark_path.as_deref().and_then(read_mark_state);
    let parent_state = env::var("AGY_PARENT_CONVERSATION_ID")
        .ok()
        .and_then(|pid| session_mark_path_for_id(&pid))
        .and_then(|mp| read_mark_state(&mp));
    let active = enforce
        || mark_state.as_ref().is_some_and(|s| s.active)
        || parent_state.as_ref().is_some_and(|s| s.active);
    let spec_mode = spec_rubric_mode(&session_roots[0]);
    let spec_enforced = spec_mode != SpecMode::Off
        && (mark_state.as_ref().is_some_and(|s| s.spec_enforced) || spec_mode == SpecMode::Always);
    let has_worker = env::var("DEEPMODEBOT_WORKER_ID")
        .map(|v| !v.is_empty())
        .unwrap_or(false);

    if active || has_worker {
        let holdout_hit = match kind {
            AgyToolKind::Shell => holdout_command_hit(get_cmd_arg(args), &rule_cwd, false),
            AgyToolKind::Eval => {
                let norm = get_eval_code(args).replace(['`', '}', ']'], " ");
                holdout_command_hit(&norm, &rule_cwd, true)
            }
            AgyToolKind::Workflow => {
                let norm = workflow_script
                    .as_deref()
                    .unwrap_or("")
                    .replace(['`', '}', ']'], " ");
                holdout_command_hit(&norm, &rule_cwd, true).or_else(|| {
                    get_workflow_script_path(args).and_then(|sp| {
                        holdout_tool_hit("read_file", &json!({ "Path": sp }), &rule_cwd)
                    })
                })
            }
            _ => holdout_tool_hit(eff_tool_name, args, &session_cwd),
        };
        if let Some(hit) = holdout_hit {
            return json!({
                "decision": "deny",
                "reason": holdout_reason_quoted(&hit),
            });
        }
    }

    if !active && !spec_enforced {
        return check_agy_inactive_tool(
            kind,
            args,
            &write_targets,
            &session_cwd,
            &session_roots[0],
            has_worker,
        );
    }

    let edited_repo = mark_state.as_ref().is_some_and(|s| s.edited_repo);
    match kind {
        AgyToolKind::SubagentSpawn => spawn_verdict(args),
        AgyToolKind::Swarm => check_agy_swarm(args),
        AgyToolKind::Workflow => check_agy_workflow(
            args,
            workflow_script.as_deref().unwrap_or(""),
            &rule_cwd,
            &conv_id,
            spec_mode,
            spec_enforced,
            edited_repo,
        ),
        AgyToolKind::Shell => {
            let cmd = get_cmd_arg(args);
            let verdict = check_agy_shell_or_eval(
                false,
                cmd,
                &rule_cwd,
                &conv_id,
                spec_mode,
                spec_enforced,
                edited_repo,
            );
            finalize_agy_shell_thrash(
                verdict,
                cmd,
                mark_path.as_deref(),
                mark_state,
                active,
                spec_enforced,
            )
        }
        AgyToolKind::Eval => check_agy_shell_or_eval(
            true,
            get_eval_code(args),
            &rule_cwd,
            &conv_id,
            spec_mode,
            spec_enforced,
            edited_repo,
        ),
        AgyToolKind::Write { is_omp_edit } => check_agy_write_targets(
            event,
            args,
            is_omp_edit,
            &write_targets,
            &session_cwd,
            session_roots,
            &conv_id,
            active,
            has_worker,
            spec_enforced,
            mark_path.as_deref(),
            mark_state,
        ),
        AgyToolKind::ReadOrSearch | AgyToolKind::Other => json!({ "decision": "allow" }),
    }
}

/// Parse raw Antigravity hook JSON and produce `(stdout_json, optional_stderr)`.
pub fn handle_agy_json(raw_json: &str, enforce: bool) -> (Value, Option<String>) {
    let clean = raw_json.trim_start_matches('\u{feff}');
    match serde_json::from_str::<Value>(clean) {
        Ok(event) => (handle_agy_event(&event, enforce), None),
        Err(_) => (
            json!({}),
            Some("deepmodebot contain guard: unreadable hook input; not blocking".to_string()),
        ),
    }
}

/// CLI entrypoint for `dmb hook agy [enforce]`. Always exits 0 because Antigravity fails open on non-zero exits.
pub fn run_cli(args: &[String]) -> ExitCode {
    let enforce = args.first().map(String::as_str) == Some("enforce");
    let mut raw = String::new();
    let _ = io::stdin().read_to_string(&mut raw);
    let (payload, stderr_msg) = handle_agy_json(&raw, enforce);
    if let Some(err) = stderr_msg {
        eprintln!("{err}");
    }
    println!("{payload}");
    ExitCode::SUCCESS
}
