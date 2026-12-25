use crate::common::{
    allow_nested_subagents,
    containment_deny_reason, eval_rule_deny_reason, ui_or_motion_contract_deny_reason,
    extra_write_roots_for, extract_omp_edit_targets, find_shell_reward_hack, has_session_board,
    holdout_command_hit, holdout_reason_quoted, holdout_tool_hit, is_any_url,
    is_code_quality_path, is_nested_env, is_non_scratch_repo_write, is_overhead_agent,
    is_session_url, is_ship_command, is_spec_rubric_path, is_worker_slices_path, path_inside_any,
    prune_old_files, record_thrash_signal, resolve_project_roots, rule_deny_reason,
    rules_watch_notice, rust_only_no_python_deny_reason, sanitize_id, slice_deny_reason,
    spec_hook_check, spec_rubric_directive, spec_rubric_mode, strip_omp_target_wrappers,
    worker_slice_shell_deny_reason, HarnessKind, SpecMode, ThrashSignal, ThrashState,
    CODE_QUALITY_ANTI_TAMPER_REASON, MARK_MAX_AGE_SECS,
    OMP_NESTED_REASON, REWARD_HACK_SUFFIX_OMP, SPEC_ANTI_TAMPER_REASON,
    WORKER_SLICE_ANTI_TAMPER_REASON,
};
use crate::requested_push::RequestedPush;
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{absolute, expand_home, home_dir, real_path};
use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};
use std::env;
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::ExitCode;

const WRITE_TOOLS: &[&str] = &["write", "edit", "ast_edit"];

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct OmpSessionState {
    #[serde(default)]
    spec_turn_armed: bool,
    #[serde(default)]
    has_edited_repo: bool,
    #[serde(default)]
    spec_injected: bool,
    #[serde(default)]
    resume_injected: bool,
    #[serde(default)]
    inspection_turn: bool,
    #[serde(default)]
    inline_only: bool,
    #[serde(default)]
    thrash: ThrashState,
    #[serde(default)]
    gates: crate::common::target::TargetGates,
    #[serde(default)]
    requested_push: Option<RequestedPush>,
}

fn omp_guard_data_dir() -> PathBuf {
    for key in ["OMP_GUARD_DATA_DIR", "PLUGIN_DATA"] {
        if let Ok(v) = env::var(key) {
            if !v.trim().is_empty() {
                return PathBuf::from(v.trim());
            }
        }
    }
    home_dir()
        .join(".omp")
        .join("agent")
        .join("deepmodebot-guard")
}

fn session_state_path(sid: &str) -> PathBuf {
    omp_guard_data_dir()
        .join("sessions")
        .join(format!("{sid}.json"))
}

fn apply_inline_session_overrides(state: &mut OmpSessionState, obj: &Map<String, Value>) {
    if let Some(v) = obj.get("specTurnArmed").and_then(Value::as_bool) {
        state.spec_turn_armed = v;
    }
    if let Some(v) = obj.get("hasEditedRepo").and_then(Value::as_bool) {
        state.has_edited_repo = v;
    }
    if let Some(v) = obj.get("specInjected").and_then(Value::as_bool) {
        state.spec_injected = v;
    }
    if let Some(v) = obj.get("resumeInjected").and_then(Value::as_bool) {
        state.resume_injected = v;
    }
    if let Some(t) = obj
        .get("thrash")
        .and_then(|v| serde_json::from_value::<ThrashState>(v.clone()).ok())
    {
        state.thrash = t;
    }
}

fn read_session_state(sid: &str, inline_state: Option<&Value>) -> OmpSessionState {
    let mut state = fs::read_to_string(session_state_path(sid))
        .ok()
        .and_then(|raw| serde_json::from_str::<OmpSessionState>(&raw).ok())
        .unwrap_or_default();
    if let Some(obj) = inline_state.and_then(Value::as_object) {
        apply_inline_session_overrides(&mut state, obj);
    }
    state
}

fn write_session_state(sid: &str, state: &OmpSessionState) {
    let path = session_state_path(sid);
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(s) = serde_json::to_string(state) {
        let _ = fs::write(&path, s);
    }
}

fn split_event_and_ctx<'a>(payload: &'a Value) -> (&'a Value, &'a Value) {
    let ev = payload.get("event").filter(|v| v.is_object()).unwrap_or(payload);
    let ctx = payload.get("ctx").filter(|v| v.is_object()).unwrap_or(payload);
    (ev, ctx)
}

fn resolve_cwd(ctx: &Value, payload: &Value) -> PathBuf {
    for src in [ctx, payload] {
        if let Some(c) = src.get("cwd").and_then(Value::as_str) {
            let t = c.trim();
            if !t.is_empty() {
                return expand_home(t);
            }
        }
    }
    env::current_dir().unwrap_or_else(|_| PathBuf::from("."))
}

fn is_subagent(ctx: &Value) -> bool {
    ctx.get("agent")
        .and_then(|a| a.get("kind"))
        .and_then(Value::as_str)
        == Some("sub")
}

impl OmpSessionState {
    fn can_inspect(&self, root: &Path, sid: &str, mode: SpecMode) -> bool {
        mode != SpecMode::Always && !self.has_edited_repo && self.gates.roots.is_empty()
            && !has_session_board(root, sid)
    }

    fn begin_turn(&mut self, ev: &Value, ctx: &Value, root: &Path, sid: &str) {
        self.thrash = ThrashState::default();
        let prompt = ev["prompt"].as_str().unwrap_or_default();
        self.requested_push = RequestedPush::from_prompt(root, prompt);
        let inspection = crate::common::inspection_prompt(prompt);
        self.inline_only = inline_budget(ev, ctx).unwrap_or(inspection);
        let mode = spec_rubric_mode(root);
        self.inspection_turn = inspection && (!self.spec_turn_armed || self.inspection_turn)
            && self.can_inspect(root, sid, mode);
        self.spec_turn_armed = mode != SpecMode::Off;
    }

    fn observe_tool(&mut self, tool: &str, input: &Value, sid: &str) {
        if !self.inspection_turn || matches!(tool, "read" | "grep" | "find" | "ls") {
            return;
        }
        if tool == "bash" && input["command"].as_str().is_some_and(crate::common::target::inspection_only) {
            return;
        }
        self.inspection_turn = false;
        write_session_state(sid, self);
    }
}

fn inline_budget(ev: &Value, ctx: &Value) -> Option<bool> {
    let sources = [ctx, ev];
    if let Some(limit) = sources.iter().find_map(|s| s["quota_budget"]["max_subagents_per_task"].as_u64()) {
        return Some(limit == 0);
    }
    sources.iter().find_map(|s| s["taskSize"].as_str()).map(|size| matches!(size, "S" | "XS"))
}

fn spawn_block(ev: &Value, ctx: &Value, inline_only: bool, context: &str) -> Option<Value> {
    if allow_nested_subagents(context) {
        return None;
    }
    if is_subagent(ctx) || is_nested_env(false) || env::var("DEEPMODEBOT_WORKER_ID").is_ok_and(|v| !v.is_empty()) {
        return Some(json!({"block": true, "reason": OMP_NESTED_REASON}));
    }
    inline_budget(ev, ctx).unwrap_or(inline_only).then(|| json!({
        "block": true, "reason": "The task budget calls for inline work. Use the available tools directly."
    }))
}

fn resolve_omp_session_id(ev: &Value, ctx: &Value, payload: &Value) -> String {
    let candidates = [
        ctx.get("sessionId").and_then(Value::as_str),
        ctx.get("session_id").and_then(Value::as_str),
        ctx.get("sessionManager")
            .and_then(|s| s.get("sessionId").or_else(|| s.get("session_id")))
            .and_then(Value::as_str),
        ev.get("sessionId").and_then(Value::as_str),
        ev.get("session_id").and_then(Value::as_str),
        payload.get("sessionId").and_then(Value::as_str),
        payload.get("session_id").and_then(Value::as_str),
    ];
    for cand in candidates.into_iter().flatten() {
        let clean = sanitize_id(cand);
        if !clean.is_empty() {
            return clean.chars().take(96).collect();
        }
    }
    let file_candidates = [
        ctx.get("sessionFile").and_then(Value::as_str),
        ctx.get("session_file").and_then(Value::as_str),
        ctx.get("sessionManager")
            .and_then(|s| s.get("sessionFile").or_else(|| s.get("session_file")))
            .and_then(Value::as_str),
        payload.get("sessionFile").and_then(Value::as_str),
    ];
    for cand in file_candidates.into_iter().flatten() {
        let trimmed = cand.trim();
        if !trimmed.is_empty() {
            let digest = sha256_hex(trimmed.as_bytes());
            return format!("omp-{}", &digest[..16]);
        }
    }
    if let Ok(env_sid) = env::var("OMP_SESSION_ID") {
        let clean = sanitize_id(&env_sid);
        if !clean.is_empty() {
            return clean.chars().take(96).collect();
        }
    }
    "omp-default".to_string()
}

fn allowed_roots_omp(roots: &[PathBuf]) -> Vec<PathBuf> {
    let mut allowed: Vec<PathBuf> = roots.to_vec();
    allowed.extend(extra_write_roots_for(roots));
    allowed.into_iter().map(|p| real_path(&p)).collect()
}

fn collect_raw_omp_targets(tool_name: &str, input: &Value) -> Vec<String> {
    let Some(obj) = input.as_object() else {
        return Vec::new();
    };
    let mut raw = Vec::new();
    if let Some(p) = obj.get("path").and_then(Value::as_str) {
        raw.push(p.to_string());
    }
    if let Some(arr) = obj.get("paths").and_then(Value::as_array) {
        raw.extend(arr.iter().filter_map(Value::as_str).map(String::from));
    }
    if let Some(edit_body) = obj.get("input").and_then(Value::as_str) {
        raw.extend(extract_omp_edit_targets(edit_body, tool_name == "edit"));
    }
    raw
}

fn omp_targets(tool_name: &str, input: &Value) -> (Vec<String>, usize) {
    let mut cleaned = Vec::new();
    for p in collect_raw_omp_targets(tool_name, input) {
        let stripped = strip_omp_target_wrappers(&p);
        if !stripped.is_empty() && !cleaned.contains(&stripped) {
            cleaned.push(stripped);
        }
    }
    let raw_count = cleaned.len();
    let files = cleaned
        .into_iter()
        .filter(|p| !is_session_url(p))
        .collect();
    (files, raw_count)
}

fn written_line_count(tool_name: &str, input: &Value) -> usize {
    match tool_name {
        "write" => {
            let text = input.get("content").and_then(Value::as_str).unwrap_or("");
            if text.is_empty() {
                0
            } else {
                text.split('\n').count()
            }
        }
        "edit" => {
            let body = input.get("input").and_then(Value::as_str).unwrap_or("");
            body.lines().filter(|ln| ln.starts_with('+')).count()
        }
        "ast_edit" => {
            let text = input.get("rewrite").and_then(Value::as_str).unwrap_or("");
            if text.is_empty() {
                0
            } else {
                text.split('\n').count()
            }
        }
        _ => 0,
    }
}

fn written_text_sample<'a>(tool_name: &str, input: &'a Value) -> &'a str {
    match tool_name {
        "write" => input.get("content").and_then(Value::as_str).unwrap_or(""),
        "edit" => input.get("input").and_then(Value::as_str).unwrap_or(""),
        "ast_edit" => input.get("rewrite").and_then(Value::as_str).unwrap_or(""),
        _ => "",
    }
}

fn any_target_is_worker_slice(files: &[String], cwd: &Path) -> bool {
    files.iter().filter(|t| !is_any_url(t)).any(|target| {
        let abs = absolute(target, cwd);
        let resolved = real_path(&abs);
        is_worker_slices_path(target)
            || is_worker_slices_path(&abs.to_string_lossy())
            || is_worker_slices_path(&resolved.to_string_lossy())
    })
}

fn omp_slice_write_block(root: &Path, cwd: &Path, files: &[String]) -> Option<Value> {
    let worker = env::var("DEEPMODEBOT_WORKER_ID").ok()?;
    if worker.is_empty() {
        return None;
    }
    if any_target_is_worker_slice(files, cwd) {
        return Some(json!({ "block": true, "reason": WORKER_SLICE_ANTI_TAMPER_REASON }));
    }
    let manifest = real_path(root)
        .join(".scratch")
        .join("slices")
        .join(format!("{worker}.json"));
    if !manifest.exists() {
        return slice_deny_reason(root, "").map(|err| json!({ "block": true, "reason": err }));
    }
    for target in files {
        if is_any_url(target) {
            return Some(json!({
                "block": true,
                "reason": format!("deepmodebot: {target} is outside the owned slice for {worker}"),
            }));
        }
        let abs = absolute(target, cwd);
        if let Some(reason) = slice_deny_reason(root, &abs.to_string_lossy()) {
            return Some(json!({ "block": true, "reason": reason }));
        }
    }
    None
}

fn handle_session_start(ev: &Value, ctx: &Value, payload: &Value) -> Value {
    let cwd = resolve_cwd(ctx, payload);
    let sid = resolve_omp_session_id(ev, ctx, payload);
    prune_old_files(&omp_guard_data_dir().join("sessions"), MARK_MAX_AGE_SECS);

    let mut out = Map::new();
    if let Some(raw_notice) = rules_watch_notice(&cwd, "omp") {
        if let Ok(parsed) = serde_json::from_str::<Value>(&raw_notice) {
            if let Some(msg) = parsed
                .get("message")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
            {
                out.insert("message".to_string(), json!(msg));
                out.insert(
                    "notify".to_string(),
                    json!({ "message": msg, "type": "warning" }),
                );
            }
            if let Some(st) = parsed
                .get("status")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
            {
                out.insert("status".to_string(), json!(st));
            }
        }
    }
    let roots = resolve_project_roots(&cwd);
    let root = &roots[0];
    if has_session_board(root, &sid) {
        let st = spec_hook_check(root, "stop", &sid, "", false, false, true);
        if !st.status.is_empty() {
            out.insert("specStatus".to_string(), json!(st.status));
        }
    }
    Value::Object(out)
}

fn handle_before_agent_start(ev: &Value, ctx: &Value, payload: &Value) -> Value {
    if ev.get("reason").and_then(Value::as_str) == Some("revive") || is_subagent(ctx) {
        return json!({});
    }
    let cwd = resolve_cwd(ctx, payload);
    let roots = resolve_project_roots(&cwd);
    let root = &roots[0];
    let sid = resolve_omp_session_id(ev, ctx, payload);
    prune_old_files(&omp_guard_data_dir().join("sessions"), MARK_MAX_AGE_SECS);
    let mut state = read_session_state(&sid, payload.get("state"));
    state.begin_turn(ev, ctx, root, &sid);
    if let Some(request) = &state.requested_push {
        write_session_state(&sid, &state);
        return json!({"message": {
            "customType": "deepmodebot-requested-push",
            "content": request.directive(&sid),
            "display": false
        }});
    }
    if !state.spec_turn_armed || state.inspection_turn {
        write_session_state(&sid, &state);
        return json!({});
    }

    if has_session_board(root, &sid) {
        let st = spec_hook_check(root, "stop", &sid, "", state.has_edited_repo, false, true);
        write_session_state(&sid, &state);
        if st.block {
            let mut out = Map::new();
            out.insert(
                "message".to_string(),
                json!({
                    "customType": "deepmodebot-spec-rubric",
                    "content": st.reason,
                    "display": false,
                }),
            );
            if !st.status.is_empty() {
                out.insert("specStatus".to_string(), json!(st.status));
            }
            return Value::Object(out);
        }
        if !st.status.is_empty() {
            return json!({ "specStatus": st.status });
        }
    }

    build_omp_start_messages(root, &sid, &mut state)
}

fn saved_board_message(root: &Path, sid: &str) -> Option<String> {
    if has_session_board(root, sid) {
        return None;
    }
    let (slug, title) = dmb_state::spec_rubric::saved_resume_hint(root)?;
    let session = if sid.is_empty() { String::new() } else { format!(" --session {sid}") };
    Some(format!(
        "Saved Spec-to-100 board `{slug}`: {title}\nProof freshness not checked.\n\
         To resume this board in this session: dmb resume --root . --slug {slug}{session}"
    ))
}

fn build_omp_start_messages(root: &Path, sid: &str, state: &mut OmpSessionState) -> Value {
    let mut parts: Vec<String> = Vec::new();
    if !state.resume_injected {
        if let Some(message) = saved_board_message(root, sid) {
            state.resume_injected = true;
            parts.push(message);
        }
    }
    if !state.spec_injected {
        state.spec_injected = true;
        parts.push(spec_rubric_directive(sid, HarnessKind::Omp));
    }
    write_session_state(sid, state);
    if parts.is_empty() {
        return json!({});
    }
    json!({
        "message": {
            "customType": "deepmodebot-spec-rubric",
            "content": parts.join("\n\n"),
            "display": false,
        }
    })
}

fn handle_before_subagent_spawn(ev: &Value, ctx: &Value, payload: &Value) -> Value {
    let sid = resolve_omp_session_id(ev, ctx, payload);
    let state = read_session_state(&sid, payload.get("state"));
    if let Some(block) = spawn_block(ev, ctx, state.inline_only, "") {
        return block;
    }
    let model_role = ev
        .get("modelRole")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty());
    let agent = ev.get("agent").and_then(Value::as_str).unwrap_or("");
    let patterns: Vec<String> = ev
        .get("patterns")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .filter_map(Value::as_str)
                .map(String::from)
                .collect()
        })
        .unwrap_or_default();
    if model_role.is_none()
        && is_overhead_agent(agent)
        && patterns.first().map(String::as_str) != Some("@smol")
    {
        let mut model = Vec::with_capacity(patterns.len() + 1);
        model.push("@smol".to_string());
        model.extend(patterns);
        return json!({
            "model": model,
            "note": "deepmodebot: pinned overhead specialist to @smol",
        });
    }
    json!({})
}

pub(crate) fn requested_git_push(payload: &Value, cwd: &Path, command: &str) -> bool {
    let Some(ctx) = payload.get("ompContext") else { return false };
    let Some(hash) = ctx["promptHash"].as_str() else { return false };
    if is_subagent(ctx) || ctx["toolName"] != "bash" {
        return false;
    }
    let sid = resolve_omp_session_id(ctx, ctx, payload);
    let state = read_session_state(&sid, None);
    state.requested_push.is_some_and(|request| {
        request.prompt_hash == hash && matches!(request.checkout(cwd, command), Some(Ok(_)))
    })
}

fn handle_shell_or_eval_tool(
    tool_name: &str,
    input: &Value,
    cwd: &Path,
    sid: &str,
    state: &mut OmpSessionState,
) -> Value {
    let raw_cmd = if tool_name == "bash" {
        input.get("command").and_then(Value::as_str).unwrap_or("")
    } else {
        input.get("code").and_then(Value::as_str).unwrap_or("")
    };
    let shell = (tool_name == "bash").then_some(raw_cmd);
    if let Some(reason) = crate::common::target::session_shell_deny_reason(cwd, &state.gates.roots, shell) {
        return json!({ "block": true, "reason": reason });
    }
    let normalized_cmd = if tool_name == "eval" {
        raw_cmd.replace(['`', '}', ']'], " ")
    } else {
        raw_cmd.to_string()
    };
    if let Some(hit) = find_shell_reward_hack(&normalized_cmd) {
        return json!({
            "block": true,
            "reason": format!(
                "deepmodebot anti-reward-hacking guard blocked \"{hit}\": {REWARD_HACK_SUFFIX_OMP}"
            ),
        });
    }
    let run_dir = input
        .get("cwd")
        .and_then(Value::as_str)
        .filter(|s| !s.trim().is_empty())
        .map(|c| absolute(c.trim(), cwd))
        .unwrap_or_else(|| cwd.to_path_buf());
    if let Some(holdout) = holdout_command_hit(&normalized_cmd, &run_dir, tool_name == "eval") {
        return json!({ "block": true, "reason": holdout_reason_quoted(&holdout) });
    }
    if let Some(reason) = worker_slice_shell_deny_reason(&normalized_cmd) {
        return json!({ "block": true, "reason": reason });
    }
    if is_ship_command(&normalized_cmd) {
        let ship_roots = resolve_project_roots(&run_dir);
        let ship_root = &ship_roots[0];
        let spec_mode = spec_rubric_mode(ship_root);
        let enforced = state.spec_turn_armed || spec_mode == SpecMode::Always;
        let requested = shell.and_then(|cmd| state.requested_push.as_ref()?.checkout(&run_dir, cmd));
        let denial = match requested {
            Some(Ok(root)) => RequestedPush::check(&root, sid, raw_cmd)
                .map(|reason| format!("Target {}: {reason}", root.display())),
            Some(Err(reason)) => Some(reason),
            None => state.gates.ship(ship_root, sid, enforced, state.has_edited_repo, &normalized_cmd),
        };
        if let Some(reason) = denial {
            return json!({ "block": true, "reason": reason });
        }
    }
    let rule_reason = if tool_name == "eval" {
        eval_rule_deny_reason(&run_dir, raw_cmd)
    } else {
        rule_deny_reason(&run_dir, &[], raw_cmd)
    };
    if let Some(reason) = rule_reason {
        return json!({ "block": true, "reason": reason });
    }
    record_omp_bash_thrash(tool_name, raw_cmd, sid, state)
}

fn record_omp_bash_thrash(
    tool_name: &str,
    raw_cmd: &str,
    sid: &str,
    state: &mut OmpSessionState,
) -> Value {
    if tool_name != "bash" {
        return json!({});
    }
    let thrash_note = record_thrash_signal(&mut state.thrash, ThrashSignal::Shell(raw_cmd));
    write_session_state(sid, state);
    match thrash_note {
        Some(msg) => json!({ "note": msg }),
        None => json!({}),
    }
}

fn handle_tool_call(ev: &Value, ctx: &Value, payload: &Value) -> Value {
    let cwd = resolve_cwd(ctx, payload);
    let sid = resolve_omp_session_id(ev, ctx, payload);
    let mut state = read_session_state(&sid, payload.get("state"));
    let empty_obj = json!({});
    let tool_name = ev
        .get("toolName")
        .or_else(|| ev.get("tool_name"))
        .and_then(Value::as_str)
        .unwrap_or("");
    let input = ev
        .get("input")
        .filter(|v| v.is_object())
        .unwrap_or(&empty_obj);
    state.observe_tool(tool_name, input, &sid);

    if tool_name == "task" {
        let context = input
            .get("context")
            .and_then(Value::as_str)
            .unwrap_or("");
        if let Some(block) = spawn_block(ev, ctx, state.inline_only, context) {
            return block;
        }
        if context.contains("worker.md") {
            return json!({});
        }
        let roots = resolve_project_roots(&cwd);
        let root = &roots[0];
        let next_context = format!(
            "Read skill://deepmodebot/worker.md before anything else.\nProject root: {} | Scratch & TMPDIR: {}\n{context}",
            root.display(),
            root.join(".scratch").join("tmp").display()
        );
        let mut next_input = input.as_object().cloned().unwrap_or_default();
        next_input.insert("context".to_string(), json!(next_context));
        return json!({ "input": Value::Object(next_input) });
    }

    if tool_name == "bash" || tool_name == "eval" {
        if is_subagent(ctx) {
            state.requested_push = None;
        }
        return handle_shell_or_eval_tool(tool_name, input, &cwd, &sid, &mut state);
    }

    if let Some(holdout_tool) = holdout_tool_hit(tool_name, input, &cwd) {
        return json!({
            "block": true,
            "reason": holdout_reason_quoted(&holdout_tool),
        });
    }

    if !WRITE_TOOLS.contains(&tool_name) {
        return json!({});
    }

    let roots = resolve_project_roots(&cwd);
    let root = &roots[0];
    let (files, raw_target_count) = omp_targets(tool_name, input);
    if tool_name == "edit"
        && input
            .get("input")
            .and_then(Value::as_str)
            .is_some_and(|s| !s.trim().is_empty())
        && raw_target_count == 0
    {
        return json!({
            "block": true,
            "reason": "deepmodebot: omp edit payload had non-empty input with no parseable [PATH#TAG] or MV targets; blocking fail-closed.",
        });
    }

    if let Some(slice_block) = omp_slice_write_block(root, &cwd, &files) {
        return slice_block;
    }

    let allowed = allowed_roots_omp(&roots);
    for target in &files {
        if !is_any_url(target)
            && path_inside_any(&real_path(&absolute(target, &cwd)), &allowed)
        {
            continue;
        }
        return json!({
            "block": true,
            "reason": containment_deny_reason(root, target),
        });
    }

    let lines = written_line_count(tool_name, input);
    let text_sample = written_text_sample(tool_name, input);
    for target in &files {
        if is_any_url(target) {
            continue;
        }
        let resolved = real_path(&absolute(target, &cwd));
        if let Some(reason) =
            ui_or_motion_contract_deny_reason(root, &resolved, target, lines, text_sample)
        {
            return json!({ "block": true, "reason": reason });
        }
        if let Some(py_reason) = rust_only_no_python_deny_reason(root, &resolved, target) {
            return json!({ "block": true, "reason": py_reason });
        }
        let scope_lines = if tool_name == "write" {
            dmb_state::scope_contract::estimate_changed_lines_for_write(&resolved, text_sample)
        } else {
            lines
        };
        if let Some(violation) =
            dmb_state::scope_contract::check_write_against_repo_scope(root, &resolved, scope_lines)
        {
            return json!({ "block": true, "reason": violation.reason });
        }
    }

    let non_url_files: Vec<String> = files
        .iter()
        .filter(|t| !is_any_url(t))
        .cloned()
        .collect();
    if let Some(rule_reason) = rule_deny_reason(&cwd, &non_url_files, "") {
        return json!({ "block": true, "reason": rule_reason });
    }

    for target in &files {
        if is_any_url(target) {
            continue;
        }
        let abs = absolute(target, &cwd);
        let resolved = real_path(&abs);
        if let Some(reason) = crate::common::target::verification_write_deny_reason(&resolved) {
            return json!({ "block": true, "reason": reason });
        }
        if is_spec_rubric_path(target)
            || is_spec_rubric_path(&abs.to_string_lossy())
            || is_spec_rubric_path(&resolved.to_string_lossy())
        {
            return json!({
                "block": true,
                "reason": SPEC_ANTI_TAMPER_REASON,
            });
        }
        if is_code_quality_path(target)
            || is_code_quality_path(&abs.to_string_lossy())
            || is_code_quality_path(&resolved.to_string_lossy())
        {
            return json!({
                "block": true,
                "reason": CODE_QUALITY_ANTI_TAMPER_REASON,
            });
        }
    }

    let spec_mode = spec_rubric_mode(root);
    let has_worker = env::var("DEEPMODEBOT_WORKER_ID")
        .map(|v| !v.is_empty())
        .unwrap_or(false);
    let enforced = !is_subagent(ctx)
        && !has_worker
        && spec_mode != SpecMode::Off
        && (state.spec_turn_armed || spec_mode == SpecMode::Always);
    finalize_omp_write_state(root, &cwd, &sid, &files, enforced, &mut state)
}

fn finalize_omp_write_state(
    root: &Path,
    cwd: &Path,
    sid: &str,
    files: &[String],
    enforced: bool,
    state: &mut OmpSessionState,
) -> Value {
    let mut state_dirty = false;
    for target in files.iter().filter(|t| !is_any_url(t)) {
        let abs = real_path(&absolute(target, cwd));
        let Some(target_root) = state.gates.capture(&abs, &[root.to_path_buf()]) else {
            return json!({ "block": true, "reason": containment_deny_reason(root, target) });
        };
        state_dirty = true;
        write_session_state(sid, state);
        if !is_non_scratch_repo_write(&target_root, &abs) {
            continue;
        }
        if enforced {
            let pre = spec_hook_check(&target_root, "pre-write", sid, &abs.to_string_lossy(), false, true, true);
            if pre.block {
                return json!({ "block": true, "reason": pre.reason });
            }
        }
        state.has_edited_repo = true;
    }
    let thrash_note = files
        .iter()
        .find(|t| !is_any_url(t))
        .and_then(|first_target| {
            let abs = absolute(first_target, cwd);
            state_dirty = true;
            record_thrash_signal(&mut state.thrash, ThrashSignal::Edit(&abs.to_string_lossy()))
        });
    if state_dirty {
        write_session_state(sid, state);
    }
    match thrash_note {
        Some(msg) => json!({ "note": msg }),
        None => json!({}),
    }
}

fn handle_session_stop(ev: &Value, ctx: &Value, payload: &Value) -> Value {
    if is_subagent(ctx) {
        return json!({});
    }
    let cwd = resolve_cwd(ctx, payload);
    let roots = resolve_project_roots(&cwd);
    let root = &roots[0];
    let sid = resolve_omp_session_id(ev, ctx, payload);
    let mut state = read_session_state(&sid, payload.get("state"));
    if state.inspection_turn && state.can_inspect(root, &sid, spec_rubric_mode(root)) {
        return json!({});
    }
    let active = state.spec_turn_armed || state.has_edited_repo;
    let verdict = state.gates.stop_recovering(root, &sid, state.spec_turn_armed, state.has_edited_repo, active);
    if !matches!(verdict, Some((_, false))) {
        state.requested_push = None;
    }
    write_session_state(&sid, &state);
    match verdict {
        Some((reason, pause)) => json!({ "decision": "block", "reason": reason, "pause": pause }),
        None => json!({}),
    }
}

pub fn handle_omp_event(event_kind: &str, payload: &Value) -> Value {
    if !payload.is_object() {
        return json!({});
    }
    let (ev, ctx) = split_event_and_ctx(payload);
    match event_kind {
        "session-start" | "session_start" => handle_session_start(ev, ctx, payload),
        "before-agent-start" | "before_agent_start" => handle_before_agent_start(ev, ctx, payload),
        "before-subagent-spawn" | "before_subagent_spawn" => handle_before_subagent_spawn(ev, ctx, payload),
        "tool-call" | "tool_call" => handle_tool_call(ev, ctx, payload),
        "session-stop" | "session_stop" => handle_session_stop(ev, ctx, payload),
        _ => json!({}),
    }
}

/// Parse raw omp hook JSON and produce the JSON verdict object.
pub fn handle_omp_json(event_kind: &str, raw_json: &str) -> Value {
    match serde_json::from_str::<Value>(raw_json) {
        Ok(payload) => handle_omp_event(event_kind, &payload),
        Err(_) => json!({}),
    }
}

/// CLI entrypoint for `dmb hook omp <session-start | before-agent-start | tool-call | session-stop | before-subagent-spawn>`.
pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(kind) = args.first().map(String::as_str) else {
        eprintln!(
            "usage: dmb hook omp <session-start|before-agent-start|before-subagent-spawn|tool-call|session-stop>"
        );
        return ExitCode::from(1);
    };
    let mut raw = String::new();
    let _ = io::stdin().read_to_string(&mut raw);
    let out = handle_omp_json(kind, &raw);
    println!("{out}");
    ExitCode::SUCCESS
}

#[cfg(test)]
mod scope_contract_tests {
    use super::*;
    use dmb_state::scope_contract::{save_scope_contract, AnchorPin, ScopeContract};

    #[test]
    fn scope_contract_blocks_anchor_and_allows_bounded_delta_in_omp_hook() {
        let uniq = format!(
            "{}-{}",
            std::process::id(),
            chrono::Utc::now().timestamp_nanos_opt().unwrap_or(0)
        );
        let dir = std::env::temp_dir().join(format!("dmb-omp-scope-hook-{uniq}"));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("src")).unwrap();
        assert!(std::process::Command::new("git")
            .arg("init")
            .current_dir(&dir)
            .status()
            .is_ok_and(|s| s.success()));
        let sid = format!("scope-test-{uniq}");
        fs::write(dir.join("src/anchor.rs"), "pub fn locked() {}\n").unwrap();
        fs::write(dir.join("src/delta.rs"), "pub fn ok() {}\n").unwrap();
        assert!(std::process::Command::new("git")
            .args(["config", "user.email", "test@local"])
            .current_dir(&dir)
            .status()
            .is_ok_and(|s| s.success()));
        assert!(std::process::Command::new("git")
            .args(["config", "user.name", "test"])
            .current_dir(&dir)
            .status()
            .is_ok_and(|s| s.success()));
        assert!(std::process::Command::new("git")
            .args(["add", "src/anchor.rs", "src/delta.rs"])
            .current_dir(&dir)
            .status()
            .is_ok_and(|s| s.success()));
        assert!(std::process::Command::new("git")
            .args(["commit", "-m", "init"])
            .current_dir(&dir)
            .status()
            .is_ok_and(|s| s.success()));

        let contract = ScopeContract {
            active: true,
            name: "hook-test".into(),
            delta_objective: "Only edit src/delta.rs".into(),
            anchors: vec![AnchorPin {
                path: "src/anchor.rs".into(),
                kind: "code".into(),
                reason: "Immutable anchor".into(),
                read_only: true,
            }],
            allow_paths: vec!["src/delta.rs".into()],
            forbid_paths: vec!["src/forbidden.rs".into()],
            max_files: 1,
            max_changed_lines: 50,
            locked_invariants: vec![],
            updated_at: "2026-12-21T00:00:00Z".into(),
        };
        save_scope_contract(&dir, &contract).unwrap();

        let blocked = handle_omp_event(
            "tool-call",
            &json!({
                "event": {
                    "toolName": "write",
                    "input": { "path": "src/anchor.rs", "content": "pub fn broken() {}\n" }
                },
                "ctx": { "cwd": dir.to_string_lossy(), "sessionId": sid }
            }),
        );
        assert_eq!(blocked["block"], json!(true));
        assert!(
            blocked["reason"]
                .as_str()
                .unwrap_or("")
                .contains("read-only anchor"),
            "unexpected reason: {blocked}"
        );

        let blocked_outside = handle_omp_event(
            "tool-call",
            &json!({
                "event": {
                    "toolName": "write",
                    "input": { "path": "src/other.rs", "content": "pub fn x() {}\n" }
                },
                "ctx": { "cwd": dir.to_string_lossy(), "sessionId": sid }
            }),
        );
        assert_eq!(blocked_outside["block"], json!(true));
        assert!(blocked_outside["reason"]
            .as_str()
            .unwrap_or("")
            .contains("allow_paths"));

        let allowed = handle_omp_event(
            "tool-call",
            &json!({
                "event": {
                    "toolName": "write",
                    "input": { "path": "src/delta.rs", "content": "pub fn ok2() {}\n" }
                },
                "ctx": { "cwd": dir.to_string_lossy(), "sessionId": sid }
            }),
        );
        assert_ne!(allowed["block"], json!(true), "delta write should be allowed: {allowed}");
        let _ = fs::remove_dir_all(&dir);
    }
}
