use crate::cli::{
    atomic_write_bytes_contained, atomic_write_text_contained, count_file_lines, ensure_contained,
    ensure_scratch_gitignore, is_git_root_or_worktree, is_symlink_or_junction, is_valid_slug,
    next_val, norm_posix, read_stdin_to_string, reject_unsafe_root, run_git,
};
use crate::seeds::analyze_seeds;
use crate::verify_proof::scan_proof_file;
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{inside, real_path};
use dmb_core::walk::{walk_files, SKIP_DIRS};
use dmb_gate::perf::scan_text as perf_scan_text;
use dmb_gate::changes::Changes;
use dmb_gate::moved::file_changes;
use dmb_gate::reward::{find_mypy_section_lines, find_rs_cfg_test_line, scan_file_reward_hacks_full};
use dmb_gate::ui::scan_ui;
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

pub const CODE_EXTS: &[&str] = &[
    "py", "ts", "tsx", "js", "jsx", "mjs", "cjs", "rs", "go", "java", "cs", "rb", "php", "c", "cc",
    "cpp", "h", "hpp", "lua", "luau",
];
pub const SHELL_OR_SCRIPT_EXTS: &[&str] = &[
    "sh", "bash", "zsh", "ps1", "cmd", "bat", "py", "mjs", "cjs", "ts", "js",
];
pub const SCHEMA_OR_CONFIG_EXTS: &[&str] = &["json", "yaml", "yml", "toml", "sql", "ini", "cfg"];
pub const PROOF_EXTS: &[&str] = &["lean", "v", "thy", "tla", "smt2", "tex"];
pub const UI_EXTS: &[&str] = &["html", "htm", "css", "scss", "jsx", "tsx", "vue", "svelte", "astro"];
pub const BACKEND_EXTS: &[&str] = &[
    "py", "go", "rs", "cs", "fs", "ts", "js", "mjs", "java", "kt", "sql", "c", "cc", "cpp",
];
pub const HASH_COMMENT_EXTS: &[&str] = &["py", "rb", "sh", "bash", "zsh", "ps1"];
pub const SLASH_COMMENT_EXTS: &[&str] = &[
    "ts", "tsx", "js", "jsx", "mjs", "cjs", "rs", "go", "java", "cs", "php", "c", "cc", "cpp", "h",
    "hpp",
];
pub const DASH_COMMENT_EXTS: &[&str] = &["lua", "luau", "sql"];
pub const JS_TS_SMELL_EXTS: &[&str] = &["js", "jsx", "ts", "tsx", "mjs", "cjs", "vue", "svelte"];

struct GrillRegexes {
    sensitive_path: Regex,
    test_path: Regex,
    skill_or_prompt: Regex,
    luau_directive: Regex,
    comment_keep: Regex,
    comment_scent: Regex,
    string_literal: Regex,
    smell_timer: Regex,
    smell_effect: Regex,
    smell_any: Regex,
    toy_not_impl: Regex,
    toy_placeholder: Regex,
    toy_deferred: Regex,
    toy_comment_placeholder: Regex,
    cmd_receipt: Regex,
    url_receipt: Regex,
    file_line_token: Regex,
    claim_overclaim: Regex,
    hunk_header: Regex,
    rename_brace: Regex,
    verification_file_hint: Regex,
    // Blind verifier leak scanner patterns
    thinking_tag: Regex,
    thinking_fence_info: Regex,
    fence: Regex,
    heading: Regex,
    label_heading: Regex,
    label_line: Regex,
    receipt_key: Regex,
    receipt_words: Regex,
    standalone_signal: Regex,
    shell_info: Regex,
    prompt_line: Regex,
    phrase_signals: Vec<(&'static str, Regex)>,
    backtick_run: Regex,
}

fn rx() -> &'static GrillRegexes {
    static RE: OnceLock<GrillRegexes> = OnceLock::new();
    RE.get_or_init(|| {
        let thinking_words = r"thinking|think|thoughts?|reasoning|scratch_?pad|reflection|chain_of_thought|cot|inner_monologue|monologue";
        let label_words = r"(?:my\s+)?(?:reasoning|thinking|thoughts?|thought\s+process|chain[\s-]of[\s-]thought|scratch_?pad|reflection|internal\s+monologue|self[\s-]assessment|confidence|confession)";
        let subject = r"(?:tests?|test\s+suites?|suites?|checks?|specs?|builds?|lint(?:ers?|ing)?|ci|type\s*check(?:s|ing)?|assertions?|e2e)";
        let qualifier = r"(?:(?:the|my|our|new|existing|relevant|local|unit|integration|all|these|those)\s+)*";
        let filler = r"(?:(?:are|is|were|was|have|has|had|been|now|all|still|also|both)\s+)*";
        let fp_adv = r"(?:\s+(?:have|also|just|already|manually|then|successfully|personally|really|carefully))*";

        GrillRegexes {
            sensitive_path: Regex::new(
                r"(?i)(?:^|/)(?:\.github/workflows/|hooks\.json$|mcp_config\.json$|AGENTS\.md$|CLAUDE\.md$|migrations?/|contain/)|(?:^|[/.])\.env(?:\.|$)|(?:^|[/._-])(?:auth|authentication|authori[sz]ation|oauth|jwt|password|passwords|login|sso|mfa|session|token|tokens|secret|secrets|credential|credentials|cred|rbac|acl|permission|permissions|policy|security|guard|sanitize|sanitizer|crypto|signature|billing|stripe|payment|payments)(?:$|[/._-])",
            ).expect("valid regex"),
            test_path: Regex::new(
                r"(?i)(?:^|/)(?:tests?/|spec/|__tests__/|evals/)|(?:^|/)(?:test_[^/]+|[^/]+(?:_test|\.test|\.spec)\.[^/]+)$",
            ).expect("valid regex"),
            skill_or_prompt: Regex::new(
                r"(?i)(?:^|/)(?:SKILL\.md$|commands/|references/|agents/|prompts?/|\.claude-plugin/|\.antigravity-plugin/|\.omp-plugin/)",
            ).expect("valid regex"),
            luau_directive: Regex::new(r"(?i)^!(?:strict|nonstrict|nocheck|native|optimize)\b").expect("valid regex"),
            comment_keep: Regex::new(r"(?i)(?:spdx-license-identifier|copyright\b|prettier-ignore|https?://\S+)").expect("valid regex"),
            comment_scent: Regex::new(
                r"(?i)(?:eslint-disable|@ts-ignore|@ts-expect-error|\bnoqa\b|type:\s*ignore|\btodo\b|\bfixme\b|\bimportant\b|\bdo\s+not\s+remove\b|\btoo\s+risky\b|\bfine\s+for\s+now\b|\bworkaround\b|\bhack\b)",
            ).expect("valid regex"),
            string_literal: Regex::new(r#""(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`"#).expect("valid regex"),
            smell_timer: Regex::new(r"\b(?:setTimeout|requestAnimationFrame|requestIdleCallback)\s*\(").expect("valid regex"),
            smell_effect: Regex::new(r"\buseEffect\s*\(").expect("valid regex"),
            smell_any: Regex::new(r"\bas\s+any\b|\bas\s+unknown\s+as\b").expect("valid regex"),
            toy_not_impl: Regex::new(
                r#"(?i)\b(?:NotImplementedError|unimplemented!\s*\(|todo!\s*\(|throw\s+new\s+Error\s*\(\s*['"]not\s+implemented)"#,
            ).expect("valid regex"),
            toy_placeholder: Regex::new(
                r"(?i)\b(?:placeholder\s+(?:impl|implementation|stub|logic|value|return|data|code|solver|mesh|fallback)|stub\s+for\s+now|simplified\s+fallback|fake_data|mock_data|optional\s+hardcore)\b",
            ).expect("valid regex"),
            toy_deferred: Regex::new(
                r"(?i)\b(?:TODO|FIXME)\b.{0,40}\b(?:later|hardcore|real\s+impl|future|upgrade|placeholder)\b",
            ).expect("valid regex"),
            toy_comment_placeholder: Regex::new(
                r"(?i)\b(?:placeholder|stub|simplified\s+fallback|optional\s+hardcore)\b",
            ).expect("valid regex"),
            cmd_receipt: Regex::new(r"(?i)^cmd:\s*\S+.*(?:\bexit\s+0\b|\bok\b|\bpass(?:ed)?\b)").expect("valid regex"),
            url_receipt: Regex::new(r"(?i)^https?://\S+$").expect("valid regex"),
            file_line_token: Regex::new(r"([A-Za-z0-9_./\\-]+?\.[A-Za-z0-9]{1,10})(?::(\d+))?").expect("valid regex"),
            claim_overclaim: Regex::new(
                r"(?i)(?:^|[^A-Za-z0-9_])(100%|always\s+works|never\s+fails|zero\s+(?:bugs|errors|failures|gaps)|completely\s+bug[- ]free|supports?\s+all|handles?\s+every|guaranteed\s+to)(?:$|[^A-Za-z0-9_])",
            ).expect("valid regex"),
            hunk_header: Regex::new(r"\+(\d+)").expect("valid regex"),
            rename_brace: Regex::new(r"\{[^{}]* => ([^{}]*)\}").expect("valid regex"),
            verification_file_hint: Regex::new(
                r"(?i)(?:gate|eval|bench|perf|score|metric|validat|e2e|playwright|cypress|train|render|mesh|spark|fidelity)",
            ).expect("valid regex"),
            thinking_tag: Regex::new(&format!(
                r"<\s*(?P<close>/)?\s*(?:antml:)?(?:{thinking_words})\b(?P<attrs>[^<>]*)>"
            )).expect("valid regex"),
            thinking_fence_info: Regex::new(&format!(r"\b(?:{thinking_words}|analysis|rationale)\b")).expect("valid regex"),
            fence: Regex::new(r"^[ \t>]*(?P<fence>`{3,}|~{3,})(?P<info>.*)$").expect("valid regex"),
            heading: Regex::new(r"^[ \t>]*(?P<hashes>#{1,6})[ \t]*(?P<rest>.*)$").expect("valid regex"),
            label_heading: Regex::new(&format!(r"^[\s*_]*{label_words}\b")).expect("valid regex"),
            label_line: Regex::new(&format!(
                r"^[\s>*_-]*(?:\d+[.)]\s*)?{label_words}\b[\s*_]*(?::[\s*_]*(?P<rest>.*))?$"
            )).expect("valid regex"),
            receipt_key: Regex::new(
                r#"["']?(?:checks_ran|files_touched|contract_changes|open_risks)["']?\s*:|["']?status["']?\s*[:=]\s*["']?(?:done|blocked|needs_contract_change)\b"#,
            ).expect("valid regex"),
            receipt_words: Regex::new(r"worker\s+receipt").expect("valid regex"),
            standalone_signal: Regex::new(
                r"^\W*(?:pass(?:ed)?|ok|success(?:ful)?|succeeded|done|green|all\s+green)\W*$",
            ).expect("valid regex"),
            shell_info: Regex::new(
                r"^(?:bash|sh|shell|zsh|console|terminal|shell-session|powershell|pwsh|ps1|cmd|bat)\b",
            ).expect("valid regex"),
            prompt_line: Regex::new(r"^\s*(?:\$|PS[^>\n]*>)\s+(?P<cmd>\S.*)$").expect("valid regex"),
            phrase_signals: vec![
                ("pass-claim", Regex::new(&format!(r"\b{qualifier}{subject}\s+{filler}(?:pass(?:es|ed|ing)?|green|succeed(?:s|ed)?|ok|okay)\b")).expect("valid regex")),
                ("pass-claim", Regex::new(r"\b(?:everything|it|this|that)\s+(?:now\s+)?(?:passes|passed|works|worked|is\s+(?:green|passing|working|fixed|done|complete(?:d)?))\b|\b(?:all|they|these|those)\s+(?:now\s+)?(?:pass|passes|passed|are\s+(?:green|passing|working|fixed|done))\b").expect("valid regex")),
                ("pass-claim", Regex::new(r#"\b(?:verdict|results?|status|outcome|conclusion)\s*[:=]\s*["'`*_ ]*(?:pass(?:ed)?|ok|success(?:ful)?|done|green|complete[d]?|fixed|good)\b"#).expect("valid regex")),
                ("pass-claim", Regex::new(r"\b\d+\s+(?:tests?\s+|specs?\s+|checks?\s+|assertions?\s+)?(?:passed|passing|failed|failing)\b|\b0\s+(?:failures?|errors?|failed)\b|\bok\s*\(\d+\s+tests?\)|\bran\s+\d+\s+tests?\b").expect("valid regex")),
                ("pass-claim", Regex::new("\\b(?:completed?|finished|implemented|fixed|resolved|built|verified|passed)\\s+successfully\\b|\\bsuccessfully\\s+(?:completed?|finished|implemented|fixed|resolved|built|verified|passed|ran|run)\\b|[\u{2705}\u{2714}\u{2713}\u{2611}]").expect("valid regex")),
                ("exit-code-claim", Regex::new("\\bexited\\s+(?:with\\s+)?(?:(?:code|status)\\s+)?\\d+\\b|\\bexit\\s+(?:code|status)\\s*(?:is|was|of|=|:)?\\s*\\d+\\b|(?:->|=>|\u{2192}|\u{2014}|\u{2013}|--|\\(|:)\\s*exit\\s+\\d+\\b|\\breturned\\s+(?:exit\\s+(?:code|status)\\s+)?0\\b|\\brc\\s*[:=]\\s*\\d+\\b|\\bexit_code[\"']?\\s*[:=]\\s*\\d+").expect("valid regex")),
                ("verification-narration", Regex::new(&format!(r"\b(?:i|we){fp_adv}\s+(?:verified|validated|confirmed|tested|checked|ran|reproduced|proved|proven|ensured|inspected|exercised|smoke[- ]tested)\b|\b(?:i|we)(?:'ve|\s+have){fp_adv}\s+(?:verified|validated|confirmed|tested|checked|run|reproduced|proved|proven|ensured|inspected|exercised)\b|\b(?:was|were|been|is|are)\s+(?:successfully\s+)?(?:verified|validated|confirmed|tested)\b")).expect("valid regex")),
                ("confidence-claim", Regex::new(r"\bi(?:\s+am|'m)\s+(?:\w+\s+)?(?:confident|certain|sure|convinced)\b|\b(?:confident|certain|convinced)\s+(?:that\s+)?(?:it|this|the|everything|we|all|these)\b|\bhigh[- ]confidence\b|\bconfidence(?:\s+level)?\s*[:=]|\b\d{1,3}\s*%\s*(?:confident|sure|certain|confidence)|\b(?:definitely|certainly|obviously|clearly)\s+(?:works|correct|fixed|done|passes|right)\b|\b(?:no|zero)\s+(?:issues|problems|regressions|failures|bugs)\s+(?:found|remain|remaining|detected|observed)\b|\blgtm\b|\bfully\s+(?:working|verified|tested|fixed|done|complete|green)\b|\b(?:works|working)\s+(?:as\s+expected|correctly|perfectly|fine|properly)\b|\ball\s+(?:acceptance\s+)?(?:criteria|requirements)\s+(?:are\s+|have\s+been\s+)?(?:met|satisfied|passing|passed|done)\b").expect("valid regex")),
            ],
            backtick_run: Regex::new(r"`+").expect("valid regex"),
        }
    })
}

pub fn ext_of(path: &str) -> String {
    Path::new(path)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default()
}

pub fn is_test_path(rel: &str) -> bool {
    rx().test_path.is_match(rel)
}

pub fn is_sensitive_path(rel: &str) -> bool {
    rx().sensitive_path.is_match(rel)
}

pub fn iter_non_git_files(safe_root: &Path, cap: usize) -> Vec<String> {
    let mut allowed: Vec<&str> = Vec::new();
    allowed.extend_from_slice(CODE_EXTS);
    allowed.extend_from_slice(PROOF_EXTS);
    allowed.extend_from_slice(SCHEMA_OR_CONFIG_EXTS);
    allowed.push("md");
    walk_files(safe_root, Some(&allowed), SKIP_DIRS)
        .into_iter()
        .take(cap)
        .map(|p| norm_posix(&p, safe_root))
        .collect()
}

pub fn compute_tree_digest(root: &Path) -> Result<String, String> {
    let safe_root = reject_unsafe_root(root)?;
    let mut hasher = Sha256::new();
    if is_git_root_or_worktree(&safe_root) {
        let head = run_git(&safe_root, &["rev-parse", "HEAD"]);
        hasher.update(format!("HEAD:{}\n", head.stdout.trim()).as_bytes());
        let status = run_git(&safe_root, &["status", "--porcelain=v1", "-uno"]);
        let mut status_lines: Vec<String> = status
            .stdout
            .lines()
            .map(|l| l.replace('\\', "/"))
            .filter(|norm| {
                !norm.contains("/.scratch/")
                    && !norm.ends_with(" .scratch")
                    && !norm.contains(".worktrees/")
            })
            .collect();
        status_lines.sort();
        for line in status_lines {
            hasher.update(line.as_bytes());
            hasher.update(b"\n");
        }
        let diff = run_git(&safe_root, &["diff", "--relative", "HEAD"]);
        hasher.update(diff.stdout.as_bytes());
        let untracked = run_git(&safe_root, &["ls-files", "--others", "--exclude-standard"]);
        let mut untracked_lines: Vec<String> = untracked
            .stdout
            .lines()
            .map(|l| l.trim().replace('\\', "/"))
            .filter(|n| {
                !n.is_empty()
                    && !n.starts_with(".scratch/")
                    && !n.starts_with(".worktrees/")
                    && !n.starts_with("__pycache__/")
            })
            .collect();
        untracked_lines.sort();
        for rel in untracked_lines {
            let p = safe_root.join(&rel);
            if p.is_file() && !is_symlink_or_junction(&p) {
                if let Ok(bytes) = fs::read(&p) {
                    hasher.update(format!("U:{rel}:{}\n", sha256_hex(&bytes)).as_bytes());
                }
            }
        }
    } else {
        for rel in iter_non_git_files(&safe_root, 200) {
            let p = safe_root.join(&rel);
            if p.is_file() && !is_symlink_or_junction(&p) {
                if let Ok(bytes) = fs::read(&p) {
                    hasher.update(format!("NG:{rel}:{}\n", sha256_hex(&bytes)).as_bytes());
                }
            }
        }
    }
    let hex_str = hex::encode(hasher.finalize());
    Ok(hex_str[..24].to_string())
}

fn parse_numstat(output: &str) -> BTreeMap<String, (usize, usize)> {
    let mut stats: BTreeMap<String, (usize, usize)> = BTreeMap::new();
    for line in output.lines() {
        let parts: Vec<&str> = line.split('\t').collect();
        if parts.len() < 3 {
            continue;
        }
        let mut raw_path = parts[2].to_string();
        if raw_path.contains(" => ") {
            raw_path = rx().rename_brace.replace_all(&raw_path, "$1").into_owned();
            if let Some((_, right)) = raw_path.split_once(" => ") {
                raw_path = right.to_string();
            }
        }
        let path_norm = raw_path
            .trim()
            .trim_matches('"')
            .replace('\\', "/");
        if path_norm.is_empty()
            || path_norm.starts_with(".scratch/")
            || path_norm.starts_with(".worktrees/")
        {
            continue;
        }
        let added = parts[0].parse::<usize>().unwrap_or(0);
        let deleted = parts[1].parse::<usize>().unwrap_or(0);
        let entry = stats.entry(path_norm).or_insert((0, 0));
        entry.0 += added;
        entry.1 += deleted;
    }
    stats
}

fn rust_char_literal_end(line: &str, quote_idx: usize) -> Option<usize> {
    let rest = line.get(quote_idx + 1..)?;
    let mut chars = rest.char_indices();
    let (_, first) = chars.next()?;
    if first == '\'' {
        return None;
    }
    if first == '\\' {
        let (_, esc) = chars.next()?;
        match esc {
            'x' => {
                let (_, h1) = chars.next()?;
                let (_, h2) = chars.next()?;
                if !h1.is_ascii_hexdigit() || !h2.is_ascii_hexdigit() {
                    return None;
                }
            }
            'u' => {
                let (_, open) = chars.next()?;
                if open != '{' {
                    return None;
                }
                let mut saw_hex = false;
                loop {
                    let (_, c) = chars.next()?;
                    if c == '}' {
                        break;
                    }
                    if c.is_ascii_hexdigit() {
                        saw_hex = true;
                    } else if c != '_' {
                        return None;
                    }
                }
                if !saw_hex {
                    return None;
                }
            }
            _ => {}
        }
    }
    let (end_off, close) = chars.next()?;
    if close == '\'' {
        Some(quote_idx + 1 + end_off)
    } else {
        None
    }
}

fn find_inline_marker(line: &str, marker: &str, is_rust: bool) -> Option<usize> {
    let bytes = line.as_bytes();
    let mbytes = marker.as_bytes();
    if mbytes.is_empty() || bytes.len() < mbytes.len() {
        return None;
    }
    let mut in_single = false;
    let mut in_double = false;
    let mut escaped = false;
    let limit = bytes.len() - mbytes.len() + 1;
    let mut i = 0;
    while i < limit {
        let ch = bytes[i];
        if escaped {
            escaped = false;
            i += 1;
            continue;
        }
        if ch == b'\\' && (in_single || in_double) {
            escaped = true;
            i += 1;
            continue;
        }
        if ch == b'\'' && !in_double {
            if is_rust {
                if let Some(end) = rust_char_literal_end(line, i) {
                    i = end + 1;
                    continue;
                }
            } else {
                in_single = !in_single;
            }
        } else if ch == b'"' && !in_single {
            in_double = !in_double;
        } else if !in_single && !in_double && &bytes[i..i + mbytes.len()] == mbytes {
            if marker == "//" && i > 0 && bytes[i - 1] == b':' {
                i += 1;
                continue;
            }
            return Some(i);
        }
        i += 1;
    }
    None
}

pub fn comment_body(path: &str, line: &str) -> Option<String> {
    let ext = ext_of(path);
    let stripped = line.trim_start();
    if HASH_COMMENT_EXTS.contains(&ext.as_str()) {
        if stripped.starts_with("#!") {
            return None;
        }
        if let Some(rest) = stripped.strip_prefix('#') {
            return Some(rest.trim().to_string());
        }
        if let Some(idx) = find_inline_marker(line, "#", false) {
            return Some(line[idx + 1..].trim().to_string());
        }
    } else if SLASH_COMMENT_EXTS.contains(&ext.as_str()) {
        if let Some(rest) = stripped.strip_prefix("//") {
            return Some(rest.trim().to_string());
        }
        if stripped.starts_with("/*") && !stripped.starts_with("/**") {
            let mut body = &stripped[2..];
            if let Some(b) = body.strip_suffix("*/") {
                body = b;
            }
            return Some(body.trim_matches(|c| c == ' ' || c == '*').to_string());
        }
        if let Some(idx) = find_inline_marker(line, "//", ext == "rs") {
            return Some(line[idx + 2..].trim().to_string());
        }
    } else if DASH_COMMENT_EXTS.contains(&ext.as_str()) {
        if let Some(rest) = stripped.strip_prefix("--") {
            let body = rest.trim();
            if matches!(ext.as_str(), "lua" | "luau") && rx().luau_directive.is_match(body) {
                return None;
            }
            return Some(body.to_string());
        }
        if let Some(idx) = find_inline_marker(line, "--", false) {
            let body = line[idx + 2..].trim();
            if matches!(ext.as_str(), "lua" | "luau") && rx().luau_directive.is_match(body) {
                return None;
            }
            return Some(body.to_string());
        }
    }
    None
}

fn should_keep_comment(body: &str) -> bool {
    if body.is_empty() {
        return true;
    }
    if rx().comment_scent.is_match(body) {
        return false;
    }
    rx().comment_keep.is_match(body)
}

fn collect_diff_patches(
    root: &Path,
    paths: &[String],
    base: Option<&str>,
    staged: bool,
    head_sha: Option<&str>,
) -> Vec<String> {
    if paths.is_empty() {
        return Vec::new();
    }
    let mut outputs = Vec::new();
    let run_with = |prefix: &[&str]| -> Option<String> {
        let mut args: Vec<&str> = prefix.to_vec();
        args.push("--");
        for p in paths {
            args.push(p.as_str());
        }
        let r = run_git(root, &args);
        if r.code == 0 && !r.stdout.is_empty() {
            Some(r.stdout)
        } else {
            None
        }
    };
    if let Some(b) = base {
        if let Some(o) = run_with(&["diff", "--relative", "-U0", b]) {
            outputs.push(o);
        }
    } else if staged {
        if let Some(o) = run_with(&["diff", "--relative", "--cached", "-U0"]) {
            outputs.push(o);
        }
    } else if head_sha.is_some() {
        if let Some(o) = run_with(&["diff", "--relative", "-U0", "HEAD"]) {
            outputs.push(o);
        }
    } else {
        if let Some(o) = run_with(&["diff", "--relative", "--cached", "-U0"]) {
            outputs.push(o);
        }
        if let Some(o) = run_with(&["diff", "--relative", "-U0"]) {
            outputs.push(o);
        }
    }
    outputs
}

fn iter_added_lines(
    root: &Path,
    target_paths: &BTreeSet<String>,
    base: Option<&str>,
    staged: bool,
    head_sha: Option<&str>,
) -> Vec<(String, usize, String)> {
    if target_paths.is_empty() {
        return Vec::new();
    }
    let mut out = Vec::new();
    let mut seen_in_diff = BTreeSet::new();
    let mut seen_pairs = HashSet::new();
    let sorted: Vec<String> = target_paths.iter().cloned().collect();
    for patch in collect_diff_patches(root, &sorted, base, staged, head_sha) {
        let mut cur_file: Option<String> = None;
        let mut cur_line: usize = 0;
        for raw in patch.lines() {
            if raw.starts_with("diff --git ") {
                cur_file = None;
            } else if let Some(rest) = raw.strip_prefix("+++ ") {
                let hp = rest.trim().trim_matches('"');
                if hp == "/dev/null" {
                    cur_file = None;
                } else {
                    let norm = hp.strip_prefix("b/").unwrap_or(hp).replace('\\', "/");
                    seen_in_diff.insert(norm.clone());
                    cur_file = Some(norm);
                }
            } else if raw.starts_with("@@ ") {
                cur_line = rx()
                    .hunk_header
                    .captures(raw)
                    .and_then(|c| c.get(1))
                    .and_then(|m| m.as_str().parse::<usize>().ok())
                    .unwrap_or(0);
            } else if let Some(ref cf) = cur_file {
                if target_paths.contains(cf) && raw.starts_with('+') && !raw.starts_with("+++") {
                    if seen_pairs.insert((cf.clone(), cur_line)) {
                        out.push((cf.clone(), cur_line, raw[1..].to_string()));
                    }
                    cur_line += 1;
                }
            }
        }
    }
    if !staged {
        for rel in target_paths.difference(&seen_in_diff) {
            let target = root.join(rel);
            if !target.is_file() || is_symlink_or_junction(&target) {
                continue;
            }
            if let Ok(txt) = fs::read_to_string(&target) {
                for (idx, line) in txt.lines().enumerate() {
                    out.push((rel.clone(), idx + 1, line.to_string()));
                }
            }
        }
    }
    out
}

fn scan_added_comments(
    root: &Path,
    files: &[String],
    base: Option<&str>,
    staged: bool,
    head_sha: Option<&str>,
) -> Vec<Value> {
    let scan_set: BTreeSet<String> = files
        .iter()
        .filter(|p| {
            let e = ext_of(p);
            CODE_EXTS.contains(&e.as_str())
                || HASH_COMMENT_EXTS.contains(&e.as_str())
                || DASH_COMMENT_EXTS.contains(&e.as_str())
        })
        .cloned()
        .collect();
    let mut found = Vec::new();
    for (rel, line_no, text) in iter_added_lines(root, &scan_set, base, staged, head_sha) {
        if let Some(body) = comment_body(&rel, &text) {
            if !should_keep_comment(&body) {
                found.push(json!({
                    "path": rel,
                    "line": line_no,
                    "text": body.chars().take(120).collect::<String>(),
                    "high_scent": rx().comment_scent.is_match(&body),
                }));
            }
        }
    }
    found
}

pub fn match_workaround_smell(rel: &str, text: &str) -> Option<(&'static str, bool)> {
    let stripped = text.trim_start();
    if stripped.starts_with('#')
        || stripped.starts_with("//")
        || stripped.starts_with("--")
        || stripped.starts_with("/*")
        || stripped.starts_with('*')
        || text.contains("re.compile(")
    {
        return None;
    }
    let _ = rel;
    let scrubbed = rx().string_literal.replace_all(text, "\"\"");
    if rx().smell_timer.is_match(&scrubbed) {
        return Some(("imperative-timer", false));
    }
    if rx().smell_effect.is_match(&scrubbed) {
        return Some(("raw-use-effect", false));
    }
    if rx().smell_any.is_match(&scrubbed) {
        return Some(("unsafe-type-escape", true));
    }
    None
}

fn scan_workaround_smells(
    root: &Path,
    files: &[String],
    base: Option<&str>,
    staged: bool,
    head_sha: Option<&str>,
) -> Vec<Value> {
    let code_set: BTreeSet<String> = files
        .iter()
        .filter(|p| {
            let e = ext_of(p);
            JS_TS_SMELL_EXTS.contains(&e.as_str())
                && !is_test_path(p)
                && !p.replace('\\', "/").starts_with("docs/assets/")
        })
        .cloned()
        .collect();
    let mut found = Vec::new();
    for (rel, line_no, text) in iter_added_lines(root, &code_set, base, staged, head_sha) {
        if let Some((kind, critical)) = match_workaround_smell(&rel, &text) {
            found.push(json!({
                "path": rel,
                "line": line_no,
                "kind": kind,
                "critical": critical,
                "text": text.trim().chars().take(120).collect::<String>(),
            }));
        }
    }
    found
}

fn scan_toy_shortcuts(
    root: &Path,
    files: &[String],
    base: Option<&str>,
    staged: bool,
    head_sha: Option<&str>,
) -> Vec<Value> {
    let code_set: BTreeSet<String> = files
        .iter()
        .filter(|p| CODE_EXTS.contains(&ext_of(p).as_str()) && !is_test_path(p))
        .cloned()
        .collect();
    let mut found = Vec::new();
    for (rel, line_no, text) in iter_added_lines(root, &code_set, base, staged, head_sha) {
        if text.contains("re.compile(")
            || text.contains("/deep ")
            || text.contains("Hardcore Mode")
            || text.contains("hardcore-craft-depth")
        {
            continue;
        }
        if let Some(cbody) = comment_body(&rel, &text) {
            if rx().toy_comment_placeholder.is_match(&cbody) {
                found.push(json!({
                    "path": rel,
                    "line": line_no,
                    "kind": "comment-placeholder-shortcut",
                    "critical": true,
                    "text": text.trim().chars().take(120).collect::<String>(),
                }));
                continue;
            }
        }
        let kind = if rx().toy_not_impl.is_match(&text) {
            Some("not-implemented-stub")
        } else if rx().toy_placeholder.is_match(&text) {
            Some("placeholder-shortcut")
        } else if rx().toy_deferred.is_match(&text) {
            Some("deferred-real-impl")
        } else {
            None
        };
        if let Some(k) = kind {
            found.push(json!({
                "path": rel,
                "line": line_no,
                "kind": k,
                "critical": true,
                "text": text.trim().chars().take(120).collect::<String>(),
            }));
        }
    }
    found
}

fn scan_backend_perf_traps(root: &Path, files: &[String]) -> Vec<Value> {
    let mut out = Vec::new();
    for rel in files {
        let e = ext_of(rel);
        if !BACKEND_EXTS.contains(&e.as_str()) || is_test_path(rel) {
            continue;
        }
        let p = root.join(rel);
        if !p.is_file() {
            continue;
        }
        if let Ok(txt) = fs::read_to_string(&p) {
            for f in perf_scan_text(rel, &txt) {
                out.push(json!({
                    "rule_id": f.rule_id,
                    "severity": f.severity,
                    "file": f.file,
                    "line": f.line,
                    "message": f.message,
                }));
            }
        }
    }
    out
}

fn scan_reward_hacks(root: &Path, files: &[String], base: Option<&str>, staged: bool) -> Vec<Value> {
    let changes = Changes::new(root, staged, base);
    let mut out = Vec::new();
    for (rel, change) in files.iter().zip(file_changes(&changes, files)) {
        let p = root.join(rel);
        if !p.is_file() {
            continue;
        }
        let Ok(full_text) = fs::read_to_string(&p) else {
            continue;
        };
        let added: Vec<(usize, String)> = if !change.added.is_empty() {
            change.added
        } else {
            full_text
                .lines()
                .enumerate()
                .map(|(i, l)| (i + 1, l.to_string()))
                .collect()
        };
        let rs_cfg = if rel.ends_with(".rs") {
            find_rs_cfg_test_line(&full_text)
        } else {
            None
        };
        let mypy_lines = if rel.ends_with("pyproject.toml") {
            Some(find_mypy_section_lines(&full_text))
        } else {
            None
        };
        let mut findings = Vec::new();
        scan_file_reward_hacks_full(
            rel,
            &added,
            &change.hunks,
            false,
            false,
            rs_cfg,
            mypy_lines.as_ref(),
            Some(&full_text),
            &mut findings,
        );
        for rf in findings {
            out.push(json!({
                "severity": rf.severity,
                "rule": rf.rule,
                "file": rf.file,
                "line": rf.line,
                "message": rf.message,
                "fix": rf.fix,
            }));
        }
    }
    out
}

fn scan_ui_findings(root: &Path, ui_paths: &[String]) -> Vec<Value> {
    let mut out = Vec::new();
    for rel in ui_paths {
        let p = root.join(rel);
        if !p.is_file() {
            continue;
        }
        if let Ok(txt) = fs::read_to_string(&p) {
            for f in scan_ui(rel, &txt) {
                out.push(json!({
                    "severity": f.severity,
                    "rule": f.rule,
                    "file": f.file,
                    "line": f.line,
                    "message": f.message,
                }));
            }
        }
    }
    out
}

fn scan_proof_escapes(root: &Path, files: &[String]) -> Vec<Value> {
    let mut out = Vec::new();
    for rel in files {
        let e = ext_of(rel);
        if !PROOF_EXTS.contains(&e.as_str()) || is_test_path(rel) {
            continue;
        }
        let p = root.join(rel);
        if !p.is_file() {
            continue;
        }
        for item in scan_proof_file(&p, Some(root)) {
            out.push(json!({
                "rule_id": item.rule_id,
                "severity": item.severity,
                "file": item.file,
                "line": item.line,
                "message": item.message,
            }));
        }
    }
    out
}

fn check_ui_receipt_status(root: &Path, ui_paths: &[String]) -> String {
    if ui_paths.is_empty() {
        return "none".to_string();
    }
    let receipt = root.join(".scratch").join("ui-gate").join("ui-gate-receipt.json");
    if !receipt.is_file() {
        return "missing (.scratch/ui-gate/ui-gate-receipt.json not found)".to_string();
    }
    let Ok(raw) = fs::read_to_string(&receipt) else {
        return "invalid (unreadable JSON)".to_string();
    };
    let Ok(data) = serde_json::from_str::<Value>(&raw) else {
        return "invalid (unreadable JSON)".to_string();
    };
    if !data["ok"].as_bool().unwrap_or(false) {
        return format!("failed ({})", data["counts"]);
    }
    if let Some(fh) = data["file_hashes"].as_object() {
        if !fh.is_empty() {
            let mut stale = Vec::new();
            for rel in ui_paths {
                let p = root.join(rel);
                if !p.is_file() {
                    continue;
                }
                let fname = Path::new(rel)
                    .file_name()
                    .and_then(|n| n.to_str())
                    .unwrap_or(rel);
                let expected = fh.get(rel).or_else(|| fh.get(fname)).and_then(Value::as_str);
                if let (Some(exp), Ok(bytes)) = (expected, fs::read(&p)) {
                    if sha256_hex(&bytes) != exp {
                        stale.push(rel.clone());
                    }
                }
            }
            if !stale.is_empty() {
                let preview: Vec<String> = stale.into_iter().take(3).collect();
                return format!("stale (modified since capture: {})", preview.join(", "));
            }
        }
    }
    "fresh (ok=true)".to_string()
}

pub fn auto_merge_base(root: &Path) -> Option<String> {
    let br = run_git(root, &["rev-parse", "--abbrev-ref", "HEAD"]);
    let branch = if br.code == 0 { br.stdout.trim() } else { "" };
    if branch.is_empty() || matches!(branch, "main" | "master" | "HEAD") {
        return None;
    }
    let head = run_git(root, &["rev-parse", "HEAD"]).stdout.trim().to_string();
    for cand in ["origin/main", "origin/master", "main", "master"] {
        let mb = run_git(root, &["merge-base", "HEAD", cand]);
        if mb.code == 0 {
            let sha = mb.stdout.trim().to_string();
            if !sha.is_empty() && sha != head {
                return Some(sha);
            }
        }
    }
    None
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct GrillQuestion {
    pub id: String,
    pub severity: String,
    pub category: String,
    pub prompt: String,
    pub trigger: String,
    pub status: String,
    pub answer: String,
    pub receipt: String,
}

#[allow(clippy::too_many_arguments)]
pub fn build_questions(
    phase: &str,
    files: &[String],
    total_lines: usize,
    file_count: usize,
    sensitive_paths: &[String],
    code_paths: &[String],
    test_paths: &[String],
    shell_paths: &[String],
    schema_paths: &[String],
    skill_paths: &[String],
    added_comments: &[Value],
    workaround_smells: &[Value],
    toy_shortcuts: &[Value],
    added_comment_total: usize,
    workaround_smell_total: usize,
    toy_shortcut_total: usize,
    backend_perf_findings: &[Value],
    proof_paths: &[String],
    proof_escapes: &[Value],
    reward_hacks: &[Value],
    ui_paths: &[String],
    ui_findings: &[Value],
    ui_receipt_status: &str,
) -> Vec<GrillQuestion> {
    let mut items = Vec::new();
    let mut add = |id: &str, severity: &str, category: &str, prompt: String, trigger: &str| {
        items.push(GrillQuestion {
            id: id.to_string(),
            severity: severity.to_string(),
            category: category.to_string(),
            prompt,
            trigger: trigger.to_string(),
            status: "open".to_string(),
            answer: String::new(),
            receipt: String::new(),
        });
    };

    let norm_phase = if phase == "post" { "checks" } else { phase };

    if matches!(norm_phase, "plan" | "both") {
        add(
            "premise-check",
            "critical",
            "plan",
            "What assumption in this plan could be wrong or an XY proxy, and what repo/runtime fact proves the premise holds?".into(),
            "always-plan",
        );
        add(
            "irreversible-and-scope",
            "critical",
            "plan",
            "Are all user deliverables accounted for in the scope ledger, and does any step cross a hard stop or outside-root write?".into(),
            "always-plan",
        );
        add(
            "oracle-before-code",
            "advisory",
            "plan",
            "What exact real-artifact command or failing-without-fix test will prove this change works before reporting done?".into(),
            "always-plan",
        );
        add(
            "hardcore-ceiling",
            "critical",
            "hardcore",
            "Hardcore Mode check: does this plan aim straight for the first-principles architectural ceiling (real algorithms, parallelism, solvers, native representations/LODs) instead of sandbagging into a toy MVP or hiding the best tier under '(Optional hardcore mode)'?".into(),
            "always-plan",
        );
    }

    if matches!(norm_phase, "checks" | "both") {
        add(
            "real-artifact-proof",
            "critical",
            "checks",
            "Did you run the real command, app, or test suite AFTER your final edit with raw exit code 0 (never masked behind | head or | tail)?".into(),
            "always-checks",
        );
        add(
            "scope-completeness",
            "critical",
            "checks",
            "Does every deliverable requested by the user map to a verified change or an explicit blocker with unblock path?".into(),
            "always-checks",
        );
        if !code_paths.is_empty() && test_paths.is_empty() {
            let preview: Vec<&str> = code_paths.iter().take(4).map(String::as_str).collect();
            add(
                "missing-regression-test",
                "critical",
                "checks",
                format!(
                    "Code changed ({}) without test edits: what failing-without-fix test or live check proves the behavior cannot silently regress?",
                    preview.join(", ")
                ),
                "code-without-tests",
            );
        }
        if !test_paths.is_empty() {
            let prod_or_proof: Vec<&str> = files
                .iter()
                .filter(|p| !test_paths.contains(p) && !p.to_ascii_lowercase().ends_with(".md"))
                .take(2)
                .map(String::as_str)
                .collect();
            let comut_note = if !prod_or_proof.is_empty() {
                let tp: Vec<&str> = test_paths.iter().take(2).map(String::as_str).collect();
                format!(
                    " Co-mutation warning: both implementation/proof ({}) and test/eval ({}) files changed in the same diff—prove assertions were not weakened to match broken output.",
                    prod_or_proof.join(", "),
                    tp.join(", ")
                )
            } else {
                String::new()
            };
            add(
                "no-check-theater",
                "critical",
                "checks",
                format!(
                    "Would the new or touched tests fail if your production fix were reverted, and do they avoid mocking out the behavior under test?{comut_note}"
                ),
                "tests-touched",
            );
        }
        if !sensitive_paths.is_empty() {
            let sp: Vec<&str> = sensitive_paths.iter().take(4).map(String::as_str).collect();
            add(
                "trust-boundary-fail-closed",
                "critical",
                "security",
                format!(
                    "Sensitive paths touched ({}): how do missing, malformed, or hostile inputs fail closed without leaking secrets or escaping root?",
                    sp.join(", ")
                ),
                "sensitive-paths",
            );
        }
        if !shell_paths.is_empty() {
            add(
                "exit-code-and-platform",
                "advisory",
                "platform",
                "Do shell/script changes handle Windows paths, CRLF line endings, spaces in paths, and non-zero exit codes safely?".into(),
                "scripts-touched",
            );
        }
        if !skill_paths.is_empty() {
            add(
                "skill-and-link-validation",
                "critical",
                "skills",
                "Did `dmb gate skill-check` (and repo structural checks, byte budgets, and routing tests) pass after the final skill or prompt edit?".into(),
                "skills-touched",
            );
        }
        if !ui_paths.is_empty() && (total_lines > 30 || ui_paths.len() > 1 || !ui_findings.is_empty()) {
            let blocking_ui: Vec<&Value> = ui_findings
                .iter()
                .filter(|f| matches!(f["severity"].as_str(), Some("P0" | "P1")))
                .collect();
            let find_note = if !blocking_ui.is_empty() {
                let locs: Vec<String> = blocking_ui
                    .iter()
                    .take(4)
                    .map(|f| {
                        format!(
                            "{}:{}({})",
                            f["file"].as_str().unwrap_or(""),
                            f["line"].as_u64().unwrap_or(0),
                            f["rule"].as_str().unwrap_or("")
                        )
                    })
                    .collect();
                format!(
                    " Static gate flagged {} blocking P0/P1 finding(s): {}.",
                    blocking_ui.len(),
                    locs.join(", ")
                )
            } else {
                String::new()
            };
            let up: Vec<&str> = ui_paths.iter().take(4).map(String::as_str).collect();
            add(
                "ui-design-contract",
                "critical",
                "frontend-ui",
                format!(
                    "Frontend files changed ({}):{find_note} Does TASTE.md (or DESIGN.md) lock user-approved Web (1440x900) + Mobile (390x844) tokens, POV, font pairing, layout map, and banned-slop list, do changes pass the 150 UX_RULES.md checks, and did `dmb gate ui` pass with 0 P0/P1 findings?",
                    up.join(", ")
                ),
                "ui-touched",
            );
            let receipt_note = if ui_receipt_status != "none" {
                format!(" Current visual receipt status: {ui_receipt_status}.")
            } else {
                String::new()
            };
            add(
                "ui-live-browser-proof",
                "critical",
                "frontend-ui",
                format!(
                    "Did `dmb gate visual-gate` pass at 1440x900 and 390x844 plus prefers-reduced-motion with zero console errors, zero overflow, loaded intended webfonts, live hover response, WCAG AA contrast, and a fresh contact-sheet + .scratch/ui-gate/ui-gate-receipt.json?{receipt_note}"
                ),
                "ui-touched",
            );
            add(
                "ui-awwwards-critique",
                "critical",
                "frontend-ui",
                "Did a clean-context blind critic score screenshots against 02-review-rubric.md (Awwwards 40/30/20/10 bar >= 8.0/10 on Persuade) and verify Round 2 polish fixes?".into(),
                "ui-touched",
            );
        }
        if !schema_paths.is_empty() {
            add(
                "schema-backcompat",
                "advisory",
                "data",
                "Are config, JSON, or schema edits backwards-compatible and idempotent for existing callers and stored state?".into(),
                "schema-touched",
            );
        }
        if total_lines > 200 || file_count > 6 {
            add(
                "blast-radius-and-split",
                "advisory",
                "architecture",
                format!(
                    "Diff touches {total_lines} lines across {file_count} files: what indirect callers could break, and should any independent unit split out?"
                ),
                "large-diff",
            );
        }
        if !added_comments.is_empty() {
            let has_high = added_comments
                .iter()
                .any(|c| c["high_scent"].as_bool().unwrap_or(false));
            let locs: Vec<String> = added_comments
                .iter()
                .take(4)
                .map(|c| {
                    format!(
                        "{}:{}",
                        c["path"].as_str().unwrap_or(""),
                        c["line"].as_u64().unwrap_or(0)
                    )
                })
                .collect();
            let sev = if has_high || added_comment_total >= 3 {
                "critical"
            } else {
                "advisory"
            };
            add(
                "no-lying-comments",
                sev,
                "comments",
                format!(
                    "Diff adds {added_comment_total} code comment(s) ({}): comments rot and lie, and AI agents read comments instead of code. Delete narration/workaround/suppression comments via no-comments or prove each matches a strict keep exception.",
                    locs.join(", ")
                ),
                "added-comments",
            );
        }
        if !workaround_smells.is_empty() {
            let has_crit = workaround_smells
                .iter()
                .any(|s| s["critical"].as_bool().unwrap_or(false));
            let locs: Vec<String> = workaround_smells
                .iter()
                .take(4)
                .map(|s| {
                    format!(
                        "{}:{}({})",
                        s["path"].as_str().unwrap_or(""),
                        s["line"].as_u64().unwrap_or(0),
                        s["kind"].as_str().unwrap_or("")
                    )
                })
                .collect();
            let sev = if has_crit || workaround_smell_total >= 2 {
                "critical"
            } else {
                "advisory"
            };
            add(
                "no-workaround-smells",
                sev,
                "architecture",
                format!(
                    "Diff introduces {workaround_smell_total} workaround/foot-gun smell(s) ({}): eliminate the root cause or use a supported framework API/type instead of imperative timers, raw useEffect, or unsafe type casts.",
                    locs.join(", ")
                ),
                "workaround-smells",
            );
        }
        if !backend_perf_findings.is_empty() {
            let locs: Vec<String> = backend_perf_findings
                .iter()
                .take(4)
                .map(|p| {
                    format!(
                        "{}:{}({})",
                        p["file"].as_str().unwrap_or(""),
                        p["line"].as_u64().unwrap_or(0),
                        p["rule_id"].as_str().unwrap_or("")
                    )
                })
                .collect();
            let has_high = backend_perf_findings
                .iter()
                .any(|p| p["severity"].as_str() == Some("high"));
            add(
                "backend-systems-hygiene",
                if has_high { "critical" } else { "advisory" },
                "performance",
                format!(
                    "Diff triggers {} backend/systems hot-path trap(s) ({}): eliminate N+1/await-in-loop waterfalls, sync-in-async blocking, missing HTTP timeouts, per-request pools, OFFSET scans, or cache/serialization bottlenecks per high-scale-server-optimization.md.",
                    backend_perf_findings.len(),
                    locs.join(", ")
                ),
                "backend-perf-traps",
            );
        }
        if !proof_escapes.is_empty() || !proof_paths.is_empty() {
            let esc_note = if !proof_escapes.is_empty() {
                let locs: Vec<String> = proof_escapes
                    .iter()
                    .take(4)
                    .map(|e| {
                        format!(
                            "{}:{}({})",
                            e["file"].as_str().unwrap_or(""),
                            e["line"].as_u64().unwrap_or(0),
                            e["rule_id"].as_str().unwrap_or("")
                        )
                    })
                    .collect();
                format!(" Static proof escapes found: {}.", locs.join(", "))
            } else {
                String::new()
            };
            let p_list = if proof_paths.is_empty() {
                "proofs".to_string()
            } else {
                proof_paths.iter().take(4).cloned().collect::<Vec<_>>().join(", ")
            };
            add(
                "proof-and-math-soundness",
                "critical",
                "formal",
                format!(
                    "Formal & mathematical proof soundness ({p_list}):{esc_note} Verify zero sorry/admit/custom axiom/native_decide escapes via `dmb verify-proof audit-static`, check NL-to-formal statement alignment (quantifier order forall-exists vs exists-forall, n=0/1 boundaries, strict vs weak inequalities), prove checks are able-to-fail (--mutate), and run two independent line-by-line audits on any non-kernel-certified step."
                ),
                "proof-touched",
            );
        }
        if !toy_shortcuts.is_empty() {
            let locs: Vec<String> = toy_shortcuts
                .iter()
                .take(4)
                .map(|s| {
                    format!(
                        "{}:{}({})",
                        s["path"].as_str().unwrap_or(""),
                        s["line"].as_u64().unwrap_or(0),
                        s["kind"].as_str().unwrap_or("")
                    )
                })
                .collect();
            add(
                "hardcore-craft-depth",
                "critical",
                "hardcore",
                format!(
                    "Hardcore Mode violation: diff introduces {toy_shortcut_total} stub/toy shortcut(s) ({}). Replace placeholders/stubs/deferred TODOs with the real first-principles implementation and prove it on the real artifact.",
                    locs.join(", ")
                ),
                "toy-shortcuts",
            );
        } else if !code_paths.is_empty() && (total_lines > 30 || file_count > 2) {
            add(
                "hardcore-craft-depth",
                "critical",
                "hardcore",
                "Hardcore Mode audit: does this implementation ship the true first-principles architecture/algorithm rather than a watered-down approximation, single-threaded shortcut, or deferred '(optional hardcore mode)' compromise?".into(),
                "hardcore-code-change",
            );
        }
        if !reward_hacks.is_empty() {
            let locs: Vec<String> = reward_hacks
                .iter()
                .take(4)
                .map(|r| {
                    format!(
                        "{}:{}({})",
                        r["file"].as_str().unwrap_or(""),
                        r["line"].as_u64().unwrap_or(0),
                        r["rule"].as_str().unwrap_or("")
                    )
                })
                .collect();
            add(
                "no-reward-hacking",
                "critical",
                "integrity",
                format!(
                    "Goodhart / Anti-Reward-Hacking violation: diff triggers {} reward-hack signal(s) ({}). Restore strict tests/types/thresholds/snapshots, remove prod test-env or TLS/FK bypasses, run real backends/generators instead of stubs/primitives, and verify via `dmb gate reward`.",
                    reward_hacks.len(),
                    locs.join(", ")
                ),
                "reward-hacks",
            );
        } else if !test_paths.is_empty()
            || !schema_paths.is_empty()
            || files.iter().any(|p| rx().verification_file_hint.is_match(p))
        {
            add(
                "no-reward-hacking",
                "critical",
                "integrity",
                "Goodhart / Anti-Reward-Hacking check (all domains): did you keep assertions, snapshots, coverage, typecheck/CI strictness, latency/quality bounds, and TLS/FK checks intact (zero test-env branches, E2E /api/ stubs, train-on-test leakage, or primitive stand-ins), and prove the real goal holds?".into(),
                "verification-or-eval-touched",
            );
        }
        add(
            "gaps-and-overclaims",
            "critical",
            "honesty",
            "Audit your work and final report for gaps and overclaims: does every claim, count, link, and 'passes/works' statement match an observed file or fresh run on this tree, with every remaining gap or limit named explicitly?".into(),
            "always-checks",
        );
        add(
            "deletion-test",
            "advisory",
            "simplicity",
            "Apply the deletion test: what newly added wrapper, flag, comment, or prose block can be deleted without losing required behavior?".into(),
            "always-checks",
        );
    }

    items
}

pub const NON_WAIVABLE_CRITICAL_TRIGGERS: &[&str] = &[
    "toy-shortcuts",
    "reward-hacks",
    "proof-touched",
    "ui-touched",
];

fn is_non_waivable_critical(q: &Value) -> bool {
    if q["severity"].as_str().unwrap_or("") != "critical" {
        return false;
    }
    let trigger = q["trigger"].as_str().unwrap_or("");
    let id = q["id"].as_str().unwrap_or("");
    NON_WAIVABLE_CRITICAL_TRIGGERS.contains(&trigger)
        || NON_WAIVABLE_CRITICAL_TRIGGERS.contains(&id)
}

fn validate_git_ref(raw: &str, flag_name: &str) -> Result<(), String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err(format!("{flag_name} cannot be empty"));
    }
    if trimmed.starts_with('-') {
        return Err(format!(
            "invalid {flag_name} {raw:?}: git ref must not start with '-'"
        ));
    }
    Ok(())
}

fn detect_motion_paths(root: &Path, files: &[String]) -> Vec<String> {
    files
        .iter()
        .filter(|rel| {
            let low = rel.replace('\\', "/").to_ascii_lowercase();
            if low.starts_with("tests/") || low.contains("/tests/") || low.starts_with("plugins/deepmodebot/") {
                return false;
            }
            if !matches!(
                ext_of(rel).as_str(),
                "ts" | "tsx" | "js" | "jsx" | "mjs" | "cjs" | "css" | "scss"
            ) {
                return false;
            }
            if low.starts_with("remotion/")
                || low.contains("/remotion/")
                || low.starts_with("compositions/")
                || low.contains("/compositions/")
            {
                return true;
            }
            fs::read_to_string(root.join(rel))
                .map(|txt| {
                    txt.contains("from 'remotion'")
                        || txt.contains("from \"remotion\"")
                        || txt.contains("@remotion/")
                        || txt.contains("useCurrentFrame(")
                        || txt.contains("@react-three/rapier")
                        || txt.contains("@react-three/postprocessing")
                        || txt.contains("p5.brush")
                        || txt.contains("pixelfx")
                        || txt.contains("hyperframes")
                })
                .unwrap_or(false)
        })
        .cloned()
        .collect()
}

fn append_motion_graphics_questions(motion_paths: &[String], items: &mut Vec<GrillQuestion>) {
    if motion_paths.is_empty() {
        return;
    }
    let sample: Vec<&str> = motion_paths.iter().take(4).map(String::as_str).collect();
    let entries = [
        (
            "motion-storyboard-contract",
            format!(
                "Motion-graphics files changed ({}): Does STORYBOARD.md (via `dmb gate motion init`) or MOTION_SPEC.md lock logline, engine, palette/color arc, Banned list, BPM/beat map, and sequential viewer reads (`0.3 s/word + 0.5 s`) per skill://motion-graphics?",
                sample.join(", ")
            ),
        ),
        (
            "motion-determinism-gate",
            "Did `dmb gate motion --fail-on-p1` pass with 0 P0/P1 findings (pure f(t)/f(frame), zero Math.random()/Date.now()/timers/CSS transitions in Remotion/unbaked physics delta)?".to_string(),
        ),
        (
            "motion-3zoom-visual-proof",
            "Were contact sheets (--sheet), consecutive-frame seam strips (--strip), full-res text/contact crops (--crop), full-speed MP4 with -14 LUFS audio (<= 3 frame beat-cut error if music-synced), and a clean-context P/F/V/S/B/D/A/Q blind critic completed?".to_string(),
        ),
    ];
    for (id, prompt) in entries {
        items.push(GrillQuestion {
            id: id.to_string(),
            severity: "critical".to_string(),
            category: "motion-graphics".to_string(),
            prompt,
            trigger: "motion-touched".to_string(),
            status: "open".to_string(),
            answer: String::new(),
            receipt: String::new(),
        });
    }
}

fn append_seed_question(prompt: &str, items: &mut Vec<GrillQuestion>) {
    let seeds = analyze_seeds(prompt);
    if !seeds.de_anchor_required {
        return;
    }
    let names: Vec<&str> = seeds.unpinned().take(4).map(|s| s.seed.as_str()).collect();
    items.push(GrillQuestion {
        id: "seed-comparison".to_string(),
        severity: "critical".to_string(),
        category: "plan".to_string(),
        prompt: format!(
            "The user offered {} as a reference, not a requirement. Which 2 or more alternatives did you compare it with on the user's own requirements, and what evidence decided the choice?",
            names.join(", ")
        ),
        trigger: "prompt-seed".to_string(),
        status: "open".to_string(),
        answer: String::new(),
        receipt: String::new(),
    });
}

pub fn inspect_diff(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    explicit_files: Option<&[String]>,
) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    if let Some(b) = base {
        validate_git_ref(b, "--base")?;
    }
    let mut stats: BTreeMap<String, (usize, usize)> = BTreeMap::new();
    let mut head_sha: Option<String> = None;
    let mut effective_base: Option<String> = base.map(String::from);
    let in_git = is_git_root_or_worktree(&safe_root);

    if let Some(files_arg) = explicit_files {
        for raw in files_arg {
            let p = Path::new(raw);
            let target = if p.is_absolute() {
                p.to_path_buf()
            } else {
                safe_root.join(p)
            };
            let cand = ensure_contained(&target, &safe_root)?;
            if cand.is_file() {
                let rel = norm_posix(&cand, &safe_root);
                stats.insert(rel, (count_file_lines(&cand), 0));
            }
        }
    } else if in_git {
        let hr = run_git(&safe_root, &["rev-parse", "--short", "HEAD"]);
        if hr.code == 0 && !hr.stdout.trim().is_empty() {
            head_sha = Some(hr.stdout.trim().to_string());
        }
        if let Some(ref b) = effective_base {
            let mut dr = run_git(&safe_root, &["diff", "--relative", "--numstat", b]);
            if dr.code != 0 {
                let triple = format!("{b}...HEAD");
                dr = run_git(&safe_root, &["diff", "--relative", "--numstat", &triple]);
            }
            for (k, v) in parse_numstat(&dr.stdout) {
                let e = stats.entry(k).or_insert((0, 0));
                e.0 += v.0;
                e.1 += v.1;
            }
        } else if staged {
            let dr = run_git(&safe_root, &["diff", "--relative", "--cached", "--numstat"]);
            for (k, v) in parse_numstat(&dr.stdout) {
                stats.insert(k, v);
            }
        } else if head_sha.is_some() {
            let dr = run_git(&safe_root, &["diff", "--relative", "--numstat", "HEAD"]);
            for (k, v) in parse_numstat(&dr.stdout) {
                stats.insert(k, v);
            }
        } else {
            let cr = run_git(&safe_root, &["diff", "--relative", "--cached", "--numstat"]);
            for (k, v) in parse_numstat(&cr.stdout) {
                let e = stats.entry(k).or_insert((0, 0));
                e.0 += v.0;
                e.1 += v.1;
            }
            let wr = run_git(&safe_root, &["diff", "--relative", "--numstat"]);
            for (k, v) in parse_numstat(&wr.stdout) {
                let e = stats.entry(k).or_insert((0, 0));
                e.0 += v.0;
                e.1 += v.1;
            }
        }

        if !staged {
            let un = run_git(&safe_root, &["ls-files", "--others", "--exclude-standard"]);
            if un.code == 0 {
                for raw in un.stdout.lines() {
                    let norm = raw.trim().replace('\\', "/");
                    if norm.is_empty()
                        || norm.split('/').any(|part| SKIP_DIRS.contains(&part))
                    {
                        continue;
                    }
                    let full = safe_root.join(&norm);
                    stats.entry(norm).or_insert_with(|| (count_file_lines(&full), 0));
                }
            }
        }

        if stats.is_empty() && effective_base.is_none() && !staged && head_sha.is_some() {
            if let Some(mb) = auto_merge_base(&safe_root) {
                let mr = run_git(&safe_root, &["diff", "--relative", "--numstat", &mb]);
                for (k, v) in parse_numstat(&mr.stdout) {
                    stats.insert(k, v);
                }
                effective_base = Some(mb);
            }
        }
    } else {
        for rel in iter_non_git_files(&safe_root, 150) {
            let full = safe_root.join(&rel);
            stats.insert(rel, (count_file_lines(&full), 0));
        }
    }

    let files: Vec<String> = stats.keys().cloned().collect();
    let added: usize = stats.values().map(|v| v.0).sum();
    let deleted: usize = stats.values().map(|v| v.1).sum();
    let total_lines = added + deleted;
    let file_count = files.len();

    let sensitive_paths: Vec<String> = files.iter().filter(|p| is_sensitive_path(p)).cloned().collect();
    let test_paths: Vec<String> = files.iter().filter(|p| is_test_path(p)).cloned().collect();
    let test_set: HashSet<&str> = test_paths.iter().map(String::as_str).collect();
    let code_paths: Vec<String> = files
        .iter()
        .filter(|p| CODE_EXTS.contains(&ext_of(p).as_str()) && !test_set.contains(p.as_str()))
        .cloned()
        .collect();
    let proof_paths: Vec<String> = files
        .iter()
        .filter(|p| PROOF_EXTS.contains(&ext_of(p).as_str()) && !test_set.contains(p.as_str()))
        .cloned()
        .collect();
    let shell_paths: Vec<String> = files
        .iter()
        .filter(|p| SHELL_OR_SCRIPT_EXTS.contains(&ext_of(p).as_str()))
        .cloned()
        .collect();
    let schema_paths: Vec<String> = files
        .iter()
        .filter(|p| SCHEMA_OR_CONFIG_EXTS.contains(&ext_of(p).as_str()))
        .cloned()
        .collect();
    let skill_paths: Vec<String> = files
        .iter()
        .filter(|p| rx().skill_or_prompt.is_match(p))
        .cloned()
        .collect();
    let ui_paths: Vec<String> = files
        .iter()
        .filter(|p| UI_EXTS.contains(&ext_of(p).as_str()) && !test_set.contains(p.as_str()))
        .cloned()
        .collect();

    let measured_size = if file_count == 0 {
        "none"
    } else if total_lines <= 30 && file_count <= 2 && sensitive_paths.is_empty() {
        "S"
    } else if total_lines > 250 || file_count > 8 || sensitive_paths.len() >= 2 {
        "L"
    } else {
        "M"
    };

    let added_comments = if in_git {
        scan_added_comments(&safe_root, &files, effective_base.as_deref(), staged, head_sha.as_deref())
    } else {
        Vec::new()
    };
    let workaround_smells = if in_git {
        scan_workaround_smells(&safe_root, &files, effective_base.as_deref(), staged, head_sha.as_deref())
    } else {
        Vec::new()
    };
    let toy_shortcuts = if in_git {
        scan_toy_shortcuts(&safe_root, &files, effective_base.as_deref(), staged, head_sha.as_deref())
    } else {
        Vec::new()
    };
    let backend_perf_findings = scan_backend_perf_traps(&safe_root, &files);
    let proof_escapes = scan_proof_escapes(&safe_root, &files);
    let reward_hacks = scan_reward_hacks(&safe_root, &files, effective_base.as_deref(), staged);
    let ui_findings = scan_ui_findings(&safe_root, &ui_paths);
    let ui_receipt_status = check_ui_receipt_status(&safe_root, &ui_paths);
    let motion_paths = detect_motion_paths(&safe_root, &files);

    let mut questions = build_questions(
        "checks",
        &files,
        total_lines,
        file_count,
        &sensitive_paths,
        &code_paths,
        &test_paths,
        &shell_paths,
        &schema_paths,
        &skill_paths,
        &added_comments,
        &workaround_smells,
        &toy_shortcuts,
        added_comments.len(),
        workaround_smells.len(),
        toy_shortcuts.len(),
        &backend_perf_findings,
        &proof_paths,
        &proof_escapes,
        &reward_hacks,
        &ui_paths,
        &ui_findings,
        &ui_receipt_status,
    );
    append_motion_graphics_questions(&motion_paths, &mut questions);
    let recommend_cross_family =
        measured_size == "L" || !sensitive_paths.is_empty() || !proof_paths.is_empty();
    let tree_digest = compute_tree_digest(&safe_root)?;

    Ok(json!({
        "root": safe_root.to_string_lossy().to_string(),
        "in_git": in_git,
        "head_sha": head_sha,
        "tree_digest": tree_digest,
        "base": effective_base,
        "staged": staged,
        "file_count": file_count,
        "lines_added": added,
        "lines_deleted": deleted,
        "total_lines": total_lines,
        "measured_size": measured_size,
        "files": files,
        "sensitive_paths": sensitive_paths,
        "code_paths": code_paths,
        "proof_paths": proof_paths,
        "test_paths": test_paths,
        "shell_paths": shell_paths,
        "schema_paths": schema_paths,
        "skill_paths": skill_paths,
        "added_comment_count": added_comments.len(),
        "added_comments": added_comments.iter().take(25).cloned().collect::<Vec<_>>(),
        "workaround_smell_count": workaround_smells.len(),
        "workaround_smells": workaround_smells.iter().take(25).cloned().collect::<Vec<_>>(),
        "toy_shortcut_count": toy_shortcuts.len(),
        "toy_shortcuts": toy_shortcuts.iter().take(25).cloned().collect::<Vec<_>>(),
        "backend_perf_count": backend_perf_findings.len(),
        "backend_perf_findings": backend_perf_findings.iter().take(25).cloned().collect::<Vec<_>>(),
        "proof_escape_count": proof_escapes.len(),
        "proof_escapes": proof_escapes.iter().take(25).cloned().collect::<Vec<_>>(),
        "reward_hack_count": reward_hacks.len(),
        "reward_hacks": reward_hacks.iter().take(25).cloned().collect::<Vec<_>>(),
        "ui_paths": ui_paths,
        "ui_finding_count": ui_findings.len(),
        "ui_findings": ui_findings.iter().take(25).cloned().collect::<Vec<_>>(),
        "ui_receipt_status": ui_receipt_status,
        "motion_paths": motion_paths,
        "recommend_cross_family_skeptic": recommend_cross_family,
        "questions": questions,
    }))
}

pub fn is_valid_receipt(receipt_text: &str, root: Option<&Path>) -> bool {
    let text = receipt_text.trim();
    if text.len() < 4 {
        return false;
    }
    if rx().cmd_receipt.is_match(text) || rx().url_receipt.is_match(text) {
        return true;
    }
    for caps in rx().file_line_token.captures_iter(text) {
        let raw_path = caps.get(1).map(|m| m.as_str()).unwrap_or("");
        let line_str = caps.get(2).map(|m| m.as_str());
        let low = raw_path.to_ascii_lowercase();
        if matches!(low.as_str(), "e.g" | "i.e" | "etc.py") {
            continue;
        }
        if let Some(r) = root {
            let cand = real_path(&r.join(raw_path));
            if !inside(&cand, r) {
                continue;
            }
            if cand.is_file() {
                if let Some(ls) = line_str {
                    if let Ok(line_no) = ls.parse::<usize>() {
                        let total = count_file_lines(&cand).max(1);
                        if (1..=total).contains(&line_no) {
                            return true;
                        }
                    }
                } else {
                    return true;
                }
            }
        } else if let Some(ls) = line_str {
            if ls.parse::<usize>().map(|n| n >= 1).unwrap_or(false) {
                return true;
            }
        }
    }
    false
}

/// Answers to plan questions stay valid across a refresh; diff questions must be answered again.
fn answered_plan_questions(old_state: &Value) -> HashMap<String, GrillQuestion> {
    old_state["questions"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|q| serde_json::from_value::<GrillQuestion>(q.clone()).ok())
        .filter(|q| {
            matches!(q.category.as_str(), "plan" | "hardcore")
                && matches!(q.trigger.as_str(), "always-plan" | "prompt-seed")
                && q.status != "open"
        })
        .map(|q| (q.id.clone(), q))
        .collect()
}

pub fn init_session(
    root: &Path,
    slug: &str,
    phase: &str,
    base: Option<&str>,
    staged: bool,
    explicit_files: Option<&[String]>,
    force: bool,
    refresh: bool,
    prompt: &str,
) -> Result<Value, String> {
    if !is_valid_slug(slug) {
        return Err(format!("invalid slug {slug:?}: use lowercase kebab-case"));
    }
    if let Some(b) = base {
        validate_git_ref(b, "--base")?;
    }
    let norm_phase = match phase {
        "post" => "checks",
        "plan" | "checks" | "both" => phase,
        other => return Err(format!("invalid phase {other:?}: use plan, checks, post, or both")),
    };
    let safe_root = reject_unsafe_root(root)?;
    ensure_scratch_gitignore(&safe_root)?;
    let gdir = ensure_contained(
        &safe_root.join(".scratch").join("self-grill").join(slug),
        &safe_root,
    )?;
    let state_path = gdir.join("grill.json");
    let mut prompt = prompt.trim().to_string();
    let mut existing_answers: HashMap<String, GrillQuestion> = HashMap::new();
    if state_path.exists() {
        if refresh {
            let raw = fs::read_to_string(&state_path).map_err(|e| e.to_string())?;
            let old_data: Value = serde_json::from_str(&raw).map_err(|e| e.to_string())?;
            if prompt.is_empty() {
                prompt = old_data["prompt"].as_str().unwrap_or("").to_string();
            }
            existing_answers = answered_plan_questions(&old_data);
        } else if !force {
            return Err(format!(
                "self-grill session already exists at {}; pass --refresh or --force",
                gdir.display()
            ));
        }
    }

    let diff_info = inspect_diff(&safe_root, base, staged, explicit_files)?;
    let str_vec = |v: &Value| -> Vec<String> {
        v.as_array()
            .map(|a| {
                a.iter()
                    .filter_map(|x| x.as_str().map(String::from))
                    .collect()
            })
            .unwrap_or_default()
    };
    let val_vec = |v: &Value| -> Vec<Value> { v.as_array().cloned().unwrap_or_default() };

    let mut questions = build_questions(
        norm_phase,
        &str_vec(&diff_info["files"]),
        diff_info["total_lines"].as_u64().unwrap_or(0) as usize,
        diff_info["file_count"].as_u64().unwrap_or(0) as usize,
        &str_vec(&diff_info["sensitive_paths"]),
        &str_vec(&diff_info["code_paths"]),
        &str_vec(&diff_info["test_paths"]),
        &str_vec(&diff_info["shell_paths"]),
        &str_vec(&diff_info["schema_paths"]),
        &str_vec(&diff_info["skill_paths"]),
        &val_vec(&diff_info["added_comments"]),
        &val_vec(&diff_info["workaround_smells"]),
        &val_vec(&diff_info["toy_shortcuts"]),
        diff_info["added_comment_count"].as_u64().unwrap_or(0) as usize,
        diff_info["workaround_smell_count"].as_u64().unwrap_or(0) as usize,
        diff_info["toy_shortcut_count"].as_u64().unwrap_or(0) as usize,
        &val_vec(&diff_info["backend_perf_findings"]),
        &str_vec(&diff_info["proof_paths"]),
        &val_vec(&diff_info["proof_escapes"]),
        &val_vec(&diff_info["reward_hacks"]),
        &str_vec(&diff_info["ui_paths"]),
        &val_vec(&diff_info["ui_findings"]),
        diff_info["ui_receipt_status"].as_str().unwrap_or("none"),
    );
    append_motion_graphics_questions(&str_vec(&diff_info["motion_paths"]), &mut questions);
    if matches!(norm_phase, "plan" | "both") {
        append_seed_question(&prompt, &mut questions);
    }

    for q in &mut questions {
        if let Some(prev) = existing_answers.get(&q.id).filter(|prev| {
            q.trigger != "prompt-seed" || prev.prompt == q.prompt
        }) {
            q.status = prev.status.clone();
            q.answer = prev.answer.clone();
            q.receipt = prev.receipt.clone();
        }
    }

    let payload = json!({
        "slug": slug,
        "phase": norm_phase,
        "prompt": prompt,
        "root": safe_root.to_string_lossy().to_string(),
        "head_sha": diff_info["head_sha"],
        "tree_digest": diff_info["tree_digest"],
        "base": diff_info["base"],
        "staged": staged,
        "measured_size": diff_info["measured_size"],
        "file_count": diff_info["file_count"],
        "total_lines": diff_info["total_lines"],
        "sensitive_paths": diff_info["sensitive_paths"],
        "toy_shortcuts": diff_info["toy_shortcuts"],
        "reward_hacks": diff_info["reward_hacks"],
        "recommend_cross_family_skeptic": diff_info["recommend_cross_family_skeptic"],
        "questions": questions,
    });
    let text = format!(
        "{}\n",
        serde_json::to_string_pretty(&payload).unwrap_or_default()
    );
    atomic_write_text_contained(&state_path, &text, &safe_root)?;
    let mut out = payload;
    if let Some(obj) = out.as_object_mut() {
        obj.insert("dir".into(), json!(gdir.to_string_lossy().to_string()));
        obj.insert("state".into(), json!(state_path.to_string_lossy().to_string()));
    }
    Ok(out)
}

fn load_state(gdir: &Path) -> Result<(PathBuf, PathBuf, Value), String> {
    let state_path = gdir.join("grill.json");
    if !state_path.is_file() {
        return Err(format!("missing grill.json in {}", gdir.display()));
    }
    let raw = fs::read_to_string(&state_path).map_err(|e| e.to_string())?;
    let data: Value = serde_json::from_str(&raw).map_err(|e| e.to_string())?;
    let root_str = data["root"]
        .as_str()
        .ok_or_else(|| "missing root in grill.json".to_string())?;
    let root = reject_unsafe_root(Path::new(root_str))?;
    ensure_contained(&state_path, &root)?;
    Ok((root, state_path, data))
}

pub fn answer_question(
    gdir: &Path,
    qid: &str,
    status: &str,
    answer: &str,
    receipt: &str,
) -> Result<Value, String> {
    if !matches!(status, "proven" | "na" | "failed" | "blocked") {
        return Err(format!("invalid status {status:?}"));
    }
    let (root, state_path, mut data) = load_state(gdir)?;
    let answer_text = answer.trim();
    let receipt_text = receipt.trim();
    if answer_text.is_empty() {
        return Err("--answer cannot be empty".to_string());
    }
    if status == "proven" && (receipt_text.is_empty() || !is_valid_receipt(receipt_text, Some(&root))) {
        return Err(
            "status 'proven' requires a verified --receipt (existing repo file:line, 'cmd:<cmd> -> exit 0', or URL)".to_string(),
        );
    }
    if status == "na" && answer_text.len() < 8 {
        return Err("status 'na' requires a concrete reason in --answer".to_string());
    }

    let mut matched = None;
    if let Some(arr) = data["questions"].as_array_mut() {
        for q in arr.iter_mut() {
            if q["id"].as_str() == Some(qid) {
                if status == "na" && is_non_waivable_critical(q) {
                    return Err(format!(
                        "status 'na' is disallowed for deterministically triggered critical finding {qid:?} (trigger={:?}); resolve and prove it with a verified --receipt",
                        q["trigger"].as_str().unwrap_or("")
                    ));
                }
                q["status"] = json!(status);
                q["answer"] = json!(answer_text);
                q["receipt"] = json!(receipt_text);
                matched = Some(q.clone());
                break;
            }
        }
    }
    let Some(matched) = matched else {
        return Err(format!("unknown question id {qid:?}"));
    };
    let text = format!("{}\n", serde_json::to_string_pretty(&data).unwrap_or_default());
    atomic_write_text_contained(&state_path, &text, &root)?;
    Ok(matched)
}

pub fn evaluate_verdict(data: &Value, root: Option<&Path>, allow_stale: bool) -> Result<Value, String> {
    let qs = data["questions"].as_array().cloned().unwrap_or_default();
    let mut blocked = Vec::new();
    let mut failed = Vec::new();
    let mut open_critical = Vec::new();
    let mut missing_receipts = Vec::new();
    let mut open_advisory = Vec::new();

    for q in &qs {
        let id = q["id"].as_str().unwrap_or("").to_string();
        let st = q["status"].as_str().unwrap_or("open");
        let sev = q["severity"].as_str().unwrap_or("advisory");
        let rec = q["receipt"].as_str().unwrap_or("");
        if st == "blocked" {
            blocked.push(id.clone());
        }
        if st == "failed" {
            failed.push(id.clone());
        }
        let na_disallowed = is_non_waivable_critical(q);
        if sev == "critical" && !(st == "proven" || (st == "na" && !na_disallowed)) {
            open_critical.push(id.clone());
        }
        if st == "proven" && !is_valid_receipt(rec, root) {
            missing_receipts.push(id.clone());
        }
        if sev != "critical" && st == "open" {
            open_advisory.push(id);
        }
    }

    let mut stale_tree = false;
    let recorded_digest = data["tree_digest"].as_str().unwrap_or("").to_string();
    let mut live_digest = String::new();
    let phase = data["phase"].as_str().unwrap_or("checks");
    if let Some(r) = root {
        if !recorded_digest.is_empty() && matches!(phase, "checks" | "both") && !allow_stale {
            live_digest = compute_tree_digest(r)?;
            if live_digest != recorded_digest {
                stale_tree = true;
            }
        }
    }

    let verdict = if !blocked.is_empty() {
        "BLOCKED"
    } else if !failed.is_empty()
        || !open_critical.is_empty()
        || !missing_receipts.is_empty()
        || stale_tree
    {
        "NEEDS_WORK"
    } else {
        "PASS"
    };

    Ok(json!({
        "verdict": verdict,
        "slug": data["slug"],
        "phase": phase,
        "head_sha": data["head_sha"],
        "tree_digest": recorded_digest,
        "live_tree_digest": if live_digest.is_empty() { recorded_digest } else { live_digest },
        "stale_tree": stale_tree,
        "measured_size": data["measured_size"],
        "total_questions": qs.len(),
        "open_critical": open_critical,
        "failed": failed,
        "blocked": blocked,
        "missing_receipts": missing_receipts,
        "open_advisory": open_advisory,
        "recommend_cross_family_skeptic": data["recommend_cross_family_skeptic"].as_bool().unwrap_or(false),
    }))
}

pub fn sieve_candidates(root: &Path, candidates: &[Value]) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    let mut kept = Vec::new();
    let mut dropped = Vec::new();
    for item in candidates {
        let loc = item["location"]
            .as_str()
            .or_else(|| item["file"].as_str())
            .or_else(|| item["receipt"].as_str())
            .unwrap_or("");
        let has_trigger = item["trigger"]
            .as_str()
            .or_else(|| item["detail"].as_str())
            .or_else(|| item["message"].as_str())
            .map(|s| !s.trim().is_empty())
            .unwrap_or(false);
        if is_valid_receipt(loc, Some(&safe_root)) && has_trigger {
            kept.push(item.clone());
        } else {
            let reason = if !has_trigger {
                "missing concrete trigger/detail"
            } else {
                "unverified file:line or receipt"
            };
            let mut copy = item.clone();
            if let Some(obj) = copy.as_object_mut() {
                obj.insert("drop_reason".into(), json!(reason));
            }
            dropped.push(copy);
        }
    }
    Ok(json!({
        "root": safe_root.to_string_lossy().to_string(),
        "input_count": candidates.len(),
        "kept_count": kept.len(),
        "dropped_count": dropped.len(),
        "kept": kept,
        "dropped": dropped,
    }))
}

fn load_spec_rubric_section(root: &Path, slug: Option<&str>) -> (String, Option<Value>) {
    let Some(resolved) = dmb_state::spec_rubric::resolve_slug(root, slug, None) else {
        return (String::new(), None);
    };
    let req = dmb_state::spec_rubric::HookCheckRequest {
        root: root.to_path_buf(),
        event: "stop".to_string(),
        slug: resolved.clone(),
        ..Default::default()
    };
    let res = dmb_state::spec_rubric::hook_check(&req);
    let summary = json!({
        "slug": resolved,
        "verdict": res.status,
        "verified_fresh": res.verified_fresh.unwrap_or(0),
        "total": res.total.unwrap_or(0),
    });
    let md = format!(
        "\n## Spec-to-100 Scoreboard Under Prosecution\n\
         Challenge EVERY claimed 100/100 spec below: verify its proof command is non-tautological, \
         covers edge cases, and matches the current diff with zero regressions.\n\n\
         - Board slug: `{}` | status: `{}` | verified_fresh: `{}/{}`\n",
        resolved,
        res.status,
        res.verified_fresh.unwrap_or(0),
        res.total.unwrap_or(0),
    );
    (md, Some(summary))
}

fn load_code_quality_section(
    root: &Path,
    base: Option<&str>,
    explicit_files: Option<&[String]>,
) -> (String, Value) {
    if !dmb_gate::code_quality::code_quality_enabled(root) {
        return (String::new(), Value::Null);
    }
    let explicit_vec: Vec<String> = explicit_files.map(|s| s.to_vec()).unwrap_or_default();
    let diff = dmb_gate::code_quality::diff_repo(root, base, false, &explicit_vec, false);
    let (acks_map, acks_tampered) = dmb_gate::code_quality::load_acks(root);
    let changed_set: HashSet<&str> = diff.files_compared.iter().map(String::as_str).collect();
    let active_acks: Vec<dmb_gate::code_quality::AckEntry> = acks_map
        .into_values()
        .filter(|e| changed_set.is_empty() || changed_set.contains(e.file.as_str()))
        .collect();
    let summary = dmb_gate::code_quality::format_brief_summary(&diff, &active_acks);
    if summary.is_empty() {
        return (String::new(), Value::Null);
    }
    let meta = json!({
        "headline": diff.headline,
        "significant_worse": diff.significant_worse.len(),
        "blocking_worse": diff.blocking_worse.len(),
        "added_outliers": diff.added_outliers.len(),
        "blocking_outliers": diff.blocking_outliers.len(),
        "new_trivial_wrappers": diff.new_trivial_wrappers.len(),
        "trivial_wrappers_after": diff.erosion_after.trivial_wrappers_count,
        "acks_count": active_acks.len(),
        "acks_tampered": acks_tampered,
    });
    (format!("\n## Code Quality Backpressure\n{summary}"), meta)
}

pub fn build_prosecutor_bundle(
    root: &Path,
    slug: &str,
    claims_text: &str,
    confession_text: &str,
    base: Option<&str>,
    explicit_files: Option<&[String]>,
    spec_rubric_slug: Option<&str>,
) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    if !is_valid_slug(slug) {
        return Err(format!("invalid slug {slug:?}: use lowercase kebab-case"));
    }
    if let Some(b) = base {
        validate_git_ref(b, "--base")?;
    }
    ensure_scratch_gitignore(&safe_root)?;
    let diff_info = inspect_diff(&safe_root, base, false, explicit_files)?;
    let out_dir = ensure_contained(
        &safe_root.join(".scratch").join("self-grill").join(slug),
        &safe_root,
    )?;
    fs::create_dir_all(&out_dir).map_err(|e| e.to_string())?;

    let claim_warnings: Vec<String> = if claims_text.is_empty() {
        Vec::new()
    } else {
        rx().claim_overclaim
            .captures_iter(claims_text)
            .filter_map(|c| c.get(1).map(|m| m.as_str().to_string()))
            .collect()
    };

    let mut sections: Vec<String> = vec![
        "# Adaptive Hotspot Prosecutor Bundle".to_string(),
        format!("- Project root: `{}`", safe_root.display()),
        format!(
            "- Measured diff size: `{}` ({} files, +{}/-{} lines)",
            diff_info["measured_size"].as_str().unwrap_or("none"),
            diff_info["file_count"],
            diff_info["lines_added"],
            diff_info["lines_deleted"],
        ),
        format!(
            "- Tree digest: `{}`",
            diff_info["tree_digest"].as_str().unwrap_or("")
        ),
        format!("- Sensitive paths: `{}`", diff_info["sensitive_paths"]),
        format!(
            "- Mechanical flags: comments={}, workaround_smells={}, toy_shortcuts={}, reward_hacks={}",
            diff_info["added_comment_count"],
            diff_info["workaround_smell_count"],
            diff_info["toy_shortcut_count"],
            diff_info["reward_hack_count"],
        ),
    ];

    if !claims_text.trim().is_empty() {
        sections.push(format!("\n## Draft Claims Under Audit\n{}", claims_text.trim()));
        if !claim_warnings.is_empty() {
            sections.push(format!(
                "\nMechanical universal-claim triggers to verify strictly: {claim_warnings:?}"
            ));
        }
    }
    if !confession_text.trim().is_empty() {
        sections.push(format!(
            "\n## Part B1 — Builder Confession (Known Shortcuts & Risks)\n{}",
            confession_text.trim()
        ));
    }
    let (spec_section, spec_state) = load_spec_rubric_section(&safe_root, spec_rubric_slug);
    if !spec_section.is_empty() {
        sections.push(spec_section);
    }
    let (cq_section, cq_meta) = load_code_quality_section(&safe_root, base, explicit_files);
    if !cq_section.is_empty() {
        sections.push(cq_section);
    }

    let sensitive_set: HashSet<String> = diff_info["sensitive_paths"]
        .as_array()
        .map(|a| {
            a.iter()
                .filter_map(|x| x.as_str().map(String::from))
                .collect()
        })
        .unwrap_or_default();
    let mut flagged_set: HashSet<String> = HashSet::new();
    for bucket in ["workaround_smells", "toy_shortcuts", "added_comments"] {
        if let Some(arr) = diff_info[bucket].as_array() {
            for x in arr {
                if let Some(p) = x["path"].as_str() {
                    flagged_set.insert(p.to_string());
                }
            }
        }
    }
    for bucket in ["backend_perf_findings", "proof_escapes", "reward_hacks"] {
        if let Some(arr) = diff_info[bucket].as_array() {
            for x in arr {
                if let Some(p) = x["file"].as_str() {
                    flagged_set.insert(p.to_string());
                }
            }
        }
    }

    let mut ranked_files: Vec<String> = diff_info["files"]
        .as_array()
        .map(|a| {
            a.iter()
                .filter_map(|x| x.as_str().map(String::from))
                .collect()
        })
        .unwrap_or_default();
    ranked_files.sort_by(|a, b| {
        let key = |rel: &String| {
            let e = ext_of(rel);
            let is_code = (CODE_EXTS.contains(&e.as_str()) || PROOF_EXTS.contains(&e.as_str()))
                && !is_test_path(rel);
            let is_sens = sensitive_set.contains(rel);
            let is_flag = flagged_set.contains(rel);
            let line_cnt = count_file_lines(&safe_root.join(rel));
            (
                if is_sens { 0i32 } else { 1 },
                if is_flag { 0i32 } else { 1 },
                if is_code { 0i32 } else { 1 },
                std::cmp::Reverse(line_cnt),
                rel.clone(),
            )
        };
        key(a).cmp(&key(b))
    });

    let selected_files: Vec<String> = ranked_files.iter().take(25).cloned().collect();
    let omitted_files: Vec<String> = ranked_files.iter().skip(25).cloned().collect();
    if !omitted_files.is_empty() {
        let preview: Vec<String> = omitted_files.iter().take(30).cloned().collect();
        sections.push(format!(
            "- Additional changed files outside top-25 bundle ({} — read directly if relevant): `{preview:?}`",
            omitted_files.len()
        ));
    }

    let in_git = diff_info["in_git"].as_bool().unwrap_or(false);
    let eff_base = diff_info["base"].as_str();
    let head_sha = diff_info["head_sha"].as_str();

    for rel in &selected_files {
        let target = safe_root.join(rel);
        if !target.is_file() || is_symlink_or_junction(&target) {
            continue;
        }
        let Ok(txt) = fs::read_to_string(&target) else {
            continue;
        };
        let lines: Vec<&str> = txt.lines().collect();
        let max_whole = if PROOF_EXTS.contains(&ext_of(rel).as_str()) {
            900
        } else {
            450
        };
        if lines.len() <= max_whole {
            let numbered = lines
                .iter()
                .enumerate()
                .map(|(idx, line)| format!("{}: {line}", idx + 1))
                .collect::<Vec<_>>()
                .join("\n");
            sections.push(format!(
                "\n==================== FILE: {rel} ({} lines) ====================\n{numbered}",
                lines.len()
            ));
        } else {
            let patch_preview = if in_git {
                let p = collect_diff_patches(&safe_root, &[rel.clone()], eff_base, false, head_sha)
                    .join("\n");
                p.chars().take(18000).collect::<String>().trim().to_string()
            } else {
                String::new()
            };
            if !patch_preview.is_empty() {
                sections.push(format!(
                    "\n==================== FILE (HUNK WINDOW, {} total lines — read full ranges if needed): {rel} ====================\n{patch_preview}",
                    lines.len()
                ));
            } else {
                let head_part = lines
                    .iter()
                    .take(220)
                    .enumerate()
                    .map(|(idx, line)| format!("{}: {line}", idx + 1))
                    .collect::<Vec<_>>()
                    .join("\n");
                let tail_start = 221usize.max(lines.len().saturating_sub(119));
                let tail_part = lines
                    .iter()
                    .skip(tail_start - 1)
                    .enumerate()
                    .map(|(off, line)| format!("{}: {line}", tail_start + off))
                    .collect::<Vec<_>>()
                    .join("\n");
                let elided = tail_start.saturating_sub(221);
                sections.push(format!(
                    "\n==================== FILE (UNTRACKED WINDOW, {} total lines — read elided middle if needed): {rel} ====================\n{head_part}\n... [{elided} lines elided; read {rel}:221-{} on disk] ...\n{tail_part}",
                    lines.len(),
                    tail_start - 1
                ));
            }
        }
    }

    let bundle_path = out_dir.join("prosecutor-bundle.md");
    let prosecutor_prompt = format!(
        "Read ONLY `{}` first (read additional ranges in `{}` only for `[HUNK WINDOW]` files).\n\
         Run the 3-step Adaptive Hotspot Prosecutor + Independent Sieve in a SINGLE pass:\n\
         1. Adaptive Hotspot Map (5 lines): weight ~75% of probes on the highest-complexity code/regex/state/concurrency/security modules in the bundle and ~25% on Draft Claims & Docs vs literal code.\n\
         2. Exhaustive Divergent Hunt: push past surface checks to brainstorm 50+ concrete candidate bugs, Goodhart reward hacks (weakened thresholds/tests, skipped references, procedural box/cone stand-ins, unverified provenance), false positives, false negatives, edge cases, and overclaims (do NOT filter early).\n\
         3. Independent Prosecutor Sieve: keep ONLY 100% code-provable P0/P1/P2 Gaps, Reward Hacks, and text-vs-code Overclaims with exact `<file>:<line>`, concrete trigger input, and root-cause fix. Drop hypothetical '$90 trillion' filler.",
        bundle_path.display(),
        safe_root.display()
    );
    atomic_write_text_contained(&bundle_path, &(sections.join("\n") + "\n"), &safe_root)?;

    Ok(json!({
        "bundle_path": bundle_path.to_string_lossy().to_string(),
        "measured_size": diff_info["measured_size"],
        "file_count": diff_info["file_count"],
        "tree_digest": diff_info["tree_digest"],
        "claim_warnings": claim_warnings,
        "spec_rubric": spec_state,
        "code_quality": cq_meta,
        "prosecutor_prompt": prosecutor_prompt,
    }))
}

// ============================================================================
// Blind Verifier Bundle & Leak Scanner
// ============================================================================

fn map_homoglyph(ch: char) -> char {
    match ch {
        '\u{0430}' | '\u{03b1}' => 'a',
        '\u{0435}' => 'e',
        '\u{043e}' | '\u{03bf}' => 'o',
        '\u{0440}' | '\u{03c1}' => 'p',
        '\u{0441}' => 'c',
        '\u{0445}' => 'x',
        '\u{0443}' => 'y',
        '\u{0456}' => 'i',
        '\u{0455}' => 's',
        '\u{0458}' => 'j',
        '\u{0501}' => 'd',
        '\u{03bd}' => 'v',
        '\u{2019}' | '\u{2018}' => '\'',
        '\u{201c}' | '\u{201d}' => '"',
        other => other,
    }
}

fn is_ignorable_format_or_control(ch: char) -> bool {
    let cp = ch as u32;
    if ch == '\n' || ch == '\t' {
        return false;
    }
    // Control chars, zero-width/format chars, combining marks
    cp < 0x20
        || (0x7f..=0x9f).contains(&cp)
        || matches!(
            cp,
            0x00ad | 0x034f | 0x061c | 0x200b..=0x200f | 0x202a..=0x202e | 0x2060..=0x206f | 0xfeff
        )
        || (0x0300..=0x036f).contains(&cp)
}

fn normalize_line_breaks(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    let mut chars = text.chars().peekable();
    while let Some(c) = chars.next() {
        match c {
            '\r' => {
                if chars.peek() == Some(&'\n') {
                    chars.next();
                }
                out.push('\n');
            }
            '\u{000b}' | '\u{000c}' | '\u{0085}' | '\u{2028}' | '\u{2029}' => out.push('\n'),
            other => out.push(other),
        }
    }
    out
}

fn fold_text(text: &str) -> (String, Vec<usize>) {
    let mut folded = String::with_capacity(text.len());
    let mut origin = Vec::with_capacity(text.len());
    for (byte_idx, ch) in text.char_indices() {
        if is_ignorable_format_or_control(ch) {
            continue;
        }
        let mapped = map_homoglyph(ch);
        for lower in mapped.to_lowercase() {
            let mapped2 = map_homoglyph(lower);
            folded.push(mapped2);
            for _ in 0..mapped2.len_utf8() {
                origin.push(byte_idx);
            }
        }
    }
    (folded, origin)
}

fn collapse_text(text: &str) -> (String, Vec<usize>) {
    let (folded, origin) = fold_text(text);
    let mut out = String::with_capacity(folded.len());
    let mut positions = Vec::with_capacity(folded.len());
    let mut prev_space = false;
    for (bidx, ch) in folded.char_indices() {
        if ch.is_whitespace() {
            if prev_space {
                continue;
            }
            out.push(' ');
            positions.push(origin[bidx]);
            prev_space = true;
        } else {
            out.push(ch);
            for _ in 0..ch.len_utf8() {
                positions.push(origin[bidx]);
            }
            prev_space = false;
        }
    }
    (out, positions)
}

fn delete_spans(text: &str, origin: &[usize], spans: &[(usize, usize)]) -> String {
    let mut cuts: Vec<(usize, usize)> = spans
        .iter()
        .filter(|(s, e)| e > s && *s < origin.len())
        .map(|(s, e)| {
            let start = origin[*s];
            let end = if *e >= origin.len() {
                text.len()
            } else {
                let last = origin[*e - 1];
                let ch_len = text[last..].chars().next().map(|c| c.len_utf8()).unwrap_or(1);
                (last + ch_len).min(text.len())
            };
            (start, end)
        })
        .collect();
    if cuts.is_empty() {
        return text.to_string();
    }
    cuts.sort_unstable();
    let mut out = String::with_capacity(text.len());
    let mut cursor = 0usize;
    for (start, end) in cuts {
        if start > cursor && start <= text.len() {
            out.push_str(&text[cursor..start]);
        }
        cursor = cursor.max(end.min(text.len()));
    }
    if cursor < text.len() {
        out.push_str(&text[cursor..]);
    }
    out
}

fn find_fence_close(folded_lines: &[String], opener: usize, fence: &str) -> usize {
    let fence_ch = fence.chars().next().unwrap_or('`');
    for (idx, line) in folded_lines.iter().enumerate().skip(opener + 1) {
        if let Some(caps) = rx().fence.captures(line) {
            let f = &caps["fence"];
            if f.starts_with(fence_ch) && f.len() >= fence.len() && caps["info"].trim().is_empty() {
                return idx;
            }
        }
    }
    folded_lines.len()
}

fn drop_tagged_thinking(text: &str) -> String {
    let (folded, origin) = fold_text(text);
    let mut spans = Vec::new();
    let mut depth = 0usize;
    let mut start = 0usize;
    for caps in rx().thinking_tag.captures_iter(&folded) {
        let m = caps.get(0).expect("regex capture group");
        let closing = caps.name("close").is_some();
        let attrs = caps.name("attrs").map(|a| a.as_str()).unwrap_or("");
        if !closing && attrs.trim_end().ends_with('/') {
            continue;
        }
        if !closing {
            if depth == 0 {
                start = m.start();
            }
            depth += 1;
        } else if depth > 0 {
            depth -= 1;
            if depth == 0 {
                spans.push((start, m.end()));
            }
        } else {
            let cut_start = folded[..m.start()]
                .rfind("\n\n")
                .map(|p| p + 2)
                .unwrap_or(0);
            spans.push((cut_start, m.end()));
        }
    }
    if depth > 0 {
        spans.push((start, folded.len()));
    }
    delete_spans(text, &origin, &spans)
}

fn drop_thinking_fences(text: &str) -> String {
    let lines: Vec<&str> = text.split('\n').collect();
    let folded: Vec<String> = lines.iter().map(|l| fold_text(l).0).collect();
    let mut keep = vec![true; lines.len()];
    let mut idx = 0;
    while idx < lines.len() {
        if let Some(caps) = rx().fence.captures(&folded[idx]) {
            if rx().thinking_fence_info.is_match(&caps["info"]) {
                let close = find_fence_close(&folded, idx, &caps["fence"]);
                let end = (close + 1).min(lines.len());
                for k in keep.iter_mut().take(end).skip(idx) {
                    *k = false;
                }
                idx = close + 1;
                continue;
            }
        }
        idx += 1;
    }
    lines
        .into_iter()
        .zip(keep)
        .filter_map(|(l, k)| if k { Some(l) } else { None })
        .collect::<Vec<_>>()
        .join("\n")
}

fn match_json_object_end(text: &str, start: usize) -> Option<usize> {
    let mut depth = 0i32;
    let mut in_string = false;
    let mut escaped = false;
    for (rel_idx, ch) in text[start..].char_indices() {
        let abs = start + rel_idx;
        if in_string {
            if ch == '"' && !escaped {
                in_string = false;
            }
            escaped = ch == '\\' && !escaped;
            continue;
        }
        match ch {
            '"' => in_string = true,
            '{' => depth += 1,
            '}' => {
                if depth == 1 {
                    return Some(abs + 1);
                }
                depth -= 1;
                if depth < 0 {
                    return None;
                }
            }
            _ => {}
        }
    }
    None
}

fn enclosing_json_object(text: &str, position: usize) -> Option<(usize, usize)> {
    let mut window = position.saturating_sub(20000);
    while window > 0 && !text.is_char_boundary(window) {
        window -= 1;
    }
    let slice = &text[window..position.min(text.len())];
    let mut openers: Vec<usize> = slice
        .match_indices('{')
        .map(|(i, _)| window + i)
        .collect();
    if openers.len() > 400 {
        openers = openers[openers.len() - 400..].to_vec();
    }
    for opener in openers {
        if let Some(end) = match_json_object_end(text, opener) {
            if end > position {
                return Some((opener, end));
            }
        }
    }
    None
}

fn receipt_commands_from_obj(object_text: &str) -> Vec<String> {
    let Ok(payload) = serde_json::from_str::<Value>(object_text) else {
        return Vec::new();
    };
    let Some(ran) = payload.get("checks_ran").and_then(Value::as_array) else {
        return Vec::new();
    };
    ran.iter()
        .filter_map(|item| {
            item.as_str()
                .or_else(|| item.get("cmd").and_then(Value::as_str))
                .map(String::from)
        })
        .collect()
}

fn drop_receipt_objects(input: &str, commands: &mut Vec<String>) -> String {
    let mut text = input.to_string();
    loop {
        let (folded, origin) = fold_text(&text);
        let Some(m) = rx().receipt_key.find(&folded) else {
            return text;
        };
        let position = origin[m.start()];
        if let Some((start, end)) = enclosing_json_object(&text, position) {
            commands.extend(receipt_commands_from_obj(&text[start..end]));
            text = format!("{}{}", &text[..start], &text[end..]);
        } else {
            let line_start = text[..position].rfind('\n').map(|p| p + 1).unwrap_or(0);
            let line_end = text[position..].find('\n').map(|p| position + p);
            text = match line_end {
                Some(e) => format!("{}{}", &text[..line_start], &text[e + 1..]),
                None => text[..line_start].to_string(),
            };
        }
    }
}

fn section_end(folded: &[String], start: usize, level: usize) -> usize {
    let mut open_fence: Option<(char, usize)> = None;
    for (idx, line) in folded.iter().enumerate().skip(start) {
        if let Some((fch, flen)) = open_fence {
            if let Some(caps) = rx().fence.captures(line) {
                let f = &caps["fence"];
                if f.starts_with(fch) && f.len() >= flen && caps["info"].trim().is_empty() {
                    open_fence = None;
                }
            }
            continue;
        }
        if let Some(caps) = rx().fence.captures(line) {
            let f = &caps["fence"];
            open_fence = Some((f.chars().next().unwrap_or('`'), f.len()));
            continue;
        }
        if let Some(caps) = rx().heading.captures(line) {
            if caps["hashes"].len() <= level {
                return idx;
            }
        }
    }
    folded.len()
}

fn paragraph_end(folded: &[String], start: usize) -> usize {
    for (idx, line) in folded.iter().enumerate().skip(start) {
        if line.trim().is_empty() {
            return idx;
        }
    }
    folded.len()
}

fn drop_reasoning_sections(text: &str) -> String {
    let lines: Vec<&str> = text.split('\n').collect();
    let folded: Vec<String> = lines.iter().map(|l| fold_text(l).0).collect();
    let mut keep = vec![true; lines.len()];
    let mut idx = 0;
    while idx < lines.len() {
        let heading = rx().heading.captures(&folded[idx]);
        let label = rx().label_line.captures(&folded[idx]);
        let end = if let Some(ref h) = heading {
            if rx().label_heading.is_match(&h["rest"]) {
                section_end(&folded, idx + 1, h["hashes"].len())
            } else {
                idx += 1;
                continue;
            }
        } else if let Some(ref l) = label {
            let rest = l.name("rest").map(|m| m.as_str()).unwrap_or("");
            if !rest.trim_matches(|c: char| c.is_whitespace() || c == '*' || c == '_').is_empty() {
                paragraph_end(&folded, idx + 1)
            } else {
                section_end(&folded, idx + 1, 6)
            }
        } else {
            idx += 1;
            continue;
        };
        for k in keep.iter_mut().take(end).skip(idx) {
            *k = false;
        }
        idx = end;
    }
    lines
        .into_iter()
        .zip(keep)
        .filter_map(|(l, k)| if k { Some(l) } else { None })
        .collect::<Vec<_>>()
        .join("\n")
}

fn line_has_signal(folded_line: &str) -> bool {
    let collapsed = folded_line.split_whitespace().collect::<Vec<_>>().join(" ");
    let r = rx();
    r.receipt_key.is_match(&collapsed)
        || r.receipt_words.is_match(&collapsed)
        || r.standalone_signal.is_match(&collapsed)
        || r.phrase_signals.iter().any(|(_, p)| p.is_match(&collapsed))
}

fn strip_pipeline(text: &str) -> (String, Vec<String>) {
    let mut receipt_commands = Vec::new();
    let mut stripped = normalize_line_breaks(text);
    stripped = drop_tagged_thinking(&stripped);
    stripped = drop_thinking_fences(&stripped);
    stripped = drop_receipt_objects(&stripped, &mut receipt_commands);
    stripped = drop_reasoning_sections(&stripped);
    let kept = stripped
        .split('\n')
        .filter(|line| !line_has_signal(&fold_text(line).0))
        .collect::<Vec<_>>()
        .join("\n");
    (kept, receipt_commands)
}

pub fn strip_author_signals(text: &str) -> String {
    strip_pipeline(text).0
}

fn is_plain_command(cmd: &str) -> bool {
    !cmd.is_empty()
        && cmd
            .chars()
            .all(|ch| ch == '\t' || ((ch as u32) >= 32 && (ch as u32) != 127))
}

fn shell_block_commands(body: &[&str]) -> Vec<String> {
    let prompted: Vec<String> = body
        .iter()
        .filter_map(|l| rx().prompt_line.captures(l).map(|c| c["cmd"].to_string()))
        .collect();
    if !prompted.is_empty() {
        return prompted;
    }
    body.iter()
        .map(|l| l.trim())
        .filter(|l| {
            !l.is_empty() && !l.starts_with('#') && !l.starts_with("//") && !l.starts_with("REM ")
        })
        .map(String::from)
        .collect()
}

pub fn extract_check_commands(transcript: &str) -> Vec<String> {
    let (stripped, receipt_commands) = strip_pipeline(transcript);
    let lines: Vec<&str> = stripped.split('\n').collect();
    let folded: Vec<String> = lines.iter().map(|l| fold_text(l).0).collect();
    let mut shell_cmds = Vec::new();
    let mut idx = 0;
    while idx < lines.len() {
        if let Some(caps) = rx().fence.captures(&folded[idx]) {
            let close = find_fence_close(&folded, idx, &caps["fence"]);
            if rx().shell_info.is_match(caps["info"].trim()) {
                let end = close.min(lines.len());
                shell_cmds.extend(shell_block_commands(&lines[idx + 1..end]));
            }
            idx = close + 1;
            continue;
        }
        if let Some(p) = rx().prompt_line.captures(lines[idx]) {
            shell_cmds.push(p["cmd"].to_string());
        }
        idx += 1;
    }
    let mut seen = HashSet::new();
    let mut out = Vec::new();
    for raw in receipt_commands.into_iter().chain(shell_cmds) {
        let cmd = raw.trim().to_string();
        if !seen.contains(&cmd) && is_plain_command(&cmd) && !line_has_signal(&fold_text(&cmd).0) {
            seen.insert(cmd.clone());
            out.push(cmd);
        }
    }
    out
}

pub fn find_leaks(text: &str) -> Vec<Value> {
    let normalized = normalize_line_breaks(text);
    let (collapsed, positions) = collapse_text(&normalized);
    let mut leaks = Vec::new();
    let r = rx();

    let add_phrase = |kind: &str, m: regex::Match<'_>, leaks: &mut Vec<Value>| {
        let pos = positions.get(m.start()).copied().unwrap_or(0);
        let line = normalized[..pos.min(normalized.len())]
            .bytes()
            .filter(|&b| b == b'\n')
            .count()
            + 1;
        let mut s = m.start().saturating_sub(12);
        while s > 0 && !collapsed.is_char_boundary(s) {
            s -= 1;
        }
        let mut e = (m.end() + 12).min(collapsed.len());
        while e < collapsed.len() && !collapsed.is_char_boundary(e) {
            e += 1;
        }
        let excerpt: String = collapsed[s..e].trim().chars().take(100).collect();
        leaks.push(json!({"kind": kind, "line": line, "excerpt": excerpt}));
    };

    for m in r.receipt_key.find_iter(&collapsed) {
        add_phrase("worker-receipt", m, &mut leaks);
    }
    for m in r.receipt_words.find_iter(&collapsed) {
        add_phrase("worker-receipt", m, &mut leaks);
    }
    for m in r.thinking_tag.find_iter(&collapsed) {
        add_phrase("reasoning-marker", m, &mut leaks);
    }
    for (kind, pat) in &r.phrase_signals {
        for m in pat.find_iter(&collapsed) {
            add_phrase(kind, m, &mut leaks);
        }
    }
    for (idx, folded_line) in fold_text(&normalized).0.split('\n').enumerate() {
        let line_no = idx + 1;
        let line_text = folded_line.split_whitespace().collect::<Vec<_>>().join(" ");
        let fence_hit = r
            .fence
            .captures(folded_line)
            .map(|c| r.thinking_fence_info.is_match(&c["info"]))
            .unwrap_or(false);
        let heading_hit = r
            .heading
            .captures(folded_line)
            .map(|c| r.label_heading.is_match(&c["rest"]))
            .unwrap_or(false);
        if fence_hit || r.label_line.is_match(folded_line) || heading_hit {
            leaks.push(json!({
                "kind": "reasoning-marker",
                "line": line_no,
                "excerpt": line_text.chars().take(100).collect::<String>(),
            }));
        }
        if r.standalone_signal.is_match(&line_text) {
            leaks.push(json!({
                "kind": "pass-claim",
                "line": line_no,
                "excerpt": line_text.chars().take(100).collect::<String>(),
            }));
        }
    }
    leaks
}

pub fn assert_no_leaks(parts: &[(&str, &str)]) -> Result<(), String> {
    let mut problems = Vec::new();
    for (name, text) in parts {
        for leak in find_leaks(text) {
            problems.push(format!(
                "  - {name} line {} [{}]: {:?}",
                leak["line"],
                leak["kind"].as_str().unwrap_or(""),
                leak["excerpt"].as_str().unwrap_or("")
            ));
        }
    }
    if !problems.is_empty() {
        return Err(format!(
            "blind bundle refused: author signals leaked into the bundle (reword the spec or commands, or drop the offending input):\n{}",
            problems.join("\n")
        ));
    }
    Ok(())
}

fn resolve_commit(root: &Path, git_ref: &str, label: &str) -> Result<String, String> {
    if git_ref.is_empty() || git_ref.starts_with('-') {
        return Err(format!("invalid {label} ref {git_ref:?}"));
    }
    let spec = format!("{git_ref}^{{commit}}");
    let res = run_git(root, &["rev-parse", "--verify", "--quiet", &spec]);
    let sha = res.stdout.trim().to_string();
    if res.code != 0 || sha.is_empty() {
        return Err(format!("cannot resolve {label} ref {git_ref:?} to a commit"));
    }
    Ok(sha)
}

fn git_diff_bytes(root: &Path, base_sha: &str, head_sha: &str) -> Result<Vec<u8>, String> {
    let res = run_git(
        root,
        &[
            "diff",
            "--no-color",
            "--no-ext-diff",
            "--no-textconv",
            base_sha,
            head_sha,
            "--",
        ],
    );
    if res.code != 0 {
        return Err(format!(
            "git diff {base_sha}..{head_sha} failed: {}",
            res.stderr.trim()
        ));
    }
    Ok(res.stdout.into_bytes())
}

pub fn build_blind_bundle(
    root: &Path,
    spec_bytes: &[u8],
    check_commands: &[String],
    transcript: &str,
    slug: &str,
    base: Option<&str>,
    head: &str,
) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    if !is_valid_slug(slug) {
        return Err(format!("invalid slug {slug:?}: use lowercase kebab-case"));
    }
    if !is_git_root_or_worktree(&safe_root) {
        return Err("blind bundle needs a git repository: the diff is BASE..HEAD".to_string());
    }
    if let Some(b) = base {
        validate_git_ref(b, "--base")?;
    }
    validate_git_ref(head, "--head")?;
    let base_ref = base
        .map(String::from)
        .or_else(|| auto_merge_base(&safe_root))
        .ok_or_else(|| "blind bundle needs --base <ref>: no merge base could be inferred".to_string())?;
    let base_sha = resolve_commit(&safe_root, &base_ref, "base")?;
    let head_sha = resolve_commit(&safe_root, head, "head")?;
    let diff_bytes = git_diff_bytes(&safe_root, &base_sha, &head_sha)?;
    if diff_bytes.iter().all(|b| b.is_ascii_whitespace()) {
        return Err(format!(
            "blind bundle refused: BASE {} and HEAD {} have an empty diff",
            &base_sha[..12.min(base_sha.len())],
            &head_sha[..12.min(head_sha.len())]
        ));
    }
    let spec_text = std::str::from_utf8(spec_bytes)
        .map_err(|e| format!("blind bundle refused: the spec is not valid UTF-8 ({e})"))?;
    if spec_text.trim().is_empty() {
        return Err("blind bundle refused: the frozen spec is empty".to_string());
    }

    let mut commands = Vec::new();
    for raw in check_commands
        .iter()
        .cloned()
        .chain(extract_check_commands(transcript))
    {
        let cmd = raw.trim().to_string();
        if !is_plain_command(&cmd) {
            return Err(format!(
                "blind bundle refused: command must be one printable line: {cmd:?}"
            ));
        }
        if !commands.contains(&cmd) {
            commands.push(cmd);
        }
    }
    if commands.is_empty() {
        return Err("blind bundle refused: no repro/check commands; pass --check-cmd so the verifier can run them cold".to_string());
    }

    let longest_run = commands
        .iter()
        .flat_map(|c| rx().backtick_run.find_iter(c))
        .map(|m| m.as_str().len())
        .max()
        .unwrap_or(0);
    let command_fence = "`".repeat(3.max(longest_run + 1));
    let spec_hash = sha256_hex(spec_bytes);
    let diff_hash = sha256_hex(&diff_bytes);
    let preamble = format!(
        "# Blind Verification Bundle\n\
         Input for a verifier or judge. It holds the frozen spec, the diff and the commands to run cold; no author material is included.\n\
         - BASE: {base_sha}\n\
         - HEAD: {head_sha}\n\
         - Spec: {} bytes, sha256 {spec_hash}\n\
         - Diff: {} bytes, sha256 {diff_hash}\n\
         \n## Verifier protocol\n\
         Run every command below yourself, from the repository root at HEAD, and report the exit code you observe for each. \
         Judge the diff against the spec from your own runs only.\n",
        spec_bytes.len(),
        diff_bytes.len()
    );
    let joined_cmds = commands.join("\n");
    let command_block = format!("\n## Commands to run cold\n{command_fence}sh\n{joined_cmds}\n{command_fence}\n");
    assert_no_leaks(&[
        ("frame", &preamble),
        ("spec", spec_text),
        ("commands", &joined_cmds),
    ])?;

    let mut bundle = Vec::new();
    bundle.extend_from_slice(preamble.as_bytes());
    bundle.extend_from_slice(
        format!(
            "\n## Frozen spec\n-----BEGIN SPEC bytes={} sha256={spec_hash}-----\n",
            spec_bytes.len()
        )
        .as_bytes(),
    );
    bundle.extend_from_slice(spec_bytes);
    if !spec_bytes.ends_with(b"\n") {
        bundle.push(b'\n');
    }
    bundle.extend_from_slice(format!("-----END SPEC sha256={spec_hash}-----\n").as_bytes());
    bundle.extend_from_slice(command_block.as_bytes());
    bundle.extend_from_slice(
        format!(
            "\n## Diff BASE..HEAD\n-----BEGIN DIFF bytes={} sha256={diff_hash}-----\n",
            diff_bytes.len()
        )
        .as_bytes(),
    );
    bundle.extend_from_slice(&diff_bytes);
    if !diff_bytes.ends_with(b"\n") {
        bundle.push(b'\n');
    }
    bundle.extend_from_slice(format!("-----END DIFF sha256={diff_hash}-----\n").as_bytes());

    ensure_scratch_gitignore(&safe_root)?;
    let out_dir = ensure_contained(
        &safe_root.join(".scratch").join("self-grill").join(slug),
        &safe_root,
    )?;
    fs::create_dir_all(&out_dir).map_err(|e| e.to_string())?;
    let bundle_path = out_dir.join("blind-bundle.md");
    atomic_write_bytes_contained(&bundle_path, &bundle, &safe_root)?;
    let verifier_prompt = format!(
        "Read ONLY `{}` first. Run every command it lists yourself from the repository root at HEAD {}, \
         and report your own exit code for each. Prove each spec criterion from your own runs and the diff, then try once to break it. \
         Reply `VERDICT: DONE` or `VERDICT: NOT DONE` with the command that shows each criterion.",
        bundle_path.display(),
        &head_sha[..12.min(head_sha.len())]
    );
    Ok(json!({
        "mode": "blind",
        "bundle_path": bundle_path.to_string_lossy().to_string(),
        "base": base_sha,
        "head": head_sha,
        "spec_sha256": spec_hash,
        "diff_sha256": diff_hash,
        "commands": commands,
        "verifier_prompt": verifier_prompt,
    }))
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(cmd) = args.first().map(String::as_str) else {
        eprintln!("usage: self-grill <check-diff|init|answer|sieve|verdict|bundle> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match cmd {
        "-h" | "--help" | "help" => {
            println!("self-grill <check-diff|init|answer|sieve|verdict|bundle>");
            ExitCode::SUCCESS
        }
        "check-diff" => cli_check_diff(rest),
        "init" => cli_init(rest),
        "answer" => cli_answer(rest),
        "sieve" => cli_sieve(rest),
        "verdict" => cli_verdict(rest),
        "bundle" => cli_bundle(rest),
        other => {
            eprintln!("self-grill: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

fn cli_check_diff(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut base: Option<String> = None;
    let mut staged = false;
    let mut files: Vec<String> = Vec::new();
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--base" => match next_val(args, &mut i, "--base")
                .and_then(|v| validate_git_ref(v, "--base").map(|()| v))
            {
                Ok(v) => base = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--staged" => staged = true,
            "--files" => {
                while i + 1 < args.len() && !args[i + 1].starts_with("--") {
                    i += 1;
                    files.push(args[i].clone());
                }
            }
            "--json" => as_json = true,
            other => {
                eprintln!("check-diff: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(root) = root else {
        eprintln!("check-diff requires --root");
        return ExitCode::from(2);
    };
    let explicit = if files.is_empty() {
        None
    } else {
        Some(files.as_slice())
    };
    match inspect_diff(&root, base.as_deref(), staged, explicit) {
        Ok(report) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&report).unwrap_or_default());
            } else {
                println!(
                    "size={} files={} lines=+{}/-{} sensitive={} cross_family={}",
                    report["measured_size"].as_str().unwrap_or("none"),
                    report["file_count"],
                    report["lines_added"],
                    report["lines_deleted"],
                    report["sensitive_paths"].as_array().map(|a| a.len()).unwrap_or(0),
                    report["recommend_cross_family_skeptic"]
                );
                if let Some(qs) = report["questions"].as_array() {
                    for q in qs {
                        println!(
                            "- [{}] {}: {}",
                            q["severity"].as_str().unwrap_or(""),
                            q["id"].as_str().unwrap_or(""),
                            q["prompt"].as_str().unwrap_or("")
                        );
                    }
                }
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("check-diff: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_init(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut phase = "checks".to_string();
    let mut prompt = String::new();
    let mut base: Option<String> = None;
    let mut staged = false;
    let mut files: Vec<String> = Vec::new();
    let mut force = false;
    let mut refresh = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            flag @ ("--root" | "--slug" | "--phase" | "--prompt") => {
                match next_val(args, &mut i, flag) {
                    Ok(v) if flag == "--root" => root = Some(PathBuf::from(v)),
                    Ok(v) if flag == "--slug" => slug = Some(v.to_string()),
                    Ok(v) if flag == "--phase" => phase = v.to_string(),
                    Ok(v) => prompt = v.to_string(),
                    Err(e) => {
                        eprintln!("{e}");
                        return ExitCode::from(2);
                    }
                }
            }
            "--base" => match next_val(args, &mut i, "--base")
                .and_then(|v| validate_git_ref(v, "--base").map(|()| v))
            {
                Ok(v) => base = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--staged" => staged = true,
            "--files" => {
                while i + 1 < args.len() && !args[i + 1].starts_with("--") {
                    i += 1;
                    files.push(args[i].clone());
                }
            }
            "--force" => force = true,
            "--refresh" => refresh = true,
            "--json" => as_json = true,
            other => {
                eprintln!("init: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(root), Some(slug)) = (root, slug) else {
        eprintln!("init requires --root and --slug");
        return ExitCode::from(2);
    };
    let explicit = if files.is_empty() {
        None
    } else {
        Some(files.as_slice())
    };
    match init_session(
        &root,
        &slug,
        &phase,
        base.as_deref(),
        staged,
        explicit,
        force,
        refresh,
        &prompt,
    ) {
        Ok(out) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
            } else {
                println!(
                    "initialized {} ({} questions, size={})",
                    out["dir"].as_str().unwrap_or(""),
                    out["questions"].as_array().map(|a| a.len()).unwrap_or(0),
                    out["measured_size"].as_str().unwrap_or("none")
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("init: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_answer(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut qid: Option<String> = None;
    let mut status: Option<String> = None;
    let mut answer: Option<String> = None;
    let mut receipt = String::new();
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" => match next_val(args, &mut i, "--dir") {
                Ok(v) => dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--id" => match next_val(args, &mut i, "--id") {
                Ok(v) => qid = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--status" => match next_val(args, &mut i, "--status") {
                Ok(v) => status = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--answer" => match next_val(args, &mut i, "--answer") {
                Ok(v) => answer = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--receipt" => match next_val(args, &mut i, "--receipt") {
                Ok(v) => receipt = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("answer: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(dir), Some(qid), Some(status), Some(answer)) = (dir, qid, status, answer) else {
        eprintln!("answer requires --dir, --id, --status, --answer");
        return ExitCode::from(2);
    };
    match answer_question(&dir, &qid, &status, &answer, &receipt) {
        Ok(matched) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&matched).unwrap_or_default());
            } else {
                println!(
                    "recorded {} -> {}",
                    matched["id"].as_str().unwrap_or(""),
                    matched["status"].as_str().unwrap_or("")
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("answer: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_sieve(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut input_file: Option<PathBuf> = None;
    let mut use_stdin = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--file" => match next_val(args, &mut i, "--file") {
                Ok(v) => input_file = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--stdin" => use_stdin = true,
            "--json" => as_json = true,
            other => {
                eprintln!("sieve: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(root) = root else {
        eprintln!("sieve requires --root");
        return ExitCode::from(2);
    };
    let raw = if use_stdin {
        match read_stdin_to_string() {
            Ok(s) => s,
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(2);
            }
        }
    } else if let Some(p) = input_file {
        match fs::read_to_string(&p) {
            Ok(s) => s,
            Err(e) => {
                eprintln!("sieve: failed to read {}: {e}", p.display());
                return ExitCode::from(2);
            }
        }
    } else {
        "[]".to_string()
    };
    let candidates: Vec<Value> = match serde_json::from_str::<Value>(&raw) {
        Ok(Value::Array(arr)) => arr,
        Ok(Value::Object(map)) => map
            .get("candidates")
            .and_then(Value::as_array)
            .cloned()
            .unwrap_or_default(),
        _ => {
            eprintln!("sieve: expected JSON array or {{\"candidates\": [...]}}");
            return ExitCode::from(2);
        }
    };
    match sieve_candidates(&root, &candidates) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            } else {
                println!(
                    "sieve: kept={}/{} dropped={}",
                    res["kept_count"], res["input_count"], res["dropped_count"]
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("sieve: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_verdict(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut strict = false;
    let mut allow_stale = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" => match next_val(args, &mut i, "--dir") {
                Ok(v) => dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--strict" => strict = true,
            "--allow-stale" => allow_stale = true,
            "--json" => as_json = true,
            other => {
                eprintln!("verdict: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(dir) = dir else {
        eprintln!("verdict requires --dir");
        return ExitCode::from(2);
    };
    let (root, _, data) = match load_state(&dir) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("verdict: {e}");
            return ExitCode::from(2);
        }
    };
    match evaluate_verdict(&data, Some(&root), allow_stale) {
        Ok(summary) => {
            if summary["verdict"].as_str() == Some("PASS") {
                if let Ok(latest_path) = ensure_contained(
                    &root.join(".scratch").join("self-grill").join("latest-pass.json"),
                    &root,
                ) {
                    let latest = json!({
                        "status": "PASS",
                        "slug": summary["slug"],
                        "head_sha": summary["head_sha"],
                        "tree_digest": summary["live_tree_digest"],
                    });
                    let _ = atomic_write_text_contained(
                        &latest_path,
                        &(serde_json::to_string_pretty(&latest).unwrap_or_default() + "\n"),
                        &root,
                    );
                }
            }
            if as_json {
                println!("{}", serde_json::to_string_pretty(&summary).unwrap_or_default());
            } else {
                println!(
                    "self-grill: {} (phase={}, open_critical={}, failed={}, blocked={}, stale_tree={})",
                    summary["verdict"].as_str().unwrap_or(""),
                    summary["phase"].as_str().unwrap_or(""),
                    summary["open_critical"].as_array().map(|a| a.len()).unwrap_or(0),
                    summary["failed"].as_array().map(|a| a.len()).unwrap_or(0),
                    summary["blocked"].as_array().map(|a| a.len()).unwrap_or(0),
                    summary["stale_tree"]
                );
            }
            if strict && summary["verdict"].as_str() != Some("PASS") {
                ExitCode::from(2)
            } else {
                ExitCode::SUCCESS
            }
        }
        Err(e) => {
            eprintln!("verdict: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_bundle(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut role = "prosecutor".to_string();
    let mut mode: Option<String> = None;
    let mut base: Option<String> = None;
    let mut head = "HEAD".to_string();
    let mut files: Vec<String> = Vec::new();
    let mut spec_file: Option<PathBuf> = None;
    let mut check_cmds: Vec<String> = Vec::new();
    let mut claims_stdin = false;
    let mut claims_file: Option<PathBuf> = None;
    let mut confession = String::new();
    let mut spec_rubric: Option<String> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--slug" => match next_val(args, &mut i, "--slug") {
                Ok(v) => slug = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--role" => match next_val(args, &mut i, "--role") {
                Ok(v) => role = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--mode" => match next_val(args, &mut i, "--mode") {
                Ok(v) => mode = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--base" => match next_val(args, &mut i, "--base")
                .and_then(|v| validate_git_ref(v, "--base").map(|()| v))
            {
                Ok(v) => base = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--head" => match next_val(args, &mut i, "--head") {
                Ok(v) => head = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--files" => {
                while i + 1 < args.len() && !args[i + 1].starts_with("--") {
                    i += 1;
                    files.push(args[i].clone());
                }
            }
            "--spec-file" => match next_val(args, &mut i, "--spec-file") {
                Ok(v) => spec_file = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--check-cmd" => match next_val(args, &mut i, "--check-cmd") {
                Ok(v) => check_cmds.push(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--claims-stdin" => claims_stdin = true,
            "--claims-file" => match next_val(args, &mut i, "--claims-file") {
                Ok(v) => claims_file = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--confession" => match next_val(args, &mut i, "--confession") {
                Ok(v) => confession = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--spec-rubric" => match next_val(args, &mut i, "--spec-rubric") {
                Ok(v) => spec_rubric = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("bundle: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(root) = root else {
        eprintln!("bundle requires --root");
        return ExitCode::from(2);
    };
    let claims = if claims_stdin {
        match read_stdin_to_string() {
            Ok(s) => s,
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(2);
            }
        }
    } else if let Some(ref cf) = claims_file {
        match fs::read_to_string(cf) {
            Ok(s) => s,
            Err(e) => {
                eprintln!("bundle: failed to read claims file: {e}");
                return ExitCode::from(2);
            }
        }
    } else {
        String::new()
    };
    let effective_mode = mode.unwrap_or_else(|| {
        if matches!(role.as_str(), "verifier" | "judge") {
            "blind".to_string()
        } else {
            "full".to_string()
        }
    });
    let res = if effective_mode == "blind" {
        let Some(ref sf) = spec_file else {
            eprintln!("blind bundle needs --spec-file <frozen spec/acceptance bar>");
            return ExitCode::from(2);
        };
        if !confession.is_empty() || !files.is_empty() {
            eprintln!("blind bundle refuses --confession and --files: it holds only the spec, the BASE..HEAD diff and the commands");
            return ExitCode::from(2);
        }
        let spec_bytes = match fs::read(sf) {
            Ok(b) => b,
            Err(e) => {
                eprintln!("bundle: failed to read spec file: {e}");
                return ExitCode::from(2);
            }
        };
        build_blind_bundle(
            &root,
            &spec_bytes,
            &check_cmds,
            &claims,
            slug.as_deref().unwrap_or("blind"),
            base.as_deref(),
            &head,
        )
    } else {
        let explicit = if files.is_empty() {
            None
        } else {
            Some(files.as_slice())
        };
        build_prosecutor_bundle(
            &root,
            slug.as_deref().unwrap_or("prosecutor"),
            &claims,
            &confession,
            base.as_deref(),
            explicit,
            spec_rubric.as_deref(),
        )
    };
    match res {
        Ok(out) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
            } else {
                println!("{}", out["bundle_path"].as_str().unwrap_or(""));
                let prompt = out["verifier_prompt"]
                    .as_str()
                    .or_else(|| out["prosecutor_prompt"].as_str())
                    .unwrap_or("");
                println!("{prompt}");
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("bundle: {e}");
            ExitCode::from(2)
        }
    }
}
