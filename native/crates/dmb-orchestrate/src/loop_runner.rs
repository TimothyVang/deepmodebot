//! Native Rust port of `loop/{loop.py, improve_loop.py, plan.py, windows_job.py}`.
//!
//! Provides:
//! - Goal contract parsing (`parse_goal`) & repo readiness auditing (`audit_repo`, `write_goal_scaffold`)
//! - Scope manifest management (`manifest init|add|update|check|<path.json>`) with sprint slices,
//!   inventory classification, and SME gate checkpoints
//! - Private holdout registry (`holdout add`, `holdout run`) with disjoint-directory isolation and
//!   Windows `JobGuard` child process-tree termination
//! - 3-stage improvement loop (`improve-loop` / `loop improve`: `audit_and_build` ->
//!   `critique_and_harden` -> `simplify_and_prove`) with native `dmb_gate_rules::{guardrails, slop, reward, sim, gap}`
//! - Goal planning & 3-lens adversarial consensus (`plan`: `validate_contract`, `validate_candidate`,
//!   `consensus`, `compile_goal`, `run_plan`)

use crate::cli::{
    atomic_write_text_contained, ensure_scratch_gitignore, is_symlink_or_junction, next_val,
    run_cmd_limited, run_git, run_shell_limited, shlex_join, shlex_split,
};
use crate::loop_delivery::DeliveryTarget;
use crate::loop_state::{self, RunIdentity, RunState};
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{home_dir, real_path};
use dmb_core::time::now_iso8601 as now_iso_utc;
use dmb_core::walk::parallel_map;
use dmb_gate_gap::scan_repo_gaps;
use dmb_gate_rules::guardrails::{compile_guardrail_prompt, scan_guardrails};
use dmb_gate_rules::reward::{find_mypy_section_lines, find_rs_cfg_test_line, scan_file_reward_hacks_full};
use dmb_gate_rules::sim;
use dmb_gate_rules::slop::scan_added_lines_with_source;
use dmb_state::spec_rubric;
use dmb_state::workspace_map;
use regex::Regex;
use serde_json::{json, Map, Value};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::env;
use std::fs;
use std::io::Write;
use std::path::{Component, Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;
use std::thread;
use std::time::{Duration, Instant, UNIX_EPOCH};

mod audit;
mod baseline;
mod checks;
mod cli;
mod goal;
mod holdout;
mod improve;
mod planning;
mod scope;

pub use audit::*;
pub use baseline::*;
pub use checks::*;
pub use cli::*;
pub use goal::*;
pub use holdout::*;
pub use improve::*;
pub use planning::*;
pub use scope::*;

// ============================================================================
// Constants
// ============================================================================

pub const REQUIRED_GOAL_FIELDS: &[&str] = &["goal", "check", "protect", "max_iterations"];
pub const INVENTORY_STATUSES: &[&str] = &["included", "duplicate", "non_target", "blocked", "pending"];
pub const SEED_STATUSES: &[&str] = &["adopted", "superseded", "reference_only"];
pub const COVERAGE_SOURCE_STATUSES: &[&str] = &["exhausted", "blocked", "pending"];
pub const SME_GATE_VALUES: &[&str] = &["none", "required", "cleared"];
pub const SME_GATE_MESSAGE: &str =
    "SME gate required before advancing; run sme-review / questionnaire and mark sme_gate: cleared";
pub const IMPROVE_STAGES: [&str; 3] = [
    "audit_and_build",
    "critique_and_harden",
    "simplify_and_prove",
];
pub const PLAN_LENSES: [&str; 3] = [
    "intent_fidelity",
    "measurement_validity",
    "feasibility_safety",
];

pub const HOLDOUT_DIR_ENV: &str = "DEEPMODEBOT_HOLDOUT_DIR";
pub const HOLDOUT_RESULT_ENV: &str = "DEEPMODEBOT_HOLDOUT_RESULT";
pub const HOLDOUT_HOME_ENV: &str = "DEEPMODEBOT_HOLDOUT_HOME";
pub const HOLDOUT_FAILURE_LIMIT: usize = 10;

const CACHE_PARTS: &[&str] = &["__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache"];

const SLOP_SKIP_DIRS: &[&str] = &[
    ".git",
    ".scratch",
    ".worktrees",
    "node_modules",
    ".venv",
    "venv",
    "dist",
    "build",
    "target",
    "vendor",
];

const GUARDRAIL_CONFIGS: &[&str] = &[
    "ruff.toml",
    ".ruff.toml",
    "mypy.ini",
    ".mypy.ini",
    "pyrightconfig.json",
    "pytest.ini",
    ".pytest.ini",
    "conftest.py",
    "setup.cfg",
    "tox.ini",
    ".flake8",
    ".coveragerc",
    ".pylintrc",
    "pylintrc",
    ".bandit",
    "tsconfig.json",
    "tsconfig.base.json",
    "biome.json",
    "biome.jsonc",
    ".eslintrc",
    ".eslintrc.json",
    ".eslintrc.js",
    ".eslintrc.cjs",
    ".eslintrc.yml",
    ".eslintrc.yaml",
    "eslint.config.js",
    "eslint.config.mjs",
    "eslint.config.cjs",
    "eslint.config.ts",
    "eslint.config.mts",
    "eslint.config.cts",
    "vitest.config.ts",
    "vitest.config.mts",
    "vitest.config.js",
    "vitest.config.mjs",
    "jest.config.js",
    "jest.config.cjs",
    "jest.config.mjs",
    "jest.config.ts",
    ".pre-commit-config.yaml",
    "lefthook.yml",
    ".husky",
    ".githooks",
    ".golangci.yml",
    ".golangci.yaml",
    "clippy.toml",
    ".clippy.toml",
];

const PYPROJECT_GUARDRAIL_TOOLS: &[&str] = &[
    "ruff", "mypy", "pyright", "pytest", "coverage", "flake8", "pylint", "bandit",
];

const PACKAGE_JSON_GUARDRAIL_KEYS: &[&str] = &[
    "scripts",
    "eslintConfig",
    "jest",
    "biome",
    "prettier",
    "stylelint",
    "lint-staged",
    "husky",
];

const CODE_EXTS: &[&str] = &[
    ".py", ".pyi", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".rs", ".go",
    ".cpp", ".cc", ".cxx", ".c", ".h", ".hpp", ".cs",
];

const STAGE_DIRECTIVES: [(&str, &str); 3] = [
    (
        "audit_and_build",
        "STAGE 1/3 — AUDIT & BUILD: Read the fresh project audit below. Pick the highest-leverage real defects, missing tests, incomplete flows, or structural weaknesses across the repo (not trivial cosmetic edits), and implement clean, well-tested fixes end to end. Do not introduce suppressions, broad exception swallowing, or TODO stubs.",
    ),
    (
        "critique_and_harden",
        "STAGE 2/3 — CRITIQUE & HARDEN: Re-read the files modified in Stage 1 and every caller/boundary they touch. Hunt for edge cases, race conditions, security/path-traversal gaps, error-handling holes, silent fallbacks, and untested branches. Write targeted regression tests that prove every edge case fails without the fix and passes with it.",
    ),
    (
        "simplify_and_prove",
        "STAGE 3/3 — SIMPLIFY & PROVE: Review all changes across this cycle as a strict staff engineer. Remove dead code, duplicate logic, over-abstractions, and leftover debug noise without weakening any guardrail or test. Leave the diff minimal, idiomatic, and proven green by every check.",
    ),
];

fn holdout_symptom_desc(code: &str) -> Option<&'static str> {
    match code {
        "mismatch" => Some("observed output did not match the contract"),
        "invalid_output" => Some("output was missing or invalid"),
        "unexpected_exit" => Some("candidate exited unexpectedly"),
        "timeout" => Some("candidate timed out"),
        "unexpected_state" => Some("candidate left incorrect state"),
        "assertion" => Some("contract assertion failed"),
        _ => None,
    }
}

fn quota_exhausted_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?i)usage limit|weekly limit|five[- ]hour limit|5[- ]hour limit|session limit|insufficient_quota|quota exceeded|credit balance").expect("valid regex")
    })
}

fn rate_limit_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?i)\b429\b|rate[- ]limit|too many requests|overloaded_error|retry[- ]after").expect("valid regex")
    })
}

fn retry_after_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"(?i)retry[- ]after\s*[:=]\s*([0-9]+(?:\.[0-9]+)?)").expect("valid regex"))
}

fn holdout_id_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^s-[0-9a-f]{64}$").expect("valid regex"))
}

fn holdout_name_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$").expect("valid regex"))
}

fn frontmatter_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"(?s)^---\r?\n(.*?)\r?\n---\r?\n").expect("valid regex"))
}

fn pyproject_tool_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^\s*\[tool\.([A-Za-z0-9_-]+)").expect("valid regex"))
}

struct StallNormRegexes {
    ansi: Regex,
    volatile: Regex,
    cost_json: Regex,
    cost_text: Regex,
}

fn stall_rx() -> &'static StallNormRegexes {
    static RE: OnceLock<StallNormRegexes> = OnceLock::new();
    RE.get_or_init(|| StallNormRegexes {
        ansi: Regex::new(r"\x1b\[[0-9;?]*[ -/]*[@-~]").expect("valid regex"),
        volatile: Regex::new(
            r"(?i)\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?|\b\d{2}:\d{2}:\d{2}(?:\.\d+)?\b|\b\d+(?:\.\d+)?\s?(?:ns|us|µs|ms|sec|secs|seconds|min|mins|minutes|s)\b|\b0x[0-9a-f]+\b|\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b",
        )
        .expect("valid regex"),
        cost_json: Regex::new(
            r#""(?:total_cost_usd|cost_usd|spent_usd)"\s*:\s*([0-9]+(?:\.[0-9]+)?)"#,
        )
        .expect("valid regex"),
        cost_text: Regex::new(
            r"(?i)(?:total\s+cost|cost_usd|total_cost_usd|spent)\s*[:=]\s*\$?\s*([0-9]+(?:\.[0-9]+)?)",
        )
        .expect("valid regex"),
    })
}

pub fn normalize_stall_output(text: &str) -> String {
    let r = stall_rx();
    let no_ansi = r.ansi.replace_all(text, "");
    let scrubbed = r.volatile.replace_all(&no_ansi, "#");
    scrubbed.split_whitespace().collect::<Vec<_>>().join(" ")
}

pub fn parse_positive_cost_usd(raw: &str, label: &str) -> Result<f64, String> {
    let parsed = raw
        .trim()
        .parse::<f64>()
        .map_err(|_| format!("{label} must be a positive finite number"))?;
    if !(parsed.is_finite() && parsed > 0.0) {
        return Err(format!("{label} must be a positive finite number"));
    }
    Ok(parsed)
}

pub fn extract_cost_usd_from_log(log: &str) -> Option<f64> {
    let r = stall_rx();
    let mut last: Option<f64> = None;
    for cap in r.cost_json.captures_iter(log) {
        if let Ok(v) = cap[1].parse::<f64>() {
            if v.is_finite() && v >= 0.0 {
                last = Some(v);
            }
        }
    }
    if last.is_some() {
        return last;
    }
    for cap in r.cost_text.captures_iter(log) {
        if let Ok(v) = cap[1].parse::<f64>() {
            if v.is_finite() && v >= 0.0 {
                last = Some(v);
            }
        }
    }
    last
}

fn format_cost_usd(val: f64) -> String {
    let s = format!("{val:.4}");
    let trimmed = s.trim_end_matches('0').trim_end_matches('.');
    if trimmed.is_empty() {
        "0".to_string()
    } else {
        trimmed.to_string()
    }
}

fn norm_slash(s: &str) -> String {
    s.replace('\\', "/")
}

pub fn merged_env_from(
    base: impl IntoIterator<Item = (String, String)>,
    overrides: &[(&str, &str)],
    remove: &[&str],
) -> BTreeMap<String, String> {
    let mut map: BTreeMap<String, String> = base
        .into_iter()
        .filter(|(k, _)| !remove.iter().any(|r| r.eq_ignore_ascii_case(k)))
        .collect();
    for (k, v) in overrides {
        map.retain(|existing, _| !existing.eq_ignore_ascii_case(k));
        map.insert((*k).to_string(), (*v).to_string());
    }
    map
}

fn merged_env(overrides: &[(&str, &str)], remove: &[&str]) -> BTreeMap<String, String> {
    merged_env_from(env::vars(), overrides, remove)
}

fn normcase_key(s: &str) -> String {
    let p = norm_slash(s);
    if cfg!(windows) {
        p.to_ascii_lowercase()
    } else {
        p
    }
}

fn rel_inside_root(candidate: &Path, root: &Path) -> Option<String> {
    let abs_root = lex_clean(root);
    let abs_cand = lex_clean(candidate);
    // Fall back to canonical forms so aliases of one directory (8.3 short names, symlinked
    // parents) still nest.
    let canonical = (
        dmb_core::paths::real_path(&abs_root),
        dmb_core::paths::real_path(&abs_cand),
    );
    let rel = abs_cand
        .strip_prefix(&abs_root)
        .or_else(|_| canonical.1.strip_prefix(&canonical.0))
        .ok()?;
    let rel_str = norm_slash(&rel.to_string_lossy());
    if rel_str.is_empty() || rel_str == "." || rel_str.starts_with("..") {
        return None;
    }
    Some(rel_str)
}

fn lex_clean(path: &Path) -> PathBuf {
    let abs = if path.is_absolute() {
        path.to_path_buf()
    } else {
        env::current_dir().unwrap_or_else(|_| PathBuf::from(".")).join(path)
    };
    let mut out = PathBuf::new();
    for comp in abs.components() {
        match comp {
            Component::CurDir => {}
            Component::ParentDir => {
                out.pop();
            }
            other => out.push(other.as_os_str()),
        }
    }
    out
}

fn at_or_inside(path: &Path, root: &Path) -> bool {
    let p = normcase_key(&real_path(path).to_string_lossy());
    let r = normcase_key(&real_path(root).to_string_lossy());
    if p == r {
        return true;
    }
    let prefix = if r.ends_with('/') { r } else { format!("{r}/") };
    p.starts_with(&prefix)
}

fn is_uint_str(s: &str) -> bool {
    !s.is_empty() && s.bytes().all(|b| b.is_ascii_digit())
}

fn project_root(path: &Path) -> Result<PathBuf, String> {
    let abs = lex_clean(path);
    let mut probe = if abs.is_dir() {
        abs.clone()
    } else {
        abs.parent().unwrap_or(&abs).to_path_buf()
    };
    while !probe.exists() {
        let Some(p) = probe.parent() else { break };
        if p == probe {
            break;
        }
        probe = p.to_path_buf();
    }
    let res = run_git(&probe, &["rev-parse", "--show-toplevel"]);
    if res.code != 0 {
        return Err("the goal file must live inside a git repo (deepmodebot: Contain the work)".to_string());
    }
    Ok(PathBuf::from(res.stdout.trim()))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn slop_guard_reports_only_violations_added_since_head_in_path_order() {
        let root = env::temp_dir().join(format!("dmb-loop-slop-{}", dmb_core::crypto::random_hex(6)));
        fs::create_dir_all(root.join("src")).unwrap();
        let existing = "#[allow(dead_code)]\nfn spare() {}\n";
        for i in 0..40 {
            fs::write(root.join(format!("src/f{i:02}.rs")), existing).unwrap();
        }
        for args in [
            &["init", "-q", "-b", "main"][..],
            &["add", "."],
            &["-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "base"],
        ] {
            assert_eq!(run_git(&root, args).code, 0);
        }
        let skip = HashSet::new();
        let baseline = head_slop_counts(&root, &skip);
        let violations = || new_rule_violations(scan_repo_slop_native(&root, &skip), &baseline, "slop_guard", "forbid_slop");
        assert!(violations().is_none(), "code already in HEAD is not a new violation");

        for name in ["src/f31.rs", "src/f07.rs", "src/new.rs"] {
            let added = "#[allow(dead_code)]\nfn extra() {}\n";
            let before = fs::read_to_string(root.join(name)).unwrap_or_default();
            fs::write(root.join(name), before + added).unwrap();
        }
        let output = violations().expect("added suppressions must fail the gate").output;
        let files: Vec<&str> = output.lines().skip(1).filter_map(|l| l.split(':').next()).collect();
        assert_eq!(files, ["src/f07.rs", "src/f31.rs", "src/new.rs"], "{output}");
        fs::remove_dir_all(&root).unwrap();
    }
}
