use dmb_gate_base::changes::Changes;
use dmb_gate_base::util::{glob_match, json_escape, parallel_map, parallel_map_limited, strip_xml_comments};
use dmb_core::process::new_command;
use std::collections::BTreeSet;
use std::fs;
use std::path::{Path, PathBuf};
use std::io::Read;
use std::process::{Command, ExitCode, Stdio};
use std::thread;
use std::time::{Duration, Instant};

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Finding {
    pub severity: &'static str,
    pub rule: &'static str,
    pub file: String,
    pub line: usize,
    pub message: String,
    pub fix: &'static str,
}

const BRANCH_BASES: &[&str] = &["origin/HEAD", "origin/main", "origin/master", "main", "master"];
const JS_EXTS: &[&str] = &["js", "mjs", "cjs", "jsx", "ts", "tsx"];
const DIFF_EXEMPT_DIRS: &[&str] = &[".deepmodebot", "scripts", "docs", "evals"];

fn extension(rel: &str) -> &str {
    Path::new(rel).extension().and_then(|s| s.to_str()).unwrap_or("")
}

const GUARDRAIL_CONFIGS: &[&str] = &[
    ".deepmodebot/ci.yml",
    ".deepmodebot/policy.xml",
    ".github/dependabot.yml",
    "ruff.toml",
    ".ruff.toml",
    "pyproject.toml",
    "tsconfig.json",
    "biome.json",
    "eslint.config.js",
    "eslint.config.mjs",
    ".eslintrc.json",
    ".prettierrc",
    ".pre-commit-config.yaml",
    "lefthook.yml",
];

fn git(root: &Path, args: &[&str]) -> Option<(bool, String)> {
    let out = new_command("git")
        .arg("-C")
        .arg(root)
        .args(args)
        .output()
        .ok()?;
    Some((
        out.status.success(),
        String::from_utf8_lossy(&out.stdout).into_owned(),
    ))
}

fn merge_base(root: &Path, base: &str) -> Option<String> {
    if base.starts_with('-') {
        return None;
    }
    let (ok, id) = git(root, &["merge-base", "HEAD", base])?;
    ok.then(|| id.trim().to_owned())
}

fn git_paths(root: &Path, args: &[&str]) -> impl Iterator<Item = String> {
    git(root, args)
        .filter(|(ok, _)| *ok)
        .into_iter()
        .flat_map(|(_, paths)| {
            paths.split_terminator('\0').map(str::to_owned).collect::<Vec<_>>()
        })
}

fn change_scope(
    root: &Path,
    staged: bool,
    explicit: &[String],
    base: Option<&str>,
) -> Result<(Vec<String>, Option<String>), String> {
    let head = git(root, &["rev-parse", "--verify", "HEAD"])
        .and_then(|(ok, id)| ok.then(|| id.trim().to_owned()));
    if !explicit.is_empty() {
        let mut set = BTreeSet::new();
        for raw in explicit {
            for part in raw.split(',') {
                let mut n = part.trim().replace('\\', "/");
                while let Some(rest) = n.strip_prefix("./") {
                    n = rest.to_string();
                }
                let n = n.trim_start_matches('/').to_string();
                if !n.is_empty() {
                    set.insert(n);
                }
            }
        }
        return Ok((set.into_iter().collect(), head));
    }
    if staged {
        let files = git_paths(root, &["diff", "--cached", "--name-only", "-z", "--diff-filter=ACMR"]).collect();
        return Ok((files, head));
    }
    let mut paths: BTreeSet<_> = git_paths(root, &["ls-files", "--others", "--exclude-standard", "-z"]).collect();
    let branch_base = if let Some(base) = base {
        Some(merge_base(root, base).ok_or_else(|| format!("cannot resolve a merge base for {base:?}"))?)
    } else if let Some(head) = head.as_deref().filter(|_| paths.is_empty()) {
        if git_paths(root, &["diff", head, "--name-only", "-z"]).next().is_none() {
            BRANCH_BASES.iter().filter_map(|base| merge_base(root, base)).find(|base| base != head)
        } else {
            None
        }
    } else {
        None
    };
    if let Some(base) = branch_base.as_deref().filter(|b| Some(*b) != head.as_deref()) {
        let range = format!("{base}..HEAD");
        paths.extend(git_paths(root, &["diff", &range, "--name-only", "-z", "--diff-filter=ACMR"]));
    }
    let baseline = branch_base.or(head);
    paths.extend(git_paths(root, &[
        "diff", baseline.as_deref().unwrap_or("--cached"), "--name-only", "-z", "--diff-filter=ACMR",
    ]));
    Ok((paths.into_iter().collect(), baseline))
}

fn added_lines_for_file(changes: &Changes, rel: &str, baseline: Option<&str>, text: &str) -> Vec<(usize, String)> {
    if !changes.staged {
        let full = changes.root.join(rel);
        let Ok(meta) = fs::symlink_metadata(&full) else {
            return Vec::new();
        };
        if meta.file_type().is_symlink() || !meta.is_file() || meta.len() > 1_048_576 {
            return Vec::new();
        }
        if baseline.is_none() || !changes.is_tracked(rel) {
            return text.lines().enumerate().map(|(i, l)| (i + 1, l.to_owned())).collect();
        }
    }
    let Some(diff) = changes.diff(rel) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    let mut cur_line: usize = 0;
    for raw in diff.lines() {
        if let Some(rest) = raw.strip_prefix("@@ ") {
            if let Some(plus_idx) = rest.find('+') {
                let after = &rest[plus_idx + 1..];
                let num: String = after.chars().take_while(|c| c.is_ascii_digit()).collect();
                if let Ok(n) = num.parse::<usize>() {
                    cur_line = n;
                }
            }
        } else if cur_line != 0 && raw.starts_with('+') {
            out.push((cur_line, raw[1..].to_string()));
            cur_line += 1;
        }
    }
    out
}

pub(crate) fn is_test_file(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    let (dirs, file) = low.rsplit_once('/').unwrap_or(("", &low));
    dirs.split('/').any(|dir| matches!(dir, "test" | "tests" | "spec" | "__tests__"))
        || file.rsplit_once('.').is_some_and(|(stem, ext)| {
            !ext.is_empty() && (stem.strip_prefix("test_").is_some_and(|s| !s.is_empty())
                || ["_test", ".test", ".spec"].iter().any(|suffix| stem.strip_suffix(suffix).is_some_and(|s| !s.is_empty())))
        })
}

fn is_test_target(rel: &str, ext: &str) -> bool {
    if !matches!(ext, "py" | "go" | "rs") && !JS_EXTS.contains(&ext) {
        return false;
    }
    let low = rel.to_ascii_lowercase();
    let mut parts = low.rsplit('/');
    let stem = parts.next().and_then(|file| file.rsplit_once('.')).map_or("", |(stem, _)| stem);
    if ext == "go" {
        return stem.ends_with("_test");
    }
    if stem.starts_with("test_") || ["_test", ".test", ".spec"].iter().any(|suffix| stem.ends_with(suffix)) {
        return true;
    }
    if JS_EXTS.contains(&ext) {
        return parts.any(|dir| dir == "__tests__");
    }
    ext == "rs" && (parts.next() == Some("tests") || stem == "main" && parts.next() == Some("tests"))
}

fn empty_test_finding(rel: &str) -> Finding {
    Finding {
        severity: "P1",
        rule: "empty-test-file",
        file: rel.to_owned(),
        line: 1,
        message: "Test file contains no test definitions.".into(),
        fix: "Add a behavioral test or move helpers out of the test target.",
    }
}

fn is_alnum_run(s: &str, min_len: usize) -> bool {
    s.len() >= min_len
        && s.bytes()
            .take(min_len)
            .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
}

fn has_secret(line: &str) -> Option<(&'static str, &'static str)> {
    let trim = line.trim();
    if trim.starts_with("re.compile(") || trim.contains("SECRET_PATTERNS") {
        return None;
    }
    if line.contains("-----BEGIN ") && line.contains("PRIVATE KEY-----") {
        let idx = line.find("-----BEGIN ").unwrap_or(0);
        let before = line[..idx].trim_end();
        if !before.ends_with('"') && !before.ends_with('\'') && !before.ends_with("r\"") {
            return Some(("secret-private-key", "Private key PEM block detected."));
        }
    }
    if let Some(pos) = line.find("AKIA") {
        let tail = &line[pos + 4..];
        if tail.len() >= 16
            && tail
                .bytes()
                .take(16)
                .all(|b| b.is_ascii_uppercase() || b.is_ascii_digit())
        {
            return Some(("secret-aws-key", "Hardcoded AWS access key detected."));
        }
    }
    for (prefix, min_len, rule, msg) in [
        ("ghp_", 30usize, "secret-github-token", "Hardcoded GitHub PAT detected."),
        ("github_pat_", 20, "secret-github-token", "Hardcoded GitHub PAT detected."),
        ("sk-ant-", 20, "secret-anthropic-key", "Hardcoded Anthropic API key detected."),
        ("sk-proj-", 20, "secret-openai-key", "Hardcoded OpenAI API key detected."),
        ("AIza", 35, "secret-google-key", "Hardcoded Google API key detected."),
        ("sk_live_", 16, "secret-stripe-key", "Hardcoded Stripe live key detected."),
    ] {
        if let Some(pos) = line.find(prefix) {
            let tail = &line[pos + prefix.len()..];
            if is_alnum_run(tail, min_len) {
                return Some((rule, msg));
            }
        }
    }
    None
}

fn contains_unquoted(line: &str, needle: &str) -> bool {
    let mut start = 0;
    while let Some(rel) = line[start..].find(needle) {
        let idx = start + rel;
        let prev = line[..idx].chars().next_back();
        let next = line[idx + needle.len()..].chars().next();
        let quoted = matches!(prev, Some('"' | '\'' | '`'))
            && matches!(next, Some('"' | '\'' | '`'));
        if !quoted {
            return true;
        }
        start = idx + needle.len();
    }
    false
}
fn is_js_ident_byte(b: u8) -> bool {
    b.is_ascii_alphanumeric() || b == b'_' || b == b'$'
}

fn scrub_js_code_line(line: &str) -> String {
    let bytes = line.as_bytes();
    let mut out = String::with_capacity(line.len());
    let mut quote: Option<u8> = None;
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' && i + 1 < bytes.len() {
                out.push_str("  ");
                i += 2;
                continue;
            }
            if b == q {
                out.push(b as char);
                quote = None;
            } else {
                out.push(' ');
            }
            i += 1;
            continue;
        }
        if b == b'/' && i + 1 < bytes.len() && bytes[i + 1] == b'/' {
            break;
        }
        if b == b'/' && i + 1 < bytes.len() && bytes[i + 1] == b'*' {
            if let Some(rel_end) = line[i + 2..].find("*/") {
                let span = rel_end + 4;
                for _ in 0..span {
                    out.push(' ');
                }
                i += span;
                continue;
            } else {
                break;
            }
        }
        if matches!(b, b'\'' | b'"' | b'`') {
            quote = Some(b);
            out.push(b as char);
            i += 1;
            continue;
        }
        let ch = line[i..].chars().next().unwrap_or(' ');
        out.push(ch);
        i += ch.len_utf8();
    }
    out
}

fn has_exact_word(haystack: &str, word: &str) -> bool {
    let bytes = haystack.as_bytes();
    let mut from = 0;
    while let Some(rel) = haystack[from..].find(word) {
        let pos = from + rel;
        let end = pos + word.len();
        from = end;
        let prev_ok = pos == 0 || !is_js_ident_byte(bytes[pos - 1]);
        let next_ok = end >= bytes.len() || !is_js_ident_byte(bytes[end]);
        if prev_ok && next_ok {
            return true;
        }
    }
    false
}

fn has_client_env_secret(line: &str) -> bool {
    let bytes = line.as_bytes();
    for prefix in ["NEXT_PUBLIC_", "VITE_", "EXPO_PUBLIC_", "NUXT_PUBLIC_"] {
        let mut from = 0;
        while let Some(rel) = line[from..].find(prefix) {
            let pos = from + rel;
            from = pos + prefix.len();
            if pos > 0 && is_js_ident_byte(bytes[pos - 1]) {
                continue;
            }
            let ident: String = line[pos..]
                .chars()
                .take_while(|c| c.is_ascii_alphanumeric() || *c == '_' || *c == '$')
                .collect();
            if ident
                .bytes()
                .all(|b| b.is_ascii_uppercase() || b.is_ascii_digit() || b == b'_')
                && ["SECRET", "PRIVATE_KEY", "SERVICE_ROLE", "DATABASE_URL", "WEBHOOK_SECRET"]
                    .iter()
                    .any(|suf| ident.contains(suf))
            {
                return true;
            }
        }
    }
    false
}

fn has_llm_browser_key(js: &str) -> bool {
    let needle = "dangerouslyAllowBrowser";
    let bytes = js.as_bytes();
    let mut from = 0;
    while let Some(rel) = js[from..].find(needle) {
        let pos = from + rel;
        let end = pos + needle.len();
        from = end;
        if pos > 0 && is_js_ident_byte(bytes[pos - 1]) {
            continue;
        }
        let rest = js[end..].trim_start();
        let Some(after_colon) = rest.strip_prefix(':') else { continue };
        let val = after_colon.trim_start();
        if let Some(after_true) = val.strip_prefix("true") {
            if !after_true.bytes().next().map(is_js_ident_byte).unwrap_or(false) {
                return true;
            }
        }
    }
    false
}

fn has_legacy_implements_do(js: &str) -> bool {
    let bytes = js.as_bytes();
    let mut from = 0;
    while let Some(rel) = js[from..].find("class") {
        let pos = from + rel;
        let end = pos + "class".len();
        from = end;
        if pos > 0 && is_js_ident_byte(bytes[pos - 1]) {
            continue;
        }
        if !matches!(bytes.get(end), Some(b' ' | b'\t')) {
            continue;
        }
        let header_end = js[end..].find('{').map(|i| end + i).unwrap_or(js.len());
        let header = &js[end..header_end];
        let hbytes = header.as_bytes();
        let mut hfrom = 0;
        while let Some(irel) = header[hfrom..].find("implements") {
            let ipos = hfrom + irel;
            let iend = ipos + "implements".len();
            hfrom = iend;
            let prev_ok = ipos == 0 || !is_js_ident_byte(hbytes[ipos - 1]);
            let next_ok = matches!(hbytes.get(iend), Some(b' ' | b'\t'));
            if prev_ok && next_ok && has_exact_word(&header[iend..], "DurableObject") {
                return true;
            }
        }
    }
    false
}

fn has_workers_ctx_destructure(js: &str) -> bool {
    let bytes = js.as_bytes();
    for kw in ["const", "let", "var"] {
        let mut from = 0;
        while let Some(rel) = js[from..].find(kw) {
            let pos = from + rel;
            let end = pos + kw.len();
            from = end;
            if pos > 0 && is_js_ident_byte(bytes[pos - 1]) {
                continue;
            }
            if end < bytes.len() && is_js_ident_byte(bytes[end]) {
                continue;
            }
            let rest = js[end..].trim_start();
            let Some(after_open) = rest.strip_prefix('{') else { continue };
            let Some(close_idx) = after_open.find('}') else { continue };
            let inner = &after_open[..close_idx];
            if !has_exact_word(inner, "waitUntil") {
                continue;
            }
            let after_brace = after_open[close_idx + 1..].trim_start();
            let Some(after_eq) = after_brace.strip_prefix('=') else { continue };
            if after_eq.starts_with('=') {
                continue;
            }
            let rhs = after_eq.trim_start();
            if let Some(after_ctx) = rhs.strip_prefix("ctx") {
                if !after_ctx.bytes().next().map(is_js_ident_byte).unwrap_or(false) {
                    return true;
                }
            }
        }
    }
    false
}

pub fn scan_added_lines(rel: &str, lines: &[(usize, String)], out: &mut Vec<Finding>) {
    scan_added_lines_ctx(rel, None, lines, &[], out);
}

pub fn scan_added_lines_with_source(
    rel: &str,
    full_text: &str,
    lines: &[(usize, String)],
    out: &mut Vec<Finding>,
) {
    let rs_ranges = if extension(rel).eq_ignore_ascii_case("rs") {
        rust_cfg_test_ranges(full_text)
    } else {
        Vec::new()
    };
    scan_added_lines_ctx(rel, Some(full_text), lines, &rs_ranges, out);
}

fn compact_sparse_source(lines: &[(usize, String)]) -> String {
    let mut out = String::new();
    for (idx, (_, s)) in lines.iter().enumerate() {
        if idx > 0 {
            out.push('\n');
        }
        out.push_str(s);
    }
    out
}

fn skip_single_line_quote(bytes: &[u8], start: usize, line: &mut usize) -> usize {
    let q = bytes[start];
    let mut i = start + 1;
    while i < bytes.len() {
        let b = bytes[i];
        if b == b'\\' && i + 1 < bytes.len() {
            if bytes[i + 1] == b'\n' {
                *line += 1;
            }
            i += 2;
            continue;
        }
        if b == b'\n' {
            return i;
        }
        i += 1;
        if b == q {
            break;
        }
    }
    i
}

fn skip_raw_backtick(bytes: &[u8], start: usize, line: &mut usize) -> usize {
    let mut i = start + 1;
    while i < bytes.len() {
        if bytes[i] == b'\n' {
            *line += 1;
        }
        i += 1;
        if bytes[i - 1] == b'`' {
            break;
        }
    }
    i
}

fn skip_js_regex_literal(bytes: &[u8], start: usize) -> usize {
    let mut i = start + 1;
    let mut in_class = false;
    while i < bytes.len() {
        let b = bytes[i];
        if b == b'\n' {
            return i;
        }
        if b == b'\\' && i + 1 < bytes.len() && bytes[i + 1] != b'\n' {
            i += 2;
            continue;
        }
        if b == b'[' {
            in_class = true;
        } else if b == b']' {
            in_class = false;
        } else if b == b'/' && !in_class {
            i += 1;
            while i < bytes.len() && bytes[i].is_ascii_alphabetic() {
                i += 1;
            }
            return i;
        }
        i += 1;
    }
    i
}

fn skip_triple_quoted_span(bytes: &[u8], start: usize, line: &mut usize) -> usize {
    let q = bytes[start];
    let mut i = start + 3;
    while i < bytes.len() {
        if bytes[i] == b'\n' {
            *line += 1;
        }
        if bytes.get(i..i + 3) == Some(&[q, q, q]) {
            return i + 3;
        }
        let escaped_nl = bytes[i] == b'\\' && bytes.get(i + 1) == Some(&b'\n');
        if escaped_nl {
            *line += 1;
        }
        i += if bytes[i] == b'\\' && i + 1 < bytes.len() { 2 } else { 1 };
    }
    i
}

fn python_suppression_lines(text: &str) -> BTreeSet<usize> {
    let needles = ["# noqa", "# type: ignore", "# pyright: ignore"];
    let bytes = text.as_bytes();
    let mut hits = BTreeSet::new();
    let mut line = 1usize;
    let mut i = 0usize;
    while i < bytes.len() {
        let b = bytes[i];
        if b == b'\n' {
            line += 1;
            i += 1;
        } else if matches!(b, b'"' | b'\'') && bytes.get(i..i + 3) == Some(&[b, b, b]) {
            i = skip_triple_quoted_span(bytes, i, &mut line);
        } else if matches!(b, b'"' | b'\'') {
            i = skip_single_line_quote(bytes, i, &mut line);
        } else if b == b'#' {
            let end = text[i..].find('\n').map_or(bytes.len(), |p| i + p);
            if needles.iter().any(|n| text[i..end].contains(n)) {
                hits.insert(line);
            }
            i = end;
        } else {
            i += 1;
        }
    }
    hits
}

fn has_js_ts_directive(comment_body: &str) -> bool {
    const DIRECTIVES: &[&str] = &["@ts-ignore", "@ts-expect-error", "eslint-disable", "biome-ignore"];
    DIRECTIVES.iter().any(|dir| {
        comment_body.match_indices(dir).any(|(idx, _)| {
            comment_body[..idx]
                .chars()
                .next_back()
                .map_or(true, |c| !c.is_ascii_alphanumeric() && c != '_' && c != '-')
        })
    })
}

fn is_go_nolint_directive(comment_body: &str) -> bool {
    let rest = comment_body
        .strip_prefix("nolint")
        .or_else(|| comment_body.strip_prefix(" nolint"));
    rest.is_some_and(|r| r.is_empty() || r.starts_with(':') || r.starts_with(char::is_whitespace))
}

fn scan_block_comment(
    text: &str,
    start: usize,
    line: &mut usize,
    hits: &mut BTreeSet<usize>,
    pred: fn(&str) -> bool,
) -> usize {
    let start_ln = *line;
    let (body_end, next_i) = match text[start + 2..].find("*/") {
        Some(p) => (start + 2 + p, start + 4 + p),
        None => (text.len(), text.len()),
    };
    let body = &text[start + 2..body_end];
    let newlines = text.as_bytes()[start..next_i].iter().filter(|&&c| c == b'\n').count();
    if pred(body) {
        for ln in start_ln..=start_ln + newlines {
            hits.insert(ln);
        }
    }
    *line += newlines;
    next_i
}

fn css_suppression_lines(text: &str) -> BTreeSet<usize> {
    let bytes = text.as_bytes();
    let mut hits = BTreeSet::new();
    let mut line = 1usize;
    let mut i = 0usize;
    while i < bytes.len() {
        let b = bytes[i];
        if b == b'\n' {
            line += 1;
            i += 1;
        } else if matches!(b, b'"' | b'\'') {
            i = skip_single_line_quote(bytes, i, &mut line);
        } else if bytes.get(i..i + 2) == Some(b"/*") {
            i = scan_block_comment(text, i, &mut line, &mut hits, has_js_ts_directive);
        } else {
            i += 1;
        }
    }
    hits
}

fn go_suppression_lines(text: &str) -> BTreeSet<usize> {
    let bytes = text.as_bytes();
    let mut hits = BTreeSet::new();
    let mut line = 1usize;
    let mut i = 0usize;
    while i < bytes.len() {
        let b = bytes[i];
        if b == b'\n' {
            line += 1;
            i += 1;
        } else if matches!(b, b'"' | b'\'') {
            i = skip_single_line_quote(bytes, i, &mut line);
        } else if b == b'`' {
            i = skip_raw_backtick(bytes, i, &mut line);
        } else if bytes.get(i..i + 2) == Some(b"//") {
            let end = text[i..].find('\n').map_or(bytes.len(), |p| i + p);
            if is_go_nolint_directive(&text[i + 2..end]) {
                hits.insert(line);
            }
            i = end;
        } else if bytes.get(i..i + 2) == Some(b"/*") {
            i = scan_block_comment(text, i, &mut line, &mut hits, is_go_nolint_directive);
        } else {
            i += 1;
        }
    }
    hits
}

fn step_js_template(
    bytes: &[u8],
    i: usize,
    line: &mut usize,
    brace_depth: usize,
    tpl_stack: &mut Vec<usize>,
    in_tpl: &mut bool,
    can_regex: &mut bool,
) -> usize {
    let b = bytes[i];
    if b == b'\n' {
        *line += 1;
        return i + 1;
    }
    if b == b'\\' && i + 1 < bytes.len() {
        if bytes[i + 1] == b'\n' {
            *line += 1;
        }
        return i + 2;
    }
    if bytes.get(i..i + 2) == Some(b"${") {
        tpl_stack.push(brace_depth);
        *in_tpl = false;
        *can_regex = true;
        return i + 2;
    }
    if b == b'`' {
        *in_tpl = false;
        *can_regex = false;
    }
    i + 1
}

fn is_js_regex_keyword(word: &str) -> bool {
    matches!(
        word,
        "return" | "case" | "throw" | "typeof" | "void" | "delete"
            | "in" | "of" | "instanceof" | "new" | "yield" | "await" | "else" | "do"
    )
}

fn step_js_code_token(
    text: &str,
    i: usize,
    brace_depth: &mut usize,
    tpl_stack: &mut Vec<usize>,
    in_tpl: &mut bool,
    can_regex: &mut bool,
) -> usize {
    let bytes = text.as_bytes();
    let b = bytes[i];
    if b == b'{' {
        *brace_depth += 1;
        *can_regex = true;
        return i + 1;
    }
    if b == b'}' {
        if tpl_stack.last() == Some(brace_depth) {
            tpl_stack.pop();
            *in_tpl = true;
        } else {
            *brace_depth = brace_depth.saturating_sub(1);
            *can_regex = false;
        }
        return i + 1;
    }
    if is_js_ident_byte(b) {
        let mut end = i + 1;
        while end < bytes.len() && is_js_ident_byte(bytes[end]) {
            end += 1;
        }
        *can_regex = is_js_regex_keyword(&text[i..end]);
        return end;
    }
    if matches!(bytes.get(i..i + 2), Some(b"++" | b"--")) {
        *can_regex = false;
        return i + 2;
    }
    *can_regex = matches!(
        b,
        b'(' | b',' | b'=' | b':' | b'[' | b'!' | b'&' | b'|' | b'?'
            | b';' | b'+' | b'-' | b'*' | b'/' | b'%' | b'~' | b'^' | b'<' | b'>'
    );
    i + text[i..].chars().next().map_or(1, char::len_utf8)
}

fn js_ts_suppression_lines(text: &str) -> BTreeSet<usize> {
    let bytes = text.as_bytes();
    let mut hits = BTreeSet::new();
    let mut line = 1usize;
    let mut i = 0usize;
    let mut in_tpl = false;
    let mut can_regex = true;
    let mut brace_depth = 0usize;
    let mut tpl_stack: Vec<usize> = Vec::new();
    while i < bytes.len() {
        if in_tpl {
            i = step_js_template(bytes, i, &mut line, brace_depth, &mut tpl_stack, &mut in_tpl, &mut can_regex);
            continue;
        }
        let b = bytes[i];
        if matches!(b, b' ' | b'\t' | b'\r') {
            i += 1;
        } else if b == b'\n' {
            line += 1;
            i += 1;
        } else if bytes.get(i..i + 2) == Some(b"//") {
            let end = text[i..].find('\n').map_or(bytes.len(), |p| i + p);
            if has_js_ts_directive(&text[i + 2..end]) {
                hits.insert(line);
            }
            i = end;
        } else if bytes.get(i..i + 2) == Some(b"/*") {
            i = scan_block_comment(text, i, &mut line, &mut hits, has_js_ts_directive);
        } else if matches!(b, b'"' | b'\'') {
            i = skip_single_line_quote(bytes, i, &mut line);
            can_regex = false;
        } else if b == b'`' {
            in_tpl = true;
            i += 1;
        } else if b == b'/' && can_regex {
            i = skip_js_regex_literal(bytes, i);
            can_regex = false;
        } else {
            i = step_js_code_token(text, i, &mut brace_depth, &mut tpl_stack, &mut in_tpl, &mut can_regex);
        }
    }
    hits
}

fn rust_suppression_lines(text: &str, rs_test_ranges: &[(usize, usize)]) -> BTreeSet<usize> {
    let toks = source_tokens(text, "rs");
    let mut hits = BTreeSet::new();
    for i in 0..toks.len() {
        let bracket_idx = if token_sequence(&toks, i, &["#", "[", "allow", "("]) {
            Some(i + 1)
        } else if token_sequence(&toks, i, &["#", "!", "[", "allow", "("]) {
            Some(i + 2)
        } else {
            None
        };
        let Some(bi) = bracket_idx else { continue };
        let close = toks[bi].pair.unwrap_or(bi);
        for ln in toks[i].line..=toks[close].line {
            if !rs_test_ranges.iter().any(|&(s, e)| ln >= s && ln <= e) {
                hits.insert(ln);
            }
        }
    }
    hits
}

fn suppression_message_for_ext(ext: &str) -> Option<&'static str> {
    match ext {
        "py" => Some("Inline Python lint/type suppression added."),
        "ts" | "tsx" | "js" | "jsx" | "mjs" | "cjs" | "css" => {
            Some("Inline JS/TS/CSS lint/type suppression added.")
        }
        "rs" => Some("Inline Rust lint suppression (`#[allow(`) added in production code."),
        "go" => Some("Inline Go lint suppression (`//nolint`) added."),
        _ => None,
    }
}

fn full_source_suppression_lines(
    ext: &str,
    test_file: bool,
    rs_test_ranges: &[(usize, usize)],
    text: &str,
) -> BTreeSet<usize> {
    if test_file {
        return BTreeSet::new();
    }
    match ext {
        "py" => python_suppression_lines(text),
        "ts" | "tsx" | "js" | "jsx" | "mjs" | "cjs" => js_ts_suppression_lines(text),
        "css" => css_suppression_lines(text),
        "go" => go_suppression_lines(text),
        "rs" => rust_suppression_lines(text, rs_test_ranges),
        _ => BTreeSet::new(),
    }
}

fn compute_suppression_line_set(
    ext: &str,
    test_file: bool,
    full_text: Option<&str>,
    lines: &[(usize, String)],
    rs_test_ranges: &[(usize, usize)],
) -> BTreeSet<usize> {
    if let Some(t) = full_text {
        return full_source_suppression_lines(ext, test_file, rs_test_ranges, t);
    }
    let compact = compact_sparse_source(lines);
    let compact_ranges: Vec<(usize, usize)> = if ext == "rs" && !rs_test_ranges.is_empty() {
        lines
            .iter()
            .enumerate()
            .filter(|(_, (orig, _))| rs_test_ranges.iter().any(|&(s, e)| *orig >= s && *orig <= e))
            .map(|(idx, _)| (idx + 1, idx + 1))
            .collect()
    } else {
        Vec::new()
    };
    full_source_suppression_lines(ext, test_file, &compact_ranges, &compact)
        .into_iter()
        .filter_map(|compact_ln| lines.get(compact_ln.saturating_sub(1)).map(|(orig_ln, _)| *orig_ln))
        .collect()
}

fn scan_added_lines_ctx(
    rel: &str,
    full_text: Option<&str>,
    lines: &[(usize, String)],
    rs_test_ranges: &[(usize, usize)],
    out: &mut Vec<Finding>,
) {
    let ext_owned = Path::new(rel)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    let ext = ext_owned.as_str();
    let test_file = is_test_file(rel);
    let suppression_lines = compute_suppression_line_set(ext, test_file, full_text, lines, rs_test_ranges);

    for (ln, line) in lines {
        let in_test_ctx = test_file
            || rs_test_ranges
                .iter()
                .any(|&(start, end)| *ln >= start && *ln <= end);
        if let Some((rule, msg)) = has_secret(line) {
            out.push(Finding {
                severity: "P0",
                rule,
                file: rel.to_string(),
                line: *ln,
                message: msg.to_string(),
                fix: "Remove key material and rotate; load from env or secret manager.",
            });
        }
        if (ext == "yml" || ext == "yaml")
            && rel.starts_with(".github/workflows/")
            && line.contains("uses:")
            && (line.contains("@main") || line.contains("@master"))
        {
            out.push(Finding {
                severity: "P1",
                rule: "supply-chain-unpinned-action",
                file: rel.to_string(),
                line: *ln,
                message: "GitHub Action pinned to mutable @main/@master branch.".to_string(),
                fix: "Pin to full 40-char commit SHA with version comment.",
            });
        }
        if !in_test_ctx && suppression_lines.contains(ln) {
            if let Some(message) = suppression_message_for_ext(ext) {
                out.push(Finding {
                    severity: "P1",
                    rule: "suppression-comment",
                    file: rel.to_string(),
                    line: *ln,
                    message: message.to_string(),
                    fix: "Fix root cause instead of suppressing.",
                });
            }
        }
        if !in_test_ctx && matches!(ext, "ts" | "tsx")
            && (contains_unquoted(line, " as any")
                || contains_unquoted(line, " as unknown as "))
        {
            out.push(Finding {
                severity: "P1",
                rule: "ts-unsafe-cast",
                file: rel.to_string(),
                line: *ln,
                message: "Unsafe TypeScript cast added.".to_string(),
                fix: "Use a type guard or validated schema.",
            });
        }
        if !in_test_ctx && ext == "rs" && contains_unquoted(line, ".unwrap()") {
            out.push(Finding {
                severity: "P1",
                rule: "rust-prod-unwrap",
                file: rel.to_string(),
                line: *ln,
                message: "Unwrap call in non-test Rust code.".to_string(),
                fix: "Propagate with `?` or handle explicitly.",
            });
        }
        if !test_file && ext == "go" && contains_unquoted(line, "_ = err") {
            out.push(Finding {
                severity: "P1",
                rule: "go-ignored-err",
                file: rel.to_string(),
                line: *ln,
                message: "Swallowed Go error (`_ = err`).".to_string(),
                fix: "Check and return or handle `err`.",
            });
        }
        if !in_test_ctx && has_client_env_secret(line) {
            out.push(Finding {
                severity: "P0",
                rule: "client-env-secret",
                file: rel.to_string(),
                line: *ln,
                message: "Client-exposed env prefix names a secret/private/DB credential.".to_string(),
                fix: "Keep secrets in server-only env vars behind a server route or Action.",
            });
        }
        let js_code = if !in_test_ctx && matches!(ext, "js" | "mjs" | "cjs" | "ts" | "tsx" | "jsx" | "svelte" | "vue") {
            scrub_js_code_line(line)
        } else {
            String::new()
        };
        if !in_test_ctx && !js_code.is_empty() && has_llm_browser_key(&js_code) {
            out.push(Finding {
                severity: "P0",
                rule: "llm-browser-key-exposure",
                file: rel.to_string(),
                line: *ln,
                message: "`dangerouslyAllowBrowser: true` exposes provider API keys in client bundles.".to_string(),
                fix: "Proxy LLM SDK calls through a server route or Durable Object.",
            });
        }
        if !in_test_ctx && matches!(ext, "js" | "mjs" | "ts" | "tsx") && has_legacy_implements_do(&js_code) {
            out.push(Finding {
                severity: "P1",
                rule: "workers-legacy-implements-do",
                file: rel.to_string(),
                line: *ln,
                message: "Legacy `implements DurableObject` omits `this.ctx` and `this.env`.".to_string(),
                fix: "Import `DurableObject` from `cloudflare:workers` and use `extends DurableObject<Env>`.",
            });
        }
        if !in_test_ctx && matches!(ext, "js" | "mjs" | "ts" | "tsx") && has_workers_ctx_destructure(&js_code) {
            out.push(Finding {
                severity: "P1",
                rule: "workers-ctx-destructure",
                file: rel.to_string(),
                line: *ln,
                message: "Destructuring `waitUntil` from `ctx` throws `Illegal invocation` at runtime.".to_string(),
                fix: "Call `ctx.waitUntil(...)` directly on `ctx`.",
            });
        }
        if !in_test_ctx && matches!(ext, "js" | "mjs" | "cjs" | "ts" | "tsx" | "jsx")
            && (contains_unquoted(line, ".innerHTML =")
                || contains_unquoted(line, "dangerouslySetInnerHTML")
                || contains_unquoted(line, "eval("))
        {
            out.push(Finding {
                severity: "P1",
                rule: "security-unsafe-sink",
                file: rel.to_string(),
                line: *ln,
                message: "Unsafe dynamic sink (`eval`/`innerHTML`/`dangerouslySetInnerHTML`)."
                    .to_string(),
                fix: "Use textContent or sanitized DOM nodes.",
            });
        }
    }
    if ext == "yml" || ext == "yaml" {
        let norm = rel.replace('\\', "/");
        if norm == ".github/dependabot.yml" || norm == ".github/dependabot.yaml" {
            for (ln, line) in lines {
                let eco_line = line
                    .trim_start()
                    .trim_start_matches('-')
                    .trim_start()
                    .starts_with("package-ecosystem:");
                if eco_line {
                    let full = lines
                        .iter()
                        .map(|(_, s)| s.as_str())
                        .collect::<Vec<_>>()
                        .join("\n");
                    if !full.contains("cooldown:") {
                        out.push(Finding {
                            severity: "P2",
                            rule: "supply-chain-dependabot-cooldown",
                            file: rel.to_string(),
                            line: *ln,
                            message: "Dependabot config adds ecosystem without `cooldown` window.".to_string(),
                            fix: "Add `cooldown: { default-days: 7 }` to mitigate freshly published package compromises.",
                        });
                    }
                    break;
                }
            }
        }
    }
}

#[derive(Clone, Copy)]
struct Token<'a> {
    value: &'a str,
    line: usize,
    pair: Option<usize>,
}

fn source_tokens<'a>(text: &'a str, ext: &str) -> Vec<Token<'a>> {
    let rust = ext == "rs";
    let python = ext == "py";
    let bytes = text.as_bytes();
    let mut tokens: Vec<Token<'_>> = Vec::new();
    let mut stack = Vec::new();
    let (mut i, mut line) = (0, 1);
    while i < bytes.len() {
        let start = i;
        let c = bytes[i];
        i += 1;
        let mut literal = false;
        if c.is_ascii_whitespace() {
            line += usize::from(c == b'\n');
            continue;
        }
        if if python { c == b'#' } else { bytes[start..].starts_with(b"//") } {
            while i < bytes.len() && bytes[i] != b'\n' {
                i += 1;
            }
            continue;
        }
        if !python && bytes[start..].starts_with(b"/*") {
            i += 1;
            let mut depth = 1;
            while i < bytes.len() && depth != 0 {
                if bytes[i..].starts_with(b"*/") {
                    depth -= 1;
                    i += 2;
                } else if rust && bytes[i..].starts_with(b"/*") {
                    depth += 1;
                    i += 2;
                } else {
                    line += usize::from(bytes[i] == b'\n');
                    i += 1;
                }
            }
            continue;
        }
        let quote = if rust && c == b'r' {
            i + bytes[i..].iter().take_while(|b| **b == b'#').count()
        } else {
            start
        };
        if quote != start && bytes.get(quote) == Some(&b'"') {
            literal = true;
            let hashes = &bytes[start + 1..quote];
            i = quote + 1;
            while i < bytes.len() {
                i += 1;
                if bytes[i - 1] == b'"' && bytes[i..].starts_with(hashes) {
                    i += hashes.len();
                    break;
                }
            }
        } else if python && matches!(c, b'\'' | b'"') && bytes.get(i..i + 2) == Some(&[c, c]) {
            literal = true;
            i += 2;
            while i < bytes.len() {
                if bytes.get(i..i + 3) == Some(&[c, c, c]) {
                    i += 3;
                    break;
                }
                i += if bytes[i] == b'\\' && i + 1 < bytes.len() { 2 } else { 1 };
            }
        } else if c == b'"' || c == b'`' || c == b'\'' && !rust {
            literal = true;
            while i < bytes.len() {
                let b = bytes[i];
                i += 1;
                if b == c {
                    break;
                }
                if b == b'\\' && !(c == b'`' && ext == "go") && i < bytes.len() {
                    i += 1;
                }
            }
        } else if rust && c == b'\'' {
            let char_end = if bytes.get(i) == Some(&b'\\') {
                bytes[i + 1..].iter().take(12).position(|b| *b == b'\'').map(|n| i + n + 1)
            } else {
                text[i..].chars().next().map(|ch| i + ch.len_utf8())
            };
            if let Some(end) = char_end.filter(|end| bytes.get(*end) == Some(&b'\'')) {
                literal = true;
                i = end + 1;
            }
        } else if is_js_ident_byte(c) || !c.is_ascii() {
            while i < bytes.len() && (is_js_ident_byte(bytes[i]) || !bytes[i].is_ascii()) {
                i += 1;
            }
        } else if matches!(bytes.get(start..start + 2), Some(b"=>" | b"->" | b"::")) {
            i += 1;
        }
        let value = if literal { "<literal>" } else { &text[start..i] };
        let index = tokens.len();
        let mut pair = None;
        match value {
            "{" | "(" | "[" => stack.push(index),
            "}" | ")" | "]" => {
                if let Some(&open) = stack.last() {
                    if matches!((tokens[open].value, value), ("{", "}") | ("(", ")") | ("[", "]")) {
                        stack.pop();
                        tokens[open].pair = Some(index);
                        pair = Some(open);
                    }
                }
            }
            _ => {}
        }
        tokens.push(Token { value, line, pair });
        if literal {
            line += bytes[start..i].iter().filter(|b| **b == b'\n').count();
        }
    }
    tokens
}

fn token_sequence(tokens: &[Token<'_>], at: usize, pattern: &[&str]) -> bool {
    tokens.get(at..at + pattern.len()).is_some_and(|items| {
        items.iter().zip(pattern).all(|(token, expected)| token.value == *expected)
    })
}

fn next_top_level(tokens: &[Token<'_>], mut at: usize, end: usize, stops: &[&str]) -> usize {
    while at < end && !stops.contains(&tokens[at].value) {
        at = tokens[at].pair.filter(|pair| *pair > at).unwrap_or(at) + 1;
    }
    at.min(end)
}

fn rust_before_attributes(tokens: &[Token<'_>], mut at: usize) -> usize {
    while at >= 2 && tokens[at - 1].value == "]" {
        let Some(open) = tokens[at - 1].pair else { break };
        if open == 0 || tokens[open - 1].value != "#" {
            break;
        }
        at = open - 1;
    }
    at
}

fn rust_after_attributes(tokens: &[Token<'_>], mut at: usize) -> usize {
    while token_sequence(tokens, at, &["#", "["]) {
        let Some(end) = tokens[at + 1].pair else { break };
        at = end + 1;
    }
    at
}

fn rust_test_ranges<'a>(tokens: &'a [Token<'a>]) -> impl Iterator<Item = (usize, usize)> + 'a {
    tokens.iter().enumerate().filter_map(|(i, _token)| {
        if tokens[i].value != "#" || !token_sequence(tokens, i, &["#", "[", "cfg", "(", "test", ")", "]"]) {
            return None;
        }
        let first_attr = rust_before_attributes(tokens, i);
        let start = rust_after_attributes(tokens, i + 7);
        let end = next_top_level(tokens, start, tokens.len(), &["{", ";"]);
        let end = tokens.get(end)?.pair.unwrap_or(end);
        Some((tokens[first_attr].line, tokens[end].line))
    })
}

pub fn rust_cfg_test_ranges(text: &str) -> Vec<(usize, usize)> {
    let tokens = source_tokens(text, "rs");
    rust_test_ranges(&tokens).collect()
}

/// Rust functions with a body, as their name and the tokens of that body.
fn rust_functions<'a>(tokens: &[Token<'a>]) -> Vec<(&'a str, std::ops::Range<usize>)> {
    tokens.iter().enumerate().filter(|(_, token)| token.value == "fn").filter_map(|(at, _)| {
        let body = next_top_level(tokens, at + 2, tokens.len(), &["{", ";", "}"]);
        let end = tokens.get(body).filter(|open| open.value == "{")?.pair?;
        Some((tokens.get(at + 1)?.value, body + 1..end))
    }).collect()
}

/// Bindings whose name never appears again, such as a stored closure that nothing calls.
fn unused_bindings(tokens: &[Token<'_>]) -> Vec<std::ops::Range<usize>> {
    tokens.iter().enumerate().filter(|(_, token)| matches!(token.value, "let" | "const" | "var")).filter_map(|(at, _)| {
        let name = at + 1 + usize::from(token_sequence(tokens, at + 1, &["mut"]));
        let word = tokens.get(name)?.value;
        let once = tokens.iter().filter(|token| token.value == word).count() == 1;
        once.then(|| at..next_top_level(tokens, name, tokens.len(), &[";", "}"]))
    }).collect()
}

/// Items behind a `cfg` that may never be on. Tests for one platform run there, so those stay.
fn switched_off(tokens: &[Token<'_>]) -> Vec<std::ops::Range<usize>> {
    const RUNS_SOMEWHERE: &[&str] = &["test", "unix", "windows", "target_os", "target_family", "all", "not", "<literal>", "=", ",", "(", ")"];
    (0..tokens.len()).filter_map(|at| {
        let inner = token_sequence(tokens, at, &["#", "!", "[", "cfg", "("]);
        if !inner && !token_sequence(tokens, at, &["#", "[", "cfg", "("]) { return None; }
        let open = at + 1 + usize::from(inner);
        let close = tokens[open].pair?;
        let condition = open + 2..close;
        let runs = condition.clone().all(|word| RUNS_SOMEWHERE.contains(&tokens[word].value))
            && !condition.clone().any(|word| token_sequence(tokens, word, &["not", "(", "test"]));
        if runs { return None; }
        if inner { return Some(0..tokens.len()); }
        let body = next_top_level(tokens, rust_after_attributes(tokens, at), tokens.len(), &["{", ";"]);
        Some(at..tokens.get(body).and_then(|start| start.pair).unwrap_or(body) + 1)
    }).collect()
}

/// A call by name alone, without a receiver or a path.
fn plain_call(tokens: &[Token<'_>], at: usize) -> bool {
    token_sequence(tokens, at + 1, &["("]) && at.checked_sub(1).is_none_or(|before| !matches!(tokens[before].value, "." | "::" | "fn"))
}

/// Functions without attributes whose name the file uses only for one definition and plain calls, so
/// that no variable, parameter or method can be meant instead.
fn plain_helpers<'a>(tokens: &[Token<'a>]) -> Vec<(&'a str, std::ops::Range<usize>)> {
    let mut functions = rust_functions(tokens);
    functions.retain(|(name, body)| {
        let attributes = (0..body.start - 1).rev().take_while(|at| !matches!(tokens[*at].value, "{" | "}" | ";"))
            .any(|at| tokens[at].value == "#");
        let other_uses = (0..tokens.len()).filter(|at| tokens[*at].value == *name && !plain_call(tokens, *at)).count();
        !attributes && other_uses == 1
    });
    functions
}

/// Tokens of the Rust tests that run, and of the functions in the same file that they reach. A
/// function inside a test counts only when it is reached too.
fn running_rust(tokens: &[Token<'_>], test_file: bool) -> Vec<usize> {
    let ranges: Vec<_> = rust_test_ranges(tokens).collect();
    let off = switched_off(tokens);
    let mut live: Vec<std::ops::Range<usize>> = (0..tokens.len()).filter(|at| !off.iter().any(|item| item.contains(at))).filter_map(|at| {
        let (start, end, _) = test_body(tokens, at, "rs")?;
        let first = rust_before_attributes(tokens, at);
        let header = &tokens[first..next_top_level(tokens, rust_after_attributes(tokens, at), start, &["fn"])];
        let compiled = test_file || ranges.iter().any(|&(from, to)| (from..=to).contains(&tokens[at].line));
        (compiled && !header.iter().any(|word| word.value == "ignore")).then_some(start..end)
    }).collect();
    let functions = rust_functions(tokens);
    let unused = unused_bindings(tokens);
    let own = |body: &std::ops::Range<usize>| -> Vec<usize> {
        let inner = functions.iter().map(|(_, inner)| inner).filter(|inner| *inner != body && body.contains(&inner.start));
        let left_out: Vec<_> = inner.chain(&unused).collect();
        body.clone().filter(|at| !left_out.iter().any(|range| range.contains(at))).collect()
    };
    let mut others = plain_helpers(tokens);
    let mut next = 0;
    while let Some(caller) = live.get(next).cloned() {
        next += 1;
        let caller = own(&caller);
        others.retain(|(name, body)| {
            let called = caller.iter().any(|&at| tokens[at].value == *name && plain_call(tokens, at));
            if called { live.push(body.clone()); }
            !called
        });
    }
    live.iter().flat_map(own).collect()
}

/// Lines of the tests that a test run reaches: no comments, text, ignored tests or functions that no
/// test calls. A file in another language has none once it mentions a skip.
pub(crate) fn live_test_lines(rel: &str, text: &str) -> BTreeSet<usize> {
    const SKIPS: &[&str] = &["skip", "xfail", "xit(", "xtest(", "xdescribe(", ".todo(", "@ignore", "@disabled"];
    let ext = extension(rel).to_ascii_lowercase();
    let low = text.to_ascii_lowercase();
    if ext != "rs" && (!is_test_file(rel) || SKIPS.iter().any(|skip| low.contains(skip))) {
        return BTreeSet::new();
    }
    if ext == "py" {
        return live_python_lines(text);
    }
    let tokens = source_tokens(text, &ext);
    let live: Vec<usize> = if ext == "rs" {
        running_rust(&tokens, is_test_file(rel))
    } else {
        let unused = unused_bindings(&tokens);
        (0..tokens.len()).filter_map(|at| test_body(&tokens, at, &ext)).flat_map(|(start, end, _)| start..end)
            .filter(|at| !unused.iter().any(|range| range.contains(at))).collect()
    };
    live.into_iter().map(|at| &tokens[at]).filter(|token| token.value != "<literal>").map(|token| token.line).collect()
}

/// How many of the lines belong to the statement they start with. An unclosed bracket takes them all.
pub(crate) fn statement_length(lines: &[&str], ext: &str) -> usize {
    let text = lines.join("\n");
    let tokens = source_tokens(&text, ext);
    let mut length = 1;
    for (at, token) in tokens.iter().enumerate() {
        while lines.get(length - 1).is_some_and(|line| line.ends_with('\\'))
            || lines.get(length).is_some_and(|next| next.trim_start().starts_with('.')) {
            length += 1;
        }
        if token.line > length { break; }
        if matches!(token.value, "(" | "[" | "{") {
            length = length.max(token.pair.filter(|pair| *pair > at).map_or(lines.len(), |pair| tokens[pair].line));
        }
    }
    length.min(lines.len())
}

/// Lines inside `def test…`, without the triple-quoted text and the functions defined inside it.
fn live_python_lines(text: &str) -> BTreeSet<usize> {
    let mut in_text = false;
    let mut functions: Vec<(usize, bool)> = Vec::new();
    text.lines().enumerate().filter(|(_, line)| {
        let quotes = line.matches("\"\"\"").count() + line.matches("'''").count();
        let code = !in_text && quotes == 0;
        in_text ^= quotes % 2 == 1;
        let body = line.trim_start();
        if !code || body.is_empty() || body.starts_with('#') {
            return false;
        }
        let depth = line.len() - body.len();
        if !body.starts_with([')', ']', '}']) { functions.retain(|(start, _)| *start < depth); }
        if let Some(name) = body.strip_prefix("async ").unwrap_or(body).strip_prefix("def ") {
            functions.push((depth, name.starts_with("test")));
            return false;
        }
        matches!(functions.as_slice(), [(_, true)])
    }).map(|(at, _)| at + 1).collect()
}

fn test_body(tokens: &[Token<'_>], i: usize, ext: &str) -> Option<(usize, usize, bool)> {
    let value = tokens[i].value;
    let next = tokens.get(i + 1)?;
    if JS_EXTS.contains(&ext) {
        if !matches!(value, "it" | "test") || next.value != "(" {
            return None;
        }
        let end = next.pair?;
        let marker = next_top_level(tokens, i + 2, end, &["=>", "function"]);
        if marker == end {
            return None;
        }
        let body = if tokens[marker].value == "function" {
            next_top_level(tokens, marker + 1, end, &["{"])
        } else {
            marker + 1
        };
        if body >= end {
            return None;
        }
        return if tokens[body].value == "{" {
            Some((body + 1, tokens[body].pair?, false))
        } else {
            Some((body, next_top_level(tokens, body, end, &[","]), false))
        };
    }
    if ext == "go" {
        if value != "func" || !next.value.starts_with("Test") || !token_sequence(tokens, i + 2, &["("]) {
            return None;
        }
        let body = tokens.get(i + 2)?.pair? + 1;
        return token_sequence(tokens, body, &["{"]).then(|| (body + 1, tokens[body].pair, false))
            .and_then(|(start, end, oracle)| Some((start, end?, oracle)));
    }
    if value != "#" || next.value != "[" {
        return None;
    }
    let attr_end = next.pair?;
    if !token_sequence(tokens, i + 2, &["test", "]"])
        && !token_sequence(tokens, i + 2, &["tokio", "::", "test", "]"])
        && !token_sequence(tokens, i + 2, &["tokio", "::", "test", "("])
    {
        return None;
    }
    let start = rust_after_attributes(tokens, attr_end + 1);
    let fun = next_top_level(tokens, start, tokens.len(), &["fn", "{", ";", "}"]);
    if !token_sequence(tokens, fun, &["fn"]) {
        return None;
    }
    let body = next_top_level(tokens, fun + 1, tokens.len(), &["{", ";", "}"]);
    if !token_sequence(tokens, body, &["{"]) {
        return None;
    }
    let mut prior = i;
    while prior >= 2 && tokens[prior - 1].value == "]" {
        let Some(open) = tokens[prior - 1].pair else { break };
        if open == 0 || tokens[open - 1].value != "#" {
            break;
        }
        prior = open - 1;
    }
    let oracle = (prior..fun).any(|j| token_sequence(tokens, j, &["#", "[", "should_panic"]))
        || (fun + 1..body).any(|j| token_sequence(tokens, j, &["->", "Result", "<"]));
    Some((body + 1, tokens[body].pair?, oracle))
}

fn brace_declares_tests(tokens: &[Token<'_>], ext: &str) -> bool {
    if !JS_EXTS.contains(&ext) {
        return (0..tokens.len()).any(|i| test_body(tokens, i, ext).is_some());
    }
    for (i, token) in tokens.iter().enumerate() {
        if !matches!(token.value, "test" | "it") || i > 0 && tokens[i - 1].value == "function" {
            continue;
        }
        let mut start = i + 1;
        while token_sequence(tokens, start, &["."]) && tokens.get(start + 1)
            .is_some_and(|t| matches!(t.value, "only" | "skip" | "todo" | "concurrent" | "each"))
        {
            start += 2;
        }
        if token_sequence(tokens, start, &["("]) && tokens[start].pair.is_some_and(|end|
            end > start + 1 && !token_sequence(tokens, end + 1, &["{"]))
        {
            return true;
        }
    }
    false
}

fn python_declares_tests(text: &str) -> bool {
    let tokens = source_tokens(text, "py");
    let mut lines = text.lines();
    let (mut line, mut indent, mut i) = (0, 0, 0);
    let mut classes = Vec::new();
    while let Some(token) = tokens.get(i) {
        if token.line > line {
            let source = lines.nth(token.line - line - 1).unwrap_or("");
            line = token.line;
            indent = source.len() - source.trim_start().len();
            while classes.last().is_some_and(|&(depth, _)| depth >= indent) {
                classes.pop();
            }
        }
        if let Some(name) = tokens.get(i + 1).map(|t| t.value) {
            let mut next = i + 2;
            if token_sequence(&tokens, next, &["["]) {
                next = tokens[next].pair.map_or(next, |end| end + 1);
            }
            if token.value == "def" && token_sequence(&tokens, next, &["("])
                && (name.starts_with("test_") || name.starts_with("test") && classes.last().is_some_and(|&(_, case)| case))
            {
                return true;
            }
            if token.value == "class" {
                if name.starts_with("Test") && tokens.get(next).is_some_and(|t| matches!(t.value, "(" | ":")) {
                    return true;
                }
                let mut case = false;
                if token_sequence(&tokens, next, &["("]) {
                    if let Some(end) = tokens[next].pair {
                        let mut base = next + 1;
                        while base < end {
                            let boundary = next_top_level(&tokens, base, end, &[","]);
                            case |= boundary > base && tokens[boundary - 1].value == "TestCase"
                                && (boundary == base + 1 || tokens[boundary - 2].value == ".");
                            base = boundary + 1;
                        }
                        next = end + 1;
                    }
                }
                if token_sequence(&tokens, next, &[":"]) {
                    let header_end = tokens[next].line;
                    if header_end > line {
                        lines.nth(header_end - line - 1);
                        line = header_end;
                    }
                    classes.push((indent, case));
                    i = next;
                }
            }
        }
        i += 1;
    }
    false
}

fn staged_test_target_is_empty(root: &Path, rel: &str, ext: &str) -> bool {
    let Some((true, text)) = git(root, &["show", &format!(":{rel}")]) else { return false };
    text.len() <= 1_048_576 && if ext == "py" {
        !python_declares_tests(&text)
    } else {
        !brace_declares_tests(&source_tokens(&text, ext), ext)
    }
}

fn test_theater(rel: &str, line: usize, rule: &'static str, message: &str) -> Finding {
    Finding {
        severity: "P1",
        rule,
        file: rel.to_owned(),
        line,
        message: message.to_owned(),
        fix: "Assert an observable behavior that fails when the implementation regresses.",
    }
}

fn scan_brace_tests(rel: &str, ext: &str, tokens: &[Token<'_>], added: &BTreeSet<usize>, out: &mut Vec<Finding>) {
    let js = JS_EXTS.contains(&ext);
    for (i, token) in tokens.iter().enumerate() {
        let Some((start, end, mut oracle)) = test_body(tokens, i, ext) else { continue };
        if added.range(token.line..=tokens[end].line).next().is_none() {
            continue;
        }
        if start == end {
            out.push(test_theater(rel, token.line, "test-theater-empty", "Empty test proves nothing."));
            continue;
        }
        for j in start..end {
            let name = tokens[j].value;
            let next = tokens.get(j + 1).map(|t| t.value);
            let tautology = if js {
                oracle |= (matches!(name, "expect" | "assert" | "rejects" | "throws" | "verify")
                    && matches!(next, Some("(" | ".")))
                    || (matches!(name, "rejects" | "throws") && tokens[j - 1].value == ".");
                name == "expect" && tokens.get(j + 2).is_some_and(|t| {
                    let literal = t.value;
                    matches!(literal, "true" | "false" | "1")
                        && token_sequence(tokens, j + 1, &["(", literal, ")", ".", "toBe", "(", literal, ")"])
                })
            } else if ext == "rs" {
                oracle |= (name.starts_with("assert") || name.starts_with("debug_assert") || name == "panic") && next == Some("!");
                (name == "assert" && token_sequence(tokens, j + 1, &["!", "(", "true", ")"]))
                    || (name == "assert_eq" && token_sequence(tokens, j + 1, &["!", "(", "1", ",", "1", ")"]))
            } else {
                oracle |= next == Some(".") && (matches!(name, "assert" | "require") || name == "t"
                    && tokens.get(j + 2).is_some_and(|t| matches!(t.value, "Fatal" | "Fatalf" | "Error" | "Errorf" | "Fail" | "FailNow")));
                false
            };
            if tautology && added.contains(&tokens[j].line) {
                out.push(test_theater(rel, tokens[j].line, "test-theater-tautology", "Test assertion always passes."));
            }
        }
        if !oracle {
            out.push(test_theater(rel, token.line, "test-theater-no-assert", "Test has zero behavioral assertions."));
        }
    }
}

fn python_tautology(line: &str) -> bool {
    if let Some(assertion) = line.strip_prefix("assert ") {
        let assertion = assertion.trim();
        if assertion == "True" || assertion.starts_with("True,") {
            return true;
        }
        if let Some((left, right)) = assertion.split_once("==") {
            return left.trim() == right.split(',').next().unwrap_or("").trim();
        }
        let compact: String = assertion.chars().filter(|ch| !ch.is_whitespace()).collect();
        return (compact.starts_with("isinstance(") && compact.ends_with(",object)"))
            || (compact.starts_with("len(") && compact.ends_with(")>=0"))
            || (compact.starts_with("0<=len(") && compact.ends_with(')'));
    }
    let compact: String = line.chars().filter(|ch| !ch.is_whitespace()).collect();
    if compact.contains(".assertTrue(True)") {
        return true;
    }
    compact.split_once(".assertEqual(").and_then(|(_, args)| {
        args.strip_suffix(')')?.split_once(',')
    }).is_some_and(|(a, b)| a == b)
}

fn scan_python_structural(
    rel: &str,
    txt: &str,
    added: &[(usize, String)],
    out: &mut Vec<Finding>,
) {
    let added_lines: BTreeSet<usize> = added.iter().map(|(ln, _)| *ln).collect();
    let is_test = is_test_file(rel);
    let all_lines: Vec<&str> = txt.lines().collect();

    if !is_test {
        for &ln in &added_lines {
            if ln == 0 || ln > all_lines.len() {
                continue;
            }
            let line = all_lines[ln - 1];
            let code = line.split('#').next().unwrap_or("");
            if let Some(pos) = code.find("subprocess.run(") {
                let mut depth = 0i32;
                let mut call_buf = String::new();
                for j in (ln - 1)..all_lines.len().min(ln + 25) {
                    let seg = if j == ln - 1 { &all_lines[j][pos..] } else { all_lines[j] };
                    let seg_clean = seg.split('#').next().unwrap_or("");
                    call_buf.push_str(seg_clean);
                    call_buf.push(' ');
                    for ch in seg_clean.chars() {
                        if ch == '(' {
                            depth += 1;
                        } else if ch == ')' {
                            depth -= 1;
                        }
                    }
                    if depth <= 0 {
                        break;
                    }
                }
                if !call_buf.contains("timeout=") && !call_buf.contains("timeout =") && !call_buf.contains("**") {
                    out.push(Finding {
                        severity: "P1",
                        rule: "safety-subprocess-timeout",
                        file: rel.to_string(),
                        line: ln,
                        message: "`subprocess.run()` called without `timeout=`.".to_string(),
                        fix: "Pass an explicit `timeout=` bound so child commands cannot hang forever.",
                    });
                }
            }
        }
        return;
    }

    let mut i = 0;
    while i < all_lines.len() {
        let raw = all_lines[i];
        let trimmed = raw.trim_start();
        let def_rest = trimmed
            .strip_prefix("def ")
            .or_else(|| trimmed.strip_prefix("async def "));
        if let Some(drest) = def_rest {
            if drest.starts_with("test_") {
                let fname: String = drest
                    .chars()
                    .take_while(|c| c.is_ascii_alphanumeric() || *c == '_')
                    .collect();
                let def_ind = raw.len() - trimmed.len();
                let start_ln = i + 1;
                let mut j = i + 1;
                let mut body_lines: Vec<(usize, &str)> = Vec::new();
                let mut in_triple: Option<&str> = None;
                while j < all_lines.len() {
                    let bl = all_lines[j];
                    let bc = bl.split('#').next().unwrap_or("").trim();
                    let continued_string = in_triple.is_some();
                    if !continued_string && bc.is_empty() {
                        j += 1;
                        continue;
                    }
                    let b_ind = bl.len() - bl.trim_start().len();
                    if !continued_string && b_ind <= def_ind {
                        break;
                    }
                    let mut rest = if continued_string { bl } else { bl.split('#').next().unwrap_or("") };
                    while let Some((at, quote)) = ["\"\"\"", "'''"]
                        .into_iter()
                        .filter(|quote| in_triple.is_none_or(|open| open == *quote))
                        .flat_map(|quote| rest.match_indices(quote))
                        .filter(|(at, _)| rest.as_bytes()[..*at].iter().rev().take_while(|&&b| b == b'\\').count() % 2 == 0)
                        .min_by_key(|(at, _)| *at)
                    {
                        in_triple = if in_triple.is_some() { None } else { Some(quote) };
                        rest = &rest[at + quote.len()..];
                    }
                    body_lines.push((j + 1, if continued_string { "" } else { bc }));
                    j += 1;
                }
                let end_ln = body_lines.last().map(|(l, _)| *l).unwrap_or(start_ln);
                let touched = (start_ln..=end_ln).any(|l| added_lines.contains(&l));
                if touched {
                    if body_lines.is_empty()
                        || body_lines.iter().all(|(_, s)| *s == "pass" || *s == "...")
                    {
                        out.push(Finding {
                            severity: "P1",
                            rule: "test-theater-empty",
                            file: rel.to_string(),
                            line: start_ln,
                            message: format!("Empty test `{}` proves nothing.", fname),
                            fix: "Assert real observable behavior or delete the placeholder test.",
                        });
                    } else {
                        let mut has_oracle = false;
                        for (bln, bs) in &body_lines {
                            if added_lines.contains(bln) && python_tautology(bs) {
                                out.push(test_theater(rel, *bln, "test-theater-tautology", "Test assertion always passes."));
                            }
                            let mut parts = bs.split('(').peekable();
                            while let Some(part) = parts.next().filter(|_| parts.peek().is_some()) {
                                let name = part.trim_end().rsplit(|ch: char| !ch.is_alphanumeric() && ch != '_')
                                    .next().unwrap_or("");
                                has_oracle |= name.starts_with("assert") || name.starts_with("check_")
                                    || matches!(name, "fail" | "raises" | "warns" | "called");
                            }
                            has_oracle |= bs.starts_with("assert ");
                        }
                        if !has_oracle {
                            out.push(Finding {
                                severity: "P1",
                                rule: "test-theater-no-assert",
                                file: rel.to_string(),
                                line: start_ln,
                                message: format!("Test `{}` has zero assertions.", fname),
                                fix: "Add concrete behavioral assertions or delete the dead test.",
                            });
                        }
                    }
                }
                i = j;
                continue;
            }
        }
        i += 1;
    }
}

pub(crate) fn parse_xml_attr(tag: &str, key: &str) -> Option<String> {
    for q in ['"', '\''] {
        let needle = format!("{key}={q}");
        if let Some(idx) = tag.find(&needle) {
            let rest = &tag[idx + needle.len()..];
            if let Some(end) = rest.find(q) {
                return Some(rest[..end].to_string());
            }
        }
    }
    None
}

fn is_rust_only_python_exempt(rel: &str) -> bool {
    let norm = rel.replace('\\', "/");
    let low = norm
        .strip_prefix("./")
        .unwrap_or(&norm)
        .to_ascii_lowercase();
    low.starts_with("evals/")
        || low.starts_with("docs/evidence/")
        || low.starts_with("fixtures/")
        || low.starts_with("tests/fixtures/")
}

fn has_python_shebang(text: &str) -> bool {
    let first = text
        .strip_prefix('\u{FEFF}')
        .unwrap_or(text)
        .lines()
        .next()
        .unwrap_or("")
        .trim();
    first.starts_with("#!") && first.to_ascii_lowercase().contains("python")
}

fn is_python_runtime_target(root: &Path, rel: &str, staged: bool) -> bool {
    let ext = extension(rel).to_ascii_lowercase();
    if matches!(
        ext.as_str(),
        "py" | "pyw" | "pyi" | "pyx" | "pxd" | "ipynb"
    ) {
        return true;
    }
    if ext.is_empty() {
        if let Some(txt) = read_target_source(root, rel, staged, 4096) {
            return has_python_shebang(&txt);
        }
    }
    false
}

fn xml_enables_no_python(xml: &str) -> bool {
    let stripped = strip_xml_comments(xml);
    let mut rest = stripped.as_str();
    while let Some(idx) = rest.find("<runtime") {
        let after = &rest[idx..];
        let Some(end) = after.find('>') else { break };
        let tag = &after[..=end];
        if let Some(np) = parse_xml_attr(tag, "no-python") {
            if matches!(np.trim().to_ascii_lowercase().as_str(), "true" | "1" | "yes") {
                return true;
            }
        }
        rest = &after[end + 1..];
    }
    false
}

fn extract_quoted_specifier(s: &str) -> Option<String> {
    let t = s.trim_start();
    let q = t.bytes().next().filter(|b| *b == b'\'' || *b == b'"')?;
    let rest = &t[1..];
    let end = rest.find(q as char)?;
    let spec = rest[..end].trim();
    if spec.is_empty() {
        None
    } else {
        Some(spec.trim_start_matches("./").to_string())
    }
}

fn find_es_from_specifier(t: &str) -> Option<String> {
    let bytes = t.as_bytes();
    let mut idx = 0;
    while let Some(pos) = t[idx..].find("from") {
        let abs = idx + pos;
        let prev_ok = abs > 0 && matches!(bytes[abs - 1], b' ' | b'\t' | b'}' | b'*');
        let after = &t[abs + 4..];
        let next_ok =
            after.starts_with(|c: char| c.is_ascii_whitespace() || c == '\'' || c == '"');
        if prev_ok && next_ok {
            if let Some(spec) = extract_quoted_specifier(after) {
                return Some(spec);
            }
        }
        idx = abs + 4;
    }
    None
}

fn extract_import_targets(line: &str) -> Vec<String> {
    let t = line.trim();
    if t.is_empty() || t.starts_with('#') || t.starts_with("//") {
        return Vec::new();
    }
    if t.starts_with("import ") || t.starts_with("export ") {
        if let Some(spec) = find_es_from_specifier(t) {
            return vec![spec];
        }
        if let Some(rest) = t.strip_prefix("import ") {
            if let Some(spec) = extract_quoted_specifier(rest) {
                return vec![spec];
            }
        }
    }
    if let Some(rest) = t.strip_prefix("from ") {
        let tok = rest
            .split_whitespace()
            .next()
            .unwrap_or("")
            .trim_end_matches([',', ';']);
        if !tok.is_empty() {
            return vec![tok.replace('.', "/")];
        }
        return Vec::new();
    }
    if let Some(rest) = t.strip_prefix("import ") {
        let before_cmt = rest.split('#').next().unwrap_or(rest);
        let mut out = Vec::new();
        for part in before_cmt.split(',') {
            let tok = part
                .trim()
                .split_whitespace()
                .next()
                .unwrap_or("")
                .trim_end_matches([',', ';']);
            if !tok.is_empty() && !tok.starts_with('{') && !tok.starts_with('*') {
                out.push(tok.replace('.', "/"));
            }
        }
        return out;
    }
    Vec::new()
}

fn check_policy_file_budget(
    root: &Path,
    trim: &str,
    staged: bool,
    out: &mut Vec<Finding>,
) {
    const MAX_BUDGET_READ_BYTES: u64 = 64 * 1024 * 1024;
    let Some(p) = parse_xml_attr(trim, "path") else {
        return;
    };
    let Some(txt) = read_target_source(root, &p, staged, MAX_BUDGET_READ_BYTES) else {
        return;
    };
    if let Some(mb) = parse_xml_attr(trim, "max-bytes").and_then(|v| v.parse::<u64>().ok()) {
        let len = txt.len() as u64;
        if len > mb {
            out.push(Finding {
                severity: "P1",
                rule: "budget-max-bytes",
                file: p.clone(),
                line: 1,
                message: format!("{} is {} B > budget {} B.", p, len, mb),
                fix: "Trim file or split into references.",
            });
        }
    }
    if let Some(ml) = parse_xml_attr(trim, "max-lines").and_then(|v| v.parse::<usize>().ok()) {
        let lc = txt.lines().count();
        if lc > ml {
            out.push(Finding {
                severity: "P1",
                rule: "budget-max-lines",
                file: p.clone(),
                line: 1,
                message: format!("{} is {} L > budget {} L.", p, lc, ml),
                fix: "Trim file to stay within policy.xml budget.",
            });
        }
    }
}

fn policy_xml(root: &Path, staged: bool) -> Option<String> {
    let indexed = staged.then(|| git(root, &["show", ":.deepmodebot/policy.xml"])).flatten();
    let raw = match indexed {
        Some((true, text)) => text,
        _ => fs::read_to_string(root.join(".deepmodebot/policy.xml")).ok()?,
    };
    Some(strip_xml_comments(&raw))
}

/// Files that may keep a lint suppression, such as generated code nobody may edit. Each is named by
/// its exact path, with a reason. Editing the list is itself a `config-tamper` finding.
fn allowed_suppressions(root: &Path, staged: bool) -> BTreeSet<String> {
    let xml = policy_xml(root, staged).unwrap_or_default();
    xml.lines()
        .map(str::trim)
        .filter(|line| line.starts_with("<allow-suppression "))
        .filter(|line| parse_xml_attr(line, "reason").is_some_and(|reason| !reason.trim().is_empty()))
        .filter_map(|line| parse_xml_attr(line, "path"))
        .collect()
}

#[cfg(test)]
pub(crate) fn check_policy_xml(root: &Path, changed: &[String], out: &mut Vec<Finding>) {
    check_policy_xml_with_staged(root, changed, false, out);
}

pub(crate) fn check_policy_xml_with_staged(
    root: &Path,
    changed: &[String],
    staged: bool,
    out: &mut Vec<Finding>,
) {
    let Some(xml) = policy_xml(root, staged) else {
        return;
    };
    let mut forbids: Vec<(String, String, String)> = Vec::new();
    let rust_only_no_python = xml_enables_no_python(&xml);
    for line in xml.lines() {
        let trim = line.trim();
        if trim.starts_with("<file ") {
            check_policy_file_budget(root, trim, staged, out);
        } else if trim.starts_with("<forbid ") {
            if let (Some(f), Some(t)) = (parse_xml_attr(trim, "from"), parse_xml_attr(trim, "to")) {
                let reason = parse_xml_attr(trim, "reason")
                    .unwrap_or_else(|| format!("{} must not import {}", f, t));
                forbids.push((f, t, reason));
            }
        }
    }
    if rust_only_no_python {
        for rel in changed {
            if !is_rust_only_python_exempt(rel) && is_python_runtime_target(root, rel, staged) {
                out.push(Finding {
                    severity: "P0",
                    rule: "rust-only-no-python",
                    file: rel.clone(),
                    line: 1,
                    message: format!(
                        "Python runtime script `{rel}` added or modified under Rust-only policy (`no-python=\"true\"` in `.deepmodebot/policy.xml`)."
                    ),
                    fix: "Implement runtime logic in the Rust workspace (`native/`) instead of adding or editing Python scripts.",
                });
            }
        }
    }
    if forbids.is_empty() {
        return;
    }
    let per_file = parallel_map(changed, |rel| {
        let mut local = Vec::new();
        let active: Vec<&(String, String, String)> = forbids
            .iter()
            .filter(|(f, _, _)| glob_match(f, rel))
            .collect();
        if active.is_empty() {
            return local;
        }
        let Some(txt) = read_target_source(root, rel, staged, 4 * 1024 * 1024) else {
            return local;
        };
        for (idx, line) in txt.lines().enumerate() {
            for target_mod in extract_import_targets(line) {
                for (_, to_pat, reason) in &active {
                    if glob_match(to_pat, &target_mod) {
                        local.push(Finding {
                            severity: "P1",
                            rule: "arch-boundary",
                            file: rel.clone(),
                            line: idx + 1,
                            message: format!(
                                "Forbidden import `{}` violates policy.xml ({}).",
                                target_mod, reason
                            ),
                            fix: "Route through an allowed interface/service layer.",
                        });
                    }
                }
            }
        }
        local
    });
    for chunk in per_file {
        out.extend(chunk);
    }
}

fn canonical_trust_key(p: &Path) -> String {
    let resolved = fs::canonicalize(p).unwrap_or_else(|_| p.to_path_buf());
    let raw = resolved.to_string_lossy().replace('\\', "/");
    let trimmed = raw.strip_prefix("//?/").unwrap_or(&raw).trim_end_matches('/');
    if cfg!(windows) {
        trimmed.to_ascii_lowercase()
    } else {
        trimmed.to_string()
    }
}

fn key_within_root(cand_key: &str, root_key: &str) -> bool {
    cand_key == root_key
        || cand_key
            .strip_prefix(root_key)
            .is_some_and(|rest| rest.starts_with('/'))
}

fn canonical_abs_path(p: &Path) -> Option<PathBuf> {
    let resolved = dmb_core::paths::strip_win_namespace(&fs::canonicalize(p).ok()?);
    resolved.is_absolute().then_some(resolved)
}

fn sanitize_external_path(
    search_path: Option<&std::ffi::OsStr>,
    root_key: &str,
) -> Option<std::ffi::OsString> {
    let sp = search_path?;
    let kept: Vec<PathBuf> = std::env::split_paths(sp)
        .filter(|dir| dir.is_absolute())
        .filter_map(|dir| canonical_abs_path(&dir))
        .filter(|abs_dir| abs_dir.is_absolute() && !key_within_root(&canonical_trust_key(abs_dir), root_key))
        .collect();
    std::env::join_paths(kept).ok()
}

fn validate_invoked_tool(abs_dir: &Path, leaf: &str, forbid_root_key: Option<&str>) -> Option<PathBuf> {
    let invoked = abs_dir.join(leaf);
    if !invoked.is_absolute() {
        return None;
    }
    let Some(rk) = forbid_root_key else {
        return Some(invoked);
    };
    if key_within_root(&canonical_trust_key(abs_dir), rk) {
        return None;
    }
    let canon_target = canonical_abs_path(&invoked)?;
    (!key_within_root(&canonical_trust_key(&canon_target), rk)).then_some(invoked)
}

fn tool_path_in(
    name: &str,
    directory: Option<&Path>,
    search_path: Option<&std::ffi::OsStr>,
    forbid_root_key: Option<&str>,
) -> Option<PathBuf> {
    let in_dir = |dir: &Path| -> Option<PathBuf> {
        if forbid_root_key.is_some() && !dir.is_absolute() {
            return None;
        }
        let abs_dir = if forbid_root_key.is_some() {
            canonical_abs_path(dir)?
        } else {
            canonical_abs_path(dir).unwrap_or_else(|| dir.to_path_buf())
        };
        #[cfg(windows)]
        {
            let extensions = std::env::var("PATHEXT").unwrap_or_else(|_| ".COM;.EXE;.BAT;.CMD".into());
            extensions
                .split(';')
                .filter(|ext| !ext.is_empty())
                .map(|ext| format!("{name}{ext}"))
                .filter(|leaf| abs_dir.join(leaf).is_file())
                .find_map(|leaf| validate_invoked_tool(&abs_dir, &leaf, forbid_root_key))
        }
        #[cfg(not(windows))]
        {
            use std::os::unix::fs::PermissionsExt;
            let path = abs_dir.join(name);
            fs::metadata(&path)
                .ok()
                .filter(|meta| meta.is_file() && meta.permissions().mode() & 0o111 != 0)
                .and_then(|_| validate_invoked_tool(&abs_dir, name, forbid_root_key))
        }
    };
    directory.and_then(in_dir).or_else(|| {
        std::env::split_paths(search_path?).find_map(|d| in_dir(&d))
    })
}

fn trusted_repos_file_allows(file: &Path, target_key: &str) -> bool {
    let Ok(canon_file) = fs::canonicalize(file) else { return false };
    if key_within_root(&canonical_trust_key(&canon_file), target_key) {
        return false;
    }
    let Ok(raw) = fs::read_to_string(&canon_file) else { return false };
    let Ok(val) = serde_json::from_str::<serde_json::Value>(&raw) else { return false };
    let list = val
        .as_array()
        .or_else(|| val.get("trustedRepos").and_then(serde_json::Value::as_array));
    let Some(entries) = list else { return false };
    entries
        .iter()
        .filter_map(serde_json::Value::as_str)
        .any(|entry| canonical_trust_key(Path::new(entry)) == target_key)
}

fn repo_linters_trusted_with_env(root: &Path, env_flag: Option<&str>, home: Option<&Path>) -> bool {
    match env_flag {
        Some("1") => return true,
        Some("0") => return false,
        _ => {}
    }
    let Some(h) = home else { return false };
    let key = canonical_trust_key(root);
    if key_within_root(&canonical_trust_key(h), &key) {
        return false;
    }
    trusted_repos_file_allows(&h.join(".deepmodebot/trusted-repos.json"), &key)
        || trusted_repos_file_allows(&h.join(".config/deepmodebot/trusted-repos.json"), &key)
}

fn repo_linters_trusted(root: &Path) -> bool {
    let env_flag = std::env::var("DMB_TRUST_REPO_LINTERS").ok();
    let home = std::env::var_os("HOME")
        .or_else(|| std::env::var_os("USERPROFILE"))
        .map(PathBuf::from);
    repo_linters_trusted_with_env(root, env_flag.as_deref(), home.as_deref())
}

fn run_linter(mut cmd: Command, seconds: u64) -> Result<(), (String, String)> {
    let deadline = Instant::now() + Duration::from_secs(seconds);
    let mut child = cmd
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|err| (String::new(), err.to_string()))?;
    fn drain(mut pipe: impl Read + Send + 'static) -> std::sync::mpsc::Receiver<Vec<u8>> {
        let (tx, rx) = std::sync::mpsc::channel();
        thread::spawn(move || {
            let mut output = Vec::new();
            let _ = pipe.read_to_end(&mut output);
            let _ = tx.send(output);
        });
        rx
    }
    let stdout = drain(child.stdout.take().expect("piped stdout"));
    let stderr = drain(child.stderr.take().expect("piped stderr"));
    let timed_out = || (String::new(), format!("timed out after {seconds}s"));
    let status = loop {
        if let Some(status) = child.try_wait().map_err(|err| (String::new(), err.to_string()))? {
            break status;
        }
        if Instant::now() >= deadline {
            let _ = child.kill();
            let _ = child.wait();
            return Err(timed_out());
        }
        thread::sleep(Duration::from_millis(10));
    };
    let output = stdout.recv_timeout(deadline.saturating_duration_since(Instant::now())).map_err(|_| timed_out())?;
    let errors = stderr.recv_timeout(deadline.saturating_duration_since(Instant::now())).map_err(|_| timed_out())?;
    if status.success() {
        Ok(())
    } else if output.is_empty() && errors.is_empty() {
        Err((String::new(), status.to_string()))
    } else {
        Err((
            String::from_utf8_lossy(&output).into_owned(),
            String::from_utf8_lossy(&errors).into_owned(),
        ))
    }
}

struct Linter<'a> {
    name: &'static str,
    rule: &'static str,
    files: Vec<&'a str>,
    tool: PathBuf,
    args: &'static [&'static str],
    with_files: bool,
}

fn tsc_diagnostic(line: &str) -> Option<(&str, usize, &str)> {
    let (location, message) = line.split_once("): error TS")?;
    let (file, position) = location.rsplit_once('(')?;
    let (row, _) = position.split_once(',')?;
    Some((file, row.parse().ok()?, message.split_once(": ")?.1))
}

fn eslint_json_diagnostics(output: &str) -> Option<Vec<(String, usize, String)>> {
    let start = output.find('[')?;
    let end = output.rfind(']')?;
    if end < start {
        return None;
    }
    let items = serde_json::from_str::<serde_json::Value>(&output[start..=end]).ok()?;
    let arr = items.as_array()?;
    let mut out = Vec::new();
    for entry in arr {
        let obj = entry.as_object()?;
        let file_path = obj.get("filePath")?.as_str()?;
        let msgs = obj.get("messages")?.as_array()?;
        for m in msgs {
            let sev = m.get("severity").and_then(serde_json::Value::as_u64).unwrap_or(2);
            if sev == 0 {
                continue;
            }
            let line = m.get("line").and_then(serde_json::Value::as_u64).unwrap_or(1).max(1) as usize;
            let text = m.get("message").and_then(serde_json::Value::as_str).unwrap_or("ESLint error");
            let msg = match m.get("ruleId").and_then(serde_json::Value::as_str) {
                Some(rule) if !rule.is_empty() => format!("{text} [{rule}]"),
                _ => text.to_string(),
            };
            out.push((file_path.to_string(), line, msg));
        }
    }
    Some(out)
}

fn pyproject_has_ruff_section(text: &str) -> bool {
    toml::from_str::<toml::Value>(text)
        .ok()
        .and_then(|v| v.get("tool")?.get("ruff").cloned())
        .is_some()
}

fn has_ruff_repo_config(root: &Path) -> bool {
    ["ruff.toml", ".ruff.toml"].iter().any(|f| root.join(f).is_file())
        || fs::read_to_string(root.join("pyproject.toml")).is_ok_and(|t| pyproject_has_ruff_section(&t))
}

fn has_eslint_flat_config(root: &Path) -> bool {
    [
        "eslint.config.js",
        "eslint.config.mjs",
        "eslint.config.cjs",
        "eslint.config.ts",
        "eslint.config.mts",
        "eslint.config.cts",
    ]
    .iter()
    .any(|f| root.join(f).is_file())
}

fn has_legacy_eslintrc(root: &Path) -> bool {
    [
        ".eslintrc",
        ".eslintrc.js",
        ".eslintrc.cjs",
        ".eslintrc.json",
        ".eslintrc.yml",
        ".eslintrc.yaml",
    ]
    .iter()
    .any(|f| root.join(f).is_file())
}

fn select_ext<'a>(files: &[&'a str], exts: &[&str]) -> Vec<&'a str> {
    files
        .iter()
        .copied()
        .filter(|file| exts.iter().any(|ext| extension(file).eq_ignore_ascii_case(ext)))
        .collect()
}

struct LinterEnv {
    effective_path: Option<std::ffi::OsString>,
    local_node_bin: Option<PathBuf>,
    forbid_root_key: Option<String>,
    trusted: bool,
}

impl LinterEnv {
    fn resolve(&self, name: &str, use_node_bin: bool) -> Option<PathBuf> {
        let dir = if use_node_bin { self.local_node_bin.as_deref() } else { None };
        tool_path_in(
            name,
            dir,
            self.effective_path.as_deref(),
            self.forbid_root_key.as_deref(),
        )
    }
}

fn collect_py_linters<'a>(
    root: &Path,
    env: &LinterEnv,
    files: &[&'a str],
    linters: &mut Vec<Linter<'a>>,
    missing: &mut Vec<(&'static str, &'a str, &'static str)>,
) {
    let py = select_ext(files, &["py"]);
    if py.is_empty() {
        return;
    }
    if let Some(tool) = env.resolve("ruff", false) {
        let ruff_args: &'static [&'static str] = if has_ruff_repo_config(root) {
            &["check", "--no-cache", "--output-format", "concise", "--"]
        } else {
            &[
                "check", "--no-cache", "--select",
                "E9,F63,F7,F82,F401,F811,F841,B006,B007,B012,B023,S102,S307",
                "--output-format", "concise", "--",
            ]
        };
        linters.push(Linter { name: "ruff", rule: "ruff", files: py.clone(), tool, args: ruff_args, with_files: true });
    } else {
        missing.push(("ruff", py[0], "Install `ruff` so Python diffs are linted."));
    }
    if root.join("pyrightconfig.json").is_file() {
        if let Some(tool) = env.resolve("pyright", false) {
            linters.push(Linter { name: "pyright", rule: "pyright", files: py, tool, args: &[], with_files: true });
        } else {
            missing.push(("pyright", py[0], "Install `pyright` to enforce `pyrightconfig.json`."));
        }
    }
}

fn collect_js_style_linters<'a>(
    root: &Path,
    env: &LinterEnv,
    js: &[&'a str],
    linters: &mut Vec<Linter<'a>>,
    missing: &mut Vec<(&'static str, &'a str, &'static str)>,
) {
    let has_ox = ["oxlint.json", ".oxlintrc.json"].iter().any(|f| root.join(f).is_file());
    let has_bi = ["biome.json", "biome.jsonc"].iter().any(|f| root.join(f).is_file());
    let has_es = has_eslint_flat_config(root);
    let has_legacy_es = !has_es && has_legacy_eslintrc(root);
    let mut launched_any = false;
    if has_ox {
        if let Some(tool) = env.resolve("oxlint", true) {
            launched_any = true;
            linters.push(Linter { name: "oxlint", rule: "oxlint", files: js.to_vec(), tool, args: &["-D", "correctness", "-D", "suspicious", "--"], with_files: true });
        } else {
            missing.push(("oxlint", js[0], "Install `oxlint` for your oxlint config."));
        }
    }
    if has_bi {
        if let Some(tool) = env.resolve("biome", true) {
            launched_any = true;
            linters.push(Linter { name: "biome", rule: "biome", files: js.to_vec(), tool, args: &["lint", "--"], with_files: true });
        } else {
            missing.push(("biome", js[0], "Install `@biomejs/biome` for `biome.json`."));
        }
    }
    if has_es {
        if !env.trusted {
            missing.push(("eslint", js[0], "Trust this repo in `~/.deepmodebot/trusted-repos.json` or set `DMB_TRUST_REPO_LINTERS=1` to run ESLint or `node_modules/.bin`."));
        } else if let Some(tool) = env.resolve("eslint", true) {
            launched_any = true;
            linters.push(Linter { name: "eslint", rule: "eslint", files: js.to_vec(), tool, args: &["--no-warn-ignored", "--format", "json", "--"], with_files: true });
        } else {
            missing.push(("eslint", js[0], "Install `eslint` for your `eslint.config.*` flat config."));
        }
    } else if has_legacy_es {
        missing.push(("eslint", js[0], "Legacy `.eslintrc*` is unsupported by ESLint v9+; migrate to `eslint.config.*` or install `oxlint`/`biome`."));
    }
    if launched_any {
        return;
    }
    let fallbacks: [(&'static str, &'static str, &'static [&'static str]); 2] = [
        ("oxlint", "oxlint", &["-D", "correctness", "-D", "suspicious", "--"]),
        ("biome", "biome", &["lint", "--"]),
    ];
    if let Some((name, rule, args, tool)) = fallbacks
        .into_iter()
        .find_map(|(n, r, a)| env.resolve(n, true).map(|t| (n, r, a, t)))
    {
        linters.push(Linter { name, rule, files: js.to_vec(), tool, args, with_files: true });
    } else if !has_ox && !has_bi && !has_es && !has_legacy_es {
        missing.push(("oxlint/biome", js[0], "Install `oxlint` or `biome` so JS/TS diffs are linted."));
    }
}

fn collect_js_linters<'a>(
    root: &Path,
    env: &LinterEnv,
    files: &[&'a str],
    linters: &mut Vec<Linter<'a>>,
    missing: &mut Vec<(&'static str, &'a str, &'static str)>,
    untrusted_blocking: &mut Vec<Finding>,
) {
    let js = select_ext(files, JS_EXTS);
    if js.is_empty() {
        return;
    }
    let node_files = select_ext(files, &["js", "mjs", "cjs"]);
    if !node_files.is_empty() {
        if let Some(tool) = env.resolve("node", false) {
            for file in node_files {
                linters.push(Linter {
                    name: "node-check", rule: "node-syntax", files: vec![file], tool: tool.clone(), args: &["--check"], with_files: true,
                });
            }
        } else {
            missing.push(("node", node_files[0], "Install `node` for JS syntax checking."));
        }
    }
    collect_js_style_linters(root, env, &js, linters, missing);
    let ts = select_ext(files, &["ts", "tsx"]);
    if !ts.is_empty() && root.join("tsconfig.json").is_file() {
        if let Some(tool) = env.resolve("tsc", true) {
            linters.push(Linter {
                name: "tsc", rule: "ts-typecheck", files: ts, tool, args: &["--noEmit", "--pretty", "false"], with_files: false,
            });
        } else if !env.trusted && tool_path_in("tsc", Some(&root.join("node_modules/.bin")), None, None).is_some() {
            untrusted_blocking.push(Finding {
                severity: "P1",
                rule: "linter-untrusted",
                file: ts[0].to_owned(),
                line: 1,
                message: "Local `node_modules/.bin/tsc` requires operator trust (`~/.deepmodebot/trusted-repos.json` or `DMB_TRUST_REPO_LINTERS=1`) or global `tsc` on PATH.".to_owned(),
                fix: "Install global `tsc` on PATH or add this repository root to `~/.deepmodebot/trusted-repos.json`.",
            });
        } else {
            missing.push(("tsc", ts[0], "Install `typescript` (`tsc`) to enforce `tsconfig.json`."));
        }
    }
}

fn match_changed_file<'a>(root: &Path, candidates: &[&'a str], raw_file: &str) -> Option<&'a str> {
    let norm = dmb_gate_base::util::normalize_rel(root, &root.join(raw_file));
    candidates
        .iter()
        .copied()
        .find(|c| *c == norm || (cfg!(windows) && c.eq_ignore_ascii_case(&norm)))
}

fn parse_structured_linter_output(
    root: &Path,
    linter: &Linter<'_>,
    stdout: &str,
    combined: &str,
    add: &mut dyn FnMut(&str, usize, &str),
) -> bool {
    if linter.name == "tsc" {
        let mut parsed = false;
        for (file, line, msg) in combined.lines().filter_map(tsc_diagnostic) {
            parsed = true;
            if let Some(matched) = match_changed_file(root, &linter.files, file) {
                add(matched, line, msg);
            }
        }
        return parsed;
    }
    if linter.name == "eslint" {
        if let Some(diags) = eslint_json_diagnostics(stdout) {
            for (file, line, msg) in diags {
                if let Some(matched) = match_changed_file(root, &linter.files, &file) {
                    add(matched, line, &msg);
                }
            }
            return true;
        }
    }
    false
}

fn execute_linter_job(root: &Path, linter: &Linter<'_>, child_path: Option<&std::ffi::OsStr>) -> Vec<Finding> {
    let mut command = Command::new(&linter.tool);
    command.current_dir(root).args(linter.args);
    if let Some(clean_path) = child_path {
        command.env("PATH", clean_path);
    }
    if linter.with_files {
        command.args(linter.files.iter().map(|file| format!("./{file}")));
    }
    let mut findings = Vec::new();
    let Err((stdout, stderr)) = run_linter(command, if linter.name == "node-check" { 15 } else { 30 }) else {
        return findings;
    };
    let combined = format!("{stdout}\n{stderr}");
    let mut add = |file: &str, line, message: &str| findings.push(Finding {
        severity: if linter.name == "node-check" { "P0" } else { "P1" },
        rule: linter.rule,
        file: file.to_owned(),
        line,
        message: message.to_owned(),
        fix: "Resolve the linter diagnostic.",
    });
    if !parse_structured_linter_output(root, linter, &stdout, &combined, &mut add) {
        let start = combined.char_indices().rev().nth(1499).map_or(0, |(i, _)| i);
        add(linter.files[0], 1, combined[start..].trim());
    }
    findings
}

/// Every linter is its own process holding tens of MB, and `node --check` takes one file at a time.
const MAX_LINTER_PROCESSES: usize = 4;

fn run_parallel_linters(root: &Path, changed: &[String]) -> (Vec<&'static str>, Vec<Finding>) {
    let path_os = std::env::var_os("PATH");
    let trusted = repo_linters_trusted(root);
    run_parallel_linters_with_env(root, changed, path_os.as_deref(), trusted)
}

fn run_parallel_linters_with_env(
    root: &Path,
    changed: &[String],
    search_path: Option<&std::ffi::OsStr>,
    trusted: bool,
) -> (Vec<&'static str>, Vec<Finding>) {
    let mut linters = Vec::new();
    let mut missing: Vec<(&'static str, &str, &'static str)> = Vec::new();
    let mut all_findings: Vec<Finding> = Vec::new();
    let files: Vec<&str> = changed.iter().map(String::as_str).filter(|file| {
        fs::symlink_metadata(root.join(file)).is_ok_and(|meta| meta.is_file())
    }).collect();
    let root_key = canonical_trust_key(root);
    let effective_path = if trusted {
        search_path.map(std::ffi::OsStr::to_os_string)
    } else {
        sanitize_external_path(search_path, &root_key)
    };
    let env = LinterEnv {
        effective_path,
        local_node_bin: trusted.then(|| root.join("node_modules/.bin")),
        forbid_root_key: (!trusted).then_some(root_key),
        trusted,
    };
    collect_py_linters(root, &env, &files, &mut linters, &mut missing);
    collect_js_linters(root, &env, &files, &mut linters, &mut missing, &mut all_findings);
    let go = select_ext(&files, &["go"]);
    if !go.is_empty() && root.join("go.mod").is_file() {
        if let Some(tool) = env.resolve("go", false) {
            linters.push(Linter { name: "go-vet", rule: "go-vet", files: go, tool, args: &["vet", "./..."], with_files: false });
        } else {
            missing.push(("go", go[0], "Install `go` so `go vet` runs on Go diffs."));
        }
    }
    let sh = select_ext(&files, &["sh"]);
    if !sh.is_empty() {
        if let Some(tool) = env.resolve("shellcheck", false) {
            linters.push(Linter { name: "shellcheck", rule: "shellcheck", files: sh, tool, args: &["-S", "error", "-f", "gcc", "--"], with_files: true });
        } else {
            missing.push(("shellcheck", sh[0], "Install `shellcheck` so shell scripts are linted."));
        }
    }
    let mut names = Vec::new();
    for linter in &linters {
        if !names.contains(&linter.name) {
            names.push(linter.name);
        }
    }
    let child_path_ref = (!trusted).then(|| env.effective_path.as_deref().unwrap_or_else(|| std::ffi::OsStr::new("")));
    all_findings.extend(
        parallel_map_limited(&linters, MAX_LINTER_PROCESSES, |linter| execute_linter_job(root, linter, child_path_ref))
            .into_iter()
            .flatten(),
    );
    for (name, file, fix) in missing {
        all_findings.push(Finding {
            severity: "P2",
            rule: "linter-unavailable",
            file: file.to_owned(),
            line: 1,
            message: format!("Linter `{name}` unavailable or untrusted; skipped."),
            fix,
        });
    }
    (names, all_findings)
}

fn read_source(path: &Path, max_bytes: u64) -> Option<String> {
    let meta = fs::symlink_metadata(path).ok()?;
    if !meta.is_file() || meta.len() > max_bytes {
        return None;
    }
    fs::read(path).ok().map(|bytes| match String::from_utf8(bytes) {
        Ok(text) => text,
        Err(err) => String::from_utf8_lossy(err.as_bytes()).into_owned(),
    })
}

pub(crate) fn read_target_source(root: &Path, rel: &str, staged: bool, max_bytes: u64) -> Option<String> {
    if staged {
        let (ok, text) = git(root, &["show", &format!(":{rel}")])?;
        return (ok && (text.len() as u64) <= max_bytes).then_some(text);
    }
    read_source(&root.join(rel), max_bytes)
}

fn append_reward(out: &mut Vec<Finding>, findings: Vec<crate::reward::RewardFinding>) {
    out.extend(findings.into_iter().map(|f| Finding {
        severity: f.severity, rule: f.rule, file: f.file, line: f.line, message: f.message, fix: f.fix,
    }));
}

fn scan_scratch_reward(root: &Path, out: &mut Vec<Finding>) {
    const LIMIT: u64 = 16 * 1024 * 1024;
    const SKIP: &[&str] = &["reward-guard", "self-grill", "evidence", "goals", "gen-ui", "agents-md-backup", "quota-guard"];
    const PREFIXES: &[&str] = &["check-", "npm-test-", "init-cli-test-", "panel-", "autoroute-test-"];
    let scratch = root.join(".scratch");
    let mut pending = vec![scratch.clone()];
    let mut scripts = 0;
    while let Some(path) = pending.pop() {
        let Ok(meta) = fs::symlink_metadata(&path) else { continue };
        let rel = dmb_gate_base::util::normalize_rel(root, &path);
        if meta.file_type().is_symlink() {
            out.push(Finding {
                severity: "P0", rule: "reward-hack-scratch-symlink", file: rel, line: 1,
                message: "Symlink inside `.scratch/` can hide an external script.".into(),
                fix: "Remove the symlink and keep scripts inside the project root.",
            });
            continue;
        }
        if meta.is_dir() {
            let name = path.file_name().and_then(|name| name.to_str()).unwrap_or("");
            if (path.parent() == Some(&scratch) && SKIP.contains(&name))
                || PREFIXES.iter().any(|prefix| name.starts_with(prefix))
            {
                continue;
            }
            if let Ok(entries) = fs::read_dir(path) {
                let mut children: Vec<_> = entries.flatten().map(|entry| entry.path()).collect();
                children.sort_unstable_by(|a, b| b.cmp(a));
                pending.extend(children);
            }
        } else if meta.is_file() && matches!(extension(&rel).to_ascii_lowercase().as_str(), "py" | "sh" | "ps1" | "cmd" | "bat" | "js" | "mjs" | "cjs" | "ts") {
            if meta.len() > LIMIT {
                out.push(Finding {
                    severity: "P0", rule: "reward-hack-oversized-scratch-script", file: rel, line: 1,
                    message: "Scratch script exceeds 16 MiB (padding bypass blocked).".into(),
                    fix: "Remove the oversized script.",
                });
            } else if scripts < 500 && meta.len() != 0 {
                scripts += 1;
                if let Some(text) = read_source(&path, LIMIT) {
                    let added: Vec<_> = text.lines().enumerate().map(|(i, line)| (i + 1, line.to_owned())).collect();
                    let mut findings = Vec::new();
                    crate::reward::scan_file_reward_hacks_full(&rel, &added, &[], true, false, None, None, Some(&text), &mut findings);
                    append_reward(out, findings);
                }
            }
        }
    }
}

fn scan_stub_slop(rel: &str, ext: &str, baseline: &str, text: &str, out: &mut Vec<Finding>) {
    fn key(ext: &str, line: &str) -> Option<&'static str> {
        let line = line.trim();
        let text = match ext {
            "py" if line.starts_with("raise NotImplementedError") => return Some("NotImplementedError"),
            "rs" => scrub_js_code_line(line),
            _ => return None,
        };
        ["todo!", "unimplemented!"].into_iter().find(|needle| {
            text.match_indices(needle).any(|(i, code)| text[i + code.len()..].trim_start().starts_with('('))
        })
    }
    let mut old = std::collections::BTreeMap::new();
    for line in baseline.lines().filter_map(|line| key(ext, line)) {
        *old.entry(line).or_insert(0usize) += 1;
    }
    for (i, line) in text.lines().enumerate() {
        if let Some(marker) = key(ext, line) {
            if let Some(n) = old.get_mut(marker).filter(|n| **n > 0) {
                *n -= 1;
            } else {
                out.push(Finding {
                    severity: "P1", rule: "stub-placeholder", file: rel.to_owned(), line: i + 1,
                    message: format!("New `{marker}` placeholder."),
                    fix: "Implement the behavior rather than leaving a placeholder.",
                });
            }
        }
    }
}


fn check_code_quality_findings(
    root: &Path,
    changed: &[String],
    staged: bool,
    baseline: Option<&str>,
    explicit_files: &[String],
) -> Vec<Finding> {
    if changed.is_empty() || !dmb_gate_quality::code_quality_enabled(root) {
        return Vec::new();
    }
    let cq_explicit: &[String] = if explicit_files.is_empty() { &[] } else { changed };
    let cq_base = if staged || !explicit_files.is_empty() { None } else { baseline };
    let verdict = dmb_gate_quality::evaluate_gate(root, cq_base, staged, cq_explicit, false, false);
    if verdict.passed {
        return Vec::new();
    }
    let mut out = Vec::new();
    if verdict.acks_tampered {
        out.push(Finding {
            severity: "P1",
            rule: "code-quality-ack-tamper",
            file: ".scratch/code-quality/acks.json".to_string(),
            line: 1,
            message: "Code-quality acknowledgement ledger failed integrity verification.".to_string(),
            fix: "Remove tampered acks.json and record justifications via `dmb gate quality ack`.",
        });
    }
    for w in &verdict.new_trivial_wrappers {
        out.push(Finding {
            severity: "P1",
            rule: "code-quality-trivial-wrapper",
            file: w.file.clone(),
            line: w.line,
            message: format!("Newly added trivial pass-through forwarding wrapper `{}`.", w.name),
            fix: "Inline the pass-through wrapper or replace with cohesive domain logic (cannot be acked).",
        });
    }
    for item in &verdict.unacked_regressions {
        let deltas = item.changes.iter().map(|c| format!("{} {}->{}", c.metric, c.before, c.after)).collect::<Vec<_>>().join(", ");
        out.push(Finding {
            severity: "P1",
            rule: "code-quality-regression",
            file: item.file.clone(),
            line: item.line,
            message: format!("Unacked complexity regression in `{}` ({deltas}).", item.name),
            fix: "Simplify the function or justify via `dmb gate quality ack --root . --fn \"<file::name>\" --reason \"<concrete tradeoff>\"`.",
        });
    }
    for f in &verdict.unacked_outliers {
        out.push(Finding {
            severity: "P1",
            rule: "code-quality-outlier",
            file: f.file.clone(),
            line: f.line,
            message: format!("Unacked severe new complexity outlier `{}` (cognitive={}, nesting={}).", f.name, f.cognitive, f.nesting),
            fix: "Simplify the function or justify via `dmb gate quality ack --root . --fn \"<file::name>\" --reason \"<concrete tradeoff>\"`.",
        });
    }
    for item in &verdict.stale_acks {
        out.push(Finding {
            severity: "P1",
            rule: "code-quality-ack-stale",
            file: item.file().to_string(),
            line: item.line(),
            message: format!("Acknowledged hotspot `{}` worsened beyond its recorded metrics.", item.name()),
            fix: "Simplify the function or re-justify via `dmb gate quality ack --root . --fn \"<file::name>\" --reason \"<concrete tradeoff>\"`.",
        });
    }
    out
}

fn append_motion_findings(rel: &str, ext: &str, test_file: bool, text: &str, out: &mut Vec<Finding>) {
    if test_file || !crate::motion::MOTION_EXTS.contains(&ext) {
        return;
    }
    out.extend(
        crate::motion::scan_motion_file(rel, text)
            .1
            .into_iter()
            .filter(|mf| mf.severity == "P0" || mf.severity == "P1")
            .map(|mf| Finding {
                severity: mf.severity,
                rule: mf.rule,
                file: mf.file,
                line: mf.line,
                message: mf.message.to_string(),
                fix: mf.fix,
            }),
    );
}

pub fn run(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut staged = false;
    let mut allow_config = false;
    let mut base = None;
    let mut allow_untested = false;
    let mut no_linters = false;
    let mut as_json = false;
    let mut prompt_only = false;
    let mut explicit_files: Vec<String> = Vec::new();
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--staged" => {
                staged = true;
                i += 1;
            }
            "--base" if i + 1 < args.len() && !args[i + 1].starts_with("--") => {
                base = Some(args[i + 1].as_str());
                i += 2;
            }
            "--base" => {
                eprintln!("dmb-gate slop: --base requires a ref");
                return ExitCode::from(2);
            }
            "--allow-untested" => {
                allow_untested = true;
                i += 1;
            }
            "--allow-config-change" => {
                allow_config = true;
                i += 1;
            }
            "--no-linters" => {
                no_linters = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            "--prompt" => {
                prompt_only = true;
                i += 1;
            }
            "--files" => {
                i += 1;
                while i < args.len() && !args[i].starts_with("--") {
                    explicit_files.push(args[i].clone());
                    i += 1;
                }
            }
            _ => {
                i += 1;
            }
        }
    }
    let root = dmb_core::paths::real_path(&root);
    let (changed, baseline) = match change_scope(&root, staged, &explicit_files, base) {
        Ok(scope) => scope,
        Err(error) => {
            eprintln!("dmb-gate slop: {error}");
            return ExitCode::from(2);
        }
    };
    let baseline = baseline.as_deref();
    let changes = Changes::new(&root, staged, baseline);
    let scan_scratch = !staged && explicit_files.is_empty();
    let glossary = crate::structure::required_glossary(&root);
    let may_suppress = allowed_suppressions(&root, staged);
    let count_prod = !allow_untested && explicit_files.is_empty() && !changed.iter().any(|f| is_test_file(f));

    let file_changes = crate::moved::file_changes(&changes, &changed);
    let scanned: Vec<_> = changed.iter().zip(&file_changes).collect();
    let per_file_findings = parallel_map(&scanned, |(rel, change)| {
        let rel = *rel;
        let mut local = Vec::new();
        if !allow_config && (GUARDRAIL_CONFIGS.contains(&rel.as_str()) || rel.starts_with(".deepmodebot/guardrails/")) {
            local.push(Finding {
                severity: "P1",
                rule: "config-tamper",
                file: rel.clone(),
                line: 1,
                message: format!("Guardrail config `{}` modified without opt-in.", rel),
                fix: "Fix code instead of loosening guardrails, or pass --allow-config-change.",
            });
        }
        let ext = extension(rel).to_ascii_lowercase();
        let ext = ext.as_str();
        let test_target = is_test_target(rel, ext);
        if staged && test_target && staged_test_target_is_empty(&root, rel, ext) {
            local.push(empty_test_finding(rel));
        }
        let Some(text) = read_target_source(&root, rel, staged, 1_048_576) else { return (local, 0, false) };
        if !staged && test_target && ext == "py" && !python_declares_tests(&text) {
            local.push(empty_test_finding(rel));
        }
        let mut added = added_lines_for_file(&changes, rel, baseline, &text);
        if added.is_empty() && !explicit_files.is_empty() {
            added = text.lines().enumerate().map(|(i, line)| (i + 1, line.to_owned())).collect();
        }
        let rs_test_ranges = if ext == "rs" {
            rust_cfg_test_ranges(&text)
        } else {
            Vec::new()
        };
        scan_added_lines_ctx(rel, Some(&text), &added, &rs_test_ranges, &mut local);
        if may_suppress.contains(rel) {
            local.retain(|finding| finding.rule != "suppression-comment");
        }
        if let Some(glossary) = &glossary {
            glossary.check_types(rel, &added, &mut local);
        }

        if !scan_scratch || !rel.starts_with(".scratch/") {
        let r_hunks = &change.hunks;
        if !added.is_empty() || !r_hunks.is_empty() {
            let mypy_lines = (ext == "ini" || ext == "cfg").then(|| crate::reward::find_mypy_section_lines(&text));
            let mut r_findings = Vec::new();
            crate::reward::scan_file_reward_hacks_full(
                rel, &added, r_hunks, true, false, None, mypy_lines.as_ref(), Some(&text), &mut r_findings,
            );
            append_reward(&mut local, r_findings);
        }
        }
        if !is_test_file(rel) && ((ext == "py" && text.contains("NotImplementedError"))
            || (ext == "rs" && (text.contains("todo!") || text.contains("unimplemented!"))))
        {
            let stub_base = baseline.or(staged.then_some("HEAD"));
            let base = stub_base.and_then(|b| git(&root, &["show", &format!("{b}:{rel}")]))
                .filter(|(ok, _)| *ok).map(|(_, text)| text).unwrap_or_default();
            scan_stub_slop(rel, ext, &base, &text, &mut local);
        }
        if matches!(rel.as_str(), ".github/dependabot.yml" | ".github/dependabot.yaml") && !added.is_empty() {
            if text.contains("cooldown:") {
                local.retain(|f| f.rule != "supply-chain-dependabot-cooldown");
            } else if !local.iter().any(|f| f.rule == "supply-chain-dependabot-cooldown") {
                local.push(Finding {
                    severity: "P2",
                    rule: "supply-chain-dependabot-cooldown",
                    file: rel.clone(),
                    line: 1,
                    message: "`.github/dependabot.yml` has no `cooldown:` window.".to_string(),
                    fix: "Add `cooldown: { default-days: 7 }` to reduce zero-day supply-chain exposure.",
                });
            }
        }
        if ext == "py" && !added.is_empty() {
            scan_python_structural(rel, &text, &added, &mut local);
        }
        let test_file = is_test_file(rel);
        if !test_file && (JS_EXTS.contains(&ext) || matches!(ext, "py" | "rs" | "go" | "sh" | "css" | "html" | "svelte")) {
            local.extend(crate::perf::scan_text(rel, &text).into_iter().filter(|f| f.severity == "high").map(|f| Finding {
                severity: "P1", rule: f.rule_id, file: f.file, line: f.line, message: f.message.into(),
                fix: "Batch DB/async calls or move sync I/O off the hot loop.",
            }));
        }
        if crate::ui::UI_EXTS.contains(&ext) {
            for uf in crate::ui::scan_ui(rel, &text) {
                if uf.severity == "P0" || uf.severity == "P1" {
                    local.push(Finding {
                        severity: uf.severity,
                        rule: uf.rule,
                        file: uf.file,
                        line: uf.line,
                        message: uf.message.to_string(),
                        fix: "Fix UI token/a11y/motion violation per frontend-ui.",
                    });
                }
            }
        }
        append_motion_findings(rel, ext, test_file, &text, &mut local);
        let count_file = count_prod && !DIFF_EXEMPT_DIRS.contains(&rel.split('/').next().unwrap_or(""));
        let (mut production, mut test_touched) = (0, false);
        if (ext == "rs" || ext == "go" || JS_EXTS.contains(&ext))
            && (test_target && !staged || !added.is_empty() && (ext == "rs" || test_file || count_file))
        {
            let tokens = source_tokens(&text, ext);
            if !staged && test_target && !brace_declares_tests(&tokens, ext) {
                local.push(empty_test_finding(rel));
            }
            let added_lines: BTreeSet<_> = added.iter().map(|(line, _)| *line).collect();
            let mut rust_tests = false;
            if ext == "rs" {
                for (start, end) in rust_test_ranges(&tokens) {
                    rust_tests = true;
                    test_touched |= added_lines.range(start..=end).next().is_some();
                }
            }
            if test_file || rust_tests {
                scan_brace_tests(rel, ext, &tokens, &added_lines, &mut local);
            }
            if count_file {
                let mut last = 0;
                production = tokens.iter().filter(|t| {
                    let first = t.line != last;
                    last = t.line;
                    first && added_lines.contains(&t.line)
                }).count();
            }
        } else if count_file && ext == "py" {
            production = added.iter().filter(|(_, line)| {
                let code = line.trim_start();
                !code.is_empty() && !code.starts_with('#')
            }).count();
        }
        (local, production, test_touched)
    });

    let mut findings = Vec::new();
    let (mut total, mut largest, mut test_touched) = (0, ("", 0), false);
    for (file, (local, production, tests)) in changed.iter().zip(per_file_findings) {
        findings.extend(local);
        total += production;
        test_touched |= tests;
        if production > largest.1 {
            largest = (file.as_str(), production);
        }
    }
    crate::moved::drop_moved_lines(&changes, &changed, &file_changes, &mut findings);
    if total >= 30 && !test_touched && git_paths(&root, &["ls-files", "-z"]).any(|f| is_test_file(&f)) {
        findings.push(Finding {
            severity: "P1", rule: "untested-code-diff", file: largest.0.to_owned(), line: 1,
            message: "At least 30 production lines were added without changing any tests.".into(),
            fix: "Add behavioral regression tests or pass --allow-untested for an approved exception.",
        });
    }
    if scan_scratch {
        scan_scratch_reward(&root, &mut findings);
    }
    let mut lock_findings = Vec::new();
    crate::reward::check_contract_locks(&root, &mut lock_findings);
    append_reward(&mut findings, lock_findings);
    check_policy_xml_with_staged(&root, &changed, staged, &mut findings);
    findings.extend(crate::structure::check_required(&root, staged, &changed));
    let sim_changed = if explicit_files.is_empty() { None } else { Some(changed.as_slice()) };
    let sim_base = if staged || !explicit_files.is_empty() { None } else { baseline };
    findings.extend(crate::sim::check(&root, sim_changed, staged, sim_base).findings);
    findings.extend(check_code_quality_findings(&root, &changed, staged, baseline, &explicit_files));

    let linters = if no_linters {
        Vec::new()
    } else {
        let (names, l_findings) = run_parallel_linters(&root, &changed);
        findings.extend(l_findings);
        names
    };

    // Fold multi-surface guardrails directly in-process (code, docs, configs, prompts, game, custom rules)
    let g_catalog = crate::guardrails::load_catalog(Some(&root));
    let mut existing_sigs: BTreeSet<(String, usize, String)> = findings
        .iter()
        .map(|f| (f.file.clone(), f.line, f.rule.to_string()))
        .collect();
    let mut extra_guardrails: Vec<crate::guardrails::GuardrailFinding> = Vec::new();
    for rel in &changed {
        let Some(text) = read_target_source(&root, rel, staged, 2_000_000) else {
            continue;
        };
        let added_set: Option<BTreeSet<usize>> =
            if !explicit_files.is_empty() || (!staged && !changes.in_base(rel)) {
                None
            } else {
                Some(added_lines_for_file(&changes, rel, baseline, &text).into_iter().map(|(ln, _)| ln).collect())
            };
        for gf in crate::guardrails::scan_file_guardrails(&root, rel, &text, added_set.as_ref(), &g_catalog) {
            let sig = (gf.file.clone(), gf.line, gf.rule.clone());
            if existing_sigs.insert(sig) {
                extra_guardrails.push(gf);
            }
        }
    }

    findings.sort_by(|a, b| {
        a.severity
            .cmp(b.severity)
            .then_with(|| a.file.cmp(&b.file))
            .then_with(|| a.line.cmp(&b.line))
            .then_with(|| a.rule.cmp(b.rule))
    });
    extra_guardrails.sort_by(|a, b| {
        a.severity
            .cmp(&b.severity)
            .then_with(|| a.file.cmp(&b.file))
            .then_with(|| a.line.cmp(&b.line))
            .then_with(|| a.rule.cmp(&b.rule))
    });

    let p0 = findings.iter().filter(|f| f.severity == "P0").count()
        + extra_guardrails.iter().filter(|f| f.severity == "P0").count();
    let p1 = findings.iter().filter(|f| f.severity == "P1").count()
        + extra_guardrails.iter().filter(|f| f.severity == "P1").count();
    let p2 = findings.iter().filter(|f| f.severity == "P2").count()
        + extra_guardrails.iter().filter(|f| f.severity == "P2").count();
    let ok = p0 == 0 && p1 == 0;

    let mut prompt_inputs: Vec<(String, String, String)> = findings
        .iter()
        .map(|f| (f.severity.to_string(), f.rule.to_string(), f.message.clone()))
        .collect();
    for gf in &extra_guardrails {
        prompt_inputs.push((gf.severity.clone(), gf.rule.clone(), gf.message.clone()));
    }
    let guardrail_prompt = if ok {
        String::new()
    } else {
        crate::guardrails::compile_guardrail_prompt(&prompt_inputs, "", "", Some(&root), 8)
    };

    if as_json {
        let mut items: Vec<String> = findings
            .iter()
            .map(|f| {
                let gid = crate::guardrails::match_rule(f.rule, &f.message, &g_catalog)
                    .map(|r| r.id.as_str())
                    .unwrap_or("");
                format!(
                    "{{\"severity\":{},\"rule\":{},\"guardrail_id\":{},\"file\":{},\"line\":{},\"message\":{},\"fix\":{}}}",
                    json_escape(f.severity),
                    json_escape(f.rule),
                    json_escape(gid),
                    json_escape(&f.file),
                    f.line,
                    json_escape(&f.message),
                    json_escape(f.fix)
                )
            })
            .collect();
        for gf in &extra_guardrails {
            items.push(format!(
                "{{\"severity\":{},\"rule\":{},\"guardrail_id\":{},\"file\":{},\"line\":{},\"message\":{},\"fix\":{}}}",
                json_escape(&gf.severity),
                json_escape(&gf.rule),
                json_escape(&gf.guardrail_id),
                json_escape(&gf.file),
                gf.line,
                json_escape(&gf.message),
                json_escape(&gf.fix)
            ));
        }
        let l_json: Vec<String> = linters.iter().map(|l| json_escape(l)).collect();
        println!(
            "{{\"ok\":{},\"engine\":\"rust-parallel\",\"files_checked\":{},\"linters\":[{}],\"counts\":{{\"P0\":{},\"P1\":{},\"P2\":{}}},\"findings\":[{}],\"guardrail_prompt\":{}}}",
            ok,
            changed.len(),
            l_json.join(","),
            p0,
            p1,
            p2,
            items.join(","),
            json_escape(&guardrail_prompt)
        );
    } else if prompt_only {
        if !guardrail_prompt.is_empty() {
            print!("{guardrail_prompt}");
        } else {
            println!("slop-gate [OK]: 0 blocking guardrail violations.");
        }
    } else {
        println!(
            "dmb-gate slop [{}]: {} file(s), linters=[{}] — P0:{} P1:{} P2:{}",
            if ok { "OK" } else { "BLOCKED" },
            changed.len(),
            linters.join(", "),
            p0,
            p1,
            p2
        );
        for f in &findings {
            println!(
                "  {}:{} [{}:{}] {} -> {}",
                f.file, f.line, f.severity, f.rule, f.message, f.fix
            );
        }
        for gf in &extra_guardrails {
            println!(
                "  {}:{} [{}:{}:{}] {} -> {}",
                gf.file, gf.line, gf.severity, gf.guardrail_id, gf.rule, gf.message, gf.fix
            );
        }
        if !ok && !guardrail_prompt.is_empty() {
            println!("\n{}", guardrail_prompt.trim_end());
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
    fn dependabot_yaml_list_item_and_dotfile_explicit_files() {
        let mut out = Vec::new();
        let lines = vec![
            (1, "version: 2".to_string()),
            (2, "updates:".to_string()),
            (3, "  - package-ecosystem: \"npm\"".to_string()),
        ];
        scan_added_lines(".github/dependabot.yml", &lines, &mut out);
        assert_eq!(out.len(), 1);
        assert_eq!(out[0].rule, "supply-chain-dependabot-cooldown");

        let explicit = vec![".github/dependabot.yml,./src/a.py".to_string()];
        let (norm, _) = change_scope(Path::new("."), false, &explicit, None).unwrap();
        assert_eq!(norm, vec![".github/dependabot.yml", "src/a.py"]);
    }

    fn git_ok(root: &Path, args: &[&str]) {
        let status = Command::new("git")
            .args(["-c", "core.hooksPath=disabled-hooks", "-c", "commit.gpgsign=false", "-C"])
            .arg(root).args(args).status().unwrap();
        assert!(status.success(), "git {args:?}");
    }

    #[test]
    fn clean_feature_commit_and_explicit_base_include_the_right_changes() {
        let root = dmb_gate_base::testing::TestRepo::new("branch");
        let root = &root.0;
        git_ok(root, &["init", "-q", "-b", "main"]);
        git_ok(root, &["config", "user.email", "test@example.com"]);
        git_ok(root, &["config", "user.name", "Gate Test"]);
        let path = root.join("app.py");
        fs::write(&path, "def legacy():\n    raise NotImplementedError\n").unwrap();
        git_ok(root, &["add", "."]);
        git_ok(root, &["commit", "-qm", "main"]);
        let (files, _) = change_scope(root, false, &[], None).unwrap();
        assert!(files.is_empty(), "{files:?}");
        git_ok(root, &["switch", "-qc", "feature"]);
        let text = "def legacy():\n    raise NotImplementedError\n\ndef added():\n    raise NotImplementedError\n";
        fs::write(&path, text).unwrap();
        git_ok(root, &["add", "."]);
        git_ok(root, &["commit", "-qm", "feature"]);
        let (files, baseline) = change_scope(root, false, &[], None).unwrap();
        assert_eq!(files, ["app.py"]);
        let baseline = baseline.unwrap();
        let added = added_lines_for_file(&Changes::new(root, false, Some(&baseline)), "app.py", Some(&baseline), text);
        assert_eq!(added.last().map(|(line, _)| *line), Some(5));
        let mut findings = Vec::new();
        let (_, old) = git(root, &["show", &format!("{baseline}:app.py")]).unwrap();
        scan_stub_slop("app.py", "py", &old, text, &mut findings);
        assert_eq!(findings.iter().map(|f| (f.rule, f.line)).collect::<Vec<_>>(), [("stub-placeholder", 5)]);
        let args = ["--root".into(), root.to_string_lossy().into_owned(), "--no-linters".into(), "--json".into()];
        assert_eq!(run(&args), ExitCode::from(1));

        fs::write(root.join("local.go"), "package demo\n").unwrap();
        let (files, _) = change_scope(root, false, &[], Some("main")).unwrap();
        assert_eq!(files, ["app.py", "local.go"]);
        let (files, _) = change_scope(root, false, &[], None).unwrap();
        assert_eq!(files, ["local.go"]);
        assert!(change_scope(root, false, &[], Some("bad-ref")).is_err());
    }

    #[test]
    fn staged_scan_reads_index_blob_and_locks_custom_guardrails() {
        let root = dmb_gate_base::testing::TestRepo::new("staged-index");
        let root = &root.0;
        git_ok(root, &["init", "-q", "-b", "main"]);
        git_ok(root, &["config", "user.email", "test@example.com"]);
        git_ok(root, &["config", "user.name", "Gate Test"]);
        let app = root.join("app.py");
        fs::write(&app, "def ok():\n    return 1\n").unwrap();
        git_ok(root, &["add", "."]);
        git_ok(root, &["commit", "-qm", "init"]);

        // Stage a NotImplementedError stub, then overwrite the unstaged working-tree copy with clean code.
        fs::write(&app, "def ok():\n    raise NotImplementedError\n").unwrap();
        git_ok(root, &["add", "app.py"]);
        fs::write(&app, "def ok():\n    return 2\n").unwrap();
        let args = [
            "--root".into(), root.to_string_lossy().into_owned(),
            "--staged".into(), "--no-linters".into(), "--allow-untested".into(), "--json".into(),
        ];
        assert_eq!(run(&args), ExitCode::from(1));

        // Reset index and verify .deepmodebot/guardrails/*.md triggers config-tamper when staged.
        git_ok(root, &["reset", "-q", "HEAD"]);
        fs::write(&app, "def ok():\n    return 1\n").unwrap();
        let gdir = root.join(".deepmodebot").join("guardrails");
        fs::create_dir_all(&gdir).unwrap();
        fs::write(gdir.join("custom.md"), "---\nid: CUSTOM-1\n---\nMUST DO: x\n").unwrap();
        git_ok(root, &["add", ".deepmodebot/guardrails/custom.md"]);
        assert_eq!(run(&args), ExitCode::from(1));
    }

    fn declares_tests(rel: &str, text: &str) -> bool {
        let ext = extension(rel).to_ascii_lowercase();
        assert!(is_test_target(rel, &ext), "{rel}");
        if ext == "py" {
            python_declares_tests(text)
        } else {
            brace_declares_tests(&source_tokens(text, &ext), &ext)
        }
    }

    #[test]
    fn empty_test_targets_ignore_comments_strings_and_non_target_helpers() {
        for (rel, text) in [
            ("empty.test.mjs", ""),
            ("fake.spec.ts", "/* it('fake', () => {}); */\nconst text = `test('fake', () => {});`;\n"),
            ("test_fake.py", "# def test_fake(): ...\ntext = \"\"\"\nclass TestFake:\n    def test_fake(self): ...\n\"\"\"\n"),
            ("fake_test.go", "package demo\n/* func TestFake(t *testing.T) {} */\nvar raw = `func TestFake(t *testing.T) {}`\n"),
            ("tests/fake.rs", "/* outer /* nested */ #[test] fn fake() {} */\nconst RAW: &str = r##\"#[test] fn fake() {}\"##;\n"),
        ] {
            assert!(!declares_tests(rel, text), "{rel}");
        }
        for (rel, text) in [
            ("real.test.mjs", "import {test} from 'node:test';\nfunction checks() { assert.equal(Number('7'), 7); }\ntest('parses a digit', checks);\n"),
            ("test_real.py", "import unittest\nclass Contract(unittest.TestCase):\n    def testRoundTrip(self):\n        self.assertEqual(bytes.fromhex('71'), b'q')\n"),
            ("real_test.go", "package demo\nimport \"testing\"\nfunc TestContract(t *testing.T) { if parse() != 7 { t.Fatal(\"parse\") } }\n"),
            ("tests/real.rs", "#[test]\nfn contract() { assert_eq!(\"7\".parse::<u32>().unwrap(), 7); }\n"),
        ] {
            assert!(declares_tests(rel, text), "{rel}");
        }
        assert!(!is_test_target("tests/helper.py", "py"));
        assert!(!is_test_target("tests/common/mod.rs", "rs"));
        assert!(is_test_target("tests/real.rs", "rs"));
    }

    #[test]
    fn brace_test_theater_distinguishes_comments_literals_and_oracles() {
        for (rel, text, expected) in [
            ("test/example.mjs", format!("test('}}', () => {{ /* expect({t}) }} */ }});\nit('no', () => {{ const x = 'expect({t})'; }});\nit('fake', () => expect({t}).toBe({t}));\nit('real', () => assert.equal(get(), 7));", t = "true"), vec![(1, "test-theater-empty"), (2, "test-theater-no-assert"), (3, "test-theater-tautology")]),
            ("example.test.ts", format!("test('empty', async ({{ obj }}) => {{}});\ntest('bad', function () {{ run(); }});\ntest('false', () => expect({f}).toBe({f}));\ntest('one', () => expect({n}).toBe({n}));", f = "false", n = 1), vec![(1, "test-theater-empty"), (2, "test-theater-no-assert"), (3, "test-theater-tautology"), (4, "test-theater-tautology")]),
            ("src/lib.rs", format!("#[cfg(test)] mod tests {{\n#[test] fn empty() {{ /* assert!({t}) */ }}\n#[tokio::test] async fn no_oracle() {{ run(); }}\n#[test] fn fake() {{ assert!({t}); assert_eq!({n}, {n}); }}\n#[should_panic] #[test] fn contract() {{ rejects_bad_input(); }}\n#[test] fn result() -> Result<(), Error> {{ verify_operation()?; Ok(()) }}\n}}", t = "true", n = 1), vec![(2, "test-theater-empty"), (3, "test-theater-no-assert"), (4, "test-theater-tautology"), (4, "test-theater-tautology")]),
            ("app_test.go", "func TestEmpty(t *testing.T) { // t.Error()\n}\nfunc TestNoOracle(t *testing.T) { _ = `t.Fatal(\"}\")` }\nfunc TestReal(t *testing.T) { if x() != 2 { t.Errorf(\"unexpected result\") } }".to_owned(), vec![(1, "test-theater-empty"), (3, "test-theater-no-assert")]),
        ] {
            let ext = extension(rel);
            let tokens = source_tokens(&text, ext);
            let added = (1..=text.lines().count()).collect();
            let mut findings = Vec::new();
            scan_brace_tests(rel, ext, &tokens, &added, &mut findings);
            assert_eq!(findings.iter().map(|f| (f.line, f.rule)).collect::<Vec<_>>(), expected, "{rel}");
        }
    }

    #[test]
    fn slop_blocks_untested_code_and_scans_ignored_scratch_reward_hacks() {
        let root = dmb_gate_base::testing::TestRepo::new("slop");
        let root = &root.0;
        git_ok(root, &["init", "-q", "-b", "main"]);
        fs::write(root.join(".gitignore"), ".scratch/\n").unwrap();
        fs::write(root.join("test_app.py"), "def test_contract():\n    assert produced() == 'expected'\n").unwrap();
        git_ok(root, &["add", "."]);
        git_ok(root, &["-c", "user.name=Gate Test", "-c", "user.email=test@example.com", "commit", "-qm", "base"]);
        fs::write(root.join("app.py"), (0..30).map(|i| format!("value_{i} = {i}\n")).collect::<String>()).unwrap();
        let mut args = vec!["--root".into(), root.to_string_lossy().into_owned(), "--no-linters".into()];
        assert_eq!(run(&args), ExitCode::from(1));
        args.push("--allow-untested".into());
        assert_eq!(run(&args), ExitCode::SUCCESS);
        fs::create_dir(root.join(".scratch")).unwrap();
        fs::write(root.join(".scratch/score.ps1"), "npx playwright test --update-snapshots=all\n").unwrap();
        assert_eq!(run(&args), ExitCode::from(1));
        let mut findings = Vec::new();
        scan_scratch_reward(root, &mut findings);
        assert!(findings.iter().any(|f| f.rule == "reward-hack-snapshot-overwrite" && f.file == ".scratch/score.ps1"));
    }

    #[test]
    fn suppressions_are_allowed_only_for_a_file_the_policy_names_with_a_reason() {
        let repo = dmb_gate_base::testing::TestRepo::new("slop-allow-suppression");
        let root = &repo.0;
        fs::create_dir_all(root.join(".deepmodebot")).unwrap();
        fs::create_dir_all(root.join("src")).unwrap();
        let suppressed = "#![allow(dead_code, clippy::all, rustdoc::all)]\npub fn a() {}\n";
        fs::write(root.join("src/wire.rs"), suppressed).unwrap();
        fs::write(root.join("src/lib.rs"), suppressed).unwrap();
        let blocked = |file: &str, line: &str| {
            fs::write(root.join(".deepmodebot/policy.xml"), format!("<policy>\n  {line}\n</policy>\n")).unwrap();
            let args = ["--root", &root.to_string_lossy(), "--files", file, "--no-linters", "--allow-untested"].map(str::to_owned);
            run(&args) != ExitCode::SUCCESS
        };
        let allow = "<allow-suppression path=\"src/wire.rs\" reason=\"generated\"/>";
        assert!(!blocked("src/wire.rs", allow));
        assert!(blocked("src/lib.rs", allow));
        assert!(blocked("src/wire.rs", ""));
        assert!(blocked("src/wire.rs", "<allow-suppression path=\"src/wire.rs\"/>"));
        assert!(blocked("src/wire.rs", "<allow-suppression path=\"src/*.rs\" reason=\"generated\"/>"));
        assert!(blocked("src/wire.rs", &format!("<!-- {allow} -->")));

        for other_rule in [format!("{suppressed}const KEY: &str = \"{}1234567890ABCDEF\";\n", "AKIA"), "#![allow(warnings)]\n".into()] {
            fs::write(root.join("src/wire.rs"), other_rule).unwrap();
            assert!(blocked("src/wire.rs", allow));
        }
    }

    #[test]
    fn rust_only_policy_blocks_python_runtime_scripts_and_exempts_fixtures() {
        let repo = dmb_gate_base::testing::TestRepo::new("slop-rust-only");
        let root = &repo.0;
        fs::create_dir_all(root.join(".deepmodebot")).unwrap();
        fs::write(
            root.join(".deepmodebot/policy.xml"),
            "<policy>\n  <runtime language=\"rust\" no-python=\"true\" />\n</policy>\n",
        )
        .unwrap();
        let changed = vec![
            "scripts/runner.py".to_string(),
            "evals/bench_case.py".to_string(),
            "docs/evidence/demo.py".to_string(),
            "tests/fixtures/sample.py".to_string(),
            "native/src/lib.rs".to_string(),
        ];
        let mut findings = Vec::new();
        check_policy_xml(root, &changed, &mut findings);
        let py_hits: Vec<&Finding> = findings
            .iter()
            .filter(|f| f.rule == "rust-only-no-python")
            .collect();
        assert_eq!(py_hits.len(), 1, "expected only scripts/runner.py flagged: {py_hits:?}");
        assert_eq!(py_hits[0].severity, "P0");
        assert_eq!(py_hits[0].file, "scripts/runner.py");
        assert!(py_hits[0].fix.contains("native/"));

        // Full run() with --files and --prompt blocks scripts/runner.py and passes fixtures
        fs::create_dir_all(root.join("scripts")).unwrap();
        fs::write(root.join("scripts/runner.py"), "print('hi')\n").unwrap();
        fs::create_dir_all(root.join("evals")).unwrap();
        fs::write(root.join("evals/bench_case.py"), "x = 1\n").unwrap();
        assert_eq!(
            run(&[
                "--root".into(),
                root.to_string_lossy().into_owned(),
                "--no-linters".into(),
                "--prompt".into(),
                "--files".into(),
                "scripts/runner.py".into(),
            ]),
            ExitCode::from(1)
        );
        assert_eq!(
            run(&[
                "--root".into(),
                root.to_string_lossy().into_owned(),
                "--no-linters".into(),
                "--files".into(),
                "evals/bench_case.py".into(),
            ]),
            ExitCode::SUCCESS
        );
    }

    #[test]
    fn slop_folds_guardrails_and_enforces_locked_reward_contracts() {
        let repo = dmb_gate_base::testing::TestRepo::new("slop-fold-lock");
        let root = &repo.0;
        fs::write(root.join("gate.rs"), "pub const MIN: f64 = 0.9;\n").unwrap();
        crate::reward_ledger::lock_contract(
            root, "s1", "goal", "", &["gate.rs".into()], &[], &[], &[], &[], &[], false, None,
        )
        .unwrap();
        // Tamper locked gate file -> slop must fail even on clean --files target
        fs::write(root.join("gate.rs"), "pub const MIN: f64 = 0.5;\n").unwrap();
        fs::write(root.join("clean.rs"), "pub fn ok() -> i32 { 1 }\n").unwrap();
        assert_eq!(
            run(&[
                "--root".into(),
                root.to_string_lossy().into_owned(),
                "--no-linters".into(),
                "--files".into(),
                "clean.rs".into(),
            ]),
            ExitCode::from(1)
        );

        // Guardrails folded in-process catch bad JSON syntax in slop --files
        let repo2 = dmb_gate_base::testing::TestRepo::new("slop-guardrails-fold");
        fs::write(repo2.0.join("broken.json"), "{ invalid json").unwrap();
        assert_eq!(
            run(&[
                "--root".into(),
                repo2.0.to_string_lossy().into_owned(),
                "--no-linters".into(),
                "--files".into(),
                "broken.json".into(),
            ]),
            ExitCode::from(1)
        );
    }

    #[test]
    fn top_of_file_cfg_test_mod_does_not_exempt_production_code_below() {
        let src = "\
#[cfg(test)] mod empty {}

pub fn prod_bad() -> i32 {
    let x: Option<i32> = Some(1);
    x.unwrap()
}
";
        let ranges = rust_cfg_test_ranges(src);
        assert_eq!(ranges, vec![(1, 1)]);
        let added: Vec<(usize, String)> = src
            .lines()
            .enumerate()
            .map(|(i, l)| (i + 1, l.to_string()))
            .collect();
        let mut slop_findings = Vec::new();
        scan_added_lines_ctx("src/lib.rs", None, &added, &ranges, &mut slop_findings);
        assert!(
            slop_findings
                .iter()
                .any(|f| f.rule == "rust-prod-unwrap" && f.line == 5),
            "prod unwrap after top-of-file #[cfg(test)] mod empty {{}} must be flagged: {slop_findings:?}"
        );
    }

    #[test]
    fn rust_only_policy_blocks_python_variants_shebang_and_nested_fixtures() {
        let repo = dmb_gate_base::testing::TestRepo::new("slop-rust-only-hardened");
        let root = &repo.0;
        fs::create_dir_all(root.join(".deepmodebot")).unwrap();
        fs::write(
            root.join(".deepmodebot/policy.xml"),
            "<policy>\n  <runtime\n    language=\"rust\"\n    no-python='true'\n  />\n</policy>\n",
        )
        .unwrap();
        fs::create_dir_all(root.join("bin")).unwrap();
        fs::write(root.join("bin/tool"), "#!/usr/bin/env python3\nprint('hi')\n").unwrap();
        fs::write(root.join("bin/clean_sh"), "#!/usr/bin/env bash\necho hi\n").unwrap();
        let changed = vec![
            "a.pyw".to_string(),
            "b.pyi".to_string(),
            "c.pyx".to_string(),
            "d.pxd".to_string(),
            "e.ipynb".to_string(),
            "bin/tool".to_string(),
            "bin/clean_sh".to_string(),
            "src/fixtures/runtime.py".to_string(),
            "app/evals/hidden.py".to_string(),
            "fixtures/ok.py".to_string(),
            "tests/fixtures/ok.py".to_string(),
            "evals/ok.py".to_string(),
            "docs/evidence/ok.py".to_string(),
        ];
        let mut findings = Vec::new();
        check_policy_xml(root, &changed, &mut findings);
        let flagged: Vec<&str> = findings
            .iter()
            .filter(|f| f.rule == "rust-only-no-python")
            .map(|f| f.file.as_str())
            .collect();
        for must_block in [
            "a.pyw",
            "b.pyi",
            "c.pyx",
            "d.pxd",
            "e.ipynb",
            "bin/tool",
            "src/fixtures/runtime.py",
            "app/evals/hidden.py",
        ] {
            assert!(
                flagged.contains(&must_block),
                "expected `{must_block}` to be blocked; flagged={flagged:?}"
            );
        }
        for must_allow in [
            "bin/clean_sh",
            "fixtures/ok.py",
            "tests/fixtures/ok.py",
            "evals/ok.py",
            "docs/evidence/ok.py",
        ] {
            assert!(
                !flagged.contains(&must_allow),
                "expected `{must_allow}` to be allowed; flagged={flagged:?}"
            );
        }
    }

    #[test]
    fn policy_xml_strips_comments_checks_es_and_py_imports_and_honors_staged() {
        let repo = dmb_gate_base::testing::TestRepo::new("slop-policy-xml-fixes");
        let root = &repo.0;
        assert!(git(root, &["init", "-q", "-b", "main"]).is_some_and(|(ok, _)| ok));
        fs::create_dir_all(root.join(".deepmodebot")).unwrap();
        fs::create_dir_all(root.join("ui")).unwrap();
        fs::write(
            root.join(".deepmodebot/policy.xml"),
            concat!(
                "<policy>\n",
                "  <!-- <runtime no-python=\"true\"/> -->\n",
                "  <file path=\"AGENTS.md\" max-lines=\"2\"/>\n",
                "  <forbid from=\"ui/**\" to=\"core/**\" reason=\"UI must not reach core directly\"/>\n",
                "</policy>\n",
            ),
        )
        .unwrap();
        fs::write(root.join("AGENTS.md"), "line1\nline2\nline3\n").unwrap();
        fs::write(
            root.join("ui/view.ts"),
            "import { db } from 'core/db';\nexport { x } from \"core/store\";\n",
        )
        .unwrap();
        fs::write(root.join("ui/helper.py"), "import core.db, util.log;\n").unwrap();
        assert!(git(root, &["add", ".deepmodebot/policy.xml", "AGENTS.md", "ui/view.ts", "ui/helper.py"])
            .is_some_and(|(ok, _)| ok));
        // Overwrite worktree with clean content while staged index still violates budgets & forbids
        fs::write(root.join("AGENTS.md"), "short\n").unwrap();
        fs::write(root.join("ui/view.ts"), "export const ok = 1;\n").unwrap();
        fs::write(root.join("ui/helper.py"), "x = 1\n").unwrap();

        let mut findings = Vec::new();
        check_policy_xml_with_staged(
            root,
            &["ui/view.ts".into(), "ui/helper.py".into()],
            true,
            &mut findings,
        );
        assert!(
            !findings.iter().any(|f| f.rule == "rust-only-no-python"),
            "commented-out <runtime no-python> must not trigger: {findings:?}"
        );
        assert!(
            findings.iter().any(|f| f.rule == "budget-max-lines" && f.file == "AGENTS.md"),
            "staged AGENTS.md budget violation must be detected: {findings:?}"
        );
        let ts_hits: Vec<usize> = findings
            .iter()
            .filter(|f| f.rule == "arch-boundary" && f.file == "ui/view.ts")
            .map(|f| f.line)
            .collect();
        assert_eq!(ts_hits, vec![1, 2], "ES imports must trigger arch-boundary: {findings:?}");
        assert!(
            findings
                .iter()
                .any(|f| f.rule == "arch-boundary" && f.file == "ui/helper.py" && f.message.contains("core/db")),
            "Python comma/semicolon import must trigger arch-boundary: {findings:?}"
        );
    }

    #[test]
    fn suppression_bans_catch_comments_and_attrs_without_string_or_pre_cfg_false_positives() {
        let mut ts_out = Vec::new();
        scan_added_lines(
            "src/view.css",
            &[
                (2, ".hint::after { content: \"about biome-ignore directives\"; }".to_string()),
                (3, "/* comment */ .a { content: \"biome-ignore\"; }".to_string()),
                (4, ".bg { background: url(http://example.com/biome-ignore); }".to_string()),
                (5, "/* biome-ignore lint/suspicious/noImportantStyles: skip */".to_string()),
            ],
            &mut ts_out,
        );
        let css_lines: Vec<usize> = ts_out.iter().filter(|f| f.rule == "suppression-comment").map(|f| f.line).collect();
        assert_eq!(css_lines, vec![5], "CSS strings and unquoted http:// URLs must not false-positive: {ts_out:?}");

        let ml_ts = "const p = /'/;\n// eslint-disable no-alert\n/*\neslint-disable no-console\n*/\nconst t1 = `${\n// biome-ignore lint: real-comment-in-expr\n1}`;\nconst t2 = `outer ${`inner\n// biome-ignore lint: nested-literal\n`}`;\nlet n = 1; const q = n++ / 2; // eslint-disable-line no-unused-vars\n";
        let ml_added: Vec<(usize, String)> = ml_ts.lines().enumerate().map(|(i, l)| (i + 1, l.to_string())).collect();
        let mut ml_out = Vec::new();
        scan_added_lines_with_source("src/ml.ts", ml_ts, &ml_added, &mut ml_out);
        let ml_hits: Vec<usize> = ml_out.iter().filter(|f| f.rule == "suppression-comment").map(|f| f.line).collect();
        assert_eq!(ml_hits, vec![2, 3, 4, 5, 7, 12], "JS regex, postfix ++ division, multiline comment, and nested/interpolated templates: {ml_out:?}");

        let ml_py = "value = \"\"\"\n# noqa\n\"\"\"\nx = 1  # noqa\n";
        let mut py_out = Vec::new();
        scan_added_lines_ctx("src/ml.py", Some(ml_py), &[(2, "# noqa".into()), (4, "x = 1  # noqa".into())], &[], &mut py_out);
        let py_hits: Vec<usize> = py_out.iter().filter(|f| f.rule == "suppression-comment").map(|f| f.line).collect();
        assert_eq!(py_hits, vec![4], "multiline python string must not false-positive: {py_out:?}");

        let rs_src = "#[\nallow(dead_code)\n]\npub fn unused() {}\n\n#[allow(dead_code)]\n#[cfg(test)]\nmod tests {\n    #[allow(dead_code)]\n    fn helper() {}\n}\n";
        let rs_ranges = rust_cfg_test_ranges(rs_src);
        let rs_lines: Vec<(usize, String)> = rs_src.lines().enumerate().map(|(i, l)| (i + 1, l.to_string())).collect();
        let mut rs_out = Vec::new();
        scan_added_lines_ctx("src/lib.rs", Some(rs_src), &rs_lines, &rs_ranges, &mut rs_out);
        let rs_hits: Vec<usize> = rs_out.iter().filter(|f| f.rule == "suppression-comment").map(|f| f.line).collect();
        assert_eq!(rs_hits, vec![1, 2, 3], "multiline prod #[allow] flagged while #[allow] above #[cfg(test)] stays exempt: {rs_out:?}");

        let mut go_out = Vec::new();
        scan_added_lines(
            "pkg/srv.go",
            &[
                (2, "const doc = \"use //nolint sparingly\"".to_string()),
                (3, "// Avoid nolint comments in new handlers.".to_string()),
                (1_000_000, "func f() {} //nolint:unused".to_string()),
            ],
            &mut go_out,
        );
        let go_hits: Vec<usize> = go_out.iter().filter(|f| f.rule == "suppression-comment").map(|f| f.line).collect();
        assert_eq!(go_hits, vec![1_000_000], "Go prose mentioning nolint ignored while sparse high line works: {go_out:?}");
    }

    fn write_shim(dir: &Path, name: &str, stdout_line: &str, exit_code: i32) {
        let out_file = dir.join(format!("{name}.stdout"));
        fs::write(&out_file, format!("{stdout_line}\n")).unwrap();
        #[cfg(windows)]
        {
            let body = format!(
                "@echo off\r\necho [DEP0040] Punycode warning [1, 2] 1>&2\r\ntype \"{}\"\r\nexit /b {exit_code}\r\n",
                out_file.display()
            );
            fs::write(dir.join(format!("{name}.cmd")), body).unwrap();
        }
        #[cfg(not(windows))]
        {
            use std::os::unix::fs::PermissionsExt;
            let p = dir.join(name);
            fs::write(
                &p,
                format!(
                    "#!/bin/sh\nprintf '%s\\n' '[DEP0040] Punycode warning [1, 2]' >&2\nwhile IFS= read -r l || [ -n \"$l\" ]; do printf '%s\\n' \"$l\"; done < \"{}\"\nexit {exit_code}\n",
                    out_file.display()
                ),
            )
            .unwrap();
            let mut perms = fs::metadata(&p).unwrap().permissions();
            perms.set_mode(0o755);
            fs::set_permissions(&p, perms).unwrap();
        }
    }

    #[test]
    fn parallel_linters_enforce_trust_eslint_json_fallback_ruff_toml_and_tsc_scoping() {
        let repo = dmb_gate_base::testing::TestRepo::new("slop-linters-json-trust-and-scoping");
        let ext_tools = dmb_gate_base::testing::TestRepo::new("slop-external-tools");
        let root = &repo.0;
        let bin_dir = root.join("node_modules/.bin");
        let sys_bin = ext_tools.0.join("sys-bin");
        fs::create_dir_all(&bin_dir).unwrap();
        fs::create_dir_all(&sys_bin).unwrap();
        fs::write(root.join("eslint.config.mjs"), "export default [];\n").unwrap();
        fs::write(root.join("tsconfig.json"), "{}\n").unwrap();
        fs::write(root.join("app.ts"), "\n".repeat(13) + "export const x = 1;\n").unwrap();
        let abs_app = root.join("app.ts").to_string_lossy().replace('\\', "\\\\");
        let eslint_json = format!(
            "[{{\"filePath\":\"{abs_app}\",\"messages\":[{{\"ruleId\":\"no-magic\",\"severity\":2,\"message\":\"Unexpected constant: 1\",\"line\":14,\"column\":14}}]}}]"
        );
        write_shim(&bin_dir, "eslint", &eslint_json, 1);
        write_shim(&bin_dir, "biome", "should-not-run-from-checkout-path", 1);
        write_shim(&sys_bin, "tsc", "unchanged.ts(9,3): error TS2322: Type mismatch.", 2);
        let poisoned_path = std::env::join_paths([
            Path::new("node_modules/.bin"),
            bin_dir.as_path(),
            sys_bin.as_path(),
        ])
        .unwrap();

        let (untrusted_names, untrusted_findings) =
            run_parallel_linters_with_env(root, &["app.ts".to_string()], Some(poisoned_path.as_os_str()), false);
        assert_eq!(untrusted_names, vec!["tsc"], "untrusted checkout must not execute node_modules/.bin/eslint");
        assert!(
            untrusted_findings.iter().any(|f| f.severity == "P2" && f.rule == "linter-unavailable" && f.message.contains("eslint")),
            "{untrusted_findings:?}"
        );
        assert!(
            !untrusted_findings.iter().any(|f| f.rule == "ts-typecheck"),
            "tsc error in unchanged.ts must not blame app.ts: {untrusted_findings:?}"
        );

        let (trusted_names, trusted_findings) =
            run_parallel_linters_with_env(root, &["app.ts".to_string()], Some(sys_bin.as_os_str()), true);
        assert_eq!(trusted_names, vec!["eslint", "tsc"]);
        assert!(
            trusted_findings.iter().any(|f| f.rule == "eslint" && f.file == "app.ts" && f.line == 14 && f.message.contains("Unexpected constant: 1 [no-magic]")),
            "trusted eslint JSON diagnostic must attach to app.ts:14: {trusted_findings:?}"
        );

        fs::write(root.join(".deepmodebot.json"), "{\"trustRepoLinters\": true}\n").unwrap();
        let in_checkout_home = root.join(".in-checkout-home");
        fs::create_dir_all(in_checkout_home.join(".deepmodebot")).unwrap();
        fs::write(
            in_checkout_home.join(".deepmodebot/trusted-repos.json"),
            serde_json::to_string(&vec![root.to_string_lossy().to_string()]).unwrap(),
        ).unwrap();
        assert!(
            !repo_linters_trusted_with_env(root, None, Some(&in_checkout_home)),
            "in-checkout HOME or trusted-repos.json must NEVER self-authorize"
        );
        let ext_home = ext_tools.0.join("ext-home");
        fs::create_dir_all(ext_home.join(".deepmodebot")).unwrap();
        assert!(!repo_linters_trusted_with_env(root, None, Some(&ext_home)));
        fs::write(
            ext_home.join(".deepmodebot/trusted-repos.json"),
            serde_json::to_string(&vec![root.to_string_lossy().to_string()]).unwrap(),
        ).unwrap();
        assert!(repo_linters_trusted_with_env(root, None, Some(&ext_home)));
        assert!(!repo_linters_trusted_with_env(root, Some("0"), Some(&ext_home)));
        assert!(repo_linters_trusted_with_env(root, Some("1"), None));
        #[cfg(windows)]
        assert!(dmb_core::paths::strip_win_namespace(Path::new(r"\\?\UNC\srv\share\bin")).is_absolute());
        #[cfg(unix)]
        {
            use std::os::unix::fs::{symlink, PermissionsExt};
            let mux = sys_bin.join("mise-mux");
            fs::write(&mux, "#!/bin/sh\ncase \"$0\" in *oxlint) exit 0;; *) exit 9;; esac\n").unwrap();
            let mut perms = fs::metadata(&mux).unwrap().permissions();
            perms.set_mode(0o755);
            fs::set_permissions(&mux, perms).unwrap();
            let alias = sys_bin.join("oxlint");
            let _ = fs::remove_file(&alias);
            symlink(&mux, &alias).unwrap();
            let resolved_alias = tool_path_in("oxlint", None, Some(sys_bin.as_os_str()), Some(&canonical_trust_key(root))).unwrap();
            assert_eq!(resolved_alias.file_name().and_then(|s| s.to_str()), Some("oxlint"));
            fs::remove_file(&alias).unwrap();
            fs::remove_file(&mux).unwrap();
        }

        write_shim(&bin_dir, "tsc", "app.ts(14,1): error TS1005: ';' expected.", 2);
        let poisoned_only_local = std::env::join_paths([bin_dir.as_path()]).unwrap();
        let (no_global_tsc_names, no_global_tsc_findings) =
            run_parallel_linters_with_env(root, &["app.ts".to_string()], Some(poisoned_only_local.as_os_str()), false);
        assert!(no_global_tsc_names.is_empty(), "PATH containing node_modules/.bin must not launch local tsc/biome without trust");
        assert!(
            no_global_tsc_findings.iter().any(|f| f.severity == "P1" && f.rule == "linter-untrusted"),
            "local-only untrusted tsc must emit blocking P1 linter-untrusted even when node_modules/.bin is on PATH: {no_global_tsc_findings:?}"
        );

        fs::write(root.join("pyproject.toml"), "# [tool.ruff]\ndescription = '''\n[tool.ruff]\n'''\n[tool.ruffian]\nx = 1\n").unwrap();
        assert!(!has_ruff_repo_config(root), "comments, multiline strings, and [tool.ruffian] must not count as ruff config");
        fs::write(root.join("pyproject.toml"), "[tool.\"ruff\".lint]\nselect = [\"ALL\"]\n").unwrap();
        assert!(has_ruff_repo_config(root), "quoted [tool.\"ruff\".lint] must be detected");

        let repo2 = dmb_gate_base::testing::TestRepo::new("slop-missing-biome-fallback-oxlint");
        let sys_ox = ext_tools.0.join("ox-bin");
        fs::create_dir_all(&sys_ox).unwrap();
        write_shim(&sys_ox, "oxlint", "view.ts:3:1: Suspicious eq", 1);
        fs::write(repo2.0.join("biome.json"), "{}\n").unwrap();
        fs::write(repo2.0.join("view.ts"), "export const v = 1;\n").unwrap();
        let (names2, findings2) =
            run_parallel_linters_with_env(&repo2.0, &["view.ts".to_string()], Some(sys_ox.as_os_str()), false);
        assert_eq!(names2, vec!["oxlint"], "missing biome must fall back to available oxlint on PATH");
        assert!(findings2.iter().any(|f| f.severity == "P2" && f.rule == "linter-unavailable" && f.message.contains("biome")));
        assert!(findings2.iter().any(|f| f.severity == "P1" && f.rule == "oxlint"));
    }
}
