use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::{Arc, OnceLock};

use axum::extract::State;
use axum::http::{HeaderMap, StatusCode};
use axum::response::IntoResponse;
use axum::routing::{get, post};
use axum::{Json, Router};
use dmb_core::crypto::constant_time_eq;
use dmb_core::paths::atomic_write_text;
use dmb_core::process::{run_cmd, run_cmd_full, which};
use regex::Regex;
use rusqlite::{Connection, OpenFlags};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tokio::sync::Mutex;
use uuid::Uuid;

mod reviewer;

pub(crate) use reviewer::{agent_dir, preflight_model, SETTINGS as SEALED_SETTINGS};

// ============================================================================
// Constants & regexes (parity with diff_coverage.py & pr_agent_local.py)
// ============================================================================

const LOCKFILES: &[&str] = &[
    "package-lock.json",
    "yarn.lock",
    "pnpm-lock.yaml",
    "cargo.lock",
    "poetry.lock",
    "uv.lock",
    "gemfile.lock",
    "composer.lock",
    "go.sum",
];

pub const THEMATIC_GROUP_ORDER: &[&str] = &[
    "auth_security",
    "backend_core",
    "ui",
    "config_ci",
    "docs",
    "tests",
];

pub const DISCOVERY_PROVIDERS: &[&str] = &[
    "native",
    "omp-plugins",
    "claude",
    "agent-plugins",
    "codex",
    "agents",
    "claude-plugins",
    "gemini",
    "opencode",
    "cursor",
    "windsurf",
    "cline",
    "github",
    "vscode",
    "agents-md",
    "claude-md",
    "custom-context",
    "mcp-json",
    "ssh-json",
    "builtin-defaults",
];

pub const GITHUB_TOKEN_VARS: &[&str] = &[
    "GH_TOKEN",
    "GITHUB_TOKEN",
    "GH_ENTERPRISE_TOKEN",
    "GITHUB_ENTERPRISE_TOKEN",
];

pub fn guide_title(group: &str) -> &'static str {
    match group {
        "auth_security" => "Security, auth & trust boundaries",
        "backend_core" => "Core domain & backend logic",
        "ui" => "UI, interaction & styling",
        "config_ci" => "Build, CI & configuration",
        "docs" => "Documentation & specifications",
        "tests" => "Verification & test suites",
        _ => "Other changes",
    }
}

pub fn no_discovery_overlay() -> String {
    format!(
        "enabledProviders: []\ndisabledProviders: [{}]\nretry:\n  modelFallback: false\n  fallbackChains: {{}}\n",
        DISCOVERY_PROVIDERS.join(", ")
    )
}

struct Patterns {
    minified: Regex,
    security: Regex,
    config_ci: Regex,
    test: Regex,
    docs: Regex,
    ui: Regex,
    generated: Regex,
    credential_env: Regex,
    env_var_line: Regex,
    hunk_header: Regex,
    cobertura_class: Regex,
    cobertura_line: Regex,
    go_cover_line: Regex,
    pr_url: Regex,
}

fn pats() -> &'static Patterns {
    static P: OnceLock<Patterns> = OnceLock::new();
    P.get_or_init(|| Patterns {
        minified: Regex::new(r"(?i)\.min\.(?:js|css|mjs)$").expect("valid regex"),
        security: Regex::new(
            r"(?i)(?:^|/)(?:\.env|auth|login|password|secret|credential|token|permission|security|rbac|oauth|crypto|migration)",
        )
        .expect("valid regex"),
        config_ci: Regex::new(
            r"(?i)(?:^|/)(?:\.github/|\.gitlab-ci\.yml|jenkinsfile|dockerfile|docker-compose|pyproject\.toml|package\.json|tsconfig\.json|cargo\.toml|go\.mod|hooks\.json|mcp_config\.json)",
        )
        .expect("valid regex"),
        test: Regex::new(
            r"(?i)(?:^|/)(?:tests?/|__tests__/|spec/|test_[^/]+|[^/]+(?:\.test|_test|\.spec)\.[^/]+$)",
        )
        .expect("valid regex"),
        docs: Regex::new(r"(?i)\.(?:md|mdx|rst|txt|adoc)$").expect("valid regex"),
        ui: Regex::new(r"(?i)\.(?:tsx|jsx|vue|svelte|css|scss|html|svg)$").expect("valid regex"),
        generated: Regex::new(
            r"(?i)(?:^|/)(?:__snapshots__/|generated/|gen/)|(?:\.snap|\.(?:pb\.go|g\.dart|generated\.[A-Za-z0-9]+))$",
        )
        .expect("valid regex"),
        credential_env: Regex::new(
            r"(?i)(?:KEY|TOKEN|SECRET|PASSWORD|CREDENTIALS|COOKIES|PAT)(?:_ID)?$|^(?:AWS|AZURE|GOOGLE|GCLOUD|VERTEX|BEDROCK|ANTHROPIC|OPENAI|CODEX|GEMINI|CLAUDE_CODE_USE|OMP_AUTH_BROKER|PI_AUTH_BROKER)_",
        )
        .expect("valid regex"),
        env_var_line: Regex::new(r"(?m)^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=").expect("valid regex"),
        hunk_header: Regex::new(r"^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@").expect("valid regex"),
        cobertura_class: Regex::new(r#"<class\b[^>]*\bfilename="([^"]+)""#).expect("valid regex"),
        cobertura_line: Regex::new(r#"<line\b[^>]*\bnumber="(\d+)"[^>]*\bhits="(\d+)"|<line\b[^>]*\bhits="(\d+)"[^>]*\bnumber="(\d+)""#).expect("valid regex"),
        go_cover_line: Regex::new(r"^(.+):(\d+)\.\d+,(\d+)\.\d+\s+\d+\s+(\d+)\s*$").expect("valid regex"),
        pr_url: Regex::new(r"^https://github\.com/([\w.-]+/[\w.-]+)/pull/(\d+)(?:[/?#].*)?$").expect("valid regex"),
    })
}

// ============================================================================
// Part 1: diff-coverage (plan, verify, and LCOV/Cobertura/Go coverage report)
// ============================================================================

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct FileChange {
    pub path: String,
    pub status: String,
    pub added: usize,
    pub deleted: usize,
    pub binary: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct ReviewableFile {
    pub path: String,
    pub status: String,
    pub added: usize,
    pub deleted: usize,
    pub binary: bool,
    pub index: usize,
    pub rule_group: String,
    pub meaningful_code: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct ExcludedFile {
    pub path: String,
    pub status: String,
    pub added: usize,
    pub deleted: usize,
    pub binary: bool,
    pub reason: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct LocSummary {
    pub meaningful_added: usize,
    pub meaningful_deleted: usize,
    pub meaningful_lines: usize,
    pub total_added: usize,
    pub total_deleted: usize,
    pub total_lines: usize,
    pub badge: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct ReviewBatch {
    pub batch_id: usize,
    pub rule_group: String,
    pub guide_title: String,
    pub files: Vec<String>,
    pub indices: Vec<usize>,
    pub changed_lines: usize,
    pub guide_step: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct DiffPlan {
    pub repo: String,
    pub base: Option<String>,
    pub head: Option<String>,
    pub total_changed: usize,
    pub reviewable_count: usize,
    pub excluded_count: usize,
    pub loc_summary: LocSummary,
    pub reviewable: Vec<ReviewableFile>,
    pub excluded: Vec<ExcludedFile>,
    pub batches: Vec<ReviewBatch>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct VerifyReport {
    pub ok: bool,
    pub total_files: usize,
    pub reviewed_files: usize,
    pub skipped_files: usize,
    pub excluded_files: usize,
    pub coverage_rate: f64,
    pub missing_files: Vec<String>,
    pub skipped: BTreeMap<String, String>,
    pub position_errors: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct LineHunk {
    pub start_line: usize,
    pub end_line: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct FileCoverageBreakdown {
    pub path: String,
    pub changed_lines: usize,
    pub instrumented_lines: usize,
    pub covered_lines: usize,
    pub uncovered_lines: usize,
    pub coverage_percent: f64,
    pub uncovered_hunks: Vec<LineHunk>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct DiffCoverageReport {
    pub format: String,
    pub total_changed_lines: usize,
    pub instrumented_changed_lines: usize,
    pub covered_changed_lines: usize,
    pub uncovered_changed_lines: usize,
    pub coverage_percent: f64,
    pub files: Vec<FileCoverageBreakdown>,
}

fn run_git_nopager(repo: &Path, args: &[&str]) -> dmb_core::process::CmdResult {
    let repo_s = repo.to_string_lossy().to_string();
    let mut full = Vec::with_capacity(args.len() + 3);
    full.push("-C");
    full.push(&repo_s);
    full.push("--no-pager");
    full.extend_from_slice(args);
    run_cmd("git", &full)
}

pub fn git_root(path: &Path) -> Result<PathBuf, String> {
    let res = run_git_nopager(path, &["rev-parse", "--show-toplevel"]);
    if res.code != 0 || res.stdout.trim().is_empty() {
        return Err(format!("not inside a git repository: {}", path.display()));
    }
    Ok(PathBuf::from(res.stdout.trim()))
}

pub fn classify_rule_group(rel_path: &str) -> &'static str {
    let p = pats();
    if p.security.is_match(rel_path) {
        "auth_security"
    } else if p.test.is_match(rel_path) {
        "tests"
    } else if p.config_ci.is_match(rel_path) {
        "config_ci"
    } else if p.docs.is_match(rel_path) {
        "docs"
    } else if p.ui.is_match(rel_path) {
        "ui"
    } else {
        "backend_core"
    }
}

pub fn why_excluded(
    rel_path: &str,
    status: &str,
    added: usize,
    deleted: usize,
    is_binary: bool,
    max_file_lines: usize,
) -> Option<String> {
    if status.starts_with('D') {
        return Some("deleted".to_string());
    }
    if is_binary {
        return Some("binary".to_string());
    }
    let name = Path::new(rel_path)
        .file_name()
        .and_then(|s| s.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();
    if LOCKFILES.contains(&name.as_str()) {
        return Some("lockfile".to_string());
    }
    if pats().minified.is_match(rel_path) {
        return Some("minified".to_string());
    }
    if max_file_lines > 0 && (added + deleted) > max_file_lines {
        return Some(format!(
            "oversized ({} > {} changed lines)",
            added + deleted,
            max_file_lines
        ));
    }
    None
}

pub fn is_meaningful_code(rec: &FileChange) -> bool {
    if rec.binary || rec.status.starts_with('D') {
        return false;
    }
    let name = Path::new(&rec.path)
        .file_name()
        .and_then(|s| s.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();
    let p = pats();
    if LOCKFILES.contains(&name.as_str())
        || p.minified.is_match(&rec.path)
        || p.generated.is_match(&rec.path)
    {
        return false;
    }
    if p.test.is_match(&rec.path) || p.docs.is_match(&rec.path) {
        return false;
    }
    true
}

pub fn summarize_loc(changes: &[FileChange]) -> LocSummary {
    let mut total_added = 0usize;
    let mut total_deleted = 0usize;
    let mut meaningful_added = 0usize;
    let mut meaningful_deleted = 0usize;
    for r in changes {
        if !r.binary {
            total_added += r.added;
            total_deleted += r.deleted;
        }
        if is_meaningful_code(r) {
            meaningful_added += r.added;
            meaningful_deleted += r.deleted;
        }
    }
    LocSummary {
        meaningful_added,
        meaningful_deleted,
        meaningful_lines: meaningful_added + meaningful_deleted,
        total_added,
        total_deleted,
        total_lines: total_added + total_deleted,
        badge: format!(
            "Meaningful code +{meaningful_added} -{meaningful_deleted} · Total +{total_added} -{total_deleted}"
        ),
    }
}

pub fn build_batches(
    reviewable: &[ReviewableFile],
    max_files: usize,
    max_lines: usize,
) -> Vec<ReviewBatch> {
    let mut grouped: BTreeMap<String, Vec<&ReviewableFile>> = BTreeMap::new();
    for item in reviewable {
        grouped
            .entry(item.rule_group.clone())
            .or_default()
            .push(item);
    }
    let mut ordered_groups: Vec<String> = THEMATIC_GROUP_ORDER
        .iter()
        .filter(|g| grouped.contains_key(**g))
        .map(|g| (*g).to_string())
        .collect();
    for g in grouped.keys() {
        if !THEMATIC_GROUP_ORDER.contains(&g.as_str()) {
            ordered_groups.push(g.clone());
        }
    }

    let mut batches = Vec::new();
    for group in ordered_groups {
        let items = &grouped[&group];
        let mut cur_items: Vec<&ReviewableFile> = Vec::new();
        let mut cur_lines = 0usize;
        for item in items {
            let item_lines = item.added + item.deleted;
            if !cur_items.is_empty()
                && (cur_items.len() >= max_files
                    || (max_lines > 0 && cur_lines + item_lines > max_lines))
            {
                let batch_id = batches.len() + 1;
                batches.push(ReviewBatch {
                    batch_id,
                    rule_group: group.clone(),
                    guide_title: guide_title(&group).to_string(),
                    files: cur_items.iter().map(|x| x.path.clone()).collect(),
                    indices: cur_items.iter().map(|x| x.index).collect(),
                    changed_lines: cur_lines,
                    guide_step: String::new(),
                });
                cur_items.clear();
                cur_lines = 0;
            }
            cur_items.push(item);
            cur_lines += item_lines;
        }
        if !cur_items.is_empty() {
            let batch_id = batches.len() + 1;
            batches.push(ReviewBatch {
                batch_id,
                rule_group: group.clone(),
                guide_title: guide_title(&group).to_string(),
                files: cur_items.iter().map(|x| x.path.clone()).collect(),
                indices: cur_items.iter().map(|x| x.index).collect(),
                changed_lines: cur_lines,
                guide_step: String::new(),
            });
        }
    }
    let total_b = batches.len();
    for b in &mut batches {
        b.guide_step = format!("{} of {}", b.batch_id, total_b);
    }
    batches
}

pub fn collect_changes_from_patch_str(patch_text: &str) -> Vec<FileChange> {
    let mut records: BTreeMap<String, FileChange> = BTreeMap::new();
    let mut cur_path: Option<String> = None;
    for raw in patch_text.lines() {
        let line = raw.trim_end_matches('\r');
        if let Some(rest) = line.strip_prefix("diff --git ") {
            cur_path = rest.split_once(" b/").map(|(_, b)| b.trim().to_string());
            if let Some(ref p) = cur_path {
                records.entry(p.clone()).or_insert_with(|| FileChange {
                    path: p.clone(),
                    status: "M".to_string(),
                    added: 0,
                    deleted: 0,
                    binary: false,
                });
            }
            continue;
        }
        if let Some(ref p) = cur_path {
            if let Some(rec) = records.get_mut(p) {
                if line.starts_with("Binary files ") {
                    rec.binary = true;
                } else if line.starts_with("new file mode") {
                    rec.status = "A".to_string();
                } else if line.starts_with("deleted file mode") {
                    rec.status = "D".to_string();
                } else if line.starts_with('+') && !line.starts_with("+++") {
                    rec.added += 1;
                } else if line.starts_with('-') && !line.starts_with("---") {
                    rec.deleted += 1;
                }
            }
        }
    }
    records.into_values().collect()
}

pub fn collect_changes(
    repo: &Path,
    base: Option<&str>,
    head: Option<&str>,
    include_untracked: bool,
) -> Result<Vec<FileChange>, String> {
    let range_spec: Option<String> = match (base, head) {
        (Some(b), Some(h)) => Some(format!("{b}...{h}")),
        (Some(b), None) => Some(b.to_string()),
        (None, _) => {
            if run_git_nopager(repo, &["rev-parse", "--verify", "HEAD"]).code == 0 {
                Some("HEAD".to_string())
            } else {
                None
            }
        }
    };

    let mut records: BTreeMap<String, FileChange> = BTreeMap::new();
    if let Some(ref r) = range_spec {
        let status_res = run_git_nopager(
            repo,
            &[
                "diff",
                "--no-ext-diff",
                "--no-textconv",
                "--no-color",
                "--name-status",
                "-z",
                r,
            ],
        );
        if status_res.code != 0 {
            return Err(format!(
                "git diff --name-status failed: {}",
                status_res.stderr.trim()
            ));
        }
        let tokens: Vec<&str> = status_res
            .stdout
            .split('\0')
            .filter(|t| !t.is_empty())
            .collect();
        let mut idx = 0;
        while idx < tokens.len() {
            let st = tokens[idx];
            idx += 1;
            let rel = if (st.starts_with('R') || st.starts_with('C')) && idx + 1 < tokens.len() {
                let target = tokens[idx + 1];
                idx += 2;
                target
            } else if idx < tokens.len() {
                let target = tokens[idx];
                idx += 1;
                target
            } else {
                break;
            };
            let first = st.chars().next().unwrap_or('M').to_string();
            records.insert(
                rel.to_string(),
                FileChange {
                    path: rel.to_string(),
                    status: first,
                    added: 0,
                    deleted: 0,
                    binary: false,
                },
            );
        }

        let num_res = run_git_nopager(
            repo,
            &[
                "diff",
                "--no-ext-diff",
                "--no-textconv",
                "--no-color",
                "--numstat",
                "-z",
                r,
            ],
        );
        if num_res.code == 0 {
            let ntokens: Vec<&str> = num_res.stdout.split('\0').collect();
            let mut i = 0;
            while i < ntokens.len() {
                let entry = ntokens[i];
                i += 1;
                if entry.is_empty() {
                    continue;
                }
                let mut parts = entry.splitn(3, '\t');
                let (Some(add_s), Some(del_s), Some(path_part)) =
                    (parts.next(), parts.next(), parts.next())
                else {
                    continue;
                };
                let final_path = if path_part.is_empty() && i + 1 < ntokens.len() {
                    let target = ntokens[i + 1];
                    i += 2;
                    target
                } else {
                    path_part
                };
                let rec = records
                    .entry(final_path.to_string())
                    .or_insert_with(|| FileChange {
                        path: final_path.to_string(),
                        status: "M".to_string(),
                        added: 0,
                        deleted: 0,
                        binary: false,
                    });
                if add_s == "-" || del_s == "-" {
                    rec.binary = true;
                } else {
                    rec.added = add_s.parse().unwrap_or(0);
                    rec.deleted = del_s.parse().unwrap_or(0);
                }
            }
        }
    }

    if include_untracked {
        let untracked = run_git_nopager(repo, &["ls-files", "--others", "--exclude-standard", "-z"]);
        if untracked.code == 0 {
            for rel in untracked.stdout.split('\0') {
                if rel.is_empty() || records.contains_key(rel) {
                    continue;
                }
                let full = repo.join(rel);
                let mut is_bin = false;
                let mut lines = 0usize;
                if full.is_file() {
                    if let Ok(raw) = fs::read(&full) {
                        let sample = &raw[..raw.len().min(8192)];
                        is_bin = sample.contains(&0);
                        if !is_bin {
                            let s = String::from_utf8_lossy(&raw);
                            lines = s.lines().count();
                        }
                    }
                }
                records.insert(
                    rel.to_string(),
                    FileChange {
                        path: rel.to_string(),
                        status: "?".to_string(),
                        added: lines,
                        deleted: 0,
                        binary: is_bin,
                    },
                );
            }
        }
    }

    Ok(records.into_values().collect())
}

pub fn build_plan(
    repo: &Path,
    changes: Vec<FileChange>,
    base: Option<String>,
    head: Option<String>,
    max_batch_files: usize,
    max_batch_lines: usize,
    max_file_lines: usize,
) -> DiffPlan {
    let mut reviewable = Vec::new();
    let mut excluded = Vec::new();
    for rec in &changes {
        if let Some(reason) = why_excluded(
            &rec.path,
            &rec.status,
            rec.added,
            rec.deleted,
            rec.binary,
            max_file_lines,
        ) {
            excluded.push(ExcludedFile {
                path: rec.path.clone(),
                status: rec.status.clone(),
                added: rec.added,
                deleted: rec.deleted,
                binary: rec.binary,
                reason,
            });
        } else {
            let idx = reviewable.len() + 1;
            reviewable.push(ReviewableFile {
                path: rec.path.clone(),
                status: rec.status.clone(),
                added: rec.added,
                deleted: rec.deleted,
                binary: rec.binary,
                index: idx,
                rule_group: classify_rule_group(&rec.path).to_string(),
                meaningful_code: is_meaningful_code(rec),
            });
        }
    }
    let batches = build_batches(&reviewable, max_batch_files.max(1), max_batch_lines);
    let loc_summary = summarize_loc(&changes);
    DiffPlan {
        repo: repo.to_string_lossy().into_owned(),
        base,
        head,
        total_changed: changes.len(),
        reviewable_count: reviewable.len(),
        excluded_count: excluded.len(),
        loc_summary,
        reviewable,
        excluded,
        batches,
    }
}

pub fn verify_positions(repo: &Path, findings_path: &Path) -> Result<Vec<String>, String> {
    let raw = fs::read_to_string(findings_path)
        .map_err(|e| format!("failed to read findings {}: {e}", findings_path.display()))?;
    let data: Value = serde_json::from_str(&raw)
        .map_err(|e| format!("invalid findings JSON {}: {e}", findings_path.display()))?;
    let items: Vec<&Value> = if let Some(arr) = data.as_array() {
        arr.iter().collect()
    } else if let Some(arr) = data.get("findings").and_then(Value::as_array) {
        arr.iter().collect()
    } else {
        Vec::new()
    };

    let repo_real = dmb_core::paths::real_path(repo);
    let mut errors = Vec::new();
    let mut line_cache: HashMap<String, Option<usize>> = HashMap::new();
    for (idx_zero, item) in items.iter().enumerate() {
        let idx = idx_zero + 1;
        let rel = item
            .get("path")
            .and_then(Value::as_str)
            .unwrap_or("")
            .trim()
            .to_string();
        if rel.is_empty() {
            errors.push(format!("finding #{idx}: missing path"));
            continue;
        }
        let rel_path = Path::new(&rel);
        let has_traversal = rel_path.is_absolute()
            || rel.starts_with('/')
            || rel.starts_with('\\')
            || rel_path.components().any(|c| {
                matches!(
                    c,
                    std::path::Component::ParentDir
                        | std::path::Component::RootDir
                        | std::path::Component::Prefix(_)
                )
            });
        if has_traversal {
            errors.push(format!("finding #{idx}: path outside repo rejected: {rel}"));
            continue;
        }
        let target = repo.join(&rel);
        let target_real = dmb_core::paths::real_path(&target);
        if !dmb_core::paths::inside(&target_real, &repo_real) {
            errors.push(format!("finding #{idx}: path escapes repo: {rel}"));
            continue;
        }
        let max_lines = *line_cache.entry(rel.clone()).or_insert_with(|| {
            if !target.is_file() {
                None
            } else {
                fs::read(&target)
                    .ok()
                    .map(|b| String::from_utf8_lossy(&b).lines().count())
            }
        });
        let Some(max_l) = max_lines else {
            errors.push(format!("finding #{idx}: file does not exist in repo: {rel}"));
            continue;
        };
        for key in ["line", "start_line", "end_line"] {
            if let Some(val) = item.get(key) {
                if val.is_null() {
                    continue;
                }
                if val.as_i64() == Some(0) {
                    continue;
                }
                match val.as_i64() {
                    Some(v) if v >= 1 && (v as usize) <= max_l => {}
                    _ => errors.push(format!(
                        "finding #{idx}: {rel}:{val} out of range (1..{max_l})"
                    )),
                }
            }
        }
        if let (Some(s), Some(e)) = (
            item.get("start_line").and_then(Value::as_i64),
            item.get("end_line").and_then(Value::as_i64),
        ) {
            if s > 0 && e > 0 && e < s {
                errors.push(format!(
                    "finding #{idx}: {rel}:{s}-{e} has end_line < start_line"
                ));
            }
        }
    }
    Ok(errors)
}

// ============================================================================
// Unified diff + LCOV / Cobertura / Go coverprofile diff-coverage engine
// ============================================================================

fn normalize_cov_path(raw: &str) -> String {
    let mut s = raw.trim().replace('\\', "/");
    while let Some(rest) = s.strip_prefix("./") {
        s = rest.to_string();
    }
    s.trim_start_matches('/').to_string()
}

fn unquote_diff_path(raw: &str) -> String {
    let trimmed = raw.trim();
    if let Some(after_quote) = trimmed.strip_prefix('"') {
        let bytes = after_quote.as_bytes();
        let mut out: Vec<u8> = Vec::with_capacity(bytes.len());
        let mut i = 0;
        while i < bytes.len() {
            match bytes[i] {
                b'"' => break,
                b'\\' if i + 1 < bytes.len() => {
                    i += 1;
                    match bytes[i] {
                        b'a' => { out.push(0x07); i += 1; }
                        b'b' => { out.push(0x08); i += 1; }
                        b't' => { out.push(b'\t'); i += 1; }
                        b'n' => { out.push(b'\n'); i += 1; }
                        b'v' => { out.push(0x0b); i += 1; }
                        b'f' => { out.push(0x0c); i += 1; }
                        b'r' => { out.push(b'\r'); i += 1; }
                        b'"' => { out.push(b'"'); i += 1; }
                        b'\\' => { out.push(b'\\'); i += 1; }
                        b'0'..=b'7' => {
                            let mut val: u32 = 0;
                            let mut count = 0;
                            while i < bytes.len() && count < 3 && (b'0'..=b'7').contains(&bytes[i]) {
                                val = val * 8 + (bytes[i] - b'0') as u32;
                                i += 1;
                                count += 1;
                            }
                            out.push((val & 0xFF) as u8);
                        }
                        other => { out.push(other); i += 1; }
                    }
                }
                b => {
                    out.push(b);
                    i += 1;
                }
            }
        }
        String::from_utf8_lossy(&out).into_owned()
    } else {
        trimmed.split('\t').next().unwrap_or(trimmed).trim().to_string()
    }
}
pub fn parse_unified_diff_added_lines(diff_text: &str) -> BTreeMap<String, BTreeSet<usize>> {
    let mut added: BTreeMap<String, BTreeSet<usize>> = BTreeMap::new();
    let mut current_file: Option<String> = None;
    let mut cur_line: usize = 0;
    let mut old_rem: usize = 0;
    let mut new_rem: usize = 0;
    let mut in_hunk = false;
    let hunk_re = &pats().hunk_header;

    for raw in diff_text.lines() {
        let line = raw.trim_end_matches('\r');
        if in_hunk && (old_rem > 0 || new_rem > 0) {
            if line.starts_with('+') && new_rem > 0 {
                if let Some(ref file) = current_file {
                    added.entry(file.clone()).or_default().insert(cur_line);
                }
                cur_line += 1;
                new_rem -= 1;
                if old_rem == 0 && new_rem == 0 {
                    in_hunk = false;
                }
                continue;
            }
            if line.starts_with('-') && old_rem > 0 {
                old_rem -= 1;
                if old_rem == 0 && new_rem == 0 {
                    in_hunk = false;
                }
                continue;
            }
            if (line.starts_with(' ') || line.is_empty()) && old_rem > 0 && new_rem > 0 {
                cur_line += 1;
                old_rem -= 1;
                new_rem -= 1;
                if old_rem == 0 && new_rem == 0 {
                    in_hunk = false;
                }
                continue;
            }
            if line.starts_with('\\') {
                // "\ No newline at end of file" does not advance old or new counts.
                continue;
            }
            in_hunk = false;
            old_rem = 0;
            new_rem = 0;
        }
        if let Some(rest) = line.strip_prefix("diff --git ") {
            in_hunk = false;
            old_rem = 0;
            new_rem = 0;
            current_file = rest
                .split_once(" b/")
                .map(|(_, b)| normalize_cov_path(b.trim()));
            continue;
        }
        if let Some(rest) = line.strip_prefix("+++ ") {
            let unquoted = unquote_diff_path(rest);
            if unquoted == "/dev/null" {
                current_file = None;
            } else {
                let p = unquoted.strip_prefix("b/").unwrap_or(&unquoted);
                current_file = Some(normalize_cov_path(p));
            }
            in_hunk = false;
            old_rem = 0;
            new_rem = 0;
            continue;
        }
        if line.starts_with("--- ") {
            continue;
        }
        if let Some(caps) = hunk_re.captures(line) {
            old_rem = caps
                .get(1)
                .and_then(|m| m.as_str().parse().ok())
                .unwrap_or(1);
            cur_line = caps
                .get(2)
                .and_then(|m| m.as_str().parse().ok())
                .unwrap_or(1);
            new_rem = caps
                .get(3)
                .and_then(|m| m.as_str().parse().ok())
                .unwrap_or(1);
            in_hunk = old_rem > 0 || new_rem > 0;
            continue;
        }
    }
    added
}

pub fn parse_lcov(text: &str) -> BTreeMap<String, BTreeMap<usize, u64>> {
    let mut out: BTreeMap<String, BTreeMap<usize, u64>> = BTreeMap::new();
    let mut cur_file: Option<String> = None;
    for raw in text.lines() {
        let line = raw.trim();
        if let Some(sf) = line.strip_prefix("SF:") {
            cur_file = Some(normalize_cov_path(sf));
        } else if let Some(da) = line.strip_prefix("DA:") {
            if let Some(ref f) = cur_file {
                let mut parts = da.split(',');
                if let (Some(ln_s), Some(hits_s)) = (parts.next(), parts.next()) {
                    if let (Ok(ln), Ok(hits)) = (ln_s.trim().parse::<usize>(), hits_s.trim().parse::<u64>()) {
                        let entry = out.entry(f.clone()).or_default().entry(ln).or_insert(0);
                        *entry = (*entry).saturating_add(hits);
                    }
                }
            }
        } else if line == "end_of_record" {
            cur_file = None;
        }
    }
    out
}

pub fn parse_cobertura(xml: &str) -> BTreeMap<String, BTreeMap<usize, u64>> {
    let mut out: BTreeMap<String, BTreeMap<usize, u64>> = BTreeMap::new();
    let p = pats();
    let mut cur_file: Option<String> = None;
    let mut pos = 0usize;

    while pos < xml.len() {
        let next_class = p.cobertura_class.find_at(xml, pos);
        let next_line = p.cobertura_line.find_at(xml, pos);
        let next_end = xml[pos..].find("</class>").map(|i| pos + i);

        let min_start = [
            next_class.map(|m| m.start()),
            next_line.map(|m| m.start()),
            next_end,
        ]
        .into_iter()
        .flatten()
        .min();

        let Some(start) = min_start else {
            break;
        };

        if next_class.map(|m| m.start()) == Some(start) {
            let m = next_class.expect("checked invariant");
            if let Some(caps) = p.cobertura_class.captures(m.as_str()) {
                cur_file = Some(normalize_cov_path(&caps[1]));
            }
            pos = m.end();
        } else if next_end == Some(start) {
            cur_file = None;
            pos = start + "</class>".len();
        } else if let Some(m) = next_line {
            if let Some(ref f) = cur_file {
                if let Some(caps) = p.cobertura_line.captures(m.as_str()) {
                    let (ln_s, hits_s) = if caps.get(1).is_some() {
                        (&caps[1], &caps[2])
                    } else {
                        (&caps[4], &caps[3])
                    };
                    if let (Ok(ln), Ok(hits)) = (ln_s.parse::<usize>(), hits_s.parse::<u64>()) {
                        let entry = out.entry(f.clone()).or_default().entry(ln).or_insert(0);
                        *entry = (*entry).saturating_add(hits);
                    }
                }
            }
            pos = m.end();
        } else {
            break;
        }
    }
    out
}

pub fn parse_go_cover(text: &str) -> BTreeMap<String, BTreeMap<usize, u64>> {
    let mut out: BTreeMap<String, BTreeMap<usize, u64>> = BTreeMap::new();
    let re = &pats().go_cover_line;
    for raw in text.lines() {
        let line = raw.trim();
        if line.is_empty() || line.starts_with("mode:") {
            continue;
        }
        if let Some(caps) = re.captures(line) {
            let file = normalize_cov_path(&caps[1]);
            let start_l: usize = caps[2].parse().unwrap_or(0);
            let end_l: usize = caps[3].parse().unwrap_or(0);
            let count: u64 = caps[4].parse().unwrap_or(0);
            if start_l == 0 || end_l < start_l {
                continue;
            }
            let file_map = out.entry(file).or_default();
            for ln in start_l..=end_l {
                let entry = file_map.entry(ln).or_insert(0);
                *entry = (*entry).max(count);
            }
        }
    }
    out
}

pub fn detect_and_parse_coverage(
    text: &str,
    hint: Option<&str>,
) -> Result<(String, BTreeMap<String, BTreeMap<usize, u64>>), String> {
    let fmt = match hint {
        Some("lcov") => "lcov",
        Some("cobertura") => "cobertura",
        Some("gocover") | Some("go") => "gocover",
        _ => {
            let trimmed = text.trim_start();
            if trimmed.starts_with("mode:") {
                "gocover"
            } else if trimmed.starts_with('<') || trimmed.contains("<coverage") || trimmed.contains("<class ") {
                "cobertura"
            } else if text.contains("SF:") && text.contains("DA:") {
                "lcov"
            } else if text.lines().any(|l| pats().go_cover_line.is_match(l.trim())) {
                "gocover"
            } else {
                return Err("unable to detect coverage report format (expected LCOV, Cobertura XML, or Go coverprofile)".to_string());
            }
        }
    };
    let data = match fmt {
        "lcov" => parse_lcov(text),
        "cobertura" => parse_cobertura(text),
        "gocover" => parse_go_cover(text),
        _ => unreachable!(),
    };
    Ok((fmt.to_string(), data))
}

fn find_coverage_for_file<'a>(
    diff_path: &str,
    cov: &'a BTreeMap<String, BTreeMap<usize, u64>>,
) -> Option<&'a BTreeMap<usize, u64>> {
    if let Some(exact) = cov.get(diff_path) {
        return Some(exact);
    }
    let suffix = format!("/{diff_path}");
    for (k, v) in cov {
        if k.ends_with(&suffix) || diff_path.ends_with(&format!("/{k}")) {
            return Some(v);
        }
    }
    None
}

fn collapse_hunks(lines: &[usize]) -> Vec<LineHunk> {
    let mut hunks = Vec::new();
    for &ln in lines {
        if let Some(last) = hunks.last_mut() {
            let last: &mut LineHunk = last;
            if ln == last.end_line + 1 {
                last.end_line = ln;
                continue;
            }
        }
        hunks.push(LineHunk {
            start_line: ln,
            end_line: ln,
        });
    }
    hunks
}

pub fn compute_diff_coverage(
    format: &str,
    added_by_file: &BTreeMap<String, BTreeSet<usize>>,
    coverage_by_file: &BTreeMap<String, BTreeMap<usize, u64>>,
) -> DiffCoverageReport {
    let mut total_changed_lines = 0usize;
    let mut instrumented_changed_lines = 0usize;
    let mut covered_changed_lines = 0usize;
    let mut files = Vec::new();

    for (path, lines) in added_by_file {
        let changed_count = lines.len();
        total_changed_lines += changed_count;
        let mut file_inst = 0usize;
        let mut file_cov = 0usize;
        let mut uncovered_lines_vec = Vec::new();

        if let Some(file_map) = find_coverage_for_file(path, coverage_by_file) {
            for &ln in lines {
                if let Some(&hits) = file_map.get(&ln) {
                    file_inst += 1;
                    if hits > 0 {
                        file_cov += 1;
                    } else {
                        uncovered_lines_vec.push(ln);
                    }
                }
            }
        }

        instrumented_changed_lines += file_inst;
        covered_changed_lines += file_cov;
        let file_uncov = file_inst.saturating_sub(file_cov);
        let pct = if file_inst == 0 {
            if changed_count > 0 { 0.0 } else { 100.0 }
        } else {
            ((file_cov as f64) * 10000.0 / (file_inst as f64)).round() / 100.0
        };
        files.push(FileCoverageBreakdown {
            path: path.clone(),
            changed_lines: changed_count,
            instrumented_lines: file_inst,
            covered_lines: file_cov,
            uncovered_lines: file_uncov,
            coverage_percent: pct,
            uncovered_hunks: collapse_hunks(&uncovered_lines_vec),
        });
    }

    let uncovered_changed_lines = instrumented_changed_lines.saturating_sub(covered_changed_lines);
    let coverage_percent = if instrumented_changed_lines == 0 {
        if total_changed_lines > 0 { 0.0 } else { 100.0 }
    } else {
        ((covered_changed_lines as f64) * 10000.0 / (instrumented_changed_lines as f64)).round()
            / 100.0
    };
    DiffCoverageReport {
        format: format.to_string(),
        total_changed_lines,
        instrumented_changed_lines,
        covered_changed_lines,
        uncovered_changed_lines,
        coverage_percent,
        files,
    }
}

// ============================================================================
// Part 2: pr-agent (local workflow orchestrator + OAuth guard + proxy router)
// ============================================================================

pub fn scrubbed_env_from(
    vars: impl IntoIterator<Item = (String, String)>,
    keep_github: bool,
) -> BTreeMap<String, String> {
    let re = &pats().credential_env;
    let mut out = BTreeMap::new();
    for (k, v) in vars {
        let up = k.to_ascii_uppercase();
        if (keep_github && GITHUB_TOKEN_VARS.contains(&up.as_str())) || !re.is_match(&up) {
            out.insert(k, v);
        }
    }
    out
}

pub fn scrubbed_env(keep_github: bool) -> BTreeMap<String, String> {
    scrubbed_env_from(std::env::vars(), keep_github)
}

/// Flatten OpenAI chat messages and defang `@path` mentions with a word joiner (`\u{2060}`).
pub fn flatten_messages(messages: &[Value]) -> String {
    let mut parts = Vec::with_capacity(messages.len());
    for msg in messages {
        let role = msg.get("role").and_then(Value::as_str).unwrap_or("user");
        let content = match msg.get("content") {
            Some(Value::String(s)) => s.clone(),
            Some(Value::Array(arr)) => arr
                .iter()
                .filter_map(|p| p.get("text").and_then(Value::as_str))
                .collect::<Vec<_>>()
                .join("\n"),
            _ => String::new(),
        };
        parts.push(format!("<{role}>\n{content}\n</{role}>"));
    }
    let joined = parts.join("\n\n");
    defang_at_mentions(&joined)
}

pub fn defang_at_mentions(text: &str) -> String {
    let mut out = String::with_capacity(text.len() + 16);
    let chars: Vec<char> = text.chars().collect();
    for (i, &ch) in chars.iter().enumerate() {
        out.push(ch);
        if ch == '@' && i + 1 < chars.len() && !chars[i + 1].is_whitespace() {
            out.push('\u{2060}');
        }
    }
    out
}

/// Verify that `agent_dir/agent.db` holds only OAuth credentials for `model`'s provider,
/// with no `models.{yml,yaml,json}` rerouting or credential-shaped `.env` variables.
pub fn verify_oauth_store(
    agent_dir: &Path,
    model: &str,
    extra_env_dirs: &[PathBuf],
) -> Result<BTreeSet<String>, String> {
    let Some((provider, _)) = model.split_once('/') else {
        return Err(format!(
            "pr-agent: name the provider in --model (e.g. anthropic/{model}), so the run can be checked against an OAuth login"
        ));
    };
    if DISCOVERY_PROVIDERS.contains(&provider) {
        return Err(format!(
            "pr-agent: `{provider}` is also a discovery source and would be disabled; pick another --model"
        ));
    }
    if std::env::var("OMP_AUTH_BROKER_URL").is_ok_and(|v| !v.is_empty())
        || std::env::var("PI_AUTH_BROKER_URL").is_ok_and(|v| !v.is_empty())
    {
        return Err(
            "pr-agent: auth broker URL is set, so logins cannot be checked locally".to_string(),
        );
    }

    let db_path = agent_dir.join("agent.db");
    if !db_path.is_file() {
        return Err(format!(
            "pr-agent: cannot find auth store ({}) to confirm an OAuth login",
            db_path.display()
        ));
    }
    let conn = Connection::open_with_flags(&db_path, OpenFlags::SQLITE_OPEN_READ_ONLY)
        .map_err(|e| format!("pr-agent: cannot open auth store {}: {e}", db_path.display()))?;
    let mut stmt = conn
        .prepare(
            "SELECT id, provider, credential_type FROM auth_credentials WHERE disabled_cause IS NULL",
        )
        .map_err(|e| format!("pr-agent: cannot query auth_credentials: {e}"))?;

    let mut kinds: BTreeSet<String> = BTreeSet::new();
    let mut ids: BTreeSet<String> = BTreeSet::new();
    let rows = stmt
        .query_map([], |row| {
            let id: Value = match row.get_ref(0)? {
                rusqlite::types::ValueRef::Integer(n) => json!(n.to_string()),
                rusqlite::types::ValueRef::Text(t) => json!(String::from_utf8_lossy(t).into_owned()),
                _ => json!(""),
            };
            let prov: String = row.get(1)?;
            let kind: String = row.get(2)?;
            Ok((id.as_str().unwrap_or("").to_string(), prov, kind))
        })
        .map_err(|e| format!("pr-agent: failed reading auth_credentials: {e}"))?;

    for row in rows {
        let (id, prov, kind) = row.map_err(|e| format!("pr-agent: row decode failed: {e}"))?;
        if prov == provider {
            kinds.insert(kind);
            ids.insert(id);
        }
    }

    if kinds.len() != 1 || !kinds.contains("oauth") || ids.is_empty() || ids.contains("") {
        return Err(format!(
            "pr-agent: `{provider}` logins are {:?}, not OAuth only",
            kinds
        ));
    }

    for name in ["models.yml", "models.yaml", "models.json"] {
        let p = agent_dir.join(name);
        if p.is_file() {
            return Err(format!(
                "pr-agent: {} can reroute or re-key `{provider}`; move it aside to run",
                p.display()
            ));
        }
    }

    let mut scan_dirs: Vec<PathBuf> = vec![agent_dir.to_path_buf()];
    if let Some(parent) = agent_dir.parent() {
        scan_dirs.push(parent.to_path_buf());
    }
    scan_dirs.extend_from_slice(extra_env_dirs);
    let mut seen_paths = HashSet::new();
    for dir in scan_dirs {
        let env_file = dir.join(".env");
        if !seen_paths.insert(env_file.clone()) || !env_file.is_file() {
            continue;
        }
        {
            let text = fs::read_to_string(&env_file)
                .map_err(|_| "pr-agent: cannot read .env policy input; check read permissions".to_string())?;
            let mut risky = BTreeSet::new();
            for caps in pats().env_var_line.captures_iter(&text) {
                let var = caps[1].to_string();
                let up = var.to_ascii_uppercase();
                let ignored = !provider.starts_with("github")
                    && GITHUB_TOKEN_VARS.contains(&up.as_str());
                if !ignored && pats().credential_env.is_match(&up) {
                    risky.insert(var);
                }
            }
            if !risky.is_empty() {
                return Err(format!(
                    "pr-agent: {} sets {}, which could bill an API key or reroute the login",
                    env_file.display(),
                    risky.into_iter().collect::<Vec<_>>().join(", ")
                ));
            }
        }
    }

    Ok(ids)
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct CompletionUsage {
    pub prompt_tokens: u64,
    pub completion_tokens: u64,
    pub total_tokens: u64,
}

pub type CompletionFn = Arc<dyn Fn(&[Value]) -> Result<(String, CompletionUsage), String> + Send + Sync>;

#[derive(Clone)]
pub struct ProxyState {
    pub secret: String,
    pub model_name: String,
    pub completer: CompletionFn,
    pub call_lock: Arc<Mutex<()>>,
    pub failures: Arc<Mutex<Vec<String>>>,
}

fn proxy_authorized(headers: &HeaderMap, secret: &str) -> bool {
    let host = headers
        .get("host")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("")
        .split(':')
        .next()
        .unwrap_or("");
    if host != "127.0.0.1" && host != "localhost" {
        return false;
    }
    let expected = format!("Bearer {secret}");
    let got = headers
        .get("authorization")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("");
    constant_time_eq(got.as_bytes(), expected.as_bytes())
}

async fn proxy_models(State(state): State<ProxyState>, headers: HeaderMap) -> impl IntoResponse {
    if !proxy_authorized(&headers, &state.secret) {
        return (
            StatusCode::UNAUTHORIZED,
            Json(json!({"error": {"message": "unauthorized"}})),
        )
            .into_response();
    }
    (
        StatusCode::OK,
        Json(json!({
            "object": "list",
            "data": [{"id": state.model_name, "object": "model"}]
        })),
    )
        .into_response()
}

async fn proxy_completions(
    State(state): State<ProxyState>,
    headers: HeaderMap,
    Json(body): Json<Value>,
) -> impl IntoResponse {
    if !proxy_authorized(&headers, &state.secret) {
        return (
            StatusCode::UNAUTHORIZED,
            Json(json!({"error": {"message": "unauthorized"}})),
        )
            .into_response();
    }
    let Some(messages) = body.get("messages").and_then(Value::as_array) else {
        return (
            StatusCode::BAD_REQUEST,
            Json(json!({"error": {"message": "invalid request body"}})),
        )
            .into_response();
    };
    if !messages.iter().all(Value::is_object) {
        return (
            StatusCode::BAD_REQUEST,
            Json(json!({"error": {"message": "invalid request body"}})),
        )
            .into_response();
    }

    let _guard = state.call_lock.lock().await;
    {
        let failures = state.failures.lock().await;
        if let Some(first) = failures.first() {
            return (
                StatusCode::INTERNAL_SERVER_ERROR,
                Json(json!({
                    "error": {
                        "message": format!("an earlier call failed: {first}"),
                        "type": "server_error"
                    }
                })),
            )
                .into_response();
        }
    }

    let res = (state.completer)(messages);
    let (raw_text, usage) = match res {
        Ok(pair) => pair,
        Err(err) => {
            let truncated: String = err.chars().take(300).collect();
            state.failures.lock().await.push(truncated);
            return (
                StatusCode::INTERNAL_SERVER_ERROR,
                Json(json!({"error": {"message": err, "type": "server_error"}})),
            )
                .into_response();
        }
    };
    let text = raw_text.replace('\u{2060}', "");
    let created = dmb_core::time::now_unix_secs();
    let req_model = body
        .get("model")
        .and_then(Value::as_str)
        .unwrap_or(&state.model_name);
    let req_id = format!("chatcmpl-{}", &Uuid::new_v4().simple().to_string()[..12]);

    if body.get("stream").and_then(Value::as_bool).unwrap_or(false) {
        let c1 = json!({
            "id": req_id,
            "object": "chat.completion.chunk",
            "created": created,
            "model": req_model,
            "choices": [{"index": 0, "delta": {"role": "assistant", "content": text}, "finish_reason": Value::Null}]
        });
        let c2 = json!({
            "id": req_id,
            "object": "chat.completion.chunk",
            "created": created,
            "model": req_model,
            "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]
        });
        let sse = format!("data: {c1}\n\ndata: {c2}\n\ndata: [DONE]\n\n");
        return (
            StatusCode::OK,
            [("content-type", "text/event-stream")],
            sse,
        )
            .into_response();
    }

    (
        StatusCode::OK,
        Json(json!({
            "id": req_id,
            "object": "chat.completion",
            "created": created,
            "model": req_model,
            "choices": [{
                "index": 0,
                "message": {"role": "assistant", "content": text},
                "finish_reason": "stop"
            }],
            "usage": usage,
        })),
    )
        .into_response()
}

pub fn build_openai_proxy_router(state: ProxyState) -> Router {
    Router::new()
        .route("/v1/models", get(proxy_models))
        .route("/v1/chat/completions", post(proxy_completions))
        .route("/chat/completions", post(proxy_completions))
        .with_state(state)
}

pub fn parse_pr_url(url: &str) -> Option<(String, u64)> {
    let caps = pats().pr_url.captures(url.trim())?;
    let repo = caps[1].to_string();
    let num: u64 = caps[2].parse().ok()?;
    Some((repo, num))
}

pub fn render_pr_workflow_markdown(
    command: &str,
    repo: &str,
    pr_number: u64,
    title: &str,
    plan: &DiffPlan,
    question: Option<&str>,
) -> String {
    let mut out = String::new();
    match command {
        "describe" => {
            out.push_str(&format!("## PR Description — `{repo}#{pr_number}`\n\n"));
            if !title.is_empty() {
                out.push_str(&format!("**Title:** {title}\n\n"));
            }
            out.push_str(&format!("**Scope:** {}\n\n", plan.loc_summary.badge));
            out.push_str("### Thematic Breakdown\n\n");
            for b in &plan.batches {
                out.push_str(&format!(
                    "- **{}** ({} file(s), {} lines): {}\n",
                    b.guide_title,
                    b.files.len(),
                    b.changed_lines,
                    b.files.join(", ")
                ));
            }
            if !plan.excluded.is_empty() {
                out.push_str("\n### Excluded Files\n\n");
                for ex in &plan.excluded {
                    out.push_str(&format!("- `{}` ({})\n", ex.path, ex.reason));
                }
            }
        }
        "improve" => {
            out.push_str(&format!("## PR Improvement Suggestions — `{repo}#{pr_number}`\n\n"));
            out.push_str(&format!("{}\n\n", plan.loc_summary.badge));
            let has_security = plan.reviewable.iter().any(|r| r.rule_group == "auth_security");
            let has_tests = plan.reviewable.iter().any(|r| r.rule_group == "tests");
            if has_security {
                out.push_str("- **Security boundary touched:** verify auth/permission checks and negative tests for every modified security file.\n");
            }
            if !has_tests && plan.loc_summary.meaningful_lines > 0 {
                out.push_str("- **Missing tests:** meaningful code changed without accompanying test file edits.\n");
            }
            for f in &plan.reviewable {
                if f.added + f.deleted > 300 {
                    out.push_str(&format!(
                        "- **Large diff in `{}`** (+{} -{}): consider splitting cohesive helpers to simplify review.\n",
                        f.path, f.added, f.deleted
                    ));
                }
            }
            if !has_security && (has_tests || plan.loc_summary.meaningful_lines == 0) {
                out.push_str("- Diff is well-scoped across thematic batches; no structural improvement warnings.\n");
            }
        }
        "ask" => {
            out.push_str(&format!("## PR Q&A — `{repo}#{pr_number}`\n\n"));
            if let Some(q) = question {
                out.push_str(&format!("**Question:** {q}\n\n"));
            }
            out.push_str(&format!(
                "Analyzed {} changed file(s) ({} reviewable, {} excluded). {}\n",
                plan.total_changed, plan.reviewable_count, plan.excluded_count, plan.loc_summary.badge
            ));
        }
        _ => {
            out.push_str(&format!("## PR Reviewer Guide — `{repo}#{pr_number}`\n\n"));
            if !title.is_empty() {
                out.push_str(&format!("**PR:** {title}\n\n"));
            }
            out.push_str(&format!(
                "- **Diff summary:** {} reviewable, {} excluded — {}\n\n",
                plan.reviewable_count, plan.excluded_count, plan.loc_summary.badge
            ));
            out.push_str("### Recommended focus areas\n\n");
            for b in &plan.batches {
                out.push_str(&format!(
                    "- **{}** (guide {}, {} lines): {}\n",
                    b.guide_title,
                    b.guide_step,
                    b.changed_lines,
                    b.files.join(", ")
                ));
            }
        }
    }
    out
}

// ============================================================================
// CLI entrypoints: `diff-coverage` and `pr-agent`
// ============================================================================

fn print_diff_coverage_help() {
    println!(
        "dmb diff-coverage — deterministic PR file review planner, verifier, and LCOV/Cobertura/Go diff coverage\n\
Usage:\n\
  dmb diff-coverage plan [<repo>] [--repo DIR] [--diff FILE] [--base REF] [--head REF] [--include-untracked] [--max-batch-files N] [--max-batch-lines N] [--max-file-lines N] [--out FILE] [--json]\n\
  dmb diff-coverage verify <plan.json> [--repo DIR] [--reviewed FILE ...] [--skipped PATH=REASON ...] [--all-reviewed] [--findings FILE] [--json]\n\
  dmb diff-coverage report [--diff FILE | --repo DIR --base REF [--head REF]] (--coverage FILE | --lcov FILE | --cobertura FILE | --gocover FILE) [--min-pct N] [--json]"
    );
}

pub fn run_diff_coverage(args: &[String]) -> ExitCode {
    if args.is_empty() || matches!(args[0].as_str(), "-h" | "--help" | "help") {
        print_diff_coverage_help();
        return ExitCode::SUCCESS;
    }

    let first = args[0].as_str();
    let has_cov_flag = args.iter().any(|a| {
        matches!(
            a.as_str(),
            "--coverage" | "--lcov" | "--cobertura" | "--gocover"
        )
    });

    if first == "plan" {
        return cli_plan(&args[1..]);
    }
    if first == "verify" {
        return cli_verify(&args[1..]);
    }
    if first == "report" || first == "coverage" || has_cov_flag {
        let rest = if first == "report" || first == "coverage" {
            &args[1..]
        } else {
            args
        };
        return cli_coverage_report(rest);
    }

    eprintln!("diff-coverage: unknown subcommand {first:?}");
    print_diff_coverage_help();
    ExitCode::from(2)
}

fn cli_plan(args: &[String]) -> ExitCode {
    let mut repo_pos: Option<String> = None;
    let mut repo_flag: Option<String> = None;
    let mut diff_path: Option<String> = None;
    let mut base: Option<String> = None;
    let mut head: Option<String> = None;
    let mut include_untracked = false;
    let mut max_batch_files: usize = 10;
    let mut max_batch_lines: usize = 400;
    let mut max_file_lines: usize = 1500;
    let mut out_file: Option<String> = None;
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--repo" if i + 1 < args.len() => {
                repo_flag = Some(args[i + 1].clone());
                i += 2;
            }
            "--diff" if i + 1 < args.len() => {
                diff_path = Some(args[i + 1].clone());
                i += 2;
            }
            "--base" if i + 1 < args.len() => {
                base = Some(args[i + 1].clone());
                i += 2;
            }
            "--head" if i + 1 < args.len() => {
                head = Some(args[i + 1].clone());
                i += 2;
            }
            "--include-untracked" => {
                include_untracked = true;
                i += 1;
            }
            "--max-batch-files" if i + 1 < args.len() => {
                max_batch_files = args[i + 1].parse().unwrap_or(10);
                i += 2;
            }
            "--max-batch-lines" if i + 1 < args.len() => {
                max_batch_lines = args[i + 1].parse().unwrap_or(400);
                i += 2;
            }
            "--max-file-lines" if i + 1 < args.len() => {
                max_file_lines = args[i + 1].parse().unwrap_or(1500);
                i += 2;
            }
            "--out" if i + 1 < args.len() => {
                out_file = Some(args[i + 1].clone());
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            s if !s.starts_with('-') && repo_pos.is_none() => {
                repo_pos = Some(s.to_string());
                i += 1;
            }
            other => {
                eprintln!("diff-coverage plan: unknown argument {other:?}");
                return ExitCode::from(2);
            }
        }
    }

    let repo_arg = repo_flag.or(repo_pos).unwrap_or_else(|| ".".to_string());
    let repo_abs = dmb_core::paths::real_path(Path::new(&repo_arg));
    let (repo, changes) = if let Some(ref dp) = diff_path {
        let Ok(patch) = fs::read_to_string(dp) else {
            eprintln!("diff-coverage plan: cannot read diff file {dp}");
            return ExitCode::FAILURE;
        };
        let resolved = git_root(&repo_abs).unwrap_or(repo_abs);
        (resolved, collect_changes_from_patch_str(&patch))
    } else {
        let root = match git_root(&repo_abs) {
            Ok(r) => r,
            Err(e) => {
                eprintln!("diff-coverage plan: {e}");
                return ExitCode::FAILURE;
            }
        };
        match collect_changes(&root, base.as_deref(), head.as_deref(), include_untracked) {
            Ok(c) => (root, c),
            Err(e) => {
                eprintln!("diff-coverage plan: {e}");
                return ExitCode::FAILURE;
            }
        }
    };

    let plan = build_plan(
        &repo,
        changes,
        base,
        head,
        max_batch_files,
        max_batch_lines,
        max_file_lines,
    );
    let rendered = dmb_core::json::to_pretty(&plan);
    if let Some(ref out_p) = out_file {
        if let Err(e) = atomic_write_text(Path::new(out_p), &format!("{rendered}\n")) {
            eprintln!("diff-coverage plan: failed writing {out_p}: {e}");
            return ExitCode::FAILURE;
        }
    }
    if as_json {
        println!("{rendered}");
    } else {
        println!(
            "diff-plan: {} reviewable, {} excluded, {} guide section(s) — {}",
            plan.reviewable_count,
            plan.excluded_count,
            plan.batches.len(),
            plan.loc_summary.badge
        );
        for b in &plan.batches {
            println!(
                "  guide {} [{}: {}] ({} files, {} lines): {}",
                b.guide_step,
                b.rule_group,
                b.guide_title,
                b.files.len(),
                b.changed_lines,
                b.files.join(", ")
            );
        }
        for ex in &plan.excluded {
            println!("  excluded: {} ({})", ex.path, ex.reason);
        }
    }
    ExitCode::SUCCESS
}

fn cli_verify(args: &[String]) -> ExitCode {
    let mut plan_path: Option<String> = None;
    let mut repo_flag: Option<String> = None;
    let mut reviewed: BTreeSet<String> = BTreeSet::new();
    let mut skipped: BTreeMap<String, String> = BTreeMap::new();
    let mut all_reviewed = false;
    let mut findings: Option<String> = None;
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--repo" if i + 1 < args.len() => {
                repo_flag = Some(args[i + 1].clone());
                i += 2;
            }
            "--reviewed" => {
                i += 1;
                while i < args.len() && !args[i].starts_with('-') {
                    reviewed.insert(args[i].clone());
                    i += 1;
                }
            }
            "--skipped" => {
                i += 1;
                while i < args.len() && !args[i].starts_with('-') {
                    let entry = &args[i];
                    let Some((p, r)) = entry.split_once('=') else {
                        eprintln!("--skipped expects <path>=<reason>, got: {entry}");
                        return ExitCode::from(2);
                    };
                    if r.trim().is_empty() {
                        eprintln!("--skipped requires a non-empty reason for {p}");
                        return ExitCode::from(2);
                    }
                    skipped.insert(p.to_string(), r.trim().to_string());
                    i += 1;
                }
            }
            "--all-reviewed" => {
                all_reviewed = true;
                i += 1;
            }
            "--findings" if i + 1 < args.len() => {
                findings = Some(args[i + 1].clone());
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            s if !s.starts_with('-') && plan_path.is_none() => {
                plan_path = Some(s.to_string());
                i += 1;
            }
            other => {
                eprintln!("diff-coverage verify: unknown argument {other:?}");
                return ExitCode::from(2);
            }
        }
    }

    let Some(pp) = plan_path else {
        eprintln!("diff-coverage verify: missing <plan.json>");
        return ExitCode::from(2);
    };
    let Ok(plan_raw) = fs::read_to_string(&pp) else {
        eprintln!("diff-coverage verify: cannot read {pp}");
        return ExitCode::FAILURE;
    };
    let plan: DiffPlan = match serde_json::from_str(&plan_raw) {
        Ok(p) => p,
        Err(e) => {
            eprintln!("diff-coverage verify: invalid plan JSON: {e}");
            return ExitCode::FAILURE;
        }
    };
    let repo = repo_flag
        .map(|r| dmb_core::paths::real_path(Path::new(&r)))
        .unwrap_or_else(|| PathBuf::from(&plan.repo));
    let expected: Vec<String> = plan.reviewable.iter().map(|r| r.path.clone()).collect();
    if all_reviewed {
        for p in &expected {
            if !skipped.contains_key(p) {
                reviewed.insert(p.clone());
            }
        }
    }
    let missing: Vec<String> = expected
        .iter()
        .filter(|p| !reviewed.contains(*p) && !skipped.contains_key(*p))
        .cloned()
        .collect();
    let pos_errors = match findings {
        Some(ref fp) => match verify_positions(&repo, Path::new(fp)) {
            Ok(errs) => errs,
            Err(e) => {
                eprintln!("diff-coverage verify: {e}");
                return ExitCode::FAILURE;
            }
        },
        None => Vec::new(),
    };
    let total = expected.len();
    let rev_count = expected.iter().filter(|p| reviewed.contains(*p)).count();
    let skip_count = expected
        .iter()
        .filter(|p| skipped.contains_key(*p) && !reviewed.contains(*p))
        .count();
    let coverage_rate = if total == 0 {
        1.0
    } else {
        ((rev_count as f64 / total as f64) * 10_000.0).round() / 10_000.0
    };
    let ok = missing.is_empty() && pos_errors.is_empty();
    let report = VerifyReport {
        ok,
        total_files: total,
        reviewed_files: rev_count,
        skipped_files: skip_count,
        excluded_files: plan.excluded_count,
        coverage_rate,
        missing_files: missing,
        skipped,
        position_errors: pos_errors,
    };
    if as_json {
        println!("{}", dmb_core::json::to_pretty(&report));
    } else {
        println!(
            "coverage: {}/{} reviewable files ({} excluded, {} skipped, rate={:.0}%)",
            report.reviewed_files,
            report.total_files,
            report.excluded_files,
            report.skipped_files,
            report.coverage_rate * 100.0
        );
        for p in &report.missing_files {
            println!("  MISSING: {p}");
        }
        for err in &report.position_errors {
            println!("  POSITION: {err}");
        }
    }
    if ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::FAILURE
    }
}

fn cli_coverage_report(args: &[String]) -> ExitCode {
    let mut diff_file: Option<String> = None;
    let mut repo_dir: String = ".".to_string();
    let mut base: Option<String> = None;
    let mut head: Option<String> = None;
    let mut cov_file: Option<String> = None;
    let mut cov_hint: Option<&str> = None;
    let mut min_pct: Option<f64> = None;
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--diff" if i + 1 < args.len() => {
                diff_file = Some(args[i + 1].clone());
                i += 2;
            }
            "--repo" if i + 1 < args.len() => {
                repo_dir = args[i + 1].clone();
                i += 2;
            }
            "--base" if i + 1 < args.len() => {
                base = Some(args[i + 1].clone());
                i += 2;
            }
            "--head" if i + 1 < args.len() => {
                head = Some(args[i + 1].clone());
                i += 2;
            }
            "--coverage" if i + 1 < args.len() => {
                cov_file = Some(args[i + 1].clone());
                cov_hint = None;
                i += 2;
            }
            "--lcov" if i + 1 < args.len() => {
                cov_file = Some(args[i + 1].clone());
                cov_hint = Some("lcov");
                i += 2;
            }
            "--cobertura" if i + 1 < args.len() => {
                cov_file = Some(args[i + 1].clone());
                cov_hint = Some("cobertura");
                i += 2;
            }
            "--gocover" if i + 1 < args.len() => {
                cov_file = Some(args[i + 1].clone());
                cov_hint = Some("gocover");
                i += 2;
            }
            "--min-pct" => {
                if i + 1 >= args.len() {
                    eprintln!("diff-coverage report: --min-pct requires a finite number in 0..=100");
                    return ExitCode::from(2);
                }
                match args[i + 1].trim().parse::<f64>() {
                    Ok(v) if v.is_finite() && (0.0..=100.0).contains(&v) => {
                        min_pct = Some(v);
                    }
                    _ => {
                        eprintln!(
                            "diff-coverage report: invalid --min-pct {:?} (expected finite number in 0..=100)",
                            args[i + 1]
                        );
                        return ExitCode::from(2);
                    }
                }
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other => {
                eprintln!("diff-coverage report: unknown argument {other:?}");
                return ExitCode::from(2);
            }
        }
    }

    let Some(cf) = cov_file else {
        eprintln!("diff-coverage report: pass --coverage, --lcov, --cobertura, or --gocover");
        return ExitCode::from(2);
    };
    let cov_text = match fs::read_to_string(&cf) {
        Ok(t) => t,
        Err(e) => {
            eprintln!("diff-coverage report: failed reading {cf}: {e}");
            return ExitCode::FAILURE;
        }
    };
    let (fmt, cov_map) = match detect_and_parse_coverage(&cov_text, cov_hint) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("diff-coverage report: {e}");
            return ExitCode::FAILURE;
        }
    };

    let diff_text = if let Some(df) = diff_file {
        match fs::read_to_string(&df) {
            Ok(t) => t,
            Err(e) => {
                eprintln!("diff-coverage report: failed reading diff {df}: {e}");
                return ExitCode::FAILURE;
            }
        }
    } else {
        let root = match git_root(Path::new(&repo_dir)) {
            Ok(r) => r,
            Err(e) => {
                eprintln!("diff-coverage report: {e}");
                return ExitCode::FAILURE;
            }
        };
        let range = match (base.as_deref(), head.as_deref()) {
            (Some(b), Some(h)) => format!("{b}...{h}"),
            (Some(b), None) => b.to_string(),
            _ => "HEAD".to_string(),
        };
        let res = run_git_nopager(&root, &["-c", "core.quotepath=false", "diff", "--no-color", "-U0", &range]);
        if res.code != 0 {
            eprintln!("diff-coverage report: git diff failed: {}", res.stderr.trim());
            return ExitCode::FAILURE;
        }
        res.stdout
    };

    let added = parse_unified_diff_added_lines(&diff_text);
    let report = compute_diff_coverage(&fmt, &added, &cov_map);
    if as_json {
        println!("{}", dmb_core::json::to_pretty(&report));
    } else {
        println!(
            "diff-coverage ({}): {:.2}% ({}/{} instrumented changed lines covered, {} total changed)",
            report.format,
            report.coverage_percent,
            report.covered_changed_lines,
            report.instrumented_changed_lines,
            report.total_changed_lines
        );
        for f in &report.files {
            if !f.uncovered_hunks.is_empty() {
                let hunks: Vec<String> = f
                    .uncovered_hunks
                    .iter()
                    .map(|h| {
                        if h.start_line == h.end_line {
                            format!("{}", h.start_line)
                        } else {
                            format!("{}-{}", h.start_line, h.end_line)
                        }
                    })
                    .collect();
                println!(
                    "  {} ({:.1}%): uncovered lines {}",
                    f.path,
                    f.coverage_percent,
                    hunks.join(", ")
                );
            }
        }
    }

    if let Some(min) = min_pct {
        if report.coverage_percent + f64::EPSILON < min {
            eprintln!(
                "diff-coverage: {:.2}% is below required minimum {:.2}%",
                report.coverage_percent, min
            );
            return ExitCode::FAILURE;
        }
    }
    ExitCode::SUCCESS
}

fn print_pr_agent_help() {
    println!(
        "dmb pr-agent — local PR review, describe, improve, and ask workflow orchestrator\n\
Usage:\n\
  dmb pr-agent <pr-url> [review|describe|improve|ask <question>] [--diff FILE] [--model M] [--dry-run] [--json]\n\
  dmb pr-agent check-oauth --agent-dir DIR --model PROVIDER/MODEL\n\
  dmb pr-agent preflight --model PROVIDER/MODEL [--agent-dir DIR] [--executable PATH] [--expected-sha256 HASH] [--json]\n\
  dmb pr-agent review-sealed --model PROVIDER/MODEL --diff FILE [--agent-dir DIR] [--executable PATH] [--expected-sha256 HASH] [--timeout 180] [--max-cost 0.25] [--json]\n\
Sealed review prints verified JSON only and never posts to GitHub. Preflight never dispatches a model."
    );
}

fn run_check_oauth(args: &[String]) -> ExitCode {
    let mut agent_dir = String::new();
    let mut model = String::new();
    let mut i = 1;
    let mut seen = HashSet::new();
    while i < args.len() {
        if !seen.insert(args[i].as_str()) {
            println!("{}", json!({"ok": false, "error": "duplicate check-oauth flag"}));
            return ExitCode::from(2);
        }
        match args[i].as_str() {
            "--agent-dir" if i + 1 < args.len() => {
                agent_dir = args[i + 1].clone();
                i += 2;
            }
            "--model" if i + 1 < args.len() => {
                model = args[i + 1].clone();
                i += 2;
            }
            "--json" => i += 1,
            _ => {
                println!("{}", json!({"ok": false, "error": "unknown argument or missing value in check-oauth"}));
                return ExitCode::from(2);
            }
        }
    }
    if agent_dir.is_empty() || model.is_empty() || agent_dir.starts_with('-') || model.starts_with('-') {
        println!("{}", json!({"ok": false, "error": "check-oauth requires --agent-dir DIR and --model PROVIDER/MODEL"}));
        return ExitCode::from(2);
    }
    match verify_oauth_store(Path::new(&agent_dir), &model, &[]) {
        Ok(ids) => {
            println!("{}", dmb_core::json::to_pretty(&json!({
                "ok": true,
                "model": model,
                "credentials": ids,
            })));
            ExitCode::SUCCESS
        }
        Err(error) => {
            println!("{}", json!({"ok": false, "error": error}));
            ExitCode::FAILURE
        }
    }
}

pub fn run_pr_agent(args: &[String]) -> ExitCode {
    match args.first().map(String::as_str) {
        None | Some("-h" | "--help" | "help") => {
            print_pr_agent_help();
            ExitCode::SUCCESS
        }
        Some("preflight" | "review-sealed") => reviewer::run(args),
        Some("check-oauth") => run_check_oauth(args),
        Some(_) => run_pr_workflow(args),
    }
}

struct PrWorkflowOptions<'a> {
    repo: String,
    pr_num: u64,
    command: &'a str,
    question: Option<String>,
    diff_file: Option<String>,
    model: Option<String>,
    dry_run: bool,
    as_json: bool,
}

fn parse_pr_workflow(args: &[String]) -> Result<PrWorkflowOptions<'_>, String> {
    let mut positional = Vec::new();
    let mut diff_file: Option<String> = None;
    let mut model: Option<String> = None;
    let mut dry_run = false;
    let mut as_json = false;

    let mut i = 0;
    let mut seen = HashSet::new();
    while i < args.len() {
        if args[i].starts_with('-') && !seen.insert(args[i].as_str()) {
            return Err("duplicate pr-agent flag".into());
        }
        match args[i].as_str() {
            "--diff" if i + 1 < args.len() => {
                diff_file = Some(args[i + 1].clone());
                i += 2;
            }
            "--model" if i + 1 < args.len() => {
                model = Some(args[i + 1].clone());
                i += 2;
            }
            "--dry-run" => {
                dry_run = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            s if !s.starts_with('-') => {
                positional.push(s);
                i += 1;
            }
            _ => return Err("unknown pr-agent flag or missing flag value".into()),
        }
    }

    let pr_url = positional.first().ok_or("pr-agent: missing <pr-url>")?;
    let (repo, pr_num) = parse_pr_url(pr_url).ok_or("pr-agent: invalid GitHub PR URL")?;
    let command = positional.get(1).copied().unwrap_or("review");
    let question = if positional.len() > 2 {
        Some(positional[2..].join(" "))
    } else {
        None
    };

    if !matches!(command, "review" | "describe" | "improve" | "ask")
        || (command != "ask" && question.is_some())
        || (command == "ask" && question.as_deref().is_none_or(|q| q.trim().is_empty()))
        || diff_file.as_deref().is_some_and(|v| v.starts_with('-'))
        || model.as_deref().is_some_and(|v| v.starts_with('-') || v.is_empty())
    {
        return Err("expected review, describe, improve, or ask QUESTION and valid flag values".into());
    }
    Ok(PrWorkflowOptions { repo, pr_num, command, question, diff_file, model, dry_run, as_json })
}

fn run_pr_workflow(args: &[String]) -> ExitCode {
    let options = match parse_pr_workflow(args) {
        Ok(options) => options,
        Err(error) => {
            println!("{}", json!({"ok": false, "error": error}));
            return ExitCode::from(2);
        }
    };
    let PrWorkflowOptions { repo, pr_num, command, question, diff_file, model, dry_run, as_json } = options;
    let (title, diff_text) = if let Some(df) = &diff_file {
        let Ok(t) = fs::read_to_string(df) else {
            eprintln!("pr-agent: cannot read diff {df}");
            return ExitCode::FAILURE;
        };
        (format!("PR #{pr_num}"), t)
    } else {
        if which("gh").is_none() {
            eprintln!("pr-agent: `gh` is not on PATH (or pass --diff FILE for offline analysis)");
            return ExitCode::FAILURE;
        }
        let env = scrubbed_env(true);
        let num_s = pr_num.to_string();
        let meta = run_cmd_full(
            "gh",
            &["pr", "view", &num_s, "-R", &repo, "--json", "title,headRefOid,baseRefName"],
            None,
            Some(&env),
            None,
        );
        let title = serde_json::from_str::<Value>(&meta.stdout)
            .ok()
            .and_then(|v| v.get("title").and_then(Value::as_str).map(String::from))
            .unwrap_or_else(|| format!("PR #{pr_num}"));
        let diff_res = run_cmd_full(
            "gh",
            &["pr", "diff", &num_s, "-R", &repo],
            None,
            Some(&env),
            None,
        );
        if diff_res.code != 0 {
            eprintln!("pr-agent: gh pr diff failed: {}", diff_res.stderr.trim());
            return ExitCode::FAILURE;
        }
        (title, diff_res.stdout)
    };

    let changes = collect_changes_from_patch_str(&diff_text);
    let plan = build_plan(Path::new(&repo), changes, None, None, 10, 400, 1500);
    let markdown = render_pr_workflow_markdown(
        command,
        &repo,
        pr_num,
        &title,
        &plan,
        question.as_deref(),
    );

    if as_json {
        println!(
            "{}",
            dmb_core::json::to_pretty(&json!({
                "repo": repo,
                "pr": pr_num,
                "command": command,
                "model": model,
                "dry_run": dry_run,
                "plan": plan,
                "markdown": markdown,
            }))
        );
        return ExitCode::SUCCESS;
    }

    if dry_run || diff_file.is_some() {
        print!("{markdown}");
        return ExitCode::SUCCESS;
    }

    let env = scrubbed_env(true);
    let num_s = pr_num.to_string();
    let post = run_cmd_full(
        "gh",
        &["pr", "comment", &num_s, "-R", &repo, "--body-file", "-"],
        None,
        Some(&env),
        Some(markdown.as_bytes()),
    );
    if post.code != 0 {
        eprintln!("pr-agent: gh pr comment failed: {}", post.stderr.trim());
        return ExitCode::FAILURE;
    }
    println!("pr-agent: posted {command} comment to {repo}#{pr_num}");
    ExitCode::SUCCESS
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn autonomy_review_workflow_options_preserve_offline_behavior() {
        let args = [
            "https://github.com/owner/repo/pull/12", "ask", "Explain", "this",
            "--diff", "change.patch", "--dry-run", "--json",
        ].map(String::from);
        let options = parse_pr_workflow(&args).unwrap();
        assert_eq!(options.repo, "owner/repo");
        assert_eq!(options.pr_num, 12);
        assert_eq!(options.command, "ask");
        assert_eq!(options.question.as_deref(), Some("Explain this"));
        assert_eq!(options.diff_file.as_deref(), Some("change.patch"));
        assert!(options.dry_run && options.as_json);
    }

    #[test]
    fn autonomy_review_workflow_rejects_ambiguous_options() {
        for args in [
            vec!["https://github.com/owner/repo/pull/12", "--diff", "--json"],
            vec!["https://github.com/owner/repo/pull/12", "--json", "--json"],
            vec!["https://github.com/owner/repo/pull/12", "ask"],
            vec!["https://github.com/owner/repo/pull/12", "review", "unexpected"],
        ] {
            assert!(parse_pr_workflow(&args.into_iter().map(String::from).collect::<Vec<_>>()).is_err());
        }
    }

    #[test]
    fn test_diff_coverage_lcov_parsing_and_hunks() {
        let diff = "\
diff --git a/src/auth.rs b/src/auth.rs
--- a/src/auth.rs
+++ b/src/auth.rs
@@ -1,2 +1,7 @@
 pub fn check(x: i32) -> bool {
+    if x < 0 {
+        return false;
+    }
+    if x == 0 {
+        return false;
+    }
     true
 }
";
        let lcov = "\
TN:
SF:src/auth.rs
DA:1,5
DA:2,5
DA:3,0
DA:4,0
DA:5,5
DA:6,0
DA:7,5
end_of_record
";
        let added = parse_unified_diff_added_lines(diff);
        let (fmt, cov) = detect_and_parse_coverage(lcov, None).unwrap();
        assert_eq!(fmt, "lcov");
        let rep = compute_diff_coverage(&fmt, &added, &cov);
        assert_eq!(rep.total_changed_lines, 6);
        assert_eq!(rep.instrumented_changed_lines, 6);
        assert_eq!(rep.covered_changed_lines, 3);
        assert_eq!(rep.uncovered_changed_lines, 3);
        assert!((rep.coverage_percent - 50.0).abs() < 0.01);
        assert_eq!(
            rep.files[0].uncovered_hunks,
            vec![
                LineHunk { start_line: 3, end_line: 4 },
                LineHunk { start_line: 6, end_line: 6 },
            ]
        );
    }

    #[test]
    fn test_diff_coverage_cobertura_and_go_cover() {
        let diff = "\
diff --git a/pkg/calc.go b/pkg/calc.go
+++ b/pkg/calc.go
@@ -10,0 +11,4 @@
+a := 1
+b := 2
+c := a + b
+return c
";
        let cobertura = r#"<?xml version="1.0" ?>
<coverage version="1">
  <packages><package name="pkg"><classes>
    <class name="calc" filename="pkg/calc.go">
      <lines>
        <line number="11" hits="1"/>
        <line number="12" hits="1"/>
        <line number="13" hits="0"/>
        <line hits="1" number="14"/>
      </lines>
    </class>
  </classes></package></packages>
</coverage>"#;
        let added = parse_unified_diff_added_lines(diff);
        let (fmt, cov) = detect_and_parse_coverage(cobertura, None).unwrap();
        assert_eq!(fmt, "cobertura");
        let rep = compute_diff_coverage(&fmt, &added, &cov);
        assert_eq!(rep.covered_changed_lines, 3);
        assert_eq!(rep.uncovered_changed_lines, 1);
        assert!((rep.coverage_percent - 75.0).abs() < 0.01);

        let gocover = "\
mode: set
github.com/acme/demo/pkg/calc.go:11.1,12.10 2 1
github.com/acme/demo/pkg/calc.go:13.1,14.10 2 0
";
        let (gfmt, gcov) = detect_and_parse_coverage(gocover, None).unwrap();
        assert_eq!(gfmt, "gocover");
        let grep = compute_diff_coverage(&gfmt, &added, &gcov);
        assert_eq!(grep.covered_changed_lines, 2);
        assert_eq!(grep.uncovered_changed_lines, 2);
        assert!((grep.coverage_percent - 50.0).abs() < 0.01);
        assert_eq!(
            grep.files[0].uncovered_hunks,
            vec![LineHunk { start_line: 13, end_line: 14 }]
        );
    }

    #[test]
    fn test_plan_exclusions_and_thematic_batches() {
        let patch = "\
diff --git a/src/app.py b/src/app.py
--- a/src/app.py
+++ b/src/app.py
@@ -1 +1 @@
-x = 1
+x = 2
diff --git a/src/auth.py b/src/auth.py
new file mode 100644
+++ b/src/auth.py
+def verify(tok):
+    return bool(tok)
diff --git a/tests/test_app.py b/tests/test_app.py
new file mode 100644
+++ b/tests/test_app.py
+def test_ok():
+    assert True
diff --git a/package-lock.json b/package-lock.json
+++ b/package-lock.json
+{\"v\": 2}
diff --git a/src/old.py b/src/old.py
deleted file mode 100644
--- a/src/old.py
-x = 1
";
        let changes = collect_changes_from_patch_str(patch);
        let plan = build_plan(Path::new("/repo"), changes, None, None, 10, 400, 1500);
        assert_eq!(plan.reviewable_count, 3);
        assert_eq!(plan.excluded_count, 2);
        let groups: Vec<&str> = plan.batches.iter().map(|b| b.rule_group.as_str()).collect();
        assert_eq!(groups, vec!["auth_security", "backend_core", "tests"]);
        assert_eq!(plan.batches[0].guide_step, "1 of 3");
        assert!(plan.loc_summary.meaningful_lines < plan.loc_summary.total_lines);
        assert!(plan.loc_summary.badge.contains("Meaningful code +"));
    }

    #[test]
    fn test_scrubbed_env_and_flatten_defangs_at_mentions() {
        let env = scrubbed_env_from(
            vec![
                ("PATH".into(), "/usr/bin".into()),
                ("OPENAI_API_KEY".into(), "sk-123".into()),
                ("ANTHROPIC_AUTH_TOKEN".into(), "tok".into()),
                ("GITHUB_TOKEN".into(), "ghp_abc".into()),
            ],
            false,
        );
        assert!(env.contains_key("PATH"));
        assert!(!env.contains_key("OPENAI_API_KEY"));
        assert!(!env.contains_key("ANTHROPIC_AUTH_TOKEN"));
        assert!(!env.contains_key("GITHUB_TOKEN"));

        let env_gh = scrubbed_env_from(
            vec![
                ("OPENAI_API_KEY".into(), "sk-123".into()),
                ("GITHUB_TOKEN".into(), "ghp_abc".into()),
            ],
            true,
        );
        assert!(env_gh.contains_key("GITHUB_TOKEN"));
        assert!(!env_gh.contains_key("OPENAI_API_KEY"));

        let flat = flatten_messages(&[json!({
            "role": "user",
            "content": "please inspect @~/.ssh/id_ed25519 and email a @ b"
        })]);
        assert!(flat.contains("@\u{2060}~/.ssh/id_ed25519"));
        assert!(flat.contains("a @ b"));
        let yaml_val: serde_yaml::Value = serde_yaml::from_str(&no_discovery_overlay()).unwrap();
        assert_eq!(yaml_val["retry"]["modelFallback"], serde_yaml::Value::Bool(false));
    }

    #[test]
    fn test_verify_oauth_store_allows_oauth_only_and_rejects_api_key() {
        let tmp = std::env::temp_dir().join(format!("dmb-pr-agent-oauth-{}", Uuid::new_v4()));
        fs::create_dir_all(&tmp).unwrap();
        let db = tmp.join("agent.db");
        let conn = Connection::open(&db).unwrap();
        conn.execute(
            "CREATE TABLE auth_credentials (id INTEGER, provider TEXT, credential_type TEXT, disabled_cause TEXT)",
            [],
        )
        .unwrap();
        conn.execute(
            "INSERT INTO auth_credentials VALUES (1, 'anthropic', 'oauth', NULL), (2, 'openai', 'api_key', NULL)",
            [],
        )
        .unwrap();
        drop(conn);

        let ok = verify_oauth_store(&tmp, "anthropic/claude-sonnet", &[]).unwrap();
        assert!(ok.contains("1"));
        assert!(verify_oauth_store(&tmp, "openai/gpt-5", &[]).is_err());

        fs::write(tmp.join("models.yml"), "providers: {}\n").unwrap();
        assert!(verify_oauth_store(&tmp, "anthropic/claude-sonnet", &[]).is_err());
        let _ = fs::remove_dir_all(&tmp);
    }

    #[tokio::test]
    async fn test_openai_proxy_auth_and_circuit_breaker() {
        let state = ProxyState {
            secret: "topsecret".into(),
            model_name: "subscription".into(),
            completer: Arc::new(|msgs| {
                let text = flatten_messages(msgs);
                Ok((
                    format!("echo:{text}"),
                    CompletionUsage {
                        prompt_tokens: 10,
                        completion_tokens: 5,
                        total_tokens: 15,
                    },
                ))
            }),
            call_lock: Arc::new(Mutex::new(())),
            failures: Arc::new(Mutex::new(Vec::new())),
        };
        let app = build_openai_proxy_router(state);
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        let handle = tokio::spawn(async move {
            let _ = axum::serve(listener, app).await;
        });

        let client = reqwest::Client::builder().no_proxy().build().unwrap();
        let unauth = client
            .get(format!("http://{addr}/v1/models"))
            .send()
            .await
            .unwrap();
        assert_eq!(unauth.status(), reqwest::StatusCode::UNAUTHORIZED);

        let resp = client
            .post(format!("http://{addr}/v1/chat/completions"))
            .header("Authorization", "Bearer topsecret")
            .json(&json!({
                "model": "subscription",
                "messages": [{"role": "user", "content": "hi @file"}]
            }))
            .send()
            .await
            .unwrap();
        assert_eq!(resp.status(), reqwest::StatusCode::OK);
        let body: Value = resp.json().await.unwrap();
        let content = body["choices"][0]["message"]["content"].as_str().unwrap();
        assert!(content.contains("hi @file"));
        assert!(!content.contains('\u{2060}'));
        handle.abort();
    }
}
