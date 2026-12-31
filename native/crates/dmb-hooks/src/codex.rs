use crate::common::target::{session_shell_deny_reason, TargetGates};
use crate::common::{
    allow_nested_subagents, anti_tamper_write_deny_reason, code_quality_directive, code_quality_enabled,
    containment_deny_reason, extra_write_roots_for, find_shell_reward_hack, holdout_command_hit,
    holdout_reason_backticked, holdout_tool_hit, is_nested_env, is_non_scratch_repo_write, is_ship_command,
    path_inside_any, prune_old_files, quiet_context, record_thrash_signal, resolve_project_roots,
    rule_deny_reason, rules_watch_notice, rust_only_no_python_deny_reason, sanitize_id, slice_deny_reason,
    spec_hook_check, spec_rubric_directive, spec_rubric_mode, ui_or_motion_contract_deny_reason,
    unfinished_board_resume_message, worker_slice_shell_deny_reason, HarnessKind, SpecMode, ThrashSignal,
    ThrashState, AGY_NESTED_REASON, MARK_MAX_AGE_SECS, REWARD_HACK_SUFFIX_AGY_CLAUDE,
};
use dmb_core::paths::{absolute, atomic_write_bytes, expand_home, home_dir, real_path};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::env;
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::LazyLock;

const MODES: &[&str] = &["auto", "session-start", "session-notice", "activate", "if-active", "post", "enforce", "stop"];
const PATCH_HEADERS: [&str; 4] = ["*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "];
const UNPARSED_PATCH_REASON: &str = "deepmodebot: apply_patch input had no parseable `*** Add File:`, `*** Update File:`, `*** Delete File:` or `*** Move to:` target; blocking fail-closed.";
const USAGE: &str = "usage: dmb hook codex [auto | session-start | activate | if-active | enforce | stop] [data-dir | --data-dir <dir>]";

struct CodexRegexes {
    activate: Regex,
    read_only: Regex,
}

static CRX: LazyLock<CodexRegexes> = LazyLock::new(|| CodexRegexes {
    activate: Regex::new(r"(?:^|\s)\$deepmodebot(?::[\w-]+)?\b|^\s*/(?:deepmodebot:|(?:deep|deepmodebot)\b)")
        .expect("valid regex"),
    read_only: Regex::new(r"(?i)(?:^|\s)[$/]deepmodebot:(?:review-pr|pr-thread)\b").expect("valid regex"),
});

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
struct CodexMarkState {
    active: bool,
    spec_enforced: bool,
    spec_injected: bool,
    resume_injected: bool,
    edited_repo: bool,
    thrash: ThrashState,
    gates: TargetGates,
}

#[derive(Debug, Clone, PartialEq)]
pub struct CodexOutput {
    pub stdout: Value,
    pub stderr: Option<String>,
    pub denied: bool,
}

impl CodexOutput {
    fn allow() -> Self {
        Self { stdout: json!({}), stderr: None, denied: false }
    }

    fn deny(reason: &str) -> Self {
        let stdout = json!({"hookSpecificOutput": {
            "hookEventName": "PreToolUse",
            "permissionDecision": "deny",
            "permissionDecisionReason": reason,
        }});
        Self { stdout, stderr: None, denied: true }
    }

    fn context(event: &str, parts: Vec<String>) -> Self {
        if parts.is_empty() {
            return Self::allow();
        }
        let stdout = json!({"hookSpecificOutput": {"hookEventName": event, "additionalContext": parts.join("\n\n")}});
        Self { stdout, stderr: None, denied: false }
    }
}

fn resolve_cwd(event: &Value) -> PathBuf {
    match event.get("cwd").and_then(Value::as_str).map(str::trim) {
        Some(cwd) if !cwd.is_empty() => expand_home(cwd),
        _ => env::current_dir().unwrap_or_else(|_| PathBuf::from(".")),
    }
}

fn session_id(event: &Value) -> String {
    let raw = event.get("session_id").or_else(|| event.get("sessionId")).and_then(Value::as_str);
    raw.map(sanitize_id).unwrap_or_default()
}

fn default_guard_dir() -> PathBuf {
    let codex_home = env::var("CODEX_HOME").ok().filter(|v| !v.trim().is_empty());
    codex_home.map_or_else(|| home_dir().join(".codex"), |v| expand_home(v.trim())).join("deepmodebot-guard")
}

fn session_mark(data_dir: Option<&str>, event: &Value) -> Option<PathBuf> {
    let sid = session_id(event);
    if sid.is_empty() {
        return None;
    }
    let dir = data_dir.map(str::trim).filter(|d| !d.is_empty()).map_or_else(default_guard_dir, expand_home);
    Some(dir.join("active-sessions").join(sid))
}

fn read_mark(mark: &Path) -> Option<CodexMarkState> {
    let raw = fs::read_to_string(mark).ok()?;
    let val = serde_json::from_str::<Value>(raw.trim())
        .ok()
        .filter(Value::is_object)
        .unwrap_or_else(|| json!({"active": true}));
    let has_active = val.get("active").and_then(Value::as_bool).is_some();
    let mut state: CodexMarkState = serde_json::from_value(val).unwrap_or_default();
    if !has_active {
        state.active = true;
    }
    Some(state)
}

fn write_mark(mark: &Path, state: &CodexMarkState) {
    if let Some(parent) = mark.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(body) = serde_json::to_string(state) {
        let _ = atomic_write_bytes(mark, body.as_bytes());
    }
}

fn prepare_mark_dir(mark: &Path) {
    if let Some(folder) = mark.parent() {
        let _ = fs::create_dir_all(folder);
        prune_old_files(folder, MARK_MAX_AGE_SECS);
    }
}

fn worker_env() -> bool {
    env::var("DEEPMODEBOT_WORKER_ID").is_ok_and(|v| !v.is_empty())
}

fn value_texts(value: Option<&Value>) -> Vec<&str> {
    match value {
        Some(Value::String(text)) => vec![text.as_str()],
        Some(Value::Array(items)) => items.iter().filter_map(Value::as_str).collect(),
        _ => Vec::new(),
    }
}

fn patch_targets(patch: &str, out: &mut Vec<String>) {
    for line in patch.lines() {
        let Some(path) = PATCH_HEADERS.iter().find_map(|h| line.trim().strip_prefix(h)) else { continue };
        let path = path.trim().to_string();
        if !path.is_empty() && !out.contains(&path) {
            out.push(path);
        }
    }
}

struct WriteRequest {
    targets: Vec<String>,
    text: String,
    lines: usize,
}

impl WriteRequest {
    fn parse(input: &Value) -> Self {
        let patch = ["command", "patch", "input"].iter().flat_map(|key| value_texts(input.get(*key))).collect::<Vec<_>>().join("\n");
        let mut targets = Vec::new();
        patch_targets(&patch, &mut targets);
        let file = input.get("file_path").and_then(Value::as_str).map(str::trim).filter(|p| !p.is_empty());
        if let Some(path) = file.filter(|p| !targets.iter().any(|t| t == p)) {
            targets.push(path.to_string());
        }
        if !patch.trim().is_empty() {
            let lines = patch.lines().filter(|line| line.starts_with('+')).count();
            return Self { targets, text: patch, lines };
        }
        let body = ["content", "new_string"].iter().find_map(|key| input.get(*key).and_then(Value::as_str)).unwrap_or("");
        Self { targets, text: body.to_string(), lines: body.lines().count() }
    }
}

fn content_deny_reason(root: &Path, resolved: &Path, target: &str, edit: &WriteRequest) -> Option<String> {
    ui_or_motion_contract_deny_reason(root, resolved, target, edit.lines, &edit.text)
        .or_else(|| rust_only_no_python_deny_reason(root, resolved, target))
}

fn spawn_guard(input: &Value) -> CodexOutput {
    let nested = is_nested_env(false) || worker_env();
    if nested && !allow_nested_subagents(&input.to_string()) {
        return CodexOutput::deny(AGY_NESTED_REASON);
    }
    CodexOutput::allow()
}

struct ToolCall<'a> {
    tool: &'a str,
    input: &'a Value,
    cwd: PathBuf,
    roots: Vec<PathBuf>,
    sid: String,
    mark: Option<PathBuf>,
    state: CodexMarkState,
    active: bool,
    spec_enforced: bool,
    worker: bool,
}

impl<'a> ToolCall<'a> {
    fn load(mode: &str, event: &'a Value, mark: Option<PathBuf>) -> Option<Self> {
        let input = event.get("tool_input").filter(|v| v.is_object())?;
        let cwd = resolve_cwd(event);
        let roots = resolve_project_roots(&cwd);
        let spec_mode = spec_rubric_mode(&roots[0]);
        let saved = mark.as_deref().and_then(read_mark);
        let active = mode == "enforce" || saved.as_ref().is_some_and(|s| s.active);
        let spec_enforced = spec_mode != SpecMode::Off
            && (spec_mode == SpecMode::Always || saved.as_ref().is_some_and(|s| s.spec_enforced));
        let state = saved.unwrap_or_else(|| CodexMarkState { active, spec_enforced, ..Default::default() });
        let tool = event.get("tool_name").and_then(Value::as_str).unwrap_or("");
        Some(Self { tool, input, cwd, roots, sid: session_id(event), mark, state, active, spec_enforced, worker: worker_env() })
    }

    fn guarded(&self) -> bool {
        self.active || self.worker
    }

    fn dispatch(self) -> CodexOutput {
        match self.tool {
            "spawn_agent" | "Agent" => spawn_guard(self.input),
            "Bash" => self.shell(),
            "apply_patch" | "Edit" | "Write" | "MultiEdit" => self.write(),
            _ => self.other_tool(),
        }
    }

    fn other_tool(&self) -> CodexOutput {
        let hit = self.guarded().then(|| holdout_tool_hit(self.tool, self.input, &self.cwd)).flatten();
        hit.map_or_else(CodexOutput::allow, |hit| CodexOutput::deny(&holdout_reason_backticked(&hit)))
    }

    fn shell(self) -> CodexOutput {
        let command = value_texts(self.input.get("command")).join(" ");
        match self.shell_deny_reason(&command) {
            Some(reason) => CodexOutput::deny(&reason),
            None => self.record(false, ThrashSignal::Shell(&command)),
        }
    }

    fn shell_deny_reason(&self, command: &str) -> Option<String> {
        rule_deny_reason(&self.cwd, &[], command)
            .or_else(|| {
                let hit = self.guarded().then(|| holdout_command_hit(command, &self.cwd, false)).flatten();
                hit.map(|hit| holdout_reason_backticked(&hit))
            })
            .or_else(|| session_shell_deny_reason(&self.cwd, &self.state.gates.roots, Some(command)))
            .or_else(|| worker_slice_shell_deny_reason(command))
            .or_else(|| self.enforced_shell_reason(command))
    }

    fn enforced_shell_reason(&self, command: &str) -> Option<String> {
        if !(self.active || self.spec_enforced) {
            return None;
        }
        if let Some(bad) = find_shell_reward_hack(command) {
            return Some(format!("deepmodebot anti-reward-hacking guard blocked `{bad}`: {REWARD_HACK_SUFFIX_AGY_CLAUDE}"));
        }
        if !is_ship_command(command) {
            return None;
        }
        let enforced = self.state.spec_enforced || self.spec_enforced;
        self.state.gates.ship(&self.roots[0], &self.sid, enforced, self.state.edited_repo, command)
    }

    fn write(mut self) -> CodexOutput {
        let edit = WriteRequest::parse(self.input);
        let Some(first) = edit.targets.first() else {
            let unparsed = self.tool == "apply_patch" && !edit.text.trim().is_empty();
            return if unparsed { CodexOutput::deny(UNPARSED_PATCH_REASON) } else { CodexOutput::allow() };
        };
        if let Some(reason) = self.write_deny_reason(&edit) {
            return CodexOutput::deny(&reason);
        }
        if !(self.guarded() || self.spec_enforced) {
            return CodexOutput::allow();
        }
        let captured = self.capture(&edit.targets);
        if let Some(mark) = &self.mark {
            write_mark(mark, &self.state);
        }
        let first = absolute(first, &self.cwd).to_string_lossy().into_owned();
        match captured {
            Ok(edited) => self.record(edited, ThrashSignal::Edit(&first)),
            Err(reason) => CodexOutput::deny(&reason),
        }
    }

    fn write_deny_reason(&self, edit: &WriteRequest) -> Option<String> {
        rule_deny_reason(&self.cwd, &edit.targets, "")
            .or_else(|| edit.targets.iter().find_map(|target| self.target_deny_reason(target, edit)))
    }

    fn target_deny_reason(&self, target: &str, edit: &WriteRequest) -> Option<String> {
        let abs = absolute(target, &self.cwd);
        let resolved = real_path(&abs);
        let hit = self.guarded().then(|| holdout_tool_hit("Write", &json!({"file_path": target}), &self.cwd)).flatten();
        if let Some(hit) = hit {
            return Some(holdout_reason_backticked(&hit));
        }
        if !(self.guarded() || self.spec_enforced) {
            return anti_tamper_write_deny_reason(target, &abs, &resolved)
                .or_else(|| rust_only_no_python_deny_reason(&self.roots[0], &resolved, target));
        }
        self.policy_reason(target, &abs, &resolved, edit)
    }

    fn policy_reason(&self, target: &str, abs: &Path, resolved: &Path, edit: &WriteRequest) -> Option<String> {
        let root = &self.roots[0];
        let allowed: Vec<PathBuf> = self.roots.iter().cloned().chain(extra_write_roots_for(&self.roots)).map(|p| real_path(&p)).collect();
        let inside = path_inside_any(resolved, &allowed);
        self.worker.then(|| slice_deny_reason(root, &abs.to_string_lossy())).flatten()
            .or_else(|| (self.active && !inside).then(|| containment_deny_reason(root, target)))
            .or_else(|| inside.then(|| content_deny_reason(root, resolved, target, edit)).flatten())
            .or_else(|| anti_tamper_write_deny_reason(target, abs, resolved))
    }

    fn capture(&mut self, targets: &[String]) -> Result<bool, String> {
        let mut edited = false;
        for target in targets {
            let abs = absolute(target, &self.cwd);
            let Some(root) = self.state.gates.capture(&real_path(&abs), &self.roots) else {
                return Err(containment_deny_reason(&self.roots[0], target));
            };
            if self.worker || !is_non_scratch_repo_write(&root, &abs) {
                continue;
            }
            edited = true;
            self.spec_pre_write(&root, &abs)?;
        }
        Ok(edited)
    }

    fn spec_pre_write(&self, root: &Path, abs: &Path) -> Result<(), String> {
        if !self.spec_enforced {
            return Ok(());
        }
        let pre = spec_hook_check(root, "pre-write", &self.sid, &abs.to_string_lossy(), false, true, true);
        match (pre.block, pre.reason.is_empty()) {
            (false, _) => Ok(()),
            (true, true) => Err("Spec-to-100 board required before editing".to_string()),
            (true, false) => Err(pre.reason),
        }
    }

    fn record(mut self, edited: bool, signal: ThrashSignal<'_>) -> CodexOutput {
        let Some(mark) = self.mark.as_deref().filter(|_| self.active || self.spec_enforced) else {
            return CodexOutput::allow();
        };
        self.state.edited_repo |= edited;
        let note = record_thrash_signal(&mut self.state.thrash, signal);
        write_mark(mark, &self.state);
        CodexOutput::context("PreToolUse", note.into_iter().collect())
    }
}

struct PromptTurn {
    root: PathBuf,
    sid: String,
    spec_mode: SpecMode,
    activated: bool,
    read_only: bool,
    quiet: bool,
}

impl PromptTurn {
    fn new(event: &Value) -> Self {
        let prompt = event.get("prompt").and_then(Value::as_str).unwrap_or("");
        let root = resolve_project_roots(&resolve_cwd(event)).swap_remove(0);
        let spec_mode = spec_rubric_mode(&root);
        let read_only = CRX.read_only.is_match(prompt);
        Self {
            sid: session_id(event),
            activated: CRX.activate.is_match(prompt),
            quiet: quiet_context(read_only, spec_mode, prompt),
            root,
            spec_mode,
            read_only,
        }
    }

    fn spec_enforced(&self) -> bool {
        self.spec_mode != SpecMode::Off && !self.read_only
    }

    fn inactive_resume(&self, mark: &Path, prev: Option<CodexMarkState>) -> CodexOutput {
        if self.spec_mode == SpecMode::Off || self.quiet || prev.as_ref().is_some_and(|s| s.resume_injected) {
            return CodexOutput::allow();
        }
        let Some(message) = unfinished_board_resume_message(&self.root, &self.sid) else {
            return CodexOutput::allow();
        };
        prepare_mark_dir(mark);
        let state = CodexMarkState { active: false, resume_injected: true, ..prev.unwrap_or_default() };
        write_mark(mark, &state);
        CodexOutput::context("UserPromptSubmit", vec![message])
    }

    fn context(&self, next: &mut CodexMarkState) -> Vec<String> {
        if self.quiet {
            return Vec::new();
        }
        let resume = (self.spec_mode != SpecMode::Off && !next.resume_injected)
            .then(|| unfinished_board_resume_message(&self.root, &self.sid))
            .flatten();
        next.resume_injected |= resume.is_some();
        let directive = (self.spec_enforced() && !next.spec_injected)
            .then(|| spec_rubric_directive(&self.sid, HarnessKind::Codex));
        next.spec_injected |= directive.is_some();
        let quality = (self.activated && code_quality_enabled(&self.root)).then(|| code_quality_directive().to_string());
        resume.into_iter().chain(directive).chain(quality).collect()
    }
}

fn activate(event: &Value, mark: Option<&Path>) -> CodexOutput {
    let Some(mark) = mark else {
        return CodexOutput::allow();
    };
    let turn = PromptTurn::new(event);
    let prev = read_mark(mark);
    if !turn.activated && turn.spec_mode != SpecMode::Always && !prev.as_ref().is_some_and(|s| s.active) {
        return turn.inactive_resume(mark, prev);
    }
    prepare_mark_dir(mark);
    let prev = prev.unwrap_or_default();
    let mut next = CodexMarkState {
        active: turn.activated || prev.active,
        spec_enforced: turn.spec_enforced() || prev.spec_enforced,
        thrash: ThrashState::default(),
        ..prev
    };
    let parts = turn.context(&mut next);
    write_mark(mark, &next);
    CodexOutput::context("UserPromptSubmit", parts)
}

fn session_start(event: &Value) -> CodexOutput {
    let cwd = resolve_cwd(event);
    let root = resolve_project_roots(&cwd).swap_remove(0);
    let board = (spec_rubric_mode(&root) != SpecMode::Off)
        .then(|| unfinished_board_resume_message(&root, &session_id(event)))
        .flatten();
    let parts = rules_watch_notice(&cwd, "codex").into_iter().chain(board).collect();
    CodexOutput::context("SessionStart", parts)
}

fn stop(event: &Value, mark: Option<&Path>) -> CodexOutput {
    let root = resolve_project_roots(&resolve_cwd(event)).swap_remove(0);
    let sid = session_id(event);
    let mut state = mark.and_then(read_mark).unwrap_or_default();
    let verdict = state.gates.stop_recovering(&root, &sid, state.spec_enforced, state.edited_repo, state.active);
    if let Some(mark) = mark {
        write_mark(mark, &state);
    }
    let stdout = match verdict {
        None => return CodexOutput::allow(),
        Some((reason, pause)) if pause || mark.is_none() => json!({"continue": false, "stopReason": reason}),
        Some((reason, _)) => json!({"decision": "block", "reason": reason}),
    };
    CodexOutput { stdout, stderr: None, denied: true }
}

fn auto_mode(event: &Value) -> &'static str {
    let name = event.get("hook_event_name").or_else(|| event.get("hookEventName")).and_then(Value::as_str);
    match name.unwrap_or("") {
        "SessionStart" => "session-start",
        "UserPromptSubmit" => "activate",
        "PreToolUse" => "if-active",
        "PostToolUse" | "PostToolUseFailure" => "post",
        "Stop" => "stop",
        _ => "",
    }
}

pub fn handle_codex_event(mode: &str, data_dir: Option<&str>, event: &Value) -> CodexOutput {
    if !event.is_object() {
        return CodexOutput::allow();
    }
    let mark = session_mark(data_dir, event);
    let mode = if mode == "auto" { auto_mode(event) } else { mode };
    if let Some(d) = crate::investigation::dispatch(mark.as_deref(), &resolve_cwd(event), &session_id(event), mode, event) {
        if mode == "stop" {
            let stdout = if d.pause {
                json!({"continue":false,"stopReason":d.reason})
            } else {
                json!({"decision":"block","reason":d.reason})
            };
            return CodexOutput { stdout, stderr: None, denied: true };
        }
        return CodexOutput::deny(&d.reason);
    }
    match mode {
        "session-start" | "session-notice" => session_start(event),
        "activate" => activate(event, mark.as_deref()),
        "stop" => stop(event, mark.as_deref()),
        "if-active" | "enforce" => ToolCall::load(mode, event, mark).map_or_else(CodexOutput::allow, ToolCall::dispatch),
        _ => CodexOutput::allow(),
    }
}

/// Parse raw Codex hook JSON and return the structured outcome.
pub fn handle_codex_json(mode: &str, data_dir: Option<&str>, raw_json: &str) -> CodexOutput {
    match serde_json::from_str::<Value>(raw_json) {
        Ok(event) => handle_codex_event(mode, data_dir, &event),
        Err(_) => CodexOutput {
            stdout: json!({}),
            stderr: Some("deepmodebot codex guard: unreadable hook input; not blocking".to_string()),
            denied: false,
        },
    }
}

fn parse_args(args: &[String]) -> (&str, Option<&str>) {
    let words: Vec<&str> = args.iter().map(String::as_str).collect();
    match words.as_slice() {
        [] => ("auto", None),
        ["--data-dir"] | [_, "--data-dir"] => ("", None),
        ["--data-dir", dir, ..] => ("auto", Some(dir)),
        [mode, "--data-dir", dir, ..] | [mode, dir, ..] => (mode, Some(dir)),
        [mode] => (mode, None),
    }
}

/// CLI entrypoint for `dmb hook codex [mode] [data-dir]`; with no mode it dispatches on `hook_event_name`.
pub fn run_cli(args: &[String]) -> ExitCode {
    let (mode, data_dir) = parse_args(args);
    if !MODES.contains(&mode) {
        eprintln!("{USAGE}");
        return ExitCode::from(1);
    }
    let mut raw = String::new();
    let _ = io::stdin().read_to_string(&mut raw);
    let out = handle_codex_json(mode, data_dir, &raw);
    if let Some(err) = out.stderr {
        eprintln!("{err}");
    }
    println!("{}", out.stdout);
    ExitCode::SUCCESS
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn patch_targets_cover_every_header_and_cli_shapes() {
        let input = json!({"command": ["apply_patch", "*** Begin Patch\n*** Add File: a.rs\n+*** Add File: body.rs\n *** Update File: b.rs\n\t*** Move to: c.rs\n  *** Delete File: d.rs\n context *** Add File: e.rs\n*** End Patch"]});
        let edit = WriteRequest::parse(&input);
        assert_eq!(edit.targets, ["a.rs", "b.rs", "c.rs", "d.rs"]);
        assert_eq!(edit.lines, 1);
        let args = |list: &[&str]| list.iter().map(|s| s.to_string()).collect::<Vec<_>>();
        assert_eq!(parse_args(&args(&[])), ("auto", None));
        assert_eq!(parse_args(&args(&["--data-dir"])), ("", None));
        assert_eq!(parse_args(&args(&["stop", "--data-dir"])), ("", None));
        assert_eq!(parse_args(&args(&["--data-dir", "d"])), ("auto", Some("d")));
        assert_eq!(parse_args(&args(&["stop", "--data-dir", "d"])), ("stop", Some("d")));
        assert_eq!(parse_args(&args(&["activate", "d"])), ("activate", Some("d")));
        assert!(CRX.activate.is_match("please $deepmodebot fix it"));
        assert!(CRX.activate.is_match("$deepmodebot:deepmodebot ship"));
        assert!(!CRX.activate.is_match("cost is $deepmodebotx"));
        assert!(CRX.read_only.is_match("$deepmodebot:review-pr 12"));
        assert_eq!(auto_mode(&json!({"hook_event_name": "SubagentStop"})), "");
        assert_eq!(auto_mode(&json!({"hook_event_name": "Stop"})), "stop");
    }
}
