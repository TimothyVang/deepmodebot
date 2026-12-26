use crate::autoroute::{
    has_minimal_opt_out, is_hardcore_system, is_sensitive_prompt, FLEXIBLE_SIZE_MODES,
    READ_ONLY_MODES,
};
use crate::cli::{
    is_git_root_or_worktree, is_symlink_or_junction, next_val, norm_posix, read_stdin_to_string,
    reject_unsafe_root, run_git,
};
use crate::seeds::{analyze_seeds, mask_seeds, Seed, SeedAnalysis};
use crate::self_grill::{
    comment_body, ext_of, inspect_diff, is_test_path, match_workaround_smell, BACKEND_EXTS,
    CODE_EXTS, JS_TS_SMELL_EXTS,
};
use crate::tournament::classify_prompt;
use dmb_core::walk::{walk_files, SKIP_DIRS};
use dmb_gate_gap::scan_repo_gaps;
use dmb_gate_rules::perf::scan_text as perf_scan_text;
use regex::Regex;
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const AUX_SURFACE_PREFIXES: &[&str] = &[
    "docs/assets/",
    "docs/evidence/",
    "docs/research/",
    "examples/",
    "evals/",
    "trending/",
];

const UI_ONLY_SMELL_EXTS: &[&str] = &["tsx", "jsx", "vue", "svelte"];

struct PromptRegexes {
    strip_slash_deep: Regex,
    word_tokens: Regex,
    no_clarify_override: Regex,
    concrete_target: Regex,
    vague_goal: Regex,
    human_fork: Regex,
    irreversible_gate: Regex,
    unchecked_task: Regex,
    agent_sdk: Regex,
    http_route: Regex,
    resilience: Regex,
    oracle_hint: Regex,
    gap_overclaim_hint: Regex,
    typo_fragment: Regex,
    optional_hardcore: Regex,
    leading_optional_hardcore: Regex,
    inline_optional_hardcore: Regex,
    word_compound_split: Regex,
    backend_signal: Regex,
    backtick_span: Regex,
    list_prefix: Regex,
    lead_num_prefix: Regex,
    numbered_one: Regex,
    fence_open: Regex,
    keep_100_scope: Regex,
    negated_overclaim: Regex,
    overclaim_universal: Regex,
    never_fails: Regex,
    never_fails_safe_suffix: Regex,
    overclaim_unbounded: Regex,
    overclaim_unbacked: Regex,
    md_link: Regex,
    uri_scheme: Regex,
    debt_marker: Regex,
    defect_word: Regex,
    import_py: Regex,
    require_js: Regex,
    from_js: Regex,
    quoted_code_file: Regex,
    from_import_py: Regex,
}

fn rx() -> &'static PromptRegexes {
    static RE: OnceLock<PromptRegexes> = OnceLock::new();
    RE.get_or_init(|| PromptRegexes {
        strip_slash_deep: Regex::new(
            r"(?i)^\s*(?:/(?:deepmodebot:)?deep\b|\$deepmodebot:(?:deepmodebot|deep)\b)\s*",
        ).expect("valid regex"),
        word_tokens: Regex::new(r"[A-Za-z0-9_]+").expect("valid regex"),
        no_clarify_override: Regex::new(
            r"(?i)\b(?:don'?t\s+ask|no\s+questions|just\s+do\s+it|do\s+everything\s+on\s+your\s+own|autonomous(?:ly)?|decide\s+yourself)\b",
        ).expect("valid regex"),
        concrete_target: Regex::new(
            r"(?i)(?:[A-Za-z0-9_./\\-]+\.(?:py|ts|tsx|js|jsx|mjs|cjs|rs|go|luau|lean|tla|md|json|yml|yaml|toml|sql|sh)\b|https?://\S+|\borgs/[A-Za-z0-9_.-]+|#\d+\b|\bPR\s*#?\d+\b|`[^`]+`|\b(?:postgres|sqlite|redis|stripe|oauth|jwt|cloudflare|vercel|workers|nextjs|react|tailwind|rust|golang|dmb-gate|dmb-net|gap_audit|slop_gate)\b)",
        ).expect("valid regex"),
        vague_goal: Regex::new(
            r"(?i)^(?:please\s+|plz\s+|can\s+you\s+)?(?:improve|fix|upgrade|clean(?:\s+up)?|refactor|build|make|update|check|help(?:\s+with)?)(?:\s+(?:it|this|things|stuff|everything|something|the\s+(?:app|repo|code|project|system)|an?\s+(?:app|tool|website|saas)))?(?:\s+(?:better|faster|cleaner|good|now|please|plz))*[?!.]*$",
        ).expect("valid regex"),
        human_fork: Regex::new(
            r"(?i)\b(?:not\s+sure\s+(?:whether|if)|should\s+(?:i|we)\b[^?!.]{1,80}\bor\b|either\b[^?!.]{1,60}\bor\b.*\bwhich\b)\b",
        ).expect("valid regex"),
        irreversible_gate: Regex::new(
            r"(?i)\b(?:deploy\s+to\s+prod(?:uction)?|publish\s+(?:to\s+)?(?:npm|pypi|crates)|drop\s+table|delete\s+prod(?:uction)?|force[- ]push)\b",
        ).expect("valid regex"),
        unchecked_task: Regex::new(r"^\s*[-*]\s+\[\s\]\s+(.{6,200})$").expect("valid regex"),
        agent_sdk: Regex::new(
            r"\b(?:openai|anthropic|@google/genai|langchain|langgraph|@modelcontextprotocol|generateText|streamText|McpServer)\b",
        ).expect("valid regex"),
        http_route: Regex::new(
            r"\b(?:FastAPI|APIRouter|Hono|express\s*\(|axum::Router|NextResponse|createServer)\b|@(?:app|router)\.(?:post|put|delete|patch)\b",
        ).expect("valid regex"),
        resilience: Regex::new(
            r"(?i)\b(?:idempoten|rate[_-]?limit|ratelimit|zod|pydantic|BaseModel|AbortSignal\.timeout|retry)\b",
        ).expect("valid regex"),
        oracle_hint: Regex::new(
            r"(?i)\b(?:unittest|pytest|vitest|jest|playwright|cypress|npm\s+test|cargo\s+test|go\s+test|failing\s+test|regression\s+test|verify\s+on|prove\s+(?:it|on)|benchmark|eval|exit\s+0|screenshot|repro|assert)\b",
        ).expect("valid regex"),
        gap_overclaim_hint: Regex::new(
            r"(?i)\b(?:overclaim|overclaims|gaps?|blind\s*spots?|unverified|false\s+positive|audit\s+claims)\b",
        ).expect("valid regex"),
        typo_fragment: Regex::new(
            r"(?i)\b(?:naetc|als[oy]|wehres|revuew|optimzie|misintepet|plz|pls|idk|w/e|etc|stuff|things)\b",
        ).expect("valid regex"),
        optional_hardcore: Regex::new(
            r"(?i)(?:\(\s*optional\s+hardcore(?:\s+mode)?[^)]*\)|\boptional\s+hardcore(?:\s+mode)?\b|\bbonus\s+(?:hardcore|tier|goal)\b|\bbasic\s+mvp\b|\bsimple\s+placeholder\b|\bquick\s+hack\b|\bstub\s+for\s+now\b|\bminimal\s+toy\b)",
        ).expect("valid regex"),
        leading_optional_hardcore: Regex::new(
            "(?i)^(?:\\(\\s*optional\\s+hardcore(?:\\s+mode)?\\s*\\)|optional\\s+hardcore(?:\\s+mode)?\\b|bonus(?:\\s+hardcore)?(?:\\s+tier)?\\b)\\s*[:\\-\u{2013}\u{2014}]?\\s*",
        ).expect("valid regex"),
        inline_optional_hardcore: Regex::new(
            "(?i)\\(\\s*optional\\s+hardcore(?:\\s+mode)?(?:\\s*[:\\-\u{2013}\u{2014}]\\s*([^)]+))?\\s*\\)",
        ).expect("valid regex"),
        word_compound_split: Regex::new(r"(?i)\s+(?:and\s+also|also|as\s+well\s+as)\s+").expect("valid regex"),
        backend_signal: Regex::new(
            r"(?i)\b(?:backend|server|endpoint|route|api|fastapi|starlette|express|axum|tokio|go|postgres|sqlite|mysql|database|sql|query|queries|orm|prisma|drizzle|sqlalchemy|pgx|asyncpg|npgsql|n\+1|pagination|cursor|pool|latency|p9[59]|throughput|rps|cache|redis|serialization|orjson|gzip|simd|memory\s+layout)\b",
        ).expect("valid regex"),
        backtick_span: Regex::new(r"`[^`]+`").expect("valid regex"),
        list_prefix: Regex::new(r"(?m)^\s*(?:\d+[.)]|[-*])\s+").expect("valid regex"),
        lead_num_prefix: Regex::new(r"^\d+[.)]\s+").expect("valid regex"),
        numbered_one: Regex::new(r"(?:^|\s)1[.)]\s").expect("valid regex"),
        fence_open: Regex::new(r"^(`{3,}|~{3,})").expect("valid regex"),
        keep_100_scope: Regex::new(r"(?i)\bkeep\s+100%\s+of\s+scope\b|\b100%\s+vs\b").expect("valid regex"),
        negated_overclaim: Regex::new(
            r"(?i)\b(?:never\s+(?:claim|say|assert|promise|report|ship)|do\s+not\s+claim|ban(?:s|ned|ning)?|forbid(?:s|den)?|avoid|flag(?:s|ged)?|reject(?:s|ed)?|overclaim|anti[- ]overclaim)\b",
        ).expect("valid regex"),
        overclaim_universal: Regex::new(
            r"(?i)\b100%\s+(?:accurate|accuracy|reliable|reliability|uptime|bug[- ]free|error[- ]free|pass(?:ing)?|secure|safe|guaranteed|working)\b|\b(?:accuracy|uptime|reliability|success\s+rate)\s*(?:of|is|=|:)\s*100%(?:$|[^A-Za-z0-9_])|\b(?:always\s+works|zero\s+(?:bugs|errors|failures)|guaranteed\s+to|completely\s+bug[- ]free)\b",
        ).expect("valid regex"),
        never_fails: Regex::new(r"(?i)\bnever\s+fails\b").expect("valid regex"),
        never_fails_safe_suffix: Regex::new(r"(?i)^\s+(?:open|closed|silently|fast)\b").expect("valid regex"),
        overclaim_unbounded: Regex::new(
            r"(?i)\b(?:supports?\s+all|handles?\s+every|works?\s+everywhere|fully\s+automated|production[- ]ready)\b",
        ).expect("valid regex"),
        overclaim_unbacked: Regex::new(
            r"(?i)\b(?:all\s+tests\s+pass|every\s+check\s+passes|fully\s+verified)\b",
        ).expect("valid regex"),
        md_link: Regex::new(r"\[[^\]]+\]\((<[^>]+>|[^)\s]+)\)").expect("valid regex"),
        uri_scheme: Regex::new(r"^[a-zA-Z][a-zA-Z0-9+.-]*://").expect("valid regex"),
        debt_marker: Regex::new(r"\b(TODO|FIXME|HACK|XXX)\b[:\s]*(.*)").expect("valid regex"),
        defect_word: Regex::new(r"(?i)\b(?:bug|broken|crash|error|fail|failing|fix|regression|leak|hang)\b").expect("valid regex"),
        import_py: Regex::new(r"(?m)^\s*(?:from|import)\s+([A-Za-z0-9_.]+)").expect("valid regex"),
        require_js: Regex::new(r#"\brequire\(\s*['"]([^'"]+)['"]\s*\)"#).expect("valid regex"),
        from_js: Regex::new(r#"\bfrom\s+['"]([^'"]+)['"]"#).expect("valid regex"),
        quoted_code_file: Regex::new(r#"['"]([A-Za-z0-9_./\\-]+\.(?:py|ts|tsx|js|jsx|mjs|cjs|go|rs|cs))['"]"#).expect("valid regex"),
        from_import_py: Regex::new(r"(?m)^\s*from\s+([A-Za-z0-9_.]+)\s+import\s+([A-Za-z0-9_,\s]+)").expect("valid regex"),
    })
}

pub fn analyze_ambiguity(raw_prompt: &str, _root: Option<&Path>) -> Value {
    let r = rx();
    let stripped = r.strip_slash_deep.replace(raw_prompt, "");
    let cleaned = stripped.split_whitespace().collect::<Vec<_>>().join(" ");
    let mut signals: Vec<&str> = Vec::new();
    let mut questions: Vec<Value> = Vec::new();

    if !cleaned.is_empty() && !r.no_clarify_override.is_match(&cleaned) {
        let has_anchor = r.concrete_target.is_match(&cleaned);
        let word_count = r.word_tokens.find_iter(&cleaned).count();
        if !has_anchor && (word_count <= 4 || r.vague_goal.is_match(&cleaned)) {
            signals.push("underspecified_scope");
            questions.push(json!({
                "question": "What outcome should /deep prioritize in this run?",
                "options": [
                    "(Recommended) Full repo gap, drift & bug audit followed by Hardcore Mode fixes and verification",
                    "Build a new end-to-end feature or subsystem (specify target workflow)",
                    "Optimize performance, reliability, and test coverage across core modules",
                ],
            }));
        }
        if r.human_fork.is_match(&cleaned) {
            signals.push("explicit_human_choice_fork");
            questions.push(json!({
                "question": "Which direction should /deep lock in before full-scope execution?",
                "options": [
                    "(Recommended) Prototype/benchmark the leading first-principles architecture and ship the winner",
                    "Keep the smallest backwards-compatible change in the existing module layout",
                ],
            }));
        }
        if r.irreversible_gate.is_match(&cleaned) {
            signals.push("irreversible_or_external_action");
            questions.push(json!({
                "question": "This prompt touches an external/irreversible boundary; how far should /deep proceed?",
                "options": [
                    "(Recommended) Build, test, and prove everything locally/on a branch, pausing right before external publish/deploy",
                    "Execute the external publish/deploy step in this run as well",
                ],
            }));
        }
    }

    let needs = !signals.is_empty();
    json!({
        "needs_clarification": needs,
        "signals": signals,
        "max_rounds": if needs { 1 } else { 0 },
        "never_ask_repo_or_doc_facts": true,
        "headless_fallback": "select_recommended_and_log",
        "harness_question_tools": {
            "agy": "ask_question",
            "claude": "AskUserQuestion",
            "omp": "ask",
            "codex": "request_user_input",
        },
        "questions": questions.into_iter().take(3).collect::<Vec<_>>(),
    })
}

fn has_verify_skills(root: &Path) -> Vec<String> {
    let mut found = Vec::new();
    for base in [".omp/skills", ".claude/skills", ".agents/skills"] {
        let d = root.join(base);
        if let Ok(rd) = fs::read_dir(&d) {
            let mut dirs: Vec<PathBuf> = rd
                .flatten()
                .map(|e| e.path())
                .filter(|p| {
                    p.is_dir()
                        && p.file_name()
                            .and_then(|n| n.to_str())
                            .map(|s| s.starts_with("verify-"))
                            .unwrap_or(false)
                        && p.join("SKILL.md").is_file()
                })
                .collect();
            dirs.sort();
            for dir in dirs {
                found.push(norm_posix(&dir.join("SKILL.md"), root));
            }
        }
    }
    found
}

fn split_outside_code(text: &str) -> Vec<String> {
    let r = rx();
    let mut spans: Vec<String> = Vec::new();
    let masked_ticks = r
        .backtick_span
        .replace_all(text, |caps: &regex::Captures| {
            let idx = spans.len();
            spans.push(caps[0].to_string());
            format!("\u{0000}SPAN{idx}\u{0000}")
        })
        .into_owned();

    let mut masked = String::with_capacity(masked_ticks.len());
    let mut paren_depth = 0usize;
    let mut cur_paren = String::new();
    for ch in masked_ticks.chars() {
        if ch == '(' {
            paren_depth += 1;
            cur_paren.push(ch);
        } else if ch == ')' && paren_depth > 0 {
            cur_paren.push(ch);
            paren_depth -= 1;
            if paren_depth == 0 {
                let idx = spans.len();
                spans.push(std::mem::take(&mut cur_paren));
                masked.push_str(&format!("\u{0000}SPAN{idx}\u{0000}"));
            }
        } else if paren_depth > 0 {
            cur_paren.push(ch);
        } else if ch == ';' {
            masked.push('\u{001f}');
        } else {
            masked.push(ch);
        }
    }
    if !cur_paren.is_empty() {
        masked.push_str(&cur_paren);
    }

    let restore_re = Regex::new(r"\x00SPAN(\d+)\x00").expect("valid regex");
    let restore = |chunk: &str| -> String {
        let mut out = chunk.to_string();
        for _ in 0..3 {
            if !out.contains("\u{0000}SPAN") {
                break;
            }
            out = restore_re
                .replace_all(&out, |caps: &regex::Captures| {
                    let idx: usize = caps[1].parse().unwrap_or(0);
                    spans.get(idx).cloned().unwrap_or_default()
                })
                .into_owned();
        }
        out.trim().to_string()
    };

    let mut chunks = Vec::new();
    for semi_part in masked.split('\u{001f}') {
        let s = semi_part.trim();
        if s.is_empty() {
            continue;
        }
        for part in r.word_compound_split.split(s) {
            let restored = restore(part);
            if !restored.is_empty() {
                chunks.push(restored);
            }
        }
    }
    chunks
}

const SENTENCE_ABBREVIATIONS: &[&str] = &[
    "e.g", "i.e", "eg", "ie", "etc", "vs", "cf", "approx", "fig", "no", "mr", "mrs", "ms", "dr", "st",
];
const CONTEXT_SENTENCE_LEADS: &[&str] = &[
    "it", "its", "it's", "this", "that", "these", "those", "they", "which", "because", "since",
];
const COURTESY_SENTENCES: &[&str] = &["thanks", "thank you", "thx", "ty", "please", "pls"];
const CLOSING_QUOTES: &[char] = &['"', '\'', '\u{201d}', '\u{2019}', '\u{bb}'];

fn ends_with_abbreviation(head: &str) -> bool {
    let word = head
        .rsplit(char::is_whitespace)
        .next()
        .unwrap_or_default()
        .trim_start_matches(|c: char| !c.is_alphanumeric())
        .to_ascii_lowercase();
    SENTENCE_ABBREVIATIONS.contains(&word.as_str())
}

fn sentence_end(
    paragraph: &str,
    start: usize,
    (idx, ch): (usize, char),
    chars: &mut std::iter::Peekable<std::str::CharIndices<'_>>,
) -> Option<usize> {
    let mut end = idx + ch.len_utf8();
    while let Some((quote_idx, quote)) = chars.next_if(|(_, c)| CLOSING_QUOTES.contains(c)) {
        end = quote_idx + quote.len_utf8();
    }
    let boundary = chars.peek().is_none_or(|(_, next)| next.is_whitespace());
    (boundary && !ends_with_abbreviation(&paragraph[start..idx])).then_some(end)
}

fn split_sentences(paragraph: &str) -> Vec<String> {
    let mut sentences = Vec::new();
    let mut start = 0;
    let mut in_ticks = false;
    let mut parens = 0usize;
    let mut chars = paragraph.char_indices().peekable();
    while let Some((idx, ch)) = chars.next() {
        match ch {
            '`' => in_ticks = !in_ticks,
            '(' if !in_ticks => parens += 1,
            ')' if !in_ticks && parens > 0 => parens -= 1,
            '.' | '!' | '?' if !in_ticks && parens == 0 => {
                if let Some(end) = sentence_end(paragraph, start, (idx, ch), &mut chars) {
                    sentences.push(paragraph[start..end].trim().to_string());
                    start = end;
                }
            }
            _ => {}
        }
    }
    let tail = paragraph[start..].trim();
    if !tail.is_empty() {
        sentences.push(tail.to_string());
    }
    sentences
}

/// One entry per ask in unnumbered prose: paragraphs and sentence ends separate asks,
/// sentences that lean on the previous one (`It crashes…`, `This started…`) stay with it,
/// and bare courtesies carry no scope.
fn prose_asks(text: &str) -> Vec<String> {
    let mut asks: Vec<String> = Vec::new();
    let mut paragraph = String::new();
    let mut lines = text.lines().peekable();
    while let Some(line) = lines.next() {
        if !line.trim().is_empty() {
            if !paragraph.is_empty() {
                paragraph.push(' ');
            }
            paragraph.push_str(line.trim());
        }
        let paragraph_ends = line.trim().is_empty() || lines.peek().is_none();
        if !paragraph_ends || paragraph.is_empty() {
            continue;
        }
        let collapsed = paragraph.split_whitespace().collect::<Vec<_>>().join(" ");
        paragraph.clear();
        let paragraph_start = asks.len();
        for sentence in split_sentences(&collapsed) {
            let bare = sentence
                .trim_end_matches(['.', '!', '?'])
                .trim()
                .to_ascii_lowercase();
            if COURTESY_SENTENCES.contains(&bare.as_str()) {
                continue;
            }
            let lead = bare
                .split_whitespace()
                .next()
                .unwrap_or_default()
                .trim_matches(|c: char| !c.is_alphanumeric() && c != '\'');
            let continues_paragraph = asks.len() > paragraph_start;
            match asks.last_mut() {
                Some(previous) if continues_paragraph && CONTEXT_SENTENCE_LEADS.contains(&lead) => {
                    previous.push(' ');
                    previous.push_str(&sentence);
                }
                _ => asks.push(sentence),
            }
        }
    }
    asks
}

fn prose_parts(text: &str, split_prose_sentences: bool) -> Vec<String> {
    let asks = if split_prose_sentences {
        prose_asks(text)
    } else {
        vec![text.split_whitespace().collect::<Vec<_>>().join(" ")]
    };
    asks.iter().flat_map(|ask| split_outside_code(ask)).collect()
}

fn extract_deliverables(raw_prompt: &str, split_prose_sentences: bool) -> Vec<String> {
    let text = raw_prompt.trim();
    if text.is_empty() {
        return Vec::new();
    }
    let r = rx();
    let mut raw_parts: Vec<String> = Vec::new();
    if r.list_prefix.is_match(text) {
        let mut blocks: Vec<String> = Vec::new();
        let mut current = String::new();
        let mut first = true;
        for line in text.lines() {
            if let Some(m) = r.list_prefix.find(line) {
                let prev = current.split_whitespace().collect::<Vec<_>>().join(" ");
                if first {
                    if !prev.is_empty() && !prev.ends_with(':') {
                        blocks.push(prev);
                    }
                    first = false;
                } else if !prev.is_empty() {
                    blocks.push(prev);
                }
                current = line[m.end()..].to_string();
            } else {
                if !current.is_empty() {
                    current.push(' ');
                }
                current.push_str(line.trim());
            }
        }
        let last = current.split_whitespace().collect::<Vec<_>>().join(" ");
        if !last.is_empty() {
            blocks.push(last);
        }
        for block in blocks {
            raw_parts.extend(split_outside_code(&block));
        }
    } else {
        raw_parts.extend(prose_parts(text, split_prose_sentences));
    }

    let mut deduped: Vec<String> = Vec::new();
    let mut seen: HashSet<String> = HashSet::new();
    for rp in raw_parts {
        let part = r
            .lead_num_prefix
            .replace(&rp, "")
            .trim_matches(|c: char| c.is_whitespace() || matches!(c, ',' | ';' | '.' | '-'))
            .to_string();
        if part.len() < 3 {
            continue;
        }
        if seen.insert(part.to_ascii_lowercase()) {
            deduped.push(part);
        }
    }
    if deduped.is_empty() {
        vec![text.split_whitespace().collect::<Vec<_>>().join(" ")]
    } else {
        deduped
    }
}

fn promote_optional_hardcore_item(item: &str) -> (String, bool) {
    let r = rx();
    if r.leading_optional_hardcore.is_match(item) {
        let stripped = r
            .leading_optional_hardcore
            .replace(item, "")
            .trim()
            .to_string();
        let body = if stripped.is_empty() {
            item.to_string()
        } else {
            stripped
        };
        return (format!("[Hardcore mandatory] {body}"), true);
    }
    if let Some(caps) = r.inline_optional_hardcore.captures(item) {
        let inner = caps
            .get(1)
            .map(|m| m.as_str().trim())
            .unwrap_or("");
        let replacement = if !inner.is_empty() {
            format!("[Hardcore mandatory: {inner}]")
        } else {
            "[Hardcore mandatory]".to_string()
        };
        let rewritten = r
            .inline_optional_hardcore
            .replace_all(item, replacement.as_str())
            .trim()
            .to_string();
        return (rewritten, true);
    }
    (item.to_string(), false)
}

/// Raises a route so its plan has room to compare the user's reference with alternatives.
fn raise_route_for_seeds(route: &mut Value) {
    if route["size"] == "S" {
        route["size"] = json!("M");
    }
    let raised = match (route["size"].as_str(), route["self_grill"].as_str()) {
        (Some("none"), Some("none")) => "plan",
        (Some("M" | "L"), Some("none" | "checks" | "plan")) => "both",
        _ => return,
    };
    route["self_grill"] = json!(raised);
}

fn seed_directives(seeds: &SeedAnalysis) -> Vec<String> {
    let names = |list: Vec<&Seed>| {
        list.iter()
            .take(4)
            .map(|s| s.seed.as_str())
            .collect::<Vec<_>>()
            .join(", ")
    };
    let mut lines = Vec::new();
    let pinned: Vec<&Seed> = seeds.pinned().collect();
    if !pinned.is_empty() {
        lines.push(format!(
            "- Pinned by the user ({}): use it as given and do not propose a replacement.",
            names(pinned)
        ));
    }
    if seeds.de_anchor_required {
        lines.push(format!(
            "- Reference check ({}): the user offered this as an example, not a requirement. State the job without naming it, compare it with at least 2 alternatives on the user's own requirements (`dmb trending expand \"<repo or terms>\" --prompt \"<ask>\" --json` finds peer repos), and report which one you chose and why. Do not add scope the user did not ask for.",
            names(seeds.unpinned().collect())
        ));
    }
    lines
}

pub fn upgrade_prompt(raw_prompt: &str, root: Option<&Path>) -> Result<Value, String> {
    let cleaned = raw_prompt.split_whitespace().collect::<Vec<_>>().join(" ");
    if cleaned.is_empty() {
        return Err("prompt cannot be empty".to_string());
    }
    let mut has_factory = false;
    let mut empty_dir = false;
    let mut verify_skills = Vec::new();
    let mut diff_summary: Option<Value> = None;

    if let Some(r_path) = root {
        let safe_root = reject_unsafe_root(r_path)?;
        has_factory = safe_root.join("factory.json").is_file();
        empty_dir = fs::read_dir(&safe_root)
            .map(|rd| {
                rd.flatten()
                    .filter(|e| {
                        let n = e.file_name();
                        let s = n.to_string_lossy();
                        !matches!(s.as_ref(), ".git" | ".scratch" | ".worktrees" | ".DS_Store")
                    })
                    .count()
                    == 0
            })
            .unwrap_or(false);
        verify_skills = has_verify_skills(&safe_root);
        if is_git_root_or_worktree(&safe_root) {
            diff_summary = Some(inspect_diff(&safe_root, None, false, None)?);
        }
    }

    let mut route = classify_prompt(&cleaned, has_factory, empty_dir);
    let raw_deliverables = extract_deliverables(raw_prompt, true);
    let routing_parts = extract_deliverables(raw_prompt, false).len();
    let seeds = analyze_seeds(raw_prompt);
    let hardcore_mode = !has_minimal_opt_out(&cleaned);
    let hardcore_system = is_hardcore_system(&cleaned);
    let is_sensitive = is_sensitive_prompt(&cleaned)
        || diff_summary
            .as_ref()
            .and_then(|d| d["sensitive_paths"].as_array())
            .map(|a| !a.is_empty())
            .unwrap_or(false);

    let mut promoted_hardcore = false;
    let mut deliverables = Vec::with_capacity(raw_deliverables.len());
    for item in raw_deliverables {
        let (rewritten, changed) = if hardcore_mode {
            promote_optional_hardcore_item(&item)
        } else {
            (item, false)
        };
        if changed {
            promoted_hardcore = true;
        }
        deliverables.push(rewritten);
    }

    let r = rx();
    if hardcore_mode
        && hardcore_system
        && route["mode"].as_str() == Some("bug-fix")
        && !r.defect_word.is_match(&cleaned)
    {
        route["mode"] = json!(if routing_parts >= 2 {
            "phased-build"
        } else {
            "feature"
        });
    }

    let mode_str = route["mode"].as_str().unwrap_or("feature").to_string();
    if !READ_ONLY_MODES.contains(&mode_str.as_str())
        && !FLEXIBLE_SIZE_MODES.contains(&mode_str.as_str())
    {
        let rank = |s: &str| match s {
            "S" => 1,
            "M" => 2,
            "L" => 3,
            _ => 0,
        };
        let mut floor_size = route["size"].as_str().unwrap_or("M").to_string();
        if hardcore_mode && (hardcore_system || routing_parts >= 3) {
            floor_size = "L".to_string();
        } else if routing_parts >= 2 || is_sensitive {
            if rank(&floor_size) < 2 {
                floor_size = "M".to_string();
            }
        }
        if let Some(ref d) = diff_summary {
            let ms = d["measured_size"].as_str().unwrap_or("none");
            if rank(ms) > rank(&floor_size) {
                floor_size = ms.to_string();
            }
        }
        route["size"] = json!(floor_size);
        if floor_size == "L" || is_sensitive {
            route["self_grill"] = json!("both");
            route["model_tier"] = json!("L");
            route["effort"] = json!(if floor_size == "L" { "xhigh" } else { "high" });
        } else if floor_size == "M" && route["self_grill"].as_str() == Some("none") {
            route["self_grill"] = json!("checks");
        }
    }

    let mut weaknesses: Vec<&str> = Vec::new();
    let word_count = cleaned.split_whitespace().count();
    let anchors = route["anchors"].as_u64().unwrap_or(0);
    if word_count < 8 || anchors == 0 {
        weaknesses.push("shorthand_or_vague");
    }
    if deliverables.len() > 1 && !r.numbered_one.is_match(raw_prompt) {
        weaknesses.push("multi_part_unnumbered");
    }
    if !r.oracle_hint.is_match(&cleaned) {
        weaknesses.push("missing_acceptance_oracle");
    }
    if !r.gap_overclaim_hint.is_match(&cleaned) {
        weaknesses.push("missing_gap_overclaim_check");
    }
    if r.typo_fragment.is_match(&cleaned) {
        weaknesses.push("contains_typos_or_fragments");
    }
    if hardcore_mode && (promoted_hardcore || r.optional_hardcore.is_match(&cleaned)) {
        weaknesses.push("watered_down_or_optional_hardcore");
    }
    if seeds.de_anchor_required {
        weaknesses.push("seed_or_example_tunnel_risk");
        raise_route_for_seeds(&mut route);
    }

    let deliverable_lines = deliverables
        .iter()
        .enumerate()
        .map(|(idx, item)| format!("{}. {item}", idx + 1))
        .collect::<Vec<_>>()
        .join("\n");
    let verify_hint = if !verify_skills.is_empty() {
        format!(
            "Reuse existing verify skill ({}) plus real tests/commands.",
            verify_skills.join(", ")
        )
    } else {
        "Prove every behavior change on the real CLI/app/test path after the final edit with raw exit code 0.".to_string()
    };
    let diff_note = diff_summary.as_ref().and_then(|d| {
        let fc = d["file_count"].as_u64().unwrap_or(0);
        if fc > 0 {
            Some(format!(
                "- Active repo diff: {fc} file(s), +{}/-{} lines (size={}, comments_added={}, workaround_smells={}).",
                d["lines_added"],
                d["lines_deleted"],
                d["measured_size"].as_str().unwrap_or("none"),
                d["added_comment_count"],
                d["workaround_smell_count"]
            ))
        } else {
            None
        }
    });

    let hardcore_label = if hardcore_mode {
        "HARDCORE MODE ON"
    } else {
        "minimal-scope opt-out"
    };
    let mut upgraded_lines = vec![
        format!(
            "/deep Execute the following full-scope request [{hardcore_label}] (advisory prior: {}, size: {}, self_grill: {}, tier: {}/{}; confirm via `dmb autoroute`):",
            route["mode"].as_str().unwrap_or("feature"),
            route["size"].as_str().unwrap_or("M"),
            route["self_grill"].as_str().unwrap_or("checks"),
            route["model_tier"].as_str().unwrap_or("M"),
            route["effort"].as_str().unwrap_or("medium"),
        ),
        String::new(),
        "Deliverables (keep 100% of scope; do not drop or demote any item):".to_string(),
        deliverable_lines,
        String::new(),
        "Required execution & quality gates:".to_string(),
        if hardcore_mode {
            "- Hardcore Mode by default (references/principles/hardcore-mode.md): aim straight for the first-principles architectural ceiling (batch query plans, bounded async concurrency, cache-friendly flat data structures, real solvers/algorithms, crisp native representations, full integration); never ship toy MVPs, stubs, or defer real craft to '(optional hardcore mode)'.".to_string()
        } else {
            "- Respect explicit minimal-scope opt-out while preserving correctness and real-artifact proof.".to_string()
        },
        "- Ground in real repo files and git state first; resolve reversible ambiguity from evidence and state assumptions.".to_string(),
    ];
    upgraded_lines.extend(seed_directives(&seeds));
    if r.backend_signal.is_match(&cleaned)
        || matches!(route["mode"].as_str(), Some("perf-issue" | "hillclimb"))
    {
        upgraded_lines.push(
            "- Backend & systems hot-path optimization: load skill://domain-rules/references/high-scale-server-optimization.md + data-structures-and-cache-optimization.md, run `dmb gate perf --fail-on-high`, and eliminate N+1/await-in-loop waterfalls, sync-in-async blocking, missing timeouts, per-request pools, OFFSET scans, and cache stampedes.".to_string(),
        );
    }
    upgraded_lines.push(
        "- Audit for gaps and overclaims: verify every claim, count, link, and 'passes/works' statement against current files or fresh runs; fix or downgrade any unbacked claim.".to_string(),
    );
    upgraded_lines.push(format!("- Verification: {verify_hint}"));
    upgraded_lines.push(
        "- Self-grill & hygiene: run `dmb self-grill check-diff` (including hardcore-craft-depth), eliminate lying/narration comments (no-comments) and workaround smells, and keep all writes inside the project root.".to_string(),
    );
    upgraded_lines.push(
        "- Report concise observed results, exact receipts, remaining risks, and any real blockers.".to_string(),
    );
    if let Some(dn) = diff_note {
        upgraded_lines.insert(6, dn);
    }

    let clarification = analyze_ambiguity(raw_prompt, root);
    let needs_upgrade = !weaknesses.is_empty();
    Ok(json!({
        "original_prompt": raw_prompt.trim(),
        "hardcore_mode": hardcore_mode,
        "promoted_optional_hardcore": promoted_hardcore,
        "decoded_deliverables": deliverables,
        "seed_analysis": seeds,
        "weaknesses": weaknesses,
        "needs_upgrade": needs_upgrade,
        "clarification": clarification,
        "route": route,
        "verify_skills": verify_skills,
        "upgraded_prompt": upgraded_lines.join("\n"),
    }))
}

// ============================================================================
// Repo Scanning & Wave-Ranked /suggest Engine
// ============================================================================

fn subsystem_of(rel: &str) -> String {
    let norm = rel.replace('\\', "/");
    let norm = norm.trim_matches('/');
    if norm.starts_with("plugins/") {
        if let Some((_, after)) = norm.split_once("/assets/") {
            if let Some((seg, _)) = after.split_once('/') {
                if !seg.is_empty() {
                    return format!("assets/{seg}");
                }
            }
        }
    }
    let parts: Vec<&str> = norm.split('/').collect();
    if parts.len() <= 1 {
        return "root".to_string();
    }
    if matches!(
        parts[0],
        "src" | "lib" | "packages" | "apps" | "services" | "native" | "plugins" | "docs" | "skills"
    ) && parts.len() >= 3
    {
        return format!("{}/{}", parts[0], parts[1]);
    }
    parts[0].to_string()
}

fn is_aux_surface(rel: &str) -> bool {
    let norm = rel.replace('\\', "/");
    let trimmed = norm.trim_matches('/');
    if trimmed.is_empty() {
        return false;
    }
    let with_slash = format!("{trimmed}/");
    AUX_SURFACE_PREFIXES
        .iter()
        .any(|p| with_slash.starts_with(p))
}

fn posix_dirname(rel: &str) -> String {
    match rel.rfind('/') {
        Some(idx) => rel[..idx].to_string(),
        None => String::new(),
    }
}

fn posix_normpath(path: &str) -> String {
    let mut stack: Vec<&str> = Vec::new();
    for seg in path.split('/') {
        match seg {
            "" | "." => {}
            ".." => {
                if stack.is_empty() || stack.last() == Some(&"..") {
                    stack.push("..");
                } else {
                    stack.pop();
                }
            }
            other => stack.push(other),
        }
    }
    stack.join("/")
}

fn filter_bulk_untracked_dumps(tracked: &[String], untracked: &[String]) -> Vec<String> {
    if tracked.is_empty() || untracked.len() < 400 {
        return untracked.to_vec();
    }
    let code_exts = [
        "py", "ts", "tsx", "js", "jsx", "mjs", "cjs", "rs", "go", "cs", "java", "kt", "luau",
    ];
    let mut by_bucket: BTreeMap<String, Vec<String>> = BTreeMap::new();
    for rel in untracked {
        let parts: Vec<&str> = rel.split('/').collect();
        let key = if parts.len() >= 3 {
            format!("{}/{}", parts[0], parts[1])
        } else {
            parts[0].to_string()
        };
        by_bucket.entry(key).or_default().push(rel.clone());
    }
    let mut kept = Vec::new();
    for items in by_bucket.into_values() {
        if items.len() > 250 {
            let code_cnt = items
                .iter()
                .filter(|r| code_exts.contains(&ext_of(r).as_str()))
                .count();
            if code_cnt < 10usize.max((items.len() as f64 * 0.15) as usize) {
                continue;
            }
        }
        kept.extend(items);
    }
    kept
}

fn collect_repo_files(root: &Path) -> (Vec<String>, HashSet<String>, HashSet<String>) {
    let mut rel_files: Vec<String> = Vec::new();
    let mut all_known: Vec<String> = Vec::new();
    let mut git_used = false;
    if root.join(".git").exists() {
        let rc = run_git(root, &["ls-files", "-z", "--cached"]);
        let ro = run_git(root, &["ls-files", "-z", "--others", "--exclude-standard"]);
        if rc.code == 0 && ro.code == 0 {
            git_used = true;
            let decode = |s: &str| -> Vec<String> {
                s.split('\0')
                    .filter(|raw| !raw.is_empty())
                    .map(|raw| raw.replace('\\', "/").trim_matches('/').to_string())
                    .filter(|rel| {
                        !rel.is_empty() && !rel.split('/').any(|seg| SKIP_DIRS.contains(&seg))
                    })
                    .collect()
            };
            let tracked = decode(&rc.stdout);
            let untracked = decode(&ro.stdout);
            let all_set: BTreeSet<String> = tracked
                .iter()
                .chain(untracked.iter())
                .cloned()
                .collect();
            all_known = all_set.into_iter().collect();
            let filtered_untracked = filter_bulk_untracked_dumps(&tracked, &untracked);
            let kept_set: BTreeSet<String> = tracked
                .into_iter()
                .chain(filtered_untracked)
                .collect();
            rel_files = kept_set
                .into_iter()
                .filter(|r| {
                    let p = root.join(r);
                    p.is_file() && !is_symlink_or_junction(&p)
                })
                .collect();
        }
    }
    if !git_used {
        rel_files = walk_files(root, None, SKIP_DIRS)
            .into_iter()
            .map(|p| norm_posix(&p, root))
            .collect();
        all_known = rel_files.clone();
    }
    let existing_files: HashSet<String> = all_known.iter().cloned().collect();
    let mut existing_dirs: HashSet<String> = HashSet::new();
    existing_dirs.insert(String::new());
    for rel in &all_known {
        let mut cur = rel.as_str();
        while let Some(idx) = cur.rfind('/') {
            let parent = &cur[..idx];
            if !existing_dirs.insert(parent.to_string()) {
                break;
            }
            cur = parent;
        }
    }
    (rel_files, existing_files, existing_dirs)
}

fn recent_subsystem_churn(root: &Path) -> HashMap<String, usize> {
    let mut churn = HashMap::new();
    if !root.join(".git").exists() {
        return churn;
    }
    let res = run_git(root, &["log", "-n", "30", "--format=", "--name-only"]);
    if res.code == 0 {
        for line in res.stdout.lines() {
            let rel = line.trim().replace('\\', "/");
            if !rel.is_empty() {
                *churn.entry(subsystem_of(&rel)).or_insert(0) += 1;
            }
        }
    }
    churn
}

fn resolve_doc_link_in_repo(
    target: &str,
    md_parent_rel: &str,
    skill_rel: Option<&str>,
    sibling_skill_rels: &[String],
    existing_all: &HashSet<String>,
) -> bool {
    let clean = target.trim_start_matches('/');
    let mut bases: Vec<&str> = vec![md_parent_rel, ""];
    if let Some(sr) = skill_rel {
        bases.push(sr);
        for sib in sibling_skill_rels {
            bases.push(sib.as_str());
        }
    }
    for base_rel in bases {
        let joined = if base_rel.is_empty() {
            clean.to_string()
        } else {
            format!("{base_rel}/{clean}")
        };
        let norm = posix_normpath(&joined);
        if norm.starts_with("..") || norm.starts_with('/') {
            continue;
        }
        if existing_all.contains(&norm) {
            return true;
        }
    }
    false
}

fn can_have_roadmap(rel: &str, name: &str) -> bool {
    let upper = name.to_ascii_uppercase();
    if name.ends_with(".template.md")
        || upper.contains("TEMPLATE")
        || format!("/{}", rel.to_ascii_uppercase()).contains("/ISSUE_TEMPLATE/")
    {
        return false;
    }
    if matches!(
        upper.as_str(),
        "SKILL.MD" | "WORKER.MD" | "AGENTS.MD" | "CLAUDE.MD" | "CONTRIBUTING.MD" | "CHANGELOG.MD"
    ) {
        return false;
    }
    let padded = format!("/{rel}");
    !is_aux_surface(rel) && !padded.contains("/references/") && !padded.contains("/commands/")
}

fn match_overclaim(prose: &str) -> Option<(&'static str, String)> {
    let r = rx();
    if let Some(m) = r.overclaim_universal.find(prose) {
        return Some(("universal-guarantee", m.as_str().to_string()));
    }
    for m in r.never_fails.find_iter(prose) {
        let after = &prose[m.end()..];
        if !r.never_fails_safe_suffix.is_match(after) {
            return Some(("universal-guarantee", m.as_str().to_string()));
        }
    }
    if let Some(m) = r.overclaim_unbounded.find(prose) {
        return Some(("unbounded-coverage", m.as_str().to_string()));
    }
    if let Some(m) = r.overclaim_unbacked.find(prose) {
        return Some(("unbacked-pass-claim", m.as_str().to_string()));
    }
    None
}

fn scan_docs(
    root: &Path,
    rel_files: &[String],
    existing_all: &HashSet<String>,
) -> (Vec<Value>, Vec<Value>, Vec<Value>) {
    let skill_dirs: BTreeSet<String> = rel_files
        .iter()
        .filter(|r| r.ends_with("/SKILL.md") || r.as_str() == "SKILL.md")
        .map(|r| posix_dirname(r))
        .collect();
    let mut siblings_by_parent: HashMap<String, Vec<String>> = HashMap::new();
    for sd in &skill_dirs {
        siblings_by_parent
            .entry(posix_dirname(sd))
            .or_default()
            .push(sd.clone());
    }

    let r = rx();
    let mut overclaims = Vec::new();
    let mut broken_links = Vec::new();
    let mut roadmap_items = Vec::new();

    for rel in rel_files {
        if !rel.to_ascii_lowercase().ends_with(".md") {
            continue;
        }
        let p = root.join(rel);
        let Ok(meta) = fs::metadata(&p) else {
            continue;
        };
        if meta.len() > 512_000 {
            continue;
        }
        let Ok(raw) = fs::read_to_string(&p) else {
            continue;
        };

        let mut cur = posix_dirname(rel);
        let mut skill_rel: Option<String> = None;
        loop {
            if skill_dirs.contains(&cur) {
                skill_rel = Some(cur.clone());
                break;
            }
            if cur.is_empty() {
                break;
            }
            cur = posix_dirname(&cur);
        }
        let empty_sibs: Vec<String> = Vec::new();
        let sibs = skill_rel
            .as_ref()
            .and_then(|sr| siblings_by_parent.get(&posix_dirname(sr)))
            .unwrap_or(&empty_sibs);

        let fname = p.file_name().and_then(|n| n.to_str()).unwrap_or("");
        let is_template = fname.ends_with(".template.md");
        let allow_roadmap = can_have_roadmap(rel, fname);
        let md_parent = posix_dirname(rel);
        let mut fence_len = 0usize;

        for (idx, line) in raw.lines().enumerate() {
            let lineno = idx + 1;
            if let Some(caps) = r.fence_open.captures(line.trim_start()) {
                let ticks = caps[1].len();
                if fence_len == 0 {
                    fence_len = ticks;
                } else if ticks >= fence_len {
                    fence_len = 0;
                }
                continue;
            }
            if fence_len > 0 {
                continue;
            }
            if allow_roadmap && roadmap_items.len() < 60 {
                if let Some(caps) = r.unchecked_task.captures(line) {
                    let task = caps[1].trim();
                    if !task.contains('<') {
                        roadmap_items.push(json!({"path": rel, "line": lineno, "task": task}));
                    }
                }
            }
            let prose_only = r.backtick_span.replace_all(line, " ");
            if !r.keep_100_scope.is_match(&prose_only) && !r.negated_overclaim.is_match(&prose_only) {
                if let Some((kind, matched)) = match_overclaim(&prose_only) {
                    overclaims.push(json!({
                        "path": rel,
                        "line": lineno,
                        "kind": kind,
                        "match": matched,
                        "excerpt": line.trim().chars().take(140).collect::<String>(),
                    }));
                }
            }
            for caps in r.md_link.captures_iter(&prose_only) {
                let raw_target = &caps[1];
                let trimmed = raw_target
                    .trim_matches(|c| c == '<' || c == '>')
                    .split('#')
                    .next()
                    .unwrap_or("")
                    .split('?')
                    .next()
                    .unwrap_or("")
                    .trim();
                if trimmed.is_empty()
                    || trimmed.starts_with('#')
                    || r.uri_scheme.is_match(trimmed)
                    || trimmed.starts_with("mailto:")
                    || trimmed.contains("{{")
                    || trimmed.contains("}}")
                    || (is_template && trimmed.starts_with("../"))
                {
                    continue;
                }
                if !resolve_doc_link_in_repo(trimmed, &md_parent, skill_rel.as_deref(), sibs, existing_all) {
                    broken_links.push(json!({"path": rel, "line": lineno, "target": trimmed}));
                }
            }
        }
    }

    (overclaims, broken_links, roadmap_items)
}

fn extract_imported_stems(joined_text: &str) -> HashSet<String> {
    let r = rx();
    let mut stems = HashSet::new();
    let push_raw = |raw_imp: &str, stems: &mut HashSet<String>| {
        let clean = raw_imp.replace('\\', "/");
        let clean = clean.trim_end_matches('/');
        let leaf_str = if clean.contains('/') {
            clean
        } else {
            clean.rsplit('.').next().unwrap_or(clean)
        };
        let leaf = Path::new(leaf_str)
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("")
            .to_ascii_lowercase();
        if leaf.len() >= 3 {
            stems.insert(leaf);
        }
    };
    for caps in r.import_py.captures_iter(joined_text) {
        push_raw(&caps[1], &mut stems);
    }
    for caps in r.require_js.captures_iter(joined_text) {
        push_raw(&caps[1], &mut stems);
    }
    for caps in r.from_js.captures_iter(joined_text) {
        push_raw(&caps[1], &mut stems);
    }
    for caps in r.quoted_code_file.captures_iter(joined_text) {
        push_raw(&caps[1], &mut stems);
    }
    for caps in r.from_import_py.captures_iter(joined_text) {
        for part in caps[1].split('.') {
            if part.len() >= 3 {
                stems.insert(part.to_ascii_lowercase());
            }
        }
    }
    stems
}

struct CodeInfo {
    debt: Vec<Value>,
    untested_dirs: Vec<String>,
    code_file_count: usize,
    core_modules: Vec<(String, usize)>,
    repo_smells: Vec<Value>,
    subsystem_fan_in: HashMap<String, usize>,
    ui_component_files: Vec<String>,
    agent_sdk_files: Vec<String>,
    http_route_files: Vec<String>,
    has_resilience_guard: bool,
    has_eval_suite: bool,
    has_browser_e2e: bool,
}

fn scan_code_debt_and_tests(root: &Path, rel_files: &[String]) -> CodeInfo {
    let r = rx();
    let mut debt = Vec::new();
    let mut repo_smells = Vec::new();
    let mut code_dirs: BTreeMap<String, HashSet<String>> = BTreeMap::new();
    let mut tested_dirs: HashSet<String> = HashSet::new();
    let mut test_contents_stems: HashSet<String> = HashSet::new();
    let mut stem_to_subsystems: HashMap<String, HashSet<String>> = HashMap::new();
    let mut imported_stem_counts: HashMap<String, usize> = HashMap::new();
    let mut code_file_count = 0usize;
    let mut core_modules: Vec<(String, usize)> = Vec::new();
    let mut ui_component_files = Vec::new();
    let mut agent_sdk_files = Vec::new();
    let mut http_route_files = Vec::new();
    let mut has_resilience_guard = false;
    let has_eval_suite = rel_files.iter().any(|rf| {
        let low = rf.to_ascii_lowercase();
        low.contains("eval") || low.contains("bench")
    });
    let has_browser_e2e = rel_files.iter().any(|rf| {
        let low = rf.to_ascii_lowercase();
        low.contains("playwright") || low.contains("cypress") || low.contains(".e2e.")
    });

    for rel in rel_files {
        let ext = ext_of(rel);
        if !CODE_EXTS.contains(&ext.as_str()) {
            continue;
        }
        code_file_count += 1;
        let parent_raw = posix_dirname(rel);
        let parent_rel = if parent_raw.is_empty() {
            ".".to_string()
        } else {
            parent_raw
        };
        let p = root.join(rel);
        let Ok(meta) = fs::metadata(&p) else {
            continue;
        };
        if meta.len() > 512_000 {
            continue;
        }
        let Ok(text) = fs::read_to_string(&p) else {
            continue;
        };
        let lines: Vec<&str> = text.lines().collect();
        if is_test_path(rel) {
            tested_dirs.insert(parent_rel.clone());
            let par_name = Path::new(&parent_rel)
                .file_name()
                .and_then(|n| n.to_str())
                .unwrap_or("")
                .to_ascii_lowercase();
            if matches!(par_name.as_str(), "tests" | "test" | "__tests__" | "spec")
                && parent_rel.contains('/')
            {
                tested_dirs.insert(posix_dirname(&parent_rel));
            }
            test_contents_stems.extend(extract_imported_stems(&text));
            continue;
        }

        let subsys = subsystem_of(rel);
        let stem_low = p
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("")
            .to_ascii_lowercase();
        if !matches!(
            stem_low.as_str(),
            "__init__" | "index" | "main" | "types" | "mod" | "util" | "utils"
        ) {
            stem_to_subsystems
                .entry(stem_low.clone())
                .or_default()
                .insert(subsys);
        }
        for imp_stem in extract_imported_stems(&text) {
            *imported_stem_counts.entry(imp_stem).or_insert(0) += 1;
        }
        if matches!(ext.as_str(), "tsx" | "vue" | "svelte") && !is_aux_surface(rel) {
            ui_component_files.push(rel.clone());
        }
        if !is_aux_surface(rel) && r.agent_sdk.is_match(&text) {
            agent_sdk_files.push(rel.clone());
        }
        if !is_aux_surface(rel) && r.http_route.is_match(&text) {
            http_route_files.push(rel.clone());
        }
        if r.resilience.is_match(&text) {
            has_resilience_guard = true;
        }
        code_dirs.entry(parent_rel).or_default().insert(stem_low);
        let non_empty = lines.iter().filter(|ln| !ln.trim().is_empty()).count();
        let fname = p.file_name().and_then(|n| n.to_str()).unwrap_or("");
        if non_empty >= 2 && fname != "__init__.py" {
            core_modules.push((rel.clone(), lines.len()));
        }

        let is_ui_file = UI_ONLY_SMELL_EXTS.contains(&ext.as_str())
            || ["/ui/", "/components/", "/pages/", "/app/", "/frontend/"]
                .iter()
                .any(|seg| format!("/{rel}").contains(seg));

        for (idx, line) in lines.iter().enumerate() {
            let lineno = idx + 1;
            if let Some(body) = comment_body(rel, line) {
                if let Some(caps) = r.debt_marker.captures(&body) {
                    if debt.len() < 80 {
                        debt.push(json!({
                            "path": rel,
                            "line": lineno,
                            "marker": &caps[1],
                            "excerpt": line.trim().chars().take(120).collect::<String>(),
                        }));
                    }
                }
            } else if repo_smells.len() < 80
                && JS_TS_SMELL_EXTS.contains(&ext.as_str())
                && !is_aux_surface(rel)
            {
                if let Some((kind, _)) = match_workaround_smell(rel, line) {
                    if !(matches!(kind, "imperative-timer" | "raw-use-effect") && !is_ui_file) {
                        repo_smells.push(json!({"path": rel, "line": lineno, "kind": kind}));
                    }
                }
            }
        }
    }

    let mut subsystem_fan_in: HashMap<String, usize> = HashMap::new();
    for (stem_k, subs) in &stem_to_subsystems {
        if let Some(&hits) = imported_stem_counts.get(stem_k) {
            for s_name in subs {
                *subsystem_fan_in.entry(s_name.clone()).or_insert(0) += hits;
            }
        }
    }

    core_modules.sort_by(|a, b| {
        let aux_a = is_aux_surface(&a.0);
        let aux_b = is_aux_surface(&b.0);
        let score_a =
            a.1 as f64 * (1.0 + 0.08 * *subsystem_fan_in.get(&subsystem_of(&a.0)).unwrap_or(&0) as f64);
        let score_b =
            b.1 as f64 * (1.0 + 0.08 * *subsystem_fan_in.get(&subsystem_of(&b.0)).unwrap_or(&0) as f64);
        aux_a
            .cmp(&aux_b)
            .then_with(|| score_b.partial_cmp(&score_a).unwrap_or(std::cmp::Ordering::Equal))
            .then_with(|| a.0.cmp(&b.0))
    });
    core_modules.truncate(25);

    let untested_dirs: Vec<String> = code_dirs
        .into_iter()
        .filter(|(d, stems)| {
            !is_aux_surface(d)
                && !tested_dirs.contains(d)
                && !tested_dirs.contains(&posix_dirname(d))
                && !stems
                    .iter()
                    .filter(|s| !matches!(s.as_str(), "__init__" | "index" | "main" | "types"))
                    .any(|s| test_contents_stems.contains(s))
        })
        .map(|(d, _)| d)
        .collect();

    CodeInfo {
        debt,
        untested_dirs,
        code_file_count,
        core_modules,
        repo_smells,
        subsystem_fan_in,
        ui_component_files,
        agent_sdk_files,
        http_route_files,
        has_resilience_guard,
        has_eval_suite,
        has_browser_e2e,
    }
}

fn scan_repo_perf_and_gap(root: &Path, rel_files: &[String]) -> (Vec<Value>, Vec<Value>) {
    let mut perf_findings = Vec::new();
    for rel in rel_files {
        let e = ext_of(rel);
        if !BACKEND_EXTS.contains(&e.as_str()) || is_test_path(rel) {
            continue;
        }
        let p = root.join(rel);
        if let Ok(txt) = fs::read_to_string(&p) {
            for f in perf_scan_text(rel, &txt) {
                perf_findings.push(json!({
                    "rule_id": f.rule_id,
                    "severity": f.severity,
                    "file": f.file,
                    "line": f.line,
                    "message": f.message,
                }));
            }
        }
    }
    let (_, raw_gaps) = scan_repo_gaps(root);
    let gap_findings: Vec<Value> = raw_gaps
        .into_iter()
        .map(|g| {
            json!({
                "severity": g.severity,
                "rule": g.rule,
                "file": g.file,
                "line": g.line,
                "message": g.message,
                "fix": g.fix,
            })
        })
        .collect();
    (perf_findings, gap_findings)
}

fn group_by_subsystem(items: &[Value], path_key: &str) -> Vec<(String, Vec<Value>)> {
    let mut buckets: BTreeMap<String, Vec<Value>> = BTreeMap::new();
    for it in items {
        let p = it[path_key].as_str().unwrap_or("");
        buckets
            .entry(subsystem_of(p))
            .or_default()
            .push(it.clone());
    }
    let mut pairs: Vec<(String, Vec<Value>)> = buckets.into_iter().collect();
    pairs.sort_by(|a, b| {
        let aux_a = a.1.iter().all(|x| is_aux_surface(x[path_key].as_str().unwrap_or("")));
        let aux_b = b.1.iter().all(|x| is_aux_surface(x[path_key].as_str().unwrap_or("")));
        aux_a
            .cmp(&aux_b)
            .then_with(|| b.1.len().cmp(&a.1.len()))
            .then_with(|| a.0.cmp(&b.0))
    });
    pairs
}

fn compute_leverage_score(
    priority: &str,
    subsys: &str,
    count: usize,
    fan_in: &HashMap<String, usize>,
    churn: &HashMap<String, usize>,
    aux: bool,
) -> i64 {
    let base: i64 = match priority {
        "P0" => 88,
        "P1" => 68,
        "P2" => 44,
        _ => 40,
    };
    let fi = (*fan_in.get(subsys).unwrap_or(&0) * 2).min(8) as i64;
    let ch = (*churn.get(subsys).unwrap_or(&0)).min(6) as i64;
    let cnt = count.min(6) as i64;
    let score = base + fi + ch + cnt + if aux { -14 } else { 4 };
    score.clamp(10, 99)
}

pub fn suggest_prompts(root: &Path, limit: usize) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    let (rel_files, existing_files, existing_dirs) = collect_repo_files(&safe_root);
    let existing_all: HashSet<String> = existing_files.union(&existing_dirs).cloned().collect();
    let verify_skills = has_verify_skills(&safe_root);

    let churn = recent_subsystem_churn(&safe_root);
    let diff = inspect_diff(&safe_root, None, false, None)?;
    let (overclaims, broken_links, roadmap_items) = scan_docs(&safe_root, &rel_files, &existing_all);
    let code_info = scan_code_debt_and_tests(&safe_root, &rel_files);
    let (perf_findings, gap_findings) = scan_repo_perf_and_gap(&safe_root, &rel_files);

    let mut all_suggestions: Vec<Value> = Vec::new();
    let mut add = |priority: &str,
                   kind: &str,
                   title: String,
                   evidence: Vec<String>,
                   subsys: &str,
                   aux: bool,
                   prompt: String| {
        let wave = match priority {
            "P0" => 1,
            "P1" => 2,
            _ => 3,
        };
        let score = compute_leverage_score(
            priority,
            subsys,
            evidence.len(),
            &code_info.subsystem_fan_in,
            &churn,
            aux,
        );
        all_suggestions.push(json!({
            "priority": priority,
            "wave": wave,
            "leverage_score": score,
            "subsystem": subsys,
            "kind": kind,
            "title": title,
            "evidence": evidence,
            "prompt": prompt,
        }));
    };

    // P0 & diff tasks
    if !broken_links.is_empty() {
        let refs: Vec<String> = broken_links
            .iter()
            .map(|b| {
                format!(
                    "{}:{} -> {}",
                    b["path"].as_str().unwrap_or(""),
                    b["line"],
                    b["target"].as_str().unwrap_or("")
                )
            })
            .collect();
        let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        add(
            "P0",
            "overclaim",
            "Fix broken documentation links and audit referenced paths".into(),
            refs,
            "docs",
            false,
            format!(
                "/deep Full-scope doc link and accuracy audit: 1. Inspect and fix all {} broken local doc link(s) ({preview}). 2. Audit every doc file for stale paths, missing files, and unbacked claims. 3. Prove every remaining link resolves on disk and run repo checks + self-grill before reporting.",
                broken_links.len()
            ),
        );
    }
    if !overclaims.is_empty() {
        let non_aux: Vec<&Value> = overclaims
            .iter()
            .filter(|o| !is_aux_surface(o["path"].as_str().unwrap_or("")))
            .collect();
        let active_oc: Vec<&Value> = if non_aux.is_empty() {
            overclaims.iter().collect()
        } else {
            non_aux
        };
        let refs: Vec<String> = active_oc
            .iter()
            .map(|o| {
                format!(
                    "{}:{} ({})",
                    o["path"].as_str().unwrap_or(""),
                    o["line"],
                    o["match"].as_str().unwrap_or("")
                )
            })
            .collect();
        let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        let aux_flag = active_oc.len() != overclaims.len()
            && active_oc
                .iter()
                .all(|o| is_aux_surface(o["path"].as_str().unwrap_or("")));
        add(
            "P0",
            "overclaim",
            "Audit documentation for overclaims and back or downgrade every guarantee".into(),
            refs,
            "docs",
            aux_flag,
            format!(
                "/deep Full-scope gap and overclaim audit across docs: 1. Inspect all {} flagged guarantee/coverage claim(s) ({preview}). 2. For each claim, either prove it with a real command/test receipt or rewrite it to state exact tested bounds and limits. 3. Run doc/repo checks and self-grill, and report each claim's verdict with file:line evidence.",
                active_oc.len()
            ),
        );
    }

    let drift_gaps: Vec<Value> = gap_findings
        .iter()
        .filter(|g| {
            matches!(
                g["rule"].as_str(),
                Some(
                    "doc-script-flag-drift"
                        | "doc-cli-subcommand-drift"
                        | "stale-replaces-claim"
                        | "cross-lang-gate-drift"
                )
            )
        })
        .cloned()
        .collect();
    for (subsys, items) in group_by_subsystem(&drift_gaps, "file") {
        let refs: Vec<String> = items
            .iter()
            .map(|g| {
                format!(
                    "{}:{} ({})",
                    g["file"].as_str().unwrap_or(""),
                    g["line"],
                    g["rule"].as_str().unwrap_or("")
                )
            })
            .collect();
        let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        let aux = items
            .iter()
            .all(|g| is_aux_surface(g["file"].as_str().unwrap_or("")));
        add(
            "P0",
            "gap",
            format!("[{subsys}] Eliminate doc-to-CLI flag drift, stale replacement claims, and cross-language gate drift"),
            refs,
            &subsys,
            aux,
            format!(
                "/deep Full-scope spec-to-code and cross-language parity fix in `{subsys}` across {} drift finding(s) ({preview}): 1. Reconcile every documented CLI flag/subcommand, stale replacement comment, and gate rule mismatch at the root. 2. Add regression tests asserting 1:1 parity across docs and native Rust binaries. 3. Prove `dmb gate gap --root .` exits 0 and run self-grill.",
                items.len()
            ),
        );
    }

    let diff_sens: Vec<String> = diff["sensitive_paths"]
        .as_array()
        .map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect())
        .unwrap_or_default();
    if !diff_sens.is_empty() {
        let sub = subsystem_of(&diff_sens[0]);
        let preview = diff_sens.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        add(
            "P0",
            "checks",
            "Self-grill and security-audit sensitive paths in the current diff".into(),
            diff_sens,
            &sub,
            false,
            format!(
                "/deep Full-scope security and self-grill audit on active diff touching sensitive path(s) ({preview}): 1. Run `dmb self-grill check-diff` and verify fail-closed handling on missing, malformed, and hostile inputs. 2. Add failing-without-fix regression tests for every trust boundary touched. 3. Run a cross-family skeptic review, prove all checks exit 0 on the current tree, and report gaps or blockers."
            ),
        );
    }

    let diff_code: Vec<String> = diff["code_paths"]
        .as_array()
        .map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect())
        .unwrap_or_default();
    let diff_tests: Vec<String> = diff["test_paths"]
        .as_array()
        .map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect())
        .unwrap_or_default();
    if !diff_code.is_empty() && diff_tests.is_empty() {
        let sub = subsystem_of(&diff_code[0]);
        let preview = diff_code.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        add(
            "P1",
            "gap",
            "Add failing-without-fix regression tests for changed code files".into(),
            diff_code,
            &sub,
            false,
            format!(
                "/deep Full-scope test coverage for active diff: 1. Inspect changed code ({preview}) that currently has zero test edits. 2. Write behavioral tests (no tautological mocks) proven to fail if each change is reverted. 3. Run the full test suite and `dmb self-grill check-diff` to verify PASS with raw exit code 0."
            ),
        );
    }

    let added_cmt_cnt = diff["added_comment_count"].as_u64().unwrap_or(0);
    if added_cmt_cnt > 0 {
        if let Some(arr) = diff["added_comments"].as_array() {
            if !arr.is_empty() {
                let refs: Vec<String> = arr
                    .iter()
                    .map(|c| format!("{}:{}", c["path"].as_str().unwrap_or(""), c["line"]))
                    .collect();
                let sub = subsystem_of(arr[0]["path"].as_str().unwrap_or(""));
                let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
                add(
                    "P1",
                    "checks",
                    "Run comment-sicko / no-comments on added code comments in diff".into(),
                    refs,
                    &sub,
                    false,
                    format!(
                        "/deep Full-scope no-comments cleanup: 1. Inspect all {added_cmt_cnt} added code comment(s) ({preview}) because stale comments rot and mislead agents into reading comments instead of code. 2. Delete narration, banners, workarounds, and unsafe suppressions; encode real constraints in types, names, or tests. 3. Re-run tests and `dmb self-grill check-diff` to confirm clean diff."
                    ),
                );
            }
        }
    }

    // Capability & roadmap tasks
    for (subsys, items) in group_by_subsystem(&roadmap_items, "path") {
        let refs: Vec<String> = items
            .iter()
            .map(|r| {
                let task: String = r["task"].as_str().unwrap_or("").chars().take(70).collect();
                format!("{}:{} ({task})", r["path"].as_str().unwrap_or(""), r["line"])
            })
            .collect();
        let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        add(
            "P1",
            "capability",
            format!("[{subsys}] Ship {} unchecked roadmap/spec deliverable(s)", items.len()),
            refs,
            &subsys,
            false,
            format!(
                "/deep [HARDCORE MODE] Full-scope delivery of {} unchecked roadmap/spec deliverable(s) in `{subsys}` ({preview}): 1. Implement every listed deliverable end-to-end with production data models and error handling. 2. Check off verified items only after real behavioral tests and runtime proof pass. 3. Run self-grill.",
                items.len()
            ),
        );
    }
    if !code_info.agent_sdk_files.is_empty() && !code_info.has_eval_suite {
        let refs: Vec<String> = code_info.agent_sdk_files.iter().take(8).cloned().collect();
        let sub = subsystem_of(&refs[0]);
        let preview = refs.iter().take(4).cloned().collect::<Vec<_>>().join(", ");
        add(
            "P1",
            "capability",
            format!("[{sub}] Build deterministic offline + adversarial eval harness for LLM/agent workflows"),
            refs,
            &sub,
            false,
            format!(
                "/deep [HARDCORE MODE] Full-scope LLM/agent evaluation & regression harness for `{sub}` ({preview}): 1. Build a deterministic golden + adversarial evaluation suite covering tool calls, failure recovery, prompt injection, and output invariants. 2. Wire baseline pass-rate and latency metrics into local CI gates. 3. Prove the eval runner exits 0 and run self-grill."
            ),
        );
    }
    if !code_info.http_route_files.is_empty() && !code_info.has_resilience_guard {
        let refs: Vec<String> = code_info.http_route_files.iter().take(8).cloned().collect();
        let sub = subsystem_of(&refs[0]);
        let preview = refs.iter().take(4).cloned().collect::<Vec<_>>().join(", ");
        add(
            "P1",
            "capability",
            format!("[{sub}] Add schema validation, idempotency, timeouts, and rate-limit guards to HTTP/RPC boundaries"),
            refs,
            &sub,
            false,
            format!(
                "/deep [HARDCORE MODE] Full-scope API & boundary hardening for `{sub}` ({preview}): 1. Enforce strict input schema validation, explicit upstream timeouts, idempotency keys on mutating routes, and rate-limit protection. 2. Add hostile/malformed payload and retry regression tests. 3. Prove all gates exit 0 and run self-grill."
            ),
        );
    }
    if code_info.ui_component_files.len() >= 3 && !code_info.has_browser_e2e && verify_skills.is_empty() {
        let refs: Vec<String> = code_info.ui_component_files.iter().take(8).cloned().collect();
        let sub = subsystem_of(&refs[0]);
        let preview = refs.iter().take(4).cloned().collect::<Vec<_>>().join(", ");
        add(
            "P1",
            "verification",
            format!("[{sub}] Add real-browser Desktop + Mobile visual E2E, motion, and a11y verification"),
            refs,
            &sub,
            false,
            format!(
                "/deep [HARDCORE MODE] Full-scope real-browser E2E & UI gate for `{sub}` ({preview}): 1. Build automated Desktop (1440x900) and Mobile (390x844) browser journeys exercising real user flows, keyboard focus, and OKLCH/layout tokens. 2. Pass deepmodebot gate ui and capture reproducible runtime proof. 3. Run self-grill."
            ),
        );
    }

    // Subsystem & hygiene tasks
    let silent_gaps: Vec<Value> = gap_findings
        .iter()
        .filter(|g| matches!(g["rule"].as_str(), Some("hollow-stub-body" | "swallowed-exception")))
        .cloned()
        .collect();
    for (subsys, items) in group_by_subsystem(&silent_gaps, "file") {
        let refs: Vec<String> = items
            .iter()
            .map(|g| {
                format!(
                    "{}:{} ({})",
                    g["file"].as_str().unwrap_or(""),
                    g["line"],
                    g["rule"].as_str().unwrap_or("")
                )
            })
            .collect();
        let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        let aux = items.iter().all(|g| is_aux_surface(g["file"].as_str().unwrap_or("")));
        add(
            "P1",
            "gap",
            format!("[{subsys}] Replace hollow stub functions and silent swallowed exceptions with real behavior"),
            refs,
            &subsys,
            aux,
            format!(
                "/deep [HARDCORE MODE] Full-scope elimination of {} hollow stub / silent error black-hole(s) in `{subsys}` ({preview}): 1. Replace every hollow no-op `pass` or empty function body with a complete production implementation or explicit ABC/Protocol contract. 2. Replace broad `except Exception: pass` and `.catch(() => {{}})` black-holes with narrow error handling and observable failure states. 3. Prove `dmb gate gap --root .` exits 0, add failure-path tests, and run self-grill.",
                items.len()
            ),
        );
    }

    for (subsys, items) in group_by_subsystem(&perf_findings, "file") {
        let refs: Vec<String> = items
            .iter()
            .map(|f| {
                format!(
                    "{}:{} ({})",
                    f["file"].as_str().unwrap_or(""),
                    f["line"],
                    f["rule_id"]
                        .as_str()
                        .or_else(|| f["rule"].as_str())
                        .unwrap_or("perf")
                )
            })
            .collect();
        let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        let aux = items.iter().all(|f| is_aux_surface(f["file"].as_str().unwrap_or("")));
        add(
            "P1",
            "perf",
            format!("[{subsys}] Eliminate backend hot-path, database N+1, and high-scale server bottlenecks"),
            refs,
            &subsys,
            aux,
            format!(
                "/deep [HARDCORE MODE] Full-scope backend & systems performance optimization in `{subsys}` across {} perf_audit finding(s) ({preview}): 1. Load skill://domain-rules/references/high-scale-server-optimization.md and data-structures-and-cache-optimization.md, and capture baseline p50/p95/p99 latency + query counts via `dmb gate bench` or EXPLAIN ANALYZE. 2. Fix every N+1/await-in-loop waterfall, sync-in-async block, missing timeout, per-request pool, OFFSET scan, and framework/serialization bottleneck at the root. 3. Prove `dmb gate perf --fail-on-high` exits 0, verify before/after delta on the real harness, and run self-grill.",
                items.len()
            ),
        );
    }

    let diff_smells = diff["workaround_smells"].as_array().cloned().unwrap_or_default();
    let smell_items = if !diff_smells.is_empty() {
        diff_smells
    } else {
        code_info.repo_smells.clone()
    };
    for (subsys, items) in group_by_subsystem(&smell_items, "path") {
        let refs: Vec<String> = items
            .iter()
            .map(|s| {
                format!(
                    "{}:{}({})",
                    s["path"].as_str().unwrap_or(""),
                    s["line"],
                    s["kind"].as_str().unwrap_or("")
                )
            })
            .collect();
        let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        let aux = items.iter().all(|s| is_aux_surface(s["path"].as_str().unwrap_or("")));
        add(
            "P1",
            "gardening",
            format!("[{subsys}] Replace imperative-timer, raw useEffect, or unsafe cast workarounds at the root"),
            refs,
            &subsys,
            aux,
            format!(
                "/deep Full-scope root-cause cleanup in `{subsys}` for {} workaround smell(s) ({preview}): 1. Eliminate each imperative timer, raw useEffect, or unsafe type cast at the root cause. 2. Add a deterministic lint or type check so the pattern cannot return. 3. Prove behavior with tests and `dmb self-grill check-diff`.",
                items.len()
            ),
        );
    }

    if verify_skills.is_empty() && code_info.code_file_count >= 3 {
        add(
            "P1",
            "verification",
            "Create a project-local verify-<app> skill with control CLI and full feature map".into(),
            vec![
                format!("code_files={}", code_info.code_file_count),
                "verify_skills=0".into(),
            ],
            "root",
            false,
            "/deep Full-scope verification setup: 1. Interview this repo and generate a project-local verify-<app> skill with a single control CLI (launch, doctor, inspect, drive, cleanup) and complete user-POV feature map across every route/command. 2. Prove the skill end-to-end on the real app and confirm evidence survives cleanup. 3. Wire it into repo instructions and audit for gaps or unverified steps.".into(),
        );
    }

    let mut untested_by_sub: BTreeMap<String, Vec<String>> = BTreeMap::new();
    for d in &code_info.untested_dirs {
        untested_by_sub
            .entry(subsystem_of(&format!("{d}/x")))
            .or_default()
            .push(d.clone());
    }
    let mut untested_pairs: Vec<(String, Vec<String>)> = untested_by_sub.into_iter().collect();
    untested_pairs.sort_by(|a, b| {
        let aux_a = a.1.iter().all(|x| is_aux_surface(&format!("{x}/")));
        let aux_b = b.1.iter().all(|x| is_aux_surface(&format!("{x}/")));
        aux_a
            .cmp(&aux_b)
            .then_with(|| b.1.len().cmp(&a.1.len()))
            .then_with(|| a.0.cmp(&b.0))
    });
    for (subsys, dirs) in untested_pairs {
        let aux_u = dirs.iter().all(|x| is_aux_surface(&format!("{x}/")));
        let preview = dirs.iter().take(6).cloned().collect::<Vec<_>>().join(", ");
        add(
            if aux_u { "P2" } else { "P1" },
            "gap",
            format!("[{subsys}] Close missing test coverage in code directories with no sibling tests"),
            dirs,
            &subsys,
            aux_u,
            format!(
                "/deep Full-scope gap audit and test hardening for `{subsys}`: 1. Inspect untested code directories ({preview}) and prioritize highest-risk public contracts and failure paths. 2. Add real behavioral tests (never tautological mocks) covering happy paths and edge failures. 3. Run all checks and self-grill to confirm zero regressions."
            ),
        );
    }

    // Core module tasks
    if !code_info.core_modules.is_empty() {
        let has_non_aux = code_info.core_modules.iter().any(|(p, _)| !is_aux_surface(p));
        let mut seen_subs = HashSet::new();
        let mut grouped: Vec<(String, Vec<(String, usize)>)> = Vec::new();
        for (path, n_lines) in &code_info.core_modules {
            if is_aux_surface(path) && has_non_aux {
                continue;
            }
            let sub = subsystem_of(path);
            if *n_lines < 220 && !grouped.is_empty() {
                continue;
            }
            if seen_subs.insert(sub.clone()) {
                let is_first = grouped.is_empty();
                let sub_mods: Vec<(String, usize)> = code_info
                    .core_modules
                    .iter()
                    .filter(|(p, nl)| subsystem_of(p) == sub && (*nl >= 220 || is_first))
                    .take(4)
                    .cloned()
                    .collect();
                grouped.push((sub, sub_mods));
            }
        }
        let multi = grouped.len() > 1;
        for (idx, (sub, mods)) in grouped.into_iter().enumerate() {
            let refs: Vec<String> = mods.iter().map(|(p, nl)| format!("{p} ({nl} lines)")).collect();
            let paths_csv = mods
                .iter()
                .map(|(p, _)| p.as_str())
                .collect::<Vec<_>>()
                .join(", ");
            let prefix = if multi || idx > 0 {
                format!("[{sub}] ")
            } else {
                String::new()
            };
            let aux = mods.iter().all(|(p, _)| is_aux_surface(p));
            add(
                "P1",
                "hardcore",
                format!("{prefix}Hardcore Mode architectural ceiling upgrade on core source modules"),
                refs,
                &sub,
                aux,
                format!(
                    "/deep [HARDCORE MODE] First-principles architectural ceiling upgrade for `{sub}` core module(s) ({paths_csv}): 1. Inspect {paths_csv} and identify every flat approximation, single-threaded bottleneck, shallow pass-through seam, or naive algorithm holding back the system ceiling. 2. Upgrade straight to the true first-principles architecture (batch query plans, bounded async concurrency, cache-friendly data structures, crisp native representations, and full integration). 3. Prove end-to-end behavior and measured gains on the real artifact, and run `dmb self-grill check-diff`."
                ),
            );
        }
    }

    let unwired_gaps: Vec<Value> = gap_findings
        .iter()
        .filter(|g| g["rule"].as_str() == Some("unwired-script-asset"))
        .cloned()
        .collect();
    for (subsys, items) in group_by_subsystem(&unwired_gaps, "file") {
        let refs: Vec<String> = items
            .iter()
            .map(|g| {
                format!(
                    "{}:{} ({})",
                    g["file"].as_str().unwrap_or(""),
                    g["line"],
                    g["rule"].as_str().unwrap_or("")
                )
            })
            .collect();
        let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        add(
            "P2",
            "gap",
            format!("[{subsys}] Wire orphaned skill/tool scripts into active workflows or prune dead assets"),
            refs,
            &subsys,
            false,
            format!(
                "/deep Full-scope dead-seam audit in `{subsys}` for {} unwired script asset(s) ({preview}): 1. Inspect each unreferenced script and either wire it into its owning SKILL.md / CLI dispatcher with end-to-end tests or delete dead code. 2. Prove `dmb gate gap --root .` reports 0 unwired assets and run self-grill.",
                items.len()
            ),
        );
    }

    for (subsys, items) in group_by_subsystem(&code_info.debt, "path") {
        let refs: Vec<String> = items
            .iter()
            .map(|d| {
                format!(
                    "{}:{} ({})",
                    d["path"].as_str().unwrap_or(""),
                    d["line"],
                    d["marker"].as_str().unwrap_or("")
                )
            })
            .collect();
        let preview = refs.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        let aux = items.iter().all(|d| is_aux_surface(d["path"].as_str().unwrap_or("")));
        add(
            "P2",
            "gardening",
            format!("[{subsys}] Triage and resolve TODO/FIXME/HACK markers via codebase gardening"),
            refs,
            &subsys,
            aux,
            format!(
                "/deep Full-scope codebase gardening in `{subsys}` for {} TODO/FIXME/HACK marker(s) ({preview}): 1. Group markers by shared root cause into a pattern buffer instead of patching one by one. 2. Fix valid items, delete obsolete markers/workarounds, and encode recurring rules as lints/types/tests. 3. Prove all tests pass and run self-grill.",
                items.len()
            ),
        );
    }

    if code_info.code_file_count >= 10
        && !safe_root.join("GLOSSARY.md").is_file()
        && !safe_root.join("docs").join("adr").is_dir()
    {
        add(
            "P2",
            "gardening",
            "Establish domain glossary and architecture decision records".into(),
            vec![
                format!("code_files={}", code_info.code_file_count),
                "GLOSSARY.md=missing".into(),
                "docs/adr=missing".into(),
            ],
            "docs",
            false,
            "/deep Full-scope domain modeling and architecture baseline: 1. Audit core domain terms and high-churn modules across the repo. 2. Create GLOSSARY.md and initial docs/adr/ records for non-obvious architectural choices. 3. Verify every entry cites real code paths with zero fabricated claims.".into(),
        );
    }

    let prio_rank = |p: &str| match p {
        "P0" => 0,
        "P1" => 1,
        "P2" => 2,
        _ => 9,
    };
    all_suggestions.sort_by(|a, b| {
        prio_rank(a["priority"].as_str().unwrap_or("P2"))
            .cmp(&prio_rank(b["priority"].as_str().unwrap_or("P2")))
            .then_with(|| {
                b["leverage_score"]
                    .as_i64()
                    .unwrap_or(0)
                    .cmp(&a["leverage_score"].as_i64().unwrap_or(0))
            })
            .then_with(|| {
                a["title"]
                    .as_str()
                    .unwrap_or("")
                    .cmp(b["title"].as_str().unwrap_or(""))
            })
    });

    let total_count = all_suggestions.len();
    let subsystems_mapped: Vec<String> = all_suggestions
        .iter()
        .filter_map(|s| s["subsystem"].as_str().map(String::from))
        .collect::<BTreeSet<_>>()
        .into_iter()
        .collect();
    let suggestions: Vec<Value> = if limit > 0 {
        all_suggestions.into_iter().take(limit).collect()
    } else {
        all_suggestions
    };

    let core_modules_json: Vec<Value> = code_info
        .core_modules
        .iter()
        .map(|(p, n)| json!({"path": p, "lines": n, "subsystem": subsystem_of(p)}))
        .collect();

    Ok(json!({
        "root": safe_root.to_string_lossy().to_string(),
        "hardcore_mode": true,
        "full_scope": limit == 0,
        "total_leverage_tasks": total_count,
        "truncated": suggestions.len() < total_count,
        "subsystems_mapped": subsystems_mapped,
        "code_file_count": code_info.code_file_count,
        "core_modules": core_modules_json,
        "verify_skills": verify_skills,
        "diff_size": diff["measured_size"],
        "overclaim_hits": overclaims.len(),
        "broken_link_hits": broken_links.len(),
        "roadmap_unchecked_hits": roadmap_items.len(),
        "debt_marker_hits": code_info.debt.len(),
        "perf_audit_hits": perf_findings.len(),
        "gap_audit_hits": gap_findings.len(),
        "suggestions": suggestions,
    }))
}

fn dispatch_translator_subcommand(cmd: &str, rest: &[String]) -> Option<ExitCode> {
    match cmd {
        "translate" => Some(cli_translate(rest)),
        "scope" => Some(cli_scope(rest)),
        "rot" => Some(cli_rot(rest)),
        "checkpoint" => Some(cli_checkpoint(rest)),
        _ => None,
    }
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(cmd) = args.first().map(String::as_str) else {
        eprintln!("usage: prompt <clarify|upgrade|mask-seeds|suggest|translate|scope|rot|checkpoint> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    if let Some(rc) = dispatch_translator_subcommand(cmd, rest) {
        return rc;
    }
    match cmd {
        "-h" | "--help" | "help" => {
            println!("prompt <clarify|upgrade|mask-seeds|suggest|translate|scope|rot|checkpoint>");
            ExitCode::SUCCESS
        }
        "clarify" => cli_clarify(rest),
        "upgrade" => cli_upgrade(rest),
        "mask-seeds" => cli_mask_seeds(rest),
        "suggest" => cli_suggest(rest),
        other => {
            eprintln!("prompt: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

fn cli_clarify(args: &[String]) -> ExitCode {
    let mut use_stdin = false;
    let mut prompt = String::new();
    let mut root: Option<PathBuf> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--stdin" => use_stdin = true,
            "--prompt" => match next_val(args, &mut i, "--prompt") {
                Ok(v) => prompt = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("prompt clarify: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let raw = if use_stdin {
        match read_stdin_to_string() {
            Ok(s) => s,
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(2);
            }
        }
    } else {
        prompt
    };
    let res = analyze_ambiguity(&raw, root.as_deref());
    if as_json {
        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
    } else if res["needs_clarification"].as_bool().unwrap_or(false) {
        let sigs: Vec<&str> = res["signals"]
            .as_array()
            .map(|a| a.iter().filter_map(Value::as_str).collect())
            .unwrap_or_default();
        println!("clarify [ASK_ONCE_UPFRONT]: {}", sigs.join(", "));
        if let Some(qs) = res["questions"].as_array() {
            for (idx, q) in qs.iter().enumerate() {
                let opts: Vec<&str> = q["options"]
                    .as_array()
                    .map(|a| a.iter().filter_map(Value::as_str).collect())
                    .unwrap_or_default();
                println!(
                    "  Q{}: {} -> {}",
                    idx + 1,
                    q["question"].as_str().unwrap_or(""),
                    opts.join("; ")
                );
            }
        }
    } else {
        println!("clarify [CLEAR_RUN_AUTONOMOUSLY]: 0 questions needed");
    }
    ExitCode::SUCCESS
}

fn cli_mask_seeds(args: &[String]) -> ExitCode {
    let mut use_stdin = false;
    let mut prompt = String::new();
    let mut quotes: Vec<String> = Vec::new();
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        let value = match args[i].as_str() {
            "--stdin" => {
                use_stdin = true;
                Ok(())
            }
            "--json" => {
                as_json = true;
                Ok(())
            }
            "--prompt" => next_val(args, &mut i, "--prompt").map(|v| prompt = v.to_string()),
            "--quote" => next_val(args, &mut i, "--quote").map(|v| quotes.push(v.to_string())),
            other => Err(format!("prompt mask-seeds: unknown arg {other:?}")),
        };
        if let Err(e) = value {
            eprintln!("{e}");
            return ExitCode::from(2);
        }
        i += 1;
    }
    if use_stdin {
        match read_stdin_to_string() {
            Ok(s) => prompt = s,
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(2);
            }
        }
    }
    if prompt.trim().is_empty() {
        eprintln!("prompt mask-seeds: prompt cannot be empty");
        return ExitCode::from(2);
    }
    let masked = mask_seeds(&prompt, &quotes);
    if as_json {
        let out = json!({
            "seed_blind_prompt": masked,
            "seeds": analyze_seeds(&prompt).seeds,
        });
        println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
    } else {
        println!("{masked}");
    }
    ExitCode::SUCCESS
}

fn cli_upgrade(args: &[String]) -> ExitCode {
    let mut use_stdin = false;
    let mut prompt = String::new();
    let mut root: Option<PathBuf> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--stdin" => use_stdin = true,
            "--prompt" => match next_val(args, &mut i, "--prompt") {
                Ok(v) => prompt = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("prompt upgrade: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let raw = if use_stdin {
        match read_stdin_to_string() {
            Ok(s) => s,
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(2);
            }
        }
    } else {
        prompt
    };
    match upgrade_prompt(&raw, root.as_deref()) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            } else {
                println!("{}", res["upgraded_prompt"].as_str().unwrap_or(""));
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("prompt upgrade: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_suggest(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut limit = 0usize;
    let mut ui = false;
    let mut open = false;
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
            "--limit" => match next_val(args, &mut i, "--limit").and_then(|v| v.parse().map_err(|_| "invalid --limit".to_string())) {
                Ok(v) => limit = v,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--ui" => ui = true,
            "--open" => open = true,
            "--json" => as_json = true,
            other => {
                eprintln!("prompt suggest: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(root) = root else {
        eprintln!("prompt suggest requires --root");
        return ExitCode::from(2);
    };
    match suggest_prompts(&root, limit) {
        Ok(mut result) => {
            if ui || open {
                let r_root = PathBuf::from(result["root"].as_str().unwrap_or("."));
                match crate::gen_ui::generate_from_suggest(
                    &r_root,
                    "suggest",
                    limit,
                    open,
                    Some(result.clone()),
                ) {
                    Ok(ui_out) => {
                        result["ui_surface"] = ui_out["ui_surface"].clone();
                    }
                    Err(e) => {
                        eprintln!("prompt suggest --ui: {e}");
                        return ExitCode::from(2);
                    }
                }
            }
            if as_json {
                println!("{}", serde_json::to_string_pretty(&result).unwrap_or_default());
            } else {
                let sugs = result["suggestions"].as_array().cloned().unwrap_or_default();
                let subs = result["subsystems_mapped"]
                    .as_array()
                    .map(|a| a.len())
                    .unwrap_or(0);
                println!(
                    "High-Leverage Project Map ({}/{} task(s) across {} subsystem(s)):",
                    sugs.len(),
                    result["total_leverage_tasks"],
                    subs
                );
                for (idx, item) in sugs.iter().enumerate() {
                    let ev: Vec<&str> = item["evidence"]
                        .as_array()
                        .map(|a| a.iter().filter_map(Value::as_str).collect())
                        .unwrap_or_default();
                    println!(
                        "{}. [W{} {}/{} · score={}] {}",
                        idx + 1,
                        item["wave"],
                        item["priority"].as_str().unwrap_or(""),
                        item["kind"].as_str().unwrap_or(""),
                        item["leverage_score"],
                        item["title"].as_str().unwrap_or("")
                    );
                    let preview = ev.iter().take(8).copied().collect::<Vec<_>>().join(", ");
                    println!("   evidence ({}): {preview}", ev.len());
                    println!("   prompt: {}", item["prompt"].as_str().unwrap_or(""));
                }
                if let Some(surf) = result.get("ui_surface") {
                    println!("   a2ui: {}", surf["a2ui_path"].as_str().unwrap_or(""));
                    println!("   cockpit: {}", surf["html_path"].as_str().unwrap_or(""));
                }
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("prompt suggest: {e}");
            ExitCode::from(2)
        }
    }
}

fn parse_translate_args(args: &[String]) -> Result<(crate::translator::TranslateRequest, bool), String> {
    let mut use_stdin = false;
    let mut as_json = false;
    let mut req = crate::translator::TranslateRequest {
        harness: Some("omp".to_string()),
        adapter: Some("harness".to_string()),
        persist_catalog: true,
        ..Default::default()
    };
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--stdin" => use_stdin = true,
            "--prompt" => req.prompt = next_val(args, &mut i, "--prompt")?.to_string(),
            "--root" => req.root = Some(PathBuf::from(next_val(args, &mut i, "--root")?)),
            "--harness" => req.harness = Some(next_val(args, &mut i, "--harness")?.to_string()),
            "--adapter" => req.adapter = Some(next_val(args, &mut i, "--adapter")?.to_string()),
            "--signature" => req.signature_string = Some(next_val(args, &mut i, "--signature")?.to_string()),
            "--no-persist" => req.persist_catalog = false,
            "--json" => as_json = true,
            other if !other.starts_with('-') && req.prompt.is_empty() => req.prompt = other.to_string(),
            other => return Err(format!("prompt translate: unknown arg {other:?}")),
        }
        i += 1;
    }
    if use_stdin {
        req.prompt = read_stdin_to_string()?;
    }
    Ok((req, as_json))
}

fn cli_translate(args: &[String]) -> ExitCode {
    let (req, as_json) = match parse_translate_args(args) {
        Ok(parsed) => parsed,
        Err(e) => { eprintln!("{e}"); return ExitCode::from(2); }
    };
    match crate::translator::translate_prompt(&req) {
        Ok(res) if as_json => {
            println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            ExitCode::SUCCESS
        }
        Ok(res) => {
            println!("{}", res.translated_prompt);
            ExitCode::SUCCESS
        }
        Err(e) => { eprintln!("prompt translate: {e}"); ExitCode::from(2) }
    }
}

fn parse_scope_args(rest: &[String]) -> (PathBuf, dmb_state::scope_contract::ScopeContract) {
    let mut root = std::env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
    let mut contract = dmb_state::scope_contract::ScopeContract {
        active: true,
        name: "active-delta".to_string(),
        updated_at: chrono::Utc::now().to_rfc3339(),
        ..Default::default()
    };
    let mut i = 0;
    while i < rest.len() {
        let key = rest[i].as_str();
        let Ok(val) = next_val(rest, &mut i, key) else {
            i += 1;
            continue;
        };
        apply_scope_flag(key, val, &mut root, &mut contract);
        i += 1;
    }
    (root, contract)
}

fn apply_scope_flag(
    key: &str,
    val: &str,
    root: &mut PathBuf,
    contract: &mut dmb_state::scope_contract::ScopeContract,
) {
    match key {
        "--root" => *root = PathBuf::from(val),
        "--name" => contract.name = val.to_string(),
        "--delta" => contract.delta_objective = val.to_string(),
        "--anchor" => contract.anchors.push(dmb_state::scope_contract::AnchorPin {
            path: val.to_string(),
            kind: "code".to_string(),
            reason: "Pinned read-only anchor".to_string(),
            read_only: true,
        }),
        "--allow" => contract.allow_paths.push(val.to_string()),
        "--forbid" => contract.forbid_paths.push(val.to_string()),
        "--max-files" => contract.max_files = val.parse().unwrap_or(0),
        "--max-lines" => contract.max_changed_lines = val.parse().unwrap_or(0),
        _ => {}
    }
}

fn cli_scope(args: &[String]) -> ExitCode {
    let sub = args.first().map(String::as_str).unwrap_or("show");
    let rest = args.get(1..).unwrap_or(&[]);
    let (root, contract) = parse_scope_args(rest);
    match sub {
        "show" | "status" => {
            let loaded = dmb_state::scope_contract::load_scope_contract(&root).unwrap_or_default();
            println!("{}", serde_json::to_string_pretty(&loaded).unwrap_or_default());
            ExitCode::SUCCESS
        }
        "clear" => match dmb_state::scope_contract::clear_scope_contract(&root) {
            Ok(removed) => { println!("{}", json!({"ok": true, "removed": removed})); ExitCode::SUCCESS }
            Err(e) => { eprintln!("prompt scope clear: {e}"); ExitCode::from(2) }
        },
        "set" => match dmb_state::scope_contract::save_scope_contract(&root, &contract) {
            Ok(path) => {
                println!("{}", json!({"ok": true, "path": path.to_string_lossy(), "contract": contract}));
                ExitCode::SUCCESS
            }
            Err(e) => { eprintln!("prompt scope set: {e}"); ExitCode::from(2) }
        },
        other => { eprintln!("prompt scope: expected show|set|clear (got {other:?})"); ExitCode::from(2) }
    }
}

fn cli_rot(args: &[String]) -> ExitCode {
    let mut input = crate::translator::ContextRotInput::default();
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--turns" => if let Ok(v) = next_val(args, &mut i, "--turns") { input.turn_count = v.parse().unwrap_or(0); },
            "--tokens" => if let Ok(v) = next_val(args, &mut i, "--tokens") { input.total_tokens = v.parse().unwrap_or(0); },
            "--failed-runs" => if let Ok(v) = next_val(args, &mut i, "--failed-runs") { input.failed_runs = v.parse().unwrap_or(0); },
            "--consecutive-failures" => if let Ok(v) = next_val(args, &mut i, "--consecutive-failures") { input.consecutive_failures = v.parse().unwrap_or(0); },
            "--scope-violations" => if let Ok(v) = next_val(args, &mut i, "--scope-violations") { input.scope_violations = v.parse().unwrap_or(0); },
            "--loss-nodes" => if let Ok(v) = next_val(args, &mut i, "--loss-nodes") { input.loss_nodes = v.parse().unwrap_or(0); },
            _ => {}
        }
        i += 1;
    }
    let report = crate::translator::assess_context_rot(&input);
    println!("{}", serde_json::to_string_pretty(&report).unwrap_or_default());
    ExitCode::SUCCESS
}

fn cli_checkpoint(args: &[String]) -> ExitCode {
    let sub = args.first().map(String::as_str).unwrap_or("list");
    let rest = if args.is_empty() { args } else { &args[1..] };
    let mut root = std::env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
    let mut label = "parallel-run".to_string();
    let mut ref_name = String::new();
    let mut i = 0;
    while i < rest.len() {
        match rest[i].as_str() {
            "--root" => if let Ok(v) = next_val(rest, &mut i, "--root") { root = PathBuf::from(v); },
            "--label" => if let Ok(v) = next_val(rest, &mut i, "--label") { label = v.to_string(); },
            "--ref" => if let Ok(v) = next_val(rest, &mut i, "--ref") { ref_name = v.to_string(); },
            _ => {}
        }
        i += 1;
    }
    match sub {
        "create" => match crate::translator::create_pre_parallel_git_checkpoint(&root, &label) {
            Ok(rec) => { println!("{}", serde_json::to_string_pretty(&rec).unwrap_or_default()); ExitCode::SUCCESS }
            Err(e) => { eprintln!("prompt checkpoint create: {e}"); ExitCode::from(2) }
        },
        "list" => match crate::translator::list_git_checkpoints(&root) {
            Ok(recs) => { println!("{}", serde_json::to_string_pretty(&json!({"checkpoints": recs})).unwrap_or_default()); ExitCode::SUCCESS }
            Err(e) => { eprintln!("prompt checkpoint list: {e}"); ExitCode::from(2) }
        },
        "rollback" => match crate::translator::rollback_git_checkpoint(&root, &ref_name) {
            Ok(sha) => { println!("{}", json!({"ok": true, "restored_sha": sha, "ref_name": ref_name})); ExitCode::SUCCESS }
            Err(e) => { eprintln!("prompt checkpoint rollback: {e}"); ExitCode::from(2) }
        },
        other => {
            eprintln!("prompt checkpoint: expected create|list|rollback (got {other:?})");
            ExitCode::from(2)
        }
    }
}
