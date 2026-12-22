pub mod brain;
pub mod config;
pub mod context_engine;
pub mod library;
pub mod observer;
pub mod spaces;

use brain::{format_bundle_for_prompt, BrainIndex, Embedder, OmpWorkerEmbedder, SearchRequest};
use chrono::Utc;
use config::{
    active_bot, bot_from_template, citadel_templates, find_template, load_config,
    resolve_library_root, resolve_state_root, save_config, BotConfig, PersistentConfig, ToolPreset,
};
use context_engine::{
    build_fold, decide_cut, find_by_pointer, latest_cut, parse_session_jsonl, project_view,
    replay_session_jsonl, CutRecord, ReplayPrices, CUT_ENTRY_TYPE,
};
use library::{check_git_facts, Library, MemoryBasis, MemoryKind, MemoryState, MemoryStore};
use observer::{Observer, OmpSubprocessCaller};
use serde::Serialize;
use serde_json::{json, Value};
use spaces::{
    format_shared_context, PublicationKind, PublishRequest, SpaceMember, SpaceMode, SpacesStore,
};
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::ExitCode;

#[derive(Debug, Clone)]
pub struct InitSummary {
    pub config_path: PathBuf,
    pub library_root: PathBuf,
    pub state_root: PathBuf,
    pub bots: Vec<String>,
    pub space_id: String,
    pub indexed_units: usize,
}

fn print_json<T: Serialize>(value: &T) {
    if let Ok(s) = serde_json::to_string_pretty(value) {
        println!("{s}");
    }
}

fn provision_template_bot(
    root: &Path,
    cfg: &mut PersistentConfig,
    lib: &Library,
    spaces_store: &SpacesStore,
    space_id: &str,
    project_name: &str,
    tpl_id: &str,
) -> Result<String, String> {
    if !cfg.bots.contains_key(tpl_id) {
        let bot = bot_from_template(tpl_id, tpl_id, None, Some(project_name), Some(root))?;
        cfg.bots.insert(tpl_id.to_string(), bot);
    }
    let bot = cfg
        .bots
        .get(tpl_id)
        .ok_or_else(|| format!("missing bot '{tpl_id}' after insert"))?;
    lib.ensure_scaffold(
        bot.folder_name(),
        &bot.name,
        &bot.soul,
        std::slice::from_ref(&project_name.to_string()),
    )?;
    let tpl = find_template(tpl_id);
    spaces_store.set_member(
        space_id,
        tpl_id,
        Some(SpaceMember {
            read: tpl.as_ref().map_or(2, |t| t.default_read_level),
            contribute: tpl.as_ref().map_or(2, |t| t.default_contribute_level),
            mode: None,
        }),
    )?;
    Ok(tpl_id.to_string())
}

fn sync_bot_indexes(cfg: &PersistentConfig, lib: &Library, state_root: &Path, bot_ids: &[String]) -> usize {
    let mut indexed = 0usize;
    for bot_id in bot_ids {
        let Some(bot) = cfg.bots.get(bot_id) else {
            continue;
        };
        let db_path = state_root.join(format!("{}.sqlite", bot.id));
        if let Ok(mut idx) = BrainIndex::open(&db_path) {
            indexed += idx.sync_library(lib, bot.folder_name(), &[], None).unwrap_or(0);
        }
    }
    indexed
}

/// Enable Persistent Mode for a project root. When `citadel` is true, provisions the full
/// Red Citadel OMP squad plus an approval-gated `red-citadel` shared space.
pub fn init_persistent_mode(
    root: &Path,
    citadel: bool,
    project_name_opt: Option<&str>,
) -> Result<InitSummary, String> {
    let mut cfg = load_config(root).unwrap_or_default();
    cfg.enabled = true;
    let project_name = project_name_opt
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(str::to_string)
        .or_else(|| root.file_name().and_then(|n| n.to_str()).map(library::sanitize_segment))
        .unwrap_or_else(|| "project".to_string());

    let (space_id, space_name, space_mode, template_ids): (&str, &str, SpaceMode, &[&str]) = if citadel {
        cfg.citadel_name = "Red Citadel".to_string();
        (
            "red-citadel",
            "Red Citadel Operations",
            SpaceMode::Approval,
            &["red-commander", "red-recon", "red-exploit", "purple-reviewer", "threat-hunter"],
        )
    } else {
        ("project-shared", "Project Shared Context", SpaceMode::Curated, &["general"])
    };

    let lib_root = resolve_library_root(root, &cfg);
    let state_root = resolve_state_root(root, &cfg);
    let lib = Library::new(lib_root.clone(), state_root.clone());
    let spaces_store = SpacesStore::new(&state_root);
    spaces_store.ensure_space(space_id, space_name, space_mode)?;

    let mut bot_ids = Vec::with_capacity(template_ids.len());
    for tpl_id in template_ids {
        bot_ids.push(provision_template_bot(
            root,
            &mut cfg,
            &lib,
            &spaces_store,
            space_id,
            &project_name,
            tpl_id,
        )?);
    }

    cfg.default_bot.get_or_insert_with(|| bot_ids[0].clone());
    cfg.default_space.get_or_insert_with(|| space_id.to_string());
    let config_path = save_config(root, &cfg)?;
    let indexed_units = sync_bot_indexes(&cfg, &lib, &state_root, &bot_ids);

    Ok(InitSummary {
        config_path,
        library_root: lib_root,
        state_root,
        bots: bot_ids,
        space_id: space_id.to_string(),
        indexed_units,
    })
}

/// Build the byte-stable handoff/fold digest combining Active Work + live Git Facts + Open Threads
/// + Spec-to-100 saved board summary.
pub fn build_handoff_digest(
    root: &Path,
    cfg: &PersistentConfig,
    bot: &BotConfig,
    project: Option<&str>,
) -> String {
    let lib = Library::new(
        resolve_library_root(root, cfg),
        resolve_state_root(root, cfg),
    );
    let proj = project.or(bot.default_project.as_deref());
    let mut sections: Vec<String> = Vec::new();

    if let Some(aw_doc) = lib.read_doc(&Library::active_work_rel(bot.folder_name(), proj)) {
        if !aw_doc.body.trim().is_empty() {
            sections.push(format!(
                "## Active work (notes from conversation)\n{}",
                aw_doc.body.trim()
            ));
            let repo_path = proj
                .and_then(|p| bot.projects.get(p))
                .map(|b| PathBuf::from(&b.path))
                .unwrap_or_else(|| root.to_path_buf());
            sections.push(check_git_facts(&aw_doc.body, Some(&repo_path), Utc::now()).text);
        }
    }
    if let Some(ot_doc) = lib.read_doc(&Library::open_threads_rel(bot.folder_name(), proj)) {
        if !ot_doc.body.trim().is_empty() {
            sections.push(format!("## Open threads\n{}", ot_doc.body.trim()));
        }
    }
    if let Some((slug, title)) = crate::spec_rubric::saved_resume_hint(root) {
        sections.push(format!(
            "## Active Spec-to-100 Board\n- `{slug}`: {title} (run `dmb resume --root . --slug {slug}`)"
        ));
    }
    sections.join("\n\n")
}

/// Build the byte-stable system-prompt persona block for the active persistent bot (`SOUL.md`,
/// `_shared/Owner.md`, bot instructions, project `Overview.md`, and colleague directory).
pub fn bot_system_prompt_block(root: &Path, explicit_bot: Option<&str>) -> Option<String> {
    let cfg = load_config(root).ok().filter(|c| c.enabled)?;
    let bot = active_bot(&cfg, explicit_bot)?;
    let state_root = resolve_state_root(root, &cfg);
    let lib = Library::new(resolve_library_root(root, &cfg), state_root.clone());

    let mut sections = vec![format!(
        "<deepmode-persistent-bot id=\"{}\" citadel=\"{}\" preset=\"{}\">\nBot: {} ({})",
        bot.id,
        cfg.citadel_name,
        bot.preset.as_str(),
        bot.name,
        bot.role
    )];

    let soul_path = format!("{}/SOUL.md", bot.folder_name());
    if let Some(doc) = lib.read_doc(&soul_path) {
        let body = doc.body.trim();
        if !body.is_empty() {
            sections.push(format!("## Persona (SOUL)\n{body}"));
        }
    }
    if let Some(doc) = lib.read_doc("_shared/Owner.md") {
        let body = doc.body.trim();
        if !body.is_empty() {
            sections.push(format!("## Owner\n{body}"));
        }
    }
    if !bot.instructions.trim().is_empty() {
        sections.push(format!("## Instructions\n{}", bot.instructions.trim()));
    }
    if let Some(proj) = bot.default_project.as_deref() {
        let ov_path = format!("{}/Projects/{proj}/Overview.md", bot.folder_name());
        if let Some(doc) = lib.read_doc(&ov_path) {
            let body = doc.body.trim();
            if !body.is_empty() {
                sections.push(format!("## Project Overview ({proj})\n{body}"));
            }
        }
    }
    let colleagues = collect_colleague_lines(&cfg, &state_root, &bot.id);
    if !colleagues.is_empty() {
        sections.push(format!("## Citadel Colleagues\n{}", colleagues.join("\n")));
    }
    sections.push("</deepmode-persistent-bot>".to_string());
    Some(sections.join("\n\n"))
}

fn collect_colleague_lines(
    cfg: &PersistentConfig,
    state_root: &Path,
    bot_id: &str,
) -> Vec<String> {
    let store = SpacesStore::new(state_root);
    let mut peer_spaces: std::collections::BTreeMap<String, Vec<String>> =
        std::collections::BTreeMap::new();
    for sp in store.list_spaces().unwrap_or_default() {
        if !sp.members.contains_key(bot_id) {
            continue;
        }
        for agent_id in sp.members.keys().filter(|id| id.as_str() != bot_id) {
            peer_spaces.entry(agent_id.clone()).or_default().push(sp.id.clone());
        }
    }
    cfg.bots
        .values()
        .filter(|b| !b.archived && b.id != bot_id)
        .map(|b| {
            let sp_note = peer_spaces
                .get(&b.id)
                .map(|s| format!(" [spaces: {}]", s.join(", ")))
                .unwrap_or_default();
            format!("- {} ({}): {}{sp_note}", b.name, b.id, b.role)
        })
        .collect()
}

/// Resolve the launch command, environment variables, and per-bot session directory for running
/// OMP as a named persistent / Red Citadel bot.
pub fn resolve_bot_launch_plan(
    root: &Path,
    explicit_bot: Option<&str>,
    explicit_space: Option<&str>,
    extra_args: &[String],
) -> Result<Value, String> {
    let cfg = load_config(root)?;
    let bot = active_bot(&cfg, explicit_bot)
        .ok_or_else(|| "no active persistent bot configured (run `dmb persistent init-citadel`)".to_string())?;
    let state_root = resolve_state_root(root, &cfg);
    let session_dir = state_root.join("sessions").join(&bot.id);
    fs::create_dir_all(&session_dir).map_err(|e| format!("create session dir: {e}"))?;
    let space = explicit_space
        .or(bot.default_space.as_deref())
        .or(cfg.default_space.as_deref())
        .unwrap_or("");
    let mut omp_args = vec![
        "--session-dir".to_string(),
        session_dir.to_string_lossy().to_string(),
    ];
    omp_args.extend(extra_args.iter().cloned());
    let mut env_map = serde_json::Map::new();
    env_map.insert("DMB_PERSISTENT_BOT".to_string(), json!(bot.id));
    env_map.insert("DMB_PERSISTENT_ROOT".to_string(), json!(root.to_string_lossy()));
    env_map.insert(
        "DMB_PERSISTENT_CONFIG".to_string(),
        json!(config::project_config_path(root).to_string_lossy()),
    );
    if !space.is_empty() {
        env_map.insert("DMB_PERSISTENT_SPACE".to_string(), json!(space));
    }
    Ok(json!({
        "ok": true,
        "bot": bot.id,
        "name": bot.name,
        "role": bot.role,
        "preset": bot.preset.as_str(),
        "space": space,
        "sessionDir": session_dir.to_string_lossy(),
        "command": "omp",
        "args": omp_args,
        "env": Value::Object(env_map),
    }))
}

/// Build the cache-preserving end-of-context automatic recall + shared space awareness block.
pub fn auto_recall_for_turn(
    root: &Path,
    prompt: &str,
    explicit_bot: Option<&str>,
    explicit_space: Option<&str>,
) -> Option<String> {
    let cfg = load_config(root).ok().filter(|c| c.enabled)?;
    let bot = active_bot(&cfg, explicit_bot)?;
    let state_root = resolve_state_root(root, &cfg);
    let lib = Library::new(resolve_library_root(root, &cfg), state_root.clone());
    let brain_cfg = bot.effective_brain(&cfg.brain);
    let mut parts = Vec::new();

    let db_path = state_root.join(format!("{}.sqlite", bot.id));
    if let Ok(mut idx) = BrainIndex::open(&db_path) {
        let _ = idx.sync_library(&lib, bot.folder_name(), &[], None);
        let req = SearchRequest {
            query: prompt,
            project: bot.default_project.as_deref(),
            limit: 6,
            auto_recall: true,
            include_history: false,
            settings: &brain_cfg,
            embedder: None,
        };
        if let Ok(bundle) = idx.search(&lib, &req) {
            let formatted = format_bundle_for_prompt(&bundle);
            if !formatted.is_empty() {
                parts.push(formatted);
            }
        }
    }

    let space_id = explicit_space
        .or(bot.default_space.as_deref())
        .or(cfg.default_space.as_deref());
    if let Some(space) = space_id {
        let store = SpacesStore::new(&state_root);
        if let Ok(items) = store.visible(&cfg, space, &bot.id, true) {
            let shared = format_shared_context(&items, brain_cfg.recall_bytes);
            if !shared.is_empty() {
                parts.push(shared);
            }
        }
    }

    (!parts.is_empty()).then(|| parts.join("\n\n"))
}

/// Execute the OMP `context` hook in Rust: decides monotonic cut, attaches Active Work + Git Facts
/// handoff, and returns the projected view.
pub fn handle_omp_context_hook(root: &Path, ev: &Value, _ctx: &Value) -> Value {
    let Ok(cfg) = load_config(root) else {
        return json!({});
    };
    if !cfg.enabled {
        return json!({});
    }
    let Some(bot) = active_bot(&cfg, None) else {
        return json!({});
    };
    let settings = bot.effective_context(&cfg.context);
    if !settings.enabled {
        return json!({});
    }
    let Some(messages) = ev.get("messages").and_then(Value::as_array) else {
        return json!({});
    };
    let existing_cut: Option<CutRecord> = ev
        .get("cut")
        .and_then(|v| serde_json::from_value::<CutRecord>(v.clone()).ok())
        .or_else(|| ev.get("entries").and_then(Value::as_array).and_then(|e| latest_cut(e)));
    let now_ms = ev
        .get("now")
        .and_then(Value::as_f64)
        .unwrap_or_else(|| Utc::now().timestamp_millis() as f64);

    let mut new_cut = decide_cut(messages, existing_cut.as_ref(), &settings, now_ms);
    if let Some(cut) = &mut new_cut {
        let digest = build_handoff_digest(root, &cfg, bot, bot.default_project.as_deref());
        if !digest.trim().is_empty() {
            cut.handoff = Some(digest);
        }
    }
    let effective_cut = new_cut.as_ref().or(existing_cut.as_ref());
    let projected = project_view(messages, effective_cut, &settings);
    if projected.masked == 0 && new_cut.is_none() {
        return json!({});
    }
    let mut out = serde_json::Map::new();
    out.insert("messages".to_string(), Value::Array(projected.messages));
    out.insert("masked".to_string(), json!(projected.masked));
    out.insert("savedChars".to_string(), json!(projected.saved_chars));
    if let Some(cut) = new_cut {
        out.insert("newCut".to_string(), serde_json::to_value(&cut).unwrap_or(Value::Null));
        out.insert("cutEntryType".to_string(), json!(CUT_ENTRY_TYPE));
    }
    Value::Object(out)
}

/// Execute the OMP `session_before_compact` hook in Rust (zero-LLM deterministic fold).
pub fn handle_omp_compact_hook(root: &Path, ev: &Value, _ctx: &Value) -> Value {
    let Ok(cfg) = load_config(root) else {
        return json!({});
    };
    if !cfg.enabled {
        return json!({});
    }
    let Some(bot) = active_bot(&cfg, None) else {
        return json!({});
    };
    let settings = bot.effective_context(&cfg.context);
    if !settings.enabled || !settings.fold {
        return json!({});
    }
    let digest = build_handoff_digest(root, &cfg, bot, bot.default_project.as_deref());
    let prep = ev.get("preparation").unwrap_or(ev);
    let first_kept = prep.get("firstKeptEntryId").and_then(Value::as_str).unwrap_or("");
    if digest.trim().is_empty() || first_kept.is_empty() {
        return json!({});
    }
    let tokens_before = prep.get("tokensBefore").and_then(Value::as_u64).unwrap_or(0);
    let fold = build_fold(
        first_kept,
        tokens_before,
        &digest,
        prep.get("spanFrom").and_then(Value::as_str),
        prep.get("spanTo").and_then(Value::as_str),
    );
    json!({ "compaction": fold })
}

/// Check per-bot tool preset allowlist and subagent memory-write protection.
pub fn bot_tool_deny_reason(root: &Path, tool_name: &str, is_subagent: bool) -> Option<String> {
    if is_subagent
        && matches!(
            tool_name,
            "brain_remember" | "brain_update" | "retain" | "learn" | "memory_edit"
        )
    {
        return Some(
            "Subagents (workers) cannot write persistent bot memory; return durable findings in your report so the main bot decides what to remember.".to_string(),
        );
    }
    let cfg = load_config(root).ok().filter(|c| c.enabled)?;
    let bot = active_bot(&cfg, None)?;
    let allowed = bot.preset.allowed_tools(&bot.tools)?;
    if allowed.iter().any(|t| t == tool_name) {
        None
    } else {
        Some(format!(
            "Persistent bot '{}' (preset {:?}) does not allow tool '{}'.",
            bot.id, bot.preset, tool_name
        ))
    }
}

/// JSON RPC handler for Tern sidebar plugin (`plugins/tern-persistent-mode/`) and CLI automation.
pub fn handle_manager_api(root: &Path, req: &Value) -> Value {
    let op = req.get("op").and_then(Value::as_str).unwrap_or("list");
    let mut cfg = load_config(root).unwrap_or_default();
    let state_root = resolve_state_root(root, &cfg);
    let lib_root = resolve_library_root(root, &cfg);
    let spaces_store = SpacesStore::new(&state_root);

    match op {
        "list" => manager_list_payload(&cfg, &lib_root, &spaces_store),
        "init-citadel" => match init_persistent_mode(root, true, None) {
            Ok(sum) => json!({ "ok": true, "bots": sum.bots, "space": sum.space_id, "indexedUnits": sum.indexed_units }),
            Err(e) => json!({ "error": e }),
        },
        "create-bot" => manager_create_bot(root, &mut cfg, &lib_root, &state_root, req),
        "archive" | "restore" => manager_toggle_archive(root, &mut cfg, req, op == "archive"),
        "spaces" => manager_spaces_payload(&spaces_store),
        "publish" => manager_publish(&spaces_store, req),
        "review" => {
            let id = req.get("id").and_then(Value::as_str).unwrap_or("");
            let decision = req.get("decision").and_then(Value::as_str).unwrap_or("approve");
            match spaces_store.review(id, decision) {
                Ok(p) => json!({ "ok": true, "publication": p }),
                Err(e) => json!({ "error": e }),
            }
        }
        "replay" => {
            let Some(file) = req.get("sessionFile").and_then(Value::as_str) else {
                return json!({ "error": "sessionFile is required" });
            };
            match fs::read_to_string(file) {
                Ok(raw) => json!({ "ok": true, "report": replay_session_jsonl(&raw, &cfg.context, ReplayPrices::default()) }),
                Err(e) => json!({ "error": format!("read {file}: {e}") }),
            }
        }
        other => json!({ "error": format!("unknown manager-api op '{other}'") }),
    }
}

fn manager_list_payload(cfg: &PersistentConfig, lib_root: &Path, spaces_store: &SpacesStore) -> Value {
    let bots: Vec<Value> = cfg
        .bots
        .values()
        .map(|b| {
            json!({
                "id": b.id, "name": b.name, "role": b.role, "template": b.template,
                "preset": b.preset, "archived": b.archived, "defaultSpace": b.default_space, "tern": b.tern,
            })
        })
        .collect();
    let templates: Vec<Value> = citadel_templates()
        .into_iter()
        .map(|t| json!({ "id": t.id, "name": t.name, "role": t.role, "preset": t.preset, "defaultSpace": t.default_space }))
        .collect();
    json!({
        "enabled": cfg.enabled,
        "citadelName": cfg.citadel_name,
        "defaultBot": cfg.default_bot,
        "defaultSpace": cfg.default_space,
        "libraryRoot": lib_root.to_string_lossy(),
        "bots": bots,
        "templates": templates,
        "spaces": spaces_store.list_spaces().unwrap_or_default(),
    })
}

fn manager_create_bot(
    root: &Path,
    cfg: &mut PersistentConfig,
    lib_root: &Path,
    state_root: &Path,
    req: &Value,
) -> Value {
    let id = req.get("id").and_then(Value::as_str).unwrap_or("");
    let tpl = req.get("template").and_then(Value::as_str).unwrap_or("general");
    let name = req.get("name").and_then(Value::as_str);
    let bot = match bot_from_template(id, tpl, name, None, None) {
        Ok(b) => b,
        Err(e) => return json!({ "error": e }),
    };
    let lib = Library::new(lib_root.to_path_buf(), state_root.to_path_buf());
    if let Err(e) = lib.ensure_scaffold(bot.folder_name(), &bot.name, &bot.soul, &[]) {
        return json!({ "error": e });
    }
    cfg.enabled = true;
    cfg.bots.insert(bot.id.clone(), bot.clone());
    cfg.default_bot.get_or_insert_with(|| bot.id.clone());
    match save_config(root, cfg) {
        Ok(_) => json!({ "saved": true, "bot": bot }),
        Err(e) => json!({ "error": e }),
    }
}

fn manager_toggle_archive(
    root: &Path,
    cfg: &mut PersistentConfig,
    req: &Value,
    archived: bool,
) -> Value {
    let id = req.get("id").and_then(Value::as_str).unwrap_or("");
    let Some(bot) = cfg.bots.get_mut(id) else {
        return json!({ "error": format!("unknown bot '{id}'") });
    };
    bot.archived = archived;
    match save_config(root, cfg) {
        Ok(_) => json!({ "saved": true, "id": id, "archived": archived }),
        Err(e) => json!({ "error": e }),
    }
}

fn manager_spaces_payload(spaces_store: &SpacesStore) -> Value {
    let enriched: Vec<Value> = spaces_store
        .list_spaces()
        .unwrap_or_default()
        .into_iter()
        .map(|s| {
            let pubs = spaces_store.list_publications(&s.id).unwrap_or_default();
            let pending = pubs.iter().filter(|p| p.status == "pending").count();
            let published = pubs.iter().filter(|p| p.status == "published").count();
            json!({ "space": s, "pending": pending, "published": published, "items": pubs })
        })
        .collect();
    json!({ "spaces": enriched })
}

fn manager_publish(spaces_store: &SpacesStore, req: &Value) -> Value {
    let pub_req = PublishRequest {
        space: req.get("space").and_then(Value::as_str).unwrap_or(""),
        agent: req.get("agent").and_then(Value::as_str).unwrap_or(""),
        session_id: req.get("sessionId").and_then(Value::as_str).unwrap_or("manual"),
        kind: req
            .get("kind")
            .and_then(Value::as_str)
            .and_then(PublicationKind::parse)
            .unwrap_or(PublicationKind::Finding),
        text: req.get("text").and_then(Value::as_str).unwrap_or(""),
        source: req.get("source").and_then(Value::as_str).unwrap_or("manual:1"),
        withheld_secrets: &[],
        edit_revision: req.get("revision").and_then(Value::as_str),
    };
    match spaces_store.publish(&pub_req) {
        Ok(p) => json!({ "ok": true, "publication": p }),
        Err(e) => json!({ "error": e }),
    }
}

fn opt_value(args: &[String], name: &str) -> Option<String> {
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

fn has_flag(args: &[String], name: &str) -> bool {
    let long = format!("--{name}");
    args.iter().any(|a| a == &long)
}

fn resolve_root(args: &[String]) -> PathBuf {
    opt_value(args, "root")
        .map(PathBuf::from)
        .unwrap_or_else(|| std::env::current_dir().unwrap_or_else(|_| PathBuf::from(".")))
}

fn print_persistent_help() {
    println!(
        "dmb persistent — Persistent Mode & Red Citadel OMP\n\n\
         Usage: dmb persistent <subcommand> [options]\n\n\
           enable [--citadel] [--project NAME] [--root DIR]    Enable persistent mode (with optional Red Citadel squad)\n\
           init-citadel [--project NAME] [--root DIR]          Provision full Red Citadel OMP squad + approval space\n\
           status [--root DIR] [--json]                        Show bots, spaces, index stats, and context settings\n\
           bot <list|templates|create|archive|restore> ...     Manage persistent bot profiles\n\
           space <list|create|member|publish|review|visible>   Manage permissioned shared project spaces\n\
           search --query TEXT [--bot ID] [--auto] [--history] Hybrid FTS5+trigram+embedding+graph+temporal+rerank search\n\
           recall --ref REF [--session FILE] [--space ID]      Resolve cut pointers (t:/a:/w:), share:<id>, or note path\n\
           remember --text TEXT [--kind K] [--why W] [--bot B] Record an active owner-explicit memory note\n\
           update --id ID --state S [--confirm] [--bot B]      Transition memory lifecycle state\n\
           run [--bot ID] [--space S] [--dry-run] [-- ARGS]    Launch OMP as a named persistent / Red Citadel bot\n\
           observe --session FILE [--bot ID] [--if-due]        Run cheap-model background note-taker over session JSONL\n\
           replay <session.jsonl> [--batch-tokens N] [--json]  Benchmark baseline vs context-engine prompt-cache cost\n\
           handoff [--bot ID] [--project P] [--root DIR]       Print Active work + live Git facts + Open threads digest\n\
           manager-api [--root DIR]                            JSON stdin/stdout API for Tern sidebar plugin\n\
           tern-plugin <DEST_DIR> [--pkg-root DIR]             Export the Red Citadel Tern Luau plugin to DEST_DIR"
    );
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(sub) = args.first().map(String::as_str) else {
        print_persistent_help();
        return ExitCode::SUCCESS;
    };
    let rest = &args[1..];
    let root = resolve_root(rest);

    match sub {
        "-h" | "--help" | "help" => {
            print_persistent_help();
            ExitCode::SUCCESS
        }
        "enable" | "init-citadel" => run_enable_cli(&root, sub == "init-citadel", rest),
        "status" => run_status_cli(&root, rest),
        "bot" => run_bot_cli(&root, rest),
        "space" => run_space_cli(&root, rest),
        "search" => run_search_cli(&root, rest),
        "recall" => run_recall_cli(&root, rest),
        "remember" => run_remember_cli(&root, rest),
        "update" => run_update_cli(&root, rest),
        "run" => run_launch_cli(&root, rest),
        "observe" => run_observe_cli(&root, rest),
        "replay" => run_replay_cli(&root, rest),
        "handoff" => run_handoff_cli(&root, rest),
        "manager-api" => run_manager_api_cli(&root),
        "tern-plugin" => run_tern_plugin_export(&root, rest),
        other => {
            eprintln!("persistent: unknown subcommand '{other}'");
            print_persistent_help();
            ExitCode::from(2)
        }
    }
}

fn run_enable_cli(root: &Path, force_citadel: bool, rest: &[String]) -> ExitCode {
    let citadel = force_citadel || has_flag(rest, "citadel");
    let proj = opt_value(rest, "project");
    match init_persistent_mode(root, citadel, proj.as_deref()) {
        Ok(sum) => {
            if has_flag(rest, "json") {
                print_json(&json!({
                    "ok": true, "config": sum.config_path, "libraryRoot": sum.library_root,
                    "stateRoot": sum.state_root, "bots": sum.bots, "space": sum.space_id,
                    "indexedUnits": sum.indexed_units,
                }));
            } else {
                println!(
                    "Persistent Mode enabled ({}): {} bot(s) [{}], shared space '{}', {} units indexed.\nConfig: {}\nLibrary: {}",
                    if citadel { "Red Citadel OMP" } else { "Standard" },
                    sum.bots.len(),
                    sum.bots.join(", "),
                    sum.space_id,
                    sum.indexed_units,
                    sum.config_path.display(),
                    sum.library_root.display(),
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent enable: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_status_cli(root: &Path, rest: &[String]) -> ExitCode {
    let cfg = match load_config(root) {
        Ok(c) => c,
        Err(e) => {
            eprintln!("persistent status: {e}");
            return ExitCode::from(1);
        }
    };
    let state_root = resolve_state_root(root, &cfg);
    let lib_root = resolve_library_root(root, &cfg);
    let spaces = SpacesStore::new(&state_root).list_spaces().unwrap_or_default();
    let mut idx_stats = serde_json::Map::new();
    for id in cfg.bots.keys() {
        let db = state_root.join(format!("{id}.sqlite"));
        if let Some(st) = db.is_file().then(|| BrainIndex::open(&db).ok().and_then(|i| i.stats().ok())).flatten() {
            idx_stats.insert(id.clone(), serde_json::to_value(st).unwrap_or(Value::Null));
        }
    }
    if has_flag(rest, "json") {
        print_json(&json!({
            "enabled": cfg.enabled, "citadelName": cfg.citadel_name, "defaultBot": cfg.default_bot,
            "defaultSpace": cfg.default_space, "libraryRoot": lib_root, "stateRoot": state_root,
            "bots": cfg.bots.keys().collect::<Vec<_>>(), "spaces": spaces,
            "context": cfg.context, "observer": cfg.observer, "brain": cfg.brain, "indexes": idx_stats,
        }));
    } else {
        println!(
            "Persistent Mode: {} | Citadel: {} | Bots: {} | Spaces: {} | Context cut: {}k tokens (keep tail {}k) | Note-taker: {}",
            if cfg.enabled { "ENABLED" } else { "disabled" },
            cfg.citadel_name,
            cfg.bots.len(),
            spaces.len(),
            cfg.context.batch_tokens / 1000,
            cfg.context.keep_tail_tokens / 1000,
            cfg.observer.model,
        );
    }
    ExitCode::SUCCESS
}

fn run_handoff_cli(root: &Path, rest: &[String]) -> ExitCode {
    let Ok(cfg) = load_config(root) else {
        eprintln!("persistent handoff: failed to load config");
        return ExitCode::from(1);
    };
    let explicit = opt_value(rest, "bot");
    let Some(bot) = active_bot(&cfg, explicit.as_deref()) else {
        eprintln!("persistent handoff: no active bot configured");
        return ExitCode::from(1);
    };
    let proj = opt_value(rest, "project");
    println!("{}", build_handoff_digest(root, &cfg, bot, proj.as_deref()));
    ExitCode::SUCCESS
}

fn run_manager_api_cli(root: &Path) -> ExitCode {
    let mut raw = String::new();
    let _ = io::stdin().read_to_string(&mut raw);
    let req = serde_json::from_str::<Value>(&raw).unwrap_or_else(|_| json!({ "op": "list" }));
    println!("{}", handle_manager_api(root, &req));
    ExitCode::SUCCESS
}

fn run_bot_cli(root: &Path, args: &[String]) -> ExitCode {
    let sub = args.first().map(String::as_str).unwrap_or("list");
    let rest = if args.is_empty() { args } else { &args[1..] };
    let mut cfg = load_config(root).unwrap_or_default();
    match sub {
        "templates" => {
            let tpls = citadel_templates();
            if has_flag(rest, "json") {
                print_json(&tpls);
            } else {
                for t in tpls {
                    println!("{:<16} | {:<11} | {}", t.id, format!("{:?}", t.preset), t.role);
                }
            }
            ExitCode::SUCCESS
        }
        "list" => bot_list_cli(&cfg, rest),
        "create" => bot_create_cli(root, &mut cfg, rest),
        "archive" | "restore" => bot_archive_cli(root, &mut cfg, rest, sub == "archive"),
        other => {
            eprintln!("persistent bot: unknown subcommand '{other}'");
            ExitCode::from(2)
        }
    }
}

fn bot_list_cli(cfg: &PersistentConfig, rest: &[String]) -> ExitCode {
    if has_flag(rest, "json") {
        print_json(&cfg.bots);
    } else if cfg.bots.is_empty() {
        println!("No persistent bots configured. Run `dmb persistent init-citadel`.");
    } else {
        for b in cfg.bots.values() {
            let status = if b.archived { "archived" } else { "active" };
            println!("{:<16} | {:<8} | {:<11} | {}", b.id, status, format!("{:?}", b.preset), b.name);
        }
    }
    ExitCode::SUCCESS
}

fn bot_create_cli(root: &Path, cfg: &mut PersistentConfig, rest: &[String]) -> ExitCode {
    let Some(id) = opt_value(rest, "id") else {
        eprintln!("persistent bot create: --id is required");
        return ExitCode::from(2);
    };
    let tpl = opt_value(rest, "template").unwrap_or_else(|| "general".to_string());
    let name = opt_value(rest, "name");
    let proj = opt_value(rest, "project");
    let mut bot = match bot_from_template(&id, &tpl, name.as_deref(), proj.as_deref(), Some(root)) {
        Ok(b) => b,
        Err(e) => {
            eprintln!("persistent bot create: {e}");
            return ExitCode::from(1);
        }
    };
    if let Some(p) = opt_value(rest, "preset").and_then(|s| ToolPreset::parse(&s)) {
        bot.preset = p;
    }
    if let Some(m) = opt_value(rest, "model") {
        bot.model = Some(m);
    }
    let lib = Library::new(resolve_library_root(root, cfg), resolve_state_root(root, cfg));
    let projects: Vec<String> = bot.projects.keys().cloned().collect();
    if let Err(e) = lib.ensure_scaffold(bot.folder_name(), &bot.name, &bot.soul, &projects) {
        eprintln!("persistent bot create: {e}");
        return ExitCode::from(1);
    }
    cfg.enabled = true;
    cfg.default_bot.get_or_insert_with(|| bot.id.clone());
    cfg.bots.insert(bot.id.clone(), bot.clone());
    if let Err(e) = save_config(root, cfg) {
        eprintln!("persistent bot create: {e}");
        return ExitCode::from(1);
    }
    println!("Created persistent bot '{}' ({})", bot.id, bot.name);
    ExitCode::SUCCESS
}

fn bot_archive_cli(root: &Path, cfg: &mut PersistentConfig, rest: &[String], archived: bool) -> ExitCode {
    let verb = if archived { "archive" } else { "restore" };
    let Some(id) = opt_value(rest, "id").or_else(|| rest.first().cloned()) else {
        eprintln!("persistent bot {verb}: --id is required");
        return ExitCode::from(2);
    };
    let Some(bot) = cfg.bots.get_mut(&id) else {
        eprintln!("persistent bot {verb}: unknown bot '{id}'");
        return ExitCode::from(1);
    };
    bot.archived = archived;
    if let Err(e) = save_config(root, cfg) {
        eprintln!("persistent bot {verb}: {e}");
        return ExitCode::from(1);
    }
    println!("Bot '{}' {}", id, if archived { "archived" } else { "restored" });
    ExitCode::SUCCESS
}

fn run_space_cli(root: &Path, args: &[String]) -> ExitCode {
    let sub = args.first().map(String::as_str).unwrap_or("list");
    let rest = if args.is_empty() { args } else { &args[1..] };
    let cfg = load_config(root).unwrap_or_default();
    let store = SpacesStore::new(&resolve_state_root(root, &cfg));

    match sub {
        "list" => space_list_cli(&store, rest),
        "create" => space_create_cli(&store, rest),
        "member" => space_member_cli(&store, rest),
        "publish" => space_publish_cli(&store, rest),
        "review" => space_review_cli(&store, rest),
        "visible" => space_visible_cli(&store, &cfg, rest),
        other => {
            eprintln!("persistent space: unknown subcommand '{other}'");
            ExitCode::from(2)
        }
    }
}

fn space_list_cli(store: &SpacesStore, rest: &[String]) -> ExitCode {
    match store.list_spaces() {
        Ok(spaces) => {
            if has_flag(rest, "json") {
                print_json(&spaces);
            } else {
                for s in spaces {
                    println!("{:<18} | {:<10} | {} member(s) | {}", s.id, s.mode.as_str(), s.members.len(), s.name);
                }
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent space list: {e}");
            ExitCode::from(1)
        }
    }
}

fn space_create_cli(store: &SpacesStore, rest: &[String]) -> ExitCode {
    let Some(id) = opt_value(rest, "id") else {
        eprintln!("persistent space create: --id is required");
        return ExitCode::from(2);
    };
    let name = opt_value(rest, "name").unwrap_or_else(|| id.clone());
    let mode = opt_value(rest, "mode")
        .and_then(|m| SpaceMode::parse(&m))
        .unwrap_or(SpaceMode::Curated);
    match store.create_space(&id, &name, mode) {
        Ok(_) => {
            println!("Created space '{id}' ({name}, mode: {})", mode.as_str());
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent space create: {e}");
            ExitCode::from(1)
        }
    }
}

fn space_member_cli(store: &SpacesStore, rest: &[String]) -> ExitCode {
    let (Some(space), Some(agent)) = (
        opt_value(rest, "space"),
        opt_value(rest, "bot").or_else(|| opt_value(rest, "agent")),
    ) else {
        eprintln!("persistent space member: --space and --bot are required");
        return ExitCode::from(2);
    };
    if has_flag(rest, "remove") {
        return match store.set_member(&space, &agent, None) {
            Ok(_) => {
                println!("Removed '{agent}' from space '{space}'");
                ExitCode::SUCCESS
            }
            Err(e) => {
                eprintln!("persistent space member: {e}");
                ExitCode::from(1)
            }
        };
    }
    let read = opt_value(rest, "read").and_then(|v| v.parse::<u8>().ok()).unwrap_or(2);
    let contribute = opt_value(rest, "contribute").and_then(|v| v.parse::<u8>().ok()).unwrap_or(2);
    let mode = opt_value(rest, "mode").and_then(|m| SpaceMode::parse(&m));
    match store.set_member(&space, &agent, Some(SpaceMember { read, contribute, mode })) {
        Ok(_) => {
            println!("Updated '{agent}' in '{space}' (read={read}, contribute={contribute})");
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent space member: {e}");
            ExitCode::from(1)
        }
    }
}

fn space_publish_cli(store: &SpacesStore, rest: &[String]) -> ExitCode {
    let (Some(space), Some(agent), Some(text)) = (
        opt_value(rest, "space"),
        opt_value(rest, "bot").or_else(|| opt_value(rest, "agent")),
        opt_value(rest, "text"),
    ) else {
        eprintln!("persistent space publish: --space, --bot, and --text are required");
        return ExitCode::from(2);
    };
    let session_id = opt_value(rest, "session").unwrap_or_else(|| "cli".to_string());
    let kind = opt_value(rest, "kind")
        .and_then(|k| PublicationKind::parse(&k))
        .unwrap_or(PublicationKind::Finding);
    let source = opt_value(rest, "source").unwrap_or_else(|| format!("cli:{}", Utc::now().timestamp_millis()));
    let rev = opt_value(rest, "revision");
    let req = PublishRequest {
        space: &space,
        agent: &agent,
        session_id: &session_id,
        kind,
        text: &text,
        source: &source,
        withheld_secrets: &[],
        edit_revision: rev.as_deref(),
    };
    match store.publish(&req) {
        Ok(p) => {
            if has_flag(rest, "json") {
                print_json(&p);
            } else {
                println!("{} ({}) status={} rev={}", p.id, p.kind, p.status, p.revision);
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent space publish: {e}");
            ExitCode::from(1)
        }
    }
}

fn space_review_cli(store: &SpacesStore, rest: &[String]) -> ExitCode {
    let Some(id) = opt_value(rest, "id") else {
        eprintln!("persistent space review: --id is required");
        return ExitCode::from(2);
    };
    let decision = opt_value(rest, "decision").unwrap_or_else(|| "approve".to_string());
    match store.review(&id, &decision) {
        Ok(p) => {
            if has_flag(rest, "json") {
                print_json(&p);
            } else {
                println!("{} -> {}", p.id, p.status);
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent space review: {e}");
            ExitCode::from(1)
        }
    }
}

fn space_visible_cli(store: &SpacesStore, cfg: &PersistentConfig, rest: &[String]) -> ExitCode {
    let (Some(space), Some(agent)) = (
        opt_value(rest, "space"),
        opt_value(rest, "bot").or_else(|| opt_value(rest, "agent")),
    ) else {
        eprintln!("persistent space visible: --space and --bot are required");
        return ExitCode::from(2);
    };
    match store.visible(cfg, &space, &agent, has_flag(rest, "peers-only")) {
        Ok(items) => {
            if has_flag(rest, "json") {
                print_json(&items);
            } else {
                for p in items {
                    println!("share:{} | {} | {} | {}", p.id, p.agent, p.kind, p.text);
                }
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent space visible: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_search_cli(root: &Path, args: &[String]) -> ExitCode {
    let cfg = match load_config(root) {
        Ok(c) => c,
        Err(e) => {
            eprintln!("persistent search: {e}");
            return ExitCode::from(1);
        }
    };
    let explicit_bot = opt_value(args, "bot");
    let Some(bot) = active_bot(&cfg, explicit_bot.as_deref()) else {
        eprintln!("persistent search: no active bot configured");
        return ExitCode::from(1);
    };
    let query = opt_value(args, "query")
        .or_else(|| args.first().filter(|a| !a.starts_with('-')).cloned())
        .unwrap_or_default();
    let limit = opt_value(args, "limit").and_then(|v| v.parse::<usize>().ok()).unwrap_or(10);
    let lib = Library::new(resolve_library_root(root, &cfg), resolve_state_root(root, &cfg));
    let db_path = resolve_state_root(root, &cfg).join(format!("{}.sqlite", bot.id));
    let brain_cfg = bot.effective_brain(&cfg.brain);
    let embedder_owned = has_flag(args, "embed")
        .then(|| brain_cfg.embed_model.as_deref().map(OmpWorkerEmbedder::for_omp))
        .flatten();
    let embedder_ref: Option<&dyn Embedder> = embedder_owned.as_ref().map(|e| e as &dyn Embedder);

    let mut idx = match BrainIndex::open(&db_path) {
        Ok(i) => i,
        Err(e) => {
            eprintln!("persistent search: {e}");
            return ExitCode::from(1);
        }
    };
    let _ = idx.sync_library(&lib, bot.folder_name(), &[], embedder_ref);
    let project = opt_value(args, "project").or_else(|| bot.default_project.clone());
    let req = SearchRequest {
        query: &query,
        project: project.as_deref(),
        limit,
        auto_recall: has_flag(args, "auto"),
        include_history: has_flag(args, "history"),
        settings: &brain_cfg,
        embedder: embedder_ref,
    };
    match idx.search(&lib, &req) {
        Ok(bundle) => {
            if has_flag(args, "json") {
                print_json(&bundle);
            } else {
                println!("{}", format_bundle_for_prompt(&bundle));
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent search: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_recall_cli(root: &Path, args: &[String]) -> ExitCode {
    let Some(reference) = opt_value(args, "ref")
        .or_else(|| args.first().filter(|a| !a.starts_with('-')).cloned())
    else {
        eprintln!("persistent recall: --ref is required (t:<id>, a:<id>, w:<ts36>, share:<id>, or note path)");
        return ExitCode::from(2);
    };
    let cfg = load_config(root).unwrap_or_default();
    if let Some(pub_id) = reference.strip_prefix("share:") {
        let space = opt_value(args, "space").or(cfg.default_space.clone()).unwrap_or_default();
        let explicit_bot = opt_value(args, "bot");
        let agent = active_bot(&cfg, explicit_bot.as_deref()).map(|b| b.id.clone()).unwrap_or_default();
        let store = SpacesStore::new(&resolve_state_root(root, &cfg));
        return match store.recall_by_id(&cfg, &space, &agent, pub_id) {
            Ok(Some(item)) => {
                if has_flag(args, "json") {
                    print_json(&item);
                } else {
                    println!("[share:{} by {} ({})]\n{}", item.id, item.agent, item.kind, item.text);
                }
                ExitCode::SUCCESS
            }
            Ok(None) => {
                eprintln!("persistent recall: shared item '{pub_id}' not visible or not found");
                ExitCode::from(1)
            }
            Err(e) => {
                eprintln!("persistent recall: {e}");
                ExitCode::from(1)
            }
        };
    }

    if reference.starts_with("t:") || reference.starts_with("a:") || reference.starts_with("w:") {
        let Some(sess_file) = opt_value(args, "session") else {
            eprintln!("persistent recall: --session <file.jsonl> is required for cut pointers");
            return ExitCode::from(2);
        };
        let Ok(raw) = fs::read_to_string(&sess_file) else {
            eprintln!("persistent recall: failed to read {sess_file}");
            return ExitCode::from(1);
        };
        let (entries, _) = parse_session_jsonl(&raw);
        return match find_by_pointer(&entries, &reference) {
            Some(hit) => {
                if has_flag(args, "json") {
                    print_json(&hit);
                } else {
                    println!("# {}\n{}", hit.title, hit.text);
                }
                ExitCode::SUCCESS
            }
            None => {
                eprintln!("persistent recall: pointer '{reference}' not found");
                ExitCode::from(1)
            }
        };
    }

    let lib = Library::new(resolve_library_root(root, &cfg), resolve_state_root(root, &cfg));
    match lib.read_doc(&reference) {
        Some(doc) => {
            if has_flag(args, "json") {
                print_json(&doc);
            } else {
                println!("{}", doc.body);
            }
            ExitCode::SUCCESS
        }
        None => {
            eprintln!("persistent recall: note '{reference}' not found");
            ExitCode::from(1)
        }
    }
}

fn run_remember_cli(root: &Path, args: &[String]) -> ExitCode {
    let cfg = match load_config(root) {
        Ok(c) => c,
        Err(e) => {
            eprintln!("persistent remember: {e}");
            return ExitCode::from(1);
        }
    };
    let explicit_bot = opt_value(args, "bot");
    let Some(bot) = active_bot(&cfg, explicit_bot.as_deref()) else {
        eprintln!("persistent remember: no active bot configured");
        return ExitCode::from(1);
    };
    let Some(text) = opt_value(args, "text") else {
        eprintln!("persistent remember: --text is required");
        return ExitCode::from(2);
    };
    let kind = opt_value(args, "kind").and_then(|k| MemoryKind::parse(&k)).unwrap_or(MemoryKind::Decision);
    let why = opt_value(args, "why");
    let scope = opt_value(args, "scope").unwrap_or_else(|| {
        bot.default_project
            .as_deref()
            .map(|p| format!("project:{p}"))
            .unwrap_or_else(|| "all".to_string())
    });
    let supersedes: Vec<String> = opt_value(args, "supersedes")
        .into_iter()
        .filter(|s| !s.trim().is_empty())
        .collect();
    let lib = Library::new(resolve_library_root(root, &cfg), resolve_state_root(root, &cfg));
    let store = MemoryStore::new(&lib, bot.folder_name());
    match store.create(&text, why.as_deref(), kind, MemoryBasis::OwnerExplicit, &scope, Vec::new(), Vec::new(), None, supersedes) {
        Ok(note) => {
            let db_path = resolve_state_root(root, &cfg).join(format!("{}.sqlite", bot.id));
            if let Ok(mut idx) = BrainIndex::open(&db_path) {
                let _ = idx.sync_library(&lib, bot.folder_name(), &[], None);
            }
            if has_flag(args, "json") {
                print_json(&note);
            } else {
                println!("Remembered {} ({}) -> {}", note.front_matter.id, note.front_matter.state.as_str(), note.rel_path);
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent remember: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_update_cli(root: &Path, args: &[String]) -> ExitCode {
    let cfg = match load_config(root) {
        Ok(c) => c,
        Err(e) => {
            eprintln!("persistent update: {e}");
            return ExitCode::from(1);
        }
    };
    let explicit_bot = opt_value(args, "bot");
    let Some(bot) = active_bot(&cfg, explicit_bot.as_deref()) else {
        eprintln!("persistent update: no active bot configured");
        return ExitCode::from(1);
    };
    let (Some(id), Some(state)) = (
        opt_value(args, "id"),
        opt_value(args, "state").and_then(|s| MemoryState::parse(&s)),
    ) else {
        eprintln!("persistent update: --id and valid --state are required");
        return ExitCode::from(2);
    };
    let lib = Library::new(resolve_library_root(root, &cfg), resolve_state_root(root, &cfg));
    let store = MemoryStore::new(&lib, bot.folder_name());
    match store.set_state(&id, state, has_flag(args, "confirm")) {
        Ok(note) => {
            if has_flag(args, "json") {
                print_json(&note);
            } else {
                println!("Updated {} -> {}", note.front_matter.id, note.front_matter.state.as_str());
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("persistent update: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_observe_cli(root: &Path, args: &[String]) -> ExitCode {
    let cfg = match load_config(root) {
        Ok(c) => c,
        Err(e) => {
            eprintln!("persistent observe: {e}");
            return ExitCode::from(1);
        }
    };
    let explicit_bot = opt_value(args, "bot");
    let Some(bot) = active_bot(&cfg, explicit_bot.as_deref()) else {
        eprintln!("persistent observe: no active bot configured");
        return ExitCode::from(1);
    };
    let Some(sess_file) = opt_value(args, "session") else {
        eprintln!("persistent observe: --session <file.jsonl> is required");
        return ExitCode::from(2);
    };
    let Ok(raw) = fs::read_to_string(&sess_file) else {
        eprintln!("persistent observe: failed to read {sess_file}");
        return ExitCode::from(1);
    };
    let (entries, _) = parse_session_jsonl(&raw);
    let session_id = opt_value(args, "session-id").unwrap_or_else(|| {
        Path::new(&sess_file)
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("session")
            .to_string()
    });
    let obs_cfg = bot.effective_observer(&cfg.observer);
    let state_root = resolve_state_root(root, &cfg);
    let lib = Library::new(resolve_library_root(root, &cfg), state_root.clone());
    let obs = Observer::new(&lib, bot.folder_name(), state_root.join(format!("{}-observer.json", bot.id)), obs_cfg.clone());
    let now = Utc::now();
    if has_flag(args, "if-due") {
        let trigger = opt_value(args, "trigger").unwrap_or_else(|| "turn".to_string());
        let now_ms = now.timestamp_millis() as f64;
        let idle_ms = (obs_cfg.idle_minutes as f64 + 1.0) * 60_000.0;
        let last_activity_ms = if trigger == "pre-cut" || trigger == "shutdown" {
            now_ms - idle_ms
        } else {
            now_ms
        };
        if !obs.is_due(&session_id, &entries, last_activity_ms, now_ms) {
            if has_flag(args, "json") {
                print_json(&json!({ "skipped": true, "reason": "not_due", "trigger": trigger }));
            }
            return ExitCode::SUCCESS;
        }
    }
    let caller = OmpSubprocessCaller::new(&obs_cfg.model);
    let proj = opt_value(args, "project").or_else(|| bot.default_project.clone());
    let report = obs.run(&caller, &session_id, &entries, proj.as_deref(), Some(root), now);
    print_json(&report);
    ExitCode::SUCCESS
}

fn run_launch_cli(root: &Path, args: &[String]) -> ExitCode {
    let explicit_bot = opt_value(args, "bot");
    let explicit_space = opt_value(args, "space");
    let extra: Vec<String> = args
        .iter()
        .position(|a| a == "--")
        .map(|idx| args[idx + 1..].to_vec())
        .unwrap_or_default();
    let plan = match resolve_bot_launch_plan(root, explicit_bot.as_deref(), explicit_space.as_deref(), &extra) {
        Ok(p) => p,
        Err(e) => {
            eprintln!("persistent run: {e}");
            return ExitCode::from(1);
        }
    };
    if has_flag(args, "dry-run") {
        if has_flag(args, "json") {
            print_json(&plan);
        } else {
            println!(
                "Bot {} ({}) -> omp {}",
                plan["bot"].as_str().unwrap_or(""),
                plan["preset"].as_str().unwrap_or(""),
                plan["args"]
                    .as_array()
                    .map(|a| a.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(" "))
                    .unwrap_or_default()
            );
        }
        return ExitCode::SUCCESS;
    }
    let mut cmd = std::process::Command::new("omp");
    cmd.current_dir(root);
    if let Some(arg_arr) = plan["args"].as_array() {
        for a in arg_arr.iter().filter_map(Value::as_str) {
            cmd.arg(a);
        }
    }
    if let Some(env_obj) = plan["env"].as_object() {
        for (k, v) in env_obj {
            if let Some(s) = v.as_str() {
                cmd.env(k, s);
            }
        }
    }
    match cmd.status() {
        Ok(st) => ExitCode::from(st.code().unwrap_or(1) as u8),
        Err(e) => {
            eprintln!("persistent run: failed to launch omp: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_replay_cli(root: &Path, args: &[String]) -> ExitCode {
    let Some(file) = opt_value(args, "session").or_else(|| args.first().filter(|a| !a.starts_with('-')).cloned()) else {
        eprintln!("persistent replay: <session.jsonl> is required");
        return ExitCode::from(2);
    };
    let raw = match fs::read_to_string(&file) {
        Ok(s) => s,
        Err(e) => {
            eprintln!("persistent replay: read {file}: {e}");
            return ExitCode::from(1);
        }
    };
    let mut settings = load_config(root).map(|c| c.context).unwrap_or_default();
    if let Some(bt) = opt_value(args, "batch-tokens").and_then(|v| v.parse::<usize>().ok()) {
        settings.batch_tokens = bt;
    }
    if let Some(kt) = opt_value(args, "keep-tail-tokens").and_then(|v| v.parse::<usize>().ok()) {
        settings.keep_tail_tokens = kt;
    }
    let report = replay_session_jsonl(&raw, &settings, ReplayPrices::default());
    if has_flag(args, "json") {
        print_json(&report);
    } else {
        println!(
            "Replay ({} requests, fitted {:.2} chars/tok, {:.0} overhead tok)\n\
             Baseline : ${:.2} | max_ctx={} | final_ctx={} | reads={} | writes={}\n\
             Engine   : ${:.2} ({:+.1}%) | max_ctx={} ({:+.1}%) | final_ctx={} | cuts={} (cold={}) | breaks={}",
            report.requests, report.chars_per_token, report.overhead_tokens,
            report.baseline.cost_usd, report.baseline.max_context, report.baseline.final_context,
            report.baseline.reads, report.baseline.writes,
            report.engine.cost_usd, -report.cost_savings_pct,
            report.engine.max_context, -report.max_context_reduction_pct,
            report.engine.final_context, report.engine.cuts, report.engine.cold_cuts, report.engine.breaks,
        );
    }
    ExitCode::SUCCESS
}

fn run_tern_plugin_export(root: &Path, args: &[String]) -> ExitCode {
    let Some(dest_arg) = args.first().filter(|a| !a.starts_with('-')) else {
        eprintln!("persistent tern-plugin: <DEST_DIR> is required");
        return ExitCode::from(2);
    };
    let pkg_root = opt_value(args, "pkg-root").map(PathBuf::from).unwrap_or_else(|| root.to_path_buf());
    let src_dir = pkg_root.join("plugins").join("tern-persistent-mode");
    if !src_dir.is_dir() {
        eprintln!("persistent tern-plugin: source plugin directory not found at {}", src_dir.display());
        return ExitCode::from(1);
    }
    let dst_dir = PathBuf::from(dest_arg).join("deepmodebot-citadel");
    if let Err(e) = fs::create_dir_all(&dst_dir) {
        eprintln!("persistent tern-plugin: mkdir {}: {e}", dst_dir.display());
        return ExitCode::from(1);
    }
    let Ok(entries) = fs::read_dir(&src_dir) else {
        eprintln!("persistent tern-plugin: read_dir {}", src_dir.display());
        return ExitCode::from(1);
    };
    let mut copied = 0usize;
    for entry in entries.flatten() {
        let p = entry.path();
        if p.is_file() {
            if let Some(name) = p.file_name() {
                if let Err(e) = fs::copy(&p, dst_dir.join(name)) {
                    eprintln!("persistent tern-plugin: copy {}: {e}", p.display());
                    return ExitCode::from(1);
                }
                copied += 1;
            }
        }
    }
    println!("Exported Red Citadel Tern plugin ({copied} files) to {}", dst_dir.display());
    ExitCode::SUCCESS
}

#[cfg(test)]
mod tests {
    use super::*;
    use brain::{parse_temporal_window, rerank_model_problems, Embedder, SearchRequest};
    use chrono::NaiveDate;
    use config::{BrainSettings, ContextSettings, ObserverSettings, RerankSettings};
    use context_engine::{
        build_fold, decide_cut, find_by_pointer, project_view, replay_session_jsonl, CutReason,
        ReplayPrices,
    };
    use library::{check_git_facts, extract_wikilinks, Library, MemoryBasis, MemoryKind, MemoryState, MemoryStore};
    use observer::{parse_observer_output, redact_secrets, Observer, ObserverCaller};
    use spaces::{is_share_eligible, PublicationKind, PublishRequest, SpaceMember, SpacesStore};
    use std::process::Command;

    fn mk_tmp(tag: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "dmb-persistent-{tag}-{}-{}",
            std::process::id(),
            dmb_core::crypto::random_hex(6)
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    struct DeterministicEmbedder;
    impl Embedder for DeterministicEmbedder {
        fn model(&self) -> &str {
            "fake-bge-v1.5"
        }
        fn embed(&self, texts: &[String], _role: &str) -> Option<Vec<Vec<f32>>> {
            Some(
                texts
                    .iter()
                    .map(|t| {
                        let low = t.to_ascii_lowercase();
                        let v0 = if low.contains("kerberos") || low.contains("ticket") || low.contains("adcs") { 1.0 } else { 0.0 };
                        let v1 = if low.contains("sqlite") || low.contains("fts5") || low.contains("cache") { 1.0 } else { 0.0 };
                        let v2 = if low.contains("ssrf") || low.contains("metadata") || low.contains("imds") { 1.0 } else { 0.0 };
                        vec![v0, v1, v2, 0.1]
                    })
                    .collect(),
            )
        }
    }

    struct FakeObserverCaller {
        reply: String,
    }
    impl ObserverCaller for FakeObserverCaller {
        fn complete(&self, _system: &str, _user: &str) -> Result<(String, f64), String> {
            Ok((self.reply.clone(), 0.002))
        }
    }

    #[test]
    fn persistent_memory_lifecycle_owner_wins_supersedes_and_doc_staleness() {
        let root = mk_tmp("lifecycle");
        let lib = Library::new(root.join("lib"), root.join("state"));
        lib.ensure_scaffold("red-commander", "Commander", "# Commander\n", &["citadel".into()]).unwrap();
        let store = MemoryStore::new(&lib, "red-commander");

        let doc_file = root.join("ROE.md");
        fs::write(&doc_file, "Scope: 10.10.0.0/24 only.\n").unwrap();
        let doc_hash = dmb_core::crypto::sha256_file(&doc_file).unwrap();

        let first = store
            .create(
                "Target scope is strictly 10.10.0.0/24",
                Some("Authorized ROE"),
                MemoryKind::Decision,
                MemoryBasis::OwnerExplicit,
                "project:citadel",
                vec![format!("doc:ROE.md@sha256:{}", &doc_hash[..16])],
                vec!["[[red-recon]]".into()],
                Some("stay inside 10.10.0.0/24".into()),
                Vec::new(),
            )
            .unwrap();
        assert_eq!(first.front_matter.state, MemoryState::Active);

        let abs = lib.abs_path(&first.rel_path);
        let edited = format!("{}\nOwner amendment: exclude 10.10.0.1.\n", fs::read_to_string(&abs).unwrap());
        fs::write(&abs, &edited).unwrap();
        assert!(lib.is_owner_edited(&first.rel_path));
        assert!(lib.write_agent_file(&first.rel_path, "clobbered", false).is_err());

        let second = store
            .create(
                "Use cross-family reviewer for exploit reports",
                Some("Avoid blind spots"),
                MemoryKind::Decision,
                MemoryBasis::OwnerExplicit,
                "project:citadel",
                vec![format!("doc:ROE.md@sha256:{}", &doc_hash[..16])],
                Vec::new(),
                None,
                Vec::new(),
            )
            .unwrap();
        fs::write(&doc_file, "Scope: 10.10.0.0/24 and staging.local.\n").unwrap();
        let stale = store.check_doc_freshness(&root);
        assert!(stale.contains(&second.front_matter.id));
        assert_eq!(
            store.find_by_id_or_slug(&second.front_matter.id).unwrap().front_matter.state,
            MemoryState::Unsupported
        );

        let third = store
            .create(
                "Always require dual-signoff before lateral movement",
                Some("Updated ROE"),
                MemoryKind::Decision,
                MemoryBasis::OwnerExplicit,
                "project:citadel",
                Vec::new(),
                Vec::new(),
                None,
                vec![second.front_matter.id.clone()],
            )
            .unwrap();
        assert_eq!(third.front_matter.state, MemoryState::Active);
        assert_eq!(
            store.find_by_id_or_slug(&second.front_matter.id).unwrap().front_matter.state,
            MemoryState::Superseded
        );
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn persistent_hybrid_brain_fts_trigram_embeddings_wikilink_graph_temporal_and_rerank_fallback() {
        let root = mk_tmp("brain");
        let lib = Library::new(root.join("lib"), root.join("state"));
        lib.ensure_scaffold("red-recon", "Recon", "# Recon\n", &["alpha".into(), "beta".into()]).unwrap();
        let store = MemoryStore::new(&lib, "red-recon");
        let embedder = DeterministicEmbedder;

        store
            .create(
                "Found CVE-2026-4419 in auth proxy leading to [[imds-pivot]]",
                Some("SSRF vector confirmed"),
                MemoryKind::Finding,
                MemoryBasis::OwnerExplicit,
                "project:alpha",
                Vec::new(),
                vec!["[[imds-pivot]]".into()],
                None,
                Vec::new(),
            )
            .unwrap();
        lib.write_agent_file(
            "red-recon/Projects/alpha/imds-pivot.md",
            "# IMDS Pivot\n\nMetadata endpoint 169.254.169.254 returns temporary IAM tokens.\n",
            true,
        )
        .unwrap();
        store
            .create(
                "Kerberos delegation ticket abuse in ADCS template ESC1",
                Some("Domain escalation"),
                MemoryKind::Ttp,
                MemoryBasis::OwnerExplicit,
                "project:alpha",
                Vec::new(),
                Vec::new(),
                None,
                Vec::new(),
            )
            .unwrap();
        store
            .create(
                "CVE-2026-4419 beta-only isolated secret finding",
                None,
                MemoryKind::Finding,
                MemoryBasis::OwnerExplicit,
                "project:beta",
                Vec::new(),
                Vec::new(),
                None,
                Vec::new(),
            )
            .unwrap();

        let mut idx = BrainIndex::open(&root.join("state/red-recon.sqlite")).unwrap();
        let synced = idx.sync_library(&lib, "red-recon", &[], Some(&embedder)).unwrap();
        assert!(synced >= 4);
        assert!(idx.stats().unwrap().vectors >= 4);
        assert!(idx.stats().unwrap().links >= 1);

        let settings = BrainSettings {
            embed_model: Some("fake-bge-v1.5".into()),
            temporal: true,
            rerank: RerankSettings {
                enabled: true,
                model_dir: Some(root.join("missing-reranker").to_string_lossy().to_string()),
                worker_cmd: Some(vec!["nonexistent-reranker-bin".into()]),
                ..RerankSettings::default()
            },
            ..BrainSettings::default()
        };

        let bundle = idx
            .search(
                &lib,
                &SearchRequest {
                    query: "CVE-2026-4419",
                    project: Some("alpha"),
                    limit: 10,
                    auto_recall: false,
                    include_history: false,
                    settings: &settings,
                    embedder: Some(&embedder),
                },
            )
            .unwrap();
        assert!(!bundle.hits.is_empty());
        assert!(!bundle.used_reranker);
        assert!(bundle.hits.iter().all(|h| !h.excerpt.contains("beta-only")));
        assert!(bundle.hits.iter().any(|h| h.path.ends_with("imds-pivot.md") && h.hop == 1));

        let vec_bundle = idx
            .search(
                &lib,
                &SearchRequest {
                    query: "kerberos ticket",
                    project: Some("alpha"),
                    limit: 5,
                    auto_recall: false,
                    include_history: false,
                    settings: &settings,
                    embedder: Some(&embedder),
                },
            )
            .unwrap();
        assert!(vec_bundle.used_embeddings);
        assert!(vec_bundle.hits.iter().any(|h| h.excerpt.contains("ESC1")));

        let ack = idx
            .search(
                &lib,
                &SearchRequest {
                    query: "thanks!",
                    project: Some("alpha"),
                    limit: 5,
                    auto_recall: true,
                    include_history: false,
                    settings: &settings,
                    embedder: Some(&embedder),
                },
            )
            .unwrap();
        assert!(ack.hits.is_empty());

        let today = NaiveDate::from_ymd_opt(2026, 12, 21).unwrap();
        assert_eq!(parse_temporal_window("what did we find yesterday?", today), Some(("2026-12-20".into(), "2026-12-20".into())));
        assert_eq!(parse_temporal_window("findings between 2026-11-01 and 2026-11-15", today), Some(("2026-11-01".into(), "2026-11-15".into())));
        assert!(!rerank_model_problems(&root.join("missing-reranker"), true).is_empty());
        assert_eq!(extract_wikilinks("Link [[Target A|alias]] and [[Target B#sec]]"), vec!["Target A".to_string(), "Target B".to_string()]);
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn persistent_git_facts_detects_real_commit_and_flags_contradicted_claims() {
        let root = mk_tmp("gitfacts");
        assert!(Command::new("git").args(["init", "-q"]).current_dir(&root).status().unwrap().success());
        assert!(Command::new("git").args(["config", "user.email", "test@citadel.local"]).current_dir(&root).status().unwrap().success());
        assert!(Command::new("git").args(["config", "user.name", "Citadel Test"]).current_dir(&root).status().unwrap().success());
        fs::write(root.join("a.txt"), "v1\n").unwrap();
        assert!(Command::new("git").args(["add", "a.txt"]).current_dir(&root).status().unwrap().success());
        assert!(Command::new("git").args(["commit", "-q", "-m", "c1"]).current_dir(&root).status().unwrap().success());
        let sha1 = String::from_utf8(Command::new("git").args(["rev-parse", "HEAD"]).current_dir(&root).output().unwrap().stdout).unwrap().trim().to_string();
        assert!(Command::new("git").args(["update-ref", "refs/remotes/origin/main", &sha1]).current_dir(&root).status().unwrap().success());
        fs::write(root.join("a.txt"), "v2\n").unwrap();
        assert!(Command::new("git").args(["commit", "-q", "-am", "c2"]).current_dir(&root).status().unwrap().success());
        let sha2 = String::from_utf8(Command::new("git").args(["rev-parse", "HEAD"]).current_dir(&root).output().unwrap().stdout).unwrap().trim().to_string();

        let active_work = format!("- Item 1: {} pushed to origin/main\n- Item 2: {} unpushed on origin/main\n- Item 3: deadbeef01 missing\n", &sha2[..10], &sha1[..10]);
        let report = check_git_facts(&active_work, Some(&root), Utc::now());
        assert!(report.checked);
        assert_eq!(report.shas_checked, 3);
        assert_eq!(report.contradictions, 2);
        assert!(report.text.contains("deadbeef01: not found in clone"));
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn context_engine_monotonic_cuts_recall_pointers_fold_and_replay_savings() {
        let mut settings = ContextSettings::default();
        settings.batch_tokens = 2_000;
        settings.keep_tail_tokens = 600;
        settings.keep_turns = 1;
        settings.min_mask_chars = 200;
        settings.arg_max_chars = 300;

        let big_output = "X".repeat(8_000);
        let big_arg = "A".repeat(2_000);
        let mut messages = Vec::new();
        let mut entries = Vec::new();
        let mut ts = 1_700_000_000_000.0;

        for turn in 0..8 {
            ts += 10_000.0;
            let user = json!({ "role": "user", "content": format!("Investigate target step {turn}"), "timestamp": ts });
            messages.push(user.clone());
            entries.push(json!({"type": "message", "id": format!("u{turn}"), "message": user}));
            ts += 1_000.0;
            let call_id = format!("call_step_{turn:04}");
            let asst = json!({
                "role": "assistant",
                "content": [
                    {"type": "thinking", "thinking": "T".repeat(1_500)},
                    {"type": "text", "text": format!("Running scan {turn}")},
                    {"type": "toolCall", "id": call_id, "name": "bash", "arguments": {"command": big_arg}},
                ],
                "usage": {"input": 500, "cacheRead": (turn as u64) * 5_000, "cacheWrite": 6_000},
                "timestamp": ts,
            });
            messages.push(asst.clone());
            entries.push(json!({"type": "message", "id": format!("a{turn}"), "message": asst}));
            ts += 1_000.0;
            let tr = json!({
                "role": "toolResult",
                "toolCallId": format!("call_step_{turn:04}"),
                "toolName": "bash",
                "content": [{"type": "text", "text": format!("STEP-{turn}: {big_output}")}],
                "timestamp": ts,
            });
            messages.push(tr.clone());
            entries.push(json!({"type": "message", "id": format!("t{turn}"), "message": tr}));
        }

        let mut cut = decide_cut(&messages, None, &settings, ts + 2_000.0).expect("should cut");
        assert_eq!(cut.reason, CutReason::Batch);
        cut.handoff = Some("## Active work\n- Scanning target".to_string());

        let view = project_view(&messages, Some(&cut), &settings);
        assert!(view.masked > 0);
        assert!(view.saved_chars > 20_000);
        assert_eq!(view.messages[0].get("content").and_then(Value::as_str), Some("Investigate target step 0"));
        assert!(view.messages.iter().any(|m| m.get("customType").and_then(Value::as_str) == Some(context_engine::HANDOFF_TYPE)));

        let key0 = context_engine::id_key("call_step_0000");
        assert!(find_by_pointer(&entries, &format!("t:{key0}")).unwrap().text.starts_with("STEP-0: XXXX"));
        assert!(find_by_pointer(&entries, &format!("a:{key0}")).unwrap().text.contains("AAAA"));

        let fold = build_fold("u7", 180_000, "## Active work\n- Recon complete", Some("2026-12-21T07:00:00Z"), Some("2026-12-21T08:00:00Z"));
        assert!(fold.summary.contains("Folded span: 2026-12-21 07:00 UTC to 2026-12-21 08:00 UTC."));
        assert_eq!(fold.details["deepmodebotPersistent"]["zeroLlm"], true);

        let jsonl = entries.iter().map(|e| serde_json::to_string(e).unwrap()).collect::<Vec<_>>().join("\n");
        let report = replay_session_jsonl(&jsonl, &settings, ReplayPrices::default());
        assert_eq!(report.requests, 8);
        assert!(report.engine.cuts >= 1);
        assert!(report.engine.max_context < report.baseline.max_context);
        assert!(report.engine.cost_usd < report.baseline.cost_usd);
    }

    #[test]
    fn spaces_permissions_approval_opsec_filter_and_observer_roundtrip() {
        let root = mk_tmp("spaces");
        let init = init_persistent_mode(&root, true, Some("citadel-ops")).unwrap();
        assert_eq!(init.bots.len(), 5);
        assert_eq!(init.space_id, "red-citadel");

        let cfg = load_config(&root).unwrap();
        let store = SpacesStore::new(&init.state_root);

        assert!(!is_share_eligible("Bearer sk-abcdefghijklmnopqrstuvwx", &[]));
        assert!(!is_share_eligible("db_host=10.0.0.5", &[]));
        assert!(is_share_eligible("Validated auth bypass rate n=1000, p=0.05 across staging.", &[]));

        let pub1 = store
            .publish(&PublishRequest {
                space: "red-citadel",
                agent: "red-recon",
                session_id: "sess-1",
                kind: PublicationKind::Finding,
                text: "Exposed admin endpoint /internal/health leaks internal service graph.",
                source: "entry:e1",
                withheld_secrets: &[],
                edit_revision: None,
            })
            .unwrap();
        assert_eq!(pub1.status, "pending");
        assert!(store.visible(&cfg, "red-citadel", "red-exploit", true).unwrap().is_empty());

        let approved = store.review(&pub1.id, "approve").unwrap();
        assert_eq!(approved.status, "published");
        assert_eq!(store.visible(&cfg, "red-citadel", "red-exploit", true).unwrap().len(), 1);

        let edited = store
            .publish(&PublishRequest {
                space: "red-citadel",
                agent: "red-recon",
                session_id: "sess-1",
                kind: PublicationKind::Finding,
                text: "Exposed /internal/health leaks service graph on port 8443.",
                source: "entry:e1",
                withheld_secrets: &[],
                edit_revision: Some(&approved.revision),
            })
            .unwrap();
        assert_eq!(edited.status, "pending");
        assert_eq!(store.finding_history(&edited).unwrap().len(), 1);

        let _ = store.review(&edited.id, "approve").unwrap();
        store.set_member("red-citadel", "red-recon", Some(SpaceMember { read: 2, contribute: 1, mode: None })).unwrap();
        assert!(store.visible(&cfg, "red-citadel", "red-exploit", true).unwrap().is_empty());

        let lib = Library::new(init.library_root, init.state_root.clone());
        let obs = Observer::new(&lib, "red-commander", init.state_root.join("commander-obs.json"), ObserverSettings { min_new_tokens: 10, ..ObserverSettings::default() });
        let entries = vec![
            json!({ "type": "message", "id": "e1", "message": {"role": "user", "content": "Map the staging gateway routes and verify auth middleware."} }),
            json!({ "type": "message", "id": "e2", "message": {"role": "assistant", "content": [{"type": "text", "text": "Mapped gateway routes and verified auth middleware bypass."}]} }),
        ];
        let fake_reply = json!({
            "sessionTitle": "Staging Gateway Recon",
            "summary": "Mapped staging gateway routes and verified auth middleware.",
            "observations": [{"priority": "high", "text": "Gateway skips auth on /internal/health"}],
            "openThreads": ["Verify mTLS enforcement on /internal/metrics"],
            "activeWork": [{"item": "Staging gateway audit", "status": "verifying", "checkout": "feat/gateway-fix", "sha": "abc1234", "evidence": "curl -i /internal/health -> 200", "nextGate": "purple-reviewer patch check"}],
            "decisions": [{"statement": "Block /internal/* at ingress", "reason": "Defense in depth", "entryId": "e2"}],
            "memoryCandidates": [{"kind": "finding", "statement": "Staging gateway exposes /internal/health without authentication", "reason": "Confirmed during recon", "quote": "verify auth middleware", "entryId": "e1", "about": ["[[staging-gateway]]"]}],
            "awareness": [{"kind": "Working", "text": "Mapped gateway routes and verified auth middleware", "entryId": "e2"}]
        })
        .to_string();
        assert!(parse_observer_output(&fake_reply).is_ok());
        assert_eq!(redact_secrets("Bearer sk-1234567890abcdef1234"), "Bearer [REDACTED]");

        let caller = FakeObserverCaller { reply: fake_reply };
        let run = obs.run(&caller, "sess-cmd-1", &entries, Some("citadel-ops"), None, Utc::now());
        assert!(run.ran);
        assert_eq!(run.candidates, 1);
        assert!(run.awareness.as_deref().is_some_and(|a| a.contains("Mapped gateway routes")));
        assert!(lib.read_doc(&Library::active_work_rel("red-commander", Some("citadel-ops"))).is_some());
        assert!(lib.read_doc(&Library::open_threads_rel("red-commander", Some("citadel-ops"))).is_some());
        assert!(!obs.run(&caller, "sess-cmd-1", &entries, Some("citadel-ops"), None, Utc::now()).ran);

        let _ = fs::remove_dir_all(&root);
    }
}
