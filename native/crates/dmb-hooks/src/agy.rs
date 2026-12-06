use crate::common::{
    allow_nested_subagents, build_workspace_overview, check_pre_ship_verdict, check_stop_verdict,
    code_quality_directive, code_quality_enabled, containment_deny_reason,
    design_contract_deny_reason, expand_user_path, extra_write_roots_for, find_shell_reward_hack,
    holdout_command_hit, holdout_reason_quoted, holdout_tool_hit, is_code_quality_path,
    is_nested_env, is_non_scratch_repo_write, is_overhead_agent, is_ship_command,
    is_spec_rubric_path, path_inside_any, prune_old_files, resolve_project_roots, rule_deny_reason,
    rules_watch_notice, rust_only_no_python_deny_reason, sanitize_id, slice_deny_reason,
    spec_hook_check, spec_rubric_directive, spec_rubric_mode, worker_brief_path, HarnessKind,
    SpecMode, AGY_NESTED_REASON, CODE_QUALITY_ANTI_TAMPER_REASON, MARK_MAX_AGE_SECS,
    MAX_STOP_CONTINUATIONS, REWARD_HACK_SUFFIX_AGY_CLAUDE, SPEC_ANTI_TAMPER_REASON,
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
    spec_enforced: bool,
    #[serde(default)]
    edited_repo: bool,
    #[serde(default)]
    stop_continuations: usize,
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
            spec_enforced: map
                .get("specEnforced")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            edited_repo: map
                .get("editedRepo")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            stop_continuations: map
                .get("stopContinuations")
                .and_then(Value::as_u64)
                .unwrap_or(0) as usize,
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
    stop_continuations: usize,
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
        spec_enforced,
        edited_repo: existing.edited_repo,
        stop_continuations,
    };
    write_mark_state(mark_path, &next);
    next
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

fn written_line_count(args: &Value) -> usize {
    let Some(obj) = args.as_object() else {
        return 0;
    };
    let direct = obj
        .get("Content")
        .or_else(|| obj.get("CodeContent"))
        .or_else(|| obj.get("Replacement"))
        .or_else(|| obj.get("ReplacementContent"))
        .or_else(|| obj.get("content"))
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

fn get_target_arg(args: &Value) -> Option<&str> {
    let obj = args.as_object()?;
    for key in ["Path", "TargetFile", "path", "targetFile"] {
        if let Some(s) = obj.get(key).and_then(Value::as_str) {
            let t = s.trim();
            if !t.is_empty() {
                return Some(t);
            }
        }
    }
    None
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

    if is_stop {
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
        let spec_mode = spec_rubric_mode(stop_root);
        let state = mark_path.as_deref().and_then(read_mark_state);
        let continuations = state.as_ref().map_or(0, |s| s.stop_continuations);
        if continuations >= MAX_STOP_CONTINUATIONS {
            return json!({});
        }
        let enforced =
            state.as_ref().is_some_and(|s| s.spec_enforced) || spec_mode == SpecMode::Always;
        let edited = state.as_ref().is_some_and(|s| s.edited_repo);
        let active_st = state.as_ref().is_some_and(|s| s.active);
        if let Some(reason) =
            check_stop_verdict(stop_root, &conv_id, spec_mode, enforced, edited, active_st)
        {
            if let (Some(mp), Some(mut st)) = (mark_path.as_deref(), state) {
                st.stop_continuations = continuations + 1;
                write_mark_state(mp, &st);
            }
            return json!({
                "decision": "continue",
                "reason": reason,
            });
        }
        return json!({});
    }

    if !is_pre_tool_use {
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
        if activated || spec_mode == SpecMode::Always {
            let prev_state = mark_path.as_deref().and_then(read_mark_state);
            let spec_enforced = spec_mode != SpecMode::Off;
            let next_active = activated || prev_state.as_ref().is_some_and(|s| s.active);
            let next_spec_enforced =
                spec_enforced || prev_state.as_ref().is_some_and(|s| s.spec_enforced);
            let next_stop_cont = if is_fresh_turn {
                0
            } else {
                prev_state.as_ref().map_or(0, |s| s.stop_continuations)
            };
            let mut cur_state = if let Some(mp) = mark_path.as_deref() {
                mark_session_active(
                    mp,
                    prev_state.as_ref(),
                    next_active,
                    next_spec_enforced,
                    next_stop_cont,
                )
            } else {
                let mut s = prev_state.unwrap_or_default();
                s.active = next_active;
                s.spec_enforced = next_spec_enforced;
                s.stop_continuations = next_stop_cont;
                s
            };
            if activated && !cur_state.map_injected && is_fresh_turn {
                let only_if_db_exists = arx().read_only_map.is_match(prompt_text);
                if let Some(overview) = build_workspace_overview(&pre_cwd, only_if_db_exists) {
                    cur_state.map_injected = true;
                    if let Some(mp) = mark_path.as_deref() {
                        write_mark_state(mp, &cur_state);
                    }
                    steps.push(json!({
                        "systemMessage": {
                            "systemMessage": format!("deepmodebot workspace-map (auto-injected):\n{overview}"),
                            "metadata": {
                                "source": "deepmodebot",
                                "kind": "workspace-map"
                            }
                        }
                    }));
                }
            }
            if spec_enforced
                && !cur_state.spec_injected
                && is_fresh_turn
                && !arx().read_only_map.is_match(prompt_text)
            {
                cur_state.spec_injected = true;
                if let Some(mp) = mark_path.as_deref() {
                    write_mark_state(mp, &cur_state);
                }
                steps.push(json!({
                    "systemMessage": {
                        "systemMessage": spec_rubric_directive(&conv_id, HarnessKind::Agy),
                        "metadata": {
                            "source": "deepmodebot",
                            "kind": "spec-rubric"
                        }
                    }
                }));
            }
            if activated
                && is_fresh_turn
                && !arx().read_only_map.is_match(prompt_text)
                && code_quality_enabled(&pre_cwd)
            {
                steps.push(json!({
                    "systemMessage": {
                        "systemMessage": code_quality_directive(),
                        "metadata": {
                            "source": "deepmodebot",
                            "kind": "code-quality"
                        }
                    }
                }));
            }
        }
        return if steps.is_empty() {
            json!({})
        } else {
            json!({ "injectSteps": steps })
        };
    }

    // PreToolUse
    let empty_obj = json!({});
    let tool_call = event
        .get("toolCall")
        .filter(|v| v.is_object())
        .unwrap_or(&empty_obj);
    let tool_name = tool_call
        .get("name")
        .and_then(Value::as_str)
        .unwrap_or("");
    let args = tool_call
        .get("args")
        .filter(|v| v.is_object())
        .unwrap_or(&empty_obj);

    let session_cwd = resolve_session_cwd(event);
    let is_shell = SHELL_TOOLS.contains(&tool_name);
    let is_write = WRITE_TOOLS.contains(&tool_name);
    let rule_target = get_target_arg(args);
    let rule_cwd = if is_shell {
        args.as_object()
            .and_then(|m| m.get("Cwd").or_else(|| m.get("cwd")).and_then(Value::as_str))
            .filter(|s| !s.trim().is_empty())
            .map(|c| absolute(c.trim(), &session_cwd))
            .unwrap_or_else(|| session_cwd.clone())
    } else {
        session_cwd.clone()
    };

    let rule_reason = if is_shell {
        rule_deny_reason(&rule_cwd, &[], get_cmd_arg(args))
    } else if is_write {
        rule_target.and_then(|t| rule_deny_reason(&session_cwd, &[t.to_string()], ""))
    } else {
        None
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
    let session_roots = resolve_project_roots(&session_cwd);
    let spec_mode = spec_rubric_mode(&session_roots[0]);
    let spec_enforced = spec_mode != SpecMode::Off
        && (mark_state.as_ref().is_some_and(|s| s.spec_enforced) || spec_mode == SpecMode::Always);
    let has_worker = env::var("DEEPMODEBOT_WORKER_ID")
        .map(|v| !v.is_empty())
        .unwrap_or(false);

    if active || has_worker {
        let holdout_hit = if is_shell {
            holdout_command_hit(get_cmd_arg(args), &rule_cwd, false)
        } else {
            holdout_tool_hit(tool_name, args, &session_cwd)
        };
        if let Some(hit) = holdout_hit {
            return json!({
                "decision": "deny",
                "reason": holdout_reason_quoted(&hit),
            });
        }
    }

    if !active && !spec_enforced {
        if is_write {
            if let Some(target) = rule_target {
                let abs_target = absolute(target, &session_cwd);
                let resolved_target = real_path(&abs_target);
                if let Some(reason) =
                    rust_only_no_python_deny_reason(&session_roots[0], &resolved_target, target)
                {
                    return json!({ "decision": "deny", "reason": reason });
                }
            }
        }
        return json!({ "decision": "allow" });
    }

    if tool_name == "invoke_subagent" {
        return spawn_verdict(args);
    }

    if is_shell {
        let cmd_str = get_cmd_arg(args);
        if let Some(hit) = find_shell_reward_hack(cmd_str) {
            return json!({
                "decision": "deny",
                "reason": format!(
                    "deepmodebot anti-reward-hacking guard blocked \"{hit}\": {REWARD_HACK_SUFFIX_AGY_CLAUDE}"
                ),
            });
        }
        let ship_roots = resolve_project_roots(&rule_cwd);
        let ship_root = &ship_roots[0];
        if is_ship_command(cmd_str) {
            if let Some(reason) = check_pre_ship_verdict(
                ship_root,
                &conv_id,
                spec_mode,
                spec_enforced,
                mark_state.as_ref().is_some_and(|s| s.edited_repo),
            ) {
                return json!({ "decision": "deny", "reason": reason });
            }
        }
        return json!({ "decision": "allow" });
    }

    if !is_write {
        return json!({ "decision": "allow" });
    }

    let Some(target) = rule_target else {
        return json!({ "decision": "allow" });
    };

    let cwd = session_cwd;
    let mut roots = session_roots;
    if event.get("cwd").and_then(Value::as_str).is_none_or(|s| s.trim().is_empty()) {
        if let Some(ws_arr) = event.get("workspacePaths").and_then(Value::as_array) {
            for ws in ws_arr.iter().skip(1) {
                if let Some(s) = ws.as_str() {
                    let t = s.trim();
                    if !t.is_empty() {
                        for extra_root in resolve_project_roots(&expand_user_path(t)) {
                            let key = norm_compare_key(&extra_root);
                            if !roots.iter().any(|r| norm_compare_key(r) == key) {
                                roots.push(extra_root);
                            }
                        }
                    }
                }
            }
        }
    }

    let abs_target = absolute(target, &cwd);
    if let Some(slice_reason) = slice_deny_reason(&roots[0], &abs_target.to_string_lossy()) {
        return json!({ "decision": "deny", "reason": slice_reason });
    }

    let resolved_target = real_path(&abs_target);
    let allowed = allowed_roots_agy(&roots, event);
    let target_inside_allowed = path_inside_any(&resolved_target, &allowed);
    if active && !target_inside_allowed {
        return json!({
            "decision": "deny",
            "reason": containment_deny_reason(&roots[0], target),
        });
    }

    if target_inside_allowed {
        if let Some(design_reason) = design_contract_deny_reason(
            &roots[0],
            &resolved_target,
            target,
            written_line_count(args),
        ) {
            return json!({ "decision": "deny", "reason": design_reason });
        }
        if let Some(py_reason) =
            rust_only_no_python_deny_reason(&roots[0], &resolved_target, target)
        {
            return json!({ "decision": "deny", "reason": py_reason });
        }
    }

    if is_spec_rubric_path(&abs_target.to_string_lossy()) || is_spec_rubric_path(target) {
        return json!({
            "decision": "deny",
            "reason": SPEC_ANTI_TAMPER_REASON,
        });
    }
    if is_code_quality_path(&abs_target.to_string_lossy()) || is_code_quality_path(target) {
        return json!({
            "decision": "deny",
            "reason": CODE_QUALITY_ANTI_TAMPER_REASON,
        });
    }

    if !has_worker && spec_enforced && is_non_scratch_repo_write(&roots[0], &abs_target) {
        let pre_write = spec_hook_check(
            &roots[0],
            "pre-write",
            &conv_id,
            &abs_target.to_string_lossy(),
            false,
            true,
            true,
        );
        if pre_write.block {
            return json!({ "decision": "deny", "reason": pre_write.reason });
        }
        if let (Some(mp), Some(mut st)) = (mark_path.as_deref(), mark_state) {
            if !st.edited_repo {
                st.edited_repo = true;
                write_mark_state(mp, &st);
            }
        }
    }

    json!({ "decision": "allow" })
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
