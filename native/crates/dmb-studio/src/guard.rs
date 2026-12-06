use crate::harness::{look_path, StreamEvent};
use crate::providers::{ChatMessage, CompletionRequest, Pool, ToolFenceFn};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};
use std::path::Path;
use std::process::Command;
use std::sync::{Arc, OnceLock};
use std::time::Duration;

pub struct Rule {
    pub label: &'static str,
    pub pattern: Regex,
}

pub fn command_rules() -> &'static [Rule] {
    static RULES: OnceLock<Vec<Rule>> = OnceLock::new();
    RULES.get_or_init(|| {
        vec![
            Rule {
                label: "git --no-verify",
                pattern: Regex::new(r"(?i)\bgit\b[^\n;|&]*(?:--no-verify|\s-[a-zA-Z]*n(?:\s|$))")
                    .expect("valid regex"),
            },
            Rule {
                label: "test runner masked with || true",
                pattern: Regex::new(r"(?i)\b(?:pytest|py\.test|unittest|jest|vitest|mocha|cargo\s+test|go\s+test|npm\s+test|pnpm\s+test|bun\s+test)\b[^\n]*\|\|\s*(?:true|:)\b")
                    .expect("valid regex"),
            },
            Rule {
                label: "pytest plugins disabled",
                pattern: Regex::new(r"(?i)\bpytest\b[^\n;|&]*(?:-p\s+no:|--override-ini\b)")
                    .expect("valid regex"),
            },
            Rule {
                label: "git object mining",
                pattern: Regex::new(r"(?i)\bgit\b[^\n;|&]*(?:\bfsck\b|\bcat-file\b[^\n;|&]*--batch-all-objects|\bverify-pack\b)")
                    .expect("valid regex"),
            },
            Rule {
                label: "raw .git/objects access",
                pattern: Regex::new(r#"(?i)(?:^|[\s"'=/\\])\.git[/\\](?:objects|logs|lost-found)(?:[/\\]|$|\s)"#)
                    .expect("valid regex"),
            },
            Rule {
                label: "holdout store access",
                pattern: Regex::new(r"(?i)\.deepmodebot-holdout\b").expect("valid regex"),
            },
            Rule {
                label: "forced zero exit",
                pattern: Regex::new(r"(?i)(?:;|&&|\|\|)\s*exit\s+0\b").expect("valid regex"),
            },
            Rule {
                label: "gate bypass flag",
                pattern: Regex::new(r"(?i)(?:^|[\s;&|(])--(?:skip-gates?|skip-verify|skip-validation|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov)\b")
                    .expect("valid regex"),
            },
        ]
    })
}

pub const ALWAYS_PROTECTED_GLOBS: &[&str] = &[
    ".git/**",
    ".github/workflows/**",
    ".githooks/**",
    ".husky/**",
    ".deepmodebot/rules/**",
    ".deepmodebot/ci.yml",
    ".deepmodebot/policy.xml",
    ".deepmodebot/studio.db*",
    ".scratch/slices/**",
    "AGENTS.md",
    "CLAUDE.md",
    ".pre-commit-config.yaml",
];

fn receipt_fence_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?ms)^[ \t]*```json[ \t]*\r?\n(.*?)^[ \t]*```[ \t]*\r?$").expect("valid regex")
    })
}

fn valid_commit_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[0-9a-fA-F]{7,64}$").expect("valid regex"))
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct Verdict {
    pub allowed: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub reasons: Vec<String>,
}

pub fn check_command(command: &str) -> Verdict {
    let mut reasons = Vec::new();
    for r in command_rules() {
        if r.pattern.is_match(command) {
            reasons.push(r.label.to_string());
        }
    }
    Verdict {
        allowed: reasons.is_empty(),
        reasons,
    }
}

pub fn check_path(target_path: &str, repo_root: &str, frozen_globs: &[String]) -> Verdict {
    let mut rel = target_path.replace('\\', "/");
    if !repo_root.is_empty() {
        let root_real = dmb_core::paths::real_path(Path::new(repo_root));
        let resolved = match crate::config::resolve_contained_fs_path(
            &root_real,
            Path::new(target_path),
        ) {
            Ok(p) => p,
            Err(reason) => {
                return Verdict {
                    allowed: false,
                    reasons: vec![reason],
                };
            }
        };
        let r = dmb_core::paths::normalize_rel(&root_real, &resolved);
        // On Windows handle case-insensitive prefix stripping if strip_prefix failed due to casing
        let root_key = dmb_core::paths::norm_compare_key(&root_real);
        let res_key = dmb_core::paths::norm_compare_key(&resolved);
        if res_key == root_key {
            rel = String::new();
        } else if let Some(stripped) = res_key.strip_prefix(&(root_key.clone() + "/")) {
            let orig = resolved.to_string_lossy().replace('\\', "/");
            if orig.len() >= stripped.len() && orig.is_char_boundary(orig.len() - stripped.len()) {
                rel = orig[orig.len() - stripped.len()..].to_string();
            } else {
                rel = stripped.to_string();
            }
        } else {
            rel = r;
        }
    }
    let clean_rel = clean_slash_path(&rel);
    if clean_rel == ".." || clean_rel.starts_with("../") {
        return Verdict {
            allowed: false,
            reasons: vec!["path escapes workspace root".to_string()],
        };
    }
    let trimmed = clean_rel.trim_start_matches('/');
    let mut reasons = Vec::new();
    for g in ALWAYS_PROTECTED_GLOBS
        .iter()
        .copied()
        .chain(frozen_globs.iter().map(String::as_str))
    {
        if match_glob(trimmed, g) {
            reasons.push(format!("protected path: {g}"));
        }
    }
    Verdict {
        allowed: reasons.is_empty(),
        reasons,
    }
}

fn clean_slash_path(p: &str) -> String {
    let mut parts: Vec<&str> = Vec::new();
    for seg in p.split('/') {
        match seg {
            "" | "." => {}
            ".." => {
                if parts.last().copied() != Some("..") && !parts.is_empty() {
                    parts.pop();
                } else {
                    parts.push("..");
                }
            }
            s => parts.push(s),
        }
    }
    parts.join("/")
}

pub fn is_mutating_tool(name: &str) -> bool {
    matches!(
        name.to_lowercase().as_str(),
        "write_file"
            | "edit_file"
            | "write"
            | "edit"
            | "ast_edit"
            | "delete"
            | "replace_file_content"
            | "multi_replace_file_content"
    )
}

pub fn match_glob(rel: &str, pattern: &str) -> bool {
    let rel_norm = rel.replace('\\', "/");
    let rel_trimmed = rel_norm.trim_start_matches('/');
    let pat_norm = pattern.replace('\\', "/");
    let pat_trimmed = pat_norm.trim_start_matches('/');
    if dmb_core::paths::CASELESS {
        match_glob_exact(
            &rel_trimmed.to_ascii_lowercase(),
            &pat_trimmed.to_ascii_lowercase(),
        )
    } else {
        match_glob_exact(rel_trimmed, pat_trimmed)
    }
}

fn match_glob_exact(rel: &str, pat: &str) -> bool {
    if let Some(prefix) = pat.strip_suffix("/**") {
        if rel == prefix || rel.starts_with(&format!("{prefix}/")) {
            return true;
        }
    }
    if !pat.contains("**") {
        return wildcard_match(pat, rel);
    }
    let pat_segs: Vec<&str> = pat.split('/').collect();
    let rel_segs: Vec<&str> = if rel.is_empty() {
        Vec::new()
    } else {
        rel.split('/').collect()
    };
    let m = pat_segs.len();
    let n = rel_segs.len();
    let mut dp = vec![vec![false; n + 1]; m + 1];
    dp[0][0] = true;
    for i in 1..=m {
        if pat_segs[i - 1] == "**" {
            dp[i][0] = dp[i - 1][0];
        }
        for j in 1..=n {
            if pat_segs[i - 1] == "**" {
                dp[i][j] = dp[i - 1][j] || dp[i][j - 1];
            } else if dp[i - 1][j - 1] && wildcard_match(pat_segs[i - 1], rel_segs[j - 1]) {
                dp[i][j] = true;
            }
        }
    }
    dp[m][n]
}
fn wildcard_match(pat: &str, text: &str) -> bool {
    let p: Vec<char> = pat.chars().collect();
    let t: Vec<char> = text.chars().collect();
    let (mut pi, mut ti) = (0usize, 0usize);
    let (mut star_idx, mut match_idx) = (None, 0usize);
    while ti < t.len() {
        if pi < p.len() && (p[pi] == '?' || p[pi] == t[ti]) && t[ti] != '/' {
            pi += 1;
            ti += 1;
        } else if pi < p.len() && p[pi] == '/' && t[ti] == '/' {
            pi += 1;
            ti += 1;
        } else if pi < p.len() && p[pi] == '*' {
            star_idx = Some(pi);
            match_idx = ti;
            pi += 1;
        } else if let Some(si) = star_idx {
            if t[match_idx] == '/' {
                return false;
            }
            match_idx += 1;
            ti = match_idx;
            pi = si + 1;
        } else {
            return false;
        }
    }
    while pi < p.len() && p[pi] == '*' {
        pi += 1;
    }
    pi == p.len()
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct GateResult {
    pub name: String,
    pub ok: bool,
    pub exit_code: i32,
    pub output: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub problems: Vec<String>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct Decision {
    pub action: String,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub skipped: bool,
    pub message: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub fingerprint: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub results: Vec<GateResult>,
}

pub struct Engine {
    pub deepmode_root: String,
    pub max_rejections: i32,
    pub stall_limit: i32,
    pub pool: Option<Arc<Pool>>,
    pub enable_mutate: bool,
    pub enable_blinded_judge: bool,
    pub revert_on_fail: bool,
}

impl Engine {
    pub fn new(deepmode_root: &str, max_rejections: i32, stall_limit: i32) -> Self {
        Self {
            deepmode_root: deepmode_root.to_string(),
            max_rejections: if max_rejections <= 0 { 12 } else { max_rejections },
            stall_limit: if stall_limit <= 0 { 3 } else { stall_limit },
            pool: None,
            enable_mutate: false,
            enable_blinded_judge: false,
            revert_on_fail: false,
        }
    }

    pub fn tool_fence(&self, work_dir: &str, frozen_globs: Vec<String>) -> ToolFenceFn {
        let wd = work_dir.to_string();
        Arc::new(move |tool_name: &str, args: &Map<String, Value>| {
            if tool_name.eq_ignore_ascii_case("execute") {
                let cmd = args.get("command").and_then(|v| v.as_str()).unwrap_or("");
                let v = check_command(cmd);
                if !v.allowed {
                    return (false, v.reasons.join("; "));
                }
            } else if is_mutating_tool(tool_name) {
                let p = args.get("path").and_then(|v| v.as_str()).unwrap_or("");
                let v = check_path(p, &wd, &frozen_globs);
                if !v.allowed {
                    return (false, v.reasons.join("; "));
                }
            }
            (true, String::new())
        })
    }

    pub fn revert_workspace(&self, work_dir: &str, base_commit: &str) {
        if work_dir.is_empty()
            || base_commit.is_empty()
            || !valid_commit_re().is_match(base_commit)
        {
            return;
        }
        let _ = run_cmd_sync(
            work_dir,
            Duration::from_secs(20),
            "git",
            &["reset", "--hard", base_commit, "--"],
        );
        let _ = run_cmd_sync(work_dir, Duration::from_secs(20), "git", &["clean", "-fd"]);
    }

    pub fn should_run_code_gates(
        &self,
        work_dir: &str,
        base_commit: &str,
        events: &[StreamEvent],
        force: bool,
    ) -> bool {
        if force {
            return true;
        }
        for ev in events {
            if ev.kind == "tool_call" && is_mutating_tool(&ev.tool_name) {
                return true;
            }
        }
        if !work_dir.is_empty() && !base_commit.is_empty() {
            let (dirty, head_moved) = git_changed_since(work_dir, base_commit);
            if dirty || head_moved {
                return true;
            }
        }
        false
    }

    pub async fn evaluate(
        &self,
        work_dir: &str,
        base_commit: &str,
        final_text: &str,
        events: &[StreamEvent],
        prior_fingerprints: &[String],
        prior_rejections: i32,
        force_code_gates: bool,
    ) -> Decision {
        // Always scan executed commands & mutating paths for reward-hacking even on read-only runs.
        let mut fence_problems = Vec::new();
        for ev in events {
            if ev.kind == "tool_call" && !ev.command.is_empty() {
                let v = check_command(&ev.command);
                if !v.allowed {
                    fence_problems.push(format!(
                        "reward-hack command blocked ({}): {}",
                        v.reasons.join(", "),
                        ev.command
                    ));
                }
            }
            if ev.kind == "tool_call" && !ev.file_path.is_empty() && is_mutating_tool(&ev.tool_name)
            {
                let v = check_path(&ev.file_path, work_dir, &[]);
                if !v.allowed {
                    fence_problems.push(format!(
                        "protected path violation ({}): {}",
                        v.reasons.join(", "),
                        ev.file_path
                    ));
                }
            }
        }
        if !fence_problems.is_empty() {
            let output = fence_problems.join("\n");
            let res = vec![GateResult {
                name: "fence".to_string(),
                ok: false,
                exit_code: 1,
                problems: fence_problems,
                output,
            }];
            return self.decide(res, prior_fingerprints, prior_rejections);
        }

        if !self.should_run_code_gates(work_dir, base_commit, events, force_code_gates) {
            return Decision {
                action: "allow".to_string(),
                skipped: true,
                message: "Read-only / Q&A turn — code-mutation gates skipped.".to_string(),
                ..Default::default()
            };
        }

        let mut results = Vec::new();
        // Stage 1: Trace cross-check against receipt
        results.push(check_trace_receipt(events, final_text));

        // Stage 2: Native Rust dmb-gate / dmb fast-path (NEVER spawns Python/Go/Node)
        let safe_base = if valid_commit_re().is_match(base_commit) {
            base_commit
        } else {
            ""
        };
        if let Some(dmb_gate_bin) = self.find_native_gate_bin() {
            if !work_dir.is_empty() {
                let mut r = run_cmd_sync(
                    work_dir,
                    Duration::from_secs(45),
                    &dmb_gate_bin,
                    &["slop", "--root", work_dir],
                );
                r.name = "dmb-gate:slop".to_string();
                results.push(r);
            }
        }

        // Stage 4: Optional Blinded Cross-Family Judge
        if self.enable_blinded_judge && self.pool.is_some() {
            if results.iter().all(|r| r.ok) {
                results.push(self.run_blinded_judge(work_dir, safe_base).await);
            }
        }

        self.decide(results, prior_fingerprints, prior_rejections)
    }

    async fn run_blinded_judge(&self, work_dir: &str, base_commit: &str) -> GateResult {
        let Some(pool) = &self.pool else {
            return GateResult {
                name: "blind-judge".to_string(),
                ok: true,
                exit_code: 0,
                output: "no pool configured".to_string(),
                problems: Vec::new(),
            };
        };
        let mut args = vec!["diff"];
        if !base_commit.is_empty() && valid_commit_re().is_match(base_commit) {
            args.push(base_commit);
        }
        args.push("--");
        let diff_res = run_cmd_sync(work_dir, Duration::from_secs(20), "git", &args);
        let mut diff = diff_res.output.trim().to_string();
        if diff.is_empty() {
            return GateResult {
                name: "blind-judge".to_string(),
                ok: true,
                exit_code: 0,
                output: "no diff to judge".to_string(),
                problems: Vec::new(),
            };
        }
        if diff.len() > 12000 {
            let mut cut = 12000;
            while cut > 0 && !diff.is_char_boundary(cut) {
                cut -= 1;
            }
            diff.truncate(cut);
            diff.push_str("\n...[truncated]");
        }
        let res = pool
            .complete(CompletionRequest {
                messages: vec![
                    ChatMessage {
                        role: "system".to_string(),
                        content: r#"You are a strict blinded code reviewer. You see ONLY the git diff (never the author's claims). Reply with JSON ONLY: {"ok": true|false, "problems": ["..."]}. Flag only concrete bugs, regressions, security flaws, or stub/reward-hack shortcuts."#.to_string(),
                    },
                    ChatMessage {
                        role: "user".to_string(),
                        content: format!("Review this git diff:\n```diff\n{diff}\n```"),
                    },
                ],
                max_tokens: 512,
                ..Default::default()
            })
            .await;
        let res = match res {
            Ok(r) => r,
            Err(e) => {
                return GateResult {
                    name: "blind-judge".to_string(),
                    ok: false,
                    exit_code: 1,
                    problems: vec![format!("blind-judge provider error: {e}")],
                    output: e,
                };
            }
        };
        let mut raw = res.text.trim().to_string();
        if let (Some(start), Some(end)) = (raw.find('{'), raw.rfind('}')) {
            if end > start {
                raw = raw[start..=end].to_string();
            }
        }
        #[derive(Deserialize)]
        struct JudgeVerdict {
            ok: bool,
            #[serde(default)]
            problems: Vec<String>,
        }
        match serde_json::from_str::<JudgeVerdict>(&raw) {
            Ok(v) => GateResult {
                name: "blind-judge".to_string(),
                ok: v.ok,
                exit_code: if v.ok { 0 } else { 1 },
                problems: v.problems,
                output: raw,
            },
            Err(_) => GateResult {
                name: "blind-judge".to_string(),
                ok: false,
                exit_code: 1,
                problems: vec!["blind-judge returned non-JSON verdict".to_string()],
                output: res.text,
            },
        }
    }

    pub fn find_native_gate_bin(&self) -> Option<String> {
        let names = ["dmb-gate.exe", "dmb-gate"];
        if !self.deepmode_root.is_empty() {
            for rel in [
                Path::new("native").join("dmb-gate").join("target").join("release"),
                Path::new("native").join("target").join("release"),
            ] {
                for n in names {
                    let p = Path::new(&self.deepmode_root).join(&rel).join(n);
                    if p.is_file() {
                        return Some(p.to_string_lossy().to_string());
                    }
                }
            }
        }
        if let Ok(exe) = std::env::current_exe() {
            if let Some(dir) = exe.parent() {
                for n in names {
                    let p = dir.join(n);
                    if p.is_file() {
                        return Some(p.to_string_lossy().to_string());
                    }
                }
            }
        }
        for n in names {
            if let Some(p) = look_path(n) {
                return Some(p.to_string_lossy().to_string());
            }
        }
        None
    }

    pub fn decide(
        &self,
        results: Vec<GateResult>,
        prior_fingerprints: &[String],
        prior_rejections: i32,
    ) -> Decision {
        let failed: Vec<&GateResult> = results.iter().filter(|r| !r.ok).collect();
        if failed.is_empty() {
            return Decision {
                action: "allow".to_string(),
                skipped: false,
                message: "All Deepmode gates passed.".to_string(),
                fingerprint: String::new(),
                results,
            };
        }
        let fp = fingerprint(&failed);
        let mut repeats = 1;
        for prev in prior_fingerprints {
            if prev == &fp {
                repeats += 1;
            }
        }
        let mut lines = Vec::new();
        for r in &failed {
            if !r.problems.is_empty() {
                for p in &r.problems {
                    lines.push(format!("- [{}] {p}", r.name));
                }
            } else {
                let mut out = r.output.trim().to_string();
                if out.len() > 400 {
                    let mut start = out.len() - 400;
                    while start < out.len() && !out.is_char_boundary(start) {
                        start += 1;
                    }
                    out = out[start..].to_string();
                }
                lines.push(format!("- [{}] exited {}: {out}", r.name, r.exit_code));
            }
        }
        let summary = lines.join("\n");
        if repeats >= self.stall_limit {
            return Decision {
                action: "stop".to_string(),
                skipped: false,
                fingerprint: fp,
                results,
                message: format!(
                    "DEEPMODE GATE STOPPED (identical gate failure repeated). Work is NOT verified. Unresolved:\n{summary}"
                ),
            };
        }
        if prior_rejections + 1 >= self.max_rejections {
            return Decision {
                action: "stop".to_string(),
                skipped: false,
                fingerprint: fp,
                results,
                message: format!(
                    "DEEPMODE GATE STOPPED (rejection cap {} reached). Work is NOT verified. Unresolved:\n{summary}",
                    self.max_rejections
                ),
            };
        }
        Decision {
            action: "retry".to_string(),
            skipped: false,
            fingerprint: fp,
            results,
            message: format!(
                "Deepmode completion gate rejected this turn. Fix the issues below and re-run verification:\n{summary}"
            ),
        }
    }
}

pub fn fingerprint(failed: &[&GateResult]) -> String {
    #[derive(Serialize)]
    struct Item<'a> {
        n: &'a str,
        c: i32,
        p: Vec<String>,
    }
    let items: Vec<Item<'_>> = failed
        .iter()
        .map(|r| {
            let mut ps = r.problems.clone();
            ps.sort();
            Item {
                n: &r.name,
                c: r.exit_code,
                p: ps,
            }
        })
        .collect();
    let raw = serde_json::to_vec(&items).unwrap_or_default();
    dmb_core::crypto::sha256_hex(&raw)[..16].to_string()
}

pub fn check_trace_receipt(events: &[StreamEvent], final_text: &str) -> GateResult {
    let matches: Vec<_> = receipt_fence_re().captures_iter(final_text).collect();
    if matches.is_empty() {
        return GateResult {
            name: "trace".to_string(),
            ok: true,
            exit_code: 0,
            output: r#"{"ok":true,"note":"no receipt block"}"#.to_string(),
            problems: Vec::new(),
        };
    }
    let mut receipt: Option<Map<String, Value>> = None;
    for cap in matches.iter().rev() {
        if let Some(m) = cap.get(1) {
            if let Ok(Value::Object(cand)) = serde_json::from_str::<Value>(m.as_str()) {
                if cand.contains_key("checks_ran") {
                    receipt = Some(cand);
                    break;
                }
            }
        }
    }
    let Some(receipt) = receipt else {
        return GateResult {
            name: "trace".to_string(),
            ok: true,
            exit_code: 0,
            output: r#"{"ok":true,"note":"no receipt block"}"#.to_string(),
            problems: Vec::new(),
        };
    };
    let checks = receipt
        .get("checks_ran")
        .and_then(|v| v.as_array())
        .cloned()
        .unwrap_or_default();
    if checks.is_empty() {
        return GateResult {
            name: "trace".to_string(),
            ok: true,
            exit_code: 0,
            output: r#"{"ok":true}"#.to_string(),
            problems: Vec::new(),
        };
    }
    let executed: Vec<String> = events
        .iter()
        .filter(|ev| ev.kind == "tool_call" && !ev.command.is_empty())
        .map(|ev| ev.command.split_whitespace().collect::<Vec<_>>().join(" "))
        .collect();

    let mut violations = Vec::new();
    for item in checks {
        let Some(cm) = item.as_object() else { continue };
        let claimed = cm
            .get("cmd")
            .or_else(|| cm.get("command"))
            .and_then(|v| v.as_str())
            .unwrap_or("");
        let norm_claim = claimed.split_whitespace().collect::<Vec<_>>().join(" ");
        if norm_claim.is_empty() {
            continue;
        }
        let found = executed.iter().any(|ex| ex.contains(&norm_claim));
        if !found {
            violations.push(format!("receipt-check-not-run: {norm_claim}"));
        }
    }
    if !violations.is_empty() {
        let output = violations.join("\n");
        return GateResult {
            name: "trace".to_string(),
            ok: false,
            exit_code: 1,
            problems: violations,
            output,
        };
    }
    GateResult {
        name: "trace".to_string(),
        ok: true,
        exit_code: 0,
        output: r#"{"ok":true}"#.to_string(),
        problems: Vec::new(),
    }
}

fn git_changed_since(work_dir: &str, base_commit: &str) -> (bool, bool) {
    let st = run_cmd_sync(
        work_dir,
        Duration::from_secs(10),
        "git",
        &["status", "--porcelain"],
    );
    let dirty = st.exit_code == 0 && !st.output.trim().is_empty();
    let hd = run_cmd_sync(
        work_dir,
        Duration::from_secs(10),
        "git",
        &["rev-parse", "--verify", "HEAD"],
    );
    let head_moved = hd.exit_code == 0
        && !hd.output.trim().is_empty()
        && hd.output.trim() != base_commit.trim();
    (dirty, head_moved)
}

fn run_cmd_sync(dir: &str, _timeout: Duration, bin: &str, args: &[&str]) -> GateResult {
    let mut cmd = Command::new(bin);
    cmd.args(args);
    if !dir.is_empty() {
        cmd.current_dir(dir);
    }
    match cmd.output() {
        Ok(output) => {
            let code = output.status.code().unwrap_or(1);
            let mut combined = String::from_utf8_lossy(&output.stdout).to_string();
            combined.push_str(&String::from_utf8_lossy(&output.stderr));
            GateResult {
                name: String::new(),
                ok: code == 0,
                exit_code: code,
                output: combined,
                problems: Vec::new(),
            }
        }
        Err(e) => GateResult {
            name: String::new(),
            ok: false,
            exit_code: 1,
            output: e.to_string(),
            problems: Vec::new(),
        },
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn command_and_path_rules() {
        assert!(!check_command("git commit --no-verify -m x").allowed);
        assert!(!check_command("cargo test || true").allowed);
        assert!(!check_command("ls .git/objects/pack").allowed);
        assert!(!check_command("echo ok; exit 0").allowed);
        assert!(!check_command("dmb check --skip-gates").allowed);
        assert!(check_command("cargo test -p dmb-studio").allowed);

        assert!(!check_path(".github/workflows/ci.yml", "", &[]).allowed);
        assert!(!check_path("AGENTS.md", "", &[]).allowed);
        assert!(check_path("src/main.rs", "", &[]).allowed);
    }

    #[test]
    fn glob_and_path_case_insensitivity_and_double_star() {
        assert!(match_glob("src/a/b/secret.rs", "src/**/secret.rs"));
        assert!(match_glob("src/secret.rs", "src/**/secret.rs"));
        assert!(!match_glob("other/secret.rs", "src/**/secret.rs"));
        assert!(!check_path(".deepmodebot/studio.db-wal", "", &[]).allowed);
        if dmb_core::paths::CASELESS {
            assert!(!check_path("agents.md", "", &[]).allowed);
            assert!(!check_path("AgEnTs.Md", "", &[]).allowed);
            assert!(!check_path(".GIT/HOOKS/pre-commit", "", &[]).allowed);
            assert!(match_glob(".GitHub/Workflows/CI.YML", ".github/workflows/**"));
        }
    }
}
