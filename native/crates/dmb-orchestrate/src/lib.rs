//! `dmb-orchestrate` — native Rust port of deepmodebot's core orchestration, routing,
//! self-grill, prompt-tools, quota/trace-audit, tournament, goal-loop, E2E rehearsal,
//! formal proof verification, and gen-ui engines.

pub mod autoroute;
pub mod cli;
pub mod e2e;
pub mod gen_ui;
pub mod improve_ratchet;
mod loop_delivery;
pub mod loop_runner;
pub mod loop_state;
pub mod prompt_tools;
pub mod quota;
pub mod seeds;
pub mod self_grill;
pub mod tournament;
pub mod translator;
pub mod verify_proof;

use std::process::ExitCode;

pub fn print_help() {
    println!(
        "dmb-orchestrate {} — native Rust orchestration, routing, review, loop, E2E, formal verification, and UI tools\n\
         Subcommands:\n\
         \x20 autoroute     Skill/playbook menu, decision verification, routing, and reroute checks\n\
         \x20 self-grill    (alias: grill) Diff/rubric self-grill, prosecutor & blind bundles, verdict\n\
         \x20 prompt        Prompt ambiguity clarify, upgrade, and wave-ranked repo suggestions\n\
         \x20 quota         Quota guard planning, checkpoints, ledger status/check/record/failover\n\
         \x20 trace-audit   Transcript audit (auto|omp|claude|antigravity), claim & loop checks\n\
         \x20 tournament    N-bracket tournament ledger (init, submit/pitch, rebut, advance/judge, rank/status, report)\n\
         \x20 loop          Goal-driven loop (audit, manifest, status, check, run, improve, holdout, plan)\n\
         \x20 improve-loop  3-stage improvement loop (audit_and_build -> critique_and_harden -> simplify_and_prove)\n\
         \x20 plan          Goal contract & candidate validator, 3-lens consensus, and goal compiler\n\
         \x20 e2e           E2E evidence sealing, design export, recording, SQLite rehearsal gate, 3-lens review\n\
         \x20 verify-proof  (alias: proof) Formal proof static audit, able-to-fail, and Claim-DAG tracker\n\
         \x20 gen-ui        A2UI v1.0 / HTML cockpit generator (from-suggest, from-grill, render, validate-a2ui)",
        dmb_core::VERSION
    );
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(first) = args.first().map(String::as_str) else {
        print_help();
        return ExitCode::SUCCESS;
    };
    if matches!(first, "-h" | "--help" | "help") {
        print_help();
        return ExitCode::SUCCESS;
    }
    let rest = &args[1..];
    match first {
        "autoroute" => autoroute::run_cli(rest),
        "self-grill" | "grill" => self_grill::run_cli(rest),
        "prompt" => prompt_tools::run_cli(rest),
        "quota" => quota::run_quota_cli(rest),
        "trace-audit" => quota::run_trace_audit_cli(rest),
        "tournament" => tournament::run_cli(rest),
        "loop" => loop_runner::run_loop_cli(rest),
        "improve-loop" => loop_runner::run_improve_cli(rest),
        "plan" => loop_runner::run_plan_cli(rest),
        "e2e" => e2e::run_cli(rest),
        "verify-proof" | "proof" => verify_proof::run_cli(rest),
        "gen-ui" => gen_ui::run_cli(rest),
        _ => {
            eprintln!("dmb-orchestrate: unknown command {first:?}");
            print_help();
            ExitCode::from(2)
        }
    }
}
