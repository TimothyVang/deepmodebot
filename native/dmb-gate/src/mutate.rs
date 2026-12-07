use crate::f2p;
use dmb_core::process::which;
use regex::Regex;
use serde::Serialize;
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const INVALID_CAP_FACTOR: usize = 4;
const DEFAULT_MIN_SCORE: f64 = 0.6;
const OUTPUT_TAIL: usize = 4000;

const DOCS_SUFFIXES: &[&str] = &[
    "md", "mdx", "rst", "adoc", "txt", "json", "jsonc", "yml", "yaml", "toml", "ini", "cfg",
    "conf", "lock", "xml", "csv", "svg", "png", "jpg", "jpeg", "gif", "ico", "webp", "pdf",
];
const DOCS_NAMES: &[&str] = &[
    ".gitignore",
    ".gitattributes",
    ".editorconfig",
    ".npmrc",
    ".nvmrc",
    "license",
    "notice",
    "codeowners",
    "go.sum",
    "go.mod",
];
const KEYWORDS: &[&str] = &[
    "return", "and", "or", "not", "in", "is", "if", "elif", "else", "yield", "await", "typeof",
    "case", "lambda", "assert", "del", "raise", "while", "for", "with", "throw", "new", "delete",
    "void", "instanceof", "of", "import", "from", "print", "match", "let", "const", "var", "as",
    "where", "mut", "ref", "move", "break", "continue", "do", "extends",
];
const REGEX_WORDS: &[&str] = &[
    "return", "typeof", "case", "throw", "in", "of", "delete", "void", "do", "else", "yield",
    "await", "instanceof", "new",
];

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Mutant {
    pub file: String,
    pub lang: &'static str,
    pub line: usize,
    pub start: usize,
    pub end: usize,
    pub replacement: String,
    pub operator: &'static str,
    pub original: String,
    pub mutated: String,
}

#[derive(Clone, Debug, Serialize)]
pub struct MutantRecord {
    pub id: String,
    pub file: String,
    pub line: usize,
    pub operator: String,
    pub original: String,
    pub mutated: String,
    pub status: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub detail: Option<String>,
}

fn lang_for_ext(ext: &str) -> Option<&'static str> {
    match ext {
        "py" => Some("python"),
        "js" | "jsx" | "mjs" | "cjs" | "ts" | "tsx" | "mts" | "cts" => Some("js"),
        "go" => Some("go"),
        "rs" => Some("rust"),
        _ => None,
    }
}

fn blanked(chars: &mut [u8], start: usize, end: usize) {
    let len = chars.len();
    for b in &mut chars[start.min(len)..end.min(len)] {
        if *b != b'\r' && *b != b'\n' {
            *b = b' ';
        }
    }
}

fn mask_python(text: &str) -> String {
    let bytes = text.as_bytes();
    let mut out = bytes.to_vec();
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if b == b'#' {
            let start = i;
            while i < bytes.len() && bytes[i] != b'\n' {
                i += 1;
            }
            blanked(&mut out, start, i);
            continue;
        }
        if b == b'"' || b == b'\'' {
            let q = b;
            let triple = i + 2 < bytes.len() && bytes[i + 1] == q && bytes[i + 2] == q;
            let open_len = if triple { 3 } else { 1 };
            let mut k = i + open_len;
            while k < bytes.len() {
                if bytes[k] == b'\\' && k + 1 < bytes.len() {
                    k += 2;
                    continue;
                }
                if triple {
                    if k + 2 < bytes.len() && bytes[k] == q && bytes[k + 1] == q && bytes[k + 2] == q {
                        blanked(&mut out, i + 1, k + 2);
                        k += 3;
                        break;
                    }
                } else if bytes[k] == q {
                    blanked(&mut out, i + 1, k);
                    k += 1;
                    break;
                } else if bytes[k] == b'\n' {
                    blanked(&mut out, i + 1, k);
                    break;
                }
                k += 1;
            }
            i = k;
            continue;
        }
        i += 1;
    }
    String::from_utf8_lossy(&out).into_owned()
}

fn mask_c(text: &str, lang: &str) -> String {
    let bytes = text.as_bytes();
    let mut out = bytes.to_vec();
    let n = bytes.len();
    let mut i = 0;
    let mut prev: u8 = 0;
    let mut word = String::new();

    while i < n {
        let b = bytes[i];
        if b.is_ascii_whitespace() {
            i += 1;
            continue;
        }
        if b == b'/' && i + 1 < n && bytes[i + 1] == b'/' {
            let start = i;
            while i < n && bytes[i] != b'\n' {
                i += 1;
            }
            blanked(&mut out, start, i);
            continue;
        }
        if b == b'/' && i + 1 < n && bytes[i + 1] == b'*' {
            let start = i;
            i += 2;
            let mut depth = 1usize;
            while i < n && depth > 0 {
                if lang == "rust" && bytes[i] == b'/' && i + 1 < n && bytes[i + 1] == b'*' {
                    depth += 1;
                    i += 2;
                } else if bytes[i] == b'*' && i + 1 < n && bytes[i + 1] == b'/' {
                    depth -= 1;
                    i += 2;
                } else {
                    i += 1;
                }
            }
            blanked(&mut out, start, i);
            continue;
        }
        // Rust raw string r#"..."#
        if lang == "rust" && (b == b'r' || b == b'b') {
            let mut j = i;
            if bytes[j] == b'b' && j + 1 < n && bytes[j + 1] == b'r' {
                j += 2;
            } else if bytes[j] == b'r' {
                j += 1;
            } else {
                j = 0;
            }
            if j > i {
                let mut hashes = 0usize;
                while j < n && bytes[j] == b'#' {
                    hashes += 1;
                    j += 1;
                }
                if j < n && bytes[j] == b'"' {
                    let content_start = j + 1;
                    let mut close_pat = String::from("\"");
                    for _ in 0..hashes {
                        close_pat.push('#');
                    }
                    let end = text[content_start..]
                        .find(&close_pat)
                        .map(|p| content_start + p + close_pat.len())
                        .unwrap_or(n);
                    blanked(&mut out, content_start, end.saturating_sub(close_pat.len()));
                    i = end;
                    prev = b'"';
                    word.clear();
                    continue;
                }
            }
        }
        if b == b'"' || (b == b'\'' && lang == "js") {
            let q = b;
            let start = i + 1;
            i += 1;
            while i < n {
                if bytes[i] == b'\\' && i + 1 < n {
                    i += 2;
                    continue;
                }
                if bytes[i] == q {
                    blanked(&mut out, start, i);
                    i += 1;
                    break;
                }
                if bytes[i] == b'\n' && lang == "js" {
                    blanked(&mut out, start, i);
                    break;
                }
                i += 1;
            }
            prev = q;
            word.clear();
            continue;
        }
        if b == b'\'' {
            // Rust/Go char literal vs lifetime
            let mut k = i + 1;
            if k < n && bytes[k] == b'\\' {
                k += 2;
                while k < n && bytes[k] != b'\'' && bytes[k] != b'\n' && k - i < 12 {
                    k += 1;
                }
            } else if k < n {
                k += 1;
            }
            if k < n && bytes[k] == b'\'' {
                blanked(&mut out, i + 1, k);
                i = k + 1;
                prev = b'\'';
                word.clear();
                continue;
            }
            i += 1;
            prev = b'\'';
            word.clear();
            continue;
        }
        if b == b'`' && (lang == "js" || lang == "go") {
            let start = i + 1;
            i += 1;
            while i < n {
                if lang == "js" && bytes[i] == b'\\' && i + 1 < n {
                    i += 2;
                    continue;
                }
                if bytes[i] == b'`' {
                    blanked(&mut out, start, i);
                    i += 1;
                    break;
                }
                i += 1;
            }
            prev = b'`';
            word.clear();
            continue;
        }
        if b == b'/'
            && lang == "js"
            && (prev == 0
                || b"(,=:[!&|?{};+-*%<>~^".contains(&prev)
                || REGEX_WORDS.contains(&word.as_str()))
        {
            let mut k = i + 1;
            let mut in_cls = false;
            while k < n && bytes[k] != b'\n' && (in_cls || bytes[k] != b'/') {
                if bytes[k] == b'\\' && k + 1 < n {
                    k += 2;
                    continue;
                }
                if bytes[k] == b'[' {
                    in_cls = true;
                } else if bytes[k] == b']' {
                    in_cls = false;
                }
                k += 1;
            }
            if k < n && bytes[k] == b'/' {
                blanked(&mut out, i + 1, k);
                i = k + 1;
                prev = b')';
                word.clear();
                continue;
            }
        }
        if b.is_ascii_alphanumeric() || b == b'_' || b == b'$' {
            let s = i;
            while i < n && (bytes[i].is_ascii_alphanumeric() || bytes[i] == b'_' || bytes[i] == b'$') {
                i += 1;
            }
            word = text[s..i].to_string();
            prev = bytes[i - 1];
            continue;
        }
        prev = b;
        word.clear();
        i += 1;
    }
    String::from_utf8_lossy(&out).into_owned()
}

pub fn mask_source(text: &str, lang: &str) -> String {
    if lang == "python" {
        mask_python(text)
    } else {
        mask_c(text, lang)
    }
}

fn operand_before(masked: &str, idx: usize) -> bool {
    let before = masked[..idx].trim_end();
    let Some(last) = before.as_bytes().last().copied() else {
        return false;
    };
    if !(last.is_ascii_alphanumeric() || b"_$)]}\"'`".contains(&last)) {
        return false;
    }
    let word: String = before
        .chars()
        .rev()
        .take_while(|c| c.is_ascii_alphanumeric() || *c == '_')
        .collect::<String>()
        .chars()
        .rev()
        .collect();
    word.is_empty() || !KEYWORDS.contains(&word.as_str())
}

fn is_ident(b: u8) -> bool {
    b.is_ascii_alphanumeric() || b == b'_'
}

fn find_sites(masked: &str, lang: &str) -> Vec<(usize, usize, String, &'static str)> {
    let mut sites = Vec::new();
    let bytes = masked.as_bytes();
    let n = bytes.len();
    let py = lang == "python";

    // Equality & Relational & Logical & Arithmetic & Drop-Not
    let mut i = 0;
    while i < n {
        let b = bytes[i];
        // === / !==
        if !py && i + 2 < n && (bytes[i..i + 3] == *b"===" || bytes[i..i + 3] == *b"!==") {
            let prev_ok = i == 0 || !b"=!<>:".contains(&bytes[i - 1]);
            let next_ok = i + 3 >= n || bytes[i + 3] != b'=';
            if prev_ok && next_ok {
                let repl = if bytes[i] == b'=' { "!==" } else { "===" };
                sites.push((i, i + 3, repl.to_string(), "eq-swap"));
                i += 3;
                continue;
            }
        }
        // == / !=
        if i + 1 < n && (bytes[i..i + 2] == *b"==" || bytes[i..i + 2] == *b"!=") {
            let prev_ok = i == 0
                || if py {
                    !b"=!<>".contains(&bytes[i - 1])
                } else {
                    !b"=!<>:".contains(&bytes[i - 1])
                };
            let next_ok = i + 2 >= n || bytes[i + 2] != b'=';
            if prev_ok && next_ok {
                let repl = if bytes[i] == b'=' { "!=" } else { "==" };
                sites.push((i, i + 2, repl.to_string(), "eq-swap"));
                i += 2;
                continue;
            }
        }
        // <= / >= / < / >
        if b == b'<' || b == b'>' {
            let is_eq = i + 1 < n && bytes[i + 1] == b'=';
            let len = if is_eq { 2 } else { 1 };
            let ok = if py {
                let prev_ok = i == 0 || !b"<>=!-".contains(&bytes[i - 1]);
                let next_ok = i + len >= n
                    || (!is_eq && bytes[i + 1] != b && bytes[i + 1] != b'=')
                    || (is_eq && bytes[i + 2] != b'=');
                prev_ok && next_ok
            } else {
                let prev_ws = i > 0 && bytes[i - 1].is_ascii_whitespace();
                let next_ws = i + len < n && bytes[i + len].is_ascii_whitespace();
                prev_ws && next_ws
            };
            if ok {
                let repl = match (b, is_eq) {
                    (b'<', false) => "<=",
                    (b'<', true) => "<",
                    (b'>', false) => ">=",
                    _ => ">",
                };
                sites.push((i, i + len, repl.to_string(), "rel-swap"));
                i += len;
                continue;
            }
        }
        // && / ||
        if !py && i + 1 < n && (bytes[i..i + 2] == *b"&&" || bytes[i..i + 2] == *b"||") {
            let prev_ok = i == 0 || !b"&|".contains(&bytes[i - 1]);
            let next_ok = i + 2 >= n || !b"&|=".contains(&bytes[i + 2]);
            if prev_ok && next_ok && operand_before(masked, i) {
                let repl = if bytes[i] == b'&' { "||" } else { "&&" };
                sites.push((i, i + 2, repl.to_string(), "logic-swap"));
                i += 2;
                continue;
            }
        }
        // + / -
        if (b == b'+' || b == b'-') && i > 0 {
            let prev_b = bytes[i - 1];
            let next_b = bytes.get(i + 1).copied().unwrap_or(0);
            if !b"+-=".contains(&prev_b) && !b"+-=>".contains(&next_b) {
                let after = masked[i + 1..].trim_start();
                let after_ok = after
                    .as_bytes()
                    .first()
                    .is_some_and(|c| c.is_ascii_alphanumeric() || b"_$(\"'[`".contains(c));
                let is_exp = (prev_b == b'e' || prev_b == b'E')
                    && i >= 2
                    && bytes[i - 2].is_ascii_digit();
                if after_ok && !is_exp && operand_before(masked, i) {
                    let repl = if b == b'+' { "-" } else { "+" };
                    sites.push((i, i + 1, repl.to_string(), "arith-swap"));
                }
            }
        }
        // C-style unary `!`
        if !py && b == b'!' {
            let prev_ok = i == 0 || !(is_ident(bytes[i - 1]) || b")]!=<>".contains(&bytes[i - 1]));
            let next_ok = i + 1 >= n || !b"=![".contains(&bytes[i + 1]);
            if prev_ok && next_ok {
                sites.push((i, i + 1, String::new(), "drop-not"));
            }
        }
        // Word operators: and/or, True/False, true/false, not
        if b.is_ascii_alphabetic() && (i == 0 || !(is_ident(bytes[i - 1]) || bytes[i - 1] == b'.' || (!py && bytes[i - 1] == b'$'))) {
            let s = i;
            while i < n && (is_ident(bytes[i]) || (!py && bytes[i] == b'$')) {
                i += 1;
            }
            let w = &masked[s..i];
            if py {
                match w {
                    "and" => sites.push((s, i, "or".to_string(), "logic-swap")),
                    "or" => sites.push((s, i, "and".to_string(), "logic-swap")),
                    "True" => sites.push((s, i, "False".to_string(), "bool-swap")),
                    "False" => sites.push((s, i, "True".to_string(), "bool-swap")),
                    "not" => {
                        let mut end = i;
                        while end < n && bytes[end].is_ascii_whitespace() {
                            end += 1;
                        }
                        sites.push((s, end, String::new(), "drop-not"));
                    }
                    _ => {}
                }
            } else {
                match w {
                    "true" => sites.push((s, i, "false".to_string(), "bool-swap")),
                    "false" => sites.push((s, i, "true".to_string(), "bool-swap")),
                    _ => {}
                }
            }
            continue;
        }
        i += 1;
    }

    // Guard sites
    static GUARD_PY: OnceLock<Regex> = OnceLock::new();
    static GUARD_JS: OnceLock<Regex> = OnceLock::new();
    static GUARD_BLK: OnceLock<Regex> = OnceLock::new();
    let trimmed_end = masked.trim_end();
    let guard_cap = if py {
        GUARD_PY
            .get_or_init(|| Regex::new(r"^\s*(?:if|elif)\s+(.+?)\s*:$").expect("valid regex"))
            .captures(trimmed_end)
            .filter(|c| !c[1].contains("__name__"))
    } else if lang == "js" {
        GUARD_JS
            .get_or_init(|| Regex::new(r"\bif\s*\((.*)\)\s*\{?$").expect("valid regex"))
            .captures(trimmed_end)
    } else {
        GUARD_BLK
            .get_or_init(|| Regex::new(r"\bif\s+([^{]+?)\s*\{$").expect("valid regex"))
            .captures(trimmed_end)
            .filter(|c| {
                let cond = c[1].trim();
                !cond.starts_with("let ") && !(lang == "go" && cond.contains(';'))
            })
    };
    if let Some(cap) = guard_cap {
        let m = cap.get(1).expect("regex capture group");
        let cond = m.as_str().trim();
        let truths: &[(&str, &'static str)] = if py {
            &[("True", "guard-true"), ("False", "guard-false")]
        } else {
            &[("true", "guard-true"), ("false", "guard-false")]
        };
        for &(val, op) in truths {
            if cond != val {
                sites.push((m.start(), m.end(), val.to_string(), op));
            }
        }
    }

    // Return constant sites
    static RET_PY: OnceLock<Regex> = OnceLock::new();
    static RET_C: OnceLock<Regex> = OnceLock::new();
    static INT_RE: OnceLock<Regex> = OnceLock::new();
    let ret_cap = if py {
        RET_PY
            .get_or_init(|| Regex::new(r"^\s*return\s+(\S.*?)\s*$").expect("valid regex"))
            .captures(trimmed_end)
    } else {
        RET_C
            .get_or_init(|| Regex::new(r"^\s*(?:\}\s*)?return\s+([^;]+?)\s*;?\s*$").expect("valid regex"))
            .captures(trimmed_end)
    };
    if let Some(cap) = ret_cap {
        let m = cap.get(1).expect("valid regex");
        let expr = m.as_str();
        let int_re = INT_RE.get_or_init(|| Regex::new(r"^-?\d+$").expect("valid regex"));
        match expr {
            "True" => sites.push((m.start(), m.end(), "False".to_string(), "return-const")),
            "False" => sites.push((m.start(), m.end(), "True".to_string(), "return-const")),
            "true" => sites.push((m.start(), m.end(), "false".to_string(), "return-const")),
            "false" => sites.push((m.start(), m.end(), "true".to_string(), "return-const")),
            _ if int_re.is_match(expr) => {
                let v: i64 = expr.parse().unwrap_or(1);
                sites.push((
                    m.start(),
                    m.end(),
                    if v == 0 { "1" } else { "0" }.to_string(),
                    "return-const",
                ));
            }
            _ if expr.len() >= 3 => {
                let first = expr.as_bytes()[0];
                let last = expr.as_bytes()[expr.len() - 1];
                let valid_q = first == last && (first == b'"' || (first == b'\'' && (py || lang == "js")));
                if valid_q && expr[1..expr.len() - 1].trim().is_empty() {
                    let empty_q = format!("{}{}", first as char, first as char);
                    sites.push((m.start(), m.end(), empty_q, "return-const"));
                }
            }
            _ => {}
        }
    }

    sites
}

fn cutoff_line(masked_lines: &[&str], lang: &str) -> Option<usize> {
    for (idx, line) in masked_lines.iter().enumerate() {
        let t = line.trim_start();
        if (lang == "python" && t.starts_with("if __name__") && t.contains("=="))
            || (lang == "rust" && t.starts_with("#[cfg(test)]"))
        {
            return Some(idx + 1);
        }
    }
    None
}

pub fn file_mutants(path: &str, lang: &'static str, text: &str, changed: &BTreeSet<usize>) -> Vec<Mutant> {
    let original: Vec<&str> = text.split('\n').collect();
    let masked = mask_source(text, lang);
    let masked_lines: Vec<&str> = masked.split('\n').collect();
    let cutoff = cutoff_line(&masked_lines, lang);
    let mut seen: BTreeSet<(usize, String)> = BTreeSet::new();
    let mut out = Vec::new();
    for &num in changed {
        if num < 1 || num > original.len() || cutoff.is_some_and(|c| num >= c) {
            continue;
        }
        let line = original[num - 1];
        let mline = masked_lines.get(num - 1).copied().unwrap_or("");
        for (start, end, replacement, operator) in find_sites(mline, lang) {
            if end > line.len() || !line.is_char_boundary(start) || !line.is_char_boundary(end) {
                continue;
            }
            let mutated = format!("{}{}{}", &line[..start], replacement, &line[end..]);
            if mutated != line && seen.insert((num, mutated.clone())) {
                out.push(Mutant {
                    file: path.to_string(),
                    lang,
                    line: num,
                    start,
                    end,
                    replacement,
                    operator,
                    original: line.trim().to_string(),
                    mutated: mutated.trim().to_string(),
                });
            }
        }
    }
    out
}

fn mutated_bytes(text: &str, m: &Mutant) -> Vec<u8> {
    let mut lines: Vec<String> = text.split('\n').map(String::from).collect();
    if m.line >= 1 && m.line <= lines.len() {
        let line = &lines[m.line - 1];
        lines[m.line - 1] = format!("{}{}{}", &line[..m.start], m.replacement, &line[m.end..]);
    }
    lines.join("\n").into_bytes()
}

fn classify_path(path: &str) -> &'static str {
    if f2p::is_scratch(path) {
        return "ignored";
    }
    let parts: Vec<&str> = path.split('/').collect();
    let fname = parts.last().copied().unwrap_or("").to_ascii_lowercase();
    if f2p::is_test(path)
        || parts[..parts.len().saturating_sub(1)]
            .iter()
            .any(|p| matches!(*p, "test" | "tests" | "__tests__" | "spec"))
        || fname.contains(".spec.")
    {
        return "test";
    }
    let ext = Path::new(path)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    if fname.ends_with(".d.ts") || DOCS_SUFFIXES.contains(&ext.as_str()) || DOCS_NAMES.contains(&fname.as_str()) {
        return "docs";
    }
    if lang_for_ext(&ext).is_some() {
        "source"
    } else {
        "unsupported"
    }
}

fn hunk_lines(diff: &str) -> BTreeSet<usize> {
    static HUNK_RE: OnceLock<Regex> = OnceLock::new();
    let re = HUNK_RE.get_or_init(|| Regex::new(r"(?m)^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@").expect("valid regex"));
    let mut lines = BTreeSet::new();
    for cap in re.captures_iter(diff) {
        if let Ok(start) = cap[1].parse::<usize>() {
            let count = cap.get(2).and_then(|m| m.as_str().parse::<usize>().ok()).unwrap_or(1);
            for n in start..start + count {
                lines.insert(n);
            }
        }
    }
    lines
}

fn spread_mutants(mutants: Vec<Mutant>, seed: u64) -> Vec<Mutant> {
    let mut ordered = mutants;
    ordered.sort_by(|a, b| {
        a.file
            .cmp(&b.file)
            .then_with(|| a.line.cmp(&b.line))
            .then_with(|| a.start.cmp(&b.start))
            .then_with(|| a.operator.cmp(b.operator))
            .then_with(|| a.replacement.cmp(&b.replacement))
    });
    // Deterministic Fisher-Yates using SplitMix64
    let mut state = seed.wrapping_add(0x9e37_79b9_7f4a_7c15);
    let mut next_u64 = || {
        state = state.wrapping_add(0x9e37_79b9_7f4a_7c15);
        let mut z = state;
        z = (z ^ (z >> 30)).wrapping_mul(0xbf58_476d_1ce4_e5b9);
        z = (z ^ (z >> 27)).wrapping_mul(0x94d0_49bb_1331_11eb);
        z ^ (z >> 31)
    };
    for i in (1..ordered.len()).rev() {
        let j = (next_u64() as usize) % (i + 1);
        ordered.swap(i, j);
    }
    let mut seen = BTreeSet::new();
    let mut first = Vec::new();
    let mut rest = Vec::new();
    for m in ordered {
        if seen.insert((m.file.clone(), m.line)) {
            first.push(m);
        } else {
            rest.push(m);
        }
    }
    first.extend(rest);
    first
}

fn detect_command(root: &Path, lang: &str) -> Option<(&'static str, Vec<String>)> {
    match lang {
        "python" => {
            let py = if which("python3").is_some() {
                "python3"
            } else {
                "python"
            };
            if root.join("pytest.ini").is_file() || root.join(".pytest.ini").is_file() || which("pytest").is_some() {
                Some((
                    "pytest",
                    vec![
                        py.into(),
                        "-B".into(),
                        "-m".into(),
                        "pytest".into(),
                        "-x".into(),
                        "-q".into(),
                        "-p".into(),
                        "no:cacheprovider".into(),
                    ],
                ))
            } else {
                Some((
                    "unittest",
                    vec![py.into(), "-B".into(), "-m".into(), "unittest".into(), "discover".into(), "-f".into()],
                ))
            }
        }
        "js" => {
            if let Ok(raw) = fs::read_to_string(root.join("package.json")) {
                if let Ok(val) = serde_json::from_str::<Value>(&raw) {
                    if let Some(s) = val.pointer("/scripts/test").and_then(Value::as_str) {
                        if !s.to_ascii_lowercase().contains("no test specified") {
                            return Some(("npm", vec!["npm".into(), "test".into()]));
                        }
                    }
                }
            }
            Some(("node", vec!["node".into(), "--test".into(), "--test-reporter=tap".into()]))
        }
        "go" if root.join("go.mod").is_file() => {
            Some(("go", vec!["go".into(), "test".into(), "./...".into()]))
        }
        "rust" if root.join("Cargo.toml").is_file() => {
            Some(("cargo", vec!["cargo".into(), "test".into(), "--color".into(), "never".into()]))
        }
        _ => None,
    }
}

fn ran_nothing(runner: &str, output: &str) -> bool {
    static RE_UNITTEST: OnceLock<Regex> = OnceLock::new();
    static RE_NODE: OnceLock<Regex> = OnceLock::new();
    static RE_GO: OnceLock<Regex> = OnceLock::new();
    static RE_CARGO: OnceLock<Regex> = OnceLock::new();
    match runner {
        "unittest" => RE_UNITTEST.get_or_init(|| Regex::new(r"(?m)^Ran 0 tests? ").expect("valid regex")).is_match(output),
        "node" => RE_NODE.get_or_init(|| Regex::new(r"(?m)^# tests 0\s*$").expect("valid regex")).is_match(output),
        "go" => !RE_GO.get_or_init(|| Regex::new(r"(?m)^ok\s").expect("valid regex")).is_match(output),
        "cargo" => !RE_CARGO.get_or_init(|| Regex::new(r"(?m)^running [1-9]\d* tests?").expect("valid regex")).is_match(output),
        _ => false,
    }
}

fn is_compile_failure(lang: &str, output: &str) -> bool {
    static RE_GO: OnceLock<Regex> = OnceLock::new();
    static RE_RUST: OnceLock<Regex> = OnceLock::new();
    static RE_JS: OnceLock<Regex> = OnceLock::new();
    static RE_PY: OnceLock<Regex> = OnceLock::new();
    match lang {
        "go" => RE_GO.get_or_init(|| Regex::new(r"(?m)^FAIL\t\S+ \[(?:build|setup) failed\]").expect("valid regex")).is_match(output),
        "rust" => RE_RUST.get_or_init(|| Regex::new(r"(?m)^error(?:\[E\d+\])?: (?:could not compile|aborting due to)").expect("valid regex")).is_match(output),
        "js" => RE_JS.get_or_init(|| Regex::new(r"(?m)(?:^(?:SyntaxError: |.*ERR_(?:INVALID|UNSUPPORTED)_TYPESCRIPT_SYNTAX)|\berror TS\d+\b)").expect("valid regex")).is_match(output),
        "python" => RE_PY.get_or_init(|| Regex::new(r"(?m)^[ \t]*(?:E[ \t]+)?(?:SyntaxError|IndentationError|TabError):").expect("valid regex")).is_match(output),
        _ => false,
    }
}

fn copy_tree_files(root: &Path, names: &[String], dest: &Path) -> Result<(), String> {
    fs::create_dir_all(dest).map_err(|e| e.to_string())?;
    for name in names {
        let src = root.join(name);
        let dst = dest.join(name);
        if let Some(p) = dst.parent() {
            fs::create_dir_all(p).map_err(|e| e.to_string())?;
        }
        if src.is_file() {
            fs::copy(&src, &dst).map_err(|e| format!("copy {name}: {e}"))?;
        }
    }
    Ok(())
}

fn normalize_min_score(raw: f64) -> Result<f64, String> {
    if !raw.is_finite() || raw <= 0.0 || raw > 100.0 {
        return Err("min_score must be finite and within (0.0, 100.0]".to_string());
    }
    Ok(if raw > 1.0 { raw / 100.0 } else { raw })
}

fn validate_gate_params(timeout_s: f64, min_score: f64) -> Result<f64, String> {
    if !timeout_s.is_finite() || timeout_s <= 0.0 {
        return Err("test timeout must be positive and finite".to_string());
    }
    normalize_min_score(min_score)
}

pub fn run_mutation_gate(
    root: &Path,
    base_ref: &str,
    test_cmd: Option<&str>,
    max_mutants: usize,
    timeout_s: f64,
    seed: u64,
    min_score: f64,
) -> Value {
    let mut violations: Vec<String> = Vec::new();
    let mut notes: Vec<String> = Vec::new();
    let mut records: Vec<MutantRecord> = Vec::new();
    let mut base_sha = String::new();
    let mut baseline_info = Value::Null;
    let mut norm_min_score = min_score;

    let res: Result<(), String> = (|| {
        norm_min_score = validate_gate_params(timeout_s, min_score)?;
        let resolved = dmb_core::paths::real_path(root);
        let top_b = f2p::git_bytes(&resolved, &["rev-parse", "--show-toplevel"])?;
        let top = dmb_core::paths::real_path(Path::new(String::from_utf8_lossy(&top_b).trim()));
        if dmb_core::paths::norm_compare_key(&resolved) != dmb_core::paths::norm_compare_key(&top) {
            return Err("--root must be the Git worktree root".to_string());
        }
        base_sha = String::from_utf8_lossy(&f2p::git_bytes(
            &resolved,
            &["rev-parse", "--verify", "--end-of-options", &format!("{base_ref}^{{commit}}")],
        )?)
        .trim()
        .to_string();
        if !f2p::git_bytes(&resolved, &["ls-files", "--unmerged", "-z"])?.is_empty() {
            return Err("unmerged index".to_string());
        }

        let tracked = f2p::git_paths(&f2p::git_bytes(
            &resolved,
            &["diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", &base_sha, "--"],
        )?);
        let untracked = f2p::git_paths(&f2p::git_bytes(
            &resolved,
            &["ls-files", "--others", "--exclude-standard", "-z"],
        )?);
        let mut all_changed = tracked;
        all_changed.extend(untracked.iter().cloned());

        let mut sources: BTreeMap<String, String> = BTreeMap::new();
        let mut mutants: Vec<Mutant> = Vec::new();
        let mut others: Vec<String> = Vec::new();
        for path in &all_changed {
            match classify_path(path) {
                "source" => {
                    let full = f2p::path_at(&resolved, path)?;
                    if !full.is_file() {
                        continue;
                    }
                    let Ok(text) = fs::read_to_string(&full) else {
                        notes.push(format!("unmutable-file: {path} is not UTF-8"));
                        others.push(path.clone());
                        continue;
                    };
                    let ext = Path::new(path)
                        .extension()
                        .and_then(|e| e.to_str())
                        .unwrap_or("")
                        .to_ascii_lowercase();
                    let lang = lang_for_ext(&ext).expect("checked invariant");
                    let lines: BTreeSet<usize> = if untracked.contains(path) {
                        (1..=text.lines().count().max(1)).collect()
                    } else {
                        let d = f2p::git_bytes(
                            &resolved,
                            &["diff", "--no-ext-diff", "--no-renames", "--no-color", "-U0", &base_sha, "--", path],
                        )?;
                        hunk_lines(&String::from_utf8_lossy(&d))
                    };
                    let found = file_mutants(path, lang, &text, &lines);
                    if found.is_empty() {
                        notes.push(format!("no-mutable-lines: {path}"));
                        others.push(path.clone());
                    }
                    sources.insert(path.clone(), text);
                    mutants.extend(found);
                }
                "unsupported" => {
                    notes.push(format!("unsupported-language: {path}"));
                    others.push(path.clone());
                }
                _ => {}
            }
        }

        if mutants.is_empty() {
            notes.push("no-mutable-lines".to_string());
            if !others.is_empty() {
                violations.push(format!(
                    "no-mutable-lines: changed files have no mutable lines: {}",
                    others.join(", ")
                ));
            }
            return Ok(());
        }

        let override_words = match test_cmd {
            Some(c) => Some(f2p::command_words(c)?),
            None => None,
        };
        let mut commands: BTreeMap<&str, (&str, Vec<String>)> = BTreeMap::new();
        let langs: BTreeSet<&str> = mutants.iter().map(|m| m.lang).collect();
        for lang in langs {
            let det = if let Some(ref ov) = override_words {
                Some(("custom", ov.clone()))
            } else {
                detect_command(&resolved, lang)
            };
            let Some(cmd) = det else {
                violations.push(format!(
                    "test-command-error: no test command detected for {lang}; pass --test-cmd"
                ));
                return Ok(());
            };
            commands.insert(lang, cmd);
        }

        let listed = f2p::git_bytes(
            &resolved,
            &["ls-files", "-z", "--cached", "--others", "--exclude-standard"],
        )?;
        let tree_names: Vec<String> = f2p::git_paths(&listed)
            .into_iter()
            .filter(|n| !f2p::is_scratch(n) && resolved.join(n).exists())
            .collect();

        let tmp_parent = f2p::path_at(&resolved, ".scratch/tmp")?;
        let run_ws = f2p::TempWorkspace::new(&tmp_parent, "mutate-")?;
        let scratch_tmp = run_ws.path.join("tmp");
        fs::create_dir_all(&scratch_tmp).map_err(|e| e.to_string())?;
        let cargo_target = run_ws.path.join("cargo-target");

        // Baseline check
        {
            let copy_dir = run_ws.path.join("baseline");
            copy_tree_files(&resolved, &tree_names, &copy_dir)?;
            let mut seen_argv: BTreeSet<Vec<String>> = BTreeSet::new();
            for (&lang, (runner, argv)) in &commands {
                if !seen_argv.insert(argv.clone()) {
                    continue;
                }
                let (code, output) =
                    f2p::run_test_cmd(argv, &copy_dir, &scratch_tmp, timeout_s, &cargo_target);
                let tail: String = output.chars().rev().take(OUTPUT_TAIL).collect::<String>().chars().rev().collect();
                if code.is_none() {
                    violations.push(format!("baseline-timeout: {lang} tests exceeded {timeout_s}s on the unmutated tree"));
                    baseline_info = json!({"command": argv, "exit_code": null, "output": tail});
                    return Ok(());
                }
                let cv = code.expect("checked invariant");
                if cv != 0 {
                    violations.push(format!("baseline-red: {lang} tests fail on the unmutated tree (exit {cv})"));
                    baseline_info = json!({"command": argv, "exit_code": cv, "output": tail});
                    return Ok(());
                }
                if ran_nothing(runner, &output) {
                    violations.push(format!("baseline-red: {lang} test command executed no tests"));
                    baseline_info = json!({"command": argv, "exit_code": cv, "output": tail});
                    return Ok(());
                }
            }
            let _ = fs::remove_dir_all(&copy_dir);
        }

        // Evaluate spread mutants
        let mut valid = 0usize;
        let mut invalid = 0usize;
        let cap = max_mutants.saturating_mul(INVALID_CAP_FACTOR);
        for m in spread_mutants(mutants, seed) {
            if valid >= max_mutants || invalid >= cap {
                break;
            }
            let copy_dir = run_ws.path.join(format!("m{}", records.len() + 1));
            copy_tree_files(&resolved, &tree_names, &copy_dir)?;
            let data = mutated_bytes(&sources[&m.file], &m);
            let target_file = f2p::path_at(&copy_dir, &m.file)?;
            fs::write(&target_file, &data).map_err(|e| e.to_string())?;
            let (_, argv) = &commands[m.lang];
            let (code, output) =
                f2p::run_test_cmd(argv, &copy_dir, &scratch_tmp, timeout_s, &cargo_target);
            let _ = fs::remove_dir_all(&copy_dir);
            let (status, detail) = match code {
                None => ("timeout", Some(output)),
                Some(0) => ("survived", None),
                Some(_) if is_compile_failure(m.lang, &output) => {
                    ("invalid", Some("does not compile".to_string()))
                }
                Some(_) => ("killed", None),
            };
            records.push(MutantRecord {
                id: format!("m{}", records.len() + 1),
                file: m.file,
                line: m.line,
                operator: m.operator.to_string(),
                original: m.original,
                mutated: m.mutated,
                status: status.to_string(),
                detail: detail.map(|d| d.chars().rev().take(OUTPUT_TAIL).collect::<String>().chars().rev().collect()),
            });
            if status == "invalid" {
                invalid += 1;
            } else {
                valid += 1;
            }
        }
        if invalid >= cap {
            notes.push(format!("invalid-cap: stopped after {invalid} invalid mutants"));
        }
        Ok(())
    })();

    if let Err(e) = res {
        violations.push(if e.starts_with("test-command-error") {
            e
        } else {
            format!("mutation-error: {e}")
        });
    }

    let killed = records.iter().filter(|r| r.status == "killed").count();
    let survived_all: Vec<&MutantRecord> = records.iter().filter(|r| r.status == "survived").collect();
    let survived_boundary: Vec<&MutantRecord> = survived_all
        .iter()
        .copied()
        .filter(|r| r.operator == "rel-swap")
        .collect();
    let survived: Vec<&MutantRecord> = survived_all
        .iter()
        .copied()
        .filter(|r| r.operator != "rel-swap")
        .collect();
    let timeouts: Vec<&MutantRecord> = records.iter().filter(|r| r.status == "timeout").collect();
    let invalid = records.iter().filter(|r| r.status == "invalid").count();
    let evaluated = killed + survived_all.len() + timeouts.len();

    let mut score: Option<f64> = None;
    if !records.is_empty() && violations.is_empty() {
        if evaluated == 0 {
            violations.push("no-valid-mutants: every candidate mutant was invalid".to_string());
        } else {
            let sc = killed as f64 / evaluated as f64;
            score = Some(sc);
            for t in &timeouts {
                violations.push(format!(
                    "timeout: {}:{} : {} => {} ({})",
                    t.file, t.line, t.original, t.mutated, t.operator
                ));
            }
            if sc < norm_min_score {
                for s in &survived {
                    violations.push(format!(
                        "survived-mutant: {}:{}: {} => {} ({})",
                        s.file, s.line, s.original, s.mutated, s.operator
                    ));
                }
                for b in &survived_boundary {
                    violations.push(format!(
                        "survived-boundary: {}:{}: {} => {} ({})",
                        b.file, b.line, b.original, b.mutated, b.operator
                    ));
                }
            } else if !survived_all.is_empty() {
                notes.push(format!(
                    "survivors-tolerated: score {:.2} >= --min-score {} ({} survived, {} survived_boundary)",
                    sc,
                    norm_min_score,
                    survived.len(),
                    survived_boundary.len()
                ));
            }
        }
    }

    let ok = violations.is_empty();
    let mut out = json!({
        "ok": ok,
        "base": base_sha,
        "score": score,
        "killed": killed,
        "survived": survived,
        "survived_boundary": survived_boundary,
        "invalid": invalid,
        "timeouts": timeouts,
        "mutants": records,
        "violations": violations,
        "notes": notes,
    });
    if !baseline_info.is_null() {
        out["baseline"] = baseline_info;
    }
    out
}

struct MutateCliArgs {
    root: PathBuf,
    base: String,
    test_cmd: Option<String>,
    max_mutants: usize,
    timeout: f64,
    seed: u64,
    min_score: f64,
    as_json: bool,
}

fn parse_min_score_arg(raw: Option<&String>) -> Result<f64, String> {
    let Some(val) = raw else {
        return Err("--min-score requires a finite number in (0.0, 100.0]".to_string());
    };
    let parsed = val
        .parse::<f64>()
        .map_err(|_| format!("invalid --min-score {val:?}"))?;
    normalize_min_score(parsed)
        .map_err(|_| format!("--min-score must be finite and in (0.0, 100.0] (got {val:?})"))
}

fn parse_mutate_cli(args: &[String]) -> Result<MutateCliArgs, String> {
    let mut idx = usize::from(args.first().map(String::as_str) == Some("run"));
    let mut cfg = MutateCliArgs {
        root: PathBuf::from("."),
        base: String::new(),
        test_cmd: None,
        max_mutants: 8,
        timeout: 60.0,
        seed: 0,
        min_score: DEFAULT_MIN_SCORE,
        as_json: false,
    };
    while idx < args.len() {
        let next = args.get(idx + 1);
        match (args[idx].as_str(), next) {
            ("--root", Some(v)) => { cfg.root = PathBuf::from(v); idx += 2; }
            ("--base", Some(v)) => { cfg.base = v.clone(); idx += 2; }
            ("--test-cmd", Some(v)) => { cfg.test_cmd = Some(v.clone()); idx += 2; }
            ("--max-mutants", Some(v)) => { cfg.max_mutants = v.parse().unwrap_or(8).max(1); idx += 2; }
            ("--timeout", Some(v)) => { cfg.timeout = v.parse().unwrap_or(60.0); idx += 2; }
            ("--seed", Some(v)) => { cfg.seed = v.parse().unwrap_or(0); idx += 2; }
            ("--min-score", val) => { cfg.min_score = parse_min_score_arg(val)?; idx += 2; }
            ("--json", _) => { cfg.as_json = true; idx += 1; }
            _ => idx += 1,
        }
    }
    if cfg.base.is_empty() {
        return Err("run requires --base REF".to_string());
    }
    Ok(cfg)
}

pub fn run(args: &[String]) -> ExitCode {
    let cfg = match parse_mutate_cli(args) {
        Ok(c) => c,
        Err(msg) => {
            eprintln!("dmb-gate mutate: {msg}");
            return ExitCode::from(2);
        }
    };
    let as_json = cfg.as_json;
    let res = run_mutation_gate(
        &cfg.root,
        &cfg.base,
        cfg.test_cmd.as_deref(),
        cfg.max_mutants,
        cfg.timeout,
        cfg.seed,
        cfg.min_score,
    );
    let ok = res.get("ok").and_then(Value::as_bool).unwrap_or(false);
    if as_json {
        println!("{}", serde_json::to_string(&res).expect("valid json"));
    } else {
        if let Some(ms) = res.get("mutants").and_then(Value::as_array) {
            for e in ms {
                println!(
                    "{:8} {}:{}: {} => {}",
                    e["status"].as_str().unwrap_or(""),
                    e["file"].as_str().unwrap_or(""),
                    e["line"].as_u64().unwrap_or(0),
                    e["original"].as_str().unwrap_or(""),
                    e["mutated"].as_str().unwrap_or(""),
                );
            }
        }
        if let Some(vs) = res.get("violations").and_then(Value::as_array) {
            for v in vs {
                if let Some(s) = v.as_str() {
                    eprintln!("{s}");
                }
            }
        }
        if ok {
            let sc = res
                .get("score")
                .and_then(Value::as_f64)
                .map(|s| format!("{s:.2}"))
                .unwrap_or_else(|| "n/a".to_string());
            println!(
                "mutation: ok (score {sc}, killed {}, invalid {})",
                res["killed"].as_u64().unwrap_or(0),
                res["invalid"].as_u64().unwrap_or(0)
            );
        }
    }
    if ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn generates_mutants_across_operators_and_skips_comments_strings_and_cfg_test() {
        let rs = r#"pub fn check(a: i32, b: i32, flag: bool) -> bool {
    // a == b should be ignored
    let msg = "a == b and true";
    if a < b && !flag {
        return true;
    }
    a + b == 10
}
#[cfg(test)]
mod tests {
    fn t() { let _ = 1 == 1; }
}
"#;
        let all: BTreeSet<usize> = (1..=12).collect();
        let ms = file_mutants("src/lib.rs", "rust", rs, &all);
        let ops: BTreeSet<&str> = ms.iter().map(|m| m.operator).collect();
        assert!(ops.contains("rel-swap"), "{ops:?}");
        assert!(ops.contains("logic-swap"), "{ops:?}");
        assert!(ops.contains("drop-not"), "{ops:?}");
        assert!(ops.contains("guard-true"), "{ops:?}");
        assert!(ops.contains("bool-swap") || ops.contains("return-const"), "{ops:?}");
        assert!(ops.contains("arith-swap"), "{ops:?}");
        assert!(ops.contains("eq-swap"), "{ops:?}");
        // Comments (line 2), string literal (line 3), and #[cfg(test)] (lines >= 9) must have 0 mutants
        assert!(!ms.iter().any(|m| m.line == 2 || m.line == 3 || m.line >= 9), "{ms:?}");
    }

    #[test]
    fn rejects_invalid_min_score_and_recognizes_ts_and_indented_py_compile_failures() {
        for bad in ["NaN", "inf", "-inf", "-0.1", "0", "0.0", "100.1", "abc"] {
            let code = run(&[
                "run".into(),
                "--base".into(),
                "HEAD".into(),
                "--min-score".into(),
                bad.into(),
            ]);
            assert_eq!(code, ExitCode::from(2), "expected exit 2 for --min-score {bad:?}");
        }
        assert_eq!(
            run(&["run".into(), "--base".into(), "HEAD".into(), "--min-score".into()]),
            ExitCode::from(2),
            "missing --min-score value must exit 2"
        );

        assert!(is_compile_failure(
            "js",
            "src/app.ts(12,5): error TS2322: Type 'string' is not assignable to type 'number'."
        ));
        assert!(is_compile_failure(
            "js",
            "src/app.ts:4:9 - error TS1005: ';' expected."
        ));
        assert!(is_compile_failure("python", "  SyntaxError: invalid syntax"));
        assert!(is_compile_failure("python", "    IndentationError: unexpected indent"));
        assert!(is_compile_failure("python", "\tTabError: inconsistent use of tabs and spaces"));
        assert!(is_compile_failure("python", "E     SyntaxError: invalid syntax"));
        assert!(!is_compile_failure("python", "AssertionError: 1 != 2"));
        assert!(!is_compile_failure("js", "AssertionError: expected 1 to equal 2"));
    }

    #[test]
    fn normalizes_percentage_min_score_and_rejects_zero() {
        assert!(validate_gate_params(10.0, 0.0).is_err());
        assert!(validate_gate_params(10.0, -5.0).is_err());
        assert!((validate_gate_params(10.0, 80.0).unwrap() - 0.8).abs() < 1e-9);
        assert!((validate_gate_params(10.0, 100.0).unwrap() - 1.0).abs() < 1e-9);
        assert!((validate_gate_params(10.0, 0.75).unwrap() - 0.75).abs() < 1e-9);
        assert!((parse_min_score_arg(Some(&"85".to_string())).unwrap() - 0.85).abs() < 1e-9);
        assert!(parse_min_score_arg(Some(&"0".to_string())).is_err());
    }
}
