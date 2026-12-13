use crate::harness::{look_path, StreamEvent};
use crate::providers::{ChatMessage, CompletionRequest, Pool, ToolFenceFn};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};
use std::path::Path;
use std::process::Stdio;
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

fn normalize_tool_name(name: &str) -> String {
    let lower = name.trim().to_ascii_lowercase();
    if let Some(rest) = lower.strip_prefix("mcp__") {
        if let Some((_, tool)) = rest.split_once("__") {
            return tool.to_string();
        }
        return rest.to_string();
    }
    lower
}

fn has_tool_suffix(tool: &str, suffixes: &[&str]) -> bool {
    suffixes.iter().any(|suf| {
        tool == *suf
            || tool
                .strip_suffix(suf)
                .is_some_and(|prefix| prefix.ends_with('_') || prefix.ends_with('-'))
    })
}

pub fn is_exec_tool(name: &str) -> bool {
    let t = normalize_tool_name(name);
    matches!(t.as_str(), "run_command" | "run_shell")
        || has_tool_suffix(&t, &["execute", "exec", "bash", "sh", "shell"])
}

pub fn is_mutating_tool(name: &str) -> bool {
    let t = normalize_tool_name(name);
    matches!(
        t.as_str(),
        "ast_edit"
            | "replace_file_content"
            | "multi_replace_file_content"
            | "write_to_file"
    ) || has_tool_suffix(
        &t,
        &[
            "write",
            "edit",
            "write_file",
            "edit_file",
            "delete",
            "delete_file",
            "remove_file",
        ],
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
        if pi < p.len() && (p[pi] == t[ti] || (p[pi] == '?' && t[ti] != '/')) {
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
            if is_exec_tool(tool_name) {
                for key in ["command", "cmd", "CommandLine", "cmdline"] {
                    if let Some(cmd) = args.get(key).and_then(|v| v.as_str()) {
                        let v = check_command(cmd);
                        if !v.allowed {
                            return (false, v.reasons.join("; "));
                        }
                    }
                }
            }
            if is_mutating_tool(tool_name) {
                for key in ["path", "file_path", "Path", "TargetFile", "target_file"] {
                    if let Some(p) = args.get(key).and_then(|v| v.as_str()) {
                        let v = check_path(p, &wd, &frozen_globs);
                        if !v.allowed {
                            return (false, v.reasons.join("; "));
                        }
                    }
                }
            }
            (true, String::new())
        })
    }

    pub async fn revert_workspace(&self, work_dir: &str, base_commit: &str) {
        if work_dir.is_empty()
            || base_commit.is_empty()
            || !valid_commit_re().is_match(base_commit)
        {
            return;
        }
        let _ = run_cmd_async(
            work_dir,
            Duration::from_secs(20),
            "git",
            &["reset", "--hard", base_commit, "--"],
        ).await;
        let _ = run_cmd_async(work_dir, Duration::from_secs(20), "git", &["clean", "-fd"]).await;
    }

    pub async fn should_run_code_gates(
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
            let (dirty, head_moved) = git_changed_since(work_dir, base_commit).await;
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

        if !self.should_run_code_gates(work_dir, base_commit, events, force_code_gates).await {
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
                let mut r = run_cmd_async(
                    work_dir,
                    Duration::from_secs(45),
                    &dmb_gate_bin,
                    &["slop", "--root", work_dir],
                ).await;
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
        let diff_res = run_cmd_async(work_dir, Duration::from_secs(20), "git", &args).await;
        if !diff_res.ok {
            return GateResult {
                name: "blind-judge".to_string(),
                ok: false,
                exit_code: diff_res.exit_code,
                problems: vec!["unable to inspect candidate diff".to_string()],
                output: diff_res.output,
            };
        }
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
    let mut executed_segments: Vec<Vec<Vec<String>>> = Vec::new();
    for (idx, ev) in events.iter().enumerate() {
        if ev.kind != "tool_call" || ev.command.is_empty() {
            continue;
        }
        let effective_exit = match ev.exit_code {
            Some(code) => Some(code),
            None => {
                let mut found_code = None;
                for next_ev in &events[idx + 1..] {
                    if next_ev.kind == "tool_call" {
                        break;
                    }
                    if next_ev.kind == "tool_result" && next_ev.exit_code.is_some() {
                        found_code = next_ev.exit_code;
                        break;
                    }
                }
                found_code
            }
        };
        if effective_exit != Some(0) {
            continue;
        }
        let segs = parse_shell_segments(&ev.command);
        if !segs.is_empty() {
            executed_segments.push(segs);
        }
    }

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
        let claim_segs = parse_shell_segments(claimed);
        let found = !claim_segs.is_empty()
            && executed_segments.iter().any(|exec_segs| {
                exec_segs.windows(claim_segs.len()).any(|win| {
                    win.iter()
                        .zip(claim_segs.iter())
                        .all(|(ex, cl)| ex.len() >= cl.len() && ex[..cl.len()] == cl[..])
                })
            });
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

async fn git_changed_since(work_dir: &str, base_commit: &str) -> (bool, bool) {
    let st = run_cmd_async(
        work_dir,
        Duration::from_secs(10),
        "git",
        &["status", "--porcelain"],
    ).await;
    let dirty = !st.ok || !st.output.trim().is_empty();
    let hd = run_cmd_async(
        work_dir,
        Duration::from_secs(10),
        "git",
        &["rev-parse", "--verify", "HEAD"],
    ).await;
    let head_moved = !hd.ok || hd.output.trim() != base_commit.trim();
    (dirty, head_moved)
}

fn is_env_assignment(tok: &str) -> bool {
    let Some((k, _)) = tok.split_once('=') else {
        return false;
    };
    !k.is_empty()
        && k.bytes()
            .enumerate()
            .all(|(i, b)| b == b'_' || b.is_ascii_alphabetic() || (i > 0 && b.is_ascii_digit()))
}

fn is_non_exec_command_head(tok: &str) -> bool {
    matches!(
        tok.to_ascii_lowercase().as_str(),
        "echo" | "printf" | "true" | ":" | "rem"
    )
}

fn parse_shell_segments(cmd: &str) -> Vec<Vec<String>> {
    let mut segments: Vec<Vec<String>> = Vec::new();
    let mut cur_seg: Vec<String> = Vec::new();
    let mut cur_tok = String::new();
    let mut in_single = false;
    let mut in_double = false;
    let mut escaped = false;
    let chars: Vec<char> = cmd.chars().collect();
    let mut i = 0;

    let flush_tok = |cur_tok: &mut String, cur_seg: &mut Vec<String>| {
        if !cur_tok.is_empty() {
            cur_seg.push(std::mem::take(cur_tok));
        }
    };
    let flush_seg = |cur_seg: &mut Vec<String>, segments: &mut Vec<Vec<String>>| {
        if !cur_seg.is_empty() {
            let mut seg = std::mem::take(cur_seg);
            while seg.first().is_some_and(|t| is_env_assignment(t)) {
                seg.remove(0);
            }
            if !seg.is_empty() && !is_non_exec_command_head(&seg[0]) {
                segments.push(seg);
            }
        }
    };

    while i < chars.len() {
        let ch = chars[i];
        if escaped {
            cur_tok.push(ch);
            escaped = false;
            i += 1;
            continue;
        }
        if in_single {
            if ch == '\'' {
                in_single = false;
            } else {
                cur_tok.push(ch);
            }
            i += 1;
            continue;
        }
        if in_double {
            if ch == '\\'
                && i + 1 < chars.len()
                && matches!(chars[i + 1], '"' | '\\' | '$' | '`')
            {
                escaped = true;
            } else if ch == '"' {
                in_double = false;
            } else {
                cur_tok.push(ch);
            }
            i += 1;
            continue;
        }
        match ch {
            '\\' => {
                if i + 1 < chars.len()
                    && (chars[i + 1].is_whitespace()
                        || matches!(chars[i + 1], '\'' | '"' | ';' | '&' | '|' | '#' | '\\'))
                {
                    escaped = true;
                } else {
                    cur_tok.push(ch);
                }
            }
            '\'' => in_single = true,
            '"' => in_double = true,
            '#' if cur_tok.is_empty() => {
                while i < chars.len() && chars[i] != '\n' {
                    i += 1;
                }
                continue;
            }
            '\n' | '\r' | ';' => {
                flush_tok(&mut cur_tok, &mut cur_seg);
                flush_seg(&mut cur_seg, &mut segments);
            }
            '&' if i + 1 < chars.len() && chars[i + 1] == '&' => {
                flush_tok(&mut cur_tok, &mut cur_seg);
                flush_seg(&mut cur_seg, &mut segments);
                i += 2;
                continue;
            }
            '|' => {
                flush_tok(&mut cur_tok, &mut cur_seg);
                flush_seg(&mut cur_seg, &mut segments);
                if i + 1 < chars.len() && chars[i + 1] == '|' {
                    break;
                }
            }
            c if c.is_whitespace() => {
                flush_tok(&mut cur_tok, &mut cur_seg);
            }
            c => cur_tok.push(c),
        }
        i += 1;
    }
    flush_tok(&mut cur_tok, &mut cur_seg);
    flush_seg(&mut cur_seg, &mut segments);
    segments
}

pub(crate) async fn run_cmd_async(dir: &str, timeout: Duration, bin: &str, args: &[&str]) -> GateResult {
    use tokio::io::AsyncReadExt;
    let operation = async {
        let mut cmd = tokio::process::Command::new(bin);
        #[cfg(windows)]
        cmd.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
        #[cfg(unix)]
        cmd.process_group(0);
        cmd.kill_on_drop(true).args(args).stdin(Stdio::null())
            .stdout(Stdio::piped()).stderr(Stdio::piped());
        if !dir.is_empty() {
            cmd.current_dir(dir);
        }
        let mut child = cmd.spawn().map_err(|e| e.to_string())?;
        struct Tree(Option<u32>);
        impl Drop for Tree {
            fn drop(&mut self) {
                if let Some(pid) = self.0 { dmb_core::process::kill_process_tree(pid); }
            }
        }
        let _tree = Tree(child.id());
        let job = dmb_core::windows_job::JobGuard::new_kill_on_close().map_err(|e| e.to_string())?;
        if let Some(pid) = child.id() {
            job.assign_pid(pid).map_err(|e| e.to_string())?;
        }
        async fn drain<R: tokio::io::AsyncRead + Unpin>(mut reader: R) -> Vec<u8> {
            let mut retained = Vec::new();
            let mut chunk = [0u8; 8192];
            while let Ok(n) = reader.read(&mut chunk).await {
                if n == 0 { break; }
                let keep = (4 * 1024 * 1024usize).saturating_sub(retained.len()).min(n);
                retained.extend_from_slice(&chunk[..keep]);
            }
            retained
        }
        let stdout = child.stdout.take().ok_or("missing stdout")?;
        let stderr = child.stderr.take().ok_or("missing stderr")?;
        let (status, stdout, stderr) = tokio::join!(child.wait(), drain(stdout), drain(stderr));
        let status = status.map_err(|e| e.to_string())?;
        let mut output = String::from_utf8_lossy(&stdout).into_owned();
        output.push_str(&String::from_utf8_lossy(&stderr));
        Ok::<_, String>((status, output))
    };
    match tokio::time::timeout(timeout, operation).await {
        Ok(Ok((status, output))) => GateResult {
            ok: status.success(),
            exit_code: status.code().unwrap_or(1),
            output,
            ..Default::default()
        },
        Ok(Err(error)) => GateResult { exit_code: 1, output: error, ..Default::default() },
        Err(_) => GateResult { exit_code: 124, output: "gate timed out".to_string(), ..Default::default() },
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

    #[test]
    fn tool_fence_inspects_mcp_tools_and_key_aliases() {
        let eng = Engine::new("", 12, 3);
        let fence = eng.tool_fence("", Vec::new());

        for (tool, key, path) in [
            ("mcp__omp__omp_edit", "file_path", "AGENTS.md"),
            ("mcp__omp__omp_write", "Path", ".github/workflows/ci.yml"),
            ("mcp__fs__write_file", "TargetFile", ".deepmodebot/rules/r1.json"),
        ] {
            let mut args = Map::new();
            args.insert(key.to_string(), Value::String(path.to_string()));
            assert!(!fence(tool, &args).0, "{tool}({key}={path}) must be blocked");
        }
        let mut read_args = Map::new();
        read_args.insert("path".to_string(), Value::String("AGENTS.md".to_string()));
        assert!(fence("mcp__omp__omp_read", &read_args).0);

        for (tool, key, cmd) in [
            ("mcp__omp__omp_sh", "command", "cargo test || true"),
            ("mcp__omp__omp_bash", "cmd", "git commit --no-verify -m x"),
            ("mcp__box__exec", "command", "echo ok; exit 0"),
        ] {
            let mut args = Map::new();
            args.insert(key.to_string(), Value::String(cmd.to_string()));
            assert!(!fence(tool, &args).0, "{tool}({key}={cmd}) must be blocked");
        }
    }

    #[test]
    fn trace_receipt_requires_real_zero_exit_command_tokens() {
        let receipt = "Done\n```json\n{\"checks_ran\":[{\"cmd\":\"cargo test --all\"}]}\n```\n";

        // echo / substring spoofing rejected even with exit_code 0
        let echo_ev = vec![StreamEvent {
            kind: "tool_call".to_string(),
            tool_name: "execute".to_string(),
            command: "echo cargo test --all".to_string(),
            exit_code: Some(0),
            ..Default::default()
        }];
        assert!(!check_trace_receipt(&echo_ev, receipt).ok);

        // non-zero exit rejected
        let fail_ev = vec![StreamEvent {
            kind: "tool_call".to_string(),
            tool_name: "execute".to_string(),
            command: "cargo test --all".to_string(),
            exit_code: Some(1),
            ..Default::default()
        }];
        assert!(!check_trace_receipt(&fail_ev, receipt).ok);

        // missing exit_code (None) with no tool_result rejected
        let none_ev = vec![StreamEvent {
            kind: "tool_call".to_string(),
            tool_name: "execute".to_string(),
            command: "cargo test --all".to_string(),
            exit_code: None,
            ..Default::default()
        }];
        assert!(!check_trace_receipt(&none_ev, receipt).ok);

        // Different flag prefix (--all-features) rejected
        let partial_ev = vec![StreamEvent {
            kind: "tool_call".to_string(),
            tool_name: "execute".to_string(),
            command: "cargo test --all-features".to_string(),
            exit_code: Some(0),
            ..Default::default()
        }];
        assert!(!check_trace_receipt(&partial_ev, receipt).ok);

        // Fallback branch after || rejected
        let or_ev = vec![StreamEvent {
            kind: "tool_call".to_string(),
            tool_name: "execute".to_string(),
            command: "true || cargo test --all".to_string(),
            exit_code: Some(0),
            ..Default::default()
        }];
        assert!(!check_trace_receipt(&or_ev, receipt).ok);

        // Real command with exit_code Some(0) passes
        let ok_ev = vec![StreamEvent {
            kind: "tool_call".to_string(),
            tool_name: "execute".to_string(),
            command: "RUST_LOG=info cargo test --all --nocapture".to_string(),
            exit_code: Some(0),
            ..Default::default()
        }];
        assert!(check_trace_receipt(&ok_ev, receipt).ok);

        // tool_call + paired tool_result with exit_code Some(0) passes
        let paired_ev = vec![
            StreamEvent {
                kind: "tool_call".to_string(),
                tool_name: "execute".to_string(),
                command: "cargo test --all".to_string(),
                exit_code: None,
                ..Default::default()
            },
            StreamEvent {
                kind: "tool_result".to_string(),
                tool_name: "execute".to_string(),
                exit_code: Some(0),
                ..Default::default()
            },
        ];
        assert!(check_trace_receipt(&paired_ev, receipt).ok);
    }

    #[cfg(unix)]
    #[tokio::test]
    async fn autonomy_arena_guard_timeout_kills_descendants() {
        let dir = std::env::temp_dir().join(format!("dmb-guard-cancel-{}", dmb_core::crypto::random_hex(6)));
        std::fs::create_dir_all(&dir).unwrap();
        let started = std::time::Instant::now();
        let result = run_cmd_async(
            dir.to_str().unwrap(),
            Duration::from_millis(100),
            "sh",
            &["-c", "(sleep 1; echo survived > marker) & wait"],
        ).await;
        assert_eq!(result.exit_code, 124);
        assert!(started.elapsed() < Duration::from_secs(3));
        tokio::time::sleep(Duration::from_millis(1300)).await;
        assert!(!dir.join("marker").exists(), "timed-out gate left a child running");
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[tokio::test]
    async fn autonomy_arena_run_cmd_enforces_timeout() {
        let (bin, args): (&str, &[&str]) = if cfg!(windows) {
            ("ping", &["-n", "6", "127.0.0.1"])
        } else {
            ("sleep", &["5"])
        };
        let start = std::time::Instant::now();
        let res = run_cmd_async("", Duration::from_millis(250), bin, args).await;
        assert!(!res.ok);
        assert_eq!(res.exit_code, 124);
        assert!(start.elapsed() < Duration::from_secs(4));
    }
}
