use dmb_studio::cli_runner::RouteContext;
use std::path::Path;

pub const BIN_ALIASES: &[&str] = &[
    "dmb",
    "deepmode",
    "deepmodebot",
    "dmb-gate",
    "dmb-net",
    "dmb-studio",
];

const KNOWN_SUBCOMMANDS: &[&str] = &[
    "-V",
    "--version",
    "version",
    "-h",
    "--help",
    "help",
    "start",
    "note",
    "prove",
    "compact",
    "watch-pr",
    "checkpoint",
    "resume",
    "research",
    "setup",
    "init",
    "gate",
    "sim",
    "rules",
    "spec",
    "spec-rubric",
    "quality",
    "codequality",
    "code-quality",
    "map",
    "workspace-map",
    "memory",
    "project-memory",
    "project-setup",
    "model-setup",
    "hook",
    "mcp",
    "net",
    "studio",
    "serve",
    "providers",
    "harnesses",
    "run",
    "status",
    "attach",
    "threads",
    "cancel",
    "autostart",
    "env",
    "autoroute",
    "self-grill",
    "grill",
    "prompt",
    "quota",
    "trace-audit",
    "tournament",
    "loop",
    "improve-loop",
    "plan",
    "e2e",
    "verify-proof",
    "proof",
    "gen-ui",
    "pr-agent",
    "diff-coverage",
    "pr-thread",
    "show-thread",
    "arena-tui",
    "github-app",
    "scrape",
    "yt-meta",
    "yt-enrich",
    "trending",
    "pr-overlap",
    "sync-roadmap",
    "check",
    "eval-routing",
    "whitelabel",
    "llms-full",
    "media",
    "verify-control",
    "dl",
    "check-agy",
    "dev",
    "build-native",
    "update",
    "doctor",
    "uninstall",
];

const RUN_SHORTHAND_FLAGS: &[&str] = &[
    "--harness",
    "-harness",
    "--model",
    "-model",
    "--sandbox",
    "-sandbox",
    "--repo",
    "-repo",
    "--root",
    "--thread",
    "--continue",
    "-c",
    "--route",
    "--no-route",
    "--translate",
    "--no-translate",
    "--force-gates",
    "--max-attempts",
    "--extra-arg",
    "--prompt-file",
    "--stream",
    "--no-stream",
    "--json",
    "-json",
    "--dry-run",
];

#[derive(Debug, PartialEq, Eq)]
pub enum FrontdoorAction {
    Help,
    Subcommand,
    RunShorthand(Vec<String>),
    UnknownSingleToken(String),
}

fn is_run_shorthand_flag(arg: &str) -> bool {
    let key = arg.split_once('=').map_or(arg, |(k, _)| k);
    RUN_SHORTHAND_FLAGS.contains(&key)
}

pub fn resolve_deepmode_frontdoor(args: &[String]) -> FrontdoorAction {
    let Some(first) = args.first() else {
        return FrontdoorAction::Help;
    };
    if KNOWN_SUBCOMMANDS.contains(&first.as_str()) {
        return FrontdoorAction::Subcommand;
    }
    if first == "--" || is_run_shorthand_flag(first) {
        return FrontdoorAction::RunShorthand(args.to_vec());
    }
    if first.starts_with('-') {
        return FrontdoorAction::UnknownSingleToken(first.clone());
    }
    if first.chars().any(char::is_whitespace) || args.len() >= 2 {
        return FrontdoorAction::RunShorthand(args.to_vec());
    }
    FrontdoorAction::UnknownSingleToken(first.clone())
}

// Default to a small scheduling hint. Explicit routing retains the full
// workspace intelligence packet and --no-route passes the prompt through.
fn select_route_callback(explicit_route: bool, head: &[&str]) -> fn(&str, &Path) -> RouteContext {
    let no_tr = head.contains(&"--no-translate");
    let force_tr = head.contains(&"--translate");
    match (explicit_route, no_tr, force_tr) {
        (true, true, _) => build_autoroute_context_no_translate,
        (true, false, true) => build_autoroute_context_force_translate,
        (true, false, false) => build_autoroute_context,
        (false, true, _) => budget_context_no_translate,
        (false, false, true) => budget_context_force_translate,
        (false, false, false) => budget_context,
    }
}

pub fn run_task(args: &[String]) -> std::process::ExitCode {
    let head: Vec<&str> = args
        .iter()
        .take_while(|arg| arg.as_str() != "--")
        .map(String::as_str)
        .collect();
    let explicit_route = head.iter().any(|arg| matches!(*arg, "--route" | "--no-route"));
    let cb = select_route_callback(explicit_route, &head);
    if explicit_route {
        return dmb_studio::cli_runner::run_with_route(args, Some(&cb));
    }
    let mut routed = vec!["--route".to_string()];
    routed.extend_from_slice(args);
    dmb_studio::cli_runner::run_with_route(&routed, Some(&cb))
}

fn maybe_translate_prefix(prompt: &str, repo: &Path, force: bool, disabled: bool) -> Option<String> {
    if disabled {
        return None;
    }
    if !force && !dmb_orchestrate::translator::is_vague_prompt(prompt) {
        return None;
    }
    let req = dmb_orchestrate::translator::TranslateRequest {
        prompt: prompt.to_string(),
        root: Some(repo.to_path_buf()),
        harness: Some("omp".to_string()),
        adapter: Some("harness".to_string()),
        persist_catalog: true,
        ..Default::default()
    };
    dmb_orchestrate::translator::translate_prompt(&req)
        .ok()
        .map(|res| {
            format!(
                "[Deepmode Meta-Prompt Translator: auto-translated vague prompt -> {} ({} unique domain entries)]\n{}",
                res.domain_catalog.primary_domain,
                res.domain_catalog.unique_terms,
                res.translated_prompt
            )
        })
}

fn budget_context_with_mode(prompt: &str, repo: &Path, force: bool, disabled: bool) -> RouteContext {
    let plan = dmb_orchestrate::quota::auto_plan(repo, prompt);
    let mut prefix = budget_hint(&plan);
    if let Some(translated) = maybe_translate_prefix(prompt, repo, force, disabled) {
        prefix = format!("{prefix}\n\n{translated}");
    }
    RouteContext {
        prompt_prefix: prefix,
        ..RouteContext::default()
    }
}

fn budget_context(prompt: &str, repo: &Path) -> RouteContext {
    budget_context_with_mode(prompt, repo, false, false)
}

fn budget_context_force_translate(prompt: &str, repo: &Path) -> RouteContext {
    budget_context_with_mode(prompt, repo, true, false)
}

fn budget_context_no_translate(prompt: &str, repo: &Path) -> RouteContext {
    budget_context_with_mode(prompt, repo, false, true)
}

fn build_autoroute_context_force_translate(prompt: &str, repo_dir: &Path) -> RouteContext {
    build_autoroute_context_with_mode(prompt, repo_dir, true, false)
}

fn build_autoroute_context_no_translate(prompt: &str, repo_dir: &Path) -> RouteContext {
    build_autoroute_context_with_mode(prompt, repo_dir, false, true)
}

pub fn budget_hint(plan: &serde_json::Value) -> String {
    format!("Task budget {}: at most {} subagents, {} reviewers, {} review rounds. {}.",
        plan["budget_mode"].as_str().unwrap_or("inline"),
        plan["max_subagents_per_task"], plan["max_review_subagents"], plan["max_review_rounds"],
        plan["rereview_strategy"].as_str().unwrap_or("Review only changes"))
}

fn append_menu(lines: &mut Vec<String>, menu: &serde_json::Value) {
    for (key, field, limit, label) in [
        ("tier1_core_playbooks", "mode", 10, "Core playbooks"),
        ("tier2_matched_signals", "mode", 8, "Matched signals/techniques"),
    ] {
        let names: Vec<_> = menu[key].as_array().into_iter().flatten()
            .filter_map(|m| m[field].as_str()).take(limit).collect();
        if !names.is_empty() {
            lines.push(format!("{label}: {}", names.join(", ")));
        }
    }
}

pub fn build_autoroute_context(prompt: &str, repo_dir: &Path) -> RouteContext {
    build_autoroute_context_with_mode(prompt, repo_dir, false, false)
}

fn build_autoroute_context_with_mode(
    prompt: &str,
    repo_dir: &Path,
    force_translate: bool,
    disable_translate: bool,
) -> RouteContext {
    let budget = dmb_orchestrate::quota::auto_plan(repo_dir, prompt);
    let read_only = budget["measured_size"] == "none";
    let catalog = dmb_orchestrate::autoroute::discover_live_catalog(Some(repo_dir));
    let skills = dmb_orchestrate::autoroute::detect_expected_reference_skills(
        prompt,
        Some(&catalog.sibling_skills),
    );
    let signals = dmb_orchestrate::autoroute::detect_specialized_signals(prompt);
    let compact_menu =
        (!read_only).then(|| dmb_orchestrate::autoroute::build_compact_menu_packet(prompt, Some(repo_dir)).ok()).flatten();

    let mut lines: Vec<String> = Vec::new();
    lines.push("[Deepmode Route Context]".to_string());
    lines.push(budget_hint(&budget));
    if !skills.is_empty() {
        lines.push(format!(
            "Matched reference skills: {}",
            skills.join(", ")
        ));
    }
    if !signals.is_empty() {
        lines.push(format!("Detected task signals: {}", signals.join(", ")));
    }
    if let Some(ref menu) = compact_menu {
        append_menu(&mut lines, menu);
    }
    let context_limit = if budget["measured_size"] == "L" { 6000 } else { 1400 };
    let workspace_intelligence = if read_only { None } else {
        dmb_state::workspace_map::build_task_intelligence(repo_dir, prompt, context_limit, 2).ok()
    };
    let reasoning_effort = workspace_intelligence.as_ref()
        .and_then(|v| v["reasoning_effort"].as_str()).unwrap_or("medium").to_string();
    if let Some(intel) = &workspace_intelligence {
        lines.push(format!("Pre-edit predicted risk: {}/100 (static estimate).", intel["risk_score"]));
        lines.push(intel["context"].as_str().unwrap_or("").to_string());
        lines.push(format!("Intelligence coverage: {}", intel["coverage"]));
    }
    if !read_only {
        lines.push("Reuse fresh proofs. Verify changed work before concluding.".to_string());
    }
    if let Some(translated) =
        maybe_translate_prefix(prompt, repo_dir, force_translate, disable_translate)
    {
        lines.push(String::new());
        lines.push(translated);
    }

    RouteContext {
        prompt_prefix: lines.join("\n"),
        skills,
        signals,
        compact_menu,
        workspace_intelligence,
        reasoning_effort,
    }
}

pub fn print_deepmode_help() {
    println!(
        "deepmode {} — Guarded multi-harness orchestrator CLI (backed by dmb-studio + your subscription CLIs)\n\n\
         Quick Start:\n\
           deepmode \"<prompt>\"                          Run a guarded turn via agy/claude/codex/omp/direct\n\
           deepmode --route --sandbox worktree \"...\"    Attach autoroute context & isolate in git worktree\n\
           deepmode --continue \"follow-up\"              Continue the latest thread in this repository\n\
           deepmode --dry-run --json \"<prompt>\"         Preview harness, sandbox, thread, and route plan\n\
           deepmode -- \"<single-word-prompt>\"           Pass a single-word prompt explicitly\n\n\
         Lifecycle Commands:\n\
           deepmode run [opts] <prompt>                 Explicit guarded run with streaming stderr updates\n\
           deepmode status [thread-id] [--json]         Cockpit status: harnesses, Studio daemon, threads, gates\n\
           deepmode attach [thread-id] [-f|--prompt ..] Inspect, follow live, or send a follow-up turn\n\
           deepmode threads [list|show|delete] [--json] Manage local durable threads and worktrees\n\
           deepmode cancel <thread-id> [--force-local]  Cancel an active Studio run or recover a stale thread\n\n\
         All `dmb` commands also work under `deepmode` (e.g. `deepmode gate slop`, `deepmode start`, `deepmode setup`).\n\
         Run `dmb --help` for the full 35+ subcommand reference.",
        dmb_core::VERSION
    );
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sv(items: &[&str]) -> Vec<String> {
        items.iter().map(|s| s.to_string()).collect()
    }

    #[test]
    fn frontdoor_routes_known_subcommands_prompts_flags_and_blocks_typos() {
        assert_eq!(resolve_deepmode_frontdoor(&[]), FrontdoorAction::Help);
        assert_eq!(
            resolve_deepmode_frontdoor(&sv(&["status", "--json"])),
            FrontdoorAction::Subcommand
        );
        assert_eq!(
            resolve_deepmode_frontdoor(&sv(&["gate", "slop"])),
            FrontdoorAction::Subcommand
        );
        assert_eq!(
            resolve_deepmode_frontdoor(&sv(&["attach", "abc123", "--follow"])),
            FrontdoorAction::Subcommand
        );
        assert_eq!(
            resolve_deepmode_frontdoor(&sv(&["fix the flaky auth test"])),
            FrontdoorAction::RunShorthand(sv(&["fix the flaky auth test"]))
        );
        assert_eq!(
            resolve_deepmode_frontdoor(&sv(&["fix", "auth", "test"])),
            FrontdoorAction::RunShorthand(sv(&["fix", "auth", "test"]))
        );
        assert_eq!(
            resolve_deepmode_frontdoor(&sv(&["--harness=agy", "--dry-run", "audit"])),
            FrontdoorAction::RunShorthand(sv(&["--harness=agy", "--dry-run", "audit"]))
        );
        assert_eq!(
            resolve_deepmode_frontdoor(&sv(&["--", "explain"])),
            FrontdoorAction::RunShorthand(sv(&["--", "explain"]))
        );
        assert_eq!(
            resolve_deepmode_frontdoor(&sv(&["stauts"])),
            FrontdoorAction::UnknownSingleToken("stauts".into())
        );
        assert_eq!(
            resolve_deepmode_frontdoor(&sv(&["--bogus"])),
            FrontdoorAction::UnknownSingleToken("--bogus".into())
        );
    }

    #[test]
    fn frontdoor_auto_translates_vague_prompts_into_500_gap_task_schema() {
        let root = std::env::current_dir().unwrap();
        let ctx = budget_context("make the boss sprite attack look better", &root);
        assert!(ctx.prompt_prefix.contains("Deepmode Meta-Prompt Translator"));
        assert!(ctx.prompt_prefix.contains("500 unique domain entries"));
        assert!(ctx.prompt_prefix.contains("<task_schema"));
        assert!(ctx.prompt_prefix.contains("game_dev_visual"));
    }

    #[test]
    fn autoroute_context_detects_skills_and_signals_deterministically() {
        let root = std::env::current_dir().unwrap();
        let ctx = build_autoroute_context(
            "Build a Remotion motion graphics title animation and audit OAuth secrets",
            &root,
        );
        assert!(ctx.prompt_prefix.contains("[Deepmode Route Context]"));
        assert!(ctx.prompt_prefix.contains("Core playbooks:"));
        assert!(
            ctx.skills.iter().any(|s| s == "skill://motion-graphics"),
            "expected skill://motion-graphics in {ctx:?}"
        );
        assert!(
            ctx.skills.iter().any(|s| s == "skill://secrets-and-auth"),
            "expected skill://secrets-and-auth in {ctx:?}"
        );
    }
}
