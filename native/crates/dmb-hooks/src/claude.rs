use crate::common::{
    allow_nested_subagents, anti_tamper_write_deny_reason,
    code_quality_directive, code_quality_enabled, containment_deny_reason,
    extra_write_roots_for, find_shell_reward_hack, holdout_command_hit, holdout_reason_backticked,
    holdout_tool_hit, is_nested_env, is_non_scratch_repo_write, is_ship_command, path_inside_any,
    prune_old_files, record_thrash_signal, resolve_project_roots, rule_deny_reason,
    rules_watch_notice, rust_only_no_python_deny_reason, sanitize_id, slice_deny_reason,
    spec_hook_check, spec_rubric_directive, spec_rubric_mode, ui_or_motion_contract_deny_reason,
    unfinished_board_resume_message, worker_slice_shell_deny_reason, HarnessKind, SpecMode,
    ThrashSignal, ThrashState, CLAUDE_NESTED_REASON, MARK_MAX_AGE_SECS,
    REWARD_HACK_SUFFIX_AGY_CLAUDE,
};
use dmb_core::paths::{absolute, expand_home, home_dir, real_path};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::env;
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

struct ClaudeRegexes {
    activate: Regex,
    read_only_cmd: Regex,
}

fn crx() -> &'static ClaudeRegexes {
    static RE: OnceLock<ClaudeRegexes> = OnceLock::new();
    RE.get_or_init(|| ClaudeRegexes {
        activate: Regex::new(
            r"^\s*/(?:deepmodebot:|(?:deep|deepmodebot|suggest|research|tournament|review-pr|land-pr|pr-thread|contribute|project-brief)\b)",
        )
        .expect("valid regex"),
        read_only_cmd: Regex::new(r"(?i)^\s*/(?:deepmodebot:)?(?:review-pr|pr-thread)\b").expect("valid regex"),
    })
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
struct ClaudeMarkState {
    #[serde(default = "default_true")]
    active: bool,
    #[serde(default)]
    spec_enforced: bool,
    #[serde(default)]
    spec_injected: bool,
    #[serde(default)]
    resume_injected: bool,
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

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ClaudeOutput {
    pub stdout: Option<String>,
    pub stderr: Option<String>,
    pub exit_code: u8,
    pub denied: bool,
}

impl ClaudeOutput {
    fn allow() -> Self {
        Self {
            stdout: None,
            stderr: None,
            exit_code: 0,
            denied: false,
        }
    }

    fn deny(reason: &str) -> Self {
        // Space after `:` and `,` matches Python json.dumps output so both JSON parsers and substring checks match.
        let encoded_reason = serde_json::to_string(reason).unwrap_or_else(|_| "\"denied\"".into());
        let body = format!(
            "{{\"hookSpecificOutput\": {{\"hookEventName\": \"PreToolUse\", \"permissionDecision\": \"deny\", \"permissionDecisionReason\": {encoded_reason}}}}}"
        );
        Self {
            stdout: Some(body),
            stderr: None,
            exit_code: 0,
            denied: true,
        }
    }

    fn stdout_json(val: Value, denied: bool) -> Self {
        Self {
            stdout: Some(val.to_string()),
            stderr: None,
            exit_code: 0,
            denied,
        }
    }
}

fn resolve_cwd(event: &Value) -> PathBuf {
    if let Some(c) = event.get("cwd").and_then(Value::as_str) {
        let t = c.trim();
        if !t.is_empty() {
            return expand_home(t);
        }
    }
    if let Ok(proj) = env::var("CLAUDE_PROJECT_DIR") {
        let t = proj.trim();
        if !t.is_empty() {
            return expand_home(t);
        }
    }
    env::current_dir().unwrap_or_else(|_| PathBuf::from("."))
}

fn session_id(event: &Value) -> String {
    let raw = event
        .get("session_id")
        .and_then(Value::as_str)
        .unwrap_or("");
    sanitize_id(raw)
}

fn session_mark(data_dir: Option<&str>, event: &Value) -> Option<PathBuf> {
    let dir = data_dir.filter(|s| !s.is_empty())?;
    let sid = session_id(event);
    if sid.is_empty() {
        return None;
    }
    Some(Path::new(dir).join("active-sessions").join(sid))
}

fn read_mark_state(mark: &Path) -> Option<ClaudeMarkState> {
    if !mark.is_file() {
        return None;
    }
    let raw = fs::read_to_string(mark).ok()?;
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Some(ClaudeMarkState {
            active: true,
            ..Default::default()
        });
    }
    match serde_json::from_str::<Value>(trimmed) {
        Ok(Value::Object(map)) => Some(ClaudeMarkState {
            active: map.get("active").and_then(Value::as_bool).unwrap_or(true),
            spec_enforced: map
                .get("spec_enforced")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            spec_injected: map
                .get("spec_injected")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            resume_injected: map
                .get("resume_injected")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            edited_repo: map
                .get("edited_repo")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            gates: map.get("gates").and_then(|v| serde_json::from_value(v.clone()).ok()).unwrap_or_default(),
            thrash: map
                .get("thrash")
                .and_then(|v| serde_json::from_value::<ThrashState>(v.clone()).ok())
                .unwrap_or_default(),
        }),
        _ => Some(ClaudeMarkState {
            active: true,
            ..Default::default()
        }),
    }
}

fn write_mark_state(mark: &Path, state: &ClaudeMarkState) {
    if let Some(parent) = mark.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(s) = serde_json::to_string(state) {
        let _ = fs::write(mark, s);
    }
}

fn allowed_roots_claude(roots: &[PathBuf]) -> Vec<PathBuf> {
    let claude_dir = env::var("CLAUDE_CONFIG_DIR")
        .ok()
        .filter(|s| !s.is_empty())
        .map(|s| expand_home(&s))
        .unwrap_or_else(|| home_dir().join(".claude"));
    let mut allowed: Vec<PathBuf> = roots.to_vec();
    allowed.push(claude_dir.join("plans"));
    allowed.push(claude_dir.join("projects"));
    allowed.extend(extra_write_roots_for(roots));
    allowed.into_iter().map(|p| real_path(&p)).collect()
}

fn count_non_empty_lines(text: &str) -> usize {
    if text.is_empty() {
        0
    } else {
        text.lines().count()
    }
}

fn scope_changed_line_count(tool_name: &str, tool_input: &Value, resolved_path: &Path) -> usize {
    if tool_name == "Write" {
        let content = tool_input
            .get("content")
            .and_then(Value::as_str)
            .unwrap_or("");
        return dmb_state::scope_contract::estimate_changed_lines_for_write(resolved_path, content);
    }
    written_line_count(tool_name, tool_input)
}

fn written_line_count(tool_name: &str, tool_input: &Value) -> usize {
    match tool_name {
        "Write" => count_non_empty_lines(
            tool_input
                .get("content")
                .and_then(Value::as_str)
                .unwrap_or(""),
        ),
        "Edit" => count_non_empty_lines(
            tool_input
                .get("new_string")
                .and_then(Value::as_str)
                .unwrap_or(""),
        ),
        "MultiEdit" => tool_input
            .get("edits")
            .and_then(Value::as_array)
            .map(|edits| {
                edits
                    .iter()
                    .filter_map(|e| e.get("new_string").and_then(Value::as_str))
                    .map(count_non_empty_lines)
                    .sum()
            })
            .unwrap_or(0),
        "NotebookEdit" => count_non_empty_lines(
            tool_input
                .get("new_source")
                .and_then(Value::as_str)
                .unwrap_or(""),
        ),
        _ => 0,
    }
}

fn written_text_sample(tool_name: &str, tool_input: &Value) -> String {
    match tool_name {
        "Write" => tool_input
            .get("content")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string(),
        "Edit" => tool_input
            .get("new_string")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string(),
        "MultiEdit" => tool_input
            .get("edits")
            .and_then(Value::as_array)
            .map(|edits| {
                edits
                    .iter()
                    .filter_map(|e| e.get("new_string").and_then(Value::as_str))
                    .collect::<Vec<_>>()
                    .join("\n")
            })
            .unwrap_or_default(),
        "NotebookEdit" => tool_input
            .get("new_source")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string(),
        _ => String::new(),
    }
}

fn agent_guard_reason(prompt: &str) -> Option<&'static str> {
    if is_nested_env(false) && !allow_nested_subagents(prompt) {
        Some(CLAUDE_NESTED_REASON)
    } else {
        None
    }
}
fn handle_claude_bash(
    cmd_str: &str,
    root: &Path,
    sid: &str,
    spec_mode: SpecMode,
    active: bool,
    spec_enforced: bool,
    has_worker: bool,
    mark_state: Option<&ClaudeMarkState>,
) -> ClaudeOutput {
    if let Some(state) = mark_state {
        if let Some(reason) = crate::common::target::session_shell_deny_reason(root, &state.gates.roots, Some(cmd_str)) {
            return ClaudeOutput::deny(&reason);
        }
    }
    if has_worker {
        if let Some(reason) = worker_slice_shell_deny_reason(cmd_str) {
            return ClaudeOutput::deny(&reason);
        }
    }
    if !(active || spec_enforced) {
        return ClaudeOutput::allow();
    }
    if let Some(bad) = find_shell_reward_hack(cmd_str) {
        return ClaudeOutput::deny(&format!(
            "deepmodebot anti-reward-hacking guard blocked `{bad}`: {REWARD_HACK_SUFFIX_AGY_CLAUDE}"
        ));
    }
    if is_ship_command(cmd_str) {
        let default = ClaudeMarkState::default();
        let state = mark_state.unwrap_or(&default);
        if let Some(reason) = state.gates.ship(
            root, sid, state.spec_enforced || spec_enforced || spec_mode == SpecMode::Always,
            state.edited_repo, cmd_str,
        ) {
            return ClaudeOutput::deny(&reason);
        }
    }
    ClaudeOutput::allow()
}


fn handle_stop(event: &Value, mark: Option<&Path>) -> ClaudeOutput {
    let cwd = resolve_cwd(event);
    let roots = resolve_project_roots(&cwd);
    let root = &roots[0];
    let sid = session_id(event);
    let mut state = mark.and_then(read_mark_state).unwrap_or_default();
    let verdict = state.gates.stop(root, &sid, state.spec_enforced, state.edited_repo, state.active)
        .map(|(reason, pause)| (reason, pause || mark.is_none()));
    if let Some(mp) = mark {
        write_mark_state(mp, &state);
    }
    match verdict {
        Some((reason, true)) => ClaudeOutput::stdout_json(
            json!({ "continue": false, "stopReason": reason, "pause": true }), true),
        Some((reason, false)) => ClaudeOutput::stdout_json(
            json!({ "decision": "block", "reason": reason, "pause": false }), true),
        None => ClaudeOutput::allow(),
    }
}

fn claude_context_output(event_name: &str, text: String) -> ClaudeOutput {
    ClaudeOutput::stdout_json(
        json!({
            "hookSpecificOutput": {
                "hookEventName": event_name,
                "additionalContext": text,
            }
        }),
        false,
    )
}

fn prepare_mark_dir(mp: &Path) {
    if let Some(folder) = mp.parent() {
        let _ = fs::create_dir_all(folder);
        prune_old_files(folder, MARK_MAX_AGE_SECS);
    }
}

fn try_inactive_resume_context(
    mp: &Path,
    root: &Path,
    sid: &str,
    spec_mode: SpecMode,
    read_only: bool,
    prev_opt: Option<ClaudeMarkState>,
) -> ClaudeOutput {
    if spec_mode == SpecMode::Off
        || read_only
        || prev_opt.as_ref().is_some_and(|s| s.resume_injected)
    {
        return ClaudeOutput::allow();
    }
    let Some(resume_msg) = unfinished_board_resume_message(root, sid) else {
        return ClaudeOutput::allow();
    };
    prepare_mark_dir(mp);
    let mut st = prev_opt.unwrap_or_default();
    st.active = false;
    st.resume_injected = true;
    write_mark_state(mp, &st);
    claude_context_output("UserPromptSubmit", resume_msg)
}

fn collect_activate_context(
    root: &Path,
    sid: &str,
    spec_mode: SpecMode,
    activated: bool,
    read_only: bool,
    spec_enforced: bool,
    next: &mut ClaudeMarkState,
) -> Vec<String> {
    let mut ctx_parts: Vec<String> = Vec::new();
    if read_only {
        return ctx_parts;
    }
    if spec_mode != SpecMode::Off && !next.resume_injected {
        if let Some(resume_msg) = unfinished_board_resume_message(root, sid) {
            next.resume_injected = true;
            ctx_parts.push(resume_msg);
        }
    }
    if spec_enforced && !next.spec_injected {
        next.spec_injected = true;
        ctx_parts.push(spec_rubric_directive(sid, HarnessKind::Claude));
    }
    if activated && code_quality_enabled(root) {
        ctx_parts.push(code_quality_directive().to_string());
    }
    ctx_parts
}

fn handle_activate(event: &Value, mark: Option<&Path>) -> ClaudeOutput {
    let Some(mp) = mark else {
        return ClaudeOutput::allow();
    };
    let prompt = event.get("prompt").and_then(Value::as_str).unwrap_or("");
    let cwd = resolve_cwd(event);
    let roots = resolve_project_roots(&cwd);
    let root = &roots[0];
    let spec_mode = spec_rubric_mode(root);
    let sid = session_id(event);
    let activated = crx().activate.is_match(prompt);
    let read_only = crx().read_only_cmd.is_match(prompt);
    let quiet = crate::common::quiet_context(read_only, spec_mode, prompt);
    let prev_opt = read_mark_state(mp);
    let prev_active = prev_opt.as_ref().is_some_and(|s| s.active);

    if !activated && spec_mode != SpecMode::Always && !prev_active {
        return try_inactive_resume_context(mp, root, &sid, spec_mode, quiet, prev_opt);
    }
    prepare_mark_dir(mp);
    let prev = prev_opt.unwrap_or_default();
    let spec_enforced = spec_mode != SpecMode::Off && !read_only;
    let mut next = ClaudeMarkState {
        active: activated || prev.active,
        spec_enforced: spec_enforced || prev.spec_enforced,
        spec_injected: prev.spec_injected,
        resume_injected: prev.resume_injected,
        edited_repo: prev.edited_repo,
        thrash: ThrashState::default(),
        gates: prev.gates,
    };
    let ctx_parts = collect_activate_context(
        root,
        &sid,
        spec_mode,
        activated,
        quiet,
        spec_enforced,
        &mut next,
    );
    write_mark_state(mp, &next);
    if ctx_parts.is_empty() {
        ClaudeOutput::allow()
    } else {
        claude_context_output("UserPromptSubmit", ctx_parts.join("\n\n"))
    }
}

fn finalize_claude_thrash(
    mark: Option<&Path>,
    mark_state: Option<ClaudeMarkState>,
    active: bool,
    spec_enforced: bool,
    mark_edited: bool,
    signal: ThrashSignal<'_>,
) -> ClaudeOutput {
    if !(active || spec_enforced) {
        return ClaudeOutput::allow();
    }
    let Some(mp) = mark else {
        return ClaudeOutput::allow();
    };
    let mut st = mark_state.unwrap_or(ClaudeMarkState {
        active,
        spec_enforced,
        ..Default::default()
    });
    if mark_edited {
        st.edited_repo = true;
    }
    let thrash_msg = record_thrash_signal(&mut st.thrash, signal);
    write_mark_state(mp, &st);
    match thrash_msg {
        Some(msg) => claude_context_output("PreToolUse", msg),
        None => ClaudeOutput::allow(),
    }
}

#[allow(clippy::too_many_arguments)]
fn claude_write_deny_reason(
    tool_name: &str,
    tool_input: &Value,
    target: &str,
    target_abs: &Path,
    resolved_path: &Path,
    roots: &[PathBuf],
    active: bool,
    has_worker: bool,
) -> Option<String> {
    let root = &roots[0];
    let abs_str = target_abs.to_string_lossy();
    if has_worker {
        if let Some(reason) = slice_deny_reason(root, &abs_str) {
            return Some(reason);
        }
    }
    let allowed = allowed_roots_claude(roots);
    let target_inside_allowed = path_inside_any(resolved_path, &allowed);
    if active && !target_inside_allowed {
        return Some(containment_deny_reason(root, target));
    }
    if target_inside_allowed {
        let sample = written_text_sample(tool_name, tool_input);
        if let Some(reason) = ui_or_motion_contract_deny_reason(
            root,
            resolved_path,
            target,
            written_line_count(tool_name, tool_input),
            &sample,
        ) {
            return Some(reason);
        }
        if let Some(py_reason) = rust_only_no_python_deny_reason(root, resolved_path, target) {
            return Some(py_reason);
        }
        if let Some(violation) = dmb_state::scope_contract::check_write_against_repo_scope(
            root,
            &resolved_path,
            scope_changed_line_count(tool_name, tool_input, &resolved_path),
        ) {
            return Some(violation.reason);
        }
    }
    anti_tamper_write_deny_reason(target, target_abs, resolved_path)
}

#[allow(clippy::too_many_arguments)]
fn handle_claude_write_tool(
    tool_name: &str,
    tool_input: &Value,
    target: &str,
    cwd: &Path,
    roots: &[PathBuf],
    sid: &str,
    active: bool,
    spec_enforced: bool,
    has_worker: bool,
    mark: Option<&Path>,
    mut mark_state: Option<ClaudeMarkState>,
) -> ClaudeOutput {
    let root = &roots[0];
    let target_abs = absolute(target, cwd);
    let resolved_path = real_path(&target_abs);

    if !(active || has_worker || spec_enforced) {
        if let Some(reason) = anti_tamper_write_deny_reason(target, &target_abs, &resolved_path) {
            return ClaudeOutput::deny(&reason);
        }
        if let Some(py_reason) = rust_only_no_python_deny_reason(root, &resolved_path, target) {
            return ClaudeOutput::deny(&py_reason);
        }
        if let Some(violation) = dmb_state::scope_contract::check_write_against_repo_scope(
            root,
            &resolved_path,
            scope_changed_line_count(tool_name, tool_input, &resolved_path),
        ) {
            return ClaudeOutput::deny(&violation.reason);
        }
        return ClaudeOutput::allow();
    }
    if let Some(reason) = claude_write_deny_reason(
        tool_name,
        tool_input,
        target,
        &target_abs,
        &resolved_path,
        roots,
        active,
        has_worker,
    ) {
        return ClaudeOutput::deny(&reason);
    }
    let st = mark_state.get_or_insert_with(ClaudeMarkState::default);
    let Some(target_root) = st.gates.capture(&resolved_path, roots) else {
        if !path_inside_any(&resolved_path, roots) && !path_inside_any(&resolved_path, &extra_write_roots_for(roots))
            && path_inside_any(&resolved_path, &allowed_roots_claude(roots)) {
            return ClaudeOutput::allow();
        }
        return ClaudeOutput::deny(&containment_deny_reason(root, target));
    };
    if let Some(mp) = mark {
        write_mark_state(mp, st);
    }
    let root = &target_root;
    let abs_str = target_abs.to_string_lossy();
    let non_scratch = !has_worker && is_non_scratch_repo_write(root, &target_abs);
    if non_scratch && spec_enforced {
        let pre = spec_hook_check(root, "pre-write", sid, &abs_str, false, true, true);
        if pre.block {
            let reason = if pre.reason.is_empty() {
                "Spec-to-100 board required before editing".to_string()
            } else {
                pre.reason
            };
            return ClaudeOutput::deny(&reason);
        }
    }
    finalize_claude_thrash(
        mark,
        mark_state,
        active,
        spec_enforced,
        non_scratch,
        ThrashSignal::Edit(&abs_str),
    )
}

pub fn handle_claude_event(mode: &str, data_dir: Option<&str>, event: &Value) -> ClaudeOutput {
    if !event.is_object() {
        return ClaudeOutput::allow();
    }
    let mark = session_mark(data_dir, event);

    if mode == "session-notice" {
        let cwd = resolve_cwd(event);
        if let Some(notice) = rules_watch_notice(&cwd, "claude") {
            return ClaudeOutput {
                stdout: Some(notice),
                stderr: None,
                exit_code: 0,
                denied: false,
            };
        }
        return ClaudeOutput::allow();
    }

    if mode == "stop" {
        return handle_stop(event, mark.as_deref());
    }

    if mode == "activate" {
        return handle_activate(event, mark.as_deref());
    }

    // PreToolUse (`enforce` or `if-active`)
    let tool_name = event.get("tool_name").and_then(Value::as_str).unwrap_or("");
    let Some(tool_input) = event.get("tool_input").filter(|v| v.is_object()) else {
        return ClaudeOutput::allow();
    };
    let cwd = resolve_cwd(event);
    let is_write = matches!(tool_name, "Write" | "Edit" | "MultiEdit" | "NotebookEdit");
    let target_opt = tool_input
        .get("file_path")
        .or_else(|| tool_input.get("notebook_path"))
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty());

    // Rule approval runs unconditionally, active session or not.
    let rule_reason = if tool_name == "Bash" {
        let cmd = tool_input
            .get("command")
            .and_then(Value::as_str)
            .unwrap_or("");
        rule_deny_reason(&cwd, &[], cmd)
    } else if is_write {
        target_opt.and_then(|t| rule_deny_reason(&cwd, &[t.to_string()], ""))
    } else {
        None
    };
    if let Some(reason) = rule_reason {
        return ClaudeOutput::deny(&reason);
    }

    if tool_name == "Agent" {
        let prompt = tool_input
            .get("prompt")
            .and_then(Value::as_str)
            .unwrap_or("");
        if let Some(reason) = agent_guard_reason(prompt) {
            return ClaudeOutput::deny(reason);
        }
        return ClaudeOutput::allow();
    }

    let mark_state = mark.as_deref().and_then(read_mark_state);
    let roots = resolve_project_roots(&cwd);
    let root = &roots[0];
    let spec_mode = spec_rubric_mode(root);
    let active = mode != "if-active" || mark_state.as_ref().is_some_and(|s| s.active);
    let spec_enforced = spec_mode != SpecMode::Off
        && (mark_state.as_ref().is_some_and(|s| s.spec_enforced) || spec_mode == SpecMode::Always);
    let worker = env::var("DEEPMODEBOT_WORKER_ID")
        .ok()
        .filter(|s| !s.is_empty());
    let sid = session_id(event);

    if active || worker.is_some() {
        let holdout_hit = if tool_name == "Bash" {
            let cmd = tool_input
                .get("command")
                .and_then(Value::as_str)
                .unwrap_or("");
            holdout_command_hit(cmd, &cwd, false)
        } else {
            holdout_tool_hit(tool_name, tool_input, &cwd)
        };
        if let Some(hit) = holdout_hit {
            return ClaudeOutput::deny(&holdout_reason_backticked(&hit));
        }
    }

    if tool_name == "Bash" {
        let cmd_str = tool_input
            .get("command")
            .and_then(Value::as_str)
            .unwrap_or("");
        let out = handle_claude_bash(
            cmd_str,
            root,
            &sid,
            spec_mode,
            active,
            spec_enforced,
            worker.is_some(),
            mark_state.as_ref(),
        );
        if out.denied {
            return out;
        }
        return finalize_claude_thrash(
            mark.as_deref(),
            mark_state,
            active,
            spec_enforced,
            false,
            ThrashSignal::Shell(cmd_str),
        );
    }

    if !is_write {
        return ClaudeOutput::allow();
    }
    let Some(target) = target_opt else {
        return ClaudeOutput::allow();
    };
    handle_claude_write_tool(
        tool_name,
        tool_input,
        target,
        &cwd,
        &roots,
        &sid,
        active,
        spec_enforced,
        worker.is_some(),
        mark.as_deref(),
        mark_state,
    )
}

/// Parse raw Claude Code hook JSON and return the structured outcome.
pub fn handle_claude_json(mode: &str, data_dir: Option<&str>, raw_json: &str) -> ClaudeOutput {
    match serde_json::from_str::<Value>(raw_json) {
        Ok(event) => handle_claude_event(mode, data_dir, &event),
        Err(_) => ClaudeOutput {
            stdout: None,
            stderr: Some(
                "deepmodebot contain guard: unreadable hook input; not blocking".to_string(),
            ),
            exit_code: 0,
            denied: false,
        },
    }
}

/// CLI entrypoint for `dmb hook claude [enforce | if-active <data-dir> | activate <data-dir> | session-notice | stop <data-dir>]`.
pub fn run_cli(args: &[String]) -> ExitCode {
    let mode = args.first().map(String::as_str).unwrap_or("enforce");
    let data_dir = args.get(1).map(String::as_str);
    let mut raw = String::new();
    let _ = io::stdin().read_to_string(&mut raw);
    let out = handle_claude_json(mode, data_dir, &raw);
    if let Some(err) = out.stderr {
        eprintln!("{err}");
    }
    if let Some(stdout) = out.stdout {
        println!("{stdout}");
    }
    ExitCode::from(out.exit_code)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_written_line_count_and_sample_for_multiedit_and_notebookedit() {
        let multi = json!({
            "file_path": "src/compositions/Hero.tsx",
            "edits": [
                { "old_string": "a", "new_string": "import { useCurrentFrame } from 'remotion';\nconst x = 1;" },
                { "old_string": "b", "new_string": "const y = 2;\nconst z = 3;\nconst w = 4;" }
            ]
        });
        assert_eq!(written_line_count("MultiEdit", &multi), 5);
        let sample = written_text_sample("MultiEdit", &multi);
        assert!(sample.contains("from 'remotion'"));
        assert!(sample.contains("const w = 4;"));

        let nb = json!({
            "notebook_path": "demo.ipynb",
            "new_source": "import { useCurrentFrame } from 'remotion';\nline2\nline3"
        });
        assert_eq!(written_line_count("NotebookEdit", &nb), 3);
        assert!(written_text_sample("NotebookEdit", &nb).contains("from 'remotion'"));
    }
}
