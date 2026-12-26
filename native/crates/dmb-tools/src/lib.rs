pub mod dev_tools;
pub mod github_app;
pub mod pr_agent;
pub mod pr_thread;
pub mod repo_ops;
pub mod scrape;
pub mod seed_expand;
pub mod skill_utils;
mod impact_bootstrap;
mod impact_calibration;
mod impact_failures;
mod impact_grade;
mod impact_schedule;
mod impact_shadow;
mod impact_summary;
mod outcome_audit;
mod outcome_diff;
mod outcome_events;
mod outcome_freeze;
mod outcome_judge_scores;
mod outcome_live;
mod outcome_replay;
mod outcome_setup;
mod outcome_tap;
mod review_live;
mod review_reproduce;
mod review_score;
mod workflow_inventory;

use std::process::ExitCode;

pub const VERSION: &str = dmb_core::VERSION;

pub fn print_help() {
    println!(
        "dmb-tools {VERSION} — native Rust PR, GitHub App, YouTube scraping, repo ops, dev/whitelabel/media, and skill tools\n\
Usage: dmb-tools <subcommand> [args...]\n\
Subcommands:\n\
  pr-agent        Local PR review/describe/improve/ask workflow & OAuth store check\n\
  diff-coverage   PR diff review planner/verifier & LCOV/Cobertura/Go changed-line coverage\n\
  pr-thread       PR/issue bot conversation digest, 8-bit frames, JSON, or HTML\n\
  show-thread     Show bot & PR-Agent comments on a PR or issue URL\n\
  arena-tui       8-bit PR/issue conversation frame renderer & live web viewer\n\
  github-app      GitHub App bot, brand, JWT/token setup, install, updates, review-context, cleanup\n\
  scrape          YouTube scraper dispatcher (`meta` / `enrich`)\n\
  yt-meta         Anonymous YouTube watch-page metadata scraper (fail-fast exit 3 on block)\n\
  yt-enrich       Media-free YouTube enrichment, link mining, channel tabs & markdown renderer\n\
  trending        Trending & reference repo catalog (list, search/find, expand, update via dmb-net, org)\n\
  pr-overlap      PR & active issue claim overlap analyzer (check, claims, comment, pairwise)\n\
  sync-roadmap    Generate deterministic ROADMAP.md from GitHub `help wanted` issues\n\
  check           Repo-wide consistency, manifest, skill, link, and claims checker\n\
  eval-routing    Routing accuracy prompt builder & evaluator against eval fixtures\n\
  whitelabel      Full rebranding engine (--brand, --out, --dry-run, --check, --apply)\n\
  llms-full       Generate or verify docs/llms-full.txt\n\
  media           Render branded SVG diagrams and PNG social OG card\n\
  verify-control  Verification doctor & evidence capture runner\n\
  dl              Deep-learning skill tools (`wsp`, `hf-passes`)\n\
  check-agy       Audit Antigravity CLI, plugin, hooks, MCP config & tool dispatch"
    );
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(sub) = args.first().map(String::as_str) else {
        print_help();
        return ExitCode::SUCCESS;
    };
    let rest = &args[1..];
    match sub {
        "-h" | "--help" | "help" => {
            print_help();
            ExitCode::SUCCESS
        }
        "-V" | "--version" => {
            println!("dmb-tools {VERSION}");
            ExitCode::SUCCESS
        }
        "pr-agent" => pr_agent::run_pr_agent(rest),
        "diff-coverage" => pr_agent::run_diff_coverage(rest),
        "pr-thread" => pr_thread::run_pr_thread(rest, false),
        "show-thread" => pr_thread::run_show_thread(rest),
        "arena-tui" => pr_thread::run_pr_thread(rest, true),
        "github-app" => github_app::run_cli(rest),
        "scrape" => scrape::run_scrape(rest),
        "yt-meta" => scrape::run_yt_meta(rest),
        "yt-enrich" => scrape::run_yt_enrich(rest),
        "trending" => repo_ops::run_trending(rest),
        "pr-overlap" => repo_ops::run_pr_overlap(rest),
        "sync-roadmap" => repo_ops::run_sync_roadmap(rest),
        "check" => dev_tools::run_check(rest),
        "eval-routing" => dev_tools::run_eval_routing(rest),
        "whitelabel" => dev_tools::run_whitelabel(rest),
        "llms-full" => dev_tools::run_llms_full(rest),
        "media" => dev_tools::run_media(rest),
        "verify-control" => dev_tools::run_verify_control(rest),
        "dl" => skill_utils::run_dl(rest),
        "check-agy" => skill_utils::run_check_agy(rest),
        _ => {
            eprintln!("dmb-tools: unknown subcommand {sub:?}");
            print_help();
            ExitCode::from(2)
        }
    }
}
