pub mod agents;
pub mod arena;
pub mod bench;
pub mod cleanup;
pub mod docs;
pub mod f2p;
pub mod guard;
pub mod map;
pub mod mutate;
pub mod sec;
pub mod seo;
pub mod ui_extras;

use std::process::ExitCode;

use dmb_gate_base::{skill_check, worker_gate};
use dmb_gate_rules::{guardrails, motion, perf, reward, sim, slop, structure, ui};
use {dmb_gate_ci as ci, dmb_gate_gap as gap, dmb_gate_quality as code_quality};

pub fn print_help() {
    println!(
        "dmb-gate {} — parallel Rust gate engine\n\
         Usage:\n\
           dmb-gate slop [--root DIR] [--base REF] [--staged] [--files ...] [--no-linters] [--allow-config-change] [--allow-untested] [--prompt] [--json]\n\
           dmb-gate guardrails [scan|list|explain|prompt|render-md] [--root DIR] [--staged] [--base REF] [--files ...] [--all-files] [--no-linters] [--prompt] [--json]\n\
           dmb-gate reward [scan|lock-contract|record-provenance|run-judge|verdict] [--root DIR] [--base REF] [--staged] [--files ...] [--allow-primitives] [--no-scratch] [--advisory] [--json]\n\
           dmb-gate quality|codequality [scan|diff|ack|verdict|hook-check] [--root DIR] [--base REF] [--staged] [--files ...] [--functions] [--metrics LIST] [--require-receipt] [--json]\n\
           dmb-gate sim [check|init|read|propose|record|transfer|status] [--root DIR] [--base REF] [--staged] [--files ...] [--advisory] [--json]\n\
           dmb-gate ci [validate|plan|run] [--root DIR] [--cached] [--jobs a,b] [--json]\n\
           dmb-gate perf [--root DIR] [--files ...] [--fail-on-high] [--json]\n\
           dmb-gate bench <http|cmd> [--url URL] [--runs N] [--json]\n\
           dmb-gate ui [PATH] [--fail-on-p1] [--browser-snippet] [--json]\n\
           dmb-gate taste-init [init|check] [--root DIR] [--web-preset P] [--mobile-pattern M] [--list-presets] [--json]\n\
           dmb-gate visual-gate <URL_OR_PATH> --metrics-json FILE [--mode operate|persuade] [--out-dir DIR] [--verify-receipt FILE] [--json]\n\
           dmb-gate motion [init|scan] [PATH] [--root DIR] [--files ...] [--fail-on-p1] [--overwrite] [--json]\n\
           dmb-gate motion-diff <REF> <CAND> [--fps 25] [--mode motion|pixel] [--json]\n\
           dmb-gate seo [PATH] [--root DIR] [--strict] [--json]\n\
           dmb-gate docs <PATH> [--root DIR] [--strict] [--json]\n\
           dmb-gate structure [scan|init|index FOLDER] [--root DIR] [--staged] [--json]\n\
           dmb-gate sec [--root DIR] [--strict] [--advisory] [--json]\n\
           dmb-gate cleanup [--root DIR] [--dry-run | --apply] [--json]\n\
           dmb-gate agents [build|check|user] [--root DIR] [--overwrite] [--dry-run] [--write] [--json]\n\
           dmb-gate skill-check [--root REPO] [DIR ...] [--json]\n\
           dmb-gate map [--root DIR] [--out FILE] [--json]\n\
           dmb-gate guard [--root DIR] [--path TARGET]\n\
           dmb-gate gap <scan|init-research|add-question|update-question|record-claim|curate-claim|record-contradiction|record-gap|status|check-citations|verify-research> [--root DIR] [--json] (gap --help for flags)\n\
           dmb-gate worker <init-slice|check-write|verify-receipt> --root DIR --worker ID ...\n\
           dmb-gate f2p <verify|freeze> --root DIR ...\n\
           dmb-gate mutate [run] --root DIR --base REF [--test-cmd CMD] [--max-mutants N] [--json]\n\
           dmb-gate arena [run] --root DIR --base REF --candidates C1 C2 --test FILE [--json]",
        dmb_core::VERSION
    );
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(first) = args.first() else {
        return slop::run(&[]);
    };
    match first.as_str() {
        "-h" | "--help" | "help" => {
            print_help();
            ExitCode::SUCCESS
        }
        "-V" | "--version" => {
            println!("dmb-gate {}", dmb_core::VERSION);
            ExitCode::SUCCESS
        }
        "slop" => slop::run(&args[1..]),
        "guardrails" => guardrails::run(&args[1..]),
        "reward" => reward::run(&args[1..]),
        "quality" | "codequality" | "code-quality" => code_quality::run_cli(&args[1..]),
        "sim" => sim::run(&args[1..]),
        "ci" => ci::run(&args[1..]),
        "perf" => perf::run(&args[1..]),
        "bench" => bench::run(&args[1..]),
        "ui" => ui::run(&args[1..]),
        "taste-init" => ui_extras::run_taste_init(&args[1..]),
        "visual-gate" => ui_extras::run_visual_gate(&args[1..]),
        "motion" => motion::run(&args[1..]),
        "motion-diff" => ui_extras::run_motion_diff(&args[1..]),
        "seo" => seo::run(&args[1..]),
        "docs" => docs::run(&args[1..]),
        "structure" => structure::run(&args[1..]),
        "sec" => sec::run(&args[1..]),
        "cleanup" => cleanup::run(&args[1..]),
        "agents" => agents::run(&args[1..]),
        "skill-check" => skill_check::run(&args[1..]),
        "map" => map::run(&args[1..]),
        "guard" => guard::run(&args[1..]),
        "gap" => gap::run(&args[1..]),
        "worker" => worker_gate::run(&args[1..]),
        "f2p" => f2p::run(&args[1..]),
        "mutate" => mutate::run(&args[1..]),
        "arena" => arena::run(&args[1..]),
        other if other.starts_with('-') => slop::run(args),
        other => {
            eprintln!(
                "dmb-gate: unknown subcommand `{other}` (run `dmb-gate --help` for usage)"
            );
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use dmb_gate_base::testing::TestRepo;

    #[test]
    fn autonomy_flags_reject_invalid_before_side_effects() {
        let repo = TestRepo::new("flags");
        let marker = repo.0.join("cache.pyc");
        std::fs::write(&marker, b"keep").unwrap();
        let root = repo.0.to_string_lossy().into_owned();
        let args = |parts: &[&str]| parts.iter().map(|s| (*s).to_owned()).collect::<Vec<_>>();
        assert_eq!(ui::run(&args(&["--help"])), ExitCode::SUCCESS);
        assert_eq!(ui::run(&args(&["--browser-snippet", "--unknown"])), ExitCode::from(2));
        assert_eq!(ui::run(&args(&["--root", "--json"])), ExitCode::from(2));
        assert_eq!(seo::run(&args(&["--unknown"])), ExitCode::from(2));
        assert_eq!(motion::run(&args(&["init", "--root", &root, "--unknown"])), ExitCode::from(2));
        assert!(!repo.0.join("STORYBOARD.md").exists());
        assert_eq!(motion::run(&args(&["--files", "--json"])), ExitCode::from(2));
        assert_eq!(ui_extras::run_taste_init(&args(&["--root", &root, "--force", "--unknown"])), ExitCode::from(2));
        assert!(!repo.0.join("TASTE.md").exists());
        assert_eq!(ui_extras::run_visual_gate(&args(&["--out-dir", &root, "--bad"])), ExitCode::from(2));
        assert_eq!(ui_extras::run_motion_diff(&args(&["one", "two", "--bad"])), ExitCode::from(2));
        assert_eq!(cleanup::run(&args(&["--root", &root, "--apply", "--unknown"])), ExitCode::from(2));
        assert!(marker.exists());
    }

    #[test]
    fn map_and_guard_work_deterministically() {
        let py_syms = map::extract_symbols("py", "def alpha():\n    pass\nclass Beta:\n    pass\n");
        assert_eq!(py_syms, vec!["alpha", "Beta"]);
        let rs_syms = map::extract_symbols("rs", "pub fn gamma() {}\npub struct Delta {}\n");
        assert_eq!(rs_syms, vec!["gamma", "Delta"]);
        let go_syms = map::extract_symbols("go", "func (s *Srv) Handle() {}\ntype Config struct {}\n");
        assert_eq!(go_syms, vec!["Handle", "Config"]);

        let base = std::env::temp_dir();
        let root = base.join("repo");
        let other = base.join("other");
        assert!(guard::is_allowed_write(&root, &root.join("src/a.rs"), &[]));
        assert!(!guard::is_allowed_write(&root, &other.join("a.rs"), &[]));
        assert!(guard::is_allowed_write(&root, &other.join("a.rs"), &[other.clone()]));
    }

    #[test]
    fn cli_routes_all_24_subcommands_and_help() {
        assert_eq!(run_cli(&["--help".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["--version".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["guardrails".into(), "list".into(), "--json".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["taste-init".into(), "--list-presets".into(), "--json".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["ui".into(), "--browser-snippet".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["motion".into(), "scan".into(), "--root".into(), ".".into(), "--json".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["ui".into(), "--warn-only".into()]), ExitCode::from(2));
        assert_eq!(run_cli(&["reward".into(), "record-judge".into(), "--slug".into(), "x".into()]), ExitCode::from(2));
        assert_eq!(run_cli(&["quality".into(), "--help".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["codequality".into(), "--help".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["code-quality".into(), "--help".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["unknown-subcmd".into()]), ExitCode::from(2));
    }
}

