use dmb_core::paths::find_git_root;
use dmb_core::process::run_cmd;
use serde_json::{json, Value};
use std::env;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

fn has_flag(args: &[String], name: &str) -> bool {
    let long = format!("--{name}");
    args.iter().any(|a| a == &long)
}

fn opt_val(args: &[String], name: &str) -> Option<String> {
    let long = format!("--{name}");
    let eq = format!("--{name}=");
    for (i, a) in args.iter().enumerate() {
        if a == &long {
            return args.get(i + 1).cloned();
        }
        if let Some(v) = a.strip_prefix(&eq) {
            return Some(v.to_string());
        }
    }
    None
}

fn multi_opt(args: &[String], name: &str) -> Vec<String> {
    let long = format!("--{name}");
    let eq = format!("--{name}=");
    let mut out = Vec::new();
    let mut i = 0;
    while i < args.len() {
        if args[i] == long {
            if let Some(v) = args.get(i + 1) {
                out.push(v.clone());
                i += 2;
                continue;
            }
        } else if let Some(v) = args[i].strip_prefix(&eq) {
            out.push(v.to_string());
        }
        i += 1;
    }
    out
}

fn resolve_root(args: &[String]) -> PathBuf {
    opt_val(args, "root")
        .map(PathBuf::from)
        .unwrap_or_else(|| env::current_dir().unwrap_or_else(|_| PathBuf::from(".")))
}

fn slug_from_title(title: &str) -> String {
    let mut out = String::new();
    let mut prev_dash = false;
    for ch in title.chars() {
        if ch.is_ascii_alphanumeric() {
            out.push(ch.to_ascii_lowercase());
            prev_dash = false;
        } else if !prev_dash && !out.is_empty() {
            out.push('-');
            prev_dash = true;
        }
        if out.len() >= 48 {
            break;
        }
    }
    let trimmed = out.trim_matches('-').to_string();
    if trimmed.is_empty() {
        "deepwork".to_string()
    } else {
        trimmed
    }
}

/// Runs `dmb spec <args...>` via self-exec when running as the `dmb` binary so `--json`
/// output can be captured cleanly without emitting multiple JSON documents to stdout.
fn run_spec_capture(spec_args: &[String]) -> Result<(i32, Option<Value>, String), String> {
    if let Ok(exe) = env::current_exe() {
        let stem = exe
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("")
            .to_ascii_lowercase();
        if matches!(stem.as_str(), "dmb" | "deepmodebot") {
            let exe_s = exe.to_string_lossy().into_owned();
            let mut full: Vec<String> = Vec::with_capacity(spec_args.len() + 1);
            full.push("spec".to_string());
            full.extend(spec_args.iter().cloned());
            let refs: Vec<&str> = full.iter().map(String::as_str).collect();
            let res = run_cmd(&exe_s, &refs);
            let parsed = dmb_core::json::parse_value(&res.stdout);
            let err_text = if !res.stderr.trim().is_empty() {
                res.stderr.trim().to_string()
            } else {
                res.stdout.trim().to_string()
            };
            return Ok((res.code, parsed, err_text));
        }
    }
    let rc = dmb_state::spec_rubric::run_cli(spec_args);
    let code = if rc == ExitCode::SUCCESS { 0 } else { 1 };
    Ok((code, None, String::new()))
}

fn code_quality_snapshot(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    write_receipt: bool,
) -> Value {
    let diff = dmb_gate::code_quality::diff_repo(root, base, staged, &[], false);
    let (acks_map, _) = dmb_gate::code_quality::load_acks(root);
    let acks_vec: Vec<_> = acks_map.into_values().collect();
    let summary = dmb_gate::code_quality::format_brief_summary(&diff, &acks_vec);
    let (receipt_recorded, receipt_val, receipt_err) = if write_receipt {
        match dmb_gate::code_quality::record_receipt(root, &diff, "diff", staged) {
            Ok(Some(r)) => (true, serde_json::to_value(r).unwrap_or(Value::Null), Value::Null),
            Ok(None) => (false, Value::Null, Value::Null),
            Err(e) => (false, Value::Null, json!(e)),
        }
    } else {
        (false, Value::Null, Value::Null)
    };
    json!({
        "files_compared": diff.files_compared.len(),
        "has_function_delta": diff.has_function_delta,
        "blocking_worse": diff.blocking_worse.len(),
        "blocking_outliers": diff.blocking_outliers.len(),
        "new_trivial_wrappers": diff.new_trivial_wrappers.len(),
        "receipt_recorded": receipt_recorded,
        "receipt": receipt_val,
        "receipt_error": receipt_err,
        "summary": summary,
    })
}

struct StartBoardResult {
    mode: &'static str,
    board: Value,
    banner: String,
}

fn init_board_for_start(
    root: &Path,
    args: &[String],
    specs: &[String],
    specs_json: Option<&str>,
) -> Result<StartBoardResult, ExitCode> {
    let slug_opt = opt_val(args, "slug");
    let title_opt = opt_val(args, "title");
    let derived_slug = slug_opt
        .unwrap_or_else(|| slug_from_title(title_opt.as_deref().unwrap_or("deepwork")));
    let derived_title = title_opt.unwrap_or_else(|| derived_slug.clone());
    let mut init_args = vec![
        "init".to_string(),
        "--root".to_string(),
        root.to_string_lossy().into_owned(),
        "--slug".to_string(),
        derived_slug.clone(),
        "--title".to_string(),
        derived_title,
    ];
    let session_opt = dmb_state::spec_rubric::detect_implicit_session(root, opt_val(args, "session").as_deref());
    for (flag_name, opt) in [("size", opt_val(args, "size")), ("session", session_opt)] {
        if let Some(val) = opt {
            init_args.push(format!("--{flag_name}"));
            init_args.push(val);
        }
    }
    if let Some(sj) = specs_json {
        init_args.push("--specs-json".to_string());
        init_args.push(sj.to_string());
    }
    for sp in specs {
        init_args.push("--spec".to_string());
        init_args.push(sp.clone());
    }
    init_args.push("--json".to_string());

    let (code, parsed, err_text) = run_spec_capture(&init_args).map_err(|e| {
        eprintln!("dmb start: {e}");
        ExitCode::from(1)
    })?;
    if code != 0 {
        if !err_text.is_empty() {
            eprintln!("{err_text}");
        }
        return Err(ExitCode::from(code.clamp(1, 255) as u8));
    }
    let board = parsed
        .or_else(|| dmb_state::spec_rubric::evaluate_board(root, &derived_slug, false).ok())
        .unwrap_or(Value::Null);
    let banner = if board.is_object() {
        dmb_state::spec_rubric::format_resume_banner(&board)
    } else {
        String::new()
    };
    Ok(StartBoardResult {
        mode: "init",
        board,
        banner,
    })
}

fn resume_board_for_start(root: &Path, args: &[String]) -> StartBoardResult {
    let slug_opt = opt_val(args, "slug");
    let explicit_session = opt_val(args, "session");
    let session_opt = dmb_state::spec_rubric::detect_implicit_session(root, explicit_session.as_deref());
    let existing = dmb_state::spec_rubric::resolve_slug(
        root,
        slug_opt.as_deref(),
        session_opt.as_deref(),
    )
    .or_else(|| dmb_state::spec_rubric::resolve_slug(root, slug_opt.as_deref(), None));

    let Some(found_slug) = existing else {
        return StartBoardResult {
            mode: "idle",
            board: Value::Null,
            banner: String::new(),
        };
    };
    if let Some(sid) = &explicit_session {
        let _ = dmb_state::spec_rubric::attach_session(root, sid, Some(&found_slug));
    }
    match dmb_state::spec_rubric::resume_board(root, Some(&found_slug), session_opt.as_deref()) {
        Ok((board, banner)) => StartBoardResult {
            mode: "resumed",
            board,
            banner,
        },
        Err(_) => StartBoardResult {
            mode: "idle",
            board: Value::Null,
            banner: String::new(),
        },
    }
}

fn print_start_text(root_s: &str, banner: &str, map_overview: Option<&str>, memory_val: &Value) {
    if !banner.is_empty() {
        println!("{banner}");
    } else {
        println!(
            "Deepwork session ready at {root_s} (no active spec board yet; pass --spec to initialize)."
        );
    }
    if let Some(ov) = map_overview {
        println!("\n{ov}");
    }
    let Some(items) = memory_val.get("items").and_then(Value::as_array) else {
        return;
    };
    if items.is_empty() {
        return;
    }
    println!(
        "\nRecalled {} project memory item(s) (budget 600 tokens):",
        items.len()
    );
    for it in items.iter().take(6) {
        let kind = it.get("kind").and_then(Value::as_str).unwrap_or("note");
        let key = it.get("key").and_then(Value::as_str).unwrap_or("");
        let body: String = it
            .get("content")
            .and_then(Value::as_str)
            .unwrap_or("")
            .chars()
            .take(120)
            .collect();
        println!("  - [{kind}] {key}: {body}");
    }
}

struct StartContext {
    budget: Value,
    map_overview: Option<String>,
    memory_val: Value,
    intelligence: Option<Value>,
}

fn start_context(root: &Path, args: &[String]) -> StartContext {
    let title_opt = opt_val(args, "title");
    let slug_opt = opt_val(args, "slug");
    let recall_query = title_opt.as_deref().or(slug_opt.as_deref()).unwrap_or("");
    let budget = dmb_orchestrate::quota::auto_plan(root, recall_query);
    let force_map = has_flag(args, "map");
    let detailed = force_map || has_flag(args, "json") || budget["measured_size"] == "L";
    let map_overview = if detailed && find_git_root(root).is_some() {
        dmb_state::workspace_map::build_overview(root, true, true, !force_map)
    } else {
        None
    };
    let (tokens, items) = if detailed { (600, 12) } else { (200, 3) };
    let memory_val = dmb_state::memory::recall_memories(root, recall_query, "", tokens, items, false)
        .unwrap_or_else(|e| json!({ "error": e, "items": [] }));
    let intelligence = if recall_query.is_empty() || !detailed { None } else {
        dmb_state::workspace_map::build_task_intelligence(root, recall_query, 4000, 2).ok()
    };

    StartContext { budget, map_overview, memory_val, intelligence }
}

pub fn cmd_start(args: &[String]) -> ExitCode {
    if has_flag(args, "help") || args.first().map(String::as_str) == Some("-h") {
        println!(
            "Usage: dmb start [--root DIR] [--slug S] [--title T] [--session ID] [--spec ID|TEXT|cmd:PROOF ...] [--specs-json FILE] [--size S|M|L] [--map] [--json]"
        );
        return ExitCode::SUCCESS;
    }

    let root = resolve_root(args);
    let root_s = root.to_string_lossy().into_owned();
    let specs = multi_opt(args, "spec");
    let specs_json = opt_val(args, "specs-json");

    let board_res = if !specs.is_empty() || specs_json.is_some() {
        match init_board_for_start(&root, args, &specs, specs_json.as_deref()) {
            Ok(v) => v,
            Err(rc) => return rc,
        }
    } else {
        resume_board_for_start(&root, args)
    };

    let StartContext { budget, map_overview, memory_val, intelligence } = start_context(&root, args);
    if has_flag(args, "json") {
        let payload = json!({
            "ok": true,
            "mode": board_res.mode,
            "quota_budget": budget,
            "root": root_s,
            "banner": board_res.banner,
            "board": board_res.board,
            "workspace_map": map_overview,
            "workspace_intelligence": intelligence,
            "memory": memory_val,
        });
        println!("{}", dmb_core::json::to_pretty(&payload));
    } else {
        println!("{}", crate::frontdoor::budget_hint(&budget));
        print_start_text(&root_s, &board_res.banner, map_overview.as_deref(), &memory_val);
        if let Some(intel) = intelligence {
            println!("\nPre-edit predicted risk: {}/100; effort: {}", intel["risk_score"],
                intel["reasoning_effort"].as_str().unwrap_or("medium"));
            print!("{}", intel["context"].as_str().unwrap_or(""));
        }
    }
    ExitCode::SUCCESS
}

const TYPED_NOTE_FLAGS: &[(&str, &str, &str, bool)] = &[
    ("--hypothesis", "hypothesis", "hypothesis", false),
    ("--probe", "probe", "note", true),
    ("--refuted", "refuted", "blocker", true),
    ("--pivot", "pivot", "decision", true),
    ("--decision", "decision", "decision", false),
    ("--blocker", "blocker", "blocker", false),
    ("--checkpoint", "checkpoint", "checkpoint", false),
    ("--note", "note", "note", false),
];

fn map_note_kind(kind_arg: &str) -> Result<(&'static str, &'static str, bool), String> {
    match kind_arg.trim().to_ascii_lowercase().as_str() {
        "hypothesis" => Ok(("hypothesis", "hypothesis", false)),
        "probe" => Ok(("probe", "note", true)),
        "refuted" => Ok(("refuted", "blocker", true)),
        "pivot" => Ok(("pivot", "decision", true)),
        "decision" => Ok(("decision", "decision", false)),
        "blocker" => Ok(("blocker", "blocker", false)),
        "checkpoint" => Ok(("checkpoint", "checkpoint", false)),
        "" | "note" => Ok(("note", "note", false)),
        other => Err(format!(
            "unsupported note kind {other:?}; use --hypothesis|--probe|--refuted|--pivot"
        )),
    }
}

fn format_journal_body(jkind: &str, raw: &str, add_prefix: bool) -> Result<String, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err(format!("--{jkind} requires non-empty text"));
    }
    Ok(if add_prefix {
        format!("[{jkind}] {trimmed}")
    } else {
        trimmed.to_string()
    })
}

fn match_typed_flag(arg: &str) -> Option<(&'static str, &'static str, bool, Option<String>)> {
    for &(flag_name, jkind, db_kind, prefix) in TYPED_NOTE_FLAGS {
        if arg == flag_name {
            return Some((jkind, db_kind, prefix, None));
        }
        if let Some(rest) = arg.strip_prefix(flag_name).and_then(|s| s.strip_prefix('=')) {
            return Some((jkind, db_kind, prefix, Some(rest.to_string())));
        }
    }
    None
}

fn is_meta_value_flag(a: &str) -> bool {
    matches!(a, "--root" | "--slug" | "--session" | "--spec-id" | "--kind" | "--text")
}

fn parse_note_entry(args: &[String]) -> Result<(&'static str, &'static str, String), String> {
    let mut chosen: Option<(&'static str, &'static str, bool, Option<String>)> = None;
    let mut positional: Vec<String> = Vec::new();
    let mut i = 0;
    while i < args.len() {
        let a = args[i].as_str();
        if is_meta_value_flag(a) {
            i += 2;
            continue;
        }
        if let Some((jkind, db_kind, prefix, eq_val)) = match_typed_flag(a) {
            let next = eq_val.or_else(|| args.get(i + 1).filter(|v| !v.starts_with("--")).cloned());
            let step = if a.contains('=') || next.is_none() { 1 } else { 2 };
            chosen = Some((jkind, db_kind, prefix, next));
            i += step;
            continue;
        }
        if !a.starts_with('-') {
            positional.push(a.to_string());
        }
        i += 1;
    }

    let fallback_text = opt_val(args, "text")
        .or_else(|| (!positional.is_empty()).then(|| positional.join(" ")));

    if let Some((jkind, db_kind, add_prefix, inline_text)) = chosen {
        let raw = inline_text.or(fallback_text).unwrap_or_default();
        return Ok((jkind, db_kind, format_journal_body(jkind, &raw, add_prefix)?));
    }
    if let Some(txt) = fallback_text {
        let kind_arg = opt_val(args, "kind").unwrap_or_else(|| "note".to_string());
        let (jkind, db_kind, add_prefix) = map_note_kind(&kind_arg)?;
        return Ok((jkind, db_kind, format_journal_body(jkind, &txt, add_prefix)?));
    }
    Err(
        "usage: dmb note [--root DIR] [--slug S] [--session ID] [--spec-id ID] (--hypothesis|--probe|--refuted|--pivot) <TEXT> [--json]"
            .to_string(),
    )
}

pub fn cmd_note(args: &[String]) -> ExitCode {
    if has_flag(args, "help") || args.first().map(String::as_str) == Some("-h") {
        println!(
            "Usage: dmb note [--root DIR] [--slug S] [--session ID] [--spec-id ID] (--hypothesis|--probe|--refuted|--pivot) <TEXT> [--json]"
        );
        return ExitCode::SUCCESS;
    }

    let root = resolve_root(args);
    let slug_opt = opt_val(args, "slug");
    let session_opt = dmb_state::spec_rubric::detect_implicit_session(&root, opt_val(args, "session").as_deref());
    let spec_id_opt = opt_val(args, "spec-id");
    let as_json = has_flag(args, "json");

    let (journal_kind, db_kind, body) = match parse_note_entry(args) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("ERROR: {e}");
            return ExitCode::from(2);
        }
    };

    match dmb_state::spec_rubric::add_note(
        &root,
        slug_opt.as_deref(),
        session_opt.as_deref(),
        spec_id_opt.as_deref(),
        db_kind,
        &body,
    ) {
        Ok(mut res) => {
            if let Some(obj) = res.as_object_mut() {
                obj.insert("journal_kind".to_string(), json!(journal_kind));
            }
            if as_json {
                println!("{}", dmb_core::json::to_pretty(&res));
            } else {
                let slug = res.get("slug").and_then(Value::as_str).unwrap_or("");
                let total = res.get("notes_count").and_then(Value::as_i64).unwrap_or(0);
                println!("Logged [{journal_kind}] note on `{slug}` ({total} total): {body}");
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("ERROR: {e}");
            ExitCode::from(2)
        }
    }
}

fn resolve_prove_session(root: &Path, args: &[String]) -> Option<String> {
    if opt_val(args, "slug").is_some() {
        return None;
    }
    if let Some(explicit) = opt_val(args, "session") {
        return Some(explicit);
    }
    let sid = dmb_state::spec_rubric::detect_implicit_session(root, None)?;
    dmb_state::spec_rubric::resolve_slug(root, None, Some(&sid)).map(|_| sid)
}

fn build_prove_spec_args(root_s: &str, args: &[String], as_json: bool) -> Vec<String> {
    let mut spec_args = match opt_val(args, "id") {
        Some(sid) => vec![
            "verify".to_string(),
            "--root".to_string(),
            root_s.to_string(),
            "--id".to_string(),
            sid,
        ],
        None => vec![
            "reverify-all".to_string(),
            "--root".to_string(),
            root_s.to_string(),
            "--include-pending".to_string(),
        ],
    };
    if spec_args[0] == "reverify-all" && !has_flag(args, "rerun") {
        spec_args.push("--stale-only".into());
    }
    for (name, val) in [
        ("slug", opt_val(args, "slug")),
        ("timeout", opt_val(args, "timeout")),
        ("session", resolve_prove_session(Path::new(root_s), args)),
    ] {
        if let Some(v) = val {
            spec_args.push(format!("--{name}"));
            spec_args.push(v);
        }
    }
    if as_json {
        spec_args.push("--json".to_string());
    }
    spec_args
}

pub fn cmd_prove(args: &[String]) -> ExitCode {
    if has_flag(args, "help") || args.first().map(String::as_str) == Some("-h") {
        println!(
            "Usage: dmb prove [--root DIR] [--slug S] [--session ID] [--id S1] [--rerun] [--timeout N] [--base REF] [--staged] [--json]"
        );
        return ExitCode::SUCCESS;
    }

    let root = resolve_root(args);
    let root_s = root.to_string_lossy().into_owned();
    let as_json = has_flag(args, "json");
    let spec_args = build_prove_spec_args(&root_s, args, as_json);

    let (spec_code, spec_val, spec_err) = if as_json {
        match run_spec_capture(&spec_args) {
            Ok(v) => v,
            Err(e) => {
                eprintln!("dmb prove: {e}");
                return ExitCode::from(1);
            }
        }
    } else {
        let rc = dmb_state::spec_rubric::run_cli(&spec_args);
        (if rc == ExitCode::SUCCESS { 0 } else { 1 }, None, String::new())
    };

    let base_opt = opt_val(args, "base");
    let cq = code_quality_snapshot(&root, base_opt.as_deref(), has_flag(args, "staged"), true);
    let ok = spec_code == 0;

    if as_json {
        let payload = json!({
            "ok": ok,
            "spec_exit": spec_code,
            "spec": spec_val.unwrap_or(Value::Null),
            "spec_error": if !ok && !spec_err.is_empty() { json!(spec_err) } else { Value::Null },
            "code_quality": cq,
        });
        println!("{}", dmb_core::json::to_pretty(&payload));
    } else {
        let summary = cq.get("summary").and_then(Value::as_str).unwrap_or("");
        let recorded = cq.get("receipt_recorded").and_then(Value::as_bool).unwrap_or(false);
        println!(
            "Code quality ({}): {}",
            if recorded { "receipt refreshed" } else { "no code diff" },
            summary
        );
    }

    if ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(spec_code.clamp(1, 255) as u8)
    }
}

fn pause_checkpoint(
    root: &Path,
    slug: Option<&str>,
    session: Option<&str>,
    reason: &str,
    as_json: bool,
) -> ExitCode {
    match dmb_state::spec_rubric::pause_board(root, slug, session, reason) {
        Ok(state) => {
            if as_json {
                let payload = json!({ "ok": true, "paused": true, "board": state });
                println!("{}", dmb_core::json::to_pretty(&payload));
            } else {
                let sl = state.get("slug").and_then(Value::as_str).unwrap_or("");
                let why = state
                    .get("pause_reason")
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
                    .unwrap_or("paused");
                println!(
                    "Paused Spec-to-100 board `{sl}` ({why}). WIP commits and Stop are unblocked; run `dmb resume` to continue."
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("ERROR: {e}");
            ExitCode::from(2)
        }
    }
}

pub fn cmd_checkpoint(args: &[String]) -> ExitCode {
    if has_flag(args, "help") || args.first().map(String::as_str) == Some("-h") {
        println!(
            "Usage: dmb checkpoint [--root DIR] [--slug S] [--session ID] [--pause] [--reason TEXT] [--base REF] [--staged] [--json]"
        );
        return ExitCode::SUCCESS;
    }

    let root = resolve_root(args);
    let slug_opt = opt_val(args, "slug");
    let session_opt = dmb_state::spec_rubric::detect_implicit_session(&root, opt_val(args, "session").as_deref());
    let as_json = has_flag(args, "json");

    if has_flag(args, "pause") {
        let reason = opt_val(args, "reason").unwrap_or_default();
        return pause_checkpoint(
            &root,
            slug_opt.as_deref(),
            session_opt.as_deref(),
            &reason,
            as_json,
        );
    }

    let resolved_slug = dmb_state::spec_rubric::resolve_slug(
        &root,
        slug_opt.as_deref(),
        session_opt.as_deref(),
    )
    .or_else(|| dmb_state::spec_rubric::resolve_slug(&root, None, None));

    let board_val = resolved_slug
        .as_deref()
        .and_then(|sl| dmb_state::spec_rubric::evaluate_board(&root, sl, false).ok())
        .unwrap_or(Value::Null);
    let banner = if board_val.is_object() {
        dmb_state::spec_rubric::format_resume_banner(&board_val)
    } else {
        "No active Spec-to-100 board.".to_string()
    };
    let paused = board_val
        .get("paused")
        .and_then(Value::as_bool)
        .unwrap_or(false);
    let base_opt = opt_val(args, "base");
    let cq = code_quality_snapshot(&root, base_opt.as_deref(), has_flag(args, "staged"), false);

    if as_json {
        let payload = json!({
            "ok": true,
            "paused": paused,
            "slug": resolved_slug,
            "banner": banner,
            "board": board_val,
            "code_quality": cq,
        });
        println!("{}", dmb_core::json::to_pretty(&payload));
    } else {
        println!("{banner}");
        if paused {
            println!("Board state: PAUSED");
        }
        if let Some(summary) = cq.get("summary").and_then(Value::as_str) {
            println!("Code quality: {summary}");
        }
    }
    ExitCode::SUCCESS
}

pub fn cmd_resume(args: &[String]) -> ExitCode {
    if has_flag(args, "help") || args.first().map(String::as_str) == Some("-h") {
        println!("Usage: dmb resume [--root DIR] [--slug S] [--session ID] [--json]");
        return ExitCode::SUCCESS;
    }

    let root = resolve_root(args);
    let slug_opt = opt_val(args, "slug");
    let explicit_session = opt_val(args, "session");
    let session_opt = dmb_state::spec_rubric::detect_implicit_session(&root, explicit_session.as_deref());
    let as_json = has_flag(args, "json");

    if let Some(sid) = &explicit_session {
        if let Err(e) = dmb_state::spec_rubric::attach_session(&root, sid, slug_opt.as_deref()) {
            eprintln!("ERROR: {e}");
            return ExitCode::from(2);
        }
    }

    let loops = dmb_orchestrate::loop_state::interrupted(&root);
    if !as_json {
        for (dir, state) in &loops {
            println!(
                "Interrupted goal loop {}: {} of {} iterations used. Continue it with `dmb loop resume`.",
                dir.file_name().unwrap_or_default().to_string_lossy(),
                state.iteration,
                state.limit
            );
        }
    }
    match dmb_state::spec_rubric::resume_board(&root, slug_opt.as_deref(), session_opt.as_deref()) {
        Ok((state, banner)) => {
            if as_json {
                let loops: Vec<_> = loops.into_iter().map(|(_, state)| state).collect();
                let payload = json!({ "ok": true, "banner": banner, "board": state, "interrupted_loops": loops });
                println!("{}", dmb_core::json::to_pretty(&payload));
            } else {
                println!("{banner}");
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("ERROR: {e}");
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use dmb_core::crypto::random_hex;
    use dmb_core::git::git;

    #[test]
    fn checkpoint_reads_live_board_and_paused_flag_for_resolved_slug() {
        let root = env::temp_dir().join(format!("dmb-cli-dw-{}", random_hex(6)));
        std::fs::create_dir_all(&root).unwrap();
        assert_eq!(git(&root, &["init", "-q", "-b", "main"]).code, 0);
        assert_eq!(git(&root, &["config", "user.name", "t"]).code, 0);
        assert_eq!(git(&root, &["config", "user.email", "t@example.com"]).code, 0);
        std::fs::write(root.join("a.txt"), "1\n").unwrap();
        assert_eq!(git(&root, &["add", "a.txt"]).code, 0);
        assert_eq!(git(&root, &["commit", "-q", "-m", "init"]).code, 0);

        let root_s = root.to_string_lossy().into_owned();
        for slug in ["alpha", "beta"] {
            let rc = dmb_state::spec_rubric::run_cli(&[
                "init".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                slug.into(),
                "--title".into(),
                format!("Board {slug}"),
                "--spec".into(),
                "S1|Check|cmd:cargo test -p dmb-core".into(),
            ]);
            assert_eq!(rc, ExitCode::SUCCESS);
        }
        dmb_state::spec_rubric::pause_board(&root, Some("alpha"), None, "waiting").unwrap();

        let alpha = dmb_state::spec_rubric::evaluate_board(&root, "alpha", false).unwrap();
        let beta = dmb_state::spec_rubric::evaluate_board(&root, "beta", false).unwrap();
        assert_eq!(alpha.get("paused").and_then(Value::as_bool), Some(true));
        assert_eq!(beta.get("paused").and_then(Value::as_bool), Some(false));
        assert_eq!(
            cmd_checkpoint(&["--root".into(), root_s.clone(), "--slug".into(), "alpha".into()]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            cmd_checkpoint(&["--root".into(), root_s, "--slug".into(), "beta".into()]),
            ExitCode::SUCCESS
        );

        let _ = std::fs::remove_dir_all(&root);
    }
}

#[cfg(test)]
mod proof_selection {
    use super::*;

    #[test]
    fn resume_only_stale_unless_explicitly_forced_or_targeted() {
        let stale = "--stale-only".to_string();
        let pending = "--include-pending".to_string();
        let default_args = build_prove_spec_args(".", &[], true);
        assert!(default_args.contains(&stale));
        assert!(default_args.contains(&pending));
        assert!(build_prove_spec_args(".", &["--rerun".into()], false).contains(&pending));
        for args in [vec!["--rerun".into()], vec!["--id".into(), "S1".into()]] {
            assert!(!build_prove_spec_args(".", &args, false).contains(&stale));
        }
        assert!(!build_prove_spec_args(".", &["--id".into(), "S1".into()], false).contains(&pending));
    }

    struct ScopedTestEnv {
        root: PathBuf,
        saved: Vec<(&'static str, Option<String>)>,
    }

    impl ScopedTestEnv {
        fn new(root: PathBuf) -> Self {
            const VARS: [&str; 5] = [
                "OMP_SESSION_ID",
                "CLAUDE_SESSION_ID",
                "CODEX_THREAD_ID",
                "CODEX_SESSION_ID",
                "ANTIGRAVITY_CONVERSATION_ID",
            ];
            let saved = VARS.into_iter().map(|k| {
                let prev = env::var(k).ok();
                env::remove_var(k);
                (k, prev)
            }).collect();
            Self { root, saved }
        }
    }

    impl Drop for ScopedTestEnv {
        fn drop(&mut self) {
            for (k, v) in &self.saved {
                match v {
                    Some(val) => env::set_var(k, val),
                    None => env::remove_var(k),
                }
            }
            let _ = std::fs::remove_dir_all(&self.root);
        }
    }

    #[test]
    fn prove_verifies_pending_specs_and_start_rebinds_completed_session_board_only() {
        let root = env::temp_dir().join(format!("dmb-cli-rebind-{}", dmb_core::crypto::random_hex(6)));
        std::fs::create_dir_all(&root).unwrap();
        let _guard = ScopedTestEnv::new(root.clone());
        assert_eq!(dmb_core::git::git(&root, &["init", "-q", "-b", "main"]).code, 0);
        assert_eq!(dmb_core::git::git(&root, &["config", "user.name", "t"]).code, 0);
        assert_eq!(dmb_core::git::git(&root, &["config", "user.email", "t@example.com"]).code, 0);
        std::fs::write(root.join("app.txt"), "ready=1\n").unwrap();
        assert_eq!(dmb_core::git::git(&root, &["add", "app.txt"]).code, 0);
        assert_eq!(dmb_core::git::git(&root, &["commit", "-q", "-m", "init"]).code, 0);
        let root_s = root.to_string_lossy().into_owned();

        assert_eq!(
            cmd_start(&[
                "--root".into(), root_s.clone(),
                "--slug".into(), "task-one".into(),
                "--title".into(), "Task one".into(),
                "--session".into(), "sess-persist-1".into(),
                "--spec".into(), "S1|File has ready|cmd:git grep -q ready=1 -- app.txt".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_ne!(
            cmd_start(&[
                "--root".into(), root_s.clone(),
                "--slug".into(), "task-two".into(),
                "--title".into(), "Task two".into(),
                "--spec".into(), "S1|File exists|artifact:app.txt".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            dmb_state::spec_rubric::resolve_slug(&root, None, Some("sess-persist-1")).as_deref(),
            Some("task-one")
        );

        assert_eq!(cmd_prove(&["--root".into(), root_s.clone()]), ExitCode::SUCCESS);
        let one = dmb_state::spec_rubric::evaluate_board(&root, "task-one", false).unwrap();
        assert_eq!(one["passed"], true);

        std::fs::write(root.join("next.txt"), "v2\n").unwrap();
        assert_eq!(dmb_core::git::git(&root, &["add", "next.txt"]).code, 0);
        assert_eq!(
            cmd_start(&[
                "--root".into(), root_s.clone(),
                "--slug".into(), "task-two".into(),
                "--title".into(), "Task two".into(),
                "--spec".into(), "S1|Next file has v2|cmd:git grep -q v2 -- next.txt".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            dmb_state::spec_rubric::resolve_slug(&root, None, Some("sess-persist-1")).as_deref(),
            Some("task-two")
        );
        assert_eq!(cmd_prove(&["--root".into(), root_s.clone()]), ExitCode::SUCCESS);
        env::set_var("OMP_SESSION_ID", "unbound-fresh-session");
        assert_eq!(cmd_prove(&["--root".into(), root_s]), ExitCode::SUCCESS);
    }
}
