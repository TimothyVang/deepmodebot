pub mod agy;
pub mod claude;
pub mod codex;
pub mod common;
pub mod git_guard;
mod investigation;
pub mod omp;
mod requested_push;

pub use agy::{handle_agy_event, handle_agy_json};
pub use claude::{handle_claude_event, handle_claude_json, ClaudeOutput};
pub use codex::{handle_codex_event, handle_codex_json, CodexOutput};
pub use git_guard::check_git_command;
pub use omp::{handle_omp_event, handle_omp_json};

use std::process::ExitCode;

pub fn print_help() {
    println!(
        "dmb hook — native Rust cross-harness lifecycle hooks\n\
         Usage:\n\
           dmb hook agy [enforce]\n\
           dmb hook claude [enforce | if-active <data-dir> | post <data-dir> | activate <data-dir> | session-notice | stop <data-dir>]\n\
           dmb hook codex [auto | session-start | activate | if-active | post | enforce | stop] [data-dir | --data-dir <dir>]\n\
           dmb hook omp <session-start | before-agent-start | before-subagent-spawn | tool-call | tool-result | session-stop>\n\
           dmb hook git [--command <cmd> | --check <cmd>] [--cwd <dir>] [--json]"
    );
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let slice = match args.first().map(String::as_str) {
        Some("hook") => &args[1..],
        _ => args,
    };
    let Some(sub) = slice.first().map(String::as_str) else {
        print_help();
        return ExitCode::from(1);
    };
    let rest = &slice[1..];
    // Hooks run every turn; ship checks still hash every byte (`check_pre_ship_verdict_for_cmd`).
    dmb_state::spec_rubric::enable_digest_cache();
    match sub {
        "-h" | "--help" | "help" => {
            print_help();
            ExitCode::SUCCESS
        }
        "agy" | "antigravity" => agy::run_cli(rest),
        "claude" | "claude-code" => claude::run_cli(rest),
        "codex" => codex::run_cli(rest),
        "omp" => omp::run_cli(rest),
        "git" | "git-guard" => git_guard::run_cli(rest),
        other => {
            eprintln!("dmb hook: unknown harness {other:?} (expected agy, claude, codex, omp, git)");
            ExitCode::from(1)
        }
    }
}
