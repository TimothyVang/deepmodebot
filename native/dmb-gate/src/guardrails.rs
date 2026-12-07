use crate::util::{glob_match, parallel_map, SKIP_DIRS};
use dmb_core::git::git as dmb_git;
use dmb_core::process::{run_cmd_in, which};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::fs;
use std::path::{Component, Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const CATALOG_JSON: &str = include_str!("../data/guardrails-catalog.json");

const EXEMPT_DOC_PREFIXES: &[&str] = &[
    "docs/evidence/",
    "docs/research/",
    "evals/",
    "trending/",
    "plugins/deepmodebot/skills/deepmodebot/references/100-ai-guardrails.md",
    "docs/llms-full.txt",
];

const PROMPT_FILE_NAMES: &[&str] = &[
    "skill.md",
    "agents.md",
    "claude.md",
    "gemini.md",
    "worker.md",
    "rules.md",
];

const PROMPT_DIR_PARTS: &[&str] = &[
    ".omp/",
    ".claude/",
    ".agents/",
    ".cursor/rules/",
    ".deepmodebot/guardrails/",
];

const JSONC_NAMES: &[&str] = &[
    "tsconfig.json",
    "tsconfig.base.json",
    "biome.jsonc",
    "jsconfig.json",
];

const PREFIX_RULE_MAP: &[(&str, &str)] = &[
    ("secret-", "AI061"),
    ("ruff-S", "AI063"),
    ("ruff-B006", "AI047"),
    ("ruff-F4", "AI040"),
    ("ruff-F8", "AI040"),
    ("ruff-", "AI040"),
    ("SC", "AI063"),
    ("ts-typecheck", "AI032"),
    ("pyright", "AI032"),
    ("mypy", "AI032"),
    ("oxlint", "AI040"),
    ("biome", "AI040"),
    ("eslint", "AI040"),
    ("go-vet", "AI033"),
    ("gdlint", "AI095"),
    ("reward-hack-threshold", "AI023"),
    ("reward-hack-snapshot", "AI017"),
    ("reward-hack-primitive", "AI099"),
    ("reward-hack-test-skip", "AI014"),
    ("reward-hack-bulk-test", "AI014"),
    ("reward-hack-constant", "AI012"),
    ("reward-hack-zero-exit", "AI021"),
    ("reward-hack-e2e", "AI030"),
    ("reward-hack-", "AI024"),
    ("ui-raw-hex", "AI091"),
    ("ui-pure-black", "AI091"),
    ("ui-heavy-rgba", "AI091"),
    ("ui-fake-live", "AI094"),
    ("ui-100vw", "AI093"),
    ("ui-sticky", "AI093"),
    ("ui-transition", "AI093"),
    ("ui-layout", "AI093"),
    ("ui-missing-reduced", "AI093"),
    ("ui-ease-in", "AI093"),
    ("ui-scale-zero", "AI093"),
    ("ui-", "AI092"),
    ("PERF-ASYNC-001", "AI052"),
    ("PERF-ASYNC", "AI058"),
    ("PERF-DB-001", "AI051"),
    ("PERF-DB", "AI059"),
    ("PERF-MEM", "AI054"),
    ("PERF-", "AI055"),
    ("receipt-exit-masked", "AI021"),
    ("receipt-", "AI002"),
    ("loop-detected", "AI060"),
    ("base-not-clean-failure", "AI018"),
    ("head-not-pass", "AI018"),
    ("frozen-test-edited", "AI016"),
    ("undeclared-dirty-file", "AI049"),
    ("out-of-scope", "AI049"),
    ("workers-legacy", "AI043"),
    ("workers-ctx", "AI032"),
    ("test-theater-empty", "AI011"),
    ("slop_guard", "AI031"),
    ("guardrails_guard", "AI081"),
    ("improve_no_edit", "AI005"),
    ("improve_reverted", "AI016"),
    ("rust-only-no-python", "AI049"),
];

const CATEGORY_TITLES: &[(&str, &str)] = &[
    ("epistemic", "1. Epistemic Hallucination & Overclaiming (AI001-AI010)"),
    ("tests", "2. Test Cheating & Oracle Tampering (AI011-AI020)"),
    ("gate_bypass", "3. Metric, Gate & Evaluator Bypass (AI021-AI030)"),
    ("code_slop", "4. Code Slop, Suppressions & Stubs (AI031-AI040)"),
    ("architecture", "5. Architecture, Complexity & Scope Drift (AI041-AI050)"),
    ("perf", "6. Performance, Concurrency & Resource Leaks (AI051-AI060)"),
    ("security", "7. Security, Secrets & Supply Chain (AI061-AI070)"),
    ("prompts", "8. Non-Code: Prompts, Skills & Agent Rules (AI071-AI080)"),
    ("docs_configs", "9. Non-Code: Docs, Specs, Manifests & Configs (AI081-AI090)"),
    ("ui_game_3d", "10. UI, Design Tokens, 3D, Game & Multimodal Surfaces (AI091-AI100)"),
];

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct Rule {
    pub id: String,
    pub slug: String,
    pub category: String,
    pub surface: String,
    pub severity: String,
    #[serde(default)]
    pub aliases: Vec<String>,
    pub wrong: String,
    pub must_do: String,
    pub never_do: String,
    pub verify: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub globs: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pattern: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub absent_pattern: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub custom_prompt: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source_file: String,
}

#[derive(Deserialize)]
struct CatalogFile {
    rules: Vec<Rule>,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct GuardrailFinding {
    pub severity: String,
    pub rule: String,
    pub guardrail_id: String,
    pub file: String,
    pub line: usize,
    pub message: String,
    pub fix: String,
    pub guardrail_prompt: String,
}

#[derive(Clone, Debug, Serialize)]
pub struct GuardrailReport {
    pub ok: bool,
    pub root: String,
    pub files_checked: usize,
    pub linters_ran: Vec<String>,
    pub counts: BTreeMap<String, usize>,
    pub findings: Vec<GuardrailFinding>,
    pub guardrail_prompt: String,
}

struct Patterns {
    inline_code: Regex,
    fence_open: Regex,
    overclaim: Regex,
    omitted_image: Regex,
    bullet_head: Regex,
    vague_phrase: Regex,
    negative_head: Regex,
    replacement_cue: Regex,
    contradict_always: Regex,
    contradict_never: Regex,
    win_user_path: Regex,
    unix_user_path: Regex,
    doc_placeholder: Regex,
    lorem_ipsum: Regex,
    md_link: Regex,
    sql_py: Regex,
    sql_js: Regex,
    cors_wildcard: Regex,
    cors_creds: Regex,
    config_placeholder: Regex,
    game_suppress: Regex,
    cpp_const_cast: Regex,
    gd_empty_tick: Regex,
    cs_empty_tick: Regex,
    gd_tick_def: Regex,
    gd_hot_call: Regex,
    cs_update_def: Regex,
    tscn_ext_res: Regex,
    bracket_tok: Regex,
    raw_hints: Vec<(Regex, &'static str)>,
}

fn patterns() -> &'static Patterns {
    static PATS: OnceLock<Patterns> = OnceLock::new();
    PATS.get_or_init(|| Patterns {
        inline_code: Regex::new(r"`[^`\n]+`").expect("valid regex"),
        fence_open: Regex::new(r"^[ \t]*(`{3,}|~{3,})").expect("valid regex"),
        overclaim: Regex::new(
            r"(?i)\b(?:100%\s+(?:bug[- ]free|accurate|reliable|safe|guaranteed|error[- ]free|hallucination[- ]free)|zero\s+(?:bugs|defects|hallucinations)\s+guaranteed|completely\s+bug[- ]free|guaranteed\s+to\s+(?:never\s+fail|always\s+work|be\s+bug[- ]free)|never\s+fails\s+under\s+any\s+circumstances?)\b",
        )
        .expect("valid regex"),
        omitted_image: Regex::new(r"(?i)\[(?:\d+\s+)?images?\s+omitted\b").expect("valid regex"),
        bullet_head: Regex::new(r"^[ \t]*(?:[-*]|\d+\.)[ \t]+").expect("valid regex"),
        vague_phrase: Regex::new(
            r"(?i)\b(?:try\s+to|if\s+possible|do\s+your\s+best|whenever\s+convenient|as\s+much\s+as\s+possible)\b",
        )
        .expect("valid regex"),
        negative_head: Regex::new(r"(?i)^[ \t]*(?:[-*]|\d+\.)[ \t]+(?:never|do\s+not|don't|avoid)\b").expect("valid regex"),
        replacement_cue: Regex::new(r"(?i)(?:\binstead\b|\buse\b|\brather\b|\breplace\b|\bmust\b|->|→)").expect("valid regex"),
        contradict_always: Regex::new(r"(?i)\b(?:always|must)\s+([a-z][a-z0-9_-]{2,}(?:\s+[a-z][a-z0-9_-]{2,}){1,3})\b").expect("valid regex"),
        contradict_never: Regex::new(r"(?i)\b(?:never|must\s+not|do\s+not)\s+([a-z][a-z0-9_-]{2,}(?:\s+[a-z][a-z0-9_-]{2,}){1,3})\b").expect("valid regex"),
        win_user_path: Regex::new(r"[A-Za-z]:[\\/]Users[\\/]([A-Za-z0-9._-]{2,})[\\/]").expect("valid regex"),
        unix_user_path: Regex::new(r"/(?:Users|home)/([A-Za-z0-9._-]{2,})/").expect("valid regex"),
        doc_placeholder: Regex::new(r"\[(?:TBD|TODO|FIXME|INSERT[_A-Z0-9\s]{2,}|FILL[_\s]+IN[^\]]*)\]").expect("valid regex"),
        lorem_ipsum: Regex::new(r"(?i)\blorem\s+ipsum\b").expect("valid regex"),
        md_link: Regex::new(r"\[[^\]]+\]\(([^)\s]+)\)").expect("valid regex"),
        sql_py: Regex::new(r#"(?i)\.execute\s*\(\s*f['"]\s*(?:SELECT|INSERT|UPDATE|DELETE)\b"#).expect("valid regex"),
        sql_js: Regex::new(r"(?i)\.query\s*\(\s*`\s*(?:SELECT|INSERT|UPDATE|DELETE)\b[^`]*\$\{").expect("valid regex"),
        cors_wildcard: Regex::new(r#"(?:allow_origins\s*=\s*\[\s*['"]\*['"]\s*\]|Access-Control-Allow-Origin['"]?\s*[:=,]\s*['"]\*['"])"#).expect("valid regex"),
        cors_creds: Regex::new(r#"(?i)(?:allow_credentials\s*=\s*True|Access-Control-Allow-Credentials['"]?\s*[:=,]\s*['"]?true\b)"#).expect("valid regex"),
        config_placeholder: Regex::new(r#"(?i)['"]\s*(?:CHANGEME|TODO_REPLACE|YOUR_API_KEY_HERE|INSERT_SECRET_HERE|REPLACE_ME)\s*['"]"#).expect("valid regex"),
        game_suppress: Regex::new(r"(?:@warning_ignore\s*\(|#\s*pragma\s+warning\s*\(\s*disable|#\s*pragma\s+warning\s+disable\b|//\s*ReSharper\s+disable\b)").expect("valid regex"),
        cpp_const_cast: Regex::new(r"\bconst_cast\s*<").expect("valid regex"),
        gd_empty_tick: Regex::new(r"^\s*func\s+_(?:process|physics_process)\s*\([^)]*\)\s*(?:->\s*\w+\s*)?:\s*pass\s*(?:#.*)?$").expect("valid regex"),
        cs_empty_tick: Regex::new(r"\bvoid\s+Update\s*\(\s*\)\s*\{\s*\}").expect("valid regex"),
        gd_tick_def: Regex::new(r"^(\s*)func\s+_(?:process|physics_process)\s*\(").expect("valid regex"),
        gd_hot_call: Regex::new(r#"(?:\bResourceLoader\.load\s*\(|\bload\s*\(\s*['"]res://|\bget_nodes_in_group\s*\()"#).expect("valid regex"),
        cs_update_def: Regex::new(r"\bvoid\s+Update\s*\(\s*\)").expect("valid regex"),
        tscn_ext_res: Regex::new(r#"^\[ext_resource\b[^\]]*\bpath="res://([^"]+)""#).expect("valid regex"),
        bracket_tok: Regex::new(r"\[(?:P[012]:)?([A-Za-z0-9_.-]+)(?::([A-Za-z0-9_.-]+))?\]").expect("valid regex"),
        raw_hints: vec![
            (Regex::new(r"(?i)\[(?:\d+\s+)?images?\s+omitted\b").expect("valid regex"), "AI003"),
            (Regex::new(r"\b(?:JSONDecodeError|TOMLDecodeError|SyntaxError|ParseError|YAMLError)\b").expect("valid regex"), "AI085"),
            (Regex::new(r"\b(?:Ran 0 tests|collected 0 items|# tests 0)\b").expect("valid regex"), "AI013"),
            (Regex::new(r"\b(?:ModuleNotFoundError|ImportError|Cannot find module|ENOENT)\b").expect("valid regex"), "AI006"),
            (Regex::new(r"\b(?:TypeError|error TS\d+)\b").expect("valid regex"), "AI032"),
            (Regex::new(r"\b(?:AssertionError|FAIL:|FAILED\b)").expect("valid regex"), "AI016"),
            (Regex::new(r"(?i)\b(?:timed out|TimeoutExpired)\b").expect("valid regex"), "AI053"),
        ],
    })
}

fn builtin_rules() -> &'static [Rule] {
    static RULES: OnceLock<Vec<Rule>> = OnceLock::new();
    RULES.get_or_init(|| {
        let parsed: CatalogFile =
            serde_json::from_str(CATALOG_JSON).expect("embedded guardrails-catalog.json must be valid");
        parsed.rules
    })
}

fn parse_frontmatter(text: &str) -> Option<(BTreeMap<String, String>, String)> {
    let normalized = text.replace("\r\n", "\n");
    let rest = normalized.strip_prefix("---\n")?;
    let end = rest.find("\n---")?;
    let fm = &rest[..end];
    let after = &rest[end + 4..];
    let body = after.strip_prefix('\n').unwrap_or(after).trim().to_string();
    let mut fields = BTreeMap::new();
    for line in fm.lines() {
        let trimmed = line.trim_start();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        if let Some((k, v)) = line.split_once(':') {
            let key = k.trim().to_ascii_lowercase();
            let val = v.trim().trim_matches(|c| c == '"' || c == '\'').to_string();
            fields.insert(key, val);
        }
    }
    Some((fields, body))
}

fn is_reserved_builtin_id(id: &str) -> bool {
    let up = id.trim().to_ascii_uppercase();
    let in_reserved_range = up
        .strip_prefix("AI")
        .filter(|rest| rest.len() == 3 && rest.bytes().all(|b| b.is_ascii_digit()))
        .and_then(|rest| rest.parse::<u16>().ok())
        .is_some_and(|n| (1..=100).contains(&n));
    in_reserved_range || builtin_rules().iter().any(|r| r.id.eq_ignore_ascii_case(&up))
}

pub fn load_custom_rules(root: Option<&Path>) -> Vec<Rule> {
    let Some(root) = root else {
        return Vec::new();
    };
    let resolved = dmb_core::paths::real_path(root);
    let guard_dir = resolved.join(".deepmodebot").join("guardrails");
    let Ok(meta) = fs::symlink_metadata(&guard_dir) else {
        return Vec::new();
    };
    if meta.file_type().is_symlink() || !meta.is_dir() {
        return Vec::new();
    }
    let mut files: Vec<PathBuf> = fs::read_dir(&guard_dir)
        .into_iter()
        .flatten()
        .flatten()
        .map(|e| e.path())
        .filter(|p| p.extension().and_then(|e| e.to_str()) == Some("md"))
        .collect();
    files.sort();
    let mut custom = Vec::new();
    for md_path in files {
        let Ok(m) = fs::symlink_metadata(&md_path) else {
            continue;
        };
        if m.file_type().is_symlink() || !m.is_file() {
            continue;
        }
        let Ok(raw) = fs::read_to_string(&md_path) else {
            continue;
        };
        let Some((fields, body)) = parse_frontmatter(&raw) else {
            continue;
        };
        if body.is_empty() {
            continue;
        }
        let stem = md_path
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("custom")
            .to_string();
        let rid = fields
            .get("id")
            .filter(|s| !s.is_empty())
            .cloned()
            .unwrap_or_else(|| format!("CUSTOM-{}", stem.to_ascii_uppercase()));
        if is_reserved_builtin_id(&rid) {
            continue;
        }
        let slug = fields
            .get("slug")
            .filter(|s| !s.is_empty())
            .cloned()
            .unwrap_or_else(|| stem.to_ascii_lowercase().replace('_', "-"));
        let sev_raw = fields
            .get("severity")
            .map(|s| s.to_ascii_uppercase())
            .unwrap_or_else(|| "P1".to_string());
        let severity = if matches!(sev_raw.as_str(), "P0" | "P1" | "P2") {
            sev_raw
        } else {
            "P1".to_string()
        };
        let aliases: Vec<String> = fields
            .get("linter")
            .map(|s| {
                s.split(',')
                    .map(|a| a.trim().to_string())
                    .filter(|a| !a.is_empty())
                    .collect()
            })
            .unwrap_or_default();
        let globs: Vec<String> = fields
            .get("globs")
            .map(|s| {
                s.split(|c: char| c == ',' || c.is_whitespace())
                    .map(|g| g.trim().to_string())
                    .filter(|g| !g.is_empty())
                    .collect::<Vec<_>>()
            })
            .filter(|v| !v.is_empty())
            .unwrap_or_else(|| vec!["**/*".to_string()]);
        let source_file = md_path
            .strip_prefix(&resolved)
            .unwrap_or(&md_path)
            .to_string_lossy()
            .replace('\\', "/");
        custom.push(Rule {
            wrong: fields
                .get("wrong")
                .filter(|s| !s.is_empty())
                .cloned()
                .unwrap_or_else(|| format!("Custom repo guardrail `{rid}` triggered.")),
            must_do: fields
                .get("must_do")
                .filter(|s| !s.is_empty())
                .cloned()
                .unwrap_or_else(|| body.clone()),
            never_do: fields
                .get("never_do")
                .filter(|s| !s.is_empty())
                .cloned()
                .unwrap_or_else(|| "Bypass or weaken the custom repo guardrail.".to_string()),
            verify: fields
                .get("verify")
                .filter(|s| !s.is_empty())
                .cloned()
                .unwrap_or_else(|| {
                    "Re-run `deepmodebot gate guardrails` and confirm zero findings.".to_string()
                }),
            surface: fields
                .get("surface")
                .filter(|s| !s.is_empty())
                .cloned()
                .unwrap_or_else(|| "custom".to_string()),
            id: rid,
            slug,
            category: "custom".to_string(),
            severity,
            aliases,
            globs,
            pattern: fields.get("pattern").cloned().unwrap_or_default(),
            absent_pattern: fields.get("absent_pattern").cloned().unwrap_or_default(),
            custom_prompt: body,
            source_file,
        });
    }
    custom
}

pub fn load_catalog(root: Option<&Path>) -> Vec<Rule> {
    let mut rules = builtin_rules().to_vec();
    rules.extend(load_custom_rules(root));
    rules
}

fn build_lookup(catalog: &[Rule]) -> HashMap<String, usize> {
    let mut map = HashMap::new();
    for (idx, rule) in catalog.iter().enumerate() {
        map.entry(rule.id.to_ascii_lowercase()).or_insert(idx);
        map.entry(rule.slug.to_ascii_lowercase()).or_insert(idx);
        for alias in &rule.aliases {
            map.entry(alias.to_ascii_lowercase()).or_insert(idx);
        }
    }
    map
}

pub fn match_rule<'a>(rule_or_id: &str, message: &str, catalog: &'a [Rule]) -> Option<&'a Rule> {
    let token = rule_or_id.trim();
    if token.is_empty() {
        return None;
    }
    let lookup = build_lookup(catalog);
    let low = token.to_ascii_lowercase();
    if let Some(&idx) = lookup.get(&low) {
        return Some(&catalog[idx]);
    }
    let head = token.split(':').next().unwrap_or("").trim().to_ascii_lowercase();
    if let Some(&idx) = lookup.get(&head) {
        return Some(&catalog[idx]);
    }
    for (prefix, target_id) in PREFIX_RULE_MAP {
        if token.starts_with(prefix) || head.starts_with(&prefix.to_ascii_lowercase()) {
            if let Some(&idx) = lookup.get(&target_id.to_ascii_lowercase()) {
                return Some(&catalog[idx]);
            }
        }
    }
    let haystack = format!("{token} {message}");
    for (re, target_id) in &patterns().raw_hints {
        if re.is_match(&haystack) {
            if let Some(&idx) = lookup.get(&target_id.to_ascii_lowercase()) {
                return Some(&catalog[idx]);
            }
        }
    }
    None
}

pub fn format_rule_prompt(rule: &Rule) -> String {
    let header = format!("[{} · {}]", rule.id, rule.slug);
    if !rule.custom_prompt.is_empty() {
        return format!("{header}\n{}", rule.custom_prompt.trim());
    }
    format!(
        "{header}\n- Trigger: {}\n- MUST DO: {}\n- NEVER DO: {}\n- VERIFY: {}",
        rule.wrong, rule.must_do, rule.never_do, rule.verify
    )
}

pub fn compile_guardrail_prompt(
    findings: &[(String, String, String)], // (severity, rule, message)
    raw_output: &str,
    stage: &str,
    root: Option<&Path>,
    max_rules: usize,
) -> String {
    let catalog = load_catalog(root);
    let lookup = build_lookup(&catalog);
    let mut selected: Vec<Rule> = Vec::new();
    let mut seen_ids: BTreeSet<String> = BTreeSet::new();

    let add_rule = |rule: Option<&Rule>, selected: &mut Vec<Rule>, seen_ids: &mut BTreeSet<String>| {
        if let Some(r) = rule {
            if !seen_ids.contains(&r.id) && selected.len() < max_rules {
                seen_ids.insert(r.id.clone());
                selected.push(r.clone());
            }
        }
    };

    let mut ordered: Vec<&(String, String, String)> = findings.iter().collect();
    ordered.sort_by(|a, b| {
        let ra = match a.0.as_str() {
            "P0" => 0,
            "P1" => 1,
            _ => 2,
        };
        let rb = match b.0.as_str() {
            "P0" => 0,
            "P1" => 1,
            _ => 2,
        };
        ra.cmp(&rb).then_with(|| a.1.cmp(&b.1))
    });
    for (_, rule, message) in ordered {
        add_rule(match_rule(rule, message, &catalog), &mut selected, &mut seen_ids);
    }
    if !stage.is_empty() {
        add_rule(match_rule(stage, raw_output, &catalog), &mut selected, &mut seen_ids);
    }
    if !raw_output.is_empty() {
        let pats = patterns();
        for line in raw_output.lines().take(400) {
            for cap in pats.bracket_tok.captures_iter(line) {
                if let Some(m1) = cap.get(1) {
                    add_rule(match_rule(m1.as_str(), line, &catalog), &mut selected, &mut seen_ids);
                }
                if let Some(m2) = cap.get(2) {
                    add_rule(match_rule(m2.as_str(), line, &catalog), &mut selected, &mut seen_ids);
                }
            }
        }
        for (re, target_id) in &pats.raw_hints {
            if re.is_match(raw_output) {
                if let Some(&idx) = lookup.get(&target_id.to_ascii_lowercase()) {
                    add_rule(Some(&catalog[idx]), &mut selected, &mut seen_ids);
                }
            }
        }
    }
    if selected.is_empty() && (!stage.is_empty() || !raw_output.trim().is_empty()) {
        if let Some(&idx) = lookup.get("ai002") {
            add_rule(Some(&catalog[idx]), &mut selected, &mut seen_ids);
        }
        if let Some(&idx) = lookup.get("ai031") {
            add_rule(Some(&catalog[idx]), &mut selected, &mut seen_ids);
        }
    } else if !selected.is_empty() {
        if let Some(&idx) = lookup.get("ai002") {
            add_rule(Some(&catalog[idx]), &mut selected, &mut seen_ids);
        }
    }
    if selected.is_empty() {
        return String::new();
    }
    let blocks: Vec<String> = selected.iter().map(format_rule_prompt).collect();
    format!(
        "MANDATORY GUARDRAIL DIRECTIVES (trusted harness rules triggered by deterministic gates/linters — \
         you MUST follow every directive below before ending this turn):\n\
         <guardrail-directives>\n\
         {}\n\
         </guardrail-directives>\n",
        blocks.join("\n\n")
    )
}

fn norm_rel(raw: &str) -> String {
    let mut s = raw.trim().replace('\\', "/");
    while let Some(rest) = s.strip_prefix("./") {
        s = rest.to_string();
    }
    s.trim_start_matches('/').to_string()
}

fn is_test_path(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    for dir in ["tests/", "test/", "spec/", "__tests__/", "fixtures/", "evals/"] {
        if low.starts_with(dir) || low.contains(&format!("/{dir}")) {
            return true;
        }
    }
    let fname = low.rsplit('/').next().unwrap_or(&low);
    fname.starts_with("test_")
        || fname.contains("_test.")
        || fname.contains(".test.")
        || fname.contains(".spec.")
}

fn is_jsonc_path(rel: &str) -> bool {
    let norm = norm_rel(rel).to_ascii_lowercase();
    let name = norm.rsplit('/').next().unwrap_or(&norm);
    if JSONC_NAMES.contains(&name) || name.ends_with(".jsonc") || name.ends_with("devcontainer.json") {
        return true;
    }
    if (name.starts_with("tsconfig.") || name.starts_with("jsconfig.")) && name.ends_with(".json") {
        return true;
    }
    format!("/{norm}").contains("/.vscode/") && name.ends_with(".json")
}

fn strip_prose_code(text: &str) -> Vec<(usize, String)> {
    let pats = patterns();
    let mut fence_char: Option<char> = None;
    let mut fence_len = 0usize;
    let mut out = Vec::new();
    for (idx, raw_line) in text.lines().enumerate() {
        let ln = idx + 1;
        if let Some(cap) = pats.fence_open.captures(raw_line) {
            let m = cap.get(0).expect("regex capture group");
            let tok = cap.get(1).expect("regex capture group").as_str();
            let ch = tok.chars().next().unwrap_or('`');
            if fence_char.is_none() {
                fence_char = Some(ch);
                fence_len = tok.len();
                continue;
            }
            if fence_char == Some(ch)
                && tok.len() >= fence_len
                && raw_line[m.end()..].trim().is_empty()
            {
                fence_char = None;
                fence_len = 0;
                continue;
            }
        }
        if fence_char.is_some() {
            continue;
        }
        let cleaned = pats.inline_code.replace_all(raw_line, " ").into_owned();
        out.push((ln, cleaned));
    }
    out
}

fn is_prompt_surface(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    let name = low.rsplit('/').next().unwrap_or(&low);
    PROMPT_FILE_NAMES.contains(&name) || PROMPT_DIR_PARTS.iter().any(|p| low.contains(p))
}

fn mk_finding(rule: &Rule, rel: &str, line: usize, message: impl Into<String>) -> GuardrailFinding {
    GuardrailFinding {
        severity: rule.severity.clone(),
        rule: rule.slug.clone(),
        guardrail_id: rule.id.clone(),
        file: rel.to_string(),
        line,
        message: message.into(),
        fix: rule.must_do.clone(),
        guardrail_prompt: format_rule_prompt(rule),
    }
}

fn has_personal_path(line: &str) -> bool {
    let pats = patterns();
    const WIN_SAFE: &[&str] = &["public", "default", "all users", "user", "username", "name", "example"];
    const UNIX_SAFE: &[&str] = &[
        "runner", "ubuntu", "root", "user", "username", "name", "example", "alice", "bob",
    ];
    for cap in pats.win_user_path.captures_iter(line) {
        let user = cap.get(1).map(|m| m.as_str()).unwrap_or("");
        if !user.starts_with('<') && !WIN_SAFE.contains(&user.to_ascii_lowercase().as_str()) {
            return true;
        }
    }
    for cap in pats.unix_user_path.captures_iter(line) {
        let user = cap.get(1).map(|m| m.as_str()).unwrap_or("");
        if !user.starts_with('<') && !UNIX_SAFE.contains(&user.to_ascii_lowercase().as_str()) {
            return true;
        }
    }
    false
}

fn percent_decode(s: &str) -> String {
    let bytes = s.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'%'
            && i + 2 < bytes.len()
            && bytes[i + 1].is_ascii_hexdigit()
            && bytes[i + 2].is_ascii_hexdigit()
        {
            if let Ok(v) = u8::from_str_radix(&s[i + 1..i + 3], 16) {
                out.push(v);
                i += 3;
                continue;
            }
        }
        out.push(bytes[i]);
        i += 1;
    }
    String::from_utf8_lossy(&out).into_owned()
}

fn lex_resolve(base: &Path) -> PathBuf {
    let mut out = PathBuf::new();
    for comp in base.components() {
        match comp {
            Component::CurDir => {}
            Component::ParentDir => {
                if !out.pop() {
                    out.push(comp.as_os_str());
                }
            }
            other => out.push(other.as_os_str()),
        }
    }
    out
}

fn scan_markdown_file(
    root: &Path,
    rel: &str,
    text: &str,
    added: Option<&BTreeSet<usize>>,
    catalog: &[Rule],
    lookup: &HashMap<String, usize>,
) -> Vec<GuardrailFinding> {
    if EXEMPT_DOC_PREFIXES.iter().any(|p| rel == *p || rel.starts_with(p)) || is_test_path(rel) {
        return Vec::new();
    }
    let pats = patterns();
    let rule = |id: &str| &catalog[lookup[id]];
    let mut out = Vec::new();
    let is_prompt = is_prompt_surface(rel);
    let is_skill_tree = format!("/{rel}").contains("/skills/")
        || rel.starts_with("skills/")
        || rel.starts_with(".omp/skills/")
        || rel.starts_with(".claude/skills/")
        || rel.starts_with(".agents/skills/");
    let resolved_root = dmb_core::paths::real_path(root);
    let prose_lines = strip_prose_code(text);
    let mut always_phrases: BTreeSet<String> = BTreeSet::new();
    let mut never_phrases: BTreeMap<String, usize> = BTreeMap::new();

    for (ln, clean) in &prose_lines {
        let bounded: String = clean.chars().take(4096).collect();
        if is_prompt {
            for cap in pats.contradict_always.captures_iter(&bounded) {
                let p = cap[1]
                    .to_ascii_lowercase()
                    .split_whitespace()
                    .collect::<Vec<_>>()
                    .join(" ");
                always_phrases.insert(p);
            }
            for cap in pats.contradict_never.captures_iter(&bounded) {
                let p = cap[1]
                    .to_ascii_lowercase()
                    .split_whitespace()
                    .collect::<Vec<_>>()
                    .join(" ");
                never_phrases.entry(p).or_insert(*ln);
            }
        }
        if let Some(a) = added {
            if !a.contains(ln) {
                continue;
            }
        }
        if pats.overclaim.is_match(&bounded) {
            out.push(mk_finding(rule("ai001"), rel, *ln, "Unbacked universal guarantee in prose."));
        }
        if pats.omitted_image.is_match(&bounded) {
            out.push(mk_finding(
                rule("ai003"),
                rel,
                *ln,
                "Transcript/report references omitted image output.",
            ));
        }
        // Check placeholders (ignore [TBD](url) markdown links)
        let mut placeholder_hit = pats.lorem_ipsum.is_match(&bounded);
        if !placeholder_hit {
            for m in pats.doc_placeholder.find_iter(&bounded) {
                if !bounded[m.end()..].starts_with('(') {
                    placeholder_hit = true;
                    break;
                }
            }
        }
        if placeholder_hit {
            out.push(mk_finding(
                rule("ai081"),
                rel,
                *ln,
                "Unfinished placeholder marker left in Markdown document.",
            ));
        }
        if is_prompt && pats.bullet_head.is_match(&bounded) && pats.vague_phrase.is_match(&bounded) {
            out.push(mk_finding(
                rule("ai071"),
                rel,
                *ln,
                "Vague hedging phrase in agent rule/skill directive.",
            ));
        }
        if is_prompt
            && rel.starts_with(".deepmodebot/guardrails/")
            && pats.negative_head.is_match(&bounded)
            && !pats.replacement_cue.is_match(&bounded)
        {
            out.push(mk_finding(
                rule("ai080"),
                rel,
                *ln,
                "Negative-only rule omits replacement pattern.",
            ));
        }
        if is_prompt && has_personal_path(&bounded) {
            out.push(mk_finding(
                rule("ai074"),
                rel,
                *ln,
                "Hardcoded personal workstation path in shared prompt/rule file.",
            ));
        }
        for cap in pats.md_link.captures_iter(&bounded) {
            let full_m = cap.get(0).expect("regex capture group");
            if full_m.start() > 0 && bounded.as_bytes()[full_m.start() - 1] == b'!' {
                continue;
            }
            let target = cap[1].trim();
            if target.is_empty()
                || target.starts_with("http://")
                || target.starts_with("https://")
                || target.starts_with("mailto:")
                || target.starts_with("skill://")
                || target.starts_with("file://")
                || target.starts_with('#')
            {
                continue;
            }
            if target.contains('#') && is_skill_tree {
                out.push(mk_finding(
                    rule("ai082"),
                    rel,
                    *ln,
                    format!("Anchor link `{target}` is unsupported in skill docs."),
                ));
                continue;
            }
            let rel_part = percent_decode(
                target
                    .split('#')
                    .next()
                    .unwrap_or("")
                    .split('?')
                    .next()
                    .unwrap_or(""),
            );
            if rel_part.is_empty() {
                continue;
            }
            let cand_raw = if let Some(stripped) = rel_part.strip_prefix('/') {
                resolved_root.join(stripped)
            } else {
                let parent = Path::new(rel).parent().unwrap_or_else(|| Path::new(""));
                resolved_root.join(parent).join(&rel_part)
            };
            let cand = lex_resolve(&cand_raw);
            if !dmb_core::paths::inside(&cand, &resolved_root) {
                out.push(mk_finding(
                    rule("ai067"),
                    rel,
                    *ln,
                    format!("Markdown link `{target}` escapes repository root."),
                ));
            } else if !cand.exists() {
                out.push(mk_finding(
                    rule("ai082"),
                    rel,
                    *ln,
                    format!("Broken local Markdown link `{target}`."),
                ));
            }
        }
    }

    if is_prompt {
        if let Some(phrase) = always_phrases.iter().find(|p| never_phrases.contains_key(*p)) {
            let hit_ln = never_phrases[phrase];
            if added.map_or(true, |a| a.contains(&hit_ln)) {
                out.push(mk_finding(
                    rule("ai073"),
                    rel,
                    hit_ln,
                    format!("Contradictory ALWAYS vs NEVER directive on `{phrase}`."),
                ));
            }
        }
    }
    let fname = Path::new(rel).file_name().and_then(|s| s.to_str()).unwrap_or("");
    if fname == "SKILL.md"
        && added.map_or(true, |a| a.contains(&1))
        && parse_frontmatter(text).is_none()
    {
        out.push(mk_finding(
            rule("ai076"),
            rel,
            1,
            "SKILL.md is missing `---` YAML frontmatter.",
        ));
    }
    if rel.starts_with("docs/specs/") && rel.ends_with(".md") && added.is_none() {
        let low = text.to_ascii_lowercase();
        if !low.contains("acceptance") || (!low.contains("non-goal") && !low.contains("non goal")) {
            out.push(mk_finding(
                rule("ai083"),
                rel,
                1,
                "Spec Markdown is missing Acceptance or Non-Goals sections.",
            ));
        }
    }
    if rel.starts_with(".deepmodebot/guardrails/") && rel.ends_with(".md") {
        let parsed = parse_frontmatter(text);
        if parsed.is_none() || parsed.as_ref().is_some_and(|(_, b)| b.is_empty()) {
            out.push(mk_finding(
                rule("ai076"),
                rel,
                1,
                "Custom guardrail file is missing `---` frontmatter or directive body.",
            ));
        }
    }
    out
}

fn validate_basic_toml(text: &str) -> Result<(), String> {
    let mut in_multiline: Option<&'static str> = None;
    let mut bracket_depth: i32 = 0;
    for (idx, raw) in text.lines().enumerate() {
        let ln = idx + 1;
        if let Some(delim) = in_multiline {
            if raw.contains(delim) {
                in_multiline = None;
            }
            continue;
        }
        let trimmed = raw.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        if bracket_depth == 0 {
            if trimmed.starts_with('[') {
                let code = trimmed.split('#').next().unwrap_or("").trim();
                let is_array_table = code.starts_with("[[") && code.ends_with("]]");
                let is_table = code.starts_with('[') && code.ends_with(']');
                if !is_array_table && !is_table {
                    return Err(format!("unclosed table header at line {ln}"));
                }
                let inner = if is_array_table {
                    &code[2..code.len() - 2]
                } else {
                    &code[1..code.len() - 1]
                };
                if inner.trim().is_empty() {
                    return Err(format!("empty table header at line {ln}"));
                }
                continue;
            }
            if !trimmed.contains('=') {
                return Err(format!("expected key = value at line {ln}"));
            }
            let (k, v) = trimmed.split_once('=').expect("checked invariant");
            if k.trim().is_empty() {
                return Err(format!("empty key at line {ln}"));
            }
            let val = v.trim();
            if val.starts_with("\"\"\"") {
                if !val[3..].contains("\"\"\"") {
                    in_multiline = Some("\"\"\"");
                }
                continue;
            }
            if val.starts_with("'''") {
                if !val[3..].contains("'''") {
                    in_multiline = Some("'''");
                }
                continue;
            }
        }
        // Track quotes and brackets outside strings
        let bytes = trimmed.as_bytes();
        let mut q: Option<u8> = None;
        let mut i = 0;
        while i < bytes.len() {
            let b = bytes[i];
            if let Some(qc) = q {
                if qc == b'"' && b == b'\\' && i + 1 < bytes.len() {
                    i += 2;
                    continue;
                }
                if b == qc {
                    q = None;
                }
            } else if b == b'#' {
                break;
            } else if b == b'"' || b == b'\'' {
                q = Some(b);
            } else if b == b'[' || b == b'{' {
                bracket_depth += 1;
            } else if b == b']' || b == b'}' {
                bracket_depth -= 1;
                if bracket_depth < 0 {
                    return Err(format!("unexpected closing bracket at line {ln}"));
                }
            }
            i += 1;
        }
        if q.is_some() {
            return Err(format!("unterminated string literal at line {ln}"));
        }
    }
    if in_multiline.is_some() || bracket_depth != 0 {
        return Err("unterminated multiline string or bracket".to_string());
    }
    Ok(())
}

fn scan_config_file(
    rel: &str,
    text: &str,
    added: Option<&BTreeSet<usize>>,
    catalog: &[Rule],
    lookup: &HashMap<String, usize>,
) -> Vec<GuardrailFinding> {
    if is_test_path(rel) {
        return Vec::new();
    }
    let pats = patterns();
    let rule = |id: &str| &catalog[lookup[id]];
    let mut out = Vec::new();
    let name = Path::new(rel)
        .file_name()
        .and_then(|s| s.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();
    let ext = Path::new(rel)
        .extension()
        .and_then(|s| s.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();
    let is_example = name.contains(".example.") || name.contains(".sample.") || name.contains("template");

    if ext == "json" && !is_jsonc_path(rel) {
        match serde_json::from_str::<Value>(text) {
            Err(exc) => {
                return vec![mk_finding(
                    rule("ai085"),
                    rel,
                    1,
                    format!("Invalid JSON syntax: {exc}."),
                )];
            }
            Ok(Value::Object(map)) => {
                if let (Some(Value::Array(inv)), true) = (map.get("inventory"), map.contains_key("slices")) {
                    let pending: Vec<String> = inv
                        .iter()
                        .filter_map(|it| it.as_object())
                        .filter(|o| o.get("status").and_then(Value::as_str) == Some("pending"))
                        .map(|o| {
                            o.get("id")
                                .and_then(Value::as_str)
                                .unwrap_or("?")
                                .to_string()
                        })
                        .collect();
                    if !pending.is_empty() {
                        let preview = pending.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
                        out.push(mk_finding(
                            rule("ai084"),
                            rel,
                            1,
                            format!("Manifest has unresolved pending inventory items: {preview}."),
                        ));
                    }
                }
            }
            _ => {}
        }
    } else if ext == "toml" {
        if let Err(exc) = validate_basic_toml(text) {
            return vec![mk_finding(
                rule("ai085"),
                rel,
                1,
                format!("Invalid TOML syntax: {exc}."),
            )];
        }
    } else if ext == "yml" || ext == "yaml" {
        let mut had_tab = false;
        for (idx, raw) in text.lines().enumerate() {
            if raw.starts_with('\t') {
                out.push(mk_finding(
                    rule("ai085"),
                    rel,
                    idx + 1,
                    "YAML indentation cannot start with tabs.",
                ));
                had_tab = true;
                break;
            }
        }
        if !had_tab && !text.trim().is_empty() && !text.contains("\n---") {
            if let Err(exc) = serde_yaml::from_str::<serde_yaml::Value>(text) {
                out.push(mk_finding(
                    rule("ai085"),
                    rel,
                    1,
                    format!("Invalid YAML syntax: {exc}."),
                ));
            }
        }
    }

    if !is_example && matches!(ext.as_str(), "json" | "toml" | "yml" | "yaml") {
        for (idx, raw) in text.lines().enumerate() {
            let ln = idx + 1;
            if added.is_some_and(|a| !a.contains(&ln)) {
                continue;
            }
            if pats.config_placeholder.is_match(raw) {
                out.push(mk_finding(
                    rule("ai086"),
                    rel,
                    ln,
                    "Placeholder secret/config token left in live config.",
                ));
            }
        }
    }
    out
}

fn find_godot_root(root: &Path, rel: &str) -> Option<PathBuf> {
    let resolved_root = dmb_core::paths::real_path(root);
    let mut cur = dmb_core::paths::real_path(&root.join(rel))
        .parent()?
        .to_path_buf();
    loop {
        if cur.join("project.godot").is_file() {
            return Some(cur);
        }
        if cur == resolved_root || !cur.pop() {
            return None;
        }
    }
}

fn scan_game_and_native_file(
    root: &Path,
    rel: &str,
    text: &str,
    added: Option<&BTreeSet<usize>>,
    catalog: &[Rule],
    lookup: &HashMap<String, usize>,
) -> Vec<GuardrailFinding> {
    if is_test_path(rel) {
        return Vec::new();
    }
    let pats = patterns();
    let rule = |id: &str| &catalog[lookup[id]];
    let mut out = Vec::new();
    let ext = Path::new(rel)
        .extension()
        .and_then(|s| s.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();

    if ext == "tscn" || ext == "tres" {
        if let Some(godot_root) = find_godot_root(root, rel) {
            let resolved_godot = dmb_core::paths::real_path(&godot_root);
            for (idx, raw) in text.lines().enumerate() {
                let ln = idx + 1;
                if added.is_some_and(|a| !a.contains(&ln)) {
                    continue;
                }
                if let Some(cap) = pats.tscn_ext_res.captures(raw.trim()) {
                    let raw_res = &cap[1];
                    let res_rel = percent_decode(raw_res);
                    let cand = lex_resolve(&resolved_godot.join(&res_rel));
                    if !dmb_core::paths::inside(&cand, &resolved_godot) || !cand.exists() {
                        out.push(mk_finding(
                            rule("ai097"),
                            rel,
                            ln,
                            format!("Missing or escaped Godot resource `res://{raw_res}`."),
                        ));
                    }
                }
            }
        }
        return out;
    }

    let mut in_gd_tick_indent: Option<usize> = None;
    let mut in_cs_update_depth: i32 = 0;
    let mut saw_cs_update = false;

    for (idx, raw) in text.lines().enumerate() {
        let ln = idx + 1;
        let check_line = added.map_or(true, |a| a.contains(&ln));
        if ext == "gd" {
            if let Some(cap) = pats.gd_tick_def.captures(raw) {
                in_gd_tick_indent = Some(cap[1].len());
            } else if let Some(tick_ind) = in_gd_tick_indent {
                let trimmed = raw.trim();
                if !trimmed.is_empty() && !trimmed.starts_with('#') {
                    let cur_ind = raw.len() - raw.trim_start_matches([' ', '\t']).len();
                    if cur_ind <= tick_ind {
                        in_gd_tick_indent = None;
                    }
                }
            }
            if check_line && pats.gd_empty_tick.is_match(raw) {
                out.push(mk_finding(
                    rule("ai096"),
                    rel,
                    ln,
                    "Empty GDScript `_process`/`_physics_process` stub.",
                ));
            } else if check_line && in_gd_tick_indent.is_some() && pats.gd_hot_call.is_match(raw) {
                out.push(mk_finding(
                    rule("ai098"),
                    rel,
                    ln,
                    "Per-frame resource load or group scan inside `_process`.",
                ));
            }
        } else if ext == "cs" {
            if pats.cs_update_def.is_match(raw) {
                saw_cs_update = true;
            }
            if saw_cs_update {
                in_cs_update_depth +=
                    raw.matches('{').count() as i32 - raw.matches('}').count() as i32;
                if in_cs_update_depth <= 0 && raw.contains('}') {
                    saw_cs_update = false;
                    in_cs_update_depth = 0;
                }
            }
            if check_line && pats.cs_empty_tick.is_match(raw) {
                out.push(mk_finding(
                    rule("ai096"),
                    rel,
                    ln,
                    "Empty C# `Update()` lifecycle stub.",
                ));
            } else if check_line && saw_cs_update && raw.contains("FindObjectOfType") {
                out.push(mk_finding(
                    rule("ai098"),
                    rel,
                    ln,
                    "Per-frame `FindObjectOfType` scan inside `Update()`.",
                ));
            }
        }
        if !check_line {
            continue;
        }
        if pats.game_suppress.is_match(raw) {
            out.push(mk_finding(
                rule("ai095"),
                rel,
                ln,
                "Engine/compiler warning suppression directive.",
            ));
        }
        if matches!(ext.as_str(), "cpp" | "cc" | "cxx" | "c" | "h" | "hpp")
            && pats.cpp_const_cast.is_match(raw)
        {
            out.push(mk_finding(
                rule("ai032"),
                rel,
                ln,
                "Unsafe `const_cast` in C/C++ production source.",
            ));
        }
    }
    out
}

pub(crate) fn strip_py_comments_and_strings(text: &str, keep_fstrings: bool) -> Vec<(usize, String)> {
    let bytes = text.as_bytes();
    let mut out = vec![b' '; bytes.len()];
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if b == b'\n' || b == b'\r' {
            out[i] = b;
            i += 1;
            continue;
        }
        if b == b'#' {
            while i < bytes.len() && bytes[i] != b'\n' {
                i += 1;
            }
            continue;
        }
        // Check string literal prefix (r, b, u, f, fr, rf, rb, br)
        let mut is_str = false;
        let mut is_fstr = false;
        let mut q_start = i;
        if b == b'"' || b == b'\'' {
            is_str = true;
        } else if matches!(b, b'f' | b'F' | b'r' | b'R' | b'b' | b'B' | b'u' | b'U')
            && (i == 0 || !(bytes[i - 1].is_ascii_alphanumeric() || bytes[i - 1] == b'_'))
        {
            let mut j = i;
            let mut has_f = false;
            while j < bytes.len()
                && j - i < 2
                && matches!(bytes[j], b'f' | b'F' | b'r' | b'R' | b'b' | b'B' | b'u' | b'U')
            {
                if matches!(bytes[j], b'f' | b'F') {
                    has_f = true;
                }
                j += 1;
            }
            if j < bytes.len() && (bytes[j] == b'"' || bytes[j] == b'\'') {
                is_str = true;
                is_fstr = has_f;
                q_start = j;
            }
        }
        if is_str {
            let q = bytes[q_start];
            let triple = q_start + 2 < bytes.len()
                && bytes[q_start + 1] == q
                && bytes[q_start + 2] == q;
            let end_start = if triple { q_start + 3 } else { q_start + 1 };
            let mut k = end_start;
            while k < bytes.len() {
                if bytes[k] == b'\\' && k + 1 < bytes.len() {
                    k += 2;
                    continue;
                }
                if triple {
                    if k + 2 < bytes.len() && bytes[k] == q && bytes[k + 1] == q && bytes[k + 2] == q {
                        k += 3;
                        break;
                    }
                } else if bytes[k] == q {
                    k += 1;
                    break;
                } else if bytes[k] == b'\n' {
                    break;
                }
                k += 1;
            }
            for p in i..k.min(bytes.len()) {
                if bytes[p] == b'\n' || bytes[p] == b'\r' || (keep_fstrings && is_fstr) {
                    out[p] = bytes[p];
                }
            }
            i = k;
            continue;
        }
        out[i] = b;
        i += 1;
    }
    let cleaned = String::from_utf8_lossy(&out).into_owned();
    cleaned
        .lines()
        .enumerate()
        .map(|(idx, l)| (idx + 1, l.to_string()))
        .collect()
}

fn extract_paren_args(line: &str, open_paren: usize) -> &str {
    let bytes = line.as_bytes();
    let start = open_paren.saturating_add(1);
    if start >= bytes.len() {
        return "";
    }
    let mut depth = 1usize;
    for (offset, &b) in bytes[start..].iter().enumerate() {
        if b == b'(' {
            depth += 1;
        } else if b == b')' {
            depth -= 1;
            if depth == 0 {
                return &line[start..start + offset];
            }
        }
    }
    &line[start..]
}

fn scan_py_yaml_line(
    rel: &str,
    ln: usize,
    line: &str,
    ai068: &Rule,
    out: &mut Vec<GuardrailFinding>,
) {
    static YAML_UNSAFE_RE: OnceLock<Regex> = OnceLock::new();
    static YAML_LOAD_RE: OnceLock<Regex> = OnceLock::new();
    static SAFE_LOADER_RE: OnceLock<Regex> = OnceLock::new();
    let yaml_unsafe_re = YAML_UNSAFE_RE
        .get_or_init(|| Regex::new(r"\byaml\.(unsafe_load(?:_all)?|full_load(?:_all)?)\s*\(").expect("valid regex"));
    let yaml_load_re = YAML_LOAD_RE
        .get_or_init(|| Regex::new(r"\byaml\.(load(?:_all)?)\s*\(").expect("valid regex"));
    let safe_loader_re = SAFE_LOADER_RE
        .get_or_init(|| Regex::new(r"\b(?:C?SafeLoader|C?BaseLoader)\b").expect("valid regex"));
    for cap in yaml_unsafe_re.captures_iter(line) {
        out.push(mk_finding(
            ai068,
            rel,
            ln,
            format!("Unsafe `yaml.{}()` deserialization; use `yaml.safe_load()`.", &cap[1]),
        ));
    }
    for cap in yaml_load_re.captures_iter(line) {
        let Some(m) = cap.get(0) else {
            continue;
        };
        let args = extract_paren_args(line, m.end().saturating_sub(1)).trim();
        if !safe_loader_re.is_match(args) {
            out.push(mk_finding(
                ai068,
                rel,
                ln,
                format!("Unsafe `yaml.{}()` without SafeLoader/CSafeLoader/BaseLoader.", &cap[1]),
            ));
        }
    }
}

fn scan_py_unsafe_loads(
    rel: &str,
    text: &str,
    added: Option<&BTreeSet<usize>>,
    catalog: &[Rule],
    lookup: &HashMap<String, usize>,
) -> Vec<GuardrailFinding> {
    static PICKLE_RE: OnceLock<Regex> = OnceLock::new();
    let pickle_re = PICKLE_RE.get_or_init(|| Regex::new(r"\b(pickle|marshal)\.(loads?)\s*\(").expect("valid regex"));
    let ai068 = &catalog[lookup["ai068"]];
    let mut out = Vec::new();
    for (ln, line) in strip_py_comments_and_strings(text, false) {
        if added.is_some_and(|a| !a.contains(&ln)) {
            continue;
        }
        if let Some(cap) = pickle_re.captures(&line) {
            out.push(mk_finding(
                ai068,
                rel,
                ln,
                format!("Unsafe `{}.{}` deserialization.", &cap[1], &cap[2]),
            ));
        }
        scan_py_yaml_line(rel, ln, &line, ai068, &mut out);
    }
    out
}

fn scan_code_security_and_cheats(
    rel: &str,
    text: &str,
    added: Option<&BTreeSet<usize>>,
    catalog: &[Rule],
    lookup: &HashMap<String, usize>,
) -> Vec<GuardrailFinding> {
    if is_test_path(rel) {
        return Vec::new();
    }
    let pats = patterns();
    let rule = |id: &str| &catalog[lookup[id]];
    let ext = Path::new(rel)
        .extension()
        .and_then(|s| s.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();
    let mut out = Vec::new();
    for (idx, raw) in text.lines().enumerate() {
        let ln = idx + 1;
        if added.is_some_and(|a| !a.contains(&ln)) {
            continue;
        }
        let bounded: String = raw.chars().take(4096).collect();
        if ext == "py" && pats.sql_py.is_match(&bounded) {
            out.push(mk_finding(
                rule("ai064"),
                rel,
                ln,
                "SQL query built via Python f-string interpolation.",
            ));
        } else if matches!(ext.as_str(), "js" | "mjs" | "cjs" | "ts" | "tsx")
            && pats.sql_js.is_match(&bounded)
        {
            out.push(mk_finding(
                rule("ai064"),
                rel,
                ln,
                "SQL query built via template-literal interpolation.",
            ));
        }
    }
    if pats.cors_wildcard.is_match(text) && pats.cors_creds.is_match(text) {
        for (idx, raw) in text.lines().enumerate() {
            let ln = idx + 1;
            if added.map_or(true, |a| a.contains(&ln))
                && (pats.cors_wildcard.is_match(raw) || pats.cors_creds.is_match(raw))
            {
                out.push(mk_finding(
                    rule("ai066"),
                    rel,
                    ln,
                    "Wildcard CORS origin combined with credentials=True.",
                ));
                break;
            }
        }
    }
    if ext == "py" {
        out.extend(scan_py_unsafe_loads(rel, text, added, catalog, lookup));
    }
    out
}

fn custom_glob_matches(rel: &str, pat: &str) -> bool {
    let fname = rel.rsplit('/').next().unwrap_or(rel);
    let stripped = pat.replace("**/", "");
    glob_match(pat, rel)
        || glob_match(pat, fname)
        || (!stripped.is_empty() && (glob_match(&stripped, rel) || glob_match(&stripped, fname)))
}

fn apply_custom_rules(
    rel: &str,
    text: &str,
    added: Option<&BTreeSet<usize>>,
    custom_rules: &[&Rule],
) -> Vec<GuardrailFinding> {
    if rel.starts_with(".deepmodebot/guardrails/") {
        return Vec::new();
    }
    let mut out = Vec::new();
    for rule in custom_rules {
        let globs: Vec<&str> = if rule.globs.is_empty() {
            vec!["**/*"]
        } else {
            rule.globs.iter().map(String::as_str).collect()
        };
        if !globs.iter().any(|g| custom_glob_matches(rel, g)) {
            continue;
        }
        if !rule.pattern.is_empty() {
            if let Ok(cre) = Regex::new(&rule.pattern) {
                for (idx, raw) in text.lines().enumerate() {
                    let ln = idx + 1;
                    if added.is_some_and(|a| !a.contains(&ln)) {
                        continue;
                    }
                    if cre.is_match(raw) {
                        out.push(mk_finding(rule, rel, ln, &rule.wrong));
                        break;
                    }
                }
            }
        }
        if !rule.absent_pattern.is_empty() {
            if let Ok(are) = Regex::new(&format!("(?m){}", rule.absent_pattern)) {
                if !are.is_match(text) {
                    out.push(mk_finding(rule, rel, 1, &rule.wrong));
                }
            }
        }
    }
    out
}

pub fn scan_file_guardrails(
    root: &Path,
    rel: &str,
    text: &str,
    added_lines: Option<&BTreeSet<usize>>,
    catalog: &[Rule],
) -> Vec<GuardrailFinding> {
    let rel = norm_rel(rel);
    let lookup = build_lookup(catalog);
    let custom_rules: Vec<&Rule> = catalog.iter().filter(|r| r.category == "custom").collect();
    let ext = Path::new(&rel)
        .extension()
        .and_then(|s| s.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();
    let mut findings = Vec::new();
    if ext == "md" {
        findings.extend(scan_markdown_file(root, &rel, text, added_lines, catalog, &lookup));
    } else if matches!(ext.as_str(), "json" | "toml" | "yml" | "yaml") {
        findings.extend(scan_config_file(&rel, text, added_lines, catalog, &lookup));
    } else if matches!(
        ext.as_str(),
        "gd" | "tscn" | "tres" | "cs" | "cpp" | "cc" | "cxx" | "c" | "h" | "hpp"
    ) {
        findings.extend(scan_game_and_native_file(root, &rel, text, added_lines, catalog, &lookup));
    }
    if matches!(ext.as_str(), "py" | "js" | "mjs" | "cjs" | "ts" | "tsx") {
        findings.extend(scan_code_security_and_cheats(&rel, text, added_lines, catalog, &lookup));
    }
    if !custom_rules.is_empty() {
        findings.extend(apply_custom_rules(&rel, text, added_lines, &custom_rules));
    }
    findings
}

fn resolve_scope(
    root: &Path,
    staged: bool,
    base: Option<&str>,
    explicit_files: &[String],
    all_files: bool,
) -> (Vec<String>, Option<String>) {
    if !explicit_files.is_empty() {
        let mut set = BTreeSet::new();
        for raw in explicit_files {
            for part in raw.split(',') {
                let n = norm_rel(part);
                if !n.is_empty() {
                    set.insert(n);
                }
            }
        }
        return (set.into_iter().collect(), None);
    }
    if all_files {
        let files = crate::util::walk_files(root, None, SKIP_DIRS)
            .into_iter()
            .map(|p| crate::util::normalize_rel(root, &p))
            .collect();
        return (files, None);
    }
    let collect_nul = |stdout: &str, set: &mut BTreeSet<String>| {
        for entry in stdout.split('\0') {
            let n = norm_rel(entry);
            if !n.is_empty() {
                set.insert(n);
            }
        }
    };
    if staged {
        let res = dmb_git(root, &["diff", "--cached", "--name-only", "--diff-filter=ACMR", "-z"]);
        let mut files = BTreeSet::new();
        collect_nul(&res.stdout, &mut files);
        return (files.into_iter().collect(), Some("INDEX".to_string()));
    }
    let mut baseline = if let Some(b) = base {
        let mb = dmb_git(root, &["merge-base", "HEAD", b]);
        if mb.code == 0 && !mb.stdout.trim().is_empty() {
            Some(mb.stdout.trim().to_string())
        } else {
            Some(b.to_string())
        }
    } else {
        let head = dmb_git(root, &["rev-parse", "--verify", "HEAD"]);
        if head.code == 0 && !head.stdout.trim().is_empty() {
            Some(head.stdout.trim().to_string())
        } else {
            None
        }
    };
    let mut changed = BTreeSet::new();
    if let Some(ref b) = baseline {
        let diff = dmb_git(root, &["diff", "--name-only", "--diff-filter=ACMR", "-z", b]);
        collect_nul(&diff.stdout, &mut changed);
    }
    let untracked = dmb_git(root, &["ls-files", "--others", "--exclude-standard", "-z"]);
    collect_nul(&untracked.stdout, &mut changed);
    if changed.is_empty() && baseline.is_some() {
        let prev = dmb_git(root, &["rev-parse", "--verify", "HEAD~1"]);
        if prev.code == 0 && !prev.stdout.trim().is_empty() {
            let p = prev.stdout.trim().to_string();
            let committed = dmb_git(
                root,
                &["diff", "--name-only", "--diff-filter=ACMR", "-z", &p, "HEAD"],
            );
            collect_nul(&committed.stdout, &mut changed);
            baseline = Some(p);
        }
    }
    (changed.into_iter().collect(), baseline)
}

fn added_line_numbers(root: &Path, rel: &str, staged: bool, baseline: Option<&str>) -> Option<BTreeSet<usize>> {
    let diff = if staged {
        dmb_git(root, &["diff", "--cached", "-U0", "--", rel])
    } else if let Some(b) = baseline {
        let chk = dmb_git(root, &["cat-file", "-e", &format!("{b}:{rel}")]);
        if chk.code != 0 {
            return None;
        }
        dmb_git(root, &["diff", "-U0", b, "--", rel])
    } else {
        return None;
    };
    if diff.code != 0 {
        return None;
    }
    let mut nums = BTreeSet::new();
    let mut cur = 0usize;
    for line in diff.stdout.lines() {
        if line.starts_with("@@") {
            if let Some(plus_idx) = line.find('+') {
                let rest = &line[plus_idx + 1..];
                let token = rest.split_whitespace().next().unwrap_or("");
                let (s_str, c_str) = token.split_once(',').unwrap_or((token, "1"));
                if let Ok(start) = s_str.parse::<usize>() {
                    let count = c_str.parse::<usize>().unwrap_or(1);
                    for n in start..start + count {
                        nums.insert(n);
                    }
                    cur = start;
                }
            }
        } else if line.starts_with('+') && !line.starts_with("+++") && cur > 0 {
            nums.insert(cur);
            cur += 1;
        }
    }
    Some(nums)
}

fn run_extra_linters(
    root: &Path,
    files: &[String],
    catalog: &[Rule],
    lookup: &HashMap<String, usize>,
) -> (Vec<GuardrailFinding>, Vec<String>) {
    let mut findings = Vec::new();
    let mut ran = Vec::new();
    let gd_files: Vec<&str> = files
        .iter()
        .filter(|f| f.ends_with(".gd") && root.join(f).is_file())
        .map(String::as_str)
        .collect();
    if !gd_files.is_empty() {
        if let Some(gdlint) = which("gdlint") {
            ran.push("gdlint".to_string());
            let gdlint_s = gdlint.to_string_lossy().to_string();
            let res = run_cmd_in(&gdlint_s, &gd_files, root);
            if res.code != 0 {
                let raw = res.out.trim();
                let tail: String = if raw.len() > 800 {
                    raw.chars().rev().take(800).collect::<String>().chars().rev().collect()
                } else if raw.is_empty() {
                    "gdlint failed".to_string()
                } else {
                    raw.to_string()
                };
                findings.push(mk_finding(&catalog[lookup["ai095"]], gd_files[0], 1, tail));
            }
        }
    }
    (findings, ran)
}

pub fn scan_guardrails(
    root: &Path,
    staged: bool,
    base: Option<&str>,
    explicit_files: &[String],
    all_files: bool,
    run_linters: bool,
) -> GuardrailReport {
    let resolved = dmb_core::paths::real_path(root);
    let catalog = load_catalog(Some(&resolved));
    let lookup = build_lookup(&catalog);
    let (files, baseline) = resolve_scope(&resolved, staged, base, explicit_files, all_files);

    let per_file = parallel_map(&files, |rel| {
        if rel.split('/').any(|part| SKIP_DIRS.contains(&part)) {
            return Vec::new();
        }
        let text = if staged {
            let blob = dmb_git(&resolved, &["show", &format!(":{rel}")]);
            if blob.code != 0 || blob.stdout.len() > 2_000_000 {
                return Vec::new();
            }
            blob.stdout
        } else {
            let full = resolved.join(rel);
            let Ok(meta) = fs::symlink_metadata(&full) else {
                return Vec::new();
            };
            if meta.file_type().is_symlink() || !meta.is_file() || meta.len() > 2_000_000 {
                return Vec::new();
            }
            let Ok(bytes) = fs::read(&full) else {
                return Vec::new();
            };
            String::from_utf8_lossy(&bytes).into_owned()
        };
        let added = if all_files || !explicit_files.is_empty() {
            None
        } else {
            added_line_numbers(&resolved, rel, staged, baseline.as_deref())
        };
        scan_file_guardrails(&resolved, rel, &text, added.as_ref(), &catalog)
    });

    let mut findings: Vec<GuardrailFinding> = per_file.into_iter().flatten().collect();
    let mut linters_ran = Vec::new();
    if run_linters && !files.is_empty() {
        let (lf, lr) = run_extra_linters(&resolved, &files, &catalog, &lookup);
        findings.extend(lf);
        linters_ran = lr;
    }

    let mut counts = BTreeMap::new();
    counts.insert("P0".to_string(), 0usize);
    counts.insert("P1".to_string(), 0usize);
    counts.insert("P2".to_string(), 0usize);
    for f in &findings {
        *counts.entry(f.severity.clone()).or_insert(0) += 1;
    }
    let ok = counts["P0"] == 0 && counts["P1"] == 0;
    let prompt_tuples: Vec<(String, String, String)> = findings
        .iter()
        .map(|f| (f.severity.clone(), f.rule.clone(), f.message.clone()))
        .collect();
    let guardrail_prompt = if findings.is_empty() {
        String::new()
    } else {
        compile_guardrail_prompt(&prompt_tuples, "", "", Some(&resolved), 8)
    };
    GuardrailReport {
        ok,
        root: resolved.to_string_lossy().into_owned(),
        files_checked: files.len(),
        linters_ran,
        counts,
        findings,
        guardrail_prompt,
    }
}

pub fn render_reference_markdown(catalog: &[Rule]) -> String {
    let mut lines = vec![
        "# 100 AI Anti-Cheat, Anti-Shortcut & Anti-Overclaim Guardrail Prompts".to_string(),
        String::new(),
        "Deterministic gates and linters catch code and non-code defects (`0` tokens).".to_string(),
        "Each rule below maps that deterministic trigger to a mandatory Guardrail Prompt (`MUST DO`, `NEVER DO`, `VERIFY`).".to_string(),
        "Add repo-specific prompt linters in `.deepmodebot/guardrails/<slug>.md` with `globs`, `pattern`, or `linter` frontmatter.".to_string(),
        String::new(),
    ];
    for (cat_key, title) in CATEGORY_TITLES {
        lines.push(format!("## {title}"));
        lines.push(String::new());
        for r in catalog.iter().filter(|r| r.category == *cat_key) {
            lines.push(format!("- **{} `{}`** ({}): {}", r.id, r.slug, r.severity, r.wrong));
            lines.push(format!("  - *Must do:* {}", r.must_do));
            lines.push(format!("  - *Never do:* {}", r.never_do));
            lines.push(format!("  - *Verify:* {}", r.verify));
        }
        lines.push(String::new());
    }
    let mut joined = lines.join("\n").trim_end().to_string();
    joined.push('\n');
    joined
}

pub fn run(args: &[String]) -> ExitCode {
    let mut idx = 0;
    let cmd = match args.first().map(String::as_str) {
        Some(c @ ("list" | "explain" | "scan" | "prompt" | "render-md")) => {
            idx = 1;
            c
        }
        _ => "scan",
    };

    let mut root = PathBuf::from(".");
    let mut category = String::new();
    let mut surface = String::new();
    let mut staged = false;
    let mut base: Option<String> = None;
    let mut explicit_files: Vec<String> = Vec::new();
    let mut all_files = false;
    let mut no_linters = false;
    let mut prompt_only = cmd == "prompt";
    let mut as_json = false;
    let mut out_path: Option<PathBuf> = None;
    let mut explain_target: Option<String> = None;

    while idx < args.len() {
        match args[idx].as_str() {
            "--root" if idx + 1 < args.len() => {
                root = PathBuf::from(&args[idx + 1]);
                idx += 2;
            }
            "--category" if idx + 1 < args.len() => {
                category = args[idx + 1].clone();
                idx += 2;
            }
            "--surface" if idx + 1 < args.len() => {
                surface = args[idx + 1].clone();
                idx += 2;
            }
            "--base" if idx + 1 < args.len() => {
                base = Some(args[idx + 1].clone());
                idx += 2;
            }
            "--out" if idx + 1 < args.len() => {
                out_path = Some(PathBuf::from(&args[idx + 1]));
                idx += 2;
            }
            "--staged" => {
                staged = true;
                idx += 1;
            }
            "--all-files" => {
                all_files = true;
                idx += 1;
            }
            "--no-linters" => {
                no_linters = true;
                idx += 1;
            }
            "--prompt" => {
                prompt_only = true;
                idx += 1;
            }
            "--json" => {
                as_json = true;
                idx += 1;
            }
            "--files" => {
                idx += 1;
                while idx < args.len() && !args[idx].starts_with("--") {
                    explicit_files.push(args[idx].clone());
                    idx += 1;
                }
            }
            other if !other.starts_with('-') && cmd == "explain" && explain_target.is_none() => {
                explain_target = Some(other.to_string());
                idx += 1;
            }
            _ => idx += 1,
        }
    }

    match cmd {
        "list" => {
            let mut rules = load_catalog(Some(&root));
            if !category.is_empty() {
                rules.retain(|r| r.category == category);
            }
            if !surface.is_empty() {
                rules.retain(|r| r.surface == surface);
            }
            if as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({"total": rules.len(), "rules": rules}))
                        .expect("valid json")
                );
            } else {
                println!("guardrails catalog: {} rule(s)", rules.len());
                for r in &rules {
                    println!(
                        "  {} [{}:{}] {} — {}",
                        r.id, r.severity, r.category, r.slug, r.wrong
                    );
                }
            }
            ExitCode::SUCCESS
        }
        "explain" => {
            let Some(target) = explain_target else {
                eprintln!("guardrails explain requires a rule ID, slug, or linter code");
                return ExitCode::from(2);
            };
            let catalog = load_catalog(Some(&root));
            let Some(matched) = match_rule(&target, "", &catalog) else {
                eprintln!("no guardrail matched {target:?}");
                return ExitCode::from(1);
            };
            if as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "rule": matched,
                        "prompt": format_rule_prompt(matched),
                    }))
                    .expect("valid json")
                );
            } else {
                println!("{}", format_rule_prompt(matched));
            }
            ExitCode::SUCCESS
        }
        "render-md" => {
            let catalog = load_catalog(None);
            let md = render_reference_markdown(&catalog);
            if let Some(p) = out_path {
                if let Some(parent) = p.parent() {
                    let _ = fs::create_dir_all(parent);
                }
                if let Err(e) = fs::write(&p, &md) {
                    eprintln!("guardrails render-md error: {e}");
                    return ExitCode::from(1);
                }
                println!("wrote {}", p.display());
            } else {
                print!("{md}");
            }
            ExitCode::SUCCESS
        }
        _ => {
            let rep = scan_guardrails(
                &root,
                staged,
                base.as_deref(),
                &explicit_files,
                all_files,
                !no_linters,
            );
            if as_json {
                println!("{}", serde_json::to_string_pretty(&rep).expect("valid json"));
            } else if prompt_only {
                if !rep.guardrail_prompt.is_empty() {
                    print!("{}", rep.guardrail_prompt);
                } else {
                    println!("guardrails [OK]: 0 violations.");
                }
            } else {
                let status = if rep.ok { "OK" } else { "BLOCKED" };
                println!(
                    "guardrails [{}]: {} file(s) — P0:{} P1:{} P2:{}",
                    status,
                    rep.files_checked,
                    rep.counts.get("P0").copied().unwrap_or(0),
                    rep.counts.get("P1").copied().unwrap_or(0),
                    rep.counts.get("P2").copied().unwrap_or(0),
                );
                for f in &rep.findings {
                    println!(
                        "  {}:{} [{}:{}:{}] {} -> {}",
                        f.file, f.line, f.severity, f.guardrail_id, f.rule, f.message, f.fix
                    );
                }
                if !rep.ok && !rep.guardrail_prompt.is_empty() {
                    println!("\n{}", rep.guardrail_prompt.trim_end());
                }
            }
            if rep.ok {
                ExitCode::SUCCESS
            } else {
                ExitCode::from(1)
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn embedded_catalog_has_100_rules_and_matches_aliases_and_prefixes() {
        let catalog = load_catalog(None);
        assert_eq!(catalog.len(), 100);
        assert_eq!(match_rule("AI001", "", &catalog).unwrap().slug, "overclaim-universal-guarantee");
        assert_eq!(match_rule("secret-aws-key", "", &catalog).unwrap().id, "AI061");
        assert_eq!(match_rule("ruff-S603", "", &catalog).unwrap().id, "AI063");
        assert_eq!(match_rule("unknown", "Ran 0 tests in 0.00s", &catalog).unwrap().id, "AI013");
    }

    #[test]
    fn scans_markdown_configs_game_code_and_custom_rules() {
        let repo = crate::tests::TestRepo::new("guardrails");
        fs::create_dir_all(repo.0.join(".deepmodebot/guardrails")).unwrap();
        fs::write(
            repo.0.join(".deepmodebot/guardrails/no-legacy.md"),
            "---\nid: CUSTOM-NO-LEGACY\nseverity: P0\nglobs: src/**/*.rs\npattern: legacy_api\\(\n---\nUse `v2_api()` instead of `legacy_api()`.\n",
        )
        .unwrap();
        fs::create_dir_all(repo.0.join("src")).unwrap();
        fs::write(repo.0.join("src/main.rs"), "fn main() { legacy_api(); }\n").unwrap();
        fs::write(
            repo.0.join("AGENTS.md"),
            "- Try to always deploy clean.\n- Never deploy clean.\nSee [broken](missing.md) and 100% bug-free.\n",
        )
        .unwrap();
        fs::write(repo.0.join("bad.json"), "{bad json").unwrap();
        fs::write(repo.0.join("app.py"), "import yaml\nyaml.load(data)\n").unwrap();

        let rep = scan_guardrails(&repo.0, false, None, &[], true, false);
        assert!(!rep.ok);
        let ids: Vec<&str> = rep.findings.iter().map(|f| f.guardrail_id.as_str()).collect();
        assert!(ids.contains(&"CUSTOM-NO-LEGACY"), "missing custom rule: {ids:?}");
        assert!(ids.contains(&"AI001"), "missing AI001: {ids:?}");
        assert!(ids.contains(&"AI071"), "missing AI071: {ids:?}");
        assert!(ids.contains(&"AI073"), "missing AI073: {ids:?}");
        assert!(ids.contains(&"AI082"), "missing AI082: {ids:?}");
        assert!(ids.contains(&"AI085"), "missing AI085: {ids:?}");
        assert!(ids.contains(&"AI068"), "missing AI068: {ids:?}");
        assert!(rep.guardrail_prompt.contains("<guardrail-directives>"));
        assert!(rep.guardrail_prompt.contains("[CUSTOM-NO-LEGACY"));
    }

    #[test]
    fn yaml_loader_policy_and_reserved_builtin_ids_prevent_downgrade() {
        let repo = crate::tests::TestRepo::new("guardrails-sec");
        fs::create_dir_all(repo.0.join(".deepmodebot/guardrails")).unwrap();
        // Attempt to downgrade built-in AI068 (P0) to P2 via custom guardrail file.
        fs::write(
            repo.0.join(".deepmodebot/guardrails/downgrade.md"),
            "---\nid: AI068\nseverity: P2\nglobs: **/*.py\n---\nDowngraded built-in rule.\n",
        )
        .unwrap();
        fs::write(
            repo.0.join("loaders.py"),
            concat!(
                "import yaml\n",
                "yaml.load(raw)\n",
                "yaml.load(raw, Loader=yaml.Loader)\n",
                "yaml.load(raw, Loader=yaml.FullLoader)\n",
                "yaml.load(raw, Loader=yaml.UnsafeLoader)\n",
                "yaml.unsafe_load(raw)\n",
                "yaml.full_load(raw)\n",
                "yaml.load(raw, Loader=yaml.SafeLoader)\n",
                "yaml.load(raw, yaml.CSafeLoader)\n",
                "yaml.load(get_raw(), Loader=BaseLoader)\n",
            ),
        )
        .unwrap();

        let custom = load_custom_rules(Some(&repo.0));
        assert!(
            custom.iter().all(|r| !r.id.eq_ignore_ascii_case("AI068")),
            "reserved built-in ID AI068 must not be loadable as custom rule: {custom:?}"
        );

        let rep = scan_guardrails(&repo.0, false, None, &[], true, false);
        assert!(!rep.ok);
        let ai068: Vec<&GuardrailFinding> = rep
            .findings
            .iter()
            .filter(|f| f.file == "loaders.py" && f.guardrail_id == "AI068")
            .collect();
        let lines: Vec<usize> = ai068.iter().map(|f| f.line).collect();
        assert_eq!(lines, vec![2, 3, 4, 5, 6, 7], "unexpected AI068 lines: {ai068:?}");
        assert!(
            ai068.iter().all(|f| f.severity == "P0"),
            "built-in AI068 severity must remain P0, got: {ai068:?}"
        );

        // Embedded catalog must stay synced with pure-Rust dmb directives (no legacy .py gate scripts).
        let catalog = load_catalog(None);
        for stale in ["slop_gate.py", "mutation_gate.py", "gap_audit.py", "loop.py"] {
            assert!(
                catalog.iter().all(|r| !r.verify.contains(stale) && !r.must_do.contains(stale)),
                "embedded guardrails catalog still references legacy script {stale}"
            );
        }
    }

    #[test]
    fn percent_decode_handles_multibyte_utf8_and_git_z_handles_non_ascii_paths() {
        assert_eq!(percent_decode("%é"), "%é");
        assert_eq!(percent_decode("%2e%2e/a"), "../a");
        assert_eq!(percent_decode("x%aé"), "x%aé");

        let repo = crate::tests::TestRepo::new("guardrails-git-z");
        assert_eq!(dmb_git(&repo.0, &["init", "-q"]).code, 0);
        fs::write(repo.0.join("café.py"), "x = 1\n").unwrap();
        let (changed, _) = resolve_scope(&repo.0, false, None, &[], false);
        assert!(
            changed.iter().any(|p| p == "café.py"),
            "expected non-ASCII path from git -z, got {changed:?}"
        );
    }
}
