use crate::autostart;
use crate::config;
use crate::orchestrator::{RunInput, ThreadEvent};
use crate::store::{GateVerdictRecord, RunFilter, RunRecord, Store, ThreadRecord};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::HashSet;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::Duration;
use uuid::Uuid;

const MAX_PROMPT_BYTES: usize = 1024 * 1024;
const DEFAULT_FOLLOW_POLL_MS: u64 = 500;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct RouteContext {
    #[serde(default)]
    pub prompt_prefix: String,
    #[serde(default)]
    pub skills: Vec<String>,
    #[serde(default)]
    pub signals: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub compact_menu: Option<Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub workspace_intelligence: Option<Value>,
    #[serde(default)]
    pub reasoning_effort: String,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct RunCliOpts {
    pub harness: String,
    pub model: String,
    pub sandbox_tier: String,
    pub repo: String,
    pub thread: String,
    pub continue_latest: bool,
    pub route: bool,
    pub translate: Option<bool>,
    pub force_gates: bool,
    pub max_attempts: i32,
    pub extra_args: Vec<String>,
    pub prompt_file: String,
    pub stream: bool,
    pub as_json: bool,
    pub dry_run: bool,
    pub prompt: String,
}

impl Default for RunCliOpts {
    fn default() -> Self {
        Self {
            harness: "auto".to_string(),
            model: String::new(),
            sandbox_tier: String::new(),
            repo: String::new(),
            thread: String::new(),
            continue_latest: false,
            route: false,
            translate: None,
            force_gates: false,
            max_attempts: 0,
            extra_args: Vec::new(),
            prompt_file: String::new(),
            stream: true,
            as_json: false,
            dry_run: false,
            prompt: String::new(),
        }
    }
}

#[derive(Debug, PartialEq, Eq)]
pub enum ParseOutcome<T> {
    Help,
    Parsed(T),
    UsageError(String),
}

fn short_id(id: &str) -> String {
    id.chars().take(8).collect()
}

fn short_ts(ts: &str) -> String {
    ts.chars().take(19).collect()
}

fn truncate_chars(text: &str, max_chars: usize) -> String {
    let mut out = String::new();
    for (idx, ch) in text.chars().enumerate() {
        if idx >= max_chars {
            out.push_str("...");
            break;
        }
        out.push(ch);
    }
    out
}

fn normalize_repo_dir(raw: &str) -> PathBuf {
    if raw.trim().is_empty() {
        std::env::current_dir().unwrap_or_else(|_| PathBuf::from("."))
    } else {
        PathBuf::from(raw.trim())
    }
}

fn effective_sandbox_tier(requested: &str, configured: &str, repo_dir: &Path) -> (String, bool) {
    let req = requested.trim().to_ascii_lowercase();
    if !req.is_empty() {
        return (req, false);
    }
    let cfg = configured.trim().to_ascii_lowercase();
    let tier = if cfg.is_empty() {
        "worktree".to_string()
    } else {
        cfg
    };
    if tier == "worktree" {
        let root = dmb_core::paths::find_git_root(repo_dir);
        let outside = root.as_ref().is_none_or(|root| {
            std::env::var_os("GIT_CEILING_DIRECTORIES").is_some_and(|paths| {
                std::env::split_paths(&paths).filter(|p| p.is_absolute()).any(|p| {
                    let ceiling = dmb_core::paths::real_path(&p);
                    repo_dir != ceiling && repo_dir.starts_with(&ceiling) && ceiling.starts_with(root)
                })
            })
        });
        if outside { return ("none".to_string(), true); }
    }
    (tier, false)
}

fn take_opt_val(args: &[String], idx: &mut usize, name: &str) -> Result<String, String> {
    if let Some((_, val)) = args[*idx].split_once('=') {
        return Ok(val.to_string());
    }
    if *idx + 1 >= args.len() {
        return Err(format!("flag {name} requires a value"));
    }
    *idx += 1;
    Ok(args[*idx].clone())
}

fn read_prompt_source(prompt_file: &str) -> Result<String, String> {
    if prompt_file == "-" {
        let mut buf = Vec::new();
        let mut handle = std::io::stdin().take((MAX_PROMPT_BYTES + 1) as u64);
        handle
            .read_to_end(&mut buf)
            .map_err(|e| format!("read stdin prompt: {e}"))?;
        if buf.len() > MAX_PROMPT_BYTES {
            return Err(format!("stdin prompt exceeds {MAX_PROMPT_BYTES} byte limit"));
        }
        return String::from_utf8(buf).map_err(|e| format!("stdin prompt is not valid UTF-8: {e}"));
    }
    let bytes = config::read_file_capped(Path::new(prompt_file), MAX_PROMPT_BYTES)?;
    String::from_utf8(bytes).map_err(|e| format!("prompt file is not valid UTF-8: {e}"))
}

fn print_run_help() {
    println!(
        "Usage: deepmode [run] [options] [--] <prompt>\n\n\
         Run a guarded, durable Deepmode turn backed by dmb-studio + subscription harnesses.\n\n\
         Options:\n\
           --harness <id>        Harness: auto|agy|claude|codex|omp|direct (default: auto)\n\
           --model <id>          Optional model override\n\
           --sandbox <tier>      Sandbox: worktree|none|local|docker|ssh (default: config/worktree)\n\
           --repo <dir>          Repository root directory (default: current directory)\n\
           --thread <id|prefix>  Continue an existing durable thread by ID or unique prefix\n\
           --continue, -c        Continue the most recent thread for this repository\n\
           --route               Attach deterministic autoroute skill/signal context (0 LLM calls)\n\
           --force-gates         Force code verification gates even when git diff is clean\n\
           --max-attempts <N>    Max gate-retry attempts (1..=20)\n\
           --extra-arg <arg>     Extra argument forwarded to harness (repeatable)\n\
           --prompt-file <path>  Read prompt from file, or `-` for stdin\n\
           --stream / --no-stream Stream live tool/gate updates to stderr (default: on)\n\
           --json                Emit structured JSON summary to stdout\n\
           --dry-run             Resolve plan, harness, sandbox, and route without running\n\
           -h, --help            Show this help"
    );
}

fn apply_run_flag(
    opts: &mut RunCliOpts,
    args: &[String],
    idx: &mut usize,
) -> Result<bool, String> {
    let raw = args[*idx].as_str();
    let flag = raw.split_once('=').map_or(raw, |(k, _)| k);
    match flag {
        "--harness" | "-harness" => {
            opts.harness = take_opt_val(args, idx, "--harness")?.trim().to_ascii_lowercase();
        }
        "--model" | "-model" => opts.model = take_opt_val(args, idx, "--model")?,
        "--sandbox" | "-sandbox" => {
            opts.sandbox_tier = take_opt_val(args, idx, "--sandbox")?.trim().to_ascii_lowercase();
        }
        "--repo" | "-repo" | "--root" => opts.repo = take_opt_val(args, idx, "--repo")?,
        "--thread" => opts.thread = take_opt_val(args, idx, "--thread")?,
        "--continue" | "-c" => opts.continue_latest = true,
        "--route" => opts.route = true,
        "--no-route" => opts.route = false,
        "--force-gates" => opts.force_gates = true,
        "--max-attempts" => {
            let v = take_opt_val(args, idx, "--max-attempts")?;
            let n: i32 = v
                .parse()
                .map_err(|_| format!("invalid --max-attempts value \"{v}\" (expected 1..=20)"))?;
            if !(1..=20).contains(&n) {
                return Err(format!("--max-attempts must be between 1 and 20 (got {n})"));
            }
            opts.max_attempts = n;
        }
        "--extra-arg" => opts.extra_args.push(take_opt_val(args, idx, "--extra-arg")?),
        "--prompt-file" => opts.prompt_file = take_opt_val(args, idx, "--prompt-file")?,
        "--translate" => opts.translate = Some(true),
        "--no-translate" => opts.translate = Some(false),
        "--stream" => opts.stream = true,
        "--no-stream" => opts.stream = false,
        "--json" | "-json" => opts.as_json = true,
        "--dry-run" => opts.dry_run = true,
        _ => return Ok(false),
    }
    Ok(true)
}

pub fn parse_run_args(args: &[String]) -> ParseOutcome<RunCliOpts> {
    let mut opts = RunCliOpts::default();
    let mut positional: Vec<String> = Vec::new();
    let mut i = 0;
    let mut passthrough = false;
    while i < args.len() {
        let a = args[i].as_str();
        if !passthrough && a == "--" {
            passthrough = true;
            i += 1;
            continue;
        }
        if !passthrough && matches!(a, "-h" | "--help") {
            return ParseOutcome::Help;
        }
        if !passthrough && a.starts_with('-') {
            match apply_run_flag(&mut opts, args, &mut i) {
                Ok(true) => {}
                Ok(false) => return ParseOutcome::UsageError(format!("unknown flag \"{a}\"")),
                Err(e) => return ParseOutcome::UsageError(e),
            }
        } else {
            positional.push(args[i].clone());
        }
        i += 1;
    }

    if let Err(e) = validate_run_opts(&opts) {
        return ParseOutcome::UsageError(e);
    }

    let mut prompt = positional.join(" ").trim().to_string();
    if !opts.prompt_file.is_empty() {
        match read_prompt_source(&opts.prompt_file) {
            Ok(file_prompt) => {
                let fp = file_prompt.trim();
                prompt = if prompt.is_empty() {
                    fp.to_string()
                } else {
                    format!("{fp}\n\n{prompt}")
                };
            }
            Err(e) => return ParseOutcome::UsageError(e),
        }
    }
    if prompt.is_empty() {
        return ParseOutcome::UsageError("prompt is required (pass a prompt or --prompt-file)".to_string());
    }
    opts.prompt = prompt;
    ParseOutcome::Parsed(opts)
}

fn validate_run_opts(opts: &RunCliOpts) -> Result<(), String> {
    if opts.harness != "auto" && !config::SUPPORTED_HARNESSES.contains(&opts.harness.as_str()) {
        return Err(format!(
            "unsupported --harness \"{}\" (expected auto or one of: {})",
            opts.harness,
            config::SUPPORTED_HARNESSES.join(", ")
        ));
    }
    if !opts.sandbox_tier.is_empty()
        && !config::SUPPORTED_SANDBOX_TIERS.contains(&opts.sandbox_tier.as_str())
    {
        return Err(format!(
            "unsupported --sandbox \"{}\" (expected one of: {})",
            opts.sandbox_tier,
            config::SUPPORTED_SANDBOX_TIERS.join(", ")
        ));
    }
    if !opts.thread.is_empty() && opts.continue_latest {
        return Err("cannot combine --thread with --continue".to_string());
    }
    Ok(())
}

pub fn resolve_thread_by_prefix(store: &Store, query: &str) -> Result<ThreadRecord, String> {
    let q = query.trim();
    if q.is_empty() {
        return Err("thread ID or prefix is required".to_string());
    }
    if let Some(exact) = store.get_thread(q)? {
        return Ok(exact);
    }
    let all = store.list_threads(200)?;
    let matches: Vec<ThreadRecord> = all
        .into_iter()
        .filter(|t| t.thread_id.starts_with(q))
        .collect();
    match matches.len() {
        0 => Err(format!("thread \"{q}\" not found")),
        1 => Ok(matches.into_iter().next().expect("single match")),
        n => {
            let preview: Vec<String> = matches.iter().take(5).map(|t| t.thread_id.clone()).collect();
            Err(format!(
                "thread prefix \"{q}\" is ambiguous ({n} matches: {})",
                preview.join(", ")
            ))
        }
    }
}

pub fn latest_thread_for_repo(store: &Store, repo_dir: &Path) -> Result<Option<ThreadRecord>, String> {
    let target_key = dmb_core::paths::norm_compare_key(&dmb_core::paths::real_path(repo_dir));
    let threads = store.list_threads(200)?;
    let matched = threads.into_iter().find(|t| {
        if t.repo_root.trim().is_empty() {
            return false;
        }
        let k = dmb_core::paths::norm_compare_key(&dmb_core::paths::real_path(Path::new(&t.repo_root)));
        k == target_key
    });
    Ok(matched)
}

pub fn format_stream_event(ev: &ThreadEvent) -> Option<String> {
    match ev.event.as_str() {
        "metadata" => {
            let h = ev.data.get("harness").and_then(|v| v.as_str()).unwrap_or("");
            let m = ev.data.get("model").and_then(|v| v.as_str()).unwrap_or("");
            let model_note = if m.is_empty() { String::new() } else { format!(" model={m}") };
            Some(format!(
                "[deepmode] run={} thread={} harness={h}{model_note}",
                short_id(&ev.run_id),
                short_id(&ev.thread_id),
            ))
        }
        "updates" => format_update_payload(&ev.data),
        "gate" => Some(format_gate_payload(&ev.data)),
        "error" => {
            let err = ev.data.get("error").and_then(|v| v.as_str()).unwrap_or("unknown error");
            Some(format!("[error] {}", truncate_chars(err, 220)))
        }
        "end" => {
            let st = ev.data.get("status").and_then(|v| v.as_str()).unwrap_or("unknown");
            Some(format!(
                "[done] status={st} run={} thread={}",
                short_id(&ev.run_id),
                short_id(&ev.thread_id),
            ))
        }
        _ => None,
    }
}

fn format_update_payload(data: &Value) -> Option<String> {
    let kind = data.get("kind").and_then(|v| v.as_str()).unwrap_or("");
    match kind {
        "tool_call" => {
            let tool = data.get("tool_name").and_then(|v| v.as_str()).unwrap_or("tool");
            let detail = data
                .get("command")
                .and_then(|v| v.as_str())
                .filter(|s| !s.is_empty())
                .or_else(|| data.get("file_path").and_then(|v| v.as_str()).filter(|s| !s.is_empty()))
                .unwrap_or("");
            if detail.is_empty() {
                Some(format!("[tool] {tool}"))
            } else {
                Some(format!("[tool] {tool} {}", truncate_chars(detail, 120)))
            }
        }
        "status" => {
            let text = data.get("text").and_then(|v| v.as_str()).unwrap_or("").trim();
            if text.is_empty() {
                None
            } else {
                Some(format!("[status] {}", truncate_chars(text, 160)))
            }
        }
        _ => None,
    }
}

fn format_gate_payload(data: &Value) -> String {
    let action = data.get("action").and_then(|v| v.as_str()).unwrap_or("unknown");
    let results = data
        .get("results")
        .and_then(|v| v.as_array())
        .cloned()
        .unwrap_or_default();
    let passed = results
        .iter()
        .filter(|r| r.get("ok").and_then(|v| v.as_bool()).unwrap_or(false))
        .count();
    let failed: Vec<&str> = results
        .iter()
        .filter(|r| !r.get("ok").and_then(|v| v.as_bool()).unwrap_or(true))
        .filter_map(|r| r.get("name").and_then(|v| v.as_str()))
        .collect();
    if failed.is_empty() {
        format!("[gate] action={action} ({passed}/{} ok)", results.len())
    } else {
        format!(
            "[gate] action={action} ({passed}/{} ok, failed: {})",
            results.len(),
            failed.join(", ")
        )
    }
}

fn build_dry_run_payload(
    srv: &crate::api::Server,
    opts: &RunCliOpts,
    repo_dir: &Path,
    route: Option<&RouteContext>,
) -> Result<Value, String> {
    let cfg = srv.cfg.read().unwrap_or_else(|e| e.into_inner()).clone();
    let (sandbox_tier, fallback_non_git) =
        effective_sandbox_tier(&opts.sandbox_tier, &cfg.default_sandbox, repo_dir);
    let existing_thread = if !opts.thread.is_empty() {
        Some(resolve_thread_by_prefix(&srv.store, &opts.thread)?)
    } else if opts.continue_latest {
        latest_thread_for_repo(&srv.store, repo_dir)?
    } else {
        None
    };
    let selected_harness = srv.harness.select_harness(&opts.harness);
    let detected = srv.harness.detect_all();
    let installed: Vec<String> = detected
        .iter()
        .filter(|h| h.installed && h.allowed)
        .map(|h| h.id.clone())
        .collect();
    let max_attempts = if opts.max_attempts > 0 {
        opts.max_attempts
    } else {
        cfg.max_iterations
    };
    Ok(json!({
        "dry_run": true,
        "repo": dmb_core::paths::real_path(repo_dir).to_string_lossy(),
        "requested_harness": opts.harness,
        "selected_harness": selected_harness.as_ref().ok(),
        "harness_error": selected_harness.as_ref().err(),
        "installed_harnesses": installed,
        "model": opts.model,
        "sandbox_tier": sandbox_tier,
        "sandbox_fallback_non_git": fallback_non_git,
        "thread_mode": if existing_thread.is_some() { "resume" } else { "create" },
        "thread_id": existing_thread.as_ref().map(|t| t.thread_id.as_str()),
        "force_gates": opts.force_gates,
        "max_attempts": max_attempts,
        "stream": opts.stream && !opts.as_json,
        "prompt_chars": opts.prompt.chars().count(),
        "effective_extra_args": crate::harness::apply_reasoning_effort(
            selected_harness.as_deref().unwrap_or(""),
            &opts.extra_args,
            route.map(|r| r.reasoning_effort.as_str()).unwrap_or(""),
        ),
        "route": route,
    }))
}

fn emit_dry_run(plan: &Value, as_json: bool) -> ExitCode {
    if as_json {
        println!(
            "{}",
            serde_json::to_string_pretty(plan).unwrap_or_else(|_| "{}".to_string())
        );
        return ExitCode::SUCCESS;
    }
    println!("deepmode dry-run plan:");
    println!("  repo:         {}", plan["repo"].as_str().unwrap_or(""));
    let h_display = plan["selected_harness"]
        .as_str()
        .map(str::to_string)
        .unwrap_or_else(|| {
            format!(
                "none ({})",
                plan["harness_error"].as_str().unwrap_or("unavailable")
            )
        });
    println!(
        "  harness:      {} (requested: {})",
        h_display,
        plan["requested_harness"].as_str().unwrap_or("auto")
    );
    println!(
        "  sandbox:      {}{}",
        plan["sandbox_tier"].as_str().unwrap_or("worktree"),
        if plan["sandbox_fallback_non_git"].as_bool().unwrap_or(false) {
            " (non-git fallback)"
        } else {
            ""
        }
    );
    println!(
        "  thread:       {}{}",
        plan["thread_mode"].as_str().unwrap_or("create"),
        plan["thread_id"]
            .as_str()
            .map(|id| format!(" ({})", short_id(id)))
            .unwrap_or_default()
    );
    println!(
        "  max_attempts: {}  force_gates: {}",
        plan["max_attempts"].as_i64().unwrap_or(8),
        plan["force_gates"].as_bool().unwrap_or(false)
    );
    if let Some(r) = plan.get("route").filter(|v| !v.is_null()) {
        let skills = json_str_list(r.get("skills"));
        let signals = json_str_list(r.get("signals"));
        println!("  route:        skills=[{}] signals=[{}]", skills.join(", "), signals.join(", "));
        if let Some(intel) = r.get("workspace_intelligence").filter(|v| !v.is_null()) {
            println!("  pre-edit risk: {}/100; effort: {}", intel["risk_score"],
                r["reasoning_effort"].as_str().unwrap_or(""));
            print!("{}", intel["context"].as_str().unwrap_or(""));
        }
        println!("  harness args: {}", plan["effective_extra_args"]);
    }
    ExitCode::SUCCESS
}

fn json_str_list(val: Option<&Value>) -> Vec<String> {
    val.and_then(|v| v.as_array())
        .map(|arr| {
            arr.iter()
                .filter_map(|item| item.as_str().map(str::to_string))
                .collect()
        })
        .unwrap_or_default()
}

fn maybe_translate_cli_prompt(
    opts: &RunCliOpts,
    repo_dir: &Path,
    selected_harness: &str,
) -> Option<String> {
    if opts.translate == Some(false) {
        return None;
    }
    let force = opts.translate == Some(true);
    if !force && !dmb_orchestrate::translator::is_vague_prompt(&opts.prompt) {
        return None;
    }
    let effective_harness = if selected_harness.trim().is_empty() || selected_harness == "auto" {
        "omp"
    } else {
        selected_harness
    };
    let req = dmb_orchestrate::translator::TranslateRequest {
        prompt: opts.prompt.clone(),
        root: Some(repo_dir.to_path_buf()),
        harness: Some(effective_harness.to_string()),
        adapter: Some("harness".to_string()),
        persist_catalog: !opts.dry_run,
        ..Default::default()
    };
    dmb_orchestrate::translator::translate_prompt(&req)
        .ok()
        .map(|res| {
            format!(
                "[Deepmode Meta-Prompt Translator: auto-translated vague prompt -> {} ({} unique domain entries, harness={effective_harness})]\n{}",
                res.domain_catalog.primary_domain,
                res.domain_catalog.unique_terms,
                res.translated_prompt
            )
        })
}

pub fn attach_translated_route(
    opts: &RunCliOpts,
    repo_dir: &Path,
    selected_harness: &str,
    route: &mut Option<RouteContext>,
) {
    let Some(translated) = maybe_translate_cli_prompt(opts, repo_dir, selected_harness) else {
        return;
    };
    let ctx = route.get_or_insert_with(RouteContext::default);
    if ctx.prompt_prefix.trim().is_empty() {
        ctx.prompt_prefix = translated;
    } else {
        ctx.prompt_prefix = format!("{}\n\n{translated}", ctx.prompt_prefix);
    }
}

pub fn preview_cli_effective_prompt(
    args: &[String],
    repo_dir: &Path,
    selected_harness: &str,
    route_builder: Option<&dyn Fn(&str, &Path) -> RouteContext>,
) -> Result<String, String> {
    let opts = match parse_run_args(args) {
        ParseOutcome::Parsed(o) => o,
        ParseOutcome::Help => return Err("help".to_string()),
        ParseOutcome::UsageError(e) => return Err(e),
    };
    let mut route = if opts.route {
        route_builder.map(|f| f(&opts.prompt, repo_dir))
    } else {
        None
    };
    let effective = if opts.harness.trim().is_empty() || opts.harness == "auto" {
        selected_harness
    } else {
        opts.harness.as_str()
    };
    attach_translated_route(&opts, repo_dir, effective, &mut route);
    Ok(compose_prompt(&opts.prompt, route.as_ref()))
}

fn compose_prompt(prompt: &str, route: Option<&RouteContext>) -> String {
    let Some(r) = route else {
        return prompt.to_string();
    };
    if r.prompt_prefix.trim().is_empty() {
        return prompt.to_string();
    }
    format!("{}\n\n{}", r.prompt_prefix.trim(), prompt)
}

fn emit_run_result(
    thread: &ThreadRecord,
    run: &RunRecord,
    verdicts: &[GateVerdictRecord],
    route: Option<&RouteContext>,
    as_json: bool,
) -> ExitCode {
    let ok = run.status == "success";
    let answer = run
        .outputs
        .get("answer")
        .and_then(|v| v.as_str())
        .unwrap_or("");
    if as_json {
        let payload = json!({
            "ok": ok,
            "thread_id": thread.thread_id,
            "run_id": run.id,
            "status": run.status,
            "harness": run.harness,
            "provider": run.provider,
            "model": run.model,
            "worktree_path": thread.worktree_path,
            "total_tokens": run.total_tokens,
            "answer": answer,
            "error": run.error,
            "route": route,
            "gate_verdicts": verdicts,
        });
        println!(
            "{}",
            serde_json::to_string_pretty(&payload).unwrap_or_else(|_| "{}".to_string())
        );
    } else if ok {
        println!("{answer}");
    } else {
        if !answer.is_empty() && answer != run.error {
            println!("{answer}");
        }
        let err = if run.error.is_empty() {
            "run failed verification gates"
        } else {
            run.error.as_str()
        };
        eprintln!(
            "deepmode run failed (thread={}, run={}): {err}",
            short_id(&thread.thread_id),
            short_id(&run.id)
        );
    }
    if ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

pub fn run_with_route(
    args: &[String],
    route_builder: Option<&dyn Fn(&str, &Path) -> RouteContext>,
) -> ExitCode {
    let opts = match parse_run_args(args) {
        ParseOutcome::Help => {
            print_run_help();
            return ExitCode::SUCCESS;
        }
        ParseOutcome::UsageError(msg) => {
            eprintln!("deepmode run: {msg}");
            return ExitCode::from(2);
        }
        ParseOutcome::Parsed(o) => o,
    };

    let repo_dir = normalize_repo_dir(&opts.repo);
    let route = if opts.route {
        route_builder.map(|f| f(&opts.prompt, &repo_dir))
    } else {
        None
    };

    let rt = match tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
    {
        Ok(r) => r,
        Err(e) => {
            eprintln!("deepmode run: build runtime: {e}");
            return ExitCode::from(1);
        }
    };

    rt.block_on(async move { execute_cli_run(opts, repo_dir, route).await })
}

fn spawn_stderr_stream(
    srv: &crate::api::Server,
    thread_id: &str,
    route: Option<&RouteContext>,
    enabled: bool,
) -> Option<tokio::task::JoinHandle<()>> {
    if !enabled {
        return None;
    }
    if let Some(r) = route.filter(|r| !r.skills.is_empty() || !r.signals.is_empty()) {
        eprintln!(
            "[route] skills=[{}] signals=[{}]",
            r.skills.join(", "),
            r.signals.join(", ")
        );
    }
    let mut sub = srv.orchestrator.subscribe(thread_id);
    Some(tokio::spawn(async move {
        while let Some(ev) = sub.rx.recv().await {
            if let Some(line) = format_stream_event(&ev) {
                eprintln!("{line}");
            }
            if ev.event == "end" || ev.event == "error" {
                break;
            }
        }
    }))
}

async fn run_with_ctrl_c(
    srv: &crate::api::Server,
    thread_id: &str,
    input: RunInput,
) -> Result<RunRecord, String> {
    let run_id = input.run_id.clone();
    let orch = srv.orchestrator.clone();
    let run_fut = orch.execute_run(thread_id, input);
    tokio::pin!(run_fut);
    tokio::select! {
        res = &mut run_fut => res,
        _ = crate::shutdown_signal() => {
            let _ = srv.orchestrator.cancel_run(&run_id);
            eprintln!("[deepmode] interrupt received; cancelling run {}", short_id(&run_id));
            match tokio::time::timeout(Duration::from_secs(5), &mut run_fut).await {
                Ok(r) => r,
                Err(_) => Err("run cancelled by interrupt".to_string()),
            }
        }
    }
}

fn emit_run_error(
    thread_id: &str,
    run_id: &str,
    err: &str,
    route: Option<&RouteContext>,
    as_json: bool,
) -> ExitCode {
    if as_json {
        let payload = json!({
            "ok": false,
            "thread_id": thread_id,
            "run_id": run_id,
            "status": "error",
            "error": err,
            "route": route,
        });
        println!(
            "{}",
            serde_json::to_string_pretty(&payload).unwrap_or_else(|_| "{}".to_string())
        );
    } else {
        eprintln!("deepmode run: {err}");
    }
    ExitCode::from(1)
}

async fn execute_cli_run(
    opts: RunCliOpts,
    repo_dir: PathBuf,
    mut route: Option<RouteContext>,
) -> ExitCode {
    let repo_str = repo_dir.to_string_lossy().to_string();
    let srv = match crate::boot(&repo_str) {
        Ok(s) => s,
        Err(e) => {
            eprintln!("deepmode run: {e}");
            return ExitCode::from(1);
        }
    };
    let resolved_harness = srv
        .harness
        .select_harness(&opts.harness)
        .unwrap_or_else(|_| opts.harness.clone());
    attach_translated_route(&opts, &repo_dir, &resolved_harness, &mut route);
    if opts.dry_run {
        return match build_dry_run_payload(&srv, &opts, &repo_dir, route.as_ref()) {
            Ok(plan) => emit_dry_run(&plan, opts.as_json),
            Err(e) => {
                eprintln!("deepmode run: {e}");
                ExitCode::from(1)
            }
        };
    }
    if let Some(intel) = route.as_ref().and_then(|r| r.workspace_intelligence.as_ref()) {
        eprintln!("Pre-edit predicted risk: {}/100; reasoning effort: {}",
            intel["risk_score"], route.as_ref().map(|r| r.reasoning_effort.as_str()).unwrap_or(""));
        eprint!("{}", intel["context"].as_str().unwrap_or(""));
    }
    let thread = match resolve_or_create_thread(&srv, &opts, &repo_dir).await {
        Ok(t) => t,
        Err(e) => {
            eprintln!("deepmode run: {e}");
            return ExitCode::from(1);
        }
    };
    let run_id = Uuid::new_v4().to_string();
    let stream_handle =
        spawn_stderr_stream(&srv, &thread.thread_id, route.as_ref(), opts.stream && !opts.as_json);
    let input = RunInput {
        run_id: run_id.clone(),
        prompt: compose_prompt(&opts.prompt, route.as_ref()),
        harness: opts.harness.clone(),
        model: opts.model.clone(),
        sandbox_tier: opts.sandbox_tier.clone(),
        force_code_gates: opts.force_gates,
        extra_args: crate::harness::route_reasoning_args(
            &opts.extra_args,
            route.as_ref().map(|r| r.reasoning_effort.as_str()).unwrap_or(""),
        ),
        max_attempts: opts.max_attempts,
        timeout_seconds: 0,
        skip_checkpoint: false,
    };
    let run_res = run_with_ctrl_c(&srv, &thread.thread_id, input).await;
    if let Some(h) = stream_handle {
        let _ = tokio::time::timeout(Duration::from_millis(250), h).await;
    }
    match run_res {
        Ok(run) => {
            let verdicts: Vec<GateVerdictRecord> = srv
                .store
                .list_gate_verdicts(&thread.thread_id, 50)
                .unwrap_or_default()
                .into_iter()
                .filter(|v| v.run_id == run.id)
                .collect();
            let updated_thread = srv
                .store
                .get_thread(&thread.thread_id)
                .ok()
                .flatten()
                .unwrap_or(thread);
            emit_run_result(&updated_thread, &run, &verdicts, route.as_ref(), opts.as_json)
        }
        Err(e) => emit_run_error(&thread.thread_id, &run_id, &e, route.as_ref(), opts.as_json),
    }
}

async fn resolve_or_create_thread(
    srv: &crate::api::Server,
    opts: &RunCliOpts,
    repo_dir: &Path,
) -> Result<ThreadRecord, String> {
    if !opts.thread.is_empty() {
        return resolve_thread_by_prefix(&srv.store, &opts.thread);
    }
    if opts.continue_latest {
        return latest_thread_for_repo(&srv.store, repo_dir)?.ok_or_else(|| {
            format!(
                "no prior thread found for {}; omit --continue to create one",
                repo_dir.display()
            )
        });
    }
    let cfg_sandbox = srv
        .cfg
        .read()
        .unwrap_or_else(|e| e.into_inner())
        .default_sandbox
        .clone();
    let (tier, _) = effective_sandbox_tier(&opts.sandbox_tier, &cfg_sandbox, repo_dir);
    let repo_str = repo_dir.to_string_lossy().to_string();
    srv.orchestrator
        .create_thread(
            "deepmode-worker",
            &opts.harness,
            &opts.model,
            &repo_str,
            &tier,
            json!({"source": "deepmode-cli"}),
        )
        .await
}

pub fn cmd_run(args: &[String]) -> ExitCode {
    run_with_route(args, None)
}

#[derive(Debug, Default)]
struct StatusOpts {
    thread: String,
    repo: String,
    addr: String,
    limit: i32,
    as_json: bool,
}

fn parse_status_args(args: &[String]) -> ParseOutcome<StatusOpts> {
    let mut opts = StatusOpts {
        addr: "127.0.0.1:8765".to_string(),
        limit: 15,
        ..Default::default()
    };
    let mut i = 0;
    while i < args.len() {
        let raw = args[i].as_str();
        let flag = raw.split_once('=').map_or(raw, |(k, _)| k);
        match flag {
            "-h" | "--help" => return ParseOutcome::Help,
            "--thread" => match take_opt_val(args, &mut i, "--thread") {
                Ok(v) => opts.thread = v,
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--repo" | "--root" => match take_opt_val(args, &mut i, "--repo") {
                Ok(v) => opts.repo = v,
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--addr" | "-addr" => match take_opt_val(args, &mut i, "--addr") {
                Ok(v) => opts.addr = v,
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--limit" => match take_opt_val(args, &mut i, "--limit")
                .and_then(|v| v.parse::<i32>().map_err(|_| format!("invalid --limit \"{v}\"")))
            {
                Ok(n) if (1..=200).contains(&n) => opts.limit = n,
                Ok(n) => return ParseOutcome::UsageError(format!("--limit out of range: {n}")),
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--json" | "-json" => opts.as_json = true,
            other if other.starts_with('-') => {
                return ParseOutcome::UsageError(format!("unknown flag \"{other}\""));
            }
            other if opts.thread.is_empty() => opts.thread = other.to_string(),
            other => return ParseOutcome::UsageError(format!("unexpected argument \"{other}\"")),
        }
        i += 1;
    }
    ParseOutcome::Parsed(opts)
}

fn thread_snapshot(store: &Store, thread: &ThreadRecord) -> Value {
    let runs = store
        .list_runs(RunFilter {
            thread_id: thread.thread_id.clone(),
            root_only: true,
            limit: 10,
            ..Default::default()
        })
        .unwrap_or_default();
    let checkpoints = store.list_checkpoints(&thread.thread_id).unwrap_or_default();
    let verdicts = store.list_gate_verdicts(&thread.thread_id, 20).unwrap_or_default();
    json!({
        "thread": thread,
        "runs": runs,
        "checkpoint_count": checkpoints.len(),
        "latest_checkpoint": checkpoints.first(),
        "gate_verdicts": verdicts,
    })
}

fn print_thread_detail(snap: &Value) {
    let t = &snap["thread"];
    println!(
        "Thread {}  status={}  harness={}  model={}",
        t["thread_id"].as_str().unwrap_or(""),
        t["status"].as_str().unwrap_or(""),
        t["harness"].as_str().unwrap_or(""),
        t["model"].as_str().unwrap_or(""),
    );
    println!("  repo:        {}", t["repo_root"].as_str().unwrap_or(""));
    println!("  worktree:    {}", t["worktree_path"].as_str().unwrap_or(""));
    println!(
        "  checkpoints: {}",
        snap["checkpoint_count"].as_u64().unwrap_or(0)
    );
    if let Some(runs) = snap["runs"].as_array() {
        if !runs.is_empty() {
            println!("  recent runs:");
            for r in runs.iter().take(5) {
                println!(
                    "    {}  {:<8}  tokens={:<6}  {}",
                    short_id(r["id"].as_str().unwrap_or("")),
                    r["status"].as_str().unwrap_or(""),
                    r["total_tokens"].as_i64().unwrap_or(0),
                    short_ts(r["start_time"].as_str().unwrap_or("")),
                );
            }
        }
    }
    if let Some(vs) = snap["gate_verdicts"].as_array() {
        if !vs.is_empty() {
            println!("  latest gate verdicts:");
            for v in vs.iter().take(8) {
                let mark = if v["ok"].as_bool().unwrap_or(false) { "OK  " } else { "FAIL" };
                println!(
                    "    [{mark}] {} (attempt {}, exit {})",
                    v["gate_name"].as_str().unwrap_or(""),
                    v["attempt"].as_i64().unwrap_or(1),
                    v["exit_code"].as_i64().unwrap_or(0),
                );
            }
        }
    }
}

pub fn cmd_status(args: &[String]) -> ExitCode {
    let opts = match parse_status_args(args) {
        ParseOutcome::Help => {
            println!(
                "Usage: deepmode status [thread-id|prefix] [--repo DIR] [--limit N] [--addr HOST:PORT] [--json]"
            );
            return ExitCode::SUCCESS;
        }
        ParseOutcome::UsageError(e) => {
            eprintln!("deepmode status: {e}");
            return ExitCode::from(2);
        }
        ParseOutcome::Parsed(o) => o,
    };
    let srv = match crate::boot(&opts.repo) {
        Ok(s) => s,
        Err(e) => {
            eprintln!("deepmode status: {e}");
            return ExitCode::from(1);
        }
    };

    if !opts.thread.is_empty() {
        let thread = match resolve_thread_by_prefix(&srv.store, &opts.thread) {
            Ok(t) => t,
            Err(e) => {
                eprintln!("deepmode status: {e}");
                return ExitCode::from(1);
            }
        };
        let snap = thread_snapshot(&srv.store, &thread);
        if opts.as_json {
            println!(
                "{}",
                serde_json::to_string_pretty(&snap).unwrap_or_else(|_| "{}".to_string())
            );
        } else {
            print_thread_detail(&snap);
        }
        return ExitCode::SUCCESS;
    }

    let harnesses = srv.harness.detect_all();
    let studio = autostart::status(&opts.addr);
    let mut threads = srv.store.list_threads(opts.limit).unwrap_or_default();
    if !opts.repo.trim().is_empty() {
        let target_key =
            dmb_core::paths::norm_compare_key(&dmb_core::paths::real_path(Path::new(&opts.repo)));
        threads.retain(|t| {
            !t.repo_root.is_empty()
                && dmb_core::paths::norm_compare_key(&dmb_core::paths::real_path(Path::new(
                    &t.repo_root,
                ))) == target_key
        });
    }

    if opts.as_json {
        let payload = json!({
            "version": crate::VERSION,
            "studio": studio,
            "harnesses": harnesses,
            "threads": threads,
        });
        println!(
            "{}",
            serde_json::to_string_pretty(&payload).unwrap_or_else(|_| "{}".to_string())
        );
        return ExitCode::SUCCESS;
    }

    let installed: Vec<String> = harnesses
        .iter()
        .filter(|h| h.installed && h.allowed)
        .map(|h| h.id.clone())
        .collect();
    println!(
        "deepmode {}  studio={} ({})  harnesses=[{}]",
        crate::VERSION,
        if studio["running"].as_bool().unwrap_or(false) { "running" } else { "stopped" },
        studio["url"].as_str().unwrap_or(""),
        if installed.is_empty() { "none".to_string() } else { installed.join(", ") },
    );
    if threads.is_empty() {
        println!("No durable threads recorded yet.");
    } else {
        println!("Recent threads ({}):", threads.len());
        print_threads_table(&threads);
    }
    ExitCode::SUCCESS
}

fn print_threads_table(threads: &[ThreadRecord]) {
    for t in threads {
        let base = Path::new(&t.repo_root)
            .file_name()
            .map(|s| s.to_string_lossy().to_string())
            .unwrap_or_else(|| t.repo_root.clone());
        println!(
            "  {}  {:<8}  {:<8}  {}  {}",
            short_id(&t.thread_id),
            t.status,
            t.harness,
            short_ts(&t.updated_at),
            base
        );
    }
}

#[derive(Debug, Default)]
struct AttachOpts {
    thread: String,
    repo: String,
    follow: bool,
    interval_ms: u64,
    as_json: bool,
    prompt: String,
    route: bool,
    harness: String,
    model: String,
    force_gates: bool,
}

fn parse_attach_args(args: &[String]) -> ParseOutcome<AttachOpts> {
    let mut opts = AttachOpts {
        interval_ms: DEFAULT_FOLLOW_POLL_MS,
        harness: "auto".to_string(),
        ..Default::default()
    };
    let mut prompt_parts: Vec<String> = Vec::new();
    let mut i = 0;
    let mut after_sep = false;
    while i < args.len() {
        let raw = args[i].as_str();
        if !after_sep && raw == "--" {
            after_sep = true;
            i += 1;
            continue;
        }
        if after_sep {
            prompt_parts.push(args[i].clone());
            i += 1;
            continue;
        }
        let flag = raw.split_once('=').map_or(raw, |(k, _)| k);
        match flag {
            "-h" | "--help" => return ParseOutcome::Help,
            "--follow" | "-f" => opts.follow = true,
            "--latest" => opts.thread.clear(),
            "--json" | "-json" => opts.as_json = true,
            "--route" => opts.route = true,
            "--force-gates" => opts.force_gates = true,
            "--repo" | "--root" => match take_opt_val(args, &mut i, "--repo") {
                Ok(v) => opts.repo = v,
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--prompt" => match take_opt_val(args, &mut i, "--prompt") {
                Ok(v) => prompt_parts.push(v),
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--harness" => match take_opt_val(args, &mut i, "--harness") {
                Ok(v) => opts.harness = v.trim().to_ascii_lowercase(),
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--model" => match take_opt_val(args, &mut i, "--model") {
                Ok(v) => opts.model = v,
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--interval-ms" => match take_opt_val(args, &mut i, "--interval-ms")
                .and_then(|v| v.parse::<u64>().map_err(|_| format!("invalid --interval-ms \"{v}\"")))
            {
                Ok(ms) => opts.interval_ms = ms.clamp(100, 5000),
                Err(e) => return ParseOutcome::UsageError(e),
            },
            other if other.starts_with('-') => {
                return ParseOutcome::UsageError(format!("unknown flag \"{other}\""));
            }
            other if opts.thread.is_empty() => opts.thread = other.to_string(),
            other => prompt_parts.push(other.to_string()),
        }
        i += 1;
    }
    opts.prompt = prompt_parts.join(" ").trim().to_string();
    ParseOutcome::Parsed(opts)
}

pub fn cmd_attach(
    args: &[String],
    route_builder: Option<&dyn Fn(&str, &Path) -> RouteContext>,
) -> ExitCode {
    let opts = match parse_attach_args(args) {
        ParseOutcome::Help => {
            println!(
                "Usage: deepmode attach [thread-id|prefix] [--follow|-f] [--repo DIR] [--json] [--prompt TEXT | -- <follow-up>]"
            );
            return ExitCode::SUCCESS;
        }
        ParseOutcome::UsageError(e) => {
            eprintln!("deepmode attach: {e}");
            return ExitCode::from(2);
        }
        ParseOutcome::Parsed(o) => o,
    };

    let repo_dir = normalize_repo_dir(&opts.repo);
    let srv = match crate::boot(&opts.repo) {
        Ok(s) => s,
        Err(e) => {
            eprintln!("deepmode attach: {e}");
            return ExitCode::from(1);
        }
    };
    let thread = match resolve_attach_target(&srv.store, &opts.thread, &repo_dir) {
        Ok(t) => t,
        Err(e) => {
            eprintln!("deepmode attach: {e}");
            return ExitCode::from(1);
        }
    };

    if !opts.prompt.is_empty() {
        let mut forward = vec![
            "--thread".to_string(),
            thread.thread_id.clone(),
            "--harness".to_string(),
            opts.harness,
        ];
        if !opts.model.is_empty() {
            forward.push("--model".to_string());
            forward.push(opts.model);
        }
        if !opts.repo.is_empty() {
            forward.push("--repo".to_string());
            forward.push(opts.repo);
        }
        if opts.route {
            forward.push("--route".to_string());
        }
        if opts.force_gates {
            forward.push("--force-gates".to_string());
        }
        if opts.as_json {
            forward.push("--json".to_string());
        }
        forward.push("--".to_string());
        forward.push(opts.prompt);
        return run_with_route(&forward, route_builder);
    }

    if !opts.follow {
        let snap = thread_snapshot(&srv.store, &thread);
        if opts.as_json {
            println!(
                "{}",
                serde_json::to_string_pretty(&snap).unwrap_or_else(|_| "{}".to_string())
            );
        } else {
            print_thread_detail(&snap);
            print_messages_tail(&thread.values, 4);
        }
        return if thread.status == "error" {
            ExitCode::from(1)
        } else {
            ExitCode::SUCCESS
        };
    }

    follow_thread_until_idle(&srv.store, &thread.thread_id, opts.interval_ms, opts.as_json)
}

fn resolve_attach_target(
    store: &Store,
    query: &str,
    repo_dir: &Path,
) -> Result<ThreadRecord, String> {
    if !query.is_empty() {
        return resolve_thread_by_prefix(store, query);
    }
    if let Some(t) = latest_thread_for_repo(store, repo_dir)? {
        return Ok(t);
    }
    store
        .list_threads(1)?
        .into_iter()
        .next()
        .ok_or_else(|| "no threads found to attach".to_string())
}

fn print_messages_tail(values: &Value, max_msgs: usize) {
    let Some(msgs) = values.get("messages").and_then(|v| v.as_array()) else {
        return;
    };
    if msgs.is_empty() {
        return;
    }
    let start = msgs.len().saturating_sub(max_msgs);
    println!("  recent messages:");
    for m in &msgs[start..] {
        let role = m.get("role").and_then(|v| v.as_str()).unwrap_or("msg");
        let content = m.get("content").and_then(|v| v.as_str()).unwrap_or("");
        println!("    [{role}] {}", truncate_chars(content.trim(), 200));
    }
}

fn emit_follow_updates(
    store: &Store,
    thread: &ThreadRecord,
    last_status: &mut String,
    seen_verdicts: &mut HashSet<String>,
    as_json: bool,
) {
    if thread.status != *last_status && !as_json {
        eprintln!(
            "[attach] thread={} status={} harness={}",
            short_id(&thread.thread_id),
            thread.status,
            thread.harness
        );
        *last_status = thread.status.clone();
    }
    let verdicts = store.list_gate_verdicts(&thread.thread_id, 50).unwrap_or_default();
    for v in verdicts.iter().rev() {
        if seen_verdicts.insert(v.id.clone()) && !as_json {
            let mark = if v.ok { "OK" } else { "FAIL" };
            eprintln!("[gate] [{mark}] {} (attempt {})", v.gate_name, v.attempt);
        }
    }
}

fn finish_follow_thread(store: &Store, thread: &ThreadRecord, as_json: bool) -> ExitCode {
    let snap = thread_snapshot(store, thread);
    if as_json {
        println!(
            "{}",
            serde_json::to_string_pretty(&snap).unwrap_or_else(|_| "{}".to_string())
        );
    } else {
        print_thread_detail(&snap);
    }
    if thread.status == "error" {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    }
}

fn follow_thread_until_idle(
    store: &Store,
    thread_id: &str,
    interval_ms: u64,
    as_json: bool,
) -> ExitCode {
    let mut seen_verdicts: HashSet<String> = HashSet::new();
    let mut last_status = String::new();
    let rt = match tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
    {
        Ok(r) => r,
        Err(e) => {
            eprintln!("deepmode attach: build runtime: {e}");
            return ExitCode::from(1);
        }
    };
    rt.block_on(async move {
        loop {
            let Some(t) = store.get_thread(thread_id).ok().flatten() else {
                eprintln!("deepmode attach: thread {} no longer exists", short_id(thread_id));
                return ExitCode::from(1);
            };
            emit_follow_updates(store, &t, &mut last_status, &mut seen_verdicts, as_json);
            if t.status != "busy" {
                return finish_follow_thread(store, &t, as_json);
            }
            tokio::select! {
                _ = tokio::time::sleep(Duration::from_millis(interval_ms)) => {}
                _ = crate::shutdown_signal() => {
                    if !as_json {
                        eprintln!("[attach] detached from thread {}", short_id(thread_id));
                    }
                    return ExitCode::SUCCESS;
                }
            }
        }
    })
}

#[derive(Debug)]
struct ThreadsOpts {
    sub: String,
    repo: String,
    limit: i32,
    target: String,
    as_json: bool,
}

fn parse_threads_args(args: &[String]) -> ParseOutcome<ThreadsOpts> {
    if args
        .first()
        .is_some_and(|a| matches!(a.as_str(), "-h" | "--help" | "help"))
    {
        return ParseOutcome::Help;
    }
    let (sub, rest) = match args.first().map(String::as_str) {
        Some(s @ ("list" | "show" | "delete")) => (s.to_string(), &args[1..]),
        _ => ("list".to_string(), args),
    };
    let mut opts = ThreadsOpts {
        sub,
        repo: String::new(),
        limit: 50,
        target: String::new(),
        as_json: false,
    };
    let mut i = 0;
    while i < rest.len() {
        let raw = rest[i].as_str();
        let flag = raw.split_once('=').map_or(raw, |(k, _)| k);
        match flag {
            "-h" | "--help" => return ParseOutcome::Help,
            "--json" | "-json" => opts.as_json = true,
            "--repo" | "--root" => match take_opt_val(rest, &mut i, "--repo") {
                Ok(v) => opts.repo = v,
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--limit" => match take_opt_val(rest, &mut i, "--limit")
                .and_then(|v| v.parse::<i32>().map_err(|_| format!("invalid --limit \"{v}\"")))
            {
                Ok(n) if (1..=200).contains(&n) => opts.limit = n,
                Ok(n) => return ParseOutcome::UsageError(format!("--limit out of range: {n}")),
                Err(e) => return ParseOutcome::UsageError(e),
            },
            other if other.starts_with('-') => {
                return ParseOutcome::UsageError(format!("unknown flag \"{other}\""));
            }
            other if opts.target.is_empty() => opts.target = other.to_string(),
            other => return ParseOutcome::UsageError(format!("unexpected argument \"{other}\"")),
        }
        i += 1;
    }
    ParseOutcome::Parsed(opts)
}

fn exec_threads_list(srv: &crate::api::Server, opts: &ThreadsOpts) -> ExitCode {
    let mut list = match srv.store.list_threads(opts.limit) {
        Ok(l) => l,
        Err(e) => {
            eprintln!("deepmode threads: {e}");
            return ExitCode::from(1);
        }
    };
    if !opts.repo.trim().is_empty() {
        let target_key = dmb_core::paths::norm_compare_key(&dmb_core::paths::real_path(Path::new(
            &opts.repo,
        )));
        list.retain(|t| {
            !t.repo_root.is_empty()
                && dmb_core::paths::norm_compare_key(&dmb_core::paths::real_path(Path::new(
                    &t.repo_root,
                ))) == target_key
        });
    }
    if opts.as_json {
        println!(
            "{}",
            serde_json::to_string_pretty(&list).unwrap_or_else(|_| "[]".to_string())
        );
    } else {
        print_threads_table(&list);
    }
    ExitCode::SUCCESS
}

fn exec_threads_delete(srv: &crate::api::Server, opts: &ThreadsOpts) -> ExitCode {
    let t = match resolve_thread_by_prefix(&srv.store, &opts.target) {
        Ok(t) => t,
        Err(e) => {
            eprintln!("deepmode threads delete: {e}");
            return ExitCode::from(1);
        }
    };
    let rt = match tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
    {
        Ok(r) => r,
        Err(e) => {
            eprintln!("deepmode threads delete: build runtime: {e}");
            return ExitCode::from(1);
        }
    };
    match rt.block_on(srv.orchestrator.delete_thread(&t.thread_id)) {
        Ok(()) => {
            if opts.as_json {
                println!("{}", json!({"deleted": true, "thread_id": t.thread_id}));
            } else {
                println!("Deleted thread {}", t.thread_id);
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("deepmode threads delete: {e}");
            ExitCode::from(1)
        }
    }
}

pub fn cmd_threads(args: &[String]) -> ExitCode {
    let opts = match parse_threads_args(args) {
        ParseOutcome::Help => {
            println!(
                "Usage: deepmode threads [list|show <id>|delete <id>] [--repo DIR] [--limit N] [--json]"
            );
            return ExitCode::SUCCESS;
        }
        ParseOutcome::UsageError(e) => {
            eprintln!("deepmode threads: {e}");
            return ExitCode::from(2);
        }
        ParseOutcome::Parsed(o) => o,
    };
    let srv = match crate::boot(&opts.repo) {
        Ok(s) => s,
        Err(e) => {
            eprintln!("deepmode threads: {e}");
            return ExitCode::from(1);
        }
    };
    match opts.sub.as_str() {
        "list" => exec_threads_list(&srv, &opts),
        "show" => match resolve_thread_by_prefix(&srv.store, &opts.target) {
            Ok(t) => {
                let snap = thread_snapshot(&srv.store, &t);
                if opts.as_json {
                    println!(
                        "{}",
                        serde_json::to_string_pretty(&snap).unwrap_or_else(|_| "{}".to_string())
                    );
                } else {
                    print_thread_detail(&snap);
                }
                ExitCode::SUCCESS
            }
            Err(e) => {
                eprintln!("deepmode threads show: {e}");
                ExitCode::from(1)
            }
        },
        "delete" => exec_threads_delete(&srv, &opts),
        _ => ExitCode::from(2),
    }
}

#[derive(Debug)]
struct CancelOpts {
    target: String,
    addr: String,
    force_local: bool,
    as_json: bool,
}

fn parse_cancel_args(args: &[String]) -> ParseOutcome<CancelOpts> {
    if args
        .first()
        .is_some_and(|a| matches!(a.as_str(), "-h" | "--help" | "help"))
    {
        return ParseOutcome::Help;
    }
    let mut opts = CancelOpts {
        target: String::new(),
        addr: "127.0.0.1:8765".to_string(),
        force_local: false,
        as_json: false,
    };
    let mut i = 0;
    while i < args.len() {
        let raw = args[i].as_str();
        let flag = raw.split_once('=').map_or(raw, |(k, _)| k);
        match flag {
            "-h" | "--help" => return ParseOutcome::Help,
            "--addr" | "-addr" => match take_opt_val(args, &mut i, "--addr") {
                Ok(v) => opts.addr = v,
                Err(e) => return ParseOutcome::UsageError(e),
            },
            "--force-local" => opts.force_local = true,
            "--json" | "-json" => opts.as_json = true,
            other if other.starts_with('-') => {
                return ParseOutcome::UsageError(format!("unknown flag \"{other}\""));
            }
            other if opts.target.is_empty() => opts.target = other.to_string(),
            other => return ParseOutcome::UsageError(format!("unexpected argument \"{other}\"")),
        }
        i += 1;
    }
    if opts.target.is_empty() {
        return ParseOutcome::UsageError("thread ID or prefix is required".to_string());
    }
    if let Err(e) = autostart::validate_bind_addr(&opts.addr) {
        return ParseOutcome::UsageError(format!("invalid --addr: {e}"));
    }
    ParseOutcome::Parsed(opts)
}

fn mark_stale_cancelled_local(
    store: &Store,
    thread: &mut ThreadRecord,
    running_runs: Vec<RunRecord>,
) -> bool {
    let mut updated = false;
    for mut r in running_runs {
        r.status = "error".to_string();
        r.error = "cancelled locally via deepmode cancel --force-local".to_string();
        r.end_time = crate::store::now_iso();
        let _ = store.upsert_run(&mut r);
        updated = true;
    }
    if thread.status == "busy" {
        thread.status = "idle".to_string();
        let _ = store.update_thread(thread);
        updated = true;
    }
    updated
}

fn emit_cancel_outcome(
    opts: &CancelOpts,
    thread: &ThreadRecord,
    remote_cancelled: bool,
    local_updated: bool,
) -> ExitCode {
    let ok = remote_cancelled || local_updated || thread.status != "busy";
    if opts.as_json {
        println!(
            "{}",
            json!({
                "ok": ok,
                "thread_id": thread.thread_id,
                "remote_cancelled": remote_cancelled,
                "local_updated": local_updated,
                "status": thread.status,
            })
        );
    } else if remote_cancelled {
        println!(
            "Cancelled active run(s) on thread {} via Studio daemon.",
            thread.thread_id
        );
    } else if local_updated {
        println!("Marked stale thread {} cancelled locally.", thread.thread_id);
    } else if thread.status != "busy" {
        println!("Thread {} is already {}.", thread.thread_id, thread.status);
    } else {
        eprintln!(
            "Thread {} is busy and Studio daemon at http://{} did not cancel it. Re-run with --force-local if the worker exited uncleanly.",
            thread.thread_id, opts.addr
        );
    }
    if ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

pub fn cmd_cancel(args: &[String]) -> ExitCode {
    let opts = match parse_cancel_args(args) {
        ParseOutcome::Help => {
            println!(
                "Usage: deepmode cancel <thread-id|prefix> [--addr HOST:PORT] [--force-local] [--json]"
            );
            return ExitCode::SUCCESS;
        }
        ParseOutcome::UsageError(e) => {
            eprintln!("deepmode cancel: {e}");
            return ExitCode::from(2);
        }
        ParseOutcome::Parsed(o) => o,
    };
    let srv = match crate::boot("") {
        Ok(s) => s,
        Err(e) => {
            eprintln!("deepmode cancel: {e}");
            return ExitCode::from(1);
        }
    };
    let mut thread = match resolve_thread_by_prefix(&srv.store, &opts.target) {
        Ok(t) => t,
        Err(e) => {
            eprintln!("deepmode cancel: {e}");
            return ExitCode::from(1);
        }
    };
    let running_runs = srv
        .store
        .list_runs(RunFilter {
            thread_id: thread.thread_id.clone(),
            status: "running".to_string(),
            root_only: true,
            limit: 10,
            ..Default::default()
        })
        .unwrap_or_default();
    let remote_cancelled = cancel_via_studio_http(&opts.addr, &thread.thread_id, &running_runs);
    let local_updated = if opts.force_local && !remote_cancelled {
        mark_stale_cancelled_local(&srv.store, &mut thread, running_runs)
    } else {
        false
    };
    emit_cancel_outcome(&opts, &thread, remote_cancelled, local_updated)
}

fn cancel_via_studio_http(addr: &str, thread_id: &str, running_runs: &[RunRecord]) -> bool {
    let Some(first_run) = running_runs.first() else {
        return false;
    };
    let rt = match tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
    {
        Ok(r) => r,
        Err(_) => return false,
    };
    let url = format!(
        "http://{addr}/threads/{}/runs/{}/cancel",
        thread_id, first_run.id
    );
    let token = std::env::var("DMB_STUDIO_TOKEN").unwrap_or_default();
    rt.block_on(async move {
        let Ok(client) = reqwest::Client::builder()
            .no_proxy()
            .timeout(Duration::from_secs(3))
            .build()
        else {
            return false;
        };
        let mut req = client.post(url);
        if !token.trim().is_empty() {
            req = req.header("Authorization", format!("Bearer {}", token.trim()));
        }
        matches!(req.send().await, Ok(resp) if resp.status().is_success())
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::store::Store;

    fn sv(items: &[&str]) -> Vec<String> {
        items.iter().map(|s| s.to_string()).collect()
    }

    #[test]
    fn parse_run_args_handles_help_flags_validation_and_passthrough() {
        assert_eq!(parse_run_args(&sv(&["--help"])), ParseOutcome::Help);
        assert_eq!(parse_run_args(&sv(&["-h"])), ParseOutcome::Help);

        assert!(matches!(
            parse_run_args(&sv(&["--unknown", "hi"])),
            ParseOutcome::UsageError(ref e) if e.contains("unknown flag")
        ));
        assert!(matches!(
            parse_run_args(&sv(&["--harness", "bogus", "hi"])),
            ParseOutcome::UsageError(ref e) if e.contains("unsupported --harness")
        ));
        assert!(matches!(
            parse_run_args(&sv(&["--sandbox", "vm", "hi"])),
            ParseOutcome::UsageError(ref e) if e.contains("unsupported --sandbox")
        ));
        assert!(matches!(
            parse_run_args(&sv(&["--thread", "abc", "--continue", "hi"])),
            ParseOutcome::UsageError(ref e) if e.contains("cannot combine")
        ));
        assert!(matches!(
            parse_run_args(&sv(&["--max-attempts", "0", "hi"])),
            ParseOutcome::UsageError(ref e) if e.contains("between 1 and 20")
        ));
        assert!(matches!(
            parse_run_args(&sv(&["--dry-run"])),
            ParseOutcome::UsageError(ref e) if e.contains("prompt is required")
        ));

        match parse_run_args(&sv(&[
            "--harness=agy",
            "--sandbox",
            "worktree",
            "--route",
            "--force-gates",
            "--max-attempts",
            "3",
            "--extra-arg",
            "--fast",
            "--no-stream",
            "--json",
            "--dry-run",
            "--",
            "--not-a-flag",
            "fix auth",
        ])) {
            ParseOutcome::Parsed(o) => {
                assert_eq!(o.harness, "agy");
                assert_eq!(o.sandbox_tier, "worktree");
                assert!(o.route);
                assert!(o.force_gates);
                assert_eq!(o.max_attempts, 3);
                assert_eq!(o.extra_args, vec!["--fast"]);
                assert!(!o.stream);
                assert!(o.as_json);
                assert!(o.dry_run);
                assert_eq!(o.prompt, "--not-a-flag fix auth");
            }
            other => panic!("expected Parsed, got {other:?}"),
        }
    }

    #[test]
    fn resolve_thread_by_prefix_handles_exact_unique_missing_and_ambiguous() {
        let store = Store::open(":memory:").unwrap();
        let mut t1 = ThreadRecord {
            thread_id: "abcd1111-0000-0000-0000-000000000001".to_string(),
            status: "idle".to_string(),
            harness: "agy".to_string(),
            repo_root: "/tmp/repo-a".to_string(),
            ..Default::default()
        };
        let mut t2 = ThreadRecord {
            thread_id: "abcd2222-0000-0000-0000-000000000002".to_string(),
            status: "idle".to_string(),
            harness: "claude".to_string(),
            repo_root: "/tmp/repo-b".to_string(),
            ..Default::default()
        };
        store.create_thread(&mut t1).unwrap();
        store.create_thread(&mut t2).unwrap();

        assert_eq!(
            resolve_thread_by_prefix(&store, &t1.thread_id)
                .unwrap()
                .thread_id,
            t1.thread_id
        );
        assert_eq!(
            resolve_thread_by_prefix(&store, "abcd1").unwrap().thread_id,
            t1.thread_id
        );
        assert!(resolve_thread_by_prefix(&store, "abcd")
            .unwrap_err()
            .contains("ambiguous"));
        assert!(resolve_thread_by_prefix(&store, "zzzz")
            .unwrap_err()
            .contains("not found"));
    }

    #[test]
    fn format_stream_event_renders_metadata_tools_gates_and_errors() {
        let meta = ThreadEvent {
            event: "metadata".into(),
            thread_id: "12345678-aaaa".into(),
            run_id: "99998888-bbbb".into(),
            data: json!({"harness": "agy", "model": "gemini-3"}),
            timestamp: String::new(),
        };
        assert_eq!(
            format_stream_event(&meta).as_deref(),
            Some("[deepmode] run=99998888 thread=12345678 harness=agy model=gemini-3")
        );

        let tool = ThreadEvent {
            event: "updates".into(),
            thread_id: "12345678".into(),
            run_id: "99998888".into(),
            data: json!({"kind": "tool_call", "tool_name": "bash", "command": "cargo test"}),
            timestamp: String::new(),
        };
        assert_eq!(
            format_stream_event(&tool).as_deref(),
            Some("[tool] bash cargo test")
        );

        let gate = ThreadEvent {
            event: "gate".into(),
            thread_id: "12345678".into(),
            run_id: "99998888".into(),
            data: json!({
                "action": "retry",
                "results": [
                    {"name": "slop", "ok": true},
                    {"name": "spec", "ok": false}
                ]
            }),
            timestamp: String::new(),
        };
        assert_eq!(
            format_stream_event(&gate).as_deref(),
            Some("[gate] action=retry (1/2 ok, failed: spec)")
        );
    }

    #[test]
    fn effective_sandbox_falls_back_to_none_outside_git_repo() {
        let non_git = std::env::temp_dir().join(format!("dmb-nongit-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&non_git);
        std::fs::create_dir_all(&non_git).unwrap();
        let (tier, fell_back) = effective_sandbox_tier("", "worktree", &non_git);
        assert_eq!(tier, "none");
        assert!(fell_back);
        let (explicit, fb2) = effective_sandbox_tier("worktree", "worktree", &non_git);
        assert_eq!(explicit, "worktree");
        assert!(!fb2);
        let _ = std::fs::remove_dir_all(&non_git);
    }

    #[test]
    fn parse_run_args_reads_prompt_file_and_compose_prompt_prefixes_route() {
        let tmp = std::env::temp_dir().join(format!("dmb-promptfile-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&tmp);
        std::fs::create_dir_all(&tmp).unwrap();
        let p = tmp.join("prompt.txt");
        std::fs::write(&p, "Audit auth flow for SSRF").unwrap();
        let parsed = parse_run_args(&sv(&[
            "--prompt-file",
            &p.to_string_lossy(),
            "--dry-run",
        ]));
        match parsed {
            ParseOutcome::Parsed(o) => {
                assert_eq!(o.prompt, "Audit auth flow for SSRF");
                let rc = RouteContext {
                    prompt_prefix: "[Deepmode Route] skills: secrets-and-auth".into(),
                    skills: vec!["secrets-and-auth".into()],
                    signals: vec!["security".into()],
                    compact_menu: None,
                    ..Default::default()
                };
                let full = compose_prompt(&o.prompt, Some(&rc));
                assert!(full.starts_with("[Deepmode Route]"));
                assert!(full.ends_with("Audit auth flow for SSRF"));
            }
            other => panic!("expected Parsed, got {other:?}"),
        }
        let _ = std::fs::remove_dir_all(&tmp);
    }

    #[test]
    fn parse_lifecycle_flags_local_cancel_and_follow_polling() {
        assert!(matches!(parse_status_args(&sv(&["--help"])), ParseOutcome::Help));
        assert!(matches!(
            parse_status_args(&sv(&["--limit", "0"])),
            ParseOutcome::UsageError(_)
        ));
        assert!(matches!(
            parse_attach_args(&sv(&["abc123", "-f", "--interval-ms", "100"])),
            ParseOutcome::Parsed(ref o) if o.thread == "abc123" && o.follow && o.interval_ms == 100
        ));
        assert!(matches!(
            parse_threads_args(&sv(&["delete", "abc123", "--json"])),
            ParseOutcome::Parsed(ref o) if o.sub == "delete" && o.target == "abc123" && o.as_json
        ));
        assert!(matches!(
            parse_cancel_args(&sv(&["abc123", "--addr", "bad host"])),
            ParseOutcome::UsageError(_)
        ));
        assert!(matches!(
            parse_cancel_args(&sv(&["abc123", "--force-local", "--json"])),
            ParseOutcome::Parsed(ref o) if o.target == "abc123" && o.force_local && o.as_json
        ));

        let tmp_db = std::env::temp_dir().join(format!(
            "dmb-cli-follow-{}.db",
            Uuid::new_v4()
        ));
        let db_str = tmp_db.to_string_lossy().to_string();
        let store = Store::open(&db_str).unwrap();
        let mut t = ThreadRecord {
            thread_id: "feed1234-0000-0000-0000-000000000001".to_string(),
            status: "busy".to_string(),
            harness: "agy".to_string(),
            repo_root: "/tmp/repo".to_string(),
            ..Default::default()
        };
        store.create_thread(&mut t).unwrap();
        let mut run = RunRecord {
            id: "run-stale-1".to_string(),
            thread_id: t.thread_id.clone(),
            name: "stale".to_string(),
            run_type: "chain".to_string(),
            status: "running".to_string(),
            start_time: crate::store::now_iso(),
            ..Default::default()
        };
        store.upsert_run(&mut run).unwrap();

        // Test local force-cancel transitions both run and thread cleanly
        let updated = mark_stale_cancelled_local(&store, &mut t, vec![run]);
        assert!(updated);
        assert_eq!(store.get_thread(&t.thread_id).unwrap().unwrap().status, "idle");
        assert_eq!(store.get_run("run-stale-1").unwrap().unwrap().status, "error");

        // Test follow_thread_until_idle polls until a busy thread transitions to idle
        t.status = "busy".to_string();
        store.update_thread(&mut t).unwrap();
        let db_bg = db_str.clone();
        let tid_bg = t.thread_id.clone();
        let bg = std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(120));
            let s2 = Store::open(&db_bg).unwrap();
            let mut th = s2.get_thread(&tid_bg).unwrap().unwrap();
            th.status = "idle".to_string();
            s2.update_thread(&mut th).unwrap();
        });
        let rc = follow_thread_until_idle(&store, &t.thread_id, 100, true);
        bg.join().unwrap();
        assert_eq!(rc, ExitCode::SUCCESS);
        drop(store);
        let _ = std::fs::remove_file(&tmp_db);
        let _ = std::fs::remove_file(format!("{db_str}-wal"));
        let _ = std::fs::remove_file(format!("{db_str}-shm"));
    }
}
