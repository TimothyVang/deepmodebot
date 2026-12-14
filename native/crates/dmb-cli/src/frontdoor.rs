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

pub fn build_autoroute_context(prompt: &str, repo_dir: &Path) -> RouteContext {
    let catalog = dmb_orchestrate::autoroute::discover_live_catalog(Some(repo_dir));
    let skills = dmb_orchestrate::autoroute::detect_expected_reference_skills(
        prompt,
        Some(&catalog.sibling_skills),
    );
    let signals = dmb_orchestrate::autoroute::detect_specialized_signals(prompt);
    let compact_menu =
        dmb_orchestrate::autoroute::build_compact_menu_packet(prompt, Some(repo_dir)).ok();

    let mut lines: Vec<String> = Vec::new();
    lines.push("[Deepmode Route Context]".to_string());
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
        if let Some(modes) = menu.get("tier1_core_playbooks").and_then(|v| v.as_array()) {
            let names: Vec<&str> = modes
                .iter()
                .filter_map(|m| m.get("mode").and_then(|v| v.as_str()))
                .take(10)
                .collect();
            if !names.is_empty() {
                lines.push(format!("Core playbooks: {}", names.join(", ")));
            }
        }
        if let Some(matched) = menu.get("tier2_matched_signals").and_then(|v| v.as_array()) {
            let names: Vec<&str> = matched
                .iter()
                .filter_map(|m| m.get("mode").and_then(|v| v.as_str()))
                .take(8)
                .collect();
            if !names.is_empty() {
                lines.push(format!("Matched signals/techniques: {}", names.join(", ")));
            }
        }
    }
    let workspace_intelligence =
        dmb_state::workspace_map::build_task_intelligence(repo_dir, prompt, 6000, 2).ok();
    let reasoning_effort = workspace_intelligence.as_ref()
        .and_then(|v| v["reasoning_effort"].as_str()).unwrap_or("medium").to_string();
    if let Some(intel) = &workspace_intelligence {
        lines.push(format!("Pre-edit predicted risk: {}/100 (static estimate).", intel["risk_score"]));
        lines.push(intel["context"].as_str().unwrap_or("").to_string());
        lines.push(format!("Intelligence coverage: {}", intel["coverage"]));
    }
    lines.push("Enforce Deepmode verification gates before concluding.".to_string());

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
